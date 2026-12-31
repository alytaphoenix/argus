package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/config"
	gkr "github.com/alytaphoenix/argus/keyring"
)

// fakeSaltAPI answers /login and /minions; loginFail simulates bad credentials.
func fakeSaltAPI(t *testing.T, loginFail bool) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) {
		if loginFail {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"return": []map[string]any{{"token": "tok", "expire": 9999999999.0}},
		})
	})
	mux.HandleFunc("/minions", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"return": []map[string]any{{"m1": map[string]any{"osfullname": "Debian"}}},
		})
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// saltSetupEnv isolates HOME, the config file, and the Keychain (mocked
// process-wide by TestMain in credentials_test.go). The mock keychain is
// shared across tests in the package, so the salt key is reset here.
func saltSetupEnv(t *testing.T) (cfgFile string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	cfgFile = filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("ARGUS_CONFIG", cfgFile)
	_ = gkr.Delete(gkr.KeySaltPassword)
	return cfgFile
}

func TestSaltSetupPrefillFromConfig(t *testing.T) {
	cfg := config.Config{Host: "https://pve.example.com:8006"}
	cfg.Salt.URL = "https://salt.example.com:8000"
	cfg.Salt.Username = "saltuser"
	cfg.Salt.Eauth = "ldap"

	m := NewSaltSetupModel(cfg)
	if got := m.inputs[saltSetupFieldURL].Value(); got != "https://salt.example.com:8000" {
		t.Errorf("url prefill = %q, want existing [salt] url", got)
	}
	if got := m.inputs[saltSetupFieldUser].Value(); got != "saltuser" {
		t.Errorf("user prefill = %q, want existing [salt] username", got)
	}
	if got := m.inputs[saltSetupFieldEauth].Value(); got != "ldap" {
		t.Errorf("eauth prefill = %q, want ldap", got)
	}
}

func TestSaltSetupPrefillDerived(t *testing.T) {
	// Nothing configured: URL derives from the Proxmox host, user defaults.
	cfg := config.Config{Host: "https://pve.example.com:8006"}
	m := NewSaltSetupModel(cfg)
	if got := m.inputs[saltSetupFieldURL].Value(); got != "https://pve.example.com:8000" {
		t.Errorf("url prefill = %q, want derived https://pve.example.com:8000", got)
	}
	if got := m.inputs[saltSetupFieldUser].Value(); got != "saltapi" {
		t.Errorf("user prefill = %q, want saltapi", got)
	}
	if got := m.inputs[saltSetupFieldEauth].Value(); got != "pam" {
		t.Errorf("eauth prefill = %q, want pam", got)
	}
}

func TestSaltSetupValidation(t *testing.T) {
	m := NewSaltSetupModel(config.Config{})
	m.inputs[saltSetupFieldURL].SetValue("")
	m.inputs[saltSetupFieldUser].SetValue("")
	m = m.setFocus(saltSetupFieldEauth)
	next, cmd := m.Update(keyMsg("enter"))
	m = next
	if cmd != nil {
		t.Error("submit with empty url/user must not fire a cmd")
	}
	if m.errMsg == "" {
		t.Error("expected a validation error")
	}
	if m.testing {
		t.Error("must not enter testing state with invalid input")
	}
}

func TestSaltSetupSubmitSuccess(t *testing.T) {
	cfgFile := saltSetupEnv(t)
	srv := fakeSaltAPI(t, false)

	cfg := config.Config{Host: "https://pve.example.com:8006"}
	msg := saltSetupSubmitCmd(cfg, srv.URL, "saltapi", "secret-pw", "pam", false)()

	res, ok := msg.(saltSetupResultMsg)
	if !ok {
		t.Fatalf("msg = %T, want saltSetupResultMsg", msg)
	}
	if res.err != nil {
		t.Fatalf("submit: %v", res.err)
	}

	// Password landed in the Keychain, not the file.
	if v, err := gkr.Load(gkr.KeySaltPassword); err != nil || v != "secret-pw" {
		t.Errorf("keychain salt_password = %q, %v; want secret-pw", v, err)
	}
	written, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	content := string(written)
	if strings.Contains(content, "secret-pw") {
		t.Error("config file must never contain the salt password")
	}
	if !strings.Contains(content, "[salt]") || !strings.Contains(content, srv.URL) {
		t.Errorf("config file missing [salt] section with url:\n%s", content)
	}

	// The handed-back config carries the password for the client rebuild.
	if res.updated.Salt.Password != "secret-pw" {
		t.Errorf("updated.Salt.Password = %q, want secret-pw for client rebuild", res.updated.Salt.Password)
	}
	if res.updated.Salt.URL != srv.URL {
		t.Errorf("updated.Salt.URL = %q, want %q", res.updated.Salt.URL, srv.URL)
	}
}

func TestSaltSetupSubmitBadCredentials(t *testing.T) {
	cfgFile := saltSetupEnv(t)
	srv := fakeSaltAPI(t, true)

	cfg := config.Config{}
	msg := saltSetupSubmitCmd(cfg, srv.URL, "saltapi", "wrong", "pam", false)()

	res, ok := msg.(saltSetupResultMsg)
	if !ok {
		t.Fatalf("msg = %T, want saltSetupResultMsg", msg)
	}
	if res.err == nil {
		t.Fatal("bad credentials must fail the connection test")
	}
	if _, err := os.Stat(cfgFile); !os.IsNotExist(err) {
		t.Error("a failed test must not write a config file")
	}
	if gkr.IsSet(gkr.KeySaltPassword) {
		t.Error("a failed test must not write the keychain")
	}
}

func TestSaltSetupSubmitEmptyPasswordUsesKeychain(t *testing.T) {
	saltSetupEnv(t)
	srv := fakeSaltAPI(t, false)
	if err := gkr.Save(gkr.KeySaltPassword, "existing-pw"); err != nil {
		t.Fatalf("seed keychain: %v", err)
	}

	// Empty password field + existing keychain entry → test uses the
	// keychain value and does not overwrite it.
	msg := saltSetupSubmitCmd(config.Config{}, srv.URL, "saltapi", "", "pam", false)()
	res, ok := msg.(saltSetupResultMsg)
	if !ok || res.err != nil {
		t.Fatalf("msg = %#v, want success using the keychain password", msg)
	}
	if v, _ := gkr.Load(gkr.KeySaltPassword); v != "existing-pw" {
		t.Errorf("keychain password = %q, want untouched existing-pw", v)
	}
}

func TestSaltSetupSubmitNoPasswordAnywhere(t *testing.T) {
	saltSetupEnv(t)
	srv := fakeSaltAPI(t, false)

	msg := saltSetupSubmitCmd(config.Config{}, srv.URL, "saltapi", "", "pam", false)()
	res, ok := msg.(saltSetupResultMsg)
	if !ok {
		t.Fatalf("msg = %T, want saltSetupResultMsg", msg)
	}
	if res.err == nil || !strings.Contains(res.err.Error(), "password required") {
		t.Errorf("err = %v, want a password-required error", res.err)
	}
}

// TestSaltModelSetupKeyOpens verifies `s` opens the guided setup from the
// not-configured state and that the setup captures the keyboard.
func TestSaltModelSetupKeyOpens(t *testing.T) {
	m := NewSaltModel(nil, config.Config{Host: "https://pve.example.com:8006"})
	next, _ := m.Update(keyMsg("s"))
	m = next
	if m.setup == nil {
		t.Fatal("pressing s with no salt client should open the guided setup")
	}
	if !m.capturesKeys() {
		t.Error("setup must capture the keyboard")
	}
	// Prefilled from the derived defaults.
	if got := m.setup.inputs[saltSetupFieldURL].Value(); got != "https://pve.example.com:8000" {
		t.Errorf("setup url prefill = %q", got)
	}

	// esc cancels back to the not-configured screen.
	next, _ = m.Update(keyMsg("esc"))
	m = next
	if m.setup != nil {
		t.Error("esc should cancel the setup")
	}
	if m.capturesKeys() {
		t.Error("cancelled setup must not capture the keyboard")
	}
}

// TestSaltModelSetupDoneEmitsMsg verifies a successful setup result produces
// the saltSetupDoneMsg that App uses to rebuild the client.
func TestSaltModelSetupDoneEmitsMsg(t *testing.T) {
	m := NewSaltModel(nil, config.Config{})
	next, _ := m.Update(keyMsg("s"))
	m = next
	if m.setup == nil {
		t.Fatal("setup should be open")
	}

	updated := config.Config{}
	updated.Salt.URL = "https://salt.example.com:8000"
	next, cmd := m.Update(saltSetupResultMsg{updated: updated})
	m = next
	if m.setup != nil {
		t.Error("successful setup should close the form")
	}
	if cmd == nil {
		t.Fatal("successful setup should emit a cmd")
	}
	msg := cmd()
	done, ok := msg.(saltSetupDoneMsg)
	if !ok {
		t.Fatalf("cmd produced %T, want saltSetupDoneMsg", msg)
	}
	if done.updatedCfg.Salt.URL != "https://salt.example.com:8000" {
		t.Errorf("done.updatedCfg.Salt.URL = %q", done.updatedCfg.Salt.URL)
	}
}
