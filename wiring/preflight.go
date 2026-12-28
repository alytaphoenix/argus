// Package wiring turns tracked services into a Salt pillar + state that
// publishes DNS records, Traefik routes, and automatic TLS certificates.
package wiring

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
)

// CheckStatus is the outcome of one base-service preflight check.
type CheckStatus int

const (
	// CheckOK means the base service is in place and reachable.
	CheckOK CheckStatus = iota
	// CheckWarn means auto-configuration still works but the service is
	// missing or degraded (e.g. no step-ca → no automatic certs).
	CheckWarn
	// CheckFail means auto-configuration cannot work until fixed.
	CheckFail
)

// Check is one base-service verification with a human-readable detail and
// a hint for fixing it.
type Check struct {
	Name   string
	Status CheckStatus
	Detail string
	Hint   string
}

// Report is the result of a base-services preflight.
type Report struct {
	Checks []Check
}

// Ready reports whether automatic wiring (DNS records + Traefik routes)
// can proceed: no check failed. Warnings (e.g. no step-ca) don't block —
// wiring still publishes DNS and routes, just without automatic certs.
func (r Report) Ready() bool {
	for _, c := range r.Checks {
		if c.Status == CheckFail {
			return false
		}
	}
	return true
}

// OKCount returns how many checks passed.
func (r Report) OKCount() int {
	n := 0
	for _, c := range r.Checks {
		if c.Status == CheckOK {
			n++
		}
	}
	return n
}

// Summary renders a one-line status for banners: "base services 4/5 ready".
func (r Report) Summary() string {
	return fmt.Sprintf("base services %d/%d ready", r.OKCount(), len(r.Checks))
}

// Lines renders the report for the help-overlay style display.
func (r Report) Lines() []string {
	var lines []string
	for _, c := range r.Checks {
		mark := "●"
		switch c.Status {
		case CheckOK:
			mark = "●"
		case CheckWarn:
			mark = "◐"
		case CheckFail:
			mark = "○"
		}
		line := fmt.Sprintf("%-4s %-22s %s", mark, c.Name, c.Detail)
		if c.Hint != "" && c.Status != CheckOK {
			line += "\n     → " + c.Hint
		}
		lines = append(lines, line)
	}
	return lines
}

// Preflight verifies the essential base services that automatic service
// configuration (DNS records, Traefik routes, TLS certificates) depends on.
// Nil clients are treated as "not configured". Every probe is bounded by
// ctx; callers should pass a timeout context.
func Preflight(ctx context.Context, salt *api.SaltClient, dns *api.TechnitiumClient, ca *api.StepCAClient, cfg *config.Config) Report {
	var checks []Check
	opts := FromConfig(cfg)

	// ── Salt master ───────────────────────────────────────────────────────
	master := opts.MasterMinion
	if master == "" && cfg != nil {
		master = cfg.ResolveSaltAPI().MasterID
	}
	switch {
	case master == "":
		checks = append(checks, Check{
			Name: "Salt master", Status: CheckFail,
			Detail: "no master minion configured",
			Hint:   "set [salt] master_minion, or press s on the Salt tab for the guided setup",
		})
	case salt == nil:
		checks = append(checks, Check{
			Name: "Salt master", Status: CheckFail,
			Detail: "salt-api not configured",
			Hint:   "press s on the Salt tab for the guided setup",
		})
	default:
		ok, err := salt.PingMinion(ctx, master)
		switch {
		case err != nil:
			checks = append(checks, Check{
				Name: "Salt master", Status: CheckFail,
				Detail: fmt.Sprintf("cannot reach salt-api: %v", err),
				Hint:   "check [salt] url/credentials (argus config) or press s on the Salt tab",
			})
		case !ok:
			checks = append(checks, Check{
				Name: "Salt master", Status: CheckFail,
				Detail: fmt.Sprintf("minion %q is offline", master),
				Hint:   "start the minion or accept its key (K on the Salt tab)",
			})
		default:
			checks = append(checks, Check{
				Name: "Salt master", Status: CheckOK,
				Detail: fmt.Sprintf("minion %q online", master),
			})
		}
	}

	// ── Domain ────────────────────────────────────────────────────────────
	domain := ""
	if cfg != nil {
		domain = strings.TrimSpace(cfg.Globals.Domain)
	}
	if domain == "" {
		checks = append(checks, Check{
			Name: "Domain", Status: CheckFail,
			Detail: "no homelab domain set",
			Hint:   "set [globals] domain (e.g. homelab.local) via argus config",
		})
	} else {
		checks = append(checks, Check{
			Name: "Domain", Status: CheckOK,
			Detail: domain,
		})
	}

	// ── DNS (Technitium) ──────────────────────────────────────────────────
	checks = append(checks, preflightDNS(ctx, dns, cfg, domain))

	// ── Ingress (Traefik) ─────────────────────────────────────────────────
	checks = append(checks, preflightIngress(opts))

	// ── Certificates (step-ca) ────────────────────────────────────────────
	checks = append(checks, preflightCerts(ctx, ca, cfg))

	// ── Tunnel (cloudflared) ──────────────────────────────────────────────
	// Optional: only reported when a tunnel is configured. A missing
	// connector is a warning — DNS/routes/certs wiring still proceeds.
	if opts.Tunnel.Enabled() {
		checks = append(checks, preflightTunnel(ctx, salt, opts))
	}

	// ── SSO (forward-auth provider) ───────────────────────────────────────
	// Optional: only reported when configured. An unreachable provider is a
	// warning — wiring still proceeds, but SSO-flagged services would fail
	// auth until the provider is back.
	if opts.SSO.Enabled() {
		checks = append(checks, preflightSSO(ctx, opts))
	}

	return Report{Checks: checks}
}

// preflightSSO verifies the forward-auth provider answers its health
// endpoint so SSO-flagged services can actually authenticate.
func preflightSSO(ctx context.Context, opts Options) Check {
	const name = "SSO (forward-auth)"
	base := strings.TrimRight(strings.TrimSpace(opts.SSO.URL), "/")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/health", nil)
	if err != nil {
		return Check{Name: name, Status: CheckWarn,
			Detail: fmt.Sprintf("bad provider url: %v", err),
			Hint:   "fix [sso] url"}
	}
	httpClient := &http.Client{Timeout: 3 * time.Second}
	resp, err := httpClient.Do(req)
	if err != nil {
		return Check{Name: name, Status: CheckWarn,
			Detail: fmt.Sprintf("provider unreachable: %v", err),
			Hint:   "apply the authelia formula from Orch → Bootstrap, or fix [sso] url"}
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 400 {
		return Check{Name: name, Status: CheckWarn,
			Detail: fmt.Sprintf("provider answered HTTP %s", resp.Status),
			Hint:   "check the authelia container logs on the provider host"}
	}
	return Check{Name: name, Status: CheckOK,
		Detail: fmt.Sprintf("provider healthy at %s", base)}
}

// preflightTunnel verifies the cloudflared connector is running on the
// tunnel node so flagged services can be published publicly.
func preflightTunnel(ctx context.Context, salt *api.SaltClient, opts Options) Check {
	const name = "Tunnel (cloudflared)"
	ok, detail := TunnelStatus(ctx, salt, opts.Tunnel, opts.MasterMinion)
	if ok {
		return Check{Name: name, Status: CheckOK, Detail: detail}
	}
	return Check{Name: name, Status: CheckWarn,
		Detail: detail,
		Hint:   "apply the cloudflared formula from Orch → Bootstrap, and create the tunnel + credentials.json in the Cloudflare dashboard"}
}

// preflightDNS verifies Technitium is configured, reachable, and hosts a
// zone for the homelab domain.
func preflightDNS(ctx context.Context, dns *api.TechnitiumClient, cfg *config.Config, domain string) Check {
	const name = "DNS (Technitium)"
	if cfg == nil || strings.TrimSpace(cfg.Technitium.URL) == "" {
		return Check{Name: name, Status: CheckFail,
			Detail: "not configured",
			Hint:   "set [technitium] url + token, or provision the dns formula from Orch → Bootstrap"}
	}
	if dns == nil {
		return Check{Name: name, Status: CheckFail,
			Detail: "client unavailable (token missing?)",
			Hint:   "store the Technitium token in the Keys screen (technitium_token)"}
	}
	if err := dns.Ping(ctx); err != nil {
		return Check{Name: name, Status: CheckFail,
			Detail: fmt.Sprintf("unreachable: %v", err),
			Hint:   "check [technitium] url and that the server is running"}
	}
	if domain == "" {
		return Check{Name: name, Status: CheckWarn,
			Detail: "reachable, but no domain set to match a zone",
			Hint:   "set [globals] domain"}
	}
	zones, err := dns.Zones(ctx)
	if err != nil {
		// Ping passed, so the server is up — this is an auth/permission
		// problem with the configured token, not a connectivity problem.
		return Check{Name: name, Status: CheckFail,
			Detail: fmt.Sprintf("reachable, but zone list failed: %v", err),
			Hint:   "check the technitium_token in the Keys screen and its permissions"}
	}
	for _, z := range zones {
		if strings.EqualFold(strings.TrimSuffix(z.Name, "."), strings.TrimSuffix(domain, ".")) && !z.Disabled {
			return Check{Name: name, Status: CheckOK,
				Detail: fmt.Sprintf("zone %q ready", z.Name)}
		}
	}
	return Check{Name: name, Status: CheckFail,
		Detail: fmt.Sprintf("no zone for %q", domain),
		Hint:   fmt.Sprintf("create a primary zone %q in Technitium (DNS tab → add zone)", domain)}
}

// preflightIngress checks the Traefik ingress address and whether anything
// listens on its HTTP port. A missing listener is a warning: wiring still
// writes the Traefik config, which takes effect once Traefik starts.
func preflightIngress(opts Options) Check {
	const name = "Ingress (Traefik)"
	ip := strings.TrimSpace(opts.IngressIP)
	if ip == "" {
		return Check{Name: name, Status: CheckFail,
			Detail: "no ingress IP",
			Hint:   "set [traefik] ingress_ip (defaults to the Proxmox host)"}
	}
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(ip, "80"), 2*time.Second)
	if err != nil {
		return Check{Name: name, Status: CheckWarn,
			Detail: fmt.Sprintf("%s: nothing on :80", ip),
			Hint:   "install the traefik formula from Orch → Bootstrap, or set [traefik] ingress_ip"}
	}
	_ = conn.Close()
	return Check{Name: name, Status: CheckOK,
		Detail: fmt.Sprintf("%s:80 listening", ip)}
}

// preflightCerts checks the step-ca ACME endpoint used for automatic TLS
// certificates. Missing or unreachable step-ca is a warning: services still
// get DNS + routes, just without automatic certs.
func preflightCerts(ctx context.Context, ca *api.StepCAClient, cfg *config.Config) Check {
	const name = "Certs (step-ca)"
	acmeURL := ""
	if cfg != nil {
		acmeURL = cfg.StepCA.ACMEEndpoint()
	}
	if acmeURL == "" {
		return Check{Name: name, Status: CheckWarn,
			Detail: "no ACME endpoint — services get default certs",
			Hint:   "configure [stepca] url + acme_provisioner, or provision the certs formula from Orch → Bootstrap"}
	}
	// Probe the ACME directory directly: any HTTP response means the
	// endpoint is alive (the directory itself returns 200 JSON).
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, acmeURL, nil)
	if err != nil {
		return Check{Name: name, Status: CheckWarn,
			Detail: fmt.Sprintf("bad ACME url: %v", err),
			Hint:   "fix [stepca] acme_url"}
	}
	httpClient := &http.Client{Timeout: 3 * time.Second}
	resp, err := httpClient.Do(req)
	if err != nil {
		if ca != nil {
			// Fall back to the client's own health probe (handles pinned
			// roots and insecure mode the plain probe cannot).
			if perr := ca.Ping(ctx); perr == nil {
				return Check{Name: name, Status: CheckOK, Detail: "step-ca healthy (client probe)"}
			}
		}
		return Check{Name: name, Status: CheckWarn,
			Detail: fmt.Sprintf("ACME endpoint unreachable: %v", err),
			Hint:   "check [stepca] url and that step-ca is running"}
	}
	_ = resp.Body.Close()
	return Check{Name: name, Status: CheckOK,
		Detail: fmt.Sprintf("ACME directory reachable (%s)", resp.Status)}
}
