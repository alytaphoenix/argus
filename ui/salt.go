package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
)

type SaltModel struct {
	client  *api.SaltClient
	cfg     config.Config
	minions []api.Minion
	cursor  int
	loading bool
	acting  bool
	notice  string
	err     error
	width   int
	height  int
	spinner spinner.Model

	confirmApply      bool              // true when awaiting y/n confirmation to apply highstate
	confirmDistribute bool              // true when awaiting y/n to push the argus SSH pubkey to minions
	actingTarget      string            // minion ID the in-flight dispatch/poll targets
	polling           map[string]string // JID → minion ID, for in-flight result polls
	setup             *SaltSetupModel   // guided setup form (s key); nil when inactive

	// Key management (k key) — see salt_keys.go.
	view       saltKeysView
	keys       *api.SaltKeys
	keysErr    error
	keyCursor  int
	keyConfirm string // "accept" | "reject" | "delete" while awaiting y/N
	keyActing  bool
}

func NewSaltModel(client *api.SaltClient, cfg config.Config) SaltModel {
	s := newSpinner()
	return SaltModel{client: client, cfg: cfg, loading: true, spinner: s, polling: make(map[string]string)}
}

func (m SaltModel) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, m.fetch(), m.fetchKeys())
}

func (m SaltModel) fetch() tea.Cmd {
	client := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		minions, err := client.Minions(ctx)
		if err != nil {
			return errMsg{err}
		}
		return minionsLoadedMsg{minions}
	}
}

func (m SaltModel) doApplyHighstate() tea.Cmd {
	// Use the target captured when the confirmation was armed, not the
	// current cursor — a concurrent minion-list refresh while the y/n
	// confirm is pending must not retarget or lose the dispatch.
	target := m.actingTarget
	if target == "" {
		return nil
	}
	client := m.client
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		jid, err := client.ApplyState(ctx, target, "")
		if err != nil {
			return saltActionDoneMsg{err: err}
		}
		return saltActionDoneMsg{notice: "highstate dispatched — JID " + jid, jid: jid}
	}
}

// pollJobResult waits saltPollInterval then checks whether the Salt job has
// returned a result. On each tick it returns either saltPollTickMsg (retry)
// or saltPollResultMsg (done / gave up). Mirrors SaltDetailModel.pollJobResult
// (ui/salt_detail.go), minus the local DB event bookkeeping this list-level
// screen doesn't have.
func (m SaltModel) pollJobResult(jid string, attempt int) tea.Cmd {
	client := m.client
	return func() tea.Msg {
		time.Sleep(saltPollInterval)

		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		done, success, failedStates, err := client.JobResult(ctx, jid)
		if err != nil || !done {
			if attempt+1 >= saltPollMaxTries {
				return saltPollResultMsg{jid: jid, done: true, success: false, errMsg: "timed out"}
			}
			return saltPollTickMsg{jid: jid, attempt: attempt + 1}
		}

		errMsg := ""
		if !success && len(failedStates) > 0 {
			// Truncate very long state ID lists.
			if len(failedStates) > 3 {
				errMsg = strings.Join(failedStates[:3], ", ") +
					fmt.Sprintf(" (+%d more)", len(failedStates)-3)
			} else {
				errMsg = "failed: " + strings.Join(failedStates, ", ")
			}
		}
		return saltPollResultMsg{jid: jid, done: true, success: success, errMsg: errMsg}
	}
}

func (m SaltModel) Update(msg tea.Msg) (SaltModel, tea.Cmd) {
	// Guided setup takes over the screen while active.
	if m.setup != nil {
		next, cmd := m.setup.Update(msg)
		m.setup = &next
		switch {
		case m.setup.done:
			updated := m.setup.updated
			m.setup = nil
			return m, func() tea.Msg { return saltSetupDoneMsg{updatedCfg: updated} }
		case m.setup.cancelled:
			m.setup = nil
			return m, nil
		}
		return m, cmd
	}

	if m.client == nil {
		// Not configured: only allow back/quit navigation, the guided
		// setup, and ignore other actions.
		if key, ok := msg.(tea.KeyMsg); ok {
			switch key.String() {
			case "s":
				setup := NewSaltSetupModel(m.cfg)
				m.setup = &setup
				return m, setup.Init()
			case "b", "esc":
				return m, func() tea.Msg { return backMsg{} }
			case "q":
				return m, tea.Quit
			}
		}
		return m, nil
	}
	switch msg := msg.(type) {
	case minionsLoadedMsg:
		m.minions = msg.minions
		m.loading = false
		m.err = nil
		if m.cursor >= len(m.minions) && len(m.minions) > 0 {
			m.cursor = len(m.minions) - 1
		}
		return m, nil

	case keysLoadedMsg:
		m.keys = msg.keys
		m.keysErr = msg.err
		if rows := m.keyRows(); m.keyCursor >= len(rows) && len(rows) > 0 {
			m.keyCursor = len(rows) - 1
		}
		return m, nil

	case saltKeyActionDoneMsg:
		m.keyActing = false
		m.err = msg.err
		if msg.err == nil {
			m.notice = msg.notice
		}
		// Refresh keys and minions so the lists reflect the change.
		return m, tea.Batch(m.fetchKeys(), m.fetch())

	case saltSSHKeysDistributedMsg:
		m.acting = false
		if msg.err != nil {
			m.err = msg.err
		} else {
			m.err = nil
			m.notice = msg.notice
		}
		return m, nil

	case saltActionDoneMsg:
		m.acting = false
		m.err = msg.err
		if msg.err == nil {
			m.notice = msg.notice
		}
		if msg.err == nil && msg.jid != "" {
			if m.polling == nil {
				m.polling = make(map[string]string)
			}
			m.polling[msg.jid] = m.actingTarget
			return m, m.pollJobResult(msg.jid, 0)
		}
		return m, nil

	case saltPollTickMsg:
		// Ignore JIDs this screen didn't dispatch — e.g. a poll started here
		// can be delivered after the user has navigated into the minion
		// detail screen (and vice versa), since tea.Cmd results route to
		// whichever screen is active when they land, not the one that
		// launched them.
		if _, mine := m.polling[msg.jid]; !mine {
			return m, nil
		}
		// Job not done yet — fire another poll round.
		return m, m.pollJobResult(msg.jid, msg.attempt)

	case saltPollResultMsg:
		target, mine := m.polling[msg.jid]
		if !mine {
			return m, nil
		}
		delete(m.polling, msg.jid)
		if target == "" {
			target = "minion"
		}
		if msg.done {
			shortJID := msg.jid[:min8(msg.jid)]
			if msg.success {
				m.err = nil
				m.notice = fmt.Sprintf("highstate on %s: success (JID %s)", target, shortJID)
			} else {
				errDetail := msg.errMsg
				if errDetail == "" {
					errDetail = "highstate failed"
				}
				m.err = fmt.Errorf("highstate on %s: %s (JID %s)", target, errDetail, shortJID)
			}
		}
		return m, nil

	case errMsg:
		m.err = msg.err
		m.loading = false
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case tea.KeyMsg:
		if m.view == saltViewKeys {
			next, cmd, handled := m.handleKeysViewKey(msg)
			if handled {
				return next, cmd
			}
			// Swallow keys the keys view doesn't use (except quit) so they
			// can't trigger minions-view actions against the wrong cursor.
			switch msg.String() {
			case "q", "ctrl+c":
				return m, tea.Quit
			}
			return m, nil
		}
		if m.confirmApply {
			switch msg.String() {
			case "y", "Y":
				m.confirmApply = false
				m.acting = true
				m.notice = ""
				m.err = nil
				return m, m.doApplyHighstate()
			default:
				m.confirmApply = false
			}
			return m, nil
		}
		if m.confirmDistribute {
			switch msg.String() {
			case "y", "Y":
				m.confirmDistribute = false
				m.acting = true
				m.notice = ""
				m.err = nil
				return m, m.doDistributeSSHKey()
			default:
				m.confirmDistribute = false
				m.notice = "cancelled"
			}
			return m, nil
		}

		switch {
		case key.Matches(msg, keys.Quit):
			return m, tea.Quit
		case key.Matches(msg, keys.Back):
			return m, func() tea.Msg { return backMsg{} }
		case key.Matches(msg, keys.Up):
			if m.cursor > 0 {
				m.cursor--
			}
			m.notice = ""
		case key.Matches(msg, keys.Down):
			if m.cursor < len(m.minions)-1 {
				m.cursor++
			}
			m.notice = ""
		case key.Matches(msg, keys.Enter):
			if len(m.minions) > 0 {
				selected := m.minions[m.cursor]
				return m, func() tea.Msg { return minionSelectedMsg{selected} }
			}
		case key.Matches(msg, keys.SaltApply):
			if len(m.minions) > 0 && m.minions[m.cursor].Online {
				m.actingTarget = m.minions[m.cursor].ID
				m.confirmApply = true
				m.notice = ""
			}
		case key.Matches(msg, keys.Refresh):
			m.loading = true
			m.notice = ""
			m.err = nil
			return m, tea.Batch(m.fetch(), m.fetchKeys())
		case msg.String() == "K":
			m.view = saltViewKeys
			m.notice = ""
			m.keyCursor = 0
			return m, m.fetchKeys()
		case msg.String() == "s":
			// Reconfigure salt-api (prefilled with current values).
			setup := NewSaltSetupModel(m.cfg)
			m.setup = &setup
			return m, setup.Init()
		case msg.String() == "D":
			// Push the argus SSH pubkey to all online minions.
			if _, err := argusPublicKey(); err != nil {
				m.notice = "no argus SSH key yet — generate one on the Keys screen first"
				return m, nil
			}
			m.confirmDistribute = true
			m.notice = ""
		}
	}
	return m, nil
}

func (m SaltModel) View() string {
	var sb strings.Builder

	if m.setup != nil {
		return m.setup.View()
	}
	if m.view == saltViewKeys {
		return m.viewKeys()
	}

	sb.WriteString(renderHeader("salt minions") + "\n\n")

	if m.client == nil {
		sb.WriteString(renderNotConfigured("Salt", "press s for the guided setup, or set [salt] url + credentials via argus config"))
		return sb.String()
	}

	if m.loading {
		sb.WriteString("  " + m.spinner.View() + " loading minions...\n")
		return sb.String()
	}

	if m.err != nil && len(m.minions) == 0 {
		// Load failure: distinguish "unreachable" (configured but down or
		// bad credentials — retryable) from a hard error. With lazy login
		// this is the state a down salt-api produces, not "not configured".
		sb.WriteString(styleError.Render("  cannot reach salt-api at "+m.client.URL()) + "\n")
		sb.WriteString(styleDim.Render("  "+m.err.Error()) + "\n\n")
		sb.WriteString(styleHelp.Render("  R retry · argus config to fix [salt] url/credentials · b back"))
		return sb.String()
	}

	if len(m.minions) == 0 {
		sb.WriteString(styleDim.Render("  no minions found") + "\n\n")
		sb.WriteString("  " + saltHelpStr() + "\n")
		return sb.String()
	}

	header := fmt.Sprintf("  %-24s %-9s  %-22s  %-16s  %s",
		"MINION", "STATUS", "OS", "ROLES", "ADDRESS")
	sb.WriteString(styleSubtle.Render(header) + "\n")
	sb.WriteString(styleDim.Render("  "+strings.Repeat("─", max(m.width-4, 80))) + "\n")

	for i, mn := range m.minions {
		status, dot := "offline", statusDot("stopped")
		if mn.Online {
			status, dot = "online", statusDot("running")
		}

		os := mn.Grains.OSFullName
		if mn.Grains.OSRelease != "" {
			os += " " + mn.Grains.OSRelease
		}

		roles := "-"
		if len(mn.Grains.Roles) > 0 {
			roles = strings.Join(mn.Grains.Roles, ",")
		}

		addr := "-"
		for _, ip := range mn.Grains.IPv4 {
			if ip != "127.0.0.1" {
				addr = ip
				break
			}
		}

		line := fmt.Sprintf("  %-24s %s %-7s  %-22s  %-16s  %s",
			truncate(mn.ID, 24),
			dot, status,
			truncate(os, 22),
			truncate(roles, 16),
			addr,
		)

		writeRow(&sb, line, i == m.cursor)
	}

	sb.WriteString("\n")
	switch {
	case m.confirmApply && m.cursor < len(m.minions):
		sb.WriteString(stylePaused.Render(fmt.Sprintf("  Apply highstate to %q? [y/N]", m.minions[m.cursor].ID)) + "\n")
	case m.confirmDistribute:
		sb.WriteString(stylePaused.Render(fmt.Sprintf("  Push the argus SSH pubkey to %d online minion(s) for user %q? [y/N]", m.onlineCount(), m.sshUser())) + "\n")
	case m.acting:
		sb.WriteString("  " + m.spinner.View() + " dispatching...\n")
	case len(m.polling) > 0:
		sb.WriteString("  " + m.spinner.View() + fmt.Sprintf(" polling %d job(s) for result...\n", len(m.polling)))
	case m.err != nil:
		sb.WriteString(styleError.Render("  ✗ "+m.err.Error()) + "\n")
	case m.notice != "":
		sb.WriteString(styleRunning.Render("  ✓ "+m.notice) + "\n")
	default:
		sb.WriteString("\n")
	}

	sb.WriteString("\n  " + saltHelpStr() + "\n")
	return sb.String()
}

func (m SaltModel) capturesKeys() bool {
	return m.confirmApply || m.confirmDistribute || m.setup != nil || m.keyConfirm != ""
}
