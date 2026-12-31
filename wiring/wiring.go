// Package wiring turns tracked services into a Salt pillar + state that
// publishes DNS records, Traefik routes, and automatic TLS certificates.
package wiring

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"fmt"
	"net"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
)

const (
	// DefaultTraefikDir is where argus writes dynamic Traefik configuration.
	DefaultTraefikDir = "/etc/traefik/dynamic"
	// DefaultACMEDir holds Traefik's ACME account and certificate state.
	DefaultACMEDir = "/etc/traefik/acme"
	// DefaultStaticPath is Traefik's static configuration file.
	DefaultStaticPath = "/etc/traefik/traefik.yml"
	// DefaultTokenPath is the root-only Technitium token file on the master.
	DefaultTokenPath = "/etc/argus/technitium.token"
	// DefaultCABundlePath is the CA bundle Traefik uses as SSL_CERT_FILE for
	// its ACME client (system roots + the private CA root). Advertised via
	// pillar argus_traefik_ssl_cert_file so the traefik formula sets the env.
	DefaultCABundlePath = "/etc/traefik/certs/ca-bundle.crt"
	// DefaultCARootPath is the step-ca root certificate on the master.
	DefaultCARootPath = "/etc/stepca/certs/root_ca.crt"
	// CertResolverName is the Traefik certificate resolver argus configures.
	CertResolverName = "stepca"
)

// Options describes where and how service wiring is applied.
type Options struct {
	MasterMinion string
	PillarBase   string
	StateBase    string

	Domain    string
	DNSURL    string
	DNSToken  string
	IngressIP string

	// ACMEURL is the step-ca ACME directory. When set, Traefik obtains and
	// renews certificates for every wired service automatically.
	ACMEURL string

	TraefikDir string
	ACMEDir    string
	StaticPath string
	TokenPath  string

	// Tunnel publishes flagged services on public Cloudflare Tunnel hostnames.
	Tunnel TunnelOptions

	// SSO protects flagged services with forward-auth via an Authelia-style
	// identity provider.
	SSO SSOOptions

	// DoHURL is the DNS-over-HTTPS endpoint (from [technitium] doh_url). Its
	// hostname is a platform FQDN served by Traefik and must resolve inside
	// the step-ca container for ACME challenges.
	DoHURL string

	// CAHosts are additional FQDNs served by Traefik (discovered from the
	// dynamic route files on the master, including hand-written ones) that
	// must resolve inside the step-ca container for ACME HTTP-01 challenges.
	// Apply populates this before rendering the pillar.
	CAHosts []string

	// CABundlePath is the CA bundle Traefik uses as SSL_CERT_FILE for its
	// ACME client. Apply ensures the bundle trusts the private CA root and
	// clears this when it cannot; PillarData only emits
	// argus_traefik_ssl_cert_file when ACME is configured and this is set.
	CABundlePath string
	// CARootPath is the step-ca root certificate on the master.
	CARootPath string
}

// FromConfig builds wiring options from the loaded argus configuration.
// IngressIP defaults to the Proxmox host, which is where Traefik is normally
// installed by the built-in formula.
func FromConfig(cfg *config.Config) Options {
	if cfg == nil {
		return Options{}
	}
	ingress := strings.TrimSpace(cfg.Traefik.IngressIP)
	if ingress == "" {
		ingress = hostFromURL(cfg.Host)
	}
	return Options{
		MasterMinion: cfg.Salt.MasterMinion,
		PillarBase:   cfg.Salt.PillarBase,
		StateBase:    cfg.Salt.StateBase,
		Domain:       cfg.Globals.Domain,
		DNSURL:       strings.TrimSpace(cfg.Technitium.URL),
		DNSToken:     strings.TrimSpace(cfg.Technitium.Token),
		IngressIP:    ingress,
		ACMEURL:      cfg.StepCA.ACMEEndpoint(),
		DoHURL:       strings.TrimSpace(cfg.Technitium.DoHURL),
		Tunnel:       TunnelFromConfig(cfg, cfg.Salt.MasterMinion, cfg.Globals.Domain),
		SSO:          SSOFromConfig(cfg, cfg.Globals.Domain),
	}
}

// withDefaults fills unset paths.
func (o Options) withDefaults() Options {
	if o.PillarBase == "" {
		o.PillarBase = "/srv/pillar"
	}
	if o.StateBase == "" {
		o.StateBase = "/srv/salt"
	}
	if o.TraefikDir == "" {
		o.TraefikDir = DefaultTraefikDir
	}
	if o.ACMEDir == "" {
		o.ACMEDir = DefaultACMEDir
	}
	if o.StaticPath == "" {
		o.StaticPath = DefaultStaticPath
	}
	if o.TokenPath == "" {
		o.TokenPath = DefaultTokenPath
	}
	if o.CARootPath == "" {
		o.CARootPath = DefaultCARootPath
	}
	return o
}

// Enabled reports whether a Salt master is configured for wiring.
func (o Options) Enabled() bool { return strings.TrimSpace(o.MasterMinion) != "" }

// AutoEnabled reports whether automatic wiring has enough information to be
// useful: a master, a DNS zone, and an ingress address. Manual `w` still works
// with a partial configuration.
func (o Options) AutoEnabled() bool {
	return o.Enabled() && o.Domain != "" && o.IngressIP != ""
}

// DNSEnabled reports whether DNS records can be published.
func (o Options) DNSEnabled() bool {
	return o.DNSURL != "" && o.DNSToken != "" && o.Domain != ""
}

// CertResolver returns the Traefik resolver name when ACME is configured.
func (o Options) CertResolver() string {
	if o.ACMEURL == "" || o.Domain == "" || o.IngressIP == "" {
		return ""
	}
	return CertResolverName
}

type serviceEntry struct {
	slug     string
	host     string
	port     int
	scheme   string
	fqdn     string
	zone     string
	dnsType  string
	dnsValue string
	traefik  bool
	cert     bool
	sso      bool
}

// serviceEntries selects and normalises the services that should be wired.
func serviceEntries(services []db.Service, o Options) []serviceEntry {
	resolver := o.CertResolver()
	var out []serviceEntry
	for _, svc := range sortedServices(services) {
		if !svc.Enabled || strings.TrimSpace(svc.Name) == "" || strings.TrimSpace(svc.Host) == "" {
			continue
		}
		slug := Slug(svc.Name)
		if slug == "" {
			continue
		}
		scheme := strings.ToLower(strings.TrimSpace(svc.Scheme))
		if scheme == "" {
			scheme = "http"
		}
		port := svc.Port
		if port == 0 {
			if scheme == "https" {
				port = 443
			} else {
				port = 80
			}
		}
		fqdn := slug
		if o.Domain != "" {
			fqdn = slug + "." + o.Domain
		}
		useTraefik := scheme == "http" || scheme == "https"

		// Clients reach a Traefik-fronted service through the ingress. For
		// direct services the DNS record points at the service itself.
		dnsTarget := svc.Host
		if useTraefik && o.IngressIP != "" {
			dnsTarget = o.IngressIP
		}
		dnsType := "A"
		if net.ParseIP(dnsTarget) == nil {
			dnsType = "CNAME"
		}
		out = append(out, serviceEntry{
			slug:     slug,
			host:     svc.Host,
			port:     port,
			scheme:   scheme,
			fqdn:     fqdn,
			zone:     o.Domain,
			dnsType:  dnsType,
			dnsValue: dnsTarget,
			traefik:  useTraefik,
			cert:     useTraefik && resolver != "" && o.IngressIP != "" && o.Domain != "",
			sso:      svc.SSO && useTraefik && o.SSO.Enabled(),
		})
	}
	return out
}

// caExtraHosts returns "fqdn=ip" entries for the step-ca container's
// /etc/hosts (pillar argus_ca_extra_hosts). step-ca must resolve every name
// Traefik serves a certificate for, otherwise the ACME HTTP-01 challenge
// fails and the certificate is never issued or renewed. The set is the union
// of: registry services with certs enabled, platform FQDNs from config (SSO
// portal, DoH endpoint), and extra FQDNs discovered from the master's
// Traefik route files (o.CAHosts, which includes hand-written routes).
func caExtraHosts(services []db.Service, o Options) []string {
	ip := strings.TrimSpace(o.IngressIP)
	seen := make(map[string]string) // fqdn -> ip
	add := func(fqdn, target string) {
		fqdn = strings.TrimSpace(fqdn)
		if fqdn == "" {
			return
		}
		if target = strings.TrimSpace(target); target == "" {
			target = ip
		}
		if target == "" {
			return
		}
		if _, dup := seen[fqdn]; !dup {
			seen[fqdn] = target
		}
	}
	for _, e := range serviceEntries(services, o) {
		if e.cert && e.fqdn != "" {
			add(e.fqdn, e.dnsValue)
		}
	}
	add(hostFromURL(o.SSO.Portal), ip)
	add(hostFromURL(o.DoHURL), ip)
	for _, h := range o.CAHosts {
		add(h, ip)
	}
	out := make([]string, 0, len(seen))
	for fqdn, target := range seen {
		out = append(out, fqdn+"="+target)
	}
	sort.Strings(out)
	return out
}

// PillarData is the inline pillar passed to state.apply. Apply also writes
// the same data to /srv/pillar/argus_services.sls plus a top.sls so formula
// applies (which do not pass an inline pillar) see the same keys.
func PillarData(services []db.Service, o Options) map[string]interface{} {
	o = o.withDefaults()
	tokenFile := ""
	if o.DNSToken != "" {
		tokenFile = o.TokenPath
	}
	entries := serviceEntries(services, o)
	svcMap := make(map[string]interface{}, len(entries))
	for _, e := range entries {
		svcMap[e.slug] = map[string]interface{}{
			"host":      e.host,
			"port":      e.port,
			"scheme":    e.scheme,
			"fqdn":      e.fqdn,
			"dns_zone":  e.zone,
			"dns_type":  e.dnsType,
			"dns_value": e.dnsValue,
			"traefik":   e.traefik,
			"cert":      e.cert,
			"sso":       e.sso,
		}
	}
	data := map[string]interface{}{
		"technitium_url":        o.DNSURL,
		"technitium_token_file": tokenFile,
		"traefik_ingress":       o.IngressIP,
		"traefik_dir":           o.TraefikDir,
		"traefik_acme_dir":      o.ACMEDir,
		"traefik_static_path":   o.StaticPath,
		"stepca_cert_resolver":  o.CertResolver(),
		"traefik_static_config": StaticConfig(o),
		"sso_verify_url":        o.SSO.VerifyURL(),
		"services":              svcMap,
	}
	// Formula states read these with pillar.get(key, default); an explicit
	// empty value would override the default, so only set non-empty keys.
	if v := hostFromURL(o.DNSURL); v != "" {
		data["argus_ca_dns"] = v
	}
	if v := caDNSNames(o); v != "" {
		data["argus_ca_dns_names"] = v
	}
	if v := caExtraHosts(services, o); len(v) > 0 {
		data["argus_ca_extra_hosts"] = v
	}
	if v := strings.TrimSpace(o.SSO.Domain); v != "" {
		data["argus_sso_domain"] = v
	}
	if v := strings.TrimSpace(o.SSO.Portal); v != "" {
		data["argus_sso_portal"] = v
	}
	if o.ACMEURL != "" && strings.TrimSpace(o.CABundlePath) != "" {
		data["argus_traefik_ssl_cert_file"] = o.CABundlePath
	}
	return data
}

// caDNSNames returns the SAN list for the step-ca root certificate
// (pillar argus_ca_dns_names): localhost plus the ingress address clients
// use to reach the CA. Only used when the CA self-initializes.
func caDNSNames(o Options) string {
	ip := strings.TrimSpace(o.IngressIP)
	if ip == "" {
		return ""
	}
	return "localhost," + ip
}

// Pillar renders /srv/pillar/argus_services.sls for operators who prefer the
// conventional top.sls include. Apply uses PillarData inline.
func Pillar(services []db.Service, o Options) string {
	o = o.withDefaults()
	var b strings.Builder
	b.WriteString("# argus-managed — do not edit; regenerated automatically\n")
	data := PillarData(services, o)
	fmt.Fprintf(&b, "technitium_url: %q\n", data["technitium_url"])
	fmt.Fprintf(&b, "technitium_token_file: %q\n", data["technitium_token_file"])
	fmt.Fprintf(&b, "traefik_ingress: %q\n", data["traefik_ingress"])
	fmt.Fprintf(&b, "traefik_dir: %q\n", data["traefik_dir"])
	fmt.Fprintf(&b, "traefik_acme_dir: %q\n", data["traefik_acme_dir"])
	fmt.Fprintf(&b, "traefik_static_path: %q\n", data["traefik_static_path"])
	fmt.Fprintf(&b, "stepca_cert_resolver: %q\n", data["stepca_cert_resolver"])
	fmt.Fprintf(&b, "sso_verify_url: %q\n", data["sso_verify_url"])
	if v, ok := data["argus_ca_dns"]; ok {
		fmt.Fprintf(&b, "argus_ca_dns: %q\n", v)
	}
	if v, ok := data["argus_ca_dns_names"]; ok {
		fmt.Fprintf(&b, "argus_ca_dns_names: %q\n", v)
	}
	if v, ok := data["argus_ca_extra_hosts"]; ok {
		b.WriteString("argus_ca_extra_hosts:\n")
		for _, h := range v.([]string) {
			fmt.Fprintf(&b, "  - %q\n", h)
		}
	}
	if v, ok := data["argus_sso_domain"]; ok {
		fmt.Fprintf(&b, "argus_sso_domain: %q\n", v)
	}
	if v, ok := data["argus_sso_portal"]; ok {
		fmt.Fprintf(&b, "argus_sso_portal: %q\n", v)
	}
	if v, ok := data["argus_traefik_ssl_cert_file"]; ok {
		fmt.Fprintf(&b, "argus_traefik_ssl_cert_file: %q\n", v)
	}
	b.WriteString("traefik_static_config: |\n")
	for _, line := range strings.Split(strings.TrimRight(StaticConfig(o), "\n"), "\n") {
		fmt.Fprintf(&b, "  %s\n", line)
	}
	b.WriteString("services:\n")
	for _, e := range serviceEntries(services, o) {
		fmt.Fprintf(&b, "  %s:\n", e.slug)
		fmt.Fprintf(&b, "    host: %q\n", e.host)
		fmt.Fprintf(&b, "    port: %d\n", e.port)
		fmt.Fprintf(&b, "    scheme: %q\n", e.scheme)
		fmt.Fprintf(&b, "    fqdn: %q\n", e.fqdn)
		fmt.Fprintf(&b, "    dns_zone: %q\n", e.zone)
		fmt.Fprintf(&b, "    dns_type: %q\n", e.dnsType)
		fmt.Fprintf(&b, "    dns_value: %q\n", e.dnsValue)
		fmt.Fprintf(&b, "    traefik: %v\n", e.traefik)
		fmt.Fprintf(&b, "    cert: %v\n", e.cert)
		fmt.Fprintf(&b, "    sso: %v\n", e.sso)
	}
	return b.String()
}

// StaticConfig renders Traefik's static configuration. The ACME resolver is
// only present when a step-ca ACME directory is configured.
func StaticConfig(o Options) string {
	o = o.withDefaults()
	var b strings.Builder
	b.WriteString("entryPoints:\n")
	b.WriteString("  web:\n    address: \":80\"\n")
	b.WriteString("  websecure:\n    address: \":443\"\n")
	b.WriteString("providers:\n")
	b.WriteString("  file:\n")
	fmt.Fprintf(&b, "    directory: %q\n", o.TraefikDir)
	b.WriteString("    watch: true\n")
	if o.ACMEURL != "" {
		b.WriteString("certificatesResolvers:\n")
		fmt.Fprintf(&b, "  %s:\n", CertResolverName)
		b.WriteString("    acme:\n")
		fmt.Fprintf(&b, "      caServer: %q\n", o.ACMEURL)
		fmt.Fprintf(&b, "      storage: %q\n", path.Join(o.ACMEDir, "acme.json"))
		b.WriteString("      httpChallenge:\n")
		b.WriteString("        entryPoint: web\n")
	}
	return b.String()
}

// Apply writes the pillar, state, Traefik static config, and Technitium token
// to the Salt master, then applies services.wiring. It returns the Salt JID.
func Apply(ctx context.Context, salt *api.SaltClient, services []db.Service, o Options) (string, error) {
	if salt == nil {
		return "", fmt.Errorf("salt client is not configured")
	}
	o = o.withDefaults()
	if !o.Enabled() {
		return "", fmt.Errorf("set [salt] master_minion to enable service wiring")
	}

	// Discover every FQDN Traefik currently serves (argus-managed and
	// hand-written route files alike) so step-ca can resolve them for ACME
	// HTTP-01 challenges. Without this, certificates for services added
	// after the step-ca container was created are never issued.
	o.CAHosts = discoverRouteFQDNs(ctx, salt, o)

	// Ensure Traefik's ACME client trusts the private CA: the bundle must
	// contain the step-ca root, and the traefik formula needs the pillar key
	// to set SSL_CERT_FILE (the traefik:v3 image is scratch-based, so without
	// it ACME calls to the private CA fail TLS verification). The bundle path
	// is defaulted here — not in withDefaults — so a failed probe can clear
	// it and PillarData then omits the key.
	if o.ACMEURL != "" {
		if o.CABundlePath == "" {
			o.CABundlePath = DefaultCABundlePath
		}
		o.CABundlePath = ensureCABundle(ctx, salt, o)
	} else {
		o.CABundlePath = ""
	}

	pillarPath := path.Join(o.PillarBase, "argus_services.sls")
	statePath := path.Join(o.StateBase, "services", "wiring.sls")

	// Formula applies (argus bootstrap apply) do not pass an inline pillar,
	// so the master needs a conventional pillar top file that includes
	// argus_services. Never clobber an operator's own top.sls.
	if err := ensurePillarTop(ctx, salt, o); err != nil {
		return "", fmt.Errorf("write pillar top: %w", err)
	}

	// The pillar holds the static Traefik config and DNS/table metadata. It is
	// root-readable only because it can reference the Technitium token path.
	if err := salt.WriteFileMode(ctx, o.MasterMinion, pillarPath, Pillar(services, o), 0o600); err != nil {
		return "", fmt.Errorf("write pillar: %w", err)
	}
	if err := salt.WriteFileMode(ctx, o.MasterMinion, statePath, api.WiringStateTemplate, 0o644); err != nil {
		return "", fmt.Errorf("write state: %w", err)
	}
	if o.DNSToken != "" {
		if err := salt.WriteFileMode(ctx, o.MasterMinion, o.TokenPath, o.DNSToken, 0o600); err != nil {
			return "", fmt.Errorf("write dns token: %w", err)
		}
	}
	jid, err := salt.ApplyStateWithPillar(ctx, o.MasterMinion, "services.wiring", PillarData(services, o))
	if err != nil {
		return "", fmt.Errorf("apply services.wiring: %w", err)
	}
	if err := ApplyTunnel(ctx, salt, services, o.Tunnel, o.MasterMinion); err != nil {
		return jid, fmt.Errorf("apply tunnel: %w", err)
	}
	return jid, nil
}

// ensureCABundle makes sure the Traefik CA bundle on the master exists and
// contains the step-ca root certificate, returning the bundle path — or ""
// when no usable bundle can be ensured (callers then omit the pillar key).
func ensureCABundle(ctx context.Context, salt *api.SaltClient, o Options) string {
	bundle := o.CABundlePath
	root := o.CARootPath
	cmd := "set -e; mkdir -p " + path.Dir(bundle) + "; " +
		"if [ ! -s " + bundle + " ] && [ -f " + root + " ]; then " +
		"cat /etc/ssl/certs/ca-certificates.crt " + root + " > " + bundle + " 2>/dev/null || true; fi; " +
		"line=$(sed -n '2p' " + root + " 2>/dev/null || true); " +
		"if [ -n \"$line\" ] && ! grep -qF \"$line\" " + bundle + " 2>/dev/null; then cat " + root + " >> " + bundle + "; fi; " +
		"test -s " + bundle + " && echo PRESENT || echo MISSING"
	out, err := salt.RunCmd(ctx, o.MasterMinion, cmd)
	if err != nil {
		return ""
	}
	if strings.Contains(out, "PRESENT") {
		return bundle
	}
	return ""
}

// discoverRouteFQDNs greps Host(`...`) rules from the master's dynamic
// Traefik route files (argus-managed and hand-written alike).
func discoverRouteFQDNs(ctx context.Context, salt *api.SaltClient, o Options) []string {
	out, err := salt.RunCmd(ctx, o.MasterMinion,
		"grep -hoE 'Host\\(`[^`]+`\\)' "+o.TraefikDir+"/*.yml 2>/dev/null | sort -u")
	if err != nil {
		return nil
	}
	return parseHostRules(out)
}

// ServedFQDNs returns every FQDN Traefik currently serves a certificate
// for: cert-enabled registry services, platform names from config (SSO
// portal, DoH endpoint), and names discovered from the master's route
// files. Used by SyncStatus to know what to probe.
func ServedFQDNs(ctx context.Context, salt *api.SaltClient, services []db.Service, o Options) []string {
	o = o.withDefaults()
	if salt != nil && o.Enabled() {
		o.CAHosts = discoverRouteFQDNs(ctx, salt, o)
	}
	seen := make(map[string]bool)
	var out []string
	for _, h := range caExtraHosts(services, o) {
		fqdn, _, _ := strings.Cut(h, "=")
		if fqdn != "" && !seen[fqdn] {
			seen[fqdn] = true
			out = append(out, fqdn)
		}
	}
	sort.Strings(out)
	return out
}

// SyncStatus records the live state that wiring manages into the local
// database: the TLS certificate served for every served FQDN (a served name
// with no tracked certificate is a missing cert, e.g. a failed ACME
// issuance) and the Technitium DNS record cache. Probing happens from the
// caller's machine, so no private key material ever leaves the master.
// Best-effort per item: individual failures are joined into the returned
// error but do not stop the sync.
func SyncStatus(ctx context.Context, salt *api.SaltClient, dns *api.TechnitiumClient, database *db.DB, services []db.Service, o Options) error {
	if database == nil {
		return fmt.Errorf("no database")
	}
	var errs []string

	for _, fqdn := range ServedFQDNs(ctx, salt, services, o) {
		cert, err := probeCertificate(fqdn)
		if err != nil {
			errs = append(errs, fqdn+": "+err.Error())
			continue
		}
		if err := database.UpsertCertificate(cert); err != nil {
			errs = append(errs, fqdn+": db: "+err.Error())
		}
	}

	if dns != nil {
		zones, err := dns.Zones(ctx)
		if err != nil {
			errs = append(errs, "dns zones: "+err.Error())
		} else {
			for _, z := range zones {
				records, err := dns.Records(ctx, z.Name, "")
				if err != nil {
					errs = append(errs, "dns "+z.Name+": "+err.Error())
					continue
				}
				cached := make([]db.DNSCacheRecord, 0, len(records))
				for _, r := range records {
					cached = append(cached, db.DNSCacheRecord{
						Zone: z.Name, Name: r.Name, Type: r.Type, TTL: r.TTL,
						Value: dnsRecordValue(r),
					})
				}
				if err := database.SyncDNSRecords(z.Name, cached); err != nil {
					errs = append(errs, "dns cache "+z.Name+": "+err.Error())
				}
			}
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("sync status: %s", strings.Join(errs, "; "))
	}
	return nil
}

// dnsRecordValue flattens a record's rdata to a single display value.
func dnsRecordValue(r api.DNSRecord) string {
	for _, v := range []string{r.RData.IPAddress, r.RData.CName, r.RData.Text, r.RData.Exchange} {
		if v != "" {
			return v
		}
	}
	return ""
}

// probeCertificate fetches the leaf certificate served on fqdn:443. TLS
// verification is intentionally skipped: the point is to record what is
// actually served (including untrusted default certs), not to validate it.
func probeCertificate(fqdn string) (db.Certificate, error) {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	conn, err := tls.DialWithDialer(dialer, "tcp", fqdn+":443", &tls.Config{
		InsecureSkipVerify: true,
		ServerName:         fqdn,
	})
	if err != nil {
		return db.Certificate{}, err
	}
	defer conn.Close()
	state := conn.ConnectionState()
	if len(state.PeerCertificates) == 0 {
		return db.Certificate{}, fmt.Errorf("no peer certificate")
	}
	leaf := state.PeerCertificates[0]
	sum := sha256.Sum256(leaf.Raw)
	issuer := leaf.Issuer.CommonName
	if issuer == "" {
		issuer = leaf.Issuer.String()
	}
	return db.Certificate{
		Host:        fqdn,
		Port:        443,
		CommonName:  leaf.Subject.CommonName,
		SANNames:    strings.Join(leaf.DNSNames, " "),
		Issuer:      issuer,
		Serial:      leaf.SerialNumber.String(),
		NotBefore:   leaf.NotBefore,
		NotAfter:    leaf.NotAfter,
		Fingerprint: hex.EncodeToString(sum[:]),
		LastSeenAt:  time.Now(),
	}, nil
}

// hostRuleRE matches Traefik Host(`fqdn`) rules in dynamic route files.
var hostRuleRE = regexp.MustCompile("Host\\(`([^`]+)`\\)")

// parseHostRules extracts the FQDNs from grep output of Host(`...`) rules.
func parseHostRules(out string) []string {
	seen := make(map[string]bool)
	var out2 []string
	for _, m := range hostRuleRE.FindAllStringSubmatch(out, -1) {
		fqdn := strings.TrimSpace(m[1])
		if fqdn != "" && !seen[fqdn] {
			seen[fqdn] = true
			out2 = append(out2, fqdn)
		}
	}
	sort.Strings(out2)
	return out2
}

// ensurePillarTop writes /srv/pillar/top.sls including argus_services for the
// master minion, unless an operator-maintained top.sls already exists (one
// whose first line is not our marker). Formula applies read pillar from
// files, so without this top file the argus_ca_* / argus_sso_* keys would
// not resolve during argus bootstrap apply.
func ensurePillarTop(ctx context.Context, salt *api.SaltClient, o Options) error {
	topPath := path.Join(o.PillarBase, "top.sls")
	state, err := salt.RunCmd(ctx, o.MasterMinion,
		"if [ ! -f "+topPath+" ]; then echo MISSING; elif head -1 "+topPath+" | grep -q 'argus-managed'; then echo OURS; else echo FOREIGN; fi")
	if err != nil {
		return err
	}
	// RunCmd prefixes output with "<minion>: "; strip it before comparing.
	state = strings.TrimSpace(state)
	if i := strings.Index(state, ": "); i >= 0 {
		state = strings.TrimSpace(state[i+2:])
	}
	switch state {
	case "FOREIGN":
		return nil // operator-owned top.sls; leave it alone
	case "MISSING", "OURS":
	default:
		return fmt.Errorf("unexpected top.sls probe result %q", state)
	}
	content := "# argus-managed — pillar top file; regenerated automatically\n" +
		"base:\n  '" + o.MasterMinion + "':\n    - argus_services\n"
	return salt.WriteFileMode(ctx, o.MasterMinion, topPath, content, 0o644)
}

// Slug converts a human service name into a DNS label.
func Slug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	s := b.String()
	for strings.Contains(s, "--") {
		s = strings.ReplaceAll(s, "--", "-")
	}
	return strings.Trim(s, "-")
}

// DNSLabel converts a VM name into a single DNS label (max 63 chars).
func DNSLabel(name string) string {
	s := Slug(name)
	if len(s) > 63 {
		s = strings.Trim(s[:63], "-")
	}
	return s
}

func sortedServices(services []db.Service) []db.Service {
	out := make([]db.Service, len(services))
	copy(out, services)
	sort.SliceStable(out, func(i, j int) bool {
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

func hostFromURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err == nil && u.Hostname() != "" {
		return u.Hostname()
	}
	s := raw
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}
	if idx := strings.Index(s, "/"); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.LastIndex(s, ":"); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}
