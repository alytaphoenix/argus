package ui

import (
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/api"
)

// Section order must be stable regardless of which integrations are
// configured — tab positions must never shift under muscle memory.
func TestSectionRootsStable(t *testing.T) {
	bare := App{}
	if got := len(bare.sectionRoots()); got != 17 {
		t.Errorf("unconfigured app: sectionRoots = %d, want 17 (all sections always present)", got)
	}
	full := App{saltClient: &api.SaltClient{}, nomadClient: &api.NomadClient{}}
	if got := len(full.sectionRoots()); got != 17 {
		t.Errorf("configured app: sectionRoots = %d, want 17", got)
	}
	for i, r := range bare.sectionRoots() {
		if r != full.sectionRoots()[i] {
			t.Errorf("section order differs at %d: %v vs %v", i, r, full.sectionRoots()[i])
		}
	}
}

// Drill-down pushes onto the back-stack; lateral moves do not; backMsg pops.
func TestNavigateBackStack(t *testing.T) {
	a := App{screen: screenNodes, initialized: map[screenID]bool{screenNodes: true}}
	a.navigate(screenGuests, true)
	a.navigate(screenDetail, true)
	if len(a.navStack) != 2 {
		t.Fatalf("navStack = %d, want 2 after two drill-downs", len(a.navStack))
	}
	a.navigate(screenSecurity, false) // lateral: no push
	if len(a.navStack) != 2 {
		t.Fatalf("lateral move pushed onto navStack: %d", len(a.navStack))
	}

	next, _ := a.Update(backMsg{})
	a = next.(App)
	if a.screen != screenGuests {
		t.Errorf("first back = %v, want screenGuests (stack top)", a.screen)
	}
	next, _ = a.Update(backMsg{})
	a = next.(App)
	if a.screen != screenNodes {
		t.Errorf("second back = %v, want screenNodes", a.screen)
	}
	// Empty stack: fallback must not panic and stays on a root.
	next, _ = a.Update(backMsg{})
	a = next.(App)
	if a.screen != screenNodes {
		t.Errorf("back with empty stack = %v, want screenNodes", a.screen)
	}
}

// Section models are constructed once and then preserved: switching away
// and back must not discard cursor/state.
func TestSwitchSectionPreservesModelState(t *testing.T) {
	a := App{
		screen:      screenNodes,
		initialized: map[screenID]bool{screenNodes: true},
		width:       80,
		height:      24,
	}
	next, _ := a.switchSection(screenSettings)
	a = next
	if !a.initialized[screenSettings] {
		t.Fatal("settings not marked initialized after first visit")
	}
	a.settings.cursor = 5 // simulate user state

	next, _ = a.switchSection(screenNodes)
	a = next
	next, _ = a.switchSection(screenSettings)
	a = next
	if a.settings.cursor != 5 {
		t.Errorf("settings cursor = %d after round-trip, want 5 (state preserved)", a.settings.cursor)
	}
}

// Unconfigured integrations still get their screen (showing a
// not-configured state) instead of being unreachable.
func TestSwitchSectionUnconfiguredIntegration(t *testing.T) {
	a := App{
		screen:      screenNodes,
		initialized: map[screenID]bool{screenNodes: true},
		width:       80,
		height:      24,
	}
	next, cmd := a.switchSection(screenSalt) // saltClient == nil
	a = next
	if a.screen != screenSalt {
		t.Errorf("screen = %v, want screenSalt", a.screen)
	}
	if cmd != nil {
		t.Error("unconfigured salt should not run Init commands")
	}
	if !a.initialized[screenSalt] {
		t.Error("salt not marked initialized")
	}
	view := a.salt.View()
	if !strings.Contains(view, "not configured") {
		t.Errorf("salt view should show not-configured state, got: %.200q", view)
	}
}

// The palette filters entries and emits a jump message on enter.
func TestPaletteFilterAndJump(t *testing.T) {
	entries := []paletteEntry{
		{label: "Proxmox", screen: screenNodes},
		{label: "Salt", screen: screenSalt},
		{label: "Security", screen: screenSecurity},
	}
	m := NewPaletteModel()
	m, _ = m.Open(entries)
	if !m.visible || len(m.shown) != 3 {
		t.Fatalf("open: visible=%v shown=%d, want true/3", m.visible, len(m.shown))
	}

	m.input.SetValue("sec")
	m.refilter()
	if len(m.shown) != 1 || m.shown[0].screen != screenSecurity {
		t.Fatalf("filter 'sec': shown=%v, want [Security]", m.shown)
	}

	m2, cmd := m.Update(keyMsg("enter"))
	if cmd == nil {
		t.Fatal("enter emitted no command")
	}
	jump, ok := cmd().(paletteJumpMsg)
	if !ok || jump.screen != screenSecurity {
		t.Errorf("jump msg = %#v, want paletteJumpMsg{screenSecurity}", cmd())
	}
	if m2.visible {
		t.Error("palette should close after jump")
	}

	m3, _ := m.Open(entries)
	m3, _ = m3.Update(keyMsg("esc"))
	if m3.visible {
		t.Error("esc should close the palette")
	}
}

// ctrl+p opens the palette from the app; picking an entry switches section.
func TestAppPaletteOpenAndJump(t *testing.T) {
	a := App{
		screen:      screenNodes,
		initialized: map[screenID]bool{screenNodes: true},
		palette:     NewPaletteModel(),
		width:       80,
		height:      24,
	}
	next, _ := a.Update(keyMsg("ctrl+p"))
	a = next.(App)
	if !a.palette.visible {
		t.Fatal("ctrl+p did not open the palette")
	}
	if len(a.palette.shown) != 17 {
		t.Errorf("palette shows %d entries, want 17", len(a.palette.shown))
	}
	// Jump to the first entry (Proxmox → already there); use filter instead.
	a.palette.input.SetValue("security")
	a.palette.refilter()
	next, cmd := a.Update(keyMsg("enter"))
	a = next.(App)
	if cmd == nil {
		t.Fatal("enter in palette emitted no command")
	}
	// Execute the jump message through Update.
	next, _ = a.Update(cmd())
	a = next.(App)
	if a.screen != screenSecurity {
		t.Errorf("after palette jump screen = %v, want screenSecurity", a.screen)
	}
	if a.palette.visible {
		t.Error("palette still visible after jump")
	}
}
