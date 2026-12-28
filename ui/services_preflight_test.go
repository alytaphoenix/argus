package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
	"github.com/alytaphoenix/argus/wiring"
)

// newPreflightTestModel builds a ServicesModel with fake base-service
// clients. saltOnline controls whether the master minion answers ping;
// withDNS controls whether Technitium is configured and hosts the zone.
func newPreflightTestModel(t *testing.T, saltOnline, withDNS bool) ServicesModel {
	t.Helper()

	cfg := config.Config{Host: "https://pve.example.com:8006"}
	cfg.Globals.Domain = "homelab.local"
	cfg.Salt.MasterMinion = "master"

	var saltClient *api.SaltClient
	var dnsClient *api.TechnitiumClient

	// Salt fake: login + test.ping.
	saltMux := http.NewServeMux()
	saltMux.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"return": []map[string]any{{"token": "tok", "expire": 9999999999.0}},
		})
	})
	saltMux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var body []map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if body[0]["fun"] == "test.ping" {
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"return": []map[string]any{{"master": saltOnline}},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	saltSrv := httptest.NewServer(saltMux)
	t.Cleanup(saltSrv.Close)
	cfg.Salt.URL = saltSrv.URL
	saltClient, _ = api.NewSaltClient(cfg.Salt)

	if withDNS {
		dnsMux := http.NewServeMux()
		dnsMux.HandleFunc("/api/user/login", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		})
		dnsMux.HandleFunc("/api/zones/list", func(w http.ResponseWriter, _ *http.Request) {
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"response": map[string]any{"zones": []map[string]any{
					{"name": "homelab.local", "type": "Primary", "disabled": false},
				}},
			})
		})
		dnsSrv := httptest.NewServer(dnsMux)
		t.Cleanup(dnsSrv.Close)
		cfg.Technitium.URL = dnsSrv.URL
		cfg.Technitium.Token = "tok"
		dnsClient = api.NewTechnitiumClient(cfg.Technitium)
	}

	m := NewServicesModel(dnsClient, nil, nil, nil, nil, cfg, db.AppSettings{}, saltClient)
	m.width, m.height = 100, 40
	return m
}

func TestWireAllBlockedWhenBaseServicesDontFit(t *testing.T) {
	// Salt master offline → preflight fails → W must not apply anything.
	m := newPreflightTestModel(t, false, true)

	msg := m.wireAllCmd()()
	pm, ok := msg.(svcPreflightMsg)
	if !ok {
		t.Fatalf("wireAll with failing preflight produced %T, want svcPreflightMsg", msg)
	}
	if !pm.blocked {
		t.Error("blocked flag should be set when preflight fails")
	}
	if pm.report.Ready() {
		t.Error("report should not be ready with an offline master")
	}

	// The model surfaces the report as an overlay.
	next, _ := m.Update(pm)
	m = next
	if !m.showPreflight {
		t.Error("blocked wire-all should open the preflight overlay")
	}
	if m.preflight == nil {
		t.Error("preflight report should be stored on the model")
	}
}

func TestWireAllAppliesWhenBaseServicesFit(t *testing.T) {
	// Everything fits except step-ca (warn only) → W applies wiring.
	// wiring.Apply will fail at the salt WriteFile step (fake server 404s),
	// which still proves the preflight gate opened and apply was attempted.
	m := newPreflightTestModel(t, true, true)

	msg := m.wireAllCmd()()
	if pm, ok := msg.(svcPreflightMsg); ok && pm.blocked {
		t.Fatalf("wire-all should not be blocked when base services fit: %+v", pm.report.Checks)
	}
	applied, ok := msg.(svcWiringAppliedMsg)
	if !ok {
		t.Fatalf("wireAll produced %T, want svcWiringAppliedMsg", msg)
	}
	// The fake salt server 404s file writes, so apply fails — but with a
	// wiring error, not a preflight block. That proves the gate opened.
	if applied.err == nil {
		t.Error("expected the fake salt server to reject the wiring apply")
	}
	if strings.Contains(applied.err.Error(), "preflight") {
		t.Errorf("error should be from wiring.Apply, not the preflight gate: %v", applied.err)
	}
}

func TestPreflightMsgUpdatesModel(t *testing.T) {
	m := newPreflightTestModel(t, true, true)
	m.preflightLoading = true

	report := wiring.Report{Checks: []wiring.Check{
		{Name: "Salt master", Status: wiring.CheckOK, Detail: "online"},
	}}
	next, _ := m.Update(svcPreflightMsg{report: report})
	m = next
	if m.preflight == nil {
		t.Fatal("preflight report not stored")
	}
	if m.preflightLoading {
		t.Error("loading flag should clear on result")
	}
	if banner := m.baseBanner(); !strings.Contains(banner, "salt") {
		t.Errorf("banner should mention the check: %q", banner)
	}
}

func TestPreflightKeyOpensOverlay(t *testing.T) {
	m := newPreflightTestModel(t, true, true)
	next, cmd := m.handleKey(keyMsg("P"))
	m = next
	if !m.showPreflight {
		t.Error("P should open the preflight overlay")
	}
	if cmd == nil {
		t.Error("P should re-run the preflight")
	}
	if !m.capturesKeys() {
		t.Error("overlay must capture the keyboard")
	}

	// esc closes.
	next, _ = m.handleKey(keyMsg("esc"))
	m = next
	if m.showPreflight {
		t.Error("esc should close the overlay")
	}
}

func TestWireAllKeyArmsConfirm(t *testing.T) {
	m := newPreflightTestModel(t, true, true)
	next, _ := m.handleKey(keyMsg("W"))
	m = next
	if m.svcConfirmAction != "wireAll" {
		t.Errorf("svcConfirmAction = %q, want wireAll", m.svcConfirmAction)
	}
	// enter must not confirm (uniform rule).
	next, _ = m.handleKey(keyMsg("enter"))
	m = next
	if m.svcConfirmAction != "" {
		t.Error("enter must cancel the wire-all confirm")
	}
	// Re-arm and confirm with y → cmd fires.
	next, _ = m.handleKey(keyMsg("W"))
	m = next
	next, cmd := m.handleKey(keyMsg("y"))
	m = next
	if cmd == nil {
		t.Error("y should fire the wire-all cmd")
	}
}

func TestBaseBannerRendersStatuses(t *testing.T) {
	m := ServicesModel{}
	if got := m.baseBanner(); got != "" {
		t.Errorf("banner with no report and not loading = %q, want empty", got)
	}
	m.preflightLoading = true
	if got := m.baseBanner(); !strings.Contains(got, "checking") {
		t.Errorf("loading banner = %q", got)
	}
	report := wiring.Report{Checks: []wiring.Check{
		{Name: "Salt master", Status: wiring.CheckOK, Detail: "online"},
		{Name: "DNS (Technitium)", Status: wiring.CheckFail, Detail: "no zone", Hint: "create zone"},
	}}
	m.preflight = &report
	m.preflightLoading = false
	banner := m.baseBanner()
	if !strings.Contains(banner, "P for what to fix") {
		t.Errorf("failing banner should point at P: %q", banner)
	}
	report.Checks[1].Status = wiring.CheckOK
	m.preflight = &report
	if banner := m.baseBanner(); !strings.Contains(banner, "W wires") {
		t.Errorf("ready banner should advertise W: %q", banner)
	}
}
