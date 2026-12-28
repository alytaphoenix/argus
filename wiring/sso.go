package wiring

import (
	"strings"

	"github.com/alytaphoenix/argus/config"
)

// SSOMiddlewareName is the Traefik middleware argus defines for forward-auth.
const SSOMiddlewareName = "sso-auth"

// SSOOptions describes the forward-auth provider protecting services.
type SSOOptions struct {
	URL    string // provider internal address (e.g. http://192.168.0.42:9091)
	Portal string // public login URL users are redirected to
	Domain string // session cookie domain
}

// SSOFromConfig builds SSO options from the loaded configuration.
func SSOFromConfig(cfg *config.Config, globalDomain string) SSOOptions {
	if cfg == nil {
		return SSOOptions{}
	}
	domain := strings.TrimSpace(cfg.SSO.Domain)
	if domain == "" {
		domain = globalDomain
	}
	portal := strings.TrimSpace(cfg.SSO.Portal)
	if portal == "" && domain != "" {
		portal = "https://auth." + domain
	}
	return SSOOptions{
		URL:    strings.TrimSpace(cfg.SSO.URL),
		Portal: portal,
		Domain: domain,
	}
}

// Enabled reports whether SSO is configured.
func (o SSOOptions) Enabled() bool { return strings.TrimSpace(o.URL) != "" }

// VerifyURL returns the forward-auth verification address Traefik calls:
// <url>/api/verify?rd=<portal>. Empty when SSO is not configured.
func (o SSOOptions) VerifyURL() string {
	if !o.Enabled() {
		return ""
	}
	url := strings.TrimRight(strings.TrimSpace(o.URL), "/")
	if o.Portal == "" {
		return url + "/api/verify"
	}
	return url + "/api/verify?rd=" + o.Portal
}
