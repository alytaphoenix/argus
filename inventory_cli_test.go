package main

import (
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/db"
	"github.com/alytaphoenix/argus/inventory"
)

// TestBuildInventoryInputOffline verifies the offline path assembles the
// document input from the local database only (no Proxmox queries).
func TestBuildInventoryInputOffline(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("ARGUS_CONFIG", t.TempDir()+"/config.toml")

	// Seed the local inventory.
	database, err := db.Open()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if _, err := database.SaveService(db.Service{
		Name: "Sonarr", Host: "192.168.0.101", Port: 8989, Scheme: "http", Enabled: true,
	}); err != nil {
		t.Fatalf("SaveService: %v", err)
	}
	if _, err := database.SaveSubnet(db.Subnet{CIDR: "192.168.0.0/24", Name: "lan"}); err != nil {
		t.Fatalf("SaveSubnet: %v", err)
	}
	if _, err := database.SaveIPAssignment(db.IPAssignment{IP: "192.168.0.101", Hostname: "servarr"}); err != nil {
		t.Fatalf("SaveIPAssignment: %v", err)
	}
	// An assignment outside every subnet produces a conflict.
	if _, err := database.SaveIPAssignment(db.IPAssignment{IP: "10.9.9.9", Hostname: "stray"}); err != nil {
		t.Fatalf("SaveIPAssignment stray: %v", err)
	}
	_ = database.Close()

	input, err := buildInventoryInput(true)
	if err != nil {
		t.Fatalf("buildInventoryInput: %v", err)
	}
	if input.GeneratedAt.IsZero() {
		t.Error("GeneratedAt should be set")
	}
	if len(input.Nodes) != 0 {
		t.Errorf("offline must not query Proxmox, got %d nodes", len(input.Nodes))
	}
	if len(input.Services) != 1 || input.Services[0].Name != "Sonarr" {
		t.Errorf("services not loaded: %+v", input.Services)
	}
	if len(input.Subnets) != 1 || len(input.Assignments) != 2 {
		t.Errorf("ipam data not loaded: %+v %+v", input.Subnets, input.Assignments)
	}
	if len(input.Conflicts) == 0 {
		t.Error("expected the outside-subnet conflict to be detected")
	}

	// The rendered document contains the seeded data.
	doc := inventory.Render(input)
	for _, want := range []string{"# Homelab Inventory", "Sonarr", "192.168.0.0/24", "IPAM Conflicts"} {
		if !strings.Contains(doc, want) {
			t.Errorf("doc missing %q:\n%s", want, doc)
		}
	}
}

// TestRunInventoryHelpFlags verifies help reaches the curated usage text.
func TestRunInventoryHelpFlags(t *testing.T) {
	for _, flag := range []string{"-h", "--help", "help"} {
		out := captureStdout(t, func() { runInventory([]string{flag}) })
		if !strings.Contains(out, "argus inventory [--out FILE]") {
			t.Errorf("runInventory(%q) printed %q, want usage", flag, out)
		}
	}
}
