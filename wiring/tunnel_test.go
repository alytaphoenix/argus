package wiring

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
)

func TestTunnelFromConfigDefaults(t *testing.T) {
	cfg := &config.Config{}
	cfg.Globals.Domain = "home.arpa"
	cfg.Salt.MasterMinion = "master"
	cfg.Tunnel.TunnelID = "abc-123"

	o := TunnelFromConfig(cfg, cfg.Salt.MasterMinion, cfg.Globals.Domain)
	if o.Node != "master" {
		t.Errorf("Node = %q, want master minion fallback", o.Node)
	}
	if o.Domain != "home.arpa" {
		t.Errorf("Domain = %q, want globals.domain fallback", o.Domain)
	}
	if !o.Enabled() {
		t.Error("Enabled() = false with tunnel_id set")
	}

	// Explicit overrides win.
	cfg.Tunnel.Node = "edge"
	cfg.Tunnel.Domain = "example.com"
	o = TunnelFromConfig(cfg, "master", "home.arpa")
	if o.Node != "edge" || o.Domain != "example.com" {
		t.Errorf("overrides ignored: %+v", o)
	}

	// No tunnel_id → not enabled.
	cfg.Tunnel.TunnelID = ""
	if TunnelFromConfig(cfg, "master", "home.arpa").Enabled() {
		t.Error("Enabled() = true without tunnel_id")
	}
}

func TestPublicHostname(t *testing.T) {
	withDomain := TunnelOptions{TunnelID: "abc", Domain: "home.arpa"}
	if got := withDomain.PublicHostname("sonarr"); got != "sonarr.home.arpa" {
		t.Errorf("PublicHostname = %q, want sonarr.home.arpa", got)
	}
	noDomain := TunnelOptions{TunnelID: "abc-123"}
	if got := noDomain.PublicHostname("sonarr"); got != "sonarr.abc-123.cfargotunnel.com" {
		t.Errorf("PublicHostname = %q, want cfargotunnel.com fallback", got)
	}
}

func TestTunnelConfigYAML(t *testing.T) {
	o := TunnelOptions{TunnelID: "abc-123", Domain: "home.arpa", CredentialsFile: "/etc/cloudflared/creds.json"}
	services := []db.Service{
		{Name: "Sonarr", Host: "192.168.1.20", Port: 8989, Scheme: "http", Enabled: true, Tunnel: true},
		{Name: "Radarr", Host: "192.168.1.21", Port: 7878, Scheme: "http", Enabled: true, Tunnel: true},
		{Name: "Internal", Host: "192.168.1.22", Port: 9000, Scheme: "http", Enabled: true, Tunnel: false},
		{Name: "Offline", Host: "192.168.1.23", Port: 9001, Scheme: "http", Enabled: false, Tunnel: true},
		{Name: "Postgres", Host: "192.168.1.24", Port: 5432, Scheme: "tcp", Enabled: true, Tunnel: true},
	}
	got := TunnelConfigYAML(services, o)

	for _, want := range []string{
		"tunnel: abc-123",
		"credentials-file: /etc/cloudflared/creds.json",
		"  - hostname: sonarr.home.arpa\n    service: http://192.168.1.20:8989",
		"  - hostname: radarr.home.arpa\n    service: http://192.168.1.21:7878",
		"  - service: http_status:404",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("TunnelConfigYAML missing %q:\n%s", want, got)
		}
	}
	// Non-http schemes fall back to http for the tunnel backend.
	if !strings.Contains(got, "service: http://192.168.1.24:5432") {
		t.Errorf("tcp scheme should fall back to http:\n%s", got)
	}
	// Untunneled and disabled services must not appear.
	for _, unwanted := range []string{"Internal", "internal", "Offline", "offline", "192.168.1.22", "192.168.1.23"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("TunnelConfigYAML must not contain %q:\n%s", unwanted, got)
		}
	}
	// Rules are sorted by service name: radarr before sonarr.
	if strings.Index(got, "radarr") > strings.Index(got, "sonarr") {
		t.Errorf("ingress rules not sorted:\n%s", got)
	}
}

// fakeSaltCmd runs a fake salt-api that records cmd.run invocations and
// answers them with the given output per minion.
func fakeSaltCmd(t *testing.T, output string, recorded *[]string) *httptest.Server {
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
		if body[0]["fun"] == "cmd.run" {
			args, _ := body[0]["arg"].([]any)
			if len(args) > 0 {
				*recorded = append(*recorded, args[0].(string))
			}
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"return": []map[string]any{{"edge": output}},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newTunnelTestClient(t *testing.T, srv *httptest.Server) *api.SaltClient {
	t.Helper()
	client, err := api.NewSaltClient(config.SaltConfig{URL: srv.URL, Username: "u", Password: "p"})
	if err != nil {
		t.Fatalf("NewSaltClient: %v", err)
	}
	return client
}

func TestApplyTunnelNoopWhenUnconfigured(t *testing.T) {
	var recorded []string
	srv := fakeSaltCmd(t, "ok", &recorded)
	client := newTunnelTestClient(t, srv)

	// No tunnel configured → no-op, no salt calls.
	err := ApplyTunnel(context.Background(), client, []db.Service{
		{Name: "Sonarr", Host: "10.0.0.1", Port: 8989, Enabled: true, Tunnel: true},
	}, TunnelOptions{}, "master")
	if err != nil {
		t.Fatalf("ApplyTunnel unconfigured: %v", err)
	}
	if len(recorded) != 0 {
		t.Errorf("expected no salt calls, got %v", recorded)
	}

	// Configured but nothing flagged → no-op.
	err = ApplyTunnel(context.Background(), client, []db.Service{
		{Name: "Sonarr", Host: "10.0.0.1", Port: 8989, Enabled: true, Tunnel: false},
	}, TunnelOptions{TunnelID: "abc", Node: "edge"}, "master")
	if err != nil {
		t.Fatalf("ApplyTunnel nothing flagged: %v", err)
	}
	if len(recorded) != 0 {
		t.Errorf("expected no salt calls, got %v", recorded)
	}
}

func TestApplyTunnelWritesConfigAndRestarts(t *testing.T) {
	var recorded []string
	srv := fakeSaltCmd(t, "ok", &recorded)
	client := newTunnelTestClient(t, srv)

	services := []db.Service{
		{Name: "Sonarr", Host: "192.168.1.20", Port: 8989, Scheme: "http", Enabled: true, Tunnel: true},
	}
	o := TunnelOptions{TunnelID: "abc-123", Node: "edge", Domain: "home.arpa"}
	if err := ApplyTunnel(context.Background(), client, services, o, "master"); err != nil {
		t.Fatalf("ApplyTunnel: %v", err)
	}
	if len(recorded) != 3 {
		t.Fatalf("expected 3 salt calls (write + chown + restart), got %d: %v", len(recorded), recorded)
	}
	// First call writes the config via base64; decode and verify content.
	writeCmd := recorded[0]
	if !strings.Contains(writeCmd, DefaultTunnelConfigPath) {
		t.Errorf("write command missing config path: %s", writeCmd)
	}
	var encoded string
	for _, part := range strings.Split(writeCmd, "'") {
		if dec, err := base64.StdEncoding.DecodeString(part); err == nil && strings.Contains(string(dec), "ingress:") {
			encoded = string(dec)
		}
	}
	if encoded == "" {
		t.Fatalf("could not find base64 config in write command: %s", writeCmd)
	}
	if !strings.Contains(encoded, "hostname: sonarr.home.arpa") || !strings.Contains(encoded, "tunnel: abc-123") {
		t.Errorf("written config missing expected rules:\n%s", encoded)
	}
	if !strings.Contains(recorded[1], "chown") {
		t.Errorf("second call should chown config dir for container user, got: %s", recorded[1])
	}
	if !strings.Contains(recorded[2], "docker restart cloudflared") {
		t.Errorf("third call should restart cloudflared, got: %s", recorded[2])
	}
}

func TestApplyTunnelRequiresAbsolutePath(t *testing.T) {
	var recorded []string
	srv := fakeSaltCmd(t, "ok", &recorded)
	client := newTunnelTestClient(t, srv)
	o := TunnelOptions{TunnelID: "abc", Node: "edge", ConfigPath: "relative/path.yml"}
	err := ApplyTunnel(context.Background(), client, []db.Service{
		{Name: "Sonarr", Host: "10.0.0.1", Port: 8989, Enabled: true, Tunnel: true},
	}, o, "master")
	if err == nil || !strings.Contains(err.Error(), "absolute") {
		t.Errorf("expected absolute-path error, got %v", err)
	}
}

func TestTunnelStatus(t *testing.T) {
	var recorded []string
	srv := fakeSaltCmd(t, "edge: running", &recorded)
	client := newTunnelTestClient(t, srv)

	ok, detail := TunnelStatus(context.Background(), client,
		TunnelOptions{TunnelID: "abc", Node: "edge"}, "master")
	if !ok || !strings.Contains(detail, "running") {
		t.Errorf("TunnelStatus = %v, %q; want ok+running", ok, detail)
	}

	// Not configured → ok with "not configured" detail, no salt calls.
	before := len(recorded)
	ok, detail = TunnelStatus(context.Background(), client, TunnelOptions{}, "master")
	if !ok || detail != "not configured" {
		t.Errorf("TunnelStatus unconfigured = %v, %q", ok, detail)
	}
	if len(recorded) != before {
		t.Error("unconfigured TunnelStatus should not call salt")
	}
}

func TestPreflightTunnelCheck(t *testing.T) {
	var recorded []string
	saltSrv := fakeSaltCmd(t, "edge: running", &recorded)
	cfg := testCfg()
	cfg.Salt.URL = saltSrv.URL
	cfg.Tunnel.TunnelID = "abc-123"
	cfg.Tunnel.Node = "edge"

	client := newTunnelTestClient(t, saltSrv)
	rep := Preflight(context.Background(), client, nil, nil, cfg)
	c := findCheck(rep, "Tunnel (cloudflared)")
	if c == nil {
		t.Fatal("configured tunnel must add a preflight check")
	}
	if c.Status != CheckOK {
		t.Errorf("Tunnel check status = %v, want OK (detail %q)", c.Status, c.Detail)
	}

	// Without a tunnel configured there is no tunnel row at all.
	cfg.Tunnel.TunnelID = ""
	rep = Preflight(context.Background(), client, nil, nil, cfg)
	if findCheck(rep, "Tunnel (cloudflared)") != nil {
		t.Error("unconfigured tunnel must not add a preflight check")
	}
}

func TestFromConfigPopulatesTunnel(t *testing.T) {
	cfg := testCfg()
	cfg.Tunnel.TunnelID = "abc-123"
	o := FromConfig(cfg)
	if !o.Tunnel.Enabled() {
		t.Error("FromConfig must populate Options.Tunnel")
	}
	if o.Tunnel.Node != cfg.Salt.MasterMinion {
		t.Errorf("Tunnel.Node = %q, want master minion %q", o.Tunnel.Node, cfg.Salt.MasterMinion)
	}
	if o.Tunnel.Domain != cfg.Globals.Domain {
		t.Errorf("Tunnel.Domain = %q, want %q", o.Tunnel.Domain, cfg.Globals.Domain)
	}
}
