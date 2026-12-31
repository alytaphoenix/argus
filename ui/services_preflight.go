package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/wiring"
)

// Base-services preflight + one-key auto-configuration for the Services
// screen. The preflight verifies the essential base services (Salt master,
// domain, Technitium DNS, Traefik ingress, step-ca certs) actually fit
// before anything is auto-configured; `W` then wires DNS records, Traefik
// routes, and TLS certificates for every enabled service in one keystroke.

// svcPreflightMsg carries a completed preflight report. blocked=true means
// a `W` (wire everything) request was refused because base services don't
// fit — the report explains what to fix.
type svcPreflightMsg struct {
	report  wiring.Report
	blocked bool
}

// preflightCmd runs the base-services preflight with a bounded timeout.
func (m ServicesModel) preflightCmd() tea.Cmd {
	saltClient := m.saltClient
	dnsClient := m.dnsClient
	caClient := m.caClient
	cfg := m.cfg
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		report := wiring.Preflight(ctx, saltClient, dnsClient, caClient, &cfg)
		return svcPreflightMsg{report: report}
	}
}

// wireAllCmd is the `W` key: verify base services fit, then auto-configure
// DNS records, Traefik routes, and TLS certificates for every enabled
// service. When the preflight fails, nothing is applied — the report is
// shown instead so the operator sees exactly what to fix.
func (m ServicesModel) wireAllCmd() tea.Cmd {
	saltClient := m.saltClient
	dnsClient := m.dnsClient
	caClient := m.caClient
	database := m.database
	cfg := m.cfg
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()

		report := wiring.Preflight(ctx, saltClient, dnsClient, caClient, &cfg)
		if !report.Ready() {
			return svcPreflightMsg{report: report, blocked: true}
		}
		if saltClient == nil || database == nil {
			return svcWiringAppliedMsg{err: fmt.Errorf("salt or database unavailable")}
		}
		services, err := database.Services()
		if err != nil {
			return svcWiringAppliedMsg{err: fmt.Errorf("load services: %w", err)}
		}
		if len(services) == 0 {
			return svcWiringAppliedMsg{err: fmt.Errorf("no services registered yet — add some first (a)")}
		}
		jid, err := wiring.Apply(ctx, saltClient, services, wiring.FromConfig(&cfg))
		if err != nil {
			return svcWiringAppliedMsg{err: err}
		}
		syncStatusAfterWire(saltClient, database, &cfg, services)
		notice := fmt.Sprintf("wired %d service(s) — DNS + routes + certs dispatched (JID %s)", len(services), jid)
		if warns := warnCount(report); warns > 0 {
			notice += fmt.Sprintf(" · %d warning(s), P for details", warns)
		}
		return svcWiringAppliedMsg{notice: notice}
	}
}

func warnCount(r wiring.Report) int {
	n := 0
	for _, c := range r.Checks {
		if c.Status == wiring.CheckWarn {
			n++
		}
	}
	return n
}

// baseBanner renders the one-line base-services status shown under the
// Services tab bar. Returns "" while the first preflight is in flight.
func (m ServicesModel) baseBanner() string {
	if m.preflight == nil {
		if m.preflightLoading {
			return styleDim.Render("  base services: checking…") + "\n"
		}
		return ""
	}
	var parts []string
	for _, c := range m.preflight.Checks {
		switch c.Status {
		case wiring.CheckOK:
			parts = append(parts, styleRunning.Render("●")+styleDim.Render(" "+shortCheckName(c.Name)))
		case wiring.CheckWarn:
			parts = append(parts, stylePaused.Render("◐")+styleDim.Render(" "+shortCheckName(c.Name)))
		default:
			parts = append(parts, styleStopped.Render("○")+styleDim.Render(" "+shortCheckName(c.Name)))
		}
	}
	line := "  " + strings.Join(parts, styleDim.Render("  "))
	if !m.preflight.Ready() {
		line += styleStopped.Render("  — P for what to fix")
	} else {
		line += styleDim.Render("  — W wires DNS+routes+certs for all services")
	}
	return line + "\n"
}

func shortCheckName(name string) string {
	// "DNS (Technitium)" → "dns", "Ingress (Traefik)" → "ingress", etc.
	if i := strings.Index(name, " ("); i > 0 {
		name = name[:i]
	}
	return strings.ToLower(name)
}

// viewPreflightOverlay renders the full preflight report.
func (m ServicesModel) viewPreflightOverlay() string {
	if m.preflight == nil {
		return renderHelpOverlay("base services — checking…", []string{""}, m.width, m.height)
	}
	lines := m.preflight.Lines()
	lines = append(lines, "")
	if m.preflight.Ready() {
		lines = append(lines, "all essential base services fit — press W to wire DNS, routes and certs for every service")
	} else {
		lines = append(lines, "fix the failing checks above, then press W to auto-configure everything")
	}
	lines = append(lines, "", "P / esc close · W wire everything")
	return renderHelpOverlay("base services preflight", lines, m.width, m.height)
}
