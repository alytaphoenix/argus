package ui

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"

	"github.com/alytaphoenix/argus/config"
	gkr "github.com/alytaphoenix/argus/keyring"
	"github.com/alytaphoenix/argus/sshkey"
)

func TestSetupFocusCycling(t *testing.T) {
	m := NewSetupModel("")
	if m.focus != setupFieldHost {
		t.Fatalf("initial focus = %d, want host", m.focus)
	}
	next, _ := m.Update(keyMsg("tab"))
	m = next.(SetupModel)
	if m.focus != setupFieldIdentity {
		t.Fatalf("focus after tab = %d, want username", m.focus)
	}
	next, _ = m.Update(keyMsg("shift+tab"))
	m = next.(SetupModel)
	if m.focus != setupFieldHost {
		t.Fatalf("focus after shift+tab = %d, want host", m.focus)
	}
}

func TestSetupEnterAdvancesFields(t *testing.T) {
	m := NewSetupModel("")
	next, _ := m.Update(keyMsg("enter"))
	m = next.(SetupModel)
	if m.focus != setupFieldIdentity {
		t.Fatalf("focus = %d, want username after enter on host", m.focus)
	}
}

func TestSetupRequiresAllFields(t *testing.T) {
	m := NewSetupModel("")
	m = m.setFocus(setupFieldSecret)
	next, cmd := m.Update(keyMsg("enter"))
	m = next.(SetupModel)
	if cmd != nil {
		t.Error("expected no connect cmd with empty fields")
	}
	if m.errMsg == "" {
		t.Error("expected validation error with empty fields")
	}
	if m.testing {
		t.Error("should not enter testing state with empty fields")
	}
}

func TestSetupConnectFiresWithAllFields(t *testing.T) {
	m := NewSetupModel("")
	m.inputs[setupFieldHost].SetValue("pve.test:8006")
	m.inputs[setupFieldIdentity].SetValue("root@pam!argus")
	m.inputs[setupFieldSecret].SetValue("hunter2")
	m = m.setFocus(setupFieldSecret)
	next, cmd := m.Update(keyMsg("enter"))
	m = next.(SetupModel)
	if cmd == nil {
		t.Fatal("expected connect cmd")
	}
	if !m.testing {
		t.Error("expected testing state")
	}
}

func TestSetupInsecureToggle(t *testing.T) {
	m := NewSetupModel("")
	if m.insecure {
		t.Fatal("insecure should default to false — TLS verification is on unless the operator opts out")
	}
	next, _ := m.Update(keyMsg("ctrl+t"))
	m = next.(SetupModel)
	if !m.insecure {
		t.Error("ctrl+t should toggle insecure on")
	}
	next, _ = m.Update(keyMsg("ctrl+t"))
	m = next.(SetupModel)
	if m.insecure {
		t.Error("ctrl+t should toggle insecure back off")
	}
}

func TestSetupResultError(t *testing.T) {
	m := NewSetupModel("")
	m.testing = true
	next, _ := m.Update(setupResultMsg{err: errors.New("boom")})
	m = next.(SetupModel)
	if m.testing {
		t.Error("testing should clear on result")
	}
	if m.errMsg == "" {
		t.Error("expected error message")
	}
	if m.Done() {
		t.Error("should not be done on error")
	}
}

func TestSetupResultSuccess(t *testing.T) {
	m := NewSetupModel("")
	m.testing = true
	next, cmd := m.Update(setupResultMsg{})
	m = next.(SetupModel)
	if !m.Done() {
		t.Error("expected done on success")
	}
	if cmd == nil {
		t.Error("expected quit cmd")
	}
}

func TestSetupSSHKeyFieldIsOptional(t *testing.T) {
	m := NewSetupModel("")
	field := m.inputs[setupFieldSSHKey]
	if field.CharLimit != 4096 {
		t.Errorf("ssh key field CharLimit = %d, want 4096", field.CharLimit)
	}
	if !strings.Contains(field.Placeholder, "blank") {
		t.Errorf("ssh key placeholder = %q, want it to advertise the blank default", field.Placeholder)
	}
	if field.EchoMode != 0 {
		t.Error("ssh public key field must be readable, not masked")
	}
}

func TestSetupCyclesAllFourFields(t *testing.T) {
	m := NewSetupModel("")
	want := []int{setupFieldIdentity, setupFieldSecret, setupFieldSSHKey, setupFieldHost}
	for i, expected := range want {
		next, _ := m.Update(keyMsg("tab"))
		m = next.(SetupModel)
		if m.focus != expected {
			t.Fatalf("focus after tab %d = %d, want %d", i+1, m.focus, expected)
		}
	}
	next, _ := m.Update(keyMsg("shift+tab"))
	m = next.(SetupModel)
	if m.focus != setupFieldSSHKey {
		t.Fatalf("shift+tab wrapped to %d, want %d", m.focus, setupFieldSSHKey)
	}
}

func TestSetupEnterFromSSHKeyFieldConnects(t *testing.T) {
	m := NewSetupModel("")
	m.inputs[setupFieldHost].SetValue("pve.test:8006")
	m.inputs[setupFieldIdentity].SetValue("root@pam!argus")
	m.inputs[setupFieldSecret].SetValue("hunter2")
	m = m.setFocus(setupFieldSSHKey)
	next, cmd := m.Update(keyMsg("enter"))
	m = next.(SetupModel)
	if cmd == nil {
		t.Fatal("expected a connect cmd with the optional ssh key left blank")
	}
	if m.errMsg != "" {
		t.Errorf("blank ssh key reported %q", m.errMsg)
	}
	if !m.testing {
		t.Error("expected testing state")
	}
}

// fakePVE answers the ticket login plus one successful GET /nodes, counting
// requests so a test can prove nothing was sent.
func fakePVE(t *testing.T, requests *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*requests++
		switch r.URL.Path {
		case "/api2/json/access/ticket":
			w.Write([]byte(`{"data":{"ticket":"PVE:root@pam:TICKET","CSRFPreventionToken":"CSRF"}}`))
		case "/api2/json/nodes":
			w.Write([]byte(`{"data":[]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// setupEnv isolates the test from the developer's config file, HOME (and
// therefore the generated key location) and real Keychain.
func setupEnv(t *testing.T) (home, cfgFile string) {
	t.Helper()
	home = t.TempDir()
	cfgFile = filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("HOME", home)
	t.Setenv("ARGUS_CONFIG", cfgFile)
	keyring.MockInit()
	return home, cfgFile
}

func TestSetupTestCmdBlankKeyGeneratesPairAndConfiguresIt(t *testing.T) {
	home, cfgFile := setupEnv(t)
	requests := 0
	srv := fakePVE(t, &requests)

	msg := setupTestCmd(context.Background(), srv.URL, setupAuth{mode: setupAuthPassword, identity: "root@pam", secret: "hunter2"}, "", false)()

	res, ok := msg.(setupResultMsg)
	if !ok {
		t.Fatalf("msg = %T, want setupResultMsg", msg)
	}
	if res.err != nil {
		t.Fatalf("setupTestCmd: %v", res.err)
	}
	if requests == 0 {
		t.Error("expected the connection test to run")
	}

	privatePath := filepath.Join(home, ".ssh", "argus_ed25519")
	info, err := os.Stat(privatePath)
	if err != nil {
		t.Fatalf("generated private key missing: %v", err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("private key mode = %o, want 600", info.Mode().Perm())
	}
	// Re-running Ensure proves both halves exist and belong together.
	publicKey, err := sshkey.Ensure(privatePath)
	if err != nil {
		t.Fatalf("generated pair does not validate: %v", err)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Defaults.CISSHKey != publicKey {
		t.Errorf("Defaults.CISSHKey = %q, want the generated %q", cfg.Defaults.CISSHKey, publicKey)
	}
	// The generated cloud-init pair must not become the host SSH key: it is
	// not authorized on the Proxmox host (see SaveProxmoxSetup).
	if cfg.Globals.SSHKey != "" {
		t.Errorf("Globals.SSHKey = %q, want empty (cloud-init key is not a host SSH key)", cfg.Globals.SSHKey)
	}
	written, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if strings.Contains(string(written), "PRIVATE KEY") {
		t.Error("config must reference the key path only, never the private key")
	}
}

func TestSetupTestCmdPastedKeyWritesNoPrivatePair(t *testing.T) {
	home, cfgFile := setupEnv(t)
	requests := 0
	srv := fakePVE(t, &requests)

	pasted, err := sshkey.Generate(filepath.Join(t.TempDir(), "operator_key"), false)
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}

	msg := setupTestCmd(context.Background(), srv.URL, setupAuth{mode: setupAuthPassword, identity: "root@pam", secret: "hunter2"}, "  "+pasted+"  ", false)()

	if res, ok := msg.(setupResultMsg); !ok || res.err != nil {
		t.Fatalf("msg = %#v, want a successful setupResultMsg", msg)
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Defaults.CISSHKey != pasted {
		t.Errorf("Defaults.CISSHKey = %q, want %q", cfg.Defaults.CISSHKey, pasted)
	}
	if cfg.Globals.SSHKey != "" {
		t.Errorf("Globals.SSHKey = %q, want empty: argus did not generate this key", cfg.Globals.SSHKey)
	}
	if _, err := os.Stat(filepath.Join(home, ".ssh", "argus_ed25519")); !os.IsNotExist(err) {
		t.Error("a pasted public key must not create a managed private keypair")
	}
	written, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if strings.Contains(string(written), "PRIVATE KEY") {
		t.Error("config must never contain private key material")
	}
}

func TestSetupTestCmdRejectsMalformedKeyBeforeConnecting(t *testing.T) {
	_, cfgFile := setupEnv(t)
	requests := 0
	srv := fakePVE(t, &requests)

	msg := setupTestCmd(context.Background(), srv.URL, setupAuth{mode: setupAuthPassword, identity: "root@pam", secret: "hunter2"}, "definitely not a public key", false)()

	res, ok := msg.(setupResultMsg)
	if !ok {
		t.Fatalf("msg = %T, want setupResultMsg", msg)
	}
	if res.err == nil {
		t.Fatal("expected a validation error")
	}
	if requests != 0 {
		t.Errorf("made %d HTTP requests with an invalid key, want 0", requests)
	}
	if _, err := os.Stat(cfgFile); !os.IsNotExist(err) {
		t.Error("a rejected key must not write a config file")
	}
}

func TestSetupCertErrorSuggestsInsecureToggle(t *testing.T) {
	m := NewSetupModel("")
	m.testing = true
	next, _ := m.Update(setupResultMsg{err: errors.New("connection failed: x509: certificate signed by unknown authority")})
	m = next.(SetupModel)
	if !strings.Contains(m.errMsg, "ctrl+t") {
		t.Errorf("cert error should suggest ctrl+t, got: %q", m.errMsg)
	}

	// Non-cert errors must not get the hint.
	m2 := NewSetupModel("")
	m2.testing = true
	next, _ = m2.Update(setupResultMsg{err: errors.New("connection refused")})
	m2 = next.(SetupModel)
	if strings.Contains(m2.errMsg, "ctrl+t") {
		t.Errorf("non-cert error should not suggest ctrl+t, got: %q", m2.errMsg)
	}

	// Already insecure: no hint needed.
	m3 := NewSetupModel("")
	m3.insecure = true
	m3.testing = true
	next, _ = m3.Update(setupResultMsg{err: errors.New("x509: certificate signed by unknown authority")})
	m3 = next.(SetupModel)
	if strings.Contains(m3.errMsg, "ctrl+t") {
		t.Errorf("hint should not appear when insecure is already on, got: %q", m3.errMsg)
	}
}

func TestSetupAuthModeDefaultsToToken(t *testing.T) {
	m := NewSetupModel("")
	if m.authMode != setupAuthToken {
		t.Fatal("auth mode should default to API token (the recommended mode)")
	}
	if v := m.inputs[setupFieldIdentity].Value(); v != "" {
		t.Errorf("token mode must not pre-fill the identity, got %q", v)
	}
	if !strings.Contains(m.inputs[setupFieldIdentity].Placeholder, "!") {
		t.Errorf("token identity placeholder = %q, want it to show the user@pam!name shape", m.inputs[setupFieldIdentity].Placeholder)
	}
}

func TestSetupAuthModeToggle(t *testing.T) {
	m := NewSetupModel("")
	m.inputs[setupFieldIdentity].SetValue("typed-token-id")
	m.inputs[setupFieldSecret].SetValue("typed-secret")

	next, _ := m.Update(keyMsg("ctrl+a"))
	m = next.(SetupModel)
	if m.authMode != setupAuthPassword {
		t.Fatal("ctrl+a should switch to password mode")
	}
	if v := m.inputs[setupFieldIdentity].Value(); v != "root@pam" {
		t.Errorf("password mode identity = %q, want the root@pam pre-fill", v)
	}
	if v := m.inputs[setupFieldSecret].Value(); v != "" {
		t.Errorf("mode switch must clear the secret, got %q", v)
	}

	next, _ = m.Update(keyMsg("ctrl+a"))
	m = next.(SetupModel)
	if m.authMode != setupAuthToken {
		t.Fatal("ctrl+a again should switch back to token mode")
	}
	if v := m.inputs[setupFieldIdentity].Value(); v != "" {
		t.Errorf("token mode identity = %q, want cleared", v)
	}
}

func TestSetupTokenIDFormatHint(t *testing.T) {
	m := NewSetupModel("")
	m.inputs[setupFieldHost].SetValue("pve.test:8006")
	m.inputs[setupFieldIdentity].SetValue("root@pam") // no "!" — not a token ID
	m.inputs[setupFieldSecret].SetValue("secret")
	m = m.setFocus(setupFieldSecret)
	next, cmd := m.Update(keyMsg("enter"))
	m = next.(SetupModel)
	if cmd != nil {
		t.Error("malformed token ID must not fire a connect cmd")
	}
	if !strings.Contains(m.errMsg, "API Tokens") {
		t.Errorf("error = %q, want it to point at Datacenter → Permissions → API Tokens", m.errMsg)
	}

	// The same identity is fine in password mode.
	m2 := NewSetupModel("")
	next, _ = m2.Update(keyMsg("ctrl+a"))
	m2 = next.(SetupModel)
	m2.inputs[setupFieldHost].SetValue("pve.test:8006")
	m2.inputs[setupFieldSecret].SetValue("hunter2")
	m2 = m2.setFocus(setupFieldSecret)
	next, cmd = m2.Update(keyMsg("enter"))
	m2 = next.(SetupModel)
	if cmd == nil {
		t.Errorf("password mode should accept root@pam without a format hint, err = %q", m2.errMsg)
	}
}

// fakePVEToken answers GET /nodes only when the PVEAPIToken header carries
// the expected credentials — no ticket endpoint involved.
func fakePVEToken(t *testing.T, wantHeader string, requests *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*requests++
		if r.URL.Path != "/api2/json/nodes" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Header.Get("Authorization") != wantHeader {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Write([]byte(`{"data":[]}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestSetupTestCmdTokenMode(t *testing.T) {
	_, cfgFile := setupEnv(t)
	requests := 0
	srv := fakePVEToken(t, "PVEAPIToken=root@pam!argus=uuid-secret", &requests)

	auth := setupAuth{mode: setupAuthToken, identity: "root@pam!argus", secret: "uuid-secret"}
	msg := setupTestCmd(context.Background(), srv.URL, auth, "", false)()

	res, ok := msg.(setupResultMsg)
	if !ok || res.err != nil {
		t.Fatalf("msg = %#v, want a successful setupResultMsg", msg)
	}
	if requests == 0 {
		t.Error("expected the connection test to run")
	}

	// The secret must land in the Keychain under proxmox_secret.
	if v, err := gkr.Load(gkr.KeyProxmoxSecret); err != nil || v != "uuid-secret" {
		t.Errorf("keychain proxmox_secret = %q, %v; want uuid-secret", v, err)
	}

	cfg, err := config.Load()
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.TokenID != "root@pam!argus" {
		t.Errorf("TokenID = %q, want root@pam!argus", cfg.TokenID)
	}
	if cfg.Username != "" {
		t.Errorf("Username = %q, want empty in token mode", cfg.Username)
	}
	written, err := os.ReadFile(cfgFile)
	if err != nil {
		t.Fatalf("read config: %v", err)
	}
	if strings.Contains(string(written), "uuid-secret") {
		t.Error("config file must never contain the token secret")
	}
	if !strings.Contains(string(written), "token_id") {
		t.Errorf("config file should record token_id:\n%s", written)
	}
}
