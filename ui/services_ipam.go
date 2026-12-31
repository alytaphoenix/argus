package ui

import (
	"fmt"
	"net/netip"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/db"
	"github.com/alytaphoenix/argus/ipam"
)

// IPAM tab: subnets, IP assignments, and conflict detection against the
// observed inventory (service registry, service hosts, provisioned VMs).

const ipamFieldCount = 4

// ipamRowKind classifies a row in the flattened IPAM list.
type ipamRowKind int

const (
	ipamRowHeader ipamRowKind = iota
	ipamRowSubnet
	ipamRowAssignment
	ipamRowConflict
)

// ipamRow is one display row; idx indexes into the matching slice.
type ipamRow struct {
	kind ipamRowKind
	idx  int
}

func newIPAMFields() [ipamFieldCount]textinput.Model {
	var fields [ipamFieldCount]textinput.Model
	for i := range fields {
		ti := textinput.New()
		ti.CharLimit = 120
		fields[i] = ti
	}
	return fields
}

// ipamRows flattens subnets, assignments, and conflicts into display rows
// with section headers. Used by both the view and key handling so the cursor
// always matches what is on screen.
func (m ServicesModel) ipamRows() []ipamRow {
	rows := []ipamRow{{kind: ipamRowHeader}}
	for i := range m.ipamSubnets {
		rows = append(rows, ipamRow{kind: ipamRowSubnet, idx: i})
	}
	rows = append(rows, ipamRow{kind: ipamRowHeader})
	for i := range m.ipamAssignments {
		rows = append(rows, ipamRow{kind: ipamRowAssignment, idx: i})
	}
	rows = append(rows, ipamRow{kind: ipamRowHeader})
	for i := range m.ipamConflicts {
		rows = append(rows, ipamRow{kind: ipamRowConflict, idx: i})
	}
	return rows
}

// ipamRowAt returns the row under the cursor, skipping headers.
func (m ServicesModel) ipamRowAt(cursor int) (ipamRow, bool) {
	rows := m.ipamRows()
	// Count only selectable (non-header) rows.
	selectable := 0
	for _, r := range rows {
		if r.kind == ipamRowHeader {
			continue
		}
		if selectable == cursor {
			return r, true
		}
		selectable++
	}
	return ipamRow{}, false
}

func (m ServicesModel) ipamSelectableCount() int {
	n := 0
	for _, r := range m.ipamRows() {
		if r.kind != ipamRowHeader {
			n++
		}
	}
	return n
}

// loadIPAM reads subnets + assignments and runs conflict detection against
// the observed inventory.
func (m ServicesModel) loadIPAM() tea.Cmd {
	database := m.database
	return func() tea.Msg {
		if database == nil {
			return ipamLoadedMsg{err: fmt.Errorf("no database")}
		}
		subnets, err := database.Subnets()
		if err != nil {
			return ipamLoadedMsg{err: err}
		}
		assignments, err := database.IPAssignments()
		if err != nil {
			return ipamLoadedMsg{err: err}
		}
		observed := ipam.ObservedFromDB(database)
		return ipamLoadedMsg{
			subnets:     subnets,
			assignments: assignments,
			conflicts:   ipam.Detect(subnets, assignments, observed),
		}
	}
}

func (m ServicesModel) updateIPAM(msg tea.Msg) (ServicesModel, tea.Cmd, bool) {
	switch msg := msg.(type) {
	case ipamLoadedMsg:
		m.ipamLoaded = true
		if msg.err != nil {
			m.notice = "IPAM: " + msg.err.Error()
			return m, nil, true
		}
		m.ipamSubnets = msg.subnets
		m.ipamAssignments = msg.assignments
		m.ipamConflicts = msg.conflicts
		if m.ipamCursor >= m.ipamSelectableCount() {
			m.ipamCursor = 0
		}
		return m, nil, true

	case ipamSavedMsg:
		m.addingIPAM = false
		if msg.err != nil {
			m.notice = "IPAM save failed: " + msg.err.Error()
		} else {
			m.notice = "saved"
			m.resetIPAMForm()
		}
		return m, m.loadIPAM(), true

	case ipamDeletedMsg:
		m.ipamConfirmDelete = false
		if msg.err != nil {
			m.notice = "IPAM delete failed: " + msg.err.Error()
		} else {
			m.notice = "deleted"
		}
		return m, m.loadIPAM(), true
	}
	return m, nil, false
}

func (m ServicesModel) handleIPAMTab(key string) (ServicesModel, tea.Cmd) {
	// Delete confirmation owns the keyboard first.
	if m.ipamConfirmDelete {
		if confirmAnswer(key) {
			row := m.ipamPendingRow
			m.ipamConfirmDelete = false
			return m, m.deleteIPAMRowCmd(row)
		}
		m.ipamConfirmDelete = false
		m.notice = "cancelled"
		return m, nil
	}

	switch key {
	case "up", "k":
		if m.ipamCursor > 0 {
			m.ipamCursor--
		}
		return m, nil
	case "down", "j":
		if m.ipamCursor < m.ipamSelectableCount()-1 {
			m.ipamCursor++
		}
		return m, nil
	case "a":
		m.openIPAMForm("assignment")
		return m, textinput.Blink
	case "s":
		m.openIPAMForm("subnet")
		return m, textinput.Blink
	case "d":
		row, ok := m.ipamRowAt(m.ipamCursor)
		if !ok {
			return m, nil
		}
		if row.kind == ipamRowConflict {
			m.notice = "conflicts clear when the underlying data is fixed"
			return m, nil
		}
		m.ipamConfirmDelete = true
		m.ipamPendingRow = row
		return m, nil
	case "r":
		return m, m.loadIPAM()
	}
	return m, nil
}

func (m *ServicesModel) openIPAMForm(mode string) {
	m.addingIPAM = true
	m.ipamFormMode = mode
	m.ipamFieldFocus = 0
	m.resetIPAMForm()
	if mode == "subnet" {
		m.ipamFields[0].Placeholder = "cidr (e.g. 192.168.0.0/24)"
		m.ipamFields[1].Placeholder = "name (optional)"
		m.ipamFields[2].Placeholder = "vlan (optional)"
		m.ipamFields[3].Placeholder = "notes (optional)"
	} else {
		m.ipamFields[0].Placeholder = "ip (e.g. 192.168.0.10)"
		m.ipamFields[1].Placeholder = "hostname"
		m.ipamFields[2].Placeholder = ""
		m.ipamFields[3].Placeholder = "notes (optional)"
	}
	m.ipamFields[0].Focus()
}

func (m *ServicesModel) resetIPAMForm() {
	for i := range m.ipamFields {
		m.ipamFields[i].Blur()
		m.ipamFields[i].SetValue("")
	}
	m.ipamFieldFocus = 0
}

// ipamFormFieldCount is 4 for subnets, 3 for assignments (no vlan field).
func (m ServicesModel) ipamFormFieldCount() int {
	if m.ipamFormMode == "subnet" {
		return ipamFieldCount
	}
	return 3
}

func (m ServicesModel) handleIPAMForm(key string, msg tea.KeyMsg) (ServicesModel, tea.Cmd) {
	count := m.ipamFormFieldCount()
	switch key {
	case "esc":
		m.addingIPAM = false
		m.resetIPAMForm()
		return m, nil
	case "tab", "down", "enter":
		if key == "enter" && m.ipamFieldFocus == count-1 {
			return m, m.saveIPAMFormCmd()
		}
		m.ipamFields[m.ipamFieldFocus].Blur()
		m.ipamFieldFocus = (m.ipamFieldFocus + 1) % count
		m.ipamFields[m.ipamFieldFocus].Focus()
		return m, nil
	case "shift+tab", "up":
		m.ipamFields[m.ipamFieldFocus].Blur()
		m.ipamFieldFocus = (m.ipamFieldFocus - 1 + count) % count
		m.ipamFields[m.ipamFieldFocus].Focus()
		return m, nil
	}
	var cmd tea.Cmd
	m.ipamFields[m.ipamFieldFocus], cmd = m.ipamFields[m.ipamFieldFocus].Update(msg)
	return m, cmd
}

func (m ServicesModel) saveIPAMFormCmd() tea.Cmd {
	database := m.database
	mode := m.ipamFormMode
	values := [ipamFieldCount]string{}
	for i := range m.ipamFields {
		values[i] = strings.TrimSpace(m.ipamFields[i].Value())
	}
	return func() tea.Msg {
		if database == nil {
			return ipamSavedMsg{err: fmt.Errorf("no database")}
		}
		if mode == "subnet" {
			if values[0] == "" {
				return ipamSavedMsg{err: fmt.Errorf("cidr is required")}
			}
			if _, err := ipam.ParseSubnet(values[0]); err != nil {
				return ipamSavedMsg{err: err}
			}
			var vlan int
			fmt.Sscanf(values[2], "%d", &vlan)
			_, err := database.SaveSubnet(db.Subnet{
				CIDR: values[0], Name: values[1], VLAN: vlan, Notes: values[3],
			})
			return ipamSavedMsg{err: err}
		}
		if values[0] == "" {
			return ipamSavedMsg{err: fmt.Errorf("ip is required")}
		}
		if _, err := netip.ParseAddr(values[0]); err != nil {
			return ipamSavedMsg{err: fmt.Errorf("invalid ip: %v", err)}
		}
		if values[1] == "" {
			return ipamSavedMsg{err: fmt.Errorf("hostname is required")}
		}
		_, err := database.SaveIPAssignment(db.IPAssignment{
			IP: values[0], Hostname: values[1], Notes: values[3],
		})
		return ipamSavedMsg{err: err}
	}
}

func (m ServicesModel) deleteIPAMRowCmd(row ipamRow) tea.Cmd {
	database := m.database
	return func() tea.Msg {
		if database == nil {
			return ipamDeletedMsg{err: fmt.Errorf("no database")}
		}
		switch row.kind {
		case ipamRowSubnet:
			if row.idx < len(m.ipamSubnets) {
				return ipamDeletedMsg{err: database.DeleteSubnet(m.ipamSubnets[row.idx].ID)}
			}
		case ipamRowAssignment:
			if row.idx < len(m.ipamAssignments) {
				return ipamDeletedMsg{err: database.DeleteIPAssignment(m.ipamAssignments[row.idx].ID)}
			}
		}
		return ipamDeletedMsg{err: fmt.Errorf("nothing to delete")}
	}
}

// ipamRowDescription renders a human-readable label for the confirm prompt.
func (m ServicesModel) ipamRowDescription(row ipamRow) string {
	switch row.kind {
	case ipamRowSubnet:
		if row.idx < len(m.ipamSubnets) {
			return fmt.Sprintf("subnet %s", m.ipamSubnets[row.idx].CIDR)
		}
	case ipamRowAssignment:
		if row.idx < len(m.ipamAssignments) {
			a := m.ipamAssignments[row.idx]
			return fmt.Sprintf("assignment %s (%s)", a.IP, a.Hostname)
		}
	}
	return "entry"
}

func (m ServicesModel) viewIPAM(height int) string {
	var b strings.Builder
	if m.addingIPAM {
		return m.viewIPAMForm()
	}

	rows := m.ipamRows()
	usage := ipam.Usage(m.ipamSubnets, m.ipamAssignments)

	cursor := 0
	line := 0
	for _, r := range rows {
		if line >= height-1 {
			break
		}
		switch r.kind {
		case ipamRowHeader:
			switch cursor {
			case 0:
				b.WriteString(styleSubtle.Render("  Subnets (s add)") + "\n")
			case 1:
				b.WriteString(styleSubtle.Render("  Assignments (a add)") + "\n")
			default:
				b.WriteString(styleSubtle.Render(fmt.Sprintf("  Conflicts (%d)", len(m.ipamConflicts))) + "\n")
			}
			cursor++
			line++
		case ipamRowSubnet:
			s := m.ipamSubnets[r.idx]
			name := s.Name
			if name == "" {
				name = "—"
			}
			vlan := ""
			if s.VLAN != 0 {
				vlan = fmt.Sprintf(" vlan %d", s.VLAN)
			}
			text := fmt.Sprintf("  %-20s %-16s%s  %d assigned", s.CIDR, truncate(name, 16), vlan, usage[s.ID])
			b.WriteString(m.ipamRowRender(r, text) + "\n")
			line++
		case ipamRowAssignment:
			a := m.ipamAssignments[r.idx]
			subnet := ipam.SubnetOf(m.ipamSubnets, a.IP)
			if subnet == "" {
				subnet = "?"
			}
			text := fmt.Sprintf("  %-16s %-20s %-12s %s", a.IP, truncate(a.Hostname, 20), truncate(subnet, 12), truncate(a.Notes, 24))
			b.WriteString(m.ipamRowRender(r, text) + "\n")
			line++
		case ipamRowConflict:
			c := m.ipamConflicts[r.idx]
			mark := styleDim.Render("·")
			if c.Severity() == 0 {
				mark = styleError.Render("!")
			} else if c.Severity() == 1 {
				mark = stylePaused.Render("◐")
			}
			text := fmt.Sprintf("  %s %-16s %s", mark, truncate(c.IP, 16), truncate(c.Detail, 60))
			b.WriteString(m.ipamRowRender(r, text) + "\n")
			line++
		}
	}
	if len(m.ipamSubnets) == 0 && len(m.ipamAssignments) == 0 {
		b.WriteString(styleDim.Render("  No subnets or assignments yet. Press s to add a subnet, a to reserve an IP.\n"))
	}
	return b.String()
}

// ipamRowRender renders one selectable row, highlighting the cursor row.
func (m ServicesModel) ipamRowRender(row ipamRow, text string) string {
	// Find this row's selectable index.
	idx := 0
	for _, r := range m.ipamRows() {
		if r.kind == ipamRowHeader {
			continue
		}
		if r == row {
			break
		}
		idx++
	}
	if idx == m.ipamCursor {
		return styleSelected.Render(truncate(text, m.width))
	}
	return truncate(text, m.width)
}

func (m ServicesModel) viewIPAMForm() string {
	var b strings.Builder
	title := "Add IP assignment"
	if m.ipamFormMode == "subnet" {
		title = "Add subnet"
	}
	b.WriteString(styleSubtle.Render("  "+title) + "\n\n")
	count := m.ipamFormFieldCount()
	for i := 0; i < count; i++ {
		b.WriteString(fmt.Sprintf("  %s\n", m.ipamFields[i].View()))
	}
	b.WriteString("\n  " + styleDim.Render("tab/enter next · enter on last saves · esc cancel"))
	return b.String()
}

func (m ServicesModel) ipamHelpString() string {
	if m.addingIPAM {
		return "  tab/enter advance · esc cancel"
	}
	if m.ipamConfirmDelete {
		return ""
	}
	return "  ↑/↓ navigate · a add assignment · s add subnet · d delete (confirms) · r rescan"
}
