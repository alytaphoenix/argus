package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/db"
)

// The uniform confirm rule (see confirm.go): only an explicit y/Y confirms.
func TestConfirmAnswer(t *testing.T) {
	for _, k := range []string{"y", "Y"} {
		if !confirmAnswer(k) {
			t.Errorf("confirmAnswer(%q) = false, want true", k)
		}
	}
	for _, k := range []string{"enter", "esc", "n", "N", "q", "up", "down", "tab", " ", "a", "ctrl+c", "ctrl+a"} {
		if confirmAnswer(k) {
			t.Errorf("confirmAnswer(%q) = true, want false — only y/Y may confirm", k)
		}
	}
}

// TestNoEnterConfirmInSources is a regression guard over the ui package
// sources: no key-case may pair a confirm key with enter, and no prompt may
// use the old "[Y/n]" label (which implied enter confirms). Wizard
// navigation steps that use enter to advance (e.g. maintenance's
// `case "enter", "y":`) are intentionally not matched by these patterns.
func TestNoEnterConfirmInSources(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	forbidden := []string{
		`"y", "Y", "enter"`,
		`"y", "enter"`,
		`[Y/n]`,
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		for _, pat := range forbidden {
			if strings.Contains(string(data), pat) {
				t.Errorf("%s contains forbidden confirm pattern %s — enter must never confirm a dialog", f, pat)
			}
		}
	}
}

// A destructive action must open a dialog, ignore enter, and only fire on y.
func TestLifecycleRunRequiresExplicitConfirm(t *testing.T) {
	m := NewLifecycleModel(nil, nil)
	m.policies = []db.VMLifecyclePolicy{{ID: 1, Name: "dev-cleanup", Tag: "dev-", Action: "stop", IdleHours: 1}}
	m.cursor = 0

	next, cmd := m.Update(keyMsg("r"))
	m = next
	if cmd != nil {
		t.Fatal("run policy fired without confirmation")
	}
	if !m.confirmRun {
		t.Fatal("expected a pending run confirmation")
	}

	// enter must cancel, not confirm.
	next, cmd = m.Update(keyMsg("enter"))
	m = next
	if cmd != nil {
		t.Fatal("enter confirmed a destructive action")
	}
	if m.confirmRun {
		t.Fatal("enter should have cancelled the dialog")
	}

	// y confirms and returns the run command.
	next, _ = m.Update(keyMsg("r"))
	m = next
	if _, cmd = m.Update(keyMsg("y")); cmd == nil {
		t.Fatal("y did not confirm the run")
	}
}

// The same rule on the resize apply-all path: "A" opens a dialog, enter
// cancels, y fires the batch.
func TestResizeApplyAllRequiresExplicitConfirm(t *testing.T) {
	m := NewResizeModel(nil, nil, api.Node{Name: "node"}, nil, nil)
	m.confirmKind = confirmResizeApplyAll

	next, cmd := m.Update(keyMsg("enter"))
	m = next
	if cmd != nil {
		t.Fatal("enter confirmed apply-all")
	}
	if m.confirmKind != confirmResizeNone {
		t.Fatal("enter should have cancelled the apply-all dialog")
	}
}
