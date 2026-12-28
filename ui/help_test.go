package ui

import (
	"os"
	"strings"
	"testing"
)

// Every screen must have help entries — the H overlay must never fall back
// to generic-only help for a screen users can reach.
func TestScreenHelpCoversAllScreens(t *testing.T) {
	for s := screenNodes; s <= screenLifecycle; s++ {
		entries, ok := screenHelp[s]
		if !ok || len(entries) == 0 {
			t.Errorf("screen %d has no help entries in screenHelp", s)
		}
	}
}

// helpLines must render for every screen without panicking, and include the
// screen-specific entries from the registry.
func TestHelpLinesRendersForEveryScreen(t *testing.T) {
	for s := screenNodes; s <= screenLifecycle; s++ {
		a := App{screen: s}
		lines := a.helpLines()
		if len(lines) == 0 {
			t.Errorf("screen %d: helpLines returned nothing", s)
			continue
		}
		joined := strings.Join(lines, "\n")
		for _, e := range screenHelp[s] {
			if !strings.Contains(joined, e.desc) {
				t.Errorf("screen %d: helpLines missing registry entry %q", s, e.desc)
			}
		}
	}
}

// The overlay must not document integrations that are not configured.
func TestHelpLinesHidesUnconfiguredIntegrations(t *testing.T) {
	a := App{screen: screenNodes} // no clients
	joined := strings.Join(a.helpLines(), "\n")
	if strings.Contains(joined, "salt minions") || strings.Contains(joined, "nomad jobs") {
		t.Error("help documents Salt/Nomad shortcuts while unconfigured")
	}
	if strings.Contains(joined, "ask Claude") {
		t.Error("help documents ctrl+a Claude while claudeClient is nil")
	}
}

// TestKeybindingsDocInSync is a drift guard: docs/KEYBINDINGS.md must match
// what the help tables generate. If this fails, run: go generate ./ui
func TestKeybindingsDocInSync(t *testing.T) {
	data, err := os.ReadFile("../docs/KEYBINDINGS.md")
	if err != nil {
		t.Fatalf("read docs/KEYBINDINGS.md: %v (run: go generate ./ui)", err)
	}
	if want := KeybindingsMarkdown(); string(data) != want {
		t.Error("docs/KEYBINDINGS.md is out of sync with ui/help.go — run: go generate ./ui")
	}
}

// TestScreenNamesCoverAllScreens guards the generator's name table against
// the screenID const block: every screen with help entries must have a name.
func TestScreenNamesCoverAllScreens(t *testing.T) {
	for id := range screenHelp {
		if int(id) >= len(screenNames) {
			t.Errorf("screenID %d has help entries but no name in screenNames", id)
		}
	}
	if len(screenNames) != 23 {
		t.Errorf("screenNames has %d entries, want 23 (one per screenID)", len(screenNames))
	}
}
