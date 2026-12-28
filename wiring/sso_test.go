package wiring

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
)

func TestSSOFromConfigDefaults(t *testing.T) {
	cfg := &config.Config{}
	cfg.Globals.Domain = "home.arpa"
	cfg.SSO.URL = "http://192.168.0.42:9091"

	o := SSOFromConfig(cfg, cfg.Globals.Domain)
	if !o.Enabled() {
		t.Error("Enabled() = false with url set")
	}
	if o.Domain != "home.arpa" {
		t.Errorf("Domain = %q, want globals.domain fallback", o.Domain)
	}
	if o.Portal != "https://auth.home.arpa" {
		t.Errorf("Portal = %q, want https://auth.<domain> default", o.Portal)
	}

	// Explicit overrides win.
	cfg.SSO.Portal = "https://login.example.com"
	cfg.SSO.Domain = "example.com"
	o = SSOFromConfig(cfg, "home.arpa")
	if o.Portal != "https://login.example.com" || o.Domain != "example.com" {
		t.Errorf("overrides ignored: %+v", o)
	}

	// No URL → disabled.
	cfg.SSO.URL = ""
	if SSOFromConfig(cfg, "home.arpa").Enabled() {
		t.Error("Enabled() = true without url")
	}
}

func TestSSOVerifyURL(t *testing.T) {
	o := SSOOptions{URL: "http://10.0.0.5:9091/", Portal: "https://auth.home.arpa"}
	want := "http://10.0.0.5:9091/api/verify?rd=https://auth.home.arpa"
	if got := o.VerifyURL(); got != want {
		t.Errorf("VerifyURL = %q, want %q", got, want)
	}
	// Trailing slash trimmed; no portal → plain verify endpoint.
	o = SSOOptions{URL: "http://10.0.0.5:9091/"}
	if got := o.VerifyURL(); got != "http://10.0.0.5:9091/api/verify" {
		t.Errorf("VerifyURL without portal = %q", got)
	}
	// Disabled → empty.
	if got := (SSOOptions{}).VerifyURL(); got != "" {
		t.Errorf("VerifyURL disabled = %q, want empty", got)
	}
}

func TestPillarDataIncludesSSO(t *testing.T) {
	opts := Options{
		Domain:    "home.arpa",
		IngressIP: "192.168.0.42",
		SSO:       SSOOptions{URL: "http://192.168.0.42:9091", Portal: "https://auth.home.arpa"},
	}
	services := []db.Service{
		{Name: "Sonarr", Host: "192.168.0.101", Port: 8989, Scheme: "http", Enabled: true, SSO: true},
		{Name: "Radarr", Host: "192.168.0.101", Port: 7878, Scheme: "http", Enabled: true, SSO: false},
		{Name: "Postgres", Host: "192.168.0.20", Port: 5432, Scheme: "tcp", Enabled: true, SSO: true}, // tcp: no forward-auth
	}
	data := PillarData(services, opts)

	if got := data["sso_verify_url"]; got != "http://192.168.0.42:9091/api/verify?rd=https://auth.home.arpa" {
		t.Errorf("sso_verify_url = %v", got)
	}
	svcs := data["services"].(map[string]interface{})
	sonarr := svcs["sonarr"].(map[string]interface{})
	if sonarr["sso"] != true {
		t.Errorf("sonarr sso = %v, want true", sonarr["sso"])
	}
	radarr := svcs["radarr"].(map[string]interface{})
	if radarr["sso"] != false {
		t.Errorf("radarr sso = %v, want false", radarr["sso"])
	}
	postgres := svcs["postgres"].(map[string]interface{})
	if postgres["sso"] != false {
		t.Errorf("tcp service must not get forward-auth, sso = %v", postgres["sso"])
	}

	// SSO disabled → no verify URL and no service flagged.
	opts.SSO = SSOOptions{}
	data = PillarData(services, opts)
	if data["sso_verify_url"] != "" {
		t.Errorf("disabled SSO must produce empty verify url, got %v", data["sso_verify_url"])
	}
	svcs = data["services"].(map[string]interface{})
	if svcs["sonarr"].(map[string]interface{})["sso"] != false {
		t.Error("disabled SSO must clear per-service flags")
	}
}

func TestPillarTextIncludesSSO(t *testing.T) {
	opts := Options{
		Domain:    "home.arpa",
		IngressIP: "192.168.0.42",
		SSO:       SSOOptions{URL: "http://192.168.0.42:9091", Portal: "https://auth.home.arpa"},
	}
	got := Pillar([]db.Service{
		{Name: "Sonarr", Host: "192.168.0.101", Port: 8989, Scheme: "http", Enabled: true, SSO: true},
	}, opts)
	for _, want := range []string{
		`sso_verify_url: "http://192.168.0.42:9091/api/verify?rd=https://auth.home.arpa"`,
		"    sso: true",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("Pillar missing %q:\n%s", want, got)
		}
	}
}

// TestWiringTemplateSSOBlocks source-scans the Jinja template for the SSO
// middleware file and router middleware attachment.
func TestWiringTemplateSSOBlocks(t *testing.T) {
	tmpl := api.WiringStateTemplate
	for _, want := range []string{
		"sso_verify       = pillar.get('sso_verify_url', '')",
		"sso-auth.yml",
		"forwardAuth:",
		"address: \"{{ sso_verify }}\"",
		"middlewares:\n                - sso-auth@file",
		"svc.get('sso', false) and sso_verify",
	} {
		if !strings.Contains(tmpl, want) {
			t.Errorf("WiringStateTemplate missing %q", want)
		}
	}
}

func TestFromConfigPopulatesSSO(t *testing.T) {
	cfg := testCfg()
	cfg.SSO.URL = "http://192.168.0.42:9091"
	o := FromConfig(cfg)
	if !o.SSO.Enabled() {
		t.Error("FromConfig must populate Options.SSO")
	}
	if o.SSO.Domain != cfg.Globals.Domain {
		t.Errorf("SSO.Domain = %q, want %q", o.SSO.Domain, cfg.Globals.Domain)
	}
}

func TestPreflightSSOCheck(t *testing.T) {
	// Healthy provider.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/health" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer srv.Close()

	cfg := testCfg()
	cfg.SSO.URL = srv.URL
	rep := Preflight(context.Background(), nil, nil, nil, cfg)
	c := findCheck(rep, "SSO (forward-auth)")
	if c == nil {
		t.Fatal("configured SSO must add a preflight check")
	}
	if c.Status != CheckOK {
		t.Errorf("SSO check = %v, want OK (detail %q)", c.Status, c.Detail)
	}

	// Unreachable provider → warn, not fail (wiring still proceeds).
	cfg.SSO.URL = "http://127.0.0.1:1"
	rep = Preflight(context.Background(), nil, nil, nil, cfg)
	c = findCheck(rep, "SSO (forward-auth)")
	if c == nil || c.Status != CheckWarn {
		t.Errorf("unreachable provider should warn, got %+v", c)
	}
	// A report containing only this warning must still be Ready.
	if c != nil && !(Report{Checks: []Check{*c}}).Ready() {
		t.Error("SSO warning must not block Ready()")
	}

	// Not configured → no row.
	cfg.SSO.URL = ""
	rep = Preflight(context.Background(), nil, nil, nil, cfg)
	if findCheck(rep, "SSO (forward-auth)") != nil {
		t.Error("unconfigured SSO must not add a preflight check")
	}
}
