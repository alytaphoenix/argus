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
)

// Salt setup field indices.
const (
	saltSetupFieldURL = iota
	saltSetupFieldUser
	saltSetupFieldPass
	saltSetupFieldEauth
	saltSetupFieldCount
)

// SaltSetupModel is the guided Salt configuration flow, opened with `s` on
// the Salt tab. It mirrors the Proxmox first-run setup screen: prefilled
// defaults derived from the rest of the config, a connection test before
// anything is persisted, and the password stored in the Keychain — never in
// the config file.
type SaltSetupModel struct {
	inputs    [saltSetupFieldCount]textinput.Model
	focus     int
	insecure  bool
	testing   bool
	done      bool
	cancelled bool
	updated   config.Config // set on success; consumed by SaltModel → App
	errMsg    string
	width     int
	height    int
}

// saltSetupResultMsg carries the outcome of the async test-and-save.
type saltSetupResultMsg struct {
	updated config.Config
	err     error
}

// saltSetupDoneMsg is emitted to App after a successful setup so it can
// rebuild the salt client and refresh every model holding one.
type saltSetupDoneMsg struct {
	updatedCfg config.Config
}

// NewSaltSetupModel builds the form prefilled from the current config:
// existing [salt] values win, then values derived from the Proxmox host.
func NewSaltSetupModel(cfg config.Config) SaltSetupModel {
	resolved := cfg.ResolveSaltAPI()

	m := SaltSetupModel{insecure: cfg.Salt.Insecure, updated: cfg}

	url := textinput.New()
	url.Placeholder = "https://pve.example.com:8000"
	url.SetValue(firstNonEmpty(cfg.Salt.URL, resolved.APIURL))
	url.CharLimit = 256
	url.Width = 48
	url.Focus()
	m.inputs[saltSetupFieldURL] = url

	user := textinput.New()
	user.Placeholder = "saltapi"
	user.SetValue(firstNonEmpty(cfg.Salt.Username, resolved.APIUser))
	user.CharLimit = 128
	user.Width = 48
	m.inputs[saltSetupFieldUser] = user

	pass := textinput.New()
	pass.Placeholder = "salt-api password (stored in Keychain)"
	pass.EchoMode = textinput.EchoPassword
	pass.CharLimit = 256
	pass.Width = 48
	m.inputs[saltSetupFieldPass] = pass

	eauth := textinput.New()
	eauth.Placeholder = "pam"
	eauth.SetValue(firstNonEmpty(cfg.Salt.Eauth, "pam"))
	eauth.CharLimit = 32
	eauth.Width = 48
	m.inputs[saltSetupFieldEauth] = eauth

	return m
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

func (m SaltSetupModel) Init() tea.Cmd { return textinput.Blink }

func (m SaltSetupModel) Update(msg tea.Msg) (SaltSetupModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case saltSetupResultMsg:
		m.testing = false
		if msg.err != nil {
			m.errMsg = msg.err.Error()
			return m, nil
		}
		m.done = true
		m.updated = msg.updated
		return m, nil

	case tea.KeyMsg:
		if m.testing {
			// Ignore input while the connection test runs; esc cancels back
			// to the form (the in-flight request is bounded by its timeout).
			if msg.String() == "esc" {
				m.testing = false
				m.errMsg = "connection test cancelled"
			}
			return m, nil
		}
		switch msg.String() {
		case "esc":
			// Signal cancellation by clearing the form; SaltModel treats a
			// cancelled setup as "no setup active" via the cancelled flag.
			m.cancelled = true
			return m, nil
		case "ctrl+t":
			m.insecure = !m.insecure
			return m, nil
		case "tab", "down", "enter":
			if msg.String() == "enter" && m.focus == saltSetupFieldCount-1 {
				return m.submit()
			}
			return m.setFocus((m.focus + 1) % saltSetupFieldCount), nil
		case "shift+tab", "up":
			return m.setFocus((m.focus + saltSetupFieldCount - 1) % saltSetupFieldCount), nil
		}
	}

	var cmd tea.Cmd
	m.inputs[m.focus], cmd = m.inputs[m.focus].Update(msg)
	return m, cmd
}

func (m SaltSetupModel) setFocus(i int) SaltSetupModel {
	m.inputs[m.focus].Blur()
	m.focus = i
	m.inputs[m.focus].Focus()
	return m
}

// submit validates the form and runs the async test-and-save. The password
// may be left empty when a Keychain entry already exists — it is loaded for
// the connection test and never written to the config file.
func (m SaltSetupModel) submit() (SaltSetupModel, tea.Cmd) {
	url := strings.TrimSpace(m.inputs[saltSetupFieldURL].Value())
	user := strings.TrimSpace(m.inputs[saltSetupFieldUser].Value())
	pass := m.inputs[saltSetupFieldPass].Value()
	eauth := strings.TrimSpace(m.inputs[saltSetupFieldEauth].Value())

	if url == "" || user == "" {
		m.errMsg = "url and username are required"
		return m, nil
	}
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		url = "https://" + url
	}
	if eauth == "" {
		eauth = "pam"
	}

	cfg := m.updated
	m.testing = true
	m.errMsg = ""
	return m, saltSetupSubmitCmd(cfg, url, user, pass, eauth, m.insecure)
}

// saltSetupSubmitCmd tests the connection, then persists: password to the
// Keychain, everything else to the [salt] section of the config file.
func saltSetupSubmitCmd(cfg config.Config, url, user, pass, eauth string, insecure bool) tea.Cmd {
	return func() tea.Msg {
		effectivePass := pass
		if effectivePass == "" {
			// Empty password field means "keep the existing Keychain entry".
			effectivePass, _ = gkr.Load(gkr.KeySaltPassword)
		}
		if effectivePass == "" {
			return saltSetupResultMsg{err: fmt.Errorf("password required — enter it here or store one in the Keys screen")}
		}

		sc := config.SaltConfig{
			URL:      url,
			Username: user,
			Password: effectivePass,
			Eauth:    eauth,
			Insecure: insecure,
		}
		client, err := api.NewSaltClient(sc)
		if err != nil {
			return saltSetupResultMsg{err: err}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.Check(ctx); err != nil {
			return saltSetupResultMsg{err: fmt.Errorf("connection failed: %w", err)}
		}

		// Test passed — persist. Keychain first so a config-write failure
		// never leaves a plaintext password behind.
		if pass != "" {
			if err := gkr.Save(gkr.KeySaltPassword, pass); err != nil {
				return saltSetupResultMsg{err: fmt.Errorf("keychain: %w", err)}
			}
		}
		updated := cfg
		updated.Salt = sc
		updated.Salt.Password = "" // never serialized; renderConfig skips it anyway
		if err := config.SaveConfig(&updated); err != nil {
			return saltSetupResultMsg{err: fmt.Errorf("write config: %w", err)}
		}
		// Hand the App a config whose password is populated for the client
		// rebuild (it re-overlays from the Keychain regardless).
		updated.Salt.Password = effectivePass
		return saltSetupResultMsg{updated: updated}
	}
}

func (m SaltSetupModel) View() string {
	var b strings.Builder
	b.WriteString(styleTitle.Render("salt setup") + "\n\n")
	b.WriteString(styleDim.Render("Connect argus to your salt-api. Defaults are derived from your") + "\n")
	b.WriteString(styleDim.Render("Proxmox host — adjust if salt-api lives elsewhere.") + "\n\n")

	labels := [saltSetupFieldCount]string{"URL     ", "Username", "Password", "Eauth   "}
	for i, in := range m.inputs {
		label := labels[i]
		if i == m.focus {
			label = styleCyan.Render(label)
		} else {
			label = styleSubtle.Render(label)
		}
		b.WriteString("  " + label + " " + in.View() + "\n")
	}

	verify := styleRunning.Render("on")
	if m.insecure {
		verify = stylePaused.Render("off (self-signed certs accepted)")
	}
	b.WriteString("\n  " + styleSubtle.Render("TLS verify") + " " + verify + "\n\n")

	switch {
	case m.testing:
		b.WriteString("  " + stylePaused.Render("testing connection to "+strings.TrimSpace(m.inputs[saltSetupFieldURL].Value())+" ... (esc to cancel)") + "\n")
	case m.errMsg != "":
		b.WriteString("  " + styleError.Render(m.errMsg) + "\n")
	}

	help := "enter: next/test+save · tab: switch field · ctrl+t: toggle TLS verify · esc: cancel"
	if m.testing {
		help = "esc: cancel test"
	}
	b.WriteString("\n" + styleHelp.Render(help))
	return b.String()
}
