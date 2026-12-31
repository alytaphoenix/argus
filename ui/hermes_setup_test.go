package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/config"
	gkr "github.com/alytaphoenix/argus/keyring"
)

// fakeHermes answers /health (optionally requiring a bearer token).
func fakeHermes(t *testing.T, wantKey string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if wantKey != "" && r.Header.Get("Authorization") != "Bearer "+wantKey {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"status": "ok"}) //nolint:errcheck
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func hermesSetupEnv(t *testing.T) (cfgFile string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	cfgFile = t.TempDir() + "/config.toml"
	t.Setenv("ARGUS_CONFIG", cfgFile)
	_ = gkr.Delete(gkr.KeyHermesAPIKey)
	return cfgFile
}

func TestHermesSetupPrefill(t *testing.T) {
	cfg := config.Config{}
	cfg.Hermes.URL = "http://hermes.local:8080"
	cfg.Hermes.SaltTarget = "hermes-minion"
	cfg.Hermes.SignalPhone = "+15555550100"
	cfg.Hermes.Insecure = true

	m := NewHermesSetupModel(cfg)
	if got := m.inputs[hermesSetupFieldURL].Value(); got != "http://hermes.local:8080" {
		t.Errorf("url prefill = %q", got)
	}
	if got := m.inputs[hermesSetupFieldSaltTarget].Value(); got != "hermes-minion" {
		t.Errorf("salt_target prefill = %q", got)
	}
	if got := m.inputs[hermesSetupFieldSignalPhone].Value(); got != "+15555550100" {
		t.Errorf("signal_phone prefill = %q", got)
	}
	if !m.insecure {
		t.Error("insecure prefill should carry cfg.Hermes.Insecure")
	}
	if got := m.inputs[hermesSetupFieldKey].Value(); got != "" {
		t.Errorf("api key must never be prefilled, got %q", got)
	}
}

func TestHermesSetupValidation(t *testing.T) {
	m := NewHermesSetupModel(config.Config{})
	m = m.setFocus(hermesSetupFieldSignalPhone)
	next, cmd := m.Update(keyMsg("enter"))
	m = next
	if cmd != nil {
		t.Error("submit with empty url must not fire a cmd")
	}
	if m.errMsg == "" {
		t.Error("expected a validation error")
	}
}

func TestHermesSetupSubmitSuccess(t *testing.T) {
	cfgFile := hermesSetupEnv(t)
	srv := fakeHermes(t, "secret-key")

	cfg := config.Config{}
	msg := hermesSetupSubmitCmd(cfg, srv.URL, "secret-key", "hermes-minion", "+15555550100", false)()

	res, ok := msg.(hermesSetupResultMsg)
	if !ok {
		t.Fatalf("msg = %T, want hermesSetupResultMsg", msg)
	}
	if res.err != nil {
		t.Fatalf("submit: %v", res.err)
	}

	// Key in Keychain, not in the file.
	if v, err := gkr.Load(gkr.KeyHermesAPIKey); err != nil || v != "secret-key" {
		t.Errorf("keychain hermes_api_key = %q, %v", v, err)
	}
	written, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	content := string(written)
	if strings.Contains(content, "secret-key") {
		t.Error("config file must never contain the hermes api key")
	}
	if !strings.Contains(content, "[hermes]") || !strings.Contains(content, srv.URL) {
		t.Errorf("config missing [hermes] section:\n%s", content)
	}
	if !strings.Contains(content, "hermes-minion") || !strings.Contains(content, "+15555550100") {
		t.Errorf("config missing salt_target/signal_phone:\n%s", content)
	}
	if res.updated.Hermes.APIKey != "secret-key" {
		t.Errorf("updated.APIKey = %q, want secret-key for client rebuild", res.updated.Hermes.APIKey)
	}
}

func TestHermesSetupSubmitNoAuth(t *testing.T) {
	hermesSetupEnv(t)
	srv := fakeHermes(t, "") // no auth required

	// Empty key + no keychain entry: valid when Hermes runs without auth.
	msg := hermesSetupSubmitCmd(config.Config{}, srv.URL, "", "", "", false)()
	res, ok := msg.(hermesSetupResultMsg)
	if !ok || res.err != nil {
		t.Fatalf("msg = %#v, want success without auth", msg)
	}
	if gkr.IsSet(gkr.KeyHermesAPIKey) {
		t.Error("no key entered must not write the keychain")
	}
}

func TestHermesSetupSubmitEmptyKeyUsesKeychain(t *testing.T) {
	hermesSetupEnv(t)
	srv := fakeHermes(t, "existing-key")
	if err := gkr.Save(gkr.KeyHermesAPIKey, "existing-key"); err != nil {
		t.Fatalf("seed keychain: %v", err)
	}

	msg := hermesSetupSubmitCmd(config.Config{}, srv.URL, "", "", "", false)()
	res, ok := msg.(hermesSetupResultMsg)
	if !ok || res.err != nil {
		t.Fatalf("msg = %#v, want success using keychain key", msg)
	}
	if v, _ := gkr.Load(gkr.KeyHermesAPIKey); v != "existing-key" {
		t.Errorf("keychain key = %q, want untouched existing-key", v)
	}
}

func TestHermesSetupSubmitBadURL(t *testing.T) {
	cfgFile := hermesSetupEnv(t)
	srv := fakeHermes(t, "right-key")

	// Wrong key → 401 from /health; root fallback also 401? root returns 200
	// in the fake, so use a server that 401s everything.
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	strict := httptest.NewServer(mux)
	t.Cleanup(strict.Close)
	_ = srv

	msg := hermesSetupSubmitCmd(config.Config{}, strict.URL, "wrong-key", "", "", false)()
	res, ok := msg.(hermesSetupResultMsg)
	if !ok {
		t.Fatalf("msg = %T", msg)
	}
	if res.err == nil {
		t.Fatal("unauthorized hermes must fail the connection test")
	}
	if _, err := os.Stat(cfgFile); !os.IsNotExist(err) {
		t.Error("a failed test must not write a config file")
	}
	if gkr.IsSet(gkr.KeyHermesAPIKey) {
		t.Error("a failed test must not write the keychain")
	}
}

func TestHermesSetupDoneFlow(t *testing.T) {
	// Form-level: result success → done; the Orch model emits hermesSetupDoneMsg.
	m := NewHermesSetupModel(config.Config{})
	next, _ := m.Update(hermesSetupResultMsg{updated: config.Config{}})
	m = next
	if !m.done {
		t.Error("successful result should mark the setup done")
	}

	next, _ = m.Update(keyMsg("esc"))
	m = next
	if !m.cancelled {
		t.Error("esc should cancel")
	}
}
