package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/api"
)

// Salt key-management view (k key on the Salt tab). Pending minion keys are
// the enrollment queue for newly provisioned VMs: accept them here instead
// of digging through the Orch checklist. Destructive actions (reject,
// delete) go through the uniform y/Y confirmation.

type saltKeysView int

const (
	saltViewMinions saltKeysView = iota
	saltViewKeys
)

// saltKeyRow is one flat list row in the keys view.
type saltKeyRow struct {
	id     string
	status string // "pending" | "accepted" | "rejected" | "denied"
}

// keysLoadedMsg carries the wheel key.list_all result.
type keysLoadedMsg struct {
	keys *api.SaltKeys
	err  error
}

// saltKeyActionDoneMsg carries the outcome of an accept/reject/delete.
type saltKeyActionDoneMsg struct {
	notice string
	err    error
}

func (m SaltModel) fetchKeys() tea.Cmd {
	client := m.client
	return func() tea.Msg {
		if client == nil {
			return keysLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		keys, err := client.ListKeys(ctx)
		return keysLoadedMsg{keys: keys, err: err}
	}
}

// keyRows flattens the key lists into display order: pending first (the
// actionable enrollment queue), then accepted, rejected, denied.
func (m SaltModel) keyRows() []saltKeyRow {
	if m.keys == nil {
		return nil
	}
	var rows []saltKeyRow
	for _, id := range m.keys.Pending {
		rows = append(rows, saltKeyRow{id, "pending"})
	}
	for _, id := range m.keys.Accepted {
		rows = append(rows, saltKeyRow{id, "accepted"})
	}
	for _, id := range m.keys.Rejected {
		rows = append(rows, saltKeyRow{id, "rejected"})
	}
	for _, id := range m.keys.Denied {
		rows = append(rows, saltKeyRow{id, "denied"})
	}
	return rows
}

// doKeyAction runs the confirmed key operation and refreshes keys+minions.
func (m SaltModel) doKeyAction(action, minionID string) tea.Cmd {
	client := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		var err error
		switch action {
		case "accept":
			err = client.AcceptKey(ctx, minionID)
		case "reject":
			err = client.RejectKey(ctx, minionID)
		case "delete":
			err = client.DeleteKey(ctx, minionID)
		}
		if err != nil {
			return saltKeyActionDoneMsg{err: fmt.Errorf("%s %s: %w", action, minionID, err)}
		}
		return saltKeyActionDoneMsg{notice: fmt.Sprintf("%s key for %s", action, minionID)}
	}
}

// handleKeysViewKey processes keys while the keys view is active. Returns
// handled=true when the key was consumed.
func (m SaltModel) handleKeysViewKey(msg tea.KeyMsg) (SaltModel, tea.Cmd, bool) {
	rows := m.keyRows()

	// Confirmation prompt takes priority.
	if m.keyConfirm != "" {
		switch msg.String() {
		case "y", "Y":
			action := m.keyConfirm
			target := ""
			if m.keyCursor < len(rows) {
				target = rows[m.keyCursor].id
			}
			m.keyConfirm = ""
			if target == "" {
				return m, nil, true
			}
			m.keyActing = true
			return m, m.doKeyAction(action, target), true
		default:
			m.keyConfirm = ""
			return m, nil, true
		}
	}

	switch msg.String() {
	case "K", "esc", "b":
		m.view = saltViewMinions
		m.notice = ""
		return m, nil, true
	case "up", "k":
		if m.keyCursor > 0 {
			m.keyCursor--
		}
		return m, nil, true
	case "down", "j":
		if m.keyCursor < len(rows)-1 {
			m.keyCursor++
		}
		return m, nil, true
	case "a":
		if m.keyCursor < len(rows) && rows[m.keyCursor].status == "pending" {
			m.keyConfirm = "accept"
		} else {
			m.notice = "only pending keys can be accepted"
		}
		return m, nil, true
	case "r":
		if m.keyCursor < len(rows) && rows[m.keyCursor].status == "pending" {
			m.keyConfirm = "reject"
		} else {
			m.notice = "only pending keys can be rejected"
		}
		return m, nil, true
	case "d":
		if m.keyCursor < len(rows) {
			st := rows[m.keyCursor].status
			if st == "accepted" || st == "rejected" {
				m.keyConfirm = "delete"
			} else {
				m.notice = "only accepted or rejected keys can be deleted"
			}
		}
		return m, nil, true
	case "R":
		m.loading = true
		return m, tea.Batch(m.fetch(), m.fetchKeys()), true
	}
	return m, nil, false
}

// viewKeys renders the key-management view.
func (m SaltModel) viewKeys() string {
	var sb strings.Builder
	sb.WriteString(renderHeader("salt minions", "keys") + "\n\n")

	if m.keysErr != nil {
		sb.WriteString(styleError.Render("  cannot list keys: "+m.keysErr.Error()) + "\n\n")
		sb.WriteString(styleHelp.Render("  R retry · k back to minions"))
		return sb.String()
	}

	rows := m.keyRows()
	if len(rows) == 0 {
		sb.WriteString(styleDim.Render("  no minion keys known to the master") + "\n\n")
		sb.WriteString("  " + saltKeysHelpStr() + "\n")
		return sb.String()
	}

	header := fmt.Sprintf("  %-28s %s", "MINION", "KEY STATUS")
	sb.WriteString(styleSubtle.Render(header) + "\n")
	sb.WriteString(styleDim.Render("  "+strings.Repeat("─", max(m.width-4, 60))) + "\n")

	for i, r := range rows {
		var dot, label string
		switch r.status {
		case "pending":
			dot, label = stylePaused.Render("◐"), stylePaused.Render("pending — press a to accept")
		case "accepted":
			dot, label = styleRunning.Render("●"), styleDim.Render("accepted")
		case "rejected":
			dot, label = styleStopped.Render("○"), styleDim.Render("rejected")
		default:
			dot, label = styleStopped.Render("○"), styleDim.Render("denied")
		}
		line := fmt.Sprintf("  %-28s %s %s", truncate(r.id, 28), dot, label)
		writeRow(&sb, line, i == m.keyCursor)
	}

	sb.WriteString("\n")
	switch {
	case m.keyConfirm != "" && m.keyCursor < len(rows):
		verb := map[string]string{"accept": "Accept", "reject": "Reject", "delete": "Delete"}[m.keyConfirm]
		sb.WriteString(stylePaused.Render(fmt.Sprintf("  %s key for %q? [y/N]", verb, rows[m.keyCursor].id)) + "\n")
	case m.keyActing:
		sb.WriteString("  " + m.spinner.View() + " working...\n")
	case m.err != nil:
		sb.WriteString(styleError.Render("  ✗ "+m.err.Error()) + "\n")
	case m.notice != "":
		sb.WriteString(styleRunning.Render("  ✓ "+m.notice) + "\n")
	default:
		sb.WriteString("\n")
	}

	sb.WriteString("\n  " + saltKeysHelpStr() + "\n")
	return sb.String()
}
