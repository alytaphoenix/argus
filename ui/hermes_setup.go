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

// Hermes setup field indices.
const (
	hermesSetupFieldURL = iota
	hermesSetupFieldKey
	hermesSetupFieldSaltTarget
	hermesSetupFieldSignalPhone
	hermesSetupFieldCount
)

// HermesSetupModel is the guided Hermes agent configuration flow, opened
// from the Orch bootstrap checklist (enter on the Hermes service). It
// mirrors the Salt guided setup: prefilled defaults, a connection test
// before anything is persisted, and the API key stored in the Keychain.
type HermesSetupModel struct {
	inputs    [hermesSetupFieldCount]textinput.Model
	focus     int
	insecure  bool
	testing   bool
	done      bool
	cancelled bool
	updated   config.Config
	errMsg    string
	width     int
	height    int
}

// hermesSetupResultMsg carries the outcome of the async test-and-save.
type hermesSetupResultMsg struct {
	updated config.Config
	err     error
}

// hermesSetupDoneMsg is emitted to App after a successful setup so it can
// rebuild the Hermes client and refresh the Orch model.
type hermesSetupDoneMsg struct {
	updatedCfg config.Config
}

func NewHermesSetupModel(cfg config.Config) HermesSetupModel {
	m := HermesSetupModel{insecure: cfg.Hermes.Insecure, updated: cfg}

	url := textinput.New()
	url.Placeholder = "http://hermes.home.arpa:8080"
	url.SetValue(cfg.Hermes.URL)
	url.CharLimit = 256
	url.Width = 48
	url.Focus()
	m.inputs[hermesSetupFieldURL] = url

	key := textinput.New()
	key.Placeholder = "API key (empty = keep Keychain entry / no auth)"
	key.EchoMode = textinput.EchoPassword
	key.CharLimit = 256
	key.Width = 48
	m.inputs[hermesSetupFieldKey] = key

	saltTarget := textinput.New()
	saltTarget.Placeholder = "minion ID where Hermes + signal-cli run"
	saltTarget.SetValue(cfg.Hermes.SaltTarget)
	saltTarget.CharLimit = 128
	saltTarget.Width = 48
	m.inputs[hermesSetupFieldSaltTarget] = saltTarget

	phone := textinput.New()
	phone.Placeholder = "Signal number, E.164 (optional)"
	phone.SetValue(cfg.Hermes.SignalPhone)
	phone.CharLimit = 32
	phone.Width = 48
	m.inputs[hermesSetupFieldSignalPhone] = phone

	return m
}

func (m HermesSetupModel) Init() tea.Cmd { return textinput.Blink }

func (m HermesSetupModel) Update(msg tea.Msg) (HermesSetupModel, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil

	case hermesSetupResultMsg:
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
			if msg.String() == "esc" {
				m.testing = false
				m.errMsg = "connection test cancelled"
			}
			return m, nil
		}
		switch msg.String() {
		case "esc":
			m.cancelled = true
			return m, nil
		case "ctrl+t":
			m.insecure = !m.insecure
			return m, nil
		case "tab", "down", "enter":
			if msg.String() == "enter" && m.focus == hermesSetupFieldCount-1 {
				return m.submit()
			}
			return m.setFocus((m.focus + 1) % hermesSetupFieldCount), nil
		case "shift+tab", "up":
			return m.setFocus((m.focus + hermesSetupFieldCount - 1) % hermesSetupFieldCount), nil
		}
	}

	var cmd tea.Cmd
	m.inputs[m.focus], cmd = m.inputs[m.focus].Update(msg)
	return m, cmd
}

func (m HermesSetupModel) setFocus(i int) HermesSetupModel {
	m.inputs[m.focus].Blur()
	m.focus = i
	m.inputs[m.focus].Focus()
	return m
}

func (m HermesSetupModel) submit() (HermesSetupModel, tea.Cmd) {
	url := strings.TrimSpace(m.inputs[hermesSetupFieldURL].Value())
	if url == "" {
		m.errMsg = "url is required"
		return m, nil
	}
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		url = "http://" + url
	}
	key := m.inputs[hermesSetupFieldKey].Value()
	saltTarget := strings.TrimSpace(m.inputs[hermesSetupFieldSaltTarget].Value())
	phone := strings.TrimSpace(m.inputs[hermesSetupFieldSignalPhone].Value())

	cfg := m.updated
	m.testing = true
	m.errMsg = ""
	return m, hermesSetupSubmitCmd(cfg, url, key, saltTarget, phone, m.insecure)
}

// hermesSetupSubmitCmd tests the connection, then persists: API key to the
// Keychain (when entered), everything else to the [hermes] config section.
// Hermes may run without auth, so an empty key is valid — the Keychain entry
// is only written when a key is typed.
func hermesSetupSubmitCmd(cfg config.Config, url, key, saltTarget, phone string, insecure bool) tea.Cmd {
	return func() tea.Msg {
		effectiveKey := key
		if effectiveKey == "" {
			effectiveKey, _ = gkr.Load(gkr.KeyHermesAPIKey)
		}

		client := api.NewHermesClient(url, effectiveKey, insecure)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := client.Ping(ctx); err != nil {
			return hermesSetupResultMsg{err: fmt.Errorf("connection failed: %w", err)}
		}

		if key != "" {
			if err := gkr.Save(gkr.KeyHermesAPIKey, key); err != nil {
				return hermesSetupResultMsg{err: fmt.Errorf("keychain: %w", err)}
			}
		}
		updated := cfg
		updated.Hermes.URL = url
		updated.Hermes.APIKey = "" // never serialized; renderConfig skips it
		updated.Hermes.Insecure = insecure
		updated.Hermes.SaltTarget = saltTarget
		updated.Hermes.SignalPhone = phone
		if err := config.SaveConfig(&updated); err != nil {
			return hermesSetupResultMsg{err: fmt.Errorf("write config: %w", err)}
		}
		updated.Hermes.APIKey = effectiveKey // for the App's client rebuild
		return hermesSetupResultMsg{updated: updated}
	}
}

func (m HermesSetupModel) View() string {
	var b strings.Builder
	b.WriteString(styleTitle.Render("hermes setup") + "\n\n")
	b.WriteString(styleDim.Render("Connect argus to your Hermes agent. The API key is stored in the") + "\n")
	b.WriteString(styleDim.Render("Keychain; leave it empty if Hermes runs without auth.") + "\n\n")

	labels := [hermesSetupFieldCount]string{"URL         ", "API key     ", "Salt target ", "Signal phone"}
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
		b.WriteString("  " + stylePaused.Render("testing connection to "+strings.TrimSpace(m.inputs[hermesSetupFieldURL].Value())+" ... (esc to cancel)") + "\n")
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
