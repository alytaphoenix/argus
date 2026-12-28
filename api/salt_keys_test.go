package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/alytaphoenix/argus/config"
)

func saltKeyServer(t *testing.T) (*httptest.Server, *int) {
	t.Helper()
	calls := 0
	mux := http.NewServeMux()

	mux.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"return": []map[string]any{{"token": "test-token", "expire": 9999999999.0}},
		})
	})

	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body []map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body) == 0 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		cmd := body[0]
		fun, _ := cmd["fun"].(string)

		switch fun {
		case "key.list_all":
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"return": []map[string]any{{
					"minions":          []string{"web01", "db01"},
					"minions_pre":      []string{"new-node"},
					"minions_rejected": []string{"bad-node"},
					"minions_denied":   []string{},
				}},
			})
		case "key.accept":
			match, _ := cmd["match"].(string)
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"return": []map[string]any{{"minions": []string{match}}},
			})
		case "key.reject":
			match, _ := cmd["match"].(string)
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"return": []map[string]any{{"minions_rejected": []string{match}}},
			})
		case "key.delete":
			match, _ := cmd["match"].(string)
			json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
				"return": []map[string]any{{"minions": []string{match}}},
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	return httptest.NewServer(mux), &calls
}

func newTestSaltClient(t *testing.T, url string) *SaltClient {
	t.Helper()
	c, err := NewSaltClient(config.SaltConfig{URL: url, Username: "admin", Password: "pass"})
	if err != nil {
		t.Fatalf("NewSaltClient: %v", err)
	}
	return c
}

func TestListKeys(t *testing.T) {
	srv, _ := saltKeyServer(t)
	defer srv.Close()
	c := newTestSaltClient(t, srv.URL)

	keys, err := c.ListKeys(context.Background())
	if err != nil {
		t.Fatalf("ListKeys: %v", err)
	}
	if len(keys.Accepted) != 2 {
		t.Errorf("want 2 accepted, got %d", len(keys.Accepted))
	}
	if len(keys.Pending) != 1 || keys.Pending[0] != "new-node" {
		t.Errorf("want pending=[new-node], got %v", keys.Pending)
	}
	if len(keys.Rejected) != 1 || keys.Rejected[0] != "bad-node" {
		t.Errorf("want rejected=[bad-node], got %v", keys.Rejected)
	}
}

func TestListKeys_NestedFormat(t *testing.T) {
	// Test the nested {"data": {"return": {...}}} wheel response format.
	mux := http.NewServeMux()
	mux.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"return": []map[string]any{{"token": "tok", "expire": 9999999999.0}},
		})
	})
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"return": []map[string]any{{
				"data": map[string]any{
					"return": map[string]any{
						"minions":          []string{"a"},
						"minions_pre":      []string{"b"},
						"minions_rejected": []string{},
						"minions_denied":   []string{},
					},
				},
			}},
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	c := newTestSaltClient(t, srv.URL)
	keys, err := c.ListKeys(context.Background())
	if err != nil {
		t.Fatalf("ListKeys nested: %v", err)
	}
	if len(keys.Accepted) != 1 || keys.Accepted[0] != "a" {
		t.Errorf("want accepted=[a], got %v", keys.Accepted)
	}
	if len(keys.Pending) != 1 || keys.Pending[0] != "b" {
		t.Errorf("want pending=[b], got %v", keys.Pending)
	}
}

func TestAcceptKey(t *testing.T) {
	srv, _ := saltKeyServer(t)
	defer srv.Close()
	c := newTestSaltClient(t, srv.URL)

	if err := c.AcceptKey(context.Background(), "new-node"); err != nil {
		t.Fatalf("AcceptKey: %v", err)
	}
}

func TestRejectKey(t *testing.T) {
	srv, _ := saltKeyServer(t)
	defer srv.Close()
	c := newTestSaltClient(t, srv.URL)

	if err := c.RejectKey(context.Background(), "new-node"); err != nil {
		t.Fatalf("RejectKey: %v", err)
	}
}

func TestDeleteKey(t *testing.T) {
	srv, _ := saltKeyServer(t)
	defer srv.Close()
	c := newTestSaltClient(t, srv.URL)

	if err := c.DeleteKey(context.Background(), "web01"); err != nil {
		t.Fatalf("DeleteKey: %v", err)
	}
}

// TestNewSaltClientLazyLogin locks in the resilient-client behavior:
// construction never fails because salt-api is down; authentication happens
// on first use, and Check() surfaces connectivity/credential problems.
func TestNewSaltClientLazyLogin(t *testing.T) {
	// Unreachable URL: construction must succeed (lazy login).
	c, err := NewSaltClient(config.SaltConfig{URL: "http://127.0.0.1:1", Username: "u", Password: "p"})
	if err != nil {
		t.Fatalf("construction with unreachable URL failed: %v", err)
	}
	if c.URL() != "http://127.0.0.1:1" {
		t.Errorf("URL() = %q", c.URL())
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.Check(ctx); err == nil {
		t.Error("Check against unreachable URL should fail")
	}

	// Empty URL is the only construction error.
	if _, err := NewSaltClient(config.SaltConfig{}); err == nil {
		t.Error("empty URL should fail construction")
	}
}

// TestSaltClientCheckLogsInOnFirstUse verifies lazy authentication against a
// live server: no /login call at construction, exactly one on Check.
func TestSaltClientCheckLogsInOnFirstUse(t *testing.T) {
	logins := 0
	mux := http.NewServeMux()
	mux.HandleFunc("/login", func(w http.ResponseWriter, _ *http.Request) {
		logins++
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
	defer srv.Close()

	c, err := NewSaltClient(config.SaltConfig{URL: srv.URL, Username: "u", Password: "p"})
	if err != nil {
		t.Fatalf("NewSaltClient: %v", err)
	}
	if logins != 0 {
		t.Fatalf("construction logged in %d times, want 0 (lazy)", logins)
	}
	if err := c.Check(context.Background()); err != nil {
		t.Fatalf("Check: %v", err)
	}
	if logins != 1 {
		t.Errorf("Check triggered %d logins, want 1", logins)
	}
	// Token is cached: a second Check must not re-login.
	if err := c.Check(context.Background()); err != nil {
		t.Fatalf("second Check: %v", err)
	}
	if logins != 1 {
		t.Errorf("second Check re-logged in (total %d), want cached token", logins)
	}
}

// TestTechnitiumPingReachableOnAuthError locks in the fix for the probe
// misclassifying a live server as down: Technitium answers bad credentials
// with HTTP 200 + an error payload, which must still count as reachable.
func TestTechnitiumPingReachableOnAuthError(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/user/login", func(w http.ResponseWriter, _ *http.Request) {
		// Exactly what real Technitium returns for bad credentials.
		json.NewEncoder(w).Encode(map[string]any{ //nolint:errcheck
			"status":       "error",
			"errorMessage": "Invalid username or password for user: check",
		})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewTechnitiumClient(config.TechnitiumConfig{URL: srv.URL, Token: "tok"})
	if err := client.Ping(context.Background()); err != nil {
		t.Errorf("Ping against live server with auth-error payload = %v, want nil (reachable)", err)
	}

	// A genuinely down server must still fail.
	dead := NewTechnitiumClient(config.TechnitiumConfig{URL: "http://127.0.0.1:1", Token: "tok"})
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := dead.Ping(ctx); err == nil {
		t.Error("Ping against a dead server should fail")
	}
}
