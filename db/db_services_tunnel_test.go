package db

import "testing"

func TestServiceTunnelFlag(t *testing.T) {
	d := openTestDB(t)

	id, err := d.SaveService(Service{
		Name: "Sonarr", Host: "192.168.1.20", Port: 8989,
		Scheme: "http", Enabled: true,
	})
	if err != nil {
		t.Fatalf("SaveService: %v", err)
	}

	// New services default to no tunnel exposure.
	services, err := d.Services()
	if err != nil {
		t.Fatalf("Services: %v", err)
	}
	if len(services) != 1 || services[0].Tunnel {
		t.Fatalf("new service should have Tunnel=false, got %+v", services)
	}

	// Toggle on, verify round-trip.
	if err := d.SetServiceTunnel(id, true); err != nil {
		t.Fatalf("SetServiceTunnel(true): %v", err)
	}
	services, _ = d.Services()
	if !services[0].Tunnel {
		t.Error("Tunnel flag did not persist")
	}

	// Toggle off.
	if err := d.SetServiceTunnel(id, false); err != nil {
		t.Fatalf("SetServiceTunnel(false): %v", err)
	}
	services, _ = d.Services()
	if services[0].Tunnel {
		t.Error("Tunnel flag did not clear")
	}
}

// TestMigrateServicesTunnelColumn verifies the v19 ALTER TABLE lands on a
// pre-v19 database (column added idempotently).
func TestMigrateServicesTunnelColumn(t *testing.T) {
	d := openTestDB(t)
	// The column must exist after migrate; a second migrate must not fail.
	if err := d.migrate(); err != nil {
		t.Fatalf("second migrate: %v", err)
	}
	if _, err := d.sql.Exec(`INSERT INTO services (name, host, port, tunnel, created_at)
		VALUES ('x', '127.0.0.1', 80, 1, datetime('now'))`); err != nil {
		t.Fatalf("tunnel column missing or not writable: %v", err)
	}
}

func TestUpdateServiceHost(t *testing.T) {
	d := openTestDB(t)
	id, err := d.SaveService(Service{
		Name: "Sonarr", Host: "phoenix-servarr.phoenix.arpa", Port: 8989,
		Scheme: "http", Enabled: true,
	})
	if err != nil {
		t.Fatalf("SaveService: %v", err)
	}
	if err := d.UpdateServiceHost(id, "192.168.0.101"); err != nil {
		t.Fatalf("UpdateServiceHost: %v", err)
	}
	services, err := d.Services()
	if err != nil {
		t.Fatalf("Services: %v", err)
	}
	if len(services) != 1 || services[0].Host != "192.168.0.101" {
		t.Errorf("host not updated: %+v", services)
	}
	// Other fields untouched.
	if services[0].Port != 8989 || services[0].Name != "Sonarr" || !services[0].Enabled {
		t.Errorf("UpdateServiceHost clobbered other fields: %+v", services[0])
	}
}

func TestServiceSSOFlag(t *testing.T) {
	d := openTestDB(t)
	id, err := d.SaveService(Service{
		Name: "Sonarr", Host: "192.168.0.101", Port: 8989,
		Scheme: "http", Enabled: true,
	})
	if err != nil {
		t.Fatalf("SaveService: %v", err)
	}

	// New services default to no SSO.
	services, _ := d.Services()
	if len(services) != 1 || services[0].SSO {
		t.Fatalf("new service should have SSO=false, got %+v", services)
	}

	if err := d.SetServiceSSO(id, true); err != nil {
		t.Fatalf("SetServiceSSO(true): %v", err)
	}
	services, _ = d.Services()
	if !services[0].SSO {
		t.Error("SSO flag did not persist")
	}
	// Tunnel flag unaffected.
	if services[0].Tunnel {
		t.Error("SetServiceSSO must not touch the tunnel flag")
	}

	if err := d.SetServiceSSO(id, false); err != nil {
		t.Fatalf("SetServiceSSO(false): %v", err)
	}
	services, _ = d.Services()
	if services[0].SSO {
		t.Error("SSO flag did not clear")
	}
}
