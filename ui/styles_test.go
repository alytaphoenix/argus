package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeTextDropsControlSequences(t *testing.T) {
	in := "\x1b[31mred\x1b[0m\x00a\nb\tc\u202e"
	got := sanitizeText(in)
	for _, bad := range []string{"\x1b", "\x00", "\n", "\t", "\u202e"} {
		if strings.ContainsRune(got, []rune(bad)[0]) {
			t.Fatalf("sanitizeText left %q in %q", bad, got)
		}
	}
	if got != "[31mred[0ma b c" {
		t.Fatalf("sanitizeText = %q", got)
	}
}

func TestTruncateSanitizes(t *testing.T) {
	if got := truncate("\x1b[2Jevil", 20); strings.ContainsRune(got, '\x1b') {
		t.Fatalf("truncate left an escape: %q", got)
	}
}

// TestRenderHeader locks the standard breadcrumb shape every in-app screen
// uses: pink app title, dim separators, bold segments.
func TestRenderHeader(t *testing.T) {
	one := renderHeader("metrics")
	if !strings.Contains(one, "⚡ argus") || !strings.Contains(one, "metrics") {
		t.Errorf("renderHeader single segment = %q", one)
	}
	if n := strings.Count(one, " › "); n != 1 {
		t.Errorf("single-segment header should have exactly one separator, got %d: %q", n, one)
	}

	two := renderHeader("salt", "minion-1")
	if n := strings.Count(two, " › "); n != 2 {
		t.Errorf("two-segment header should have two separators, got %d: %q", n, two)
	}
	// Order: app title, then segments in order.
	ia := strings.Index(two, "⚡ argus")
	is := strings.Index(two, "salt")
	id := strings.Index(two, "minion-1")
	if !(ia < is && is < id) {
		t.Errorf("header segment order wrong: %q", two)
	}
}

// TestWriteRow locks cursor-list row rendering: the selected row goes through
// styleSelected, others pass through unchanged. (Asserted against the kit
// style directly so the test does not depend on the terminal color profile.)
func TestWriteRow(t *testing.T) {
	var b strings.Builder
	writeRow(&b, "plain row", false)
	if b.String() != "plain row\n" {
		t.Errorf("unselected row = %q, want pass-through", b.String())
	}

	b.Reset()
	writeRow(&b, "selected row", true)
	if want := styleSelected.Render("selected row") + "\n"; b.String() != want {
		t.Errorf("selected row = %q, want styleSelected rendering %q", b.String(), want)
	}
}

// TestNoInlineStyleDuplicates is a drift guard: screens must use the shared
// style kit (styles.go) instead of re-creating inline lipgloss styles that
// duplicate kit entries. Dynamic-color styles (Foreground(clr)) and the kit
// definitions themselves are exempt.
func TestNoInlineStyleDuplicates(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	forbidden := []string{
		"lipgloss.NewStyle().Foreground(colorGreen).Render(",
		"lipgloss.NewStyle().Foreground(colorRed).Render(",
		"lipgloss.NewStyle().Foreground(colorYellow).Render(",
		"lipgloss.NewStyle().Foreground(colorPurple).Render(",
		"lipgloss.NewStyle().Foreground(colorWhite).Render(",
		"lipgloss.NewStyle().Foreground(colorWhite).Faint(true).Render(",
		"lipgloss.NewStyle().Foreground(colorRed).Bold(true).Render(",
		"lipgloss.NewStyle().Foreground(colorGreen).Bold(true).Render(",
		"lipgloss.NewStyle().Foreground(colorYellow).Bold(true).Render(",
		"lipgloss.NewStyle().Foreground(colorPink).Bold(true)",
		"= lipgloss.NewStyle().Foreground(colorGreen)\n",
		"= lipgloss.NewStyle().Foreground(colorRed)\n",
		"= lipgloss.NewStyle().Foreground(colorYellow)\n",
		"= lipgloss.NewStyle().Foreground(colorPurple)\n",
		"= lipgloss.NewStyle().Foreground(colorRed).Bold(true)\n",
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "styles.go" {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		for _, pat := range forbidden {
			if strings.Contains(string(data), pat) {
				t.Errorf("%s contains inline style duplicate %q — use the styles.go kit", f, pat)
			}
		}
	}
}

// TestNoBreadcrumbDuplicates is a drift guard: the "⚡ argus" breadcrumb
// literal must live only in renderHeader (styles.go); screens call the
// helper instead of re-building the header by hand.
func TestNoBreadcrumbDuplicates(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatalf("glob: %v", err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") || f == "styles.go" {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("read %s: %v", f, err)
		}
		if strings.Contains(string(data), "⚡ argus") {
			t.Errorf("%s builds the app breadcrumb by hand — call renderHeader() instead", f)
		}
	}
}
