package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	gkr "github.com/alytaphoenix/argus/keyring"
	"github.com/alytaphoenix/argus/sso"
)

// ── Standalone SSO user management TUI ──────────────────────────────────────
// Launched via `argus sso ui`. Self-contained Bubble Tea program — does not
// require changes to the main app's screen registry.

type ssoUIModel struct {
	cfg       *config.Config
	salt      *api.SaltClient
	node      string
	usersPath string

	users   []sso.User
	cursor  int
	loading bool
	err     error
	notice  string

	// Mode: "list", "confirm-passwd", "confirm-remove", "add-user"
	mode        string
	confirmUser string
	newPassword string
	addingName  string
	addingEmail string
	inputBuffer string
	inputField  string // "username", "name", "email"
	width       int
	height      int
	quitting    bool
}

type ssoUsersLoadedMsg struct {
	users []sso.User
	err   error
}

type ssoActionDoneMsg struct {
	notice string
	err    error
}

func newSSOUIModel(cfg *config.Config, salt *api.SaltClient, node, usersPath string) ssoUIModel {
	return ssoUIModel{
		cfg:       cfg,
		salt:      salt,
		node:      node,
		usersPath: usersPath,
		loading:   true,
		mode:      "list",
	}
}

func (m ssoUIModel) Init() tea.Cmd {
	return m.fetchUsers()
}

func (m ssoUIModel) fetchUsers() tea.Cmd {
	return func() tea.Msg {
		users, err := sso.ListUsers(context.Background(), m.salt, m.node, m.usersPath)
		return ssoUsersLoadedMsg{users: users, err: err}
	}
}

func (m ssoUIModel) doSetPassword(username, password string) tea.Cmd {
	return func() tea.Msg {
		err := sso.SetPassword(context.Background(), m.salt, m.node, m.usersPath, username, password)
		if err != nil {
			return ssoActionDoneMsg{err: err}
		}
		key := gkr.SSOUserKey(username)
		if saveErr := gkr.Save(key, password); saveErr != nil {
			return ssoActionDoneMsg{notice: fmt.Sprintf("Password updated but keychain save failed: %v", saveErr)}
		}
		return ssoActionDoneMsg{notice: fmt.Sprintf("Password for %q updated and saved to keychain (%s)", username, key)}
	}
}

func (m ssoUIModel) doRemoveUser(username string) tea.Cmd {
	return func() tea.Msg {
		err := sso.RemoveUser(context.Background(), m.salt, m.node, m.usersPath, username)
		if err != nil {
			return ssoActionDoneMsg{err: err}
		}
		gkr.Delete(gkr.SSOUserKey(username))
		return ssoActionDoneMsg{notice: fmt.Sprintf("User %q removed", username)}
	}
}

func (m ssoUIModel) doAddUser(username, name, email, password string) tea.Cmd {
	return func() tea.Msg {
		user := sso.User{
			Username:    username,
			DisplayName: name,
			Email:       email,
			Groups:      []string{"dev"},
		}
		if user.DisplayName == "" {
			user.DisplayName = username
		}
		err := sso.AddUser(context.Background(), m.salt, m.node, m.usersPath, user, password)
		if err != nil {
			return ssoActionDoneMsg{err: err}
		}
		key := gkr.SSOUserKey(username)
		if saveErr := gkr.Save(key, password); saveErr != nil {
			return ssoActionDoneMsg{notice: fmt.Sprintf("User added but keychain save failed: %v", saveErr)}
		}
		return ssoActionDoneMsg{notice: fmt.Sprintf("User %q added, password saved to keychain (%s): %s", username, key, password)}
	}
}

func (m ssoUIModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height
		return m, nil

	case tea.KeyMsg:
		return m.updateKey(msg)

	case ssoUsersLoadedMsg:
		m.loading = false
		m.users = msg.users
		m.err = msg.err
		if m.cursor >= len(m.users) {
			m.cursor = len(m.users) - 1
		}
		if m.cursor < 0 {
			m.cursor = 0
		}
		return m, nil

	case ssoActionDoneMsg:
		m.loading = false
		if msg.err != nil {
			m.err = msg.err
		} else {
			m.err = nil
			m.notice = msg.notice
		}
		m.mode = "list"
		m.confirmUser = ""
		m.newPassword = ""
		return m, m.fetchUsers()
	}
	return m, nil
}

func (m ssoUIModel) updateKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	key := msg.String()

	// Input mode for add-user
	if m.mode == "add-user" {
		switch key {
		case "esc":
			m.mode = "list"
			m.inputBuffer = ""
			m.inputField = ""
			return m, nil
		case "enter":
			switch m.inputField {
			case "username":
				m.confirmUser = strings.TrimSpace(m.inputBuffer)
				m.inputBuffer = ""
				m.inputField = "name"
			case "name":
				m.addingName = strings.TrimSpace(m.inputBuffer)
				m.inputBuffer = ""
				m.inputField = "email"
			case "email":
				m.addingEmail = strings.TrimSpace(m.inputBuffer)
				m.inputBuffer = ""
				m.inputField = ""
				pw := sso.GeneratePassword(20)
				m.newPassword = pw
				m.loading = true
				return m, m.doAddUser(m.confirmUser, m.addingName, m.addingEmail, pw)
			}
			return m, nil
		case "backspace":
			if len(m.inputBuffer) > 0 {
				m.inputBuffer = m.inputBuffer[:len(m.inputBuffer)-1]
			}
			return m, nil
		default:
			if len(key) == 1 {
				m.inputBuffer += key
			}
			return m, nil
		}
	}

	// Confirm modes
	if m.mode == "confirm-passwd" {
		switch key {
		case "y", "Y":
			pw := sso.GeneratePassword(20)
			m.newPassword = pw
			m.loading = true
			m.mode = "list"
			return m, m.doSetPassword(m.confirmUser, pw)
		default:
			m.mode = "list"
			m.confirmUser = ""
			m.notice = "cancelled"
			return m, nil
		}
	}

	if m.mode == "confirm-remove" {
		switch key {
		case "y", "Y":
			m.loading = true
			m.mode = "list"
			return m, m.doRemoveUser(m.confirmUser)
		default:
			m.mode = "list"
			m.confirmUser = ""
			m.notice = "cancelled"
			return m, nil
		}
	}

	// List mode
	switch key {
	case "q", "ctrl+c":
		m.quitting = true
		return m, tea.Quit
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < len(m.users)-1 {
			m.cursor++
		}
	case "p":
		if len(m.users) > 0 {
			m.confirmUser = m.users[m.cursor].Username
			m.mode = "confirm-passwd"
			m.notice = ""
		}
	case "d":
		if len(m.users) > 0 {
			m.confirmUser = m.users[m.cursor].Username
			m.mode = "confirm-remove"
			m.notice = ""
		}
	case "a":
		m.mode = "add-user"
		m.inputField = "username"
		m.inputBuffer = ""
		m.confirmUser = ""
		m.addingName = ""
		m.addingEmail = ""
		m.notice = ""
	case "r":
		m.loading = true
		m.notice = ""
		m.err = nil
		return m, m.fetchUsers()
	}
	return m, nil
}

var (
	styleTitle  = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("12"))
	styleHeader = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("11"))
	styleCursor = lipgloss.NewStyle().Background(lipgloss.Color("236"))
	styleNotice = lipgloss.NewStyle().Foreground(lipgloss.Color("10"))
	styleError  = lipgloss.NewStyle().Foreground(lipgloss.Color("9"))
	styleDim    = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
)

func (m ssoUIModel) View() string {
	if m.quitting {
		return ""
	}

	var b strings.Builder
	b.WriteString(styleTitle.Render("SSO User Management — Authelia") + "\n")
	b.WriteString(styleDim.Render(fmt.Sprintf("Node: %s", m.node)) + "\n\n")

	if m.loading {
		b.WriteString("Loading...\n")
		return b.String()
	}

	if m.err != nil {
		b.WriteString(styleError.Render("Error: "+m.err.Error()) + "\n\n")
	}
	if m.notice != "" {
		b.WriteString(styleNotice.Render(m.notice) + "\n\n")
	}

	switch m.mode {
	case "confirm-passwd":
		b.WriteString(styleHeader.Render(fmt.Sprintf("Reset password for %q?", m.confirmUser)) + "\n")
		b.WriteString("A new secure random password will be generated and saved to the keychain.\n")
		b.WriteString("Press " + styleHeader.Render("y") + " to confirm, any other key to cancel.\n")
		return b.String()

	case "confirm-remove":
		b.WriteString(styleHeader.Render(fmt.Sprintf("Remove user %q?", m.confirmUser)) + "\n")
		b.WriteString("Press " + styleHeader.Render("y") + " to confirm, any other key to cancel.\n")
		return b.String()

	case "add-user":
		b.WriteString(styleHeader.Render("Add New User") + "\n\n")
		fieldLabel := map[string]string{"username": "Username", "name": "Display Name", "email": "Email"}
		label := fieldLabel[m.inputField]
		if label == "" {
			label = m.inputField
		}
		b.WriteString(fmt.Sprintf("%s: %s_\n", label, m.inputBuffer))
		b.WriteString(styleDim.Render("\n(enter to continue, esc to cancel)") + "\n")
		return b.String()
	}

	// List mode
	if len(m.users) == 0 {
		b.WriteString(styleDim.Render("No users found.") + "\n")
	} else {
		b.WriteString(styleHeader.Render(fmt.Sprintf("%-16s %-24s %-30s %s", "USERNAME", "DISPLAY NAME", "EMAIL", "GROUPS")) + "\n")
		for i, u := range m.users {
			line := fmt.Sprintf("%-16s %-24s %-30s %s",
				u.Username, u.DisplayName, u.Email, strings.Join(u.Groups, ","))
			if u.Disabled {
				line += " (disabled)"
			}
			if i == m.cursor {
				b.WriteString(styleCursor.Render("> "+line) + "\n")
			} else {
				b.WriteString("  " + line + "\n")
			}
		}
	}

	b.WriteString("\n" + styleDim.Render("p: reset password  a: add user  d: remove user  r: refresh  q: quit") + "\n")

	if m.newPassword != "" {
		b.WriteString("\n" + styleNotice.Render("New password: "+m.newPassword) + "\n")
		b.WriteString(styleDim.Render("(also saved to keychain)") + "\n")
	}

	return b.String()
}

// runSSOUI launches the interactive SSO user management TUI.
func runSSOUI(cfg *config.Config, salt *api.SaltClient, node, usersPath string) {
	m := newSSOUIModel(cfg, salt, node, usersPath)
	p := tea.NewProgram(m, tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "argus sso ui: %v\n", err)
		os.Exit(1)
	}
}
