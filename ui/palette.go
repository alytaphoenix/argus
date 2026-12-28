package ui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

// paletteEntry is one jump target in the ctrl+p section palette.
type paletteEntry struct {
	label  string
	screen screenID
	hint   string // e.g. "not configured" for unconfigured integrations
}

// paletteJumpMsg is emitted when the user picks a section in the palette.
type paletteJumpMsg struct{ screen screenID }

// PaletteModel is the ctrl+p section palette: a fuzzy-filterable list of all
// top-level sections so users can jump directly instead of tab-cycling
// through seventeen of them.
type PaletteModel struct {
	visible bool
	input   textinput.Model
	cursor  int
	all     []paletteEntry
	shown   []paletteEntry
}

func NewPaletteModel() PaletteModel {
	ti := textinput.New()
	ti.Placeholder = "jump to section…"
	ti.CharLimit = 64
	return PaletteModel{input: ti}
}

// Open shows the palette with the given entries and focuses the filter input.
func (m PaletteModel) Open(entries []paletteEntry) (PaletteModel, tea.Cmd) {
	m.visible = true
	m.all = entries
	m.cursor = 0
	m.input.SetValue("")
	m.refilter()
	return m, m.input.Focus()
}

func (m PaletteModel) Close() PaletteModel {
	m.visible = false
	m.input.Blur()
	return m
}

// refilter recomputes the visible entries from the filter text
// (case-insensitive substring match on the label).
func (m *PaletteModel) refilter() {
	q := strings.ToLower(strings.TrimSpace(m.input.Value()))
	m.shown = m.shown[:0]
	for _, e := range m.all {
		if q == "" || strings.Contains(strings.ToLower(e.label), q) {
			m.shown = append(m.shown, e)
		}
	}
	if m.cursor >= len(m.shown) {
		m.cursor = max(0, len(m.shown)-1)
	}
}

func (m PaletteModel) Update(msg tea.Msg) (PaletteModel, tea.Cmd) {
	key, ok := msg.(tea.KeyMsg)
	if !ok {
		var cmd tea.Cmd
		m.input, cmd = m.input.Update(msg)
		return m, cmd
	}
	switch key.String() {
	case "esc", "ctrl+p":
		return m.Close(), nil
	case "up", "ctrl+k":
		if m.cursor > 0 {
			m.cursor--
		}
		return m, nil
	case "down", "ctrl+j", "tab":
		if m.cursor < len(m.shown)-1 {
			m.cursor++
		}
		return m, nil
	case "enter":
		if m.cursor < len(m.shown) {
			screen := m.shown[m.cursor].screen
			return m.Close(), func() tea.Msg { return paletteJumpMsg{screen} }
		}
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.refilter()
	return m, cmd
}

func (m PaletteModel) View(w, h int) string {
	var b strings.Builder
	b.WriteString(styleBold.Render("  Jump to section") + "\n")
	b.WriteString("  " + m.input.View() + "\n\n")
	if len(m.shown) == 0 {
		b.WriteString(styleDim.Render("  no matching section") + "\n")
	}
	maxRows := max(1, h-8)
	for i, e := range m.shown {
		if i >= maxRows {
			b.WriteString(styleDim.Render("  …") + "\n")
			break
		}
		row := "  " + e.label
		if e.hint != "" {
			row += styleDim.Render("  (" + e.hint + ")")
		}
		if i == m.cursor {
			b.WriteString(styleSelected.Render(row) + "\n")
		} else {
			b.WriteString(row + "\n")
		}
	}
	b.WriteString("\n" + styleDim.Render("  ↑/↓ move · enter jump · esc close") + "\n")
	return b.String()
}
