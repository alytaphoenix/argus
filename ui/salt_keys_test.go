package ui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
)

// fakeSaltKeysServer answers login, key.list_all, key.accept, key.reject,
// key.delete and /minions, recording mutating calls.
func fakeSaltKeysServer(t *testing.T, calls *map[string]int) *httptest.Server {
	t.Helper()
	if *calls == nil {
		*calls = map[string]int{}
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"return": []map[string]any{{"token": "tok", "expire": 9999999999.0}},
		})
	})
	mux.HandleFunc("/minions", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"return": []map[string]any{{"web01": map[string]any{"osfullname": "Debian"}}},
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		var body []map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		fun, _ := body[0]["fun"].(string)
		(*calls)[fun]++
		switch fun {
		case "key.list_all":
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"return": []map[string]any{{
					"minions":          []string{"web01"},
					"minions_pre":      []string{"new-vm", "another-vm"},
					"minions_rejected": []string{"bad-vm"},
					"minions_denied":   []string{},
				}},
			})
		case "key.accept", "key.reject", "key.delete":
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"return": []map[string]any{{"minions": []string{"ok"}}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func newTestSaltModel(t *testing.T, srv *httptest.Server) SaltModel {
	t.Helper()
	client, err := api.NewSaltClient(config.SaltConfig{URL: srv.URL, Username: "u", Password: "p"})
	if err != nil {
		t.Fatalf("NewSaltClient: %v", err)
	}
	return NewSaltModel(client, config.Config{})
}

func TestSaltKeysViewToggle(t *testing.T) {
	calls := map[string]int{}
	srv := fakeSaltKeysServer(t, &calls)
	m := newTestSaltModel(t, srv)

	next, cmd := m.Update(keyMsg("K"))
	m = next
	if m.view != saltViewKeys {
		t.Fatal("K should switch to the keys view")
	}
	if cmd == nil {
		t.Fatal("entering keys view should fetch keys")
	}

	// Feed the fetch result.
	keys, err := m.client.ListKeys(t.Context())
	if err != nil {
		t.Fatalf("ListKeys: %v", err)
	}
	next, _ = m.Update(keysLoadedMsg{keys: keys})
	m = next
	if m.keys == nil || len(m.keys.Pending) != 2 {
		t.Fatalf("keys not loaded: %+v", m.keys)
	}

	// k toggles back to minions.
	next, _ = m.Update(keyMsg("K"))
	m = next
	if m.view != saltViewMinions {
		t.Error("K should toggle back to the minions view")
	}
}

func TestSaltKeyRowsOrder(t *testing.T) {
	m := SaltModel{keys: &api.SaltKeys{
		Pending:  []string{"p1", "p2"},
		Accepted: []string{"a1"},
		Rejected: []string{"r1"},
		Denied:   []string{"d1"},
	}}
	rows := m.keyRows()
	want := []string{"p1", "p2", "a1", "r1", "d1"}
	if len(rows) != len(want) {
		t.Fatalf("keyRows = %d rows, want %d", len(rows), len(want))
	}
	for i, w := range want {
		if rows[i].id != w {
			t.Errorf("row %d = %q, want %q (pending first)", i, rows[i].id, w)
		}
	}
	if rows[0].status != "pending" || rows[2].status != "accepted" || rows[3].status != "rejected" || rows[4].status != "denied" {
		t.Errorf("statuses wrong: %+v", rows)
	}
}

// TestSaltKeyAcceptRequiresConfirm verifies the uniform confirmation rule:
// `a` on a pending key arms a prompt; only y/Y fires the action.
func TestSaltKeyAcceptRequiresConfirm(t *testing.T) {
	calls := map[string]int{}
	srv := fakeSaltKeysServer(t, &calls)
	m := newTestSaltModel(t, srv)
	m.view = saltViewKeys
	m.keys = &api.SaltKeys{Pending: []string{"new-vm"}, Accepted: []string{"web01"}}
	m.keyCursor = 0

	// `a` arms the confirm, does not fire.
	next, cmd := m.Update(keyMsg("a"))
	m = next
	if cmd != nil {
		t.Error("arming the confirm must not fire an action cmd")
	}
	if m.keyConfirm != "accept" {
		t.Fatalf("keyConfirm = %q, want accept", m.keyConfirm)
	}
	if !m.capturesKeys() {
		t.Error("key confirm must capture the keyboard")
	}
	if calls["key.accept"] != 0 {
		t.Error("key.accept fired before confirmation")
	}

	// enter must NOT confirm (uniform rule: enter never confirms).
	next, _ = m.Update(keyMsg("enter"))
	m = next
	if m.keyConfirm != "" {
		t.Error("enter must cancel the confirm, not confirm it")
	}
	if calls["key.accept"] != 0 {
		t.Error("key.accept fired on enter")
	}

	// Re-arm and confirm with y.
	next, _ = m.Update(keyMsg("a"))
	m = next
	next, cmd = m.Update(keyMsg("y"))
	m = next
	if cmd == nil {
		t.Fatal("y should fire the accept cmd")
	}
	msg := cmd()
	done, ok := msg.(saltKeyActionDoneMsg)
	if !ok {
		t.Fatalf("cmd produced %T, want saltKeyActionDoneMsg", msg)
	}
	if done.err != nil {
		t.Fatalf("accept failed: %v", done.err)
	}
	if calls["key.accept"] != 1 {
		t.Errorf("key.accept called %d times, want 1", calls["key.accept"])
	}
}

// TestSaltKeyActionsValidateStatus verifies actions are rejected for keys
// in the wrong state (accept only pending, delete only accepted/rejected).
func TestSaltKeyActionsValidateStatus(t *testing.T) {
	calls := map[string]int{}
	srv := fakeSaltKeysServer(t, &calls)
	m := newTestSaltModel(t, srv)
	m.view = saltViewKeys
	m.keys = &api.SaltKeys{Pending: []string{"new-vm"}, Accepted: []string{"web01"}}

	// Cursor on the accepted key: `a` must not arm.
	m.keyCursor = 1
	next, _ := m.Update(keyMsg("a"))
	m = next
	if m.keyConfirm != "" {
		t.Error("accept on an accepted key must not arm a confirm")
	}
	if m.notice == "" {
		t.Error("expected an explanatory notice")
	}

	// `d` on the pending key must not arm.
	m.keyCursor = 0
	m.notice = ""
	next, _ = m.Update(keyMsg("d"))
	m = next
	if m.keyConfirm != "" {
		t.Error("delete on a pending key must not arm a confirm")
	}

	// `d` on the accepted key arms a delete confirm.
	m.keyCursor = 1
	next, _ = m.Update(keyMsg("d"))
	m = next
	if m.keyConfirm != "delete" {
		t.Errorf("keyConfirm = %q, want delete", m.keyConfirm)
	}
}

// TestSaltKeyRejectFlow verifies reject works end-to-end with confirmation.
func TestSaltKeyRejectFlow(t *testing.T) {
	calls := map[string]int{}
	srv := fakeSaltKeysServer(t, &calls)
	m := newTestSaltModel(t, srv)
	m.view = saltViewKeys
	m.keys = &api.SaltKeys{Pending: []string{"new-vm"}}
	m.keyCursor = 0

	next, _ := m.Update(keyMsg("r"))
	m = next
	if m.keyConfirm != "reject" {
		t.Fatalf("keyConfirm = %q, want reject", m.keyConfirm)
	}
	next, cmd := m.Update(keyMsg("Y"))
	m = next
	if cmd == nil {
		t.Fatal("Y should fire the reject cmd")
	}
	if done, ok := cmd().(saltKeyActionDoneMsg); !ok || done.err != nil {
		t.Fatalf("reject result = %#v", cmd())
	}
	if calls["key.reject"] != 1 {
		t.Errorf("key.reject called %d times, want 1", calls["key.reject"])
	}
}

// TestSaltKeysViewSwallowsMinionKeys verifies keys-view input can't leak
// into minions-view actions (wrong cursor context): enter must not open a
// minion detail, and q still quits.
func TestSaltKeysViewSwallowsMinionKeys(t *testing.T) {
	calls := map[string]int{}
	srv := fakeSaltKeysServer(t, &calls)
	m := newTestSaltModel(t, srv)
	m.view = saltViewKeys
	m.keys = &api.SaltKeys{Pending: []string{"new-vm"}}
	m.minions = []api.Minion{{ID: "web01", Online: true}}

	// enter in keys view must not emit minionSelectedMsg.
	next, cmd := m.Update(keyMsg("enter"))
	m = next
	if cmd != nil {
		msg := cmd()
		if _, ok := msg.(minionSelectedMsg); ok {
			t.Error("enter in keys view must not open a minion detail")
		}
	}

	// a highstate key must not arm the minions-view confirm.
	next, _ = m.Update(keyMsg("a"))
	m = next
	if m.confirmApply {
		t.Error("a in keys view must not arm the highstate confirm")
	}
}
