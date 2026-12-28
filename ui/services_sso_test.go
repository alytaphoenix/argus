package ui

import (
	"strings"
	"testing"
)

func TestSSOKeyAsksForConfirmation(t *testing.T) {
	m, _, _ := newTunnelTestModel(t)

	next, _ := m.Update(keyMsg("s"))
	m = next
	if m.svcConfirmAction != "sso" {
		t.Fatalf("s should arm the sso confirm, got action %q", m.svcConfirmAction)
	}

	// Prompt mentions the login requirement.
	if view := m.View(); !strings.Contains(view, "SSO login") {
		t.Errorf("confirm prompt should mention SSO login:\n%s", view)
	}

	// "n" cancels without changes.
	next, _ = m.Update(keyMsg("n"))
	m = next
	if m.svcConfirmAction != "" {
		t.Error("n should cancel the confirm")
	}
	if m.services[0].SSO {
		t.Error("cancelled toggle must not change the flag")
	}
}

func TestSSOConfirmYTogglesFlag(t *testing.T) {
	m, database, id := newTunnelTestModel(t)

	next, _ := m.Update(keyMsg("s"))
	m = next
	next, cmd := m.Update(keyMsg("y"))
	m = next
	if cmd == nil {
		t.Fatal("confirmed sso toggle should produce a command")
	}
	msg := cmd()
	toggled, ok := msg.(serviceSSOToggledMsg)
	if !ok {
		t.Fatalf("cmd produced %T, want serviceSSOToggledMsg", msg)
	}
	if toggled.err != nil {
		t.Fatalf("toggle failed: %v", toggled.err)
	}
	if !toggled.sso {
		t.Error("first toggle should turn SSO ON")
	}
	next, reloadCmd := m.Update(msg)
	m = next
	if !strings.Contains(m.notice, "press W") {
		t.Errorf("notice should tell the user to press W, got %q", m.notice)
	}
	if reloadCmd != nil {
		next, _ = m.Update(reloadCmd())
		m = next
	}

	// Persisted.
	services, err := database.Services()
	if err != nil {
		t.Fatalf("Services: %v", err)
	}
	if len(services) != 1 || !services[0].SSO || services[0].ID != id {
		t.Errorf("database flag not set: %+v", services)
	}

	// The row renders the SSO badge in its column.
	view := m.viewServices(40)
	var sonarrLine string
	for _, line := range strings.Split(view, "\n") {
		if strings.Contains(line, "Sonarr") {
			sonarrLine = line
		}
	}
	if !strings.Contains(sonarrLine, "yes") {
		t.Errorf("Sonarr row should show the SSO badge:\n%s", view)
	}

	// Toggling again turns it off.
	next, _ = m.Update(keyMsg("s"))
	m = next
	next, cmd = m.Update(keyMsg("y"))
	m = next
	msg = cmd()
	toggled = msg.(serviceSSOToggledMsg)
	if toggled.sso {
		t.Error("second toggle should turn SSO OFF")
	}
	next, reloadCmd = m.Update(msg)
	m = next
	if reloadCmd != nil {
		next, _ = m.Update(reloadCmd())
		m = next
	}
	services, _ = database.Services()
	if services[0].SSO {
		t.Error("database flag should be cleared")
	}
}
