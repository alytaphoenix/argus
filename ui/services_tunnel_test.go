package ui

import (
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
)

// newTunnelTestModel builds a ServicesModel backed by a real (temp) database
// with one tracked service.
func newTunnelTestModel(t *testing.T) (ServicesModel, *db.DB, int64) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	database, err := db.Open()
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })

	id, err := database.SaveService(db.Service{
		Name: "Sonarr", Host: "192.168.1.20", Port: 8989,
		Scheme: "http", Enabled: true,
	})
	if err != nil {
		t.Fatalf("SaveService: %v", err)
	}

	cfg := config.Config{Host: "https://pve.example.com:8006"}
	m := NewServicesModel(nil, nil, nil, nil, database, cfg, db.AppSettings{}, nil)
	m.width, m.height = 100, 40
	m.tab = svcTabServices
	services, err := database.Services()
	if err != nil {
		t.Fatalf("Services: %v", err)
	}
	m.services = services
	return m, database, id
}

func TestTunnelKeyAsksForConfirmation(t *testing.T) {
	m, _, _ := newTunnelTestModel(t)

	next, _ := m.Update(keyMsg("t"))
	m = next
	if m.svcConfirmAction != "tunnel" {
		t.Fatalf("t should arm the tunnel confirm, got action %q", m.svcConfirmAction)
	}
	if m.svcConfirmName != "Sonarr" {
		t.Errorf("confirm name = %q, want Sonarr", m.svcConfirmName)
	}

	// Any non-y answer cancels without touching the database.
	next, _ = m.Update(keyMsg("n"))
	m = next
	if m.svcConfirmAction != "" {
		t.Error("n should cancel the confirm")
	}
	if m.services[0].Tunnel {
		t.Error("cancelled toggle must not change the flag")
	}
}

func TestTunnelConfirmYTogglesFlag(t *testing.T) {
	m, database, id := newTunnelTestModel(t)

	next, _ := m.Update(keyMsg("t"))
	m = next
	next, cmd := m.Update(keyMsg("y"))
	m = next
	if cmd == nil {
		t.Fatal("confirmed tunnel toggle should produce a command")
	}

	// Run the command and feed the result back into the model.
	msg := cmd()
	toggled, ok := msg.(serviceTunnelToggledMsg)
	if !ok {
		t.Fatalf("cmd produced %T, want serviceTunnelToggledMsg", msg)
	}
	if toggled.err != nil {
		t.Fatalf("toggle failed: %v", toggled.err)
	}
	if !toggled.tunnel {
		t.Error("first toggle should turn exposure ON")
	}
	next, reloadCmd := m.Update(msg)
	m = next
	if !strings.Contains(m.notice, "press W") {
		t.Errorf("notice should tell the user to press W, got %q", m.notice)
	}
	// Run the reload the model kicked off so m.services reflects the new flag.
	if reloadCmd != nil {
		next, _ = m.Update(reloadCmd())
		m = next
	}

	// The flag persisted in the database.
	services, err := database.Services()
	if err != nil {
		t.Fatalf("Services: %v", err)
	}
	if len(services) != 1 || !services[0].Tunnel || services[0].ID != id {
		t.Errorf("database flag not set: %+v", services)
	}

	// The row now renders the tunnel badge in the Tun column.
	view := m.viewServices(40)
	var sonarrLine string
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "Sonarr") {
			sonarrLine = line
		}
	}
	if !strings.Contains(sonarrLine, "yes") {
		t.Errorf("Sonarr row should show the tunnel badge:\n%s", view)
	}

	// Toggling again turns it off.
	next, _ = m.Update(keyMsg("t"))
	m = next
	next, cmd = m.Update(keyMsg("y"))
	m = next
	msg = cmd()
	toggled = msg.(serviceTunnelToggledMsg)
	if toggled.tunnel {
		t.Error("second toggle should turn exposure OFF")
	}
	next, reloadCmd = m.Update(msg)
	m = next
	if reloadCmd != nil {
		next, _ = m.Update(reloadCmd())
		m = next
	}
	services, _ = database.Services()
	if services[0].Tunnel {
		t.Error("database flag should be cleared")
	}
}

func TestTunnelConfirmPromptMentionsExposure(t *testing.T) {
	m, _, _ := newTunnelTestModel(t)
	next, _ := m.Update(keyMsg("t"))
	m = next
	view := m.View()
	if !strings.Contains(view, "publicly") {
		t.Errorf("confirm prompt should warn about public exposure:\n%s", view)
	}
}
