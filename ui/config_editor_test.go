package ui

import (
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/config"
)

// The editor must expose every config section operators need — including the
// ones added after the editor was first written ([bootstrap], [hermes]).
func TestConfigEditorSectionsComplete(t *testing.T) {
	cfg := &config.Config{}
	sections := buildCfgSections(cfg)
	titles := make(map[string]bool)
	for _, s := range sections {
		titles[s.title] = true
	}
	for _, want := range []string{
		"Proxmox", "Globals", "VM Defaults", "Salt", "Nomad", "Metrics",
		"Security", "Services", "Media", "AI", "Platform Bootstrap", "Hermes",
	} {
		if !titles[want] {
			t.Errorf("missing config editor section %q (have: %v)", want, titles)
		}
	}
}

// Starting to edit an empty field must show the placeholder as a dim hint,
// never pre-fill it into the input — otherwise pressing enter saves an
// example value (e.g. https://pve.homelab.local:8006) as real config.
func TestConfigEditorPlaceholderNotPrefilled(t *testing.T) {
	m := NewConfigEditorModel(&config.Config{})
	// Section 0 (Proxmox), row 0 (host) is empty in a fresh config.
	next, _ := m.Update(keyMsg("enter"))
	m = next.(ConfigEditorModel)
	if !m.editing {
		t.Fatal("enter should start editing")
	}
	if v := m.input.Value(); v != "" {
		t.Errorf("input pre-filled with %q — placeholder must stay a hint, not a value", v)
	}
	if m.input.Placeholder == "" {
		t.Error("placeholder hint not shown while editing an empty field")
	}
}

// Committing an unparseable integer must be rejected with an error and stay
// in edit mode — not silently coerced to 0.
func TestConfigEditorRejectsInvalidInteger(t *testing.T) {
	cfg := &config.Config{}
	m := NewConfigEditorModel(cfg)
	// VM Defaults section, first field (template_id) is an intField.
	m.section = 2
	m.row = 0
	f := m.currentField()
	if f == nil || !f.isInt {
		t.Fatalf("expected an int field at VM Defaults row 0, got %+v", f)
	}

	next, _ := m.Update(keyMsg("enter"))
	m = next.(ConfigEditorModel)
	if !m.editing {
		t.Fatal("enter should start editing")
	}
	m.input.SetValue("not-a-number")
	next, _ = m.Update(keyMsg("enter"))
	m = next.(ConfigEditorModel)
	if !m.editing {
		t.Error("invalid integer should keep the editor in edit mode")
	}
	if !strings.Contains(m.errMsg, "invalid integer") {
		t.Errorf("errMsg = %q, want an invalid-integer error", m.errMsg)
	}
	if cfg.Defaults.TemplateID != 0 {
		t.Errorf("TemplateID = %d, want unchanged 0 after rejected commit", cfg.Defaults.TemplateID)
	}

	// A valid integer commits and clears the error.
	m.input.SetValue("9000")
	next, _ = m.Update(keyMsg("enter"))
	m = next.(ConfigEditorModel)
	if m.editing {
		t.Error("valid integer should commit and leave edit mode")
	}
	if cfg.Defaults.TemplateID != 9000 {
		t.Errorf("TemplateID = %d, want 9000", cfg.Defaults.TemplateID)
	}
	if m.errMsg != "" {
		t.Errorf("errMsg = %q, want cleared after valid commit", m.errMsg)
	}
}

// Pressing enter on an empty text field clears it rather than saving the
// placeholder example.
func TestConfigEditorEnterOnEmptyClearsField(t *testing.T) {
	cfg := &config.Config{Host: "https://pve.test:8006"}
	m := NewConfigEditorModel(cfg)
	next, _ := m.Update(keyMsg("enter")) // start editing host (has a value)
	m = next.(ConfigEditorModel)
	m.input.SetValue("")
	next, _ = m.Update(keyMsg("enter")) // commit empty
	m = next.(ConfigEditorModel)
	if cfg.Host != "" {
		t.Errorf("Host = %q, want cleared to empty (not the placeholder example)", cfg.Host)
	}
}

// TestConfigEditorFieldCoverage is a drift guard: fields that must be
// editable in the config editor (previously only settable by hand-editing
// TOML) must keep their rows. Labels are the stable identifier; generic
// labels (url, insecure...) are intentionally reused across sections, so
// uniqueness is only enforced within a section.
func TestConfigEditorFieldCoverage(t *testing.T) {
	cfg := &config.Config{}
	sections := buildCfgSections(cfg)
	labels := make(map[string]bool)
	for _, s := range sections {
		seen := make(map[string]bool)
		for _, f := range s.fields {
			if seen[f.label] {
				t.Errorf("duplicate field label %q within section %q", f.label, s.title)
			}
			seen[f.label] = true
			labels[f.label] = true
		}
	}
	for _, want := range []string{
		// VM Defaults
		"ssh_user", "searchdomain",
		// Security
		"wazuh insecure",
		// Services
		"stepca acme_provisioner", "stepca acme_url", "traefik ingress_ip",
		// Media — every *arr app exposes all five fields
		"sonarr url", "sonarr api_key", "sonarr insecure", "sonarr vmid", "sonarr vm_node",
		"radarr url", "radarr api_key", "radarr insecure", "radarr vmid", "radarr vm_node",
		"lidarr url", "lidarr api_key", "lidarr insecure", "lidarr vmid", "lidarr vm_node",
		"readarr url", "readarr api_key", "readarr insecure", "readarr vmid", "readarr vm_node",
		"whisparr url", "whisparr api_key", "whisparr insecure", "whisparr vmid", "whisparr vm_node",
		"prowlarr url", "prowlarr api_key", "prowlarr insecure", "prowlarr vmid", "prowlarr vm_node",
		"bazarr url", "bazarr api_key", "bazarr insecure", "bazarr vmid", "bazarr vm_node",
		"overseerr url", "overseerr api_key", "overseerr insecure", "overseerr vmid", "overseerr vm_node",
		"tautulli url", "tautulli api_key", "tautulli insecure", "tautulli vmid", "tautulli vm_node",
		// Hermes section fields (generic labels, unique to that section)
		"salt_target", "signal_phone",
	} {
		if !labels[want] {
			t.Errorf("missing config editor field %q", want)
		}
	}
	// No hermes-prefixed field may live outside the Hermes section (the
	// Services section previously duplicated them).
	for _, s := range sections {
		if s.title == "Hermes" {
			continue
		}
		for _, f := range s.fields {
			if strings.HasPrefix(f.label, "hermes ") {
				t.Errorf("hermes field %q duplicated in section %q — keep it only in Hermes", f.label, s.title)
			}
		}
	}
}

// Committing a schemeless URL must be rejected with an error and stay in edit
// mode — a typo like "pve.local:8006" must never be saved as a URL field.
func TestConfigEditorRejectsSchemelessURL(t *testing.T) {
	cfg := &config.Config{}
	m := NewConfigEditorModel(cfg)
	// Proxmox section, first field (host) is a urlField.
	m.section = 0
	m.row = 0
	f := m.currentField()
	if f == nil || !f.isURL {
		t.Fatalf("expected a URL field at Proxmox row 0, got %+v", f)
	}

	next, _ := m.Update(keyMsg("enter"))
	m = next.(ConfigEditorModel)
	if !m.editing {
		t.Fatal("enter should start editing")
	}
	m.input.SetValue("pve.local:8006")
	next, _ = m.Update(keyMsg("enter"))
	m = next.(ConfigEditorModel)
	if !m.editing {
		t.Error("schemeless URL should keep the editor in edit mode")
	}
	if !strings.Contains(m.errMsg, "http://") {
		t.Errorf("errMsg = %q, want a scheme error mentioning http://", m.errMsg)
	}
	if cfg.Host != "" {
		t.Errorf("cfg.Host = %q, want unchanged (rejected value must not commit)", cfg.Host)
	}

	// A proper URL commits.
	m.input.SetValue("https://pve.local:8006")
	next, _ = m.Update(keyMsg("enter"))
	m = next.(ConfigEditorModel)
	if m.editing {
		t.Error("valid URL should commit and leave edit mode")
	}
	if cfg.Host != "https://pve.local:8006" {
		t.Errorf("cfg.Host = %q, want the committed URL", cfg.Host)
	}

	// Empty clears the field without a validation error.
	next, _ = m.Update(keyMsg("enter"))
	m = next.(ConfigEditorModel)
	m.input.SetValue("")
	next, _ = m.Update(keyMsg("enter"))
	m = next.(ConfigEditorModel)
	if m.errMsg != "" {
		t.Errorf("empty URL should clear without error, got %q", m.errMsg)
	}
	if cfg.Host != "" {
		t.Errorf("cfg.Host = %q, want cleared", cfg.Host)
	}
}
