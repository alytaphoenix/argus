package stackrun

import (
	"path/filepath"
	"testing"

	"github.com/alytaphoenix/argus/db"
	"github.com/alytaphoenix/argus/stack"
)

func openTestDB(t *testing.T) *db.DB {
	t.Helper()
	database, err := db.OpenPath(filepath.Join(t.TempDir(), "argus-test.db"))
	if err != nil {
		t.Fatalf("OpenPath: %v", err)
	}
	t.Cleanup(func() { database.Close() })
	return database
}

func TestRegisterServices(t *testing.T) {
	database := openTestDB(t)
	def := stack.Definition{
		Name:   "radarr",
		Target: "media01",
		Node:   "proxmox",
		Services: []stack.Service{
			{ID: "radarr", Name: "Radarr", Port: 7878},
			{ID: "worker", Name: "Worker", Port: 0}, // no published port: skipped
		},
	}
	RegisterServices(database, &def, "phoenix.arpa")

	rows, err := database.Services()
	if err != nil {
		t.Fatalf("Services: %v", err)
	}
	if len(rows) != 1 {
		t.Fatalf("registered %d services, want 1", len(rows))
	}
	row := rows[0]
	if row.Name != "Radarr" || row.Host != "media01.phoenix.arpa" || row.Port != 7878 {
		t.Errorf("row = %+v", row)
	}
	if row.Notes != "stack radarr" || !row.Enabled {
		t.Errorf("notes/enabled = %q/%v", row.Notes, row.Enabled)
	}

	// Re-registering is idempotent: same host+port is not duplicated.
	RegisterServices(database, &def, "phoenix.arpa")
	rows, _ = database.Services()
	if len(rows) != 1 {
		t.Errorf("after re-register: %d rows, want 1", len(rows))
	}

	// Without a domain the bare minion ID is the host.
	def2 := stack.Definition{
		Name: "gitea", Target: "git01",
		Services: []stack.Service{{ID: "gitea", Name: "Gitea", Port: 3000}},
	}
	RegisterServices(database, &def2, "")
	rows, _ = database.Services()
	if len(rows) != 2 {
		t.Fatalf("after second stack: %d rows, want 2", len(rows))
	}
	for _, r := range rows {
		if r.Name == "Gitea" && r.Host != "git01" {
			t.Errorf("gitea host = %q, want git01", r.Host)
		}
	}
}

func TestRegisterServicesNilSafe(t *testing.T) {
	RegisterServices(nil, &stack.Definition{}, "")
	RegisterServices(openTestDB(t), nil, "")
}
