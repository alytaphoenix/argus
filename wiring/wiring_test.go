package wiring

import (
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
)

func TestSlugAndDNSLabel(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{"Grafana", "grafana"},
		{"Proxmox Web UI", "proxmox-web-ui"},
		{"signal-cli REST API", "signal-cli-rest-api"},
		{"  leading/trailing  ", "leading-trailing"},
		{"foo--bar", "foo-bar"},
		{"!@#$%", ""},
	}
	for _, tc := range cases {
		if got := Slug(tc.input); got != tc.want {
			t.Errorf("Slug(%q) = %q, want %q", tc.input, got, tc.want)
		}
	}
	long := strings.Repeat("a", 80)
	if got := DNSLabel(long); len(got) > 63 {
		t.Errorf("DNSLabel length = %d, want <= 63", len(got))
	}
}

func TestPillarIncludesTraefikAndACME(t *testing.T) {
	opts := Options{
		Domain:    "home.arpa",
		DNSURL:    "http://dns.home.arpa:5380",
		DNSToken:  "secret-token",
		IngressIP: "192.168.1.10",
		ACMEURL:   "https://ca.home.arpa/acme/acme/directory",
	}
	services := []db.Service{
		{Name: "Grafana", Host: "192.168.1.20", Port: 3000, Scheme: "http", Enabled: true},
		{Name: "Postgres", Host: "192.168.1.21", Port: 5432, Scheme: "tcp", Enabled: true},
		{Name: "Old API", Host: "192.168.1.22", Port: 8080, Scheme: "http", Enabled: false},
	}
	got := Pillar(services, opts)

	for _, want := range []string{
		"dns_zone: \"home.arpa\"",
		"technitium_token_file:",
		"traefik_ingress: \"192.168.1.10\"",
		"stepca_cert_resolver: \"stepca\"",
		"certificatesResolvers:",
		"  grafana:",
		"    fqdn: \"grafana.home.arpa\"",
		"    dns_type: \"A\"",
		"    dns_value: \"192.168.1.10\"",
		"    traefik: true",
		"    cert: true",
		"  postgres:",
		"    dns_value: \"192.168.1.21\"",
		"    traefik: false",
		"    cert: false",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Pillar missing %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "old-api") {
		t.Errorf("disabled service must not be wired:\n%s", got)
	}
	if strings.Contains(got, "secret-token") {
		t.Errorf("token must not appear in the pillar:\n%s", got)
	}
}

func TestPillarUsesCNAMEForHostnames(t *testing.T) {
	opts := Options{Domain: "home.arpa", IngressIP: "192.168.1.10"}
	got := Pillar([]db.Service{
		{Name: "NAS", Host: "nas.lan", Port: 2049, Scheme: "tcp", Enabled: true},
	}, opts)
	if !strings.Contains(got, "dns_type: \"CNAME\"") {
		t.Fatalf("expected CNAME for hostname target:\n%s", got)
	}
	if !strings.Contains(got, "dns_value: \"nas.lan\"") {
		t.Fatalf("expected CNAME target:\n%s", got)
	}
}

func TestStaticConfigACME(t *testing.T) {
	withACME := StaticConfig(Options{ACMEURL: "https://ca/acme/acme/directory"})
	if !strings.Contains(withACME, "certificatesResolvers:") ||
		!strings.Contains(withACME, "caServer: \"https://ca/acme/acme/directory\"") {
		t.Fatalf("static config missing ACME resolver:\n%s", withACME)
	}
	withoutACME := StaticConfig(Options{})
	if strings.Contains(withoutACME, "certificatesResolvers") {
		t.Fatalf("static config should omit ACME when unconfigured:\n%s", withoutACME)
	}
}

func TestFromConfigDefaultsIngressAndACME(t *testing.T) {
	cfg := &config.Config{
		Host: "https://192.168.1.10:8006",
		Globals: config.GlobalsConfig{
			Domain: "home.arpa",
		},
		Salt: config.SaltConfig{MasterMinion: "proxmox"},
		StepCA: config.StepCAConfig{
			URL:             "https://ca.home.arpa:8443/",
			ACMEProvisioner: "acme",
		},
	}
	got := FromConfig(cfg)
	if got.IngressIP != "192.168.1.10" {
		t.Errorf("IngressIP = %q, want 192.168.1.10", got.IngressIP)
	}
	if got.ACMEURL != "https://ca.home.arpa:8443/acme/acme/directory" {
		t.Errorf("ACMEURL = %q", got.ACMEURL)
	}
}

func TestCIExtraHostsUnion(t *testing.T) {
	opts := Options{
		Domain:    "home.arpa",
		DNSURL:    "http://192.168.1.10:5380",
		IngressIP: "192.168.1.10",
		ACMEURL:   "https://ca.home.arpa/acme/acme/directory",
		DoHURL:    "https://dns.home.arpa/dns-query",
		SSO:       SSOOptions{URL: "http://192.168.1.10:9091", Portal: "https://auth.home.arpa", Domain: "home.arpa"},
		CAHosts:   []string{"home.home.arpa", "grafana.home.arpa"}, // hand-written route + dup of registry
	}
	services := []db.Service{
		{Name: "Grafana", Host: "192.168.1.20", Port: 3000, Scheme: "http", Enabled: true},
		{Name: "Postgres", Host: "192.168.1.21", Port: 5432, Scheme: "tcp", Enabled: true}, // no cert (non-http)
		{Name: "Old API", Host: "192.168.1.22", Port: 8080, Scheme: "http", Enabled: false},
	}
	got := caExtraHosts(services, opts)
	want := []string{
		"auth.home.arpa=192.168.1.10",
		"dns.home.arpa=192.168.1.10",
		"grafana.home.arpa=192.168.1.10",
		"home.home.arpa=192.168.1.10",
	}
	if len(got) != len(want) {
		t.Fatalf("caExtraHosts = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("caExtraHosts[%d] = %q, want %q (full: %v)", i, got[i], want[i], got)
		}
	}
}

func TestCIExtraHostsEmptyWithoutIngress(t *testing.T) {
	opts := Options{Domain: "home.arpa", ACMEURL: "https://ca/acme/acme/directory"}
	services := []db.Service{{Name: "Grafana", Host: "192.168.1.20", Port: 3000, Scheme: "http", Enabled: true}}
	if got := caExtraHosts(services, opts); len(got) != 0 {
		t.Fatalf("expected no extra hosts without ingress IP, got %v", got)
	}
}

func TestPillarIncludesCAAndSSOKeys(t *testing.T) {
	opts := Options{
		Domain:    "home.arpa",
		DNSURL:    "http://192.168.1.10:5380",
		IngressIP: "192.168.1.10",
		ACMEURL:   "https://ca.home.arpa/acme/acme/directory",
		DoHURL:    "https://dns.home.arpa/dns-query",
		SSO:       SSOOptions{URL: "http://192.168.1.10:9091", Portal: "https://auth.home.arpa", Domain: "home.arpa"},
	}
	services := []db.Service{{Name: "Grafana", Host: "192.168.1.20", Port: 3000, Scheme: "http", Enabled: true}}
	got := Pillar(services, opts)
	for _, want := range []string{
		"argus_ca_dns: \"192.168.1.10\"",
		"argus_ca_dns_names: \"localhost,192.168.1.10\"",
		"argus_ca_extra_hosts:",
		"- \"auth.home.arpa=192.168.1.10\"",
		"- \"dns.home.arpa=192.168.1.10\"",
		"- \"grafana.home.arpa=192.168.1.10\"",
		"argus_sso_domain: \"home.arpa\"",
		"argus_sso_portal: \"https://auth.home.arpa\"",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("pillar missing %q:\n%s", want, got)
		}
	}

	// Without CA/SSO config the keys must be absent entirely so formula
	// pillar.get defaults apply.
	bare := Pillar(services, Options{Domain: "home.arpa", IngressIP: "192.168.1.10"})
	for _, absent := range []string{"argus_ca_dns:", "argus_ca_extra_hosts:", "argus_sso_domain:", "argus_sso_portal:"} {
		if strings.Contains(bare, absent) {
			t.Errorf("bare pillar should omit %q:\n%s", absent, bare)
		}
	}
}

func TestParseHostRules(t *testing.T) {
	out := "Host(`plex.home.arpa`)\nHost(`auth.home.arpa`)\nHost(`plex.home.arpa`)\nnosuchrule\n"
	got := parseHostRules(out)
	want := []string{"auth.home.arpa", "plex.home.arpa"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("parseHostRules = %v, want %v", got, want)
	}
	if got := parseHostRules(""); len(got) != 0 {
		t.Fatalf("parseHostRules(empty) = %v", got)
	}
}

func TestPillarIncludesCABundleKey(t *testing.T) {
	opts := Options{
		Domain:       "home.arpa",
		IngressIP:    "192.168.1.10",
		ACMEURL:      "https://ca.home.arpa/acme/acme/directory",
		CABundlePath: "/etc/traefik/certs/ca-bundle.crt",
	}
	got := Pillar(nil, opts)
	if !strings.Contains(got, "argus_traefik_ssl_cert_file: \"/etc/traefik/certs/ca-bundle.crt\"") {
		t.Errorf("pillar missing CA bundle key:\n%s", got)
	}
	// No ACME -> key omitted even when a bundle path is set.
	noACME := Pillar(nil, Options{Domain: "home.arpa", CABundlePath: "/etc/traefik/certs/ca-bundle.crt"})
	if strings.Contains(noACME, "argus_traefik_ssl_cert_file") {
		t.Errorf("pillar should omit CA bundle key without ACME:\n%s", noACME)
	}
	// ACME but probe cleared the bundle -> key omitted.
	cleared := Pillar(nil, Options{Domain: "home.arpa", ACMEURL: "https://ca/acme/acme/directory"})
	if strings.Contains(cleared, "argus_traefik_ssl_cert_file") {
		t.Errorf("pillar should omit CA bundle key when bundle cleared:\n%s", cleared)
	}
}
