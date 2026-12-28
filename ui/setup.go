package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	gkr "github.com/alytaphoenix/argus/keyring"
	"github.com/alytaphoenix/argus/sshkey"
)

type setupAuthMode int

const (
	// setupAuthToken is the recommended mode: a Proxmox API token
	// (Datacenter → Permissions → API Tokens). The secret goes to the Keychain.
	setupAuthToken setupAuthMode = iota
	// setupAuthPassword is ticket auth with a username + password.
	setupAuthPassword
)

const (
	setupFieldHost     = iota
	setupFieldIdentity // username (password mode) or token ID (token mode)
	setupFieldSecret   // password or token secret
	setupFieldSSHKey
	setupFieldCount
)

// setupAuth carries the credentials for the mode the user picked on the
// setup screen.
type setupAuth struct {
	mode     setupAuthMode
	identity string // username or token ID
	secret   string // password or token secret
}

type SetupModel struct {
	inputs      [setupFieldCount]textinput.Model
	focus       int
	authMode    setupAuthMode
	insecure    bool
	testing     bool
	cancelTest  context.CancelFunc
	confirmQuit bool // set after a first esc with typed input; second esc quits
	done        bool
	errMsg      string
	reason      string
	width       int
	height      int
}

type setupResultMsg struct{ err error }

func NewSetupModel(reason string) SetupModel {
	// TLS verification defaults ON: first-run should never silently persist
	// insecure=true. If the host uses a self-signed cert, the connection test
	// fails with a certificate error and the screen suggests ctrl+t.
	// Auth defaults to API token, the recommended mode (see
	// docs/configuration.md "Proxmox authentication"); ctrl+a switches to
	// username/password ticket auth.
	m := SetupModel{insecure: false, reason: reason, authMode: setupAuthToken}

	host := textinput.New()
	host.Placeholder = "https://pve.example.com:8006"
	host.CharLimit = 256
	host.Width = 48
	host.Focus()
	m.inputs[setupFieldHost] = host

	identity := textinput.New()
	identity.CharLimit = 128
	identity.Width = 48
	m.inputs[setupFieldIdentity] = identity

	secret := textinput.New()
	secret.EchoMode = textinput.EchoPassword
	secret.CharLimit = 256
	secret.Width = 48
	m.inputs[setupFieldSecret] = secret

	sshKey := textinput.New()
	sshKey.Placeholder = "SSH public key for new VMs' cloud-init (blank = generate ed25519)"
	sshKey.CharLimit = 4096
	sshKey.Width = 48
	m.inputs[setupFieldSSHKey] = sshKey

	m.applyAuthMode()
	return m
}

// applyAuthMode sets the identity/secret placeholders and any pre-fill for
// the current auth mode. Token mode pre-fills nothing; password mode
// pre-fills the conventional root@pam username.
func (m *SetupModel) applyAuthMode() {
	identity := &m.inputs[setupFieldIdentity]
	secret := &m.inputs[setupFieldSecret]
	if m.authMode == setupAuthToken {
		identity.Placeholder = "token ID, e.g. root@pam!argus"
		identity.SetValue("")
		secret.Placeholder = "token secret (UUID from the PVE UI)"
	} else {
		identity.Placeholder = "root@pam"
		identity.SetValue("root@pam")
		secret.Placeholder = "password"
	}
	secret.SetValue("")
}

// Done reports whether setup completed and wrote a working config.
func (m SetupModel) Done() bool { return m.done }

func (m SetupModel) Init() tea.Cmd { return textinput.Blink }

func (m SetupModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case setupResultMsg:
		m.testing = false
		if m.cancelTest != nil {
			m.cancelTest()
			m.cancelTest = nil
		}
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			// Self-signed certs are common on homelab Proxmox hosts: tell the
			// user how to retry without TLS verification instead of leaving
			// them staring at a raw x509 error.
			lower := strings.ToLower(m.errMsg)
			if !m.insecure && (strings.Contains(lower, "certificate") || strings.Contains(lower, "x509") || strings.Contains(lower, "tls")) {
				m.errMsg += "\n  (self-signed cert? press ctrl+t to disable TLS verification, then enter again)"
			}
			return m, nil
		}
		m.done = true
		return m, tea.Quit

	case tea.KeyMsg:
		if m.testing {
			switch msg.String() {
			case "ctrl+c":
				if m.cancelTest != nil {
					m.cancelTest()
				}
				return m, tea.Quit
			case "esc":
				if m.cancelTest != nil {
					m.cancelTest()
				}
				m.testing = false
				m.cancelTest = nil
				m.errMsg = "connection test cancelled"
			}
			return m, nil
		}
		if msg.String() != "esc" {
			m.confirmQuit = false
		}
		switch msg.String() {
		case "ctrl+c":
			return m, tea.Quit
		case "esc":
			host := strings.TrimSpace(m.inputs[setupFieldHost].Value())
			identity := strings.TrimSpace(m.inputs[setupFieldIdentity].Value())
			secret := m.inputs[setupFieldSecret].Value()
			if !m.confirmQuit && (host != "" || identity != "" || secret != "") {
				m.confirmQuit = true
				m.errMsg = "press esc again to quit and discard input"
				return m, nil
			}
			return m, tea.Quit
		case "tab", "down":
			return m.setFocus((m.focus + 1) % setupFieldCount), nil
		case "shift+tab", "up":
			return m.setFocus((m.focus + setupFieldCount - 1) % setupFieldCount), nil
		case "ctrl+a":
			// Flip auth mode: token ↔ password. Field values are cleared by
			// applyAuthMode so a half-typed username never becomes a token ID.
			if m.authMode == setupAuthToken {
				m.authMode = setupAuthPassword
			} else {
				m.authMode = setupAuthToken
			}
			m.applyAuthMode()
			m.errMsg = ""
			return m, nil
		case "ctrl+t":
			m.insecure = !m.insecure
			return m, nil
		case "enter":
			if m.focus < setupFieldSecret {
				return m.setFocus(m.focus + 1), nil
			}
			host := strings.TrimSpace(m.inputs[setupFieldHost].Value())
			identity := strings.TrimSpace(m.inputs[setupFieldIdentity].Value())
			secret := m.inputs[setupFieldSecret].Value()
			if host == "" || identity == "" || secret == "" {
				if m.authMode == setupAuthToken {
					m.errMsg = "host, token ID and secret are required"
				} else {
					m.errMsg = "host, username and password are required"
				}
				return m, nil
			}
			if m.authMode == setupAuthToken && !strings.Contains(identity, "!") {
				m.errMsg = "token ID should look like user@pam!name — create it under Datacenter → Permissions → API Tokens (or press ctrl+a for password auth)"
				return m, nil
			}
			if !strings.HasPrefix(host, "http://") && !strings.HasPrefix(host, "https://") {
				host = "https://" + host
			}
			m.errMsg = ""
			m.testing = true
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			m.cancelTest = cancel
			rawSSHKey := strings.TrimSpace(m.inputs[setupFieldSSHKey].Value())
			auth := setupAuth{mode: m.authMode, identity: identity, secret: secret}
			return m, setupTestCmd(ctx, host, auth, rawSSHKey, m.insecure)
		}
	}

	var cmd tea.Cmd
	m.inputs[m.focus], cmd = m.inputs[m.focus].Update(msg)
	return m, cmd
}

func (m SetupModel) setFocus(i int) SetupModel {
	m.inputs[m.focus].Blur()
	m.focus = i
	m.inputs[m.focus].Focus()
	return m
}

// setupTestCmd resolves the cloud-init SSH key, tests the Proxmox connection
// and only then persists everything. A pasted value is treated strictly as
// public-key material (never as a private key or a file path); a blank value
// means "generate one for me", which reuses an existing argus keypair so
// retrying after a failed connection never leaves a half-applied setup
// behind. ctx is owned by the caller (SetupModel.cancelTest), which cancels it
// either when the user presses esc to abort the test or once a result arrives —
// so no explicit cancel() call is needed here.
func setupTestCmd(ctx context.Context, host string, auth setupAuth, rawSSHKey string, insecure bool) tea.Cmd {
	return func() tea.Msg {
		ciSSHKey := strings.TrimSpace(rawSSHKey)
		if ciSSHKey != "" {
			normalized, err := sshkey.NormalizePublicKeys(ciSSHKey)
			if err != nil {
				return setupResultMsg{err: fmt.Errorf("SSH public key: %w", err)}
			}
			ciSSHKey = normalized
		} else {
			path, err := sshkey.DefaultPrivateKeyPath()
			if err != nil {
				return setupResultMsg{err: fmt.Errorf("ssh key path: %w", err)}
			}
			generated, err := sshkey.Ensure(path)
			if err != nil {
				return setupResultMsg{err: fmt.Errorf("ssh key: %w", err)}
			}
			ciSSHKey = generated
		}

		cfg := &config.Config{Host: host, Insecure: insecure}
		switch auth.mode {
		case setupAuthToken:
			cfg.TokenID = auth.identity
			cfg.Secret = auth.secret
		default:
			cfg.Username = auth.identity
			cfg.Password = auth.secret
		}
		client := api.NewClient(cfg)
		if _, err := client.Nodes(ctx); err != nil {
			if ctx.Err() != nil {
				return nil // cancelled by the user — SetupModel already updated its own state
			}
			return setupResultMsg{err: fmt.Errorf("connection failed: %w", err)}
		}
		if auth.mode == setupAuthToken {
			if err := gkr.Save(gkr.KeyProxmoxSecret, auth.secret); err != nil {
				return setupResultMsg{err: fmt.Errorf("keychain: %w", err)}
			}
			if err := config.SaveProxmoxTokenSetup(host, auth.identity, insecure, ciSSHKey); err != nil {
				return setupResultMsg{err: fmt.Errorf("write config: %w", err)}
			}
			return setupResultMsg{}
		}
		if err := gkr.Save(gkr.KeyProxmoxPassword, auth.secret); err != nil {
			return setupResultMsg{err: fmt.Errorf("keychain: %w", err)}
		}
		if err := config.SaveProxmoxSetup(host, auth.identity, insecure, ciSSHKey); err != nil {
			return setupResultMsg{err: fmt.Errorf("write config: %w", err)}
		}
		return setupResultMsg{}
	}
}

func (m SetupModel) View() string {
	var b strings.Builder
	b.WriteString(styleTitle.Render("argus setup") + "\n\n")
	b.WriteString(styleDim.Render("Proxmox is not configured. Enter the connection details below;") + "\n")
	b.WriteString(styleDim.Render("everything else is discovered from the cluster at runtime.") + "\n")
	if m.reason != "" {
		b.WriteString(styleDim.Render("("+m.reason+")") + "\n")
	}
	b.WriteString("\n")

	var labels [setupFieldCount]string
	if m.authMode == setupAuthToken {
		labels = [setupFieldCount]string{"Host    ", "Token ID", "Secret  ", "SSH key "}
	} else {
		labels = [setupFieldCount]string{"Host    ", "Username", "Password", "SSH key "}
	}
	for i, in := range m.inputs {
		label := labels[i]
		if i == m.focus {
			label = styleCyan.Render(label)
		} else {
			label = styleSubtle.Render(label)
		}
		b.WriteString("  " + label + " " + in.View() + "\n")
	}

	authLabel := styleCyan.Render("API token") + styleDim.Render(" (recommended; create under Datacenter → Permissions → API Tokens)")
	if m.authMode == setupAuthPassword {
		authLabel = styleCyan.Render("password") + styleDim.Render(" (ticket auth)")
	}
	b.WriteString("\n  " + styleSubtle.Render("Auth mode ") + authLabel + styleDim.Render("  [ctrl+a to switch]") + "\n")

	verify := styleRunning.Render("on")
	if m.insecure {
		verify = stylePaused.Render("off (self-signed certs accepted)")
	}
	b.WriteString("  " + styleSubtle.Render("TLS verify") + " " + verify + "\n\n")

	switch {
	case m.testing:
		b.WriteString("  " + stylePaused.Render("connecting to "+strings.TrimSpace(m.inputs[setupFieldHost].Value())+" ... (esc to cancel)") + "\n")
	case m.errMsg != "":
		b.WriteString("  " + styleError.Render(m.errMsg) + "\n")
	}

	help := "enter: next/connect · tab: switch field · ctrl+a: auth mode · ctrl+t: toggle TLS verify · esc: quit"
	if m.testing {
		help = "esc: cancel test · ctrl+c: quit"
	}
	b.WriteString("\n" + styleHelp.Render(help))
	return b.String()
}

// RunSetup shows the first-run Proxmox setup screen. It returns true when a
// working config was written, false when the user aborted.
func RunSetup(reason string) (bool, error) {
	p := tea.NewProgram(NewSetupModel(reason), tea.WithAltScreen())
	final, err := p.Run()
	if err != nil {
		return false, err
	}
	sm, ok := final.(SetupModel)
	return ok && sm.Done(), nil
}
