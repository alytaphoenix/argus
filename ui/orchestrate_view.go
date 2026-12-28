package ui

import (
	"fmt"
	"strings"
)

// ── Views ────────────────────────────────────────────────────────────────────
// All rendering for the Orchestrate screen. Model and key handling live in
// orchestrate.go; commands in orchestrate_cmds.go.

func (m OrchestrateModel) renderTabBar() string {
	return renderTabs(orchTabLabels, int(m.tab))
}

func (m OrchestrateModel) View() string {
	title := renderHeader("orchestrate")
	tabs := m.renderTabBar()

	var status string
	if m.err != nil {
		status = styleError.Render("✗ " + sanitizeText(m.err.Error()))
	} else if m.notice != "" {
		status = styleRunning.Render("✓ " + sanitizeText(m.notice))
	}
	if m.acting {
		status = m.spinner.View() + " " + styleDim.Render(m.notice)
	}
	// Show spinner if any bootstrap service is actively checking/provisioning/ingesting.
	if m.tab == orchTabBootstrap && status == "" {
		for _, svc := range m.bootstrapServices {
			if svc.status == bsvcChecking || svc.provisioning || svc.ingesting {
				status = m.spinner.View() + " " + styleDim.Render(m.notice)
				break
			}
		}
	}
	// Show JID in spinner line when polling a provision.
	if m.activeJID != "" {
		status = m.spinner.View() + " " + styleDim.Render(m.notice)
	}

	var body string
	switch m.tab {
	case orchTabKeys:
		body = m.viewKeys()
	case orchTabPending:
		body = m.viewPending()
	case orchTabPillar:
		body = m.viewPillar()
	case orchTabBootstrap:
		body = m.viewBootstrap()
	}

	// Overlays in priority order (highest priority last = topmost in view).
	if m.confirm != nil {
		body = m.viewConfirm()
	}
	if m.bsvcActionDialog != nil {
		body = m.viewBootstrapActionDialog()
	}
	if m.provisionForm != nil {
		body = m.viewProvisionForm()
	}
	if m.provisionConfirm != nil {
		body = m.viewProvisionConfirm()
	}

	var help string
	switch {
	case m.provisionConfirm != nil:
		help = styleBold.Render("y") + " confirm  " + styleDim.Render("n/esc") + " cancel"
	case m.bsvcActionDialog != nil:
		help = styleDim.Render("↑/↓") + " navigate  " + styleDim.Render("enter") + " confirm  " + styleDim.Render("esc") + " cancel"
	case m.provisionForm != nil:
		queueStr := ""
		if len(m.provisionQueue) > 0 {
			queueStr = fmt.Sprintf("  (%d more in queue)", len(m.provisionQueue))
		}
		help = styleDim.Render("tab") + " next  " + styleDim.Render("ctrl+s") + " confirm  " + styleDim.Render("esc") + " cancel" + styleDim.Render(queueStr)
	case m.confirm != nil:
		help = styleBold.Render("y") + " confirm  " + styleDim.Render("n/esc") + " cancel"
	case m.tab == orchTabKeys:
		help = styleDim.Render("a") + " accept  " + styleDim.Render("r") + " reject  " + styleDim.Render("R") + " refresh  " + styleDim.Render("b") + " back"
	case m.tab == orchTabPending:
		help = styleDim.Render("s") + " apply salt  " + styleDim.Render("R") + " refresh  " + styleDim.Render("b") + " back"
	case m.tab == orchTabPillar:
		help = styleDim.Render("t") + " sync TrueNAS  " + styleDim.Render("p") + " push to master  " + styleDim.Render("n") + " new  " + styleDim.Render("d") + " delete  " + styleDim.Render("b") + " back"
	case m.tab == orchTabBootstrap:
		help = styleDim.Render("x") + " check all  " + styleDim.Render("P") + " provision all missing  " + styleDim.Render("enter") + " action  " + styleDim.Render("s") + " skip  " + styleDim.Render("b") + " back"
	}

	parts := []string{title + "\n" + tabs}
	if status != "" {
		parts = append(parts, status)
	}
	parts = append(parts, body, help)
	return strings.Join(parts, "\n")
}

func (m OrchestrateModel) viewKeys() string {
	if m.saltClient == nil {
		return styleDim.Render("Salt not configured — add [salt] to config.toml to manage minion keys.")
	}
	if m.keys == nil {
		return m.spinner.View() + " loading keys..."
	}

	var sb strings.Builder
	pending := m.keys.Pending
	rejected := m.keys.Rejected
	accepted := m.keys.Accepted

	sb.WriteString(styleBold.Render(fmt.Sprintf("Accepted: %d  Pending: %d  Rejected: %d", len(accepted), len(pending), len(rejected))))
	sb.WriteString("\n\n")

	if len(pending) == 0 && len(rejected) == 0 {
		sb.WriteString(styleDim.Render("No pending or rejected keys."))
		return sb.String()
	}

	hdr := fmt.Sprintf("%-4s  %-30s  %-12s  %s", "#", "MINION", "STATUS", "PROFILE")
	sb.WriteString(styleSubtle.Render(hdr) + "\n")

	idx := 0
	for _, minion := range pending {
		profile, _ := m.matchMinion(minion)
		matchStr := styleDim.Render("-")
		if profile != "" {
			matchStr = styleRunning.Render(profile)
		}
		row := fmt.Sprintf("%-4d  %-30s  %-12s  %s", idx+1, truncate(minion, 30), "[PENDING]", matchStr)
		if idx == m.cursor {
			sb.WriteString(styleSelected.Render(row) + "\n")
		} else {
			sb.WriteString(row + "\n")
		}
		idx++
	}
	for _, minion := range rejected {
		row := fmt.Sprintf("%-4d  %-30s  %-12s  %s", idx+1, truncate(minion, 30), styleError.Render("[REJECTED]"), styleDim.Render("-"))
		if idx == m.cursor {
			sb.WriteString(styleSelected.Render(row) + "\n")
		} else {
			sb.WriteString(row + "\n")
		}
		idx++
	}

	return sb.String()
}

func (m OrchestrateModel) viewPending() string {
	if m.saltClient == nil {
		return styleDim.Render("Salt not configured — add [salt] to config.toml to manage pending VMs.")
	}
	if len(m.pending) == 0 {
		return styleDim.Render("No VMs awaiting salt apply. Provision a VM with a salt profile assigned and it will appear here.")
	}
	var sb strings.Builder
	hdr := fmt.Sprintf("%-6s  %-20s  %-15s  %-20s  %s", "VMID", "NAME", "IP", "PROFILE", "PROVISIONED")
	sb.WriteString(styleSubtle.Render(hdr) + "\n")
	for i, vm := range m.pending {
		ts := vm.ProvisionedAt.Format("2006-01-02 15:04")
		row := fmt.Sprintf("%-6d  %-20s  %-15s  %-20s  %s",
			vm.VMID, truncate(vm.Name, 20), truncate(vm.VMIP, 15), truncate(vm.SaltProfile, 20), ts)
		if i == m.cursor {
			sb.WriteString(styleSelected.Render(row) + "\n")
		} else {
			sb.WriteString(row + "\n")
		}
	}
	return sb.String()
}

func (m OrchestrateModel) viewPillar() string {
	if m.form != nil {
		return m.renderPillarForm()
	}

	var sb strings.Builder

	masterMinion := m.saltCfg.MasterMinion
	if masterMinion == "" {
		masterMinion = "<master_minion>"
	}
	pillarBase := m.saltCfg.PillarBase
	if pillarBase == "" {
		pillarBase = "/srv/pillar"
	}
	hint := fmt.Sprintf("Add to %s/top.sls:\n  base:\n    '*':\n      - argus_cluster\n    '%s':\n      - argus_profiles/<profile>", pillarBase, masterMinion)
	sb.WriteString(styleDim.Render(hint) + "\n\n")

	if len(m.pillar) == 0 {
		sb.WriteString(styleDim.Render("No cluster pillar entries. Press t to sync TrueNAS datasets, or n to add manually."))
		return sb.String()
	}

	hdr := fmt.Sprintf("%-25s  %-10s  %s", "KEY", "SOURCE", "UPDATED")
	sb.WriteString(styleSubtle.Render(hdr) + "\n")
	for i, e := range m.pillar {
		row := fmt.Sprintf("%-25s  %-10s  %s", truncate(e.Key, 25), e.Source, e.UpdatedAt.Format("2006-01-02 15:04"))
		if i == m.cursor {
			sb.WriteString(styleSelected.Render(row) + "\n")
		} else {
			sb.WriteString(row + "\n")
		}
	}
	return sb.String()
}

func (m OrchestrateModel) renderPillarForm() string {
	var sb strings.Builder
	sb.WriteString(styleBold.Render("New cluster pillar entry") + "\n\n")
	labels := []string{"Key", "Value", "Source"}
	for i, inp := range m.form.inputs {
		label := styleDim.Render(labels[i] + ": ")
		if i == m.form.focused {
			label = styleBold.Render(labels[i] + ": ")
		}
		sb.WriteString(label + inp.View() + "\n")
	}
	sb.WriteString("\n" + styleDim.Render("tab/shift+tab") + " navigate  " + styleDim.Render("ctrl+s") + " save  " + styleDim.Render("esc") + " cancel")
	return sb.String()
}

func bsvcStatusLabel(s bsvcStatus) string {
	switch s {
	case bsvcChecking:
		return styleDim.Render("[CHECK]")
	case bsvcOK:
		return styleRunning.Render("[  OK  ]")
	case bsvcPartial:
		return styleBold.Render("[PARTL ]")
	case bsvcMissing:
		return styleError.Render("[ MISS ]")
	case bsvcNotConfigured:
		return styleDim.Render("[CONFIG]")
	case bsvcSkipped:
		return styleDim.Render("[SKIP  ]")
	default:
		return styleDim.Render("[  ?   ]")
	}
}

func (m OrchestrateModel) viewBootstrap() string {
	var sb strings.Builder
	sb.WriteString(styleBold.Render("Bootstrap — check and wire up homelab services") + "\n\n")

	switch {
	case m.clusterDiscoverErr != nil:
		msg := "cluster inventory: unavailable (" + m.clusterDiscoverErr.Error() + ")"
		if len(m.clusterGuests) > 0 {
			msg += " — showing last successful scan, may be stale"
		}
		sb.WriteString(styleDim.Render(msg) + "\n\n")
	case m.clusterDiscovered:
		managed, unmanaged := 0, 0
		for _, g := range m.clusterGuests {
			if g.ArgusManaged {
				managed++
			} else {
				unmanaged++
			}
		}
		line := fmt.Sprintf("cluster inventory: %d VM/LXC found — %d argus-managed, %d unmanaged", len(m.clusterGuests), managed, unmanaged)
		if m.clusterUnreachableNodes > 0 {
			line += fmt.Sprintf(" (%d node(s) unreachable — incomplete)", m.clusterUnreachableNodes)
		}
		if m.clusterDBErr != nil {
			line += " (managed/unmanaged split may be inaccurate — db lookup failed)"
		}
		sb.WriteString(styleDim.Render(line) + "\n\n")
	}

	hdr := fmt.Sprintf("%-3s  %-9s  %-22s  %s", "#", "STATUS", "SERVICE", "DETAIL")
	sb.WriteString(styleSubtle.Render(hdr) + "\n")

	blocked := m.blockedBy()
	for i, svc := range m.bootstrapServices {
		statusLabel := bsvcStatusLabel(svc.status)
		if svc.provisioning || svc.ingesting {
			statusLabel = m.spinner.View()
		}
		detail := sanitizeText(svc.detail)
		if svc.errMsg != "" {
			detail = styleError.Render(sanitizeText(svc.errMsg))
		}
		if dep, isBlocked := blocked[svc.id]; isBlocked && svc.status == bsvcUnknown {
			detail = styleDim.Render("needs " + dep + " first")
		}
		row := fmt.Sprintf("%-3d  %s  %-22s  %s", i+1, statusLabel, truncate(svc.name, 22), detail)
		if i == m.cursor {
			sb.WriteString(styleSelected.Render(row) + "\n")
		} else if _, isBlocked := blocked[svc.id]; isBlocked && svc.status == bsvcUnknown {
			sb.WriteString(styleDim.Render(row) + "\n")
		} else {
			sb.WriteString(row + "\n")
		}
	}

	sb.WriteString("\n" + styleDim.Render("x check all  P provision missing in order  enter act on selected"))
	return sb.String()
}

func (m OrchestrateModel) viewBootstrapActionDialog() string {
	d := m.bsvcActionDialog
	svc := m.bootstrapServiceByID(d.service)
	var sb strings.Builder
	sb.WriteString(styleBold.Render("Action: "+svc.name) + " — " + styleDim.Render(svc.detail) + "\n")
	if d.detail != "" {
		sb.WriteString(styleDim.Render("⚠  "+sanitizeText(d.detail)) + "\n")
	}
	sb.WriteString("\n")
	for i, opt := range d.opts {
		if i == d.cursor {
			sb.WriteString(styleSelected.Render("► "+opt) + "\n")
		} else {
			sb.WriteString("  " + opt + "\n")
		}
	}
	sb.WriteString("\n" + styleDim.Render("↑/↓ navigate  enter confirm  esc cancel"))
	return sb.String()
}

func (m OrchestrateModel) viewProvisionForm() string {
	svcID := m.provisioningFor
	svc := m.bootstrapServiceByID(svcID)
	var sb strings.Builder
	sb.WriteString(styleBold.Render("Provision "+svc.name+" via Salt") + "\n\n")
	labels := []string{"Target minion", "Salt state   "}
	for i, inp := range m.provisionForm.inputs {
		label := styleDim.Render(labels[i] + ": ")
		if i == m.provisionForm.focused {
			label = styleBold.Render(labels[i] + ": ")
		}
		sb.WriteString(label + inp.View() + "\n")
		if i == 0 {
			// Show accepted minions as hints below the target field.
			if len(m.provisionForm.knownHints) > 1 {
				sb.WriteString(styleDim.Render("  known: "+strings.Join(m.provisionForm.knownHints, ", ")) + "\n")
			}
			// Show derived URL preview when a spec is available.
			if target := strings.TrimSpace(inp.Value()); target != "" {
				if spec, ok := bootstrapSpecs()[svcID]; ok && spec.patchConfig != nil {
					if u := spec.deriveURL(target, m.cfg.Globals.Domain); u != "" {
						sb.WriteString(styleDim.Render("  → will configure: "+u) + "\n")
					}
				}
			}
		}
	}
	sb.WriteString("\n" + styleDim.Render("tab") + " next  " + styleDim.Render("ctrl+s") + " continue  " + styleDim.Render("esc") + " cancel")
	return sb.String()
}

func (m OrchestrateModel) viewProvisionConfirm() string {
	c := m.provisionConfirm
	var sb strings.Builder
	sb.WriteString(styleBold.Render("Confirm: provision "+c.svcName) + "\n\n")
	sb.WriteString(fmt.Sprintf("Will run:  %s\n", styleBold.Render("salt '"+c.target+"' state.apply "+c.state)))
	if c.targetWarning != "" {
		sb.WriteString(styleError.Render("⚠  "+c.targetWarning) + "\n")
	}
	if c.derivedURL != "" {
		sb.WriteString(styleDim.Render("On success: writes config.toml — "+c.svcID+" url = "+c.derivedURL) + "\n")
		sb.WriteString(styleDim.Render("            (reformats config.toml; comments preserved as generated header)") + "\n")
	}
	sb.WriteString("\n")
	sb.WriteString(styleBold.Render("y") + " confirm  " + styleDim.Render("n/esc") + " cancel")
	return sb.String()
}

func (m OrchestrateModel) bootstrapServiceByID(id string) bootstrapService {
	for _, svc := range m.bootstrapServices {
		if svc.id == id {
			return svc
		}
	}
	return bootstrapService{id: id, name: id}
}

// blockedBy returns a map of svcID → blocking dep ID for services whose deps
// aren't yet OK or skipped. Deps are advisory — blocking is visual only.
func (m OrchestrateModel) blockedBy() map[string]string {
	statusByID := make(map[string]bsvcStatus, len(m.bootstrapServices))
	for _, svc := range m.bootstrapServices {
		statusByID[svc.id] = svc.status
	}
	blocked := map[string]string{}
	for id, spec := range bootstrapSpecs() {
		for _, dep := range spec.deps {
			if s := statusByID[dep]; s != bsvcOK && s != bsvcSkipped {
				blocked[id] = dep
				break
			}
		}
	}
	return blocked
}

func (m OrchestrateModel) viewConfirm() string {
	c := m.confirm
	var sb strings.Builder
	if c.action == "delete_pillar" {
		sb.WriteString(styleBold.Render("Confirm delete pillar key") + "\n\n")
		sb.WriteString(fmt.Sprintf("Delete pillar key %q? this will need to be re-pushed to re-add it\n", c.pillarKey))
		sb.WriteString("\n")
		sb.WriteString(styleBold.Render("y") + " confirm  " + styleDim.Render("n/esc") + " cancel")
		return sb.String()
	}
	sb.WriteString(styleBold.Render(fmt.Sprintf("Confirm %s key", c.action)) + "\n\n")
	sb.WriteString(fmt.Sprintf("Minion:  %s\n", styleBold.Render(c.minion)))
	if c.profile != "" {
		sb.WriteString(fmt.Sprintf("Profile: %s  (pillar + states will be applied)\n", styleRunning.Render(c.profile)))
	} else {
		sb.WriteString(styleDim.Render("No matching provisioned VM found — key only, no auto-apply.") + "\n")
	}
	sb.WriteString("\n")
	sb.WriteString(styleBold.Render("y") + " confirm  " + styleDim.Render("n/esc") + " cancel")
	return sb.String()
}
