package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/sshkey"
)

// fakeSaltCmdServer answers login and cmd.run, recording the commands run.
func fakeSaltCmdServer(t *testing.T, recorded *[]string) *httptest.Server {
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
			tgt, _ := body[0]["tgt"].(string)
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"return": []map[string]any{{tgt: "ok"}},
			})
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// saltDistributeEnv sets up a temp HOME with a generated argus keypair and a
// SaltModel backed by the fake server, with two online minions.
func saltDistributeEnv(t *testing.T) (SaltModel, *[]string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)

	// Generate the argus keypair where DefaultPrivateKeyPath expects it.
	privPath, err := sshkey.DefaultPrivateKeyPath()
	if err != nil {
		t.Fatalf("DefaultPrivateKeyPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(privPath), 0o700); err != nil {
		t.Fatalf("mkdir: %v", err)
	}
	if _, err := sshkey.Generate(privPath, false); err != nil {
		t.Fatalf("Generate: %v", err)
	}

	var recorded []string
	srv := fakeSaltCmdServer(t, &recorded)
	cfg := config.Config{}
	cfg.Salt.URL = srv.URL
	cfg.Salt.Username = "u"
	cfg.Salt.Password = "p"
	cfg.Globals.SSHUser = "admin"
	client, err := api.NewSaltClient(cfg.Salt)
	if err != nil {
		t.Fatalf("NewSaltClient: %v", err)
	}
	m := NewSaltModel(client, cfg)
	m.loading = false
	m.minions = []api.Minion{
		{ID: "proxmox", Online: true},
		{ID: "web01", Online: true},
		{ID: "offline01", Online: false},
	}
	return m, &recorded
}

func TestSaltDistributeKeyFlow(t *testing.T) {
	m, recorded := saltDistributeEnv(t)

	// D arms the confirmation.
	next, _ := m.Update(keyMsg("D"))
	m = next
	if !m.confirmDistribute {
		t.Fatal("D should arm the distribute confirm")
	}
	// Prompt names the user and online count.
	if view := m.View(); !strings.Contains(view, "admin") || !strings.Contains(view, "2 online") {
		t.Errorf("confirm prompt missing user/count:\n%s", view)
	}

	// "n" cancels without dispatching.
	next, _ = m.Update(keyMsg("n"))
	m = next
	if m.confirmDistribute {
		t.Error("n should cancel")
	}
	if len(*recorded) != 0 {
		t.Error("cancelled distribute must not run commands")
	}

	// "y" dispatches to online minions only.
	next, _ = m.Update(keyMsg("D"))
	m = next
	next, cmd := m.Update(keyMsg("y"))
	m = next
	if cmd == nil {
		t.Fatal("confirmed distribute should produce a command")
	}
	msg := cmd()
	done, ok := msg.(saltSSHKeysDistributedMsg)
	if !ok {
		t.Fatalf("cmd produced %T, want saltSSHKeysDistributedMsg", msg)
	}
	if done.err != nil {
		t.Fatalf("distribute failed: %v", done.err)
	}
	if !strings.Contains(done.notice, "2 minion") {
		t.Errorf("notice = %q, want 2 minions", done.notice)
	}
	if len(*recorded) != 2 {
		t.Fatalf("expected 2 cmd.run calls (online only), got %d", len(*recorded))
	}
	for _, c := range *recorded {
		if !strings.Contains(c, "authorized_keys") || !strings.Contains(c, "getent passwd 'admin'") {
			t.Errorf("unexpected command dispatched:\n%s", c)
		}
	}

	// Feeding the result back updates the model notice.
	next, _ = m.Update(done)
	m = next
	if !strings.Contains(m.notice, "installed") {
		t.Errorf("model notice = %q", m.notice)
	}
}

func TestSaltDistributeWithoutKeyShowsNotice(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // no keypair generated
	var recorded []string
	srv := fakeSaltCmdServer(t, &recorded)
	cfg := config.Config{}
	cfg.Salt.URL = srv.URL
	client, err := api.NewSaltClient(cfg.Salt)
	if err != nil {
		t.Fatalf("NewSaltClient: %v", err)
	}
	m := NewSaltModel(client, cfg)
	m.minions = []api.Minion{{ID: "proxmox", Online: true}}

	next, _ := m.Update(keyMsg("D"))
	m = next
	if m.confirmDistribute {
		t.Error("D without a key must not arm the confirm")
	}
	if !strings.Contains(m.notice, "Keys screen") {
		t.Errorf("notice = %q, want pointer to Keys screen", m.notice)
	}
}
