package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/db"
)

// ── Spawn wizard ─────────────────────────────────────────────────────────────
// The node-spawn wizard (standalone/HA) lives in its own file: it is a
// self-contained multi-step flow with its own commands, state machine, and
// views, and was previously embedded in pxe.go.

// Spawn wizard field indices
const (
	spawnFieldHostname  = 0
	spawnFieldMAC       = 1
	spawnFieldIPConfig  = 2
	spawnFieldClusterIP = 3 // HA only: existing cluster node IP
	spawnFieldCount     = 4
)

// Spawn wizard steps
const (
	spawnStepType     = 0 // choose: standalone | ha
	spawnStepProfile  = 1 // select PXE profile
	spawnStepHostInfo = 2 // hostname + MAC form
	spawnStepNetwork  = 3 // IP config form
	spawnStepCluster  = 4 // HA cluster join IP (HA only)
	spawnStepConfirm  = 5 // review + confirm
	spawnStepLaunched = 6 // waiting for node to boot
)

// checkClusterStatusCmd fetches Proxmox cluster membership for HA wizard step.
func (m PXEModel) checkClusterStatusCmd() tea.Cmd {
	client := m.proxmoxClient
	return func() tea.Msg {
		if client == nil {
			return clusterStatusMsg{err: fmt.Errorf("Proxmox client not configured")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		nodes, err := client.ClusterStatus(ctx)
		return clusterStatusMsg{nodes: nodes, err: err}
	}
}

// createSpawnGroupCmd persists a PXE group for the new node and syncs to Matchbox.
func (m PXEModel) createSpawnGroupCmd() tea.Cmd {
	database := m.database
	mbClient := m.matchboxClient
	hostname := strings.TrimSpace(m.spawnFields[spawnFieldHostname].Value())
	mac := strings.TrimSpace(m.spawnFields[spawnFieldMAC].Value())

	if len(m.profiles) == 0 || m.spawnProfileIdx >= len(m.profiles) {
		return func() tea.Msg { return pxeSpawnDoneMsg{err: fmt.Errorf("no PXE profile selected")} }
	}
	profile := m.profiles[m.spawnProfileIdx]

	slug := strings.ToLower(strings.ReplaceAll(hostname, " ", "-"))
	groupID := "spawn-" + slug
	g := db.PXEGroup{
		ID:         groupID,
		Name:       hostname + " (spawned)",
		ProfileID:  profile.ID,
		MACAddress: mac,
	}

	return func() tea.Msg {
		if database != nil {
			if err := database.SavePXEGroup(g); err != nil {
				return pxeSpawnDoneMsg{err: fmt.Errorf("save group: %w", err)}
			}
		}
		if mbClient != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			selector := map[string]string{}
			if mac != "" {
				selector["mac"] = mac
			}
			err := mbClient.CreateGroup(ctx, api.MatchboxGroup{
				ID:       g.ID,
				Name:     g.Name,
				Profile:  g.ProfileID,
				Selector: selector,
			})
			if err != nil {
				return pxeSpawnDoneMsg{groupID: groupID, err: fmt.Errorf("matchbox sync: %w", err)}
			}
		}
		return pxeSpawnDoneMsg{groupID: groupID}
	}
}

// resetSpawnWizard clears all spawn wizard state.
func (m *PXEModel) resetSpawnWizard() {
	m.spawnStep = spawnStepType
	m.spawnNodeType = "standalone"
	m.spawnProfileIdx = 0
	m.spawnFocus = 0
	m.spawnGroupID = ""
	m.spawnErr = ""
	m.spawnChecking = false
	m.spawning = false
	m.spawnClusterNodes = nil
	for i := range m.spawnFields {
		m.spawnFields[i].SetValue("")
		m.spawnFields[i].Blur()
	}
}

// ── Update ────────────────────────────────────────────────────────────────────

func (m PXEModel) handleSpawnTab(key string, msg tea.KeyMsg) (PXEModel, tea.Cmd) {
	// If a form step has focus, route keys to the active text input.
	formStep := m.spawnStep == spawnStepHostInfo ||
		m.spawnStep == spawnStepNetwork ||
		(m.spawnStep == spawnStepCluster && m.spawnNodeType == "ha")

	if formStep {
		switch key {
		case "esc":
			m.resetSpawnWizard()
			return m, nil
		case "tab", "down":
			maxField := spawnFieldIPConfig // steps 2-3 use fields 0-2
			if m.spawnStep == spawnStepCluster {
				maxField = spawnFieldClusterIP
				// Only field on this step
				m.spawnFields[m.spawnFocus].Blur()
				m.spawnFocus = spawnFieldClusterIP
				m.spawnFields[m.spawnFocus].Focus()
				return m, nil
			}
			m.spawnFields[m.spawnFocus].Blur()
			if m.spawnStep == spawnStepHostInfo {
				next := m.spawnFocus + 1
				if next > spawnFieldMAC {
					next = spawnFieldHostname
				}
				m.spawnFocus = next
			} else { // network
				m.spawnFocus = spawnFieldIPConfig
			}
			m.spawnFields[m.spawnFocus].Focus()
			_ = maxField
			return m, nil
		case "shift+tab", "up":
			m.spawnFields[m.spawnFocus].Blur()
			if m.spawnStep == spawnStepHostInfo {
				prev := m.spawnFocus - 1
				if prev < spawnFieldHostname {
					prev = spawnFieldMAC
				}
				m.spawnFocus = prev
			}
			m.spawnFields[m.spawnFocus].Focus()
			return m, nil
		case "enter":
			// On last field of step, advance wizard
			if m.spawnStep == spawnStepHostInfo && m.spawnFocus == spawnFieldMAC {
				hostname := strings.TrimSpace(m.spawnFields[spawnFieldHostname].Value())
				if hostname == "" {
					m.notice = "hostname is required"
					return m, nil
				}
				m.spawnFields[m.spawnFocus].Blur()
				m.spawnStep = spawnStepNetwork
				m.spawnFocus = spawnFieldIPConfig
				m.spawnFields[spawnFieldIPConfig].Focus()
				return m, nil
			}
			if m.spawnStep == spawnStepHostInfo {
				// advance field within step
				m.spawnFields[m.spawnFocus].Blur()
				m.spawnFocus = spawnFieldMAC
				m.spawnFields[m.spawnFocus].Focus()
				return m, nil
			}
			if m.spawnStep == spawnStepNetwork {
				ipCfg := strings.TrimSpace(m.spawnFields[spawnFieldIPConfig].Value())
				if ipCfg == "" {
					m.notice = "IP config is required (use 'dhcp' for dynamic)"
					return m, nil
				}
				m.spawnFields[m.spawnFocus].Blur()
				if m.spawnNodeType == "ha" {
					m.spawnStep = spawnStepCluster
					m.spawnFocus = spawnFieldClusterIP
					m.spawnFields[spawnFieldClusterIP].Focus()
					m.spawnChecking = true
					return m, m.checkClusterStatusCmd()
				}
				m.spawnStep = spawnStepConfirm
				return m, nil
			}
			if m.spawnStep == spawnStepCluster {
				m.spawnFields[m.spawnFocus].Blur()
				m.spawnStep = spawnStepConfirm
				return m, nil
			}
		default:
			// Route to focused text input
			var cmd tea.Cmd
			m.spawnFields[m.spawnFocus], cmd = m.spawnFields[m.spawnFocus].Update(msg)
			return m, cmd
		}
		// Fallthrough: pass to focused input
		var cmd tea.Cmd
		m.spawnFields[m.spawnFocus], cmd = m.spawnFields[m.spawnFocus].Update(msg)
		return m, cmd
	}

	// Non-form steps
	switch m.spawnStep {
	case spawnStepType:
		switch key {
		case "left", "h", "right", "l", " ":
			if m.spawnNodeType == "standalone" {
				m.spawnNodeType = "ha"
			} else {
				m.spawnNodeType = "standalone"
			}
		case "enter":
			m.spawnStep = spawnStepProfile
		case "esc":
			// nothing — esc on type step goes back to tab bar
		}
	case spawnStepProfile:
		switch key {
		case "up", "k":
			if m.spawnProfileIdx > 0 {
				m.spawnProfileIdx--
			}
		case "down", "j":
			if m.spawnProfileIdx < len(m.profiles)-1 {
				m.spawnProfileIdx++
			}
		case "enter":
			if len(m.profiles) == 0 {
				m.notice = "add a PXE profile first (Profiles tab)"
				return m, nil
			}
			m.spawnStep = spawnStepHostInfo
			m.spawnFocus = spawnFieldHostname
			m.spawnFields[spawnFieldHostname].Focus()
		case "esc":
			m.spawnStep = spawnStepType
		}
	case spawnStepConfirm:
		switch key {
		case "y", "Y":
			m.spawning = true
			m.spawnErr = ""
			return m, m.createSpawnGroupCmd()
		case "esc":
			// go back one step
			if m.spawnNodeType == "ha" {
				m.spawnStep = spawnStepCluster
				m.spawnFocus = spawnFieldClusterIP
				m.spawnFields[spawnFieldClusterIP].Focus()
			} else {
				m.spawnStep = spawnStepNetwork
				m.spawnFocus = spawnFieldIPConfig
				m.spawnFields[spawnFieldIPConfig].Focus()
			}
		}
	case spawnStepLaunched:
		switch key {
		case "R":
			return m, m.loadAll()
		case "esc":
			m.resetSpawnWizard()
		}
	}
	return m, nil
}

func (m PXEModel) viewSpawn(height int) string {
	var b strings.Builder

	totalSteps := spawnStepLaunched
	if m.spawnNodeType != "ha" {
		totalSteps-- // no cluster step for standalone
	}

	// Header
	stepLabel := ""
	switch m.spawnStep {
	case spawnStepType:
		stepLabel = "Step 1: Node Type"
	case spawnStepProfile:
		stepLabel = "Step 2: PXE Profile"
	case spawnStepHostInfo:
		stepLabel = "Step 3: Host Info"
	case spawnStepNetwork:
		stepLabel = "Step 4: Network"
	case spawnStepCluster:
		stepLabel = "Step 5: Cluster"
	case spawnStepConfirm:
		stepLabel = "Review & Confirm"
	case spawnStepLaunched:
		stepLabel = "Launched"
	}
	_ = totalSteps
	b.WriteString(styleSubtle.Render(fmt.Sprintf("  Spawn Node Wizard — %s\n", stepLabel)))
	b.WriteString(styleDim.Render("  " + strings.Repeat("─", min(m.width-4, 80)) + "\n\n"))

	if m.spawnErr != "" {
		b.WriteString(styleStopped.Render("  ✗ "+m.spawnErr) + "\n\n")
	}

	switch m.spawnStep {
	case spawnStepType:
		b.WriteString(styleDim.Render("  Choose what kind of node to bring up:\n\n"))
		standalone := "  [ standalone ]  — independent bare-metal node, separate from Proxmox cluster\n"
		ha := "  [ HA cluster ]  — Proxmox VE node that will join the existing cluster\n"
		if m.spawnNodeType == "standalone" {
			b.WriteString(styleSelected.Render(strings.TrimRight(standalone, "\n")) + "\n")
			b.WriteString(styleDim.Render(ha))
		} else {
			b.WriteString(styleDim.Render(standalone))
			b.WriteString(styleSelected.Render(strings.TrimRight(ha, "\n")) + "\n")
		}
		b.WriteString(styleDim.Render("\n  ← / → / space to toggle · enter to continue\n"))

	case spawnStepProfile:
		if len(m.profiles) == 0 {
			b.WriteString(stylePaused.Render(
				"  No PXE profiles found.\n  Go to the Profiles or Templates tab to create one first.\n"))
		} else {
			b.WriteString(styleDim.Render("  Select the boot profile for the new node:\n\n"))
			for i, p := range m.profiles {
				if i >= height-6 {
					break
				}
				row := fmt.Sprintf("  %-22s  %s", truncate(p.ID, 22), truncate(p.Name, 40))
				if i == m.spawnProfileIdx {
					b.WriteString(styleSelected.Render(row) + "\n")
				} else {
					b.WriteString(styleDim.Render(row) + "\n")
				}
			}
			b.WriteString(styleDim.Render("\n  ↑/↓ select · enter to continue · esc back\n"))
		}

	case spawnStepHostInfo:
		b.WriteString(styleDim.Render("  Enter host identification:\n\n"))
		labels := []string{"Hostname", "MAC Address"}
		fields := []int{spawnFieldHostname, spawnFieldMAC}
		for fi, idx := range fields {
			lbl := fmt.Sprintf("  %-14s ", labels[fi])
			if m.spawnFocus == idx {
				b.WriteString(styleSelected.Render(lbl) + m.spawnFields[idx].View() + "\n")
			} else {
				b.WriteString(styleDim.Render(lbl) + m.spawnFields[idx].View() + "\n")
			}
		}
		b.WriteString(styleDim.Render("\n  tab/enter advance · esc cancel\n"))

	case spawnStepNetwork:
		b.WriteString(styleDim.Render("  Network configuration:\n\n"))
		lbl := "  IP / CIDR        "
		if m.spawnFocus == spawnFieldIPConfig {
			b.WriteString(styleSelected.Render(lbl) + m.spawnFields[spawnFieldIPConfig].View() + "\n")
		} else {
			b.WriteString(styleDim.Render(lbl) + m.spawnFields[spawnFieldIPConfig].View() + "\n")
		}
		b.WriteString(styleDim.Render("\n  Examples: dhcp  ·  192.168.1.50/24\n"))
		b.WriteString(styleDim.Render("  enter to continue · esc cancel\n"))

	case spawnStepCluster:
		b.WriteString(styleDim.Render("  HA cluster join configuration:\n\n"))
		if m.spawnChecking {
			b.WriteString("  " + m.spinner.View() + " fetching cluster status…\n\n")
		} else if len(m.spawnClusterNodes) > 0 {
			b.WriteString(styleDim.Render("  Current cluster members:\n"))
			for _, n := range m.spawnClusterNodes {
				dot := styleRunning.Render("●")
				if n.Online != 1 {
					dot = styleStopped.Render("●")
				}
				b.WriteString(fmt.Sprintf("    %s  %-16s  %s\n", dot, n.Name, n.IP))
			}
			b.WriteString("\n")
		}
		lbl := "  Existing node IP "
		if m.spawnFocus == spawnFieldClusterIP {
			b.WriteString(styleSelected.Render(lbl) + m.spawnFields[spawnFieldClusterIP].View() + "\n")
		} else {
			b.WriteString(styleDim.Render(lbl) + m.spawnFields[spawnFieldClusterIP].View() + "\n")
		}
		b.WriteString(styleDim.Render("\n  IP of any online cluster member (used in join instructions after boot)\n"))
		b.WriteString(styleDim.Render("  enter to continue · esc back\n"))

	case spawnStepConfirm:
		b.WriteString(styleDim.Render("  Please review your configuration:\n\n"))
		profName := "(none)"
		if len(m.profiles) > 0 && m.spawnProfileIdx < len(m.profiles) {
			profName = m.profiles[m.spawnProfileIdx].ID
		}
		rows := []struct{ label, value string }{
			{"Node type", m.spawnNodeType},
			{"PXE profile", profName},
			{"Hostname", strings.TrimSpace(m.spawnFields[spawnFieldHostname].Value())},
			{"MAC address", strings.TrimSpace(m.spawnFields[spawnFieldMAC].Value())},
			{"IP config", strings.TrimSpace(m.spawnFields[spawnFieldIPConfig].Value())},
		}
		if m.spawnNodeType == "ha" {
			rows = append(rows, struct{ label, value string }{
				"Join cluster IP", strings.TrimSpace(m.spawnFields[spawnFieldClusterIP].Value()),
			})
		}
		for _, r := range rows {
			b.WriteString(fmt.Sprintf("  %-16s  %s\n", styleDim.Render(r.label+":"), r.value))
		}
		if m.spawning {
			b.WriteString("\n  " + m.spinner.View() + " creating PXE group and syncing to Matchbox…\n")
		} else {
			b.WriteString(styleDim.Render("\n  enter / y to spawn · esc go back\n"))
		}

	case spawnStepLaunched:
		b.WriteString(styleRunning.Render(
			fmt.Sprintf("  ✓ PXE group %q created and synced to Matchbox.\n\n", m.spawnGroupID)))
		b.WriteString(styleDim.Render("  Power on the bare-metal machine and boot from network.\n"))
		b.WriteString(styleDim.Render("  The Boot Log tab will show an entry when the node first PXE boots.\n\n"))

		if m.spawnNodeType == "ha" {
			clusterIP := strings.TrimSpace(m.spawnFields[spawnFieldClusterIP].Value())
			b.WriteString(styleSubtle.Render("  Post-boot steps to join the Proxmox cluster:\n"))
			b.WriteString(styleDim.Render("    1. Wait for node to boot and install Proxmox VE via PXE\n"))
			b.WriteString(styleDim.Render("    2. SSH into the new node and run:\n"))
			if clusterIP != "" {
				b.WriteString(styleCyan.Render(
					fmt.Sprintf("         pvecm add %s\n", clusterIP)))
			} else {
				b.WriteString(styleCyan.Render(
					"         pvecm add <existing-cluster-node-ip>\n"))
			}
			b.WriteString(styleDim.Render("    3. Verify in Proxmox UI: Datacenter → Cluster\n\n"))
		}

		hostname := strings.TrimSpace(m.spawnFields[spawnFieldHostname].Value())
		ipCfg := strings.TrimSpace(m.spawnFields[spawnFieldIPConfig].Value())
		if hostname != "" {
			b.WriteString(styleDim.Render(fmt.Sprintf("  Hostname: %s   IP: %s\n\n", hostname, ipCfg)))
		}

		// Show last few boot log entries filtered by MAC if available
		mac := strings.TrimSpace(m.spawnFields[spawnFieldMAC].Value())
		var relevant []db.PXEBootEvent
		for _, ev := range m.bootLog {
			if mac == "" || strings.EqualFold(ev.MACAddress, mac) {
				relevant = append(relevant, ev)
			}
		}
		if len(relevant) > 0 {
			b.WriteString(styleSubtle.Render("  Recent boot events for this node:\n"))
			for i, ev := range relevant {
				if i >= 5 {
					break
				}
				b.WriteString(styleDim.Render(fmt.Sprintf("    %s  %s  %s\n",
					fmtAge(ev.BootedAt), ev.IPAddress, ev.ProfileID)))
			}
		} else if mac != "" {
			b.WriteString(styleDim.Render("  No boot events for this MAC yet — waiting for node to PXE boot…\n"))
		}
		b.WriteString(styleDim.Render("\n  R reload boot log · esc reset wizard\n"))
	}

	return b.String()
}
