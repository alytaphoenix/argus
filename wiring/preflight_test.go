package wiring

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
)

// fakeSaltMaster answers login and test.ping for the master minion.
func fakeSaltMaster(t *testing.T, online bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"return": []map[string]any{{"token": "tok", "expire": 9999999999.0}},
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var body []map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if body[0]["fun"] == "test.ping" {
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"return": []map[string]any{{"master": online}},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// fakeTechnitium answers the ping probe and zone list.
func fakeTechnitium(t *testing.T, zones []string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized) // reachable is enough for Ping
	})
	mux.HandleFunc("/api/zones/list", func(w http.ResponseWriter, _ *http.Request) {
		var zs []map[string]any
		for _, z := range zones {
			zs = append(zs, map[string]any{"name": z, "type": "Primary", "disabled": false})
		}
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"response": map[string]any{"zones": zs},
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func testCfg() *config.Config {
	cfg := &config.Config{Host: "https://pve.example.com:8006"}
	cfg.Globals.Domain = "homelab.local"
	cfg.Salt.MasterMinion = "master"
	cfg.Salt.URL = "http://salt.invalid:8000" // replaced per-test
	cfg.Technitium.URL = "http://dns.invalid:5380"
	cfg.Technitium.Token = "tok"
	cfg.Traefik.IngressIP = "127.0.0.1"
	return cfg
}

func findCheck(r Report, name string) *Check {
	for i := range r.Checks {
		if r.Checks[i].Name == name {
			return &r.Checks[i]
		}
	}
	return nil
}

func TestPreflightAllFit(t *testing.T) {
	saltSrv := fakeSaltMaster(t, true)
	dnsSrv := fakeTechnitium(t, []string{"homelab.local"})
	// Ingress: something listening on 127.0.0.1:80 is environment-dependent,
	// so point the ingress at the test server's own port via a listener.
	ingress := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {}))
	t.Cleanup(ingress.Close)
	ingressIP := strings.TrimPrefix(ingress.URL, "http://")

	// ACME endpoint: any HTTP server works for the reachability probe.
	acme := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(acme.Close)

	cfg := testCfg()
	cfg.Salt.URL = saltSrv.URL
	cfg.Technitium.URL = dnsSrv.URL
	cfg.Traefik.IngressIP = ingressIP
	cfg.StepCA.ACMEURL = acme.URL

	saltClient, err := api.NewSaltClient(cfg.Salt)
	if err != nil {
		t.Fatalf("salt client: %v", err)
	}
	dnsClient := api.NewTechnitiumClient(cfg.Technitium)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	report := Preflight(ctx, saltClient, dnsClient, nil, cfg)

	for _, c := range report.Checks {
		if c.Status == CheckFail {
			t.Errorf("check %q failed unexpectedly: %s (%s)", c.Name, c.Detail, c.Hint)
		}
	}
	if !report.Ready() {
		t.Error("report should be ready when all base services fit")
	}
	if c := findCheck(report, "Salt master"); c == nil || c.Status != CheckOK {
		t.Errorf("salt master check = %+v", c)
	}
	if c := findCheck(report, "DNS (Technitium)"); c == nil || c.Status != CheckOK {
		t.Errorf("dns check = %+v", c)
	}
	if c := findCheck(report, "Certs (step-ca)"); c == nil || c.Status != CheckOK {
		t.Errorf("certs check = %+v", c)
	}
}

func TestPreflightMissingEverything(t *testing.T) {
	cfg := &config.Config{} // nothing configured
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	report := Preflight(ctx, nil, nil, nil, cfg)

	if report.Ready() {
		t.Error("empty config must not be ready")
	}
	for _, name := range []string{"Salt master", "Domain", "DNS (Technitium)"} {
		c := findCheck(report, name)
		if c == nil {
			t.Errorf("missing check %q", name)
			continue
		}
		if c.Status != CheckFail {
			t.Errorf("check %q = %v, want fail", name, c.Status)
		}
		if c.Hint == "" {
			t.Errorf("check %q has no fix hint", name)
		}
	}
	// Certs and ingress degrade to warnings, not failures.
	if c := findCheck(report, "Certs (step-ca)"); c == nil || c.Status != CheckWarn {
		t.Errorf("certs check = %+v, want warn", c)
	}
}

func TestPreflightSaltMasterOffline(t *testing.T) {
	saltSrv := fakeSaltMaster(t, false) // minion does not answer
	dnsSrv := fakeTechnitium(t, []string{"homelab.local"})

	cfg := testCfg()
	cfg.Salt.URL = saltSrv.URL
	cfg.Technitium.URL = dnsSrv.URL

	saltClient, _ := api.NewSaltClient(cfg.Salt)
	dnsClient := api.NewTechnitiumClient(cfg.Technitium)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	report := Preflight(ctx, saltClient, dnsClient, nil, cfg)

	c := findCheck(report, "Salt master")
	if c == nil || c.Status != CheckFail {
		t.Errorf("salt master check = %+v, want fail for offline minion", c)
	}
	if report.Ready() {
		t.Error("offline master must block readiness")
	}
}

func TestPreflightDNSZoneMissing(t *testing.T) {
	saltSrv := fakeSaltMaster(t, true)
	dnsSrv := fakeTechnitium(t, []string{"other.local"}) // wrong zone

	cfg := testCfg()
	cfg.Salt.URL = saltSrv.URL
	cfg.Technitium.URL = dnsSrv.URL

	saltClient, _ := api.NewSaltClient(cfg.Salt)
	dnsClient := api.NewTechnitiumClient(cfg.Technitium)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	report := Preflight(ctx, saltClient, dnsClient, nil, cfg)

	c := findCheck(report, "DNS (Technitium)")
	if c == nil || c.Status != CheckFail {
		t.Errorf("dns check = %+v, want fail for missing zone", c)
	}
	if c != nil && !strings.Contains(c.Hint, "homelab.local") {
		t.Errorf("hint should name the missing zone: %q", c.Hint)
	}
}

func TestPreflightNoStepCAIsWarnNotFail(t *testing.T) {
	saltSrv := fakeSaltMaster(t, true)
	dnsSrv := fakeTechnitium(t, []string{"homelab.local"})

	cfg := testCfg()
	cfg.Salt.URL = saltSrv.URL
	cfg.Technitium.URL = dnsSrv.URL
	// No [stepca] configured.

	saltClient, _ := api.NewSaltClient(cfg.Salt)
	dnsClient := api.NewTechnitiumClient(cfg.Technitium)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	report := Preflight(ctx, saltClient, dnsClient, nil, cfg)

	c := findCheck(report, "Certs (step-ca)")
	if c == nil || c.Status != CheckWarn {
		t.Errorf("certs check = %+v, want warn (no step-ca)", c)
	}
	// Warnings don't block wiring: DNS + routes still auto-configure.
	if !report.Ready() {
		t.Errorf("report should be ready with only warnings: %+v", report.Checks)
	}
}

func TestReportSummaryAndLines(t *testing.T) {
	r := Report{Checks: []Check{
		{Name: "Salt master", Status: CheckOK, Detail: "online"},
		{Name: "Domain", Status: CheckFail, Detail: "unset", Hint: "set domain"},
	}}
	if r.Ready() {
		t.Error("report with a failure must not be ready")
	}
	if got := r.Summary(); got != "base services 1/2 ready" {
		t.Errorf("Summary = %q", got)
	}
	lines := r.Lines()
	if len(lines) != 2 {
		t.Fatalf("Lines = %d, want 2", len(lines))
	}
	if !strings.Contains(lines[1], "set domain") {
		t.Errorf("failing check line should include the hint: %q", lines[1])
	}
}

func TestPingMinion(t *testing.T) {
	srv := fakeSaltMaster(t, true)
	client, err := api.NewSaltClient(config.SaltConfig{URL: srv.URL, Username: "u", Password: "p"})
	if err != nil {
		t.Fatalf("NewSaltClient: %v", err)
	}
	ok, err := client.PingMinion(context.Background(), "master")
	if err != nil {
		t.Fatalf("PingMinion: %v", err)
	}
	if !ok {
		t.Error("PingMinion = false, want true for online master")
	}
	ok, err = client.PingMinion(context.Background(), "ghost")
	if err != nil {
		t.Fatalf("PingMinion ghost: %v", err)
	}
	if ok {
		t.Error("PingMinion = true for unknown minion, want false")
	}
}

// TestPreflightDNSAuthFailure verifies a reachable server with a bad token
// fails with an auth hint (not an "unreachable" hint).
func TestPreflightDNSAuthFailure(t *testing.T) {
	saltSrv := fakeSaltMaster(t, true)
	// Technitium that answers ping (401) but rejects the token on zones list.
	dnsMux := http.NewServeMux()
	dnsMux.HandleFunc("/api/user/login", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	dnsMux.HandleFunc("/api/zones/list", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"status":       "error",
			"errorMessage": "Invalid token",
		})
	})
	dnsSrv := httptest.NewServer(dnsMux)
	t.Cleanup(dnsSrv.Close)

	cfg := testCfg()
	cfg.Salt.URL = saltSrv.URL
	cfg.Technitium.URL = dnsSrv.URL

	saltClient, _ := api.NewSaltClient(cfg.Salt)
	dnsClient := api.NewTechnitiumClient(cfg.Technitium)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	report := Preflight(ctx, saltClient, dnsClient, nil, cfg)

	c := findCheck(report, "DNS (Technitium)")
	if c == nil || c.Status != CheckFail {
		t.Fatalf("dns check = %+v, want fail", c)
	}
	if !strings.Contains(c.Hint, "technitium_token") {
		t.Errorf("auth failure hint should point at the token: %q", c.Hint)
	}
	if strings.Contains(c.Detail, "unreachable") {
		t.Errorf("auth failure must not be reported as unreachable: %q", c.Detail)
	}
}
