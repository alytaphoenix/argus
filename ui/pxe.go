package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/db"
)

// ── Tabs ──────────────────────────────────────────────────────────────────────

type pxeTab int

const (
	pxeTabProfiles pxeTab = iota
	pxeTabGroups
	pxeTabBootLog
	pxeTabTemplates
	pxeTabSpawn
	pxeTabCount
)

var pxeTabLabels = []string{"Profiles", "Groups", "Boot Log", "Templates", "Spawn Node"}

// ── Form field indices ────────────────────────────────────────────────────────

const (
	pxeProfFieldID     = 0
	pxeProfFieldName   = 1
	pxeProfFieldDesc   = 2
	pxeProfFieldKernel = 3
	pxeProfFieldInitrd = 4
	pxeProfFieldArgs   = 5
	pxeProfFieldCount  = 6
)

const (
	pxeGrpFieldID      = 0
	pxeGrpFieldName    = 1
	pxeGrpFieldProfile = 2
	pxeGrpFieldMAC     = 3
	pxeGrpFieldCount   = 4
)

// ── Model ─────────────────────────────────────────────────────────────────────

// PXEModel manages PXE profiles, groups, and boot history.
type PXEModel struct {
	width, height int
	tab           pxeTab

	matchboxClient *api.MatchboxClient
	proxmoxClient  *api.Client
	database       *db.DB

	// Profiles tab
	profiles   []db.PXEProfile
	profCursor int
	addingProf bool
	profFields [pxeProfFieldCount]textinput.Model
	profFocus  int

	// Groups tab
	groups    []db.PXEGroup
	grpCursor int
	addingGrp bool
	grpFields [pxeGrpFieldCount]textinput.Model
	grpFocus  int

	// Boot log tab
	bootLog    []db.PXEBootEvent
	bootCursor int

	// Templates tab (read-only catalog)
	tmplCursor int

	// Matchbox sync status
	matchboxOnline  bool
	matchboxChecked bool

	// confirmAction gates destructive PXE actions (delete profile/group,
	// sync-all to Matchbox) behind an explicit y/Y. Values:
	// "deleteProfile", "deleteGroup", "sync".
	confirmAction string
	confirmID     string
	confirmName   string

	// Spawn wizard
	spawnStep         int
	spawnNodeType     string // "standalone" | "ha"
	spawnProfileIdx   int
	spawnFields       [spawnFieldCount]textinput.Model
	spawnFocus        int
	spawnClusterNodes []api.ClusterNode
	spawnChecking     bool
	spawning          bool
	spawnGroupID      string
	spawnErr          string

	spinner spinner.Model
	loading bool
	notice  string
}

func NewPXEModel(matchboxClient *api.MatchboxClient, proxmoxClient *api.Client, database *db.DB) PXEModel {
	sp := newSpinner()

	// Profile form fields
	var pf [pxeProfFieldCount]textinput.Model
	pfPlaceholders := []string{
		"id (slug, e.g. ubuntu-24-04)",
		"display name",
		"description",
		"kernel URL",
		"initrd URLs (comma-separated, or empty)",
		"kernel args",
	}
	for i := range pf {
		ti := textinput.New()
		ti.Placeholder = pfPlaceholders[i]
		ti.CharLimit = 512
		pf[i] = ti
	}

	// Group form fields
	var gf [pxeGrpFieldCount]textinput.Model
	gfPlaceholders := []string{
		"id (slug)",
		"display name",
		"profile id",
		"MAC address (empty = catch-all)",
	}
	for i := range gf {
		ti := textinput.New()
		ti.Placeholder = gfPlaceholders[i]
		ti.CharLimit = 128
		gf[i] = ti
	}

	// Spawn wizard form fields
	var sf [spawnFieldCount]textinput.Model
	sfPlaceholders := []string{
		"hostname (e.g. pve-node-04)",
		"MAC address (e.g. aa:bb:cc:dd:ee:ff)",
		"IP/CIDR or 'dhcp' (e.g. 192.168.1.50/24)",
		"existing cluster node IP (e.g. 192.168.1.10)",
	}
	for i := range sf {
		ti := textinput.New()
		ti.Placeholder = sfPlaceholders[i]
		ti.CharLimit = 256
		sf[i] = ti
	}

	return PXEModel{
		matchboxClient: matchboxClient,
		proxmoxClient:  proxmoxClient,
		database:       database,
		spinner:        sp,
		profFields:     pf,
		grpFields:      gf,
		spawnFields:    sf,
		spawnNodeType:  "standalone",
	}
}

func (m PXEModel) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, m.loadAll(), m.checkMatchbox())
}

// ── Commands ──────────────────────────────────────────────────────────────────

func (m PXEModel) loadAll() tea.Cmd {
	database := m.database
	return func() tea.Msg {
		if database == nil {
			return pxeLoadedMsg{}
		}
		profiles, _ := database.PXEProfiles()
		groups, _ := database.PXEGroups()
		boots, _ := database.RecentPXEBoots(50)
		return pxeLoadedMsg{profiles: profiles, groups: groups, bootLog: boots}
	}
}

func (m PXEModel) checkMatchbox() tea.Cmd {
	client := m.matchboxClient
	return func() tea.Msg {
		if client == nil {
			return matchboxStatusMsg{online: false}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := client.Ping(ctx)
		return matchboxStatusMsg{online: err == nil}
	}
}

func (m PXEModel) syncToMatchbox(profiles []db.PXEProfile, groups []db.PXEGroup) tea.Cmd {
	client := m.matchboxClient
	return func() tea.Msg {
		if client == nil {
			return matchboxSyncedMsg{err: fmt.Errorf("Matchbox not configured")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		for _, p := range profiles {
			var initrds []string
			json.Unmarshal([]byte(p.InitrdURLs), &initrds) //nolint:errcheck
			args := strings.Fields(p.KernelArgs)
			err := client.CreateProfile(ctx, api.MatchboxProfile{
				ID:   p.ID,
				Name: p.Name,
				Boot: api.MatchboxBoot{
					Kernel: p.KernelURL,
					Initrd: initrds,
					Args:   args,
				},
			})
			if err != nil {
				return matchboxSyncedMsg{err: fmt.Errorf("profile %s: %w", p.ID, err)}
			}
		}
		for _, g := range groups {
			selector := map[string]string{}
			if g.MACAddress != "" {
				selector["mac"] = g.MACAddress
			}
			err := client.CreateGroup(ctx, api.MatchboxGroup{
				ID:       g.ID,
				Name:     g.Name,
				Profile:  g.ProfileID,
				Selector: selector,
			})
			if err != nil {
				return matchboxSyncedMsg{err: fmt.Errorf("group %s: %w", g.ID, err)}
			}
		}
		return matchboxSyncedMsg{}
	}
}

func (m PXEModel) saveProfileCmd() tea.Cmd {
	database := m.database
	p := db.PXEProfile{
		ID:          strings.TrimSpace(m.profFields[pxeProfFieldID].Value()),
		Name:        strings.TrimSpace(m.profFields[pxeProfFieldName].Value()),
		Description: strings.TrimSpace(m.profFields[pxeProfFieldDesc].Value()),
		KernelURL:   strings.TrimSpace(m.profFields[pxeProfFieldKernel].Value()),
		KernelArgs:  strings.TrimSpace(m.profFields[pxeProfFieldArgs].Value()),
	}
	// Parse initrd as JSON array or comma list.
	initrdRaw := strings.TrimSpace(m.profFields[pxeProfFieldInitrd].Value())
	if initrdRaw != "" && !strings.HasPrefix(initrdRaw, "[") {
		parts := strings.Split(initrdRaw, ",")
		for i := range parts {
			parts[i] = strings.TrimSpace(parts[i])
		}
		b, _ := json.Marshal(parts)
		p.InitrdURLs = string(b)
	} else {
		p.InitrdURLs = initrdRaw
	}
	return func() tea.Msg {
		if database == nil {
			return pxeProfileSavedMsg{err: fmt.Errorf("no database")}
		}
		return pxeProfileSavedMsg{err: database.SavePXEProfile(p)}
	}
}

func (m PXEModel) deleteProfileCmd(id string) tea.Cmd {
	database := m.database
	return func() tea.Msg {
		if database == nil {
			return pxeProfileSavedMsg{}
		}
		return pxeProfileSavedMsg{err: database.DeletePXEProfile(id)}
	}
}

func (m PXEModel) saveGroupCmd() tea.Cmd {
	database := m.database
	g := db.PXEGroup{
		ID:         strings.TrimSpace(m.grpFields[pxeGrpFieldID].Value()),
		Name:       strings.TrimSpace(m.grpFields[pxeGrpFieldName].Value()),
		ProfileID:  strings.TrimSpace(m.grpFields[pxeGrpFieldProfile].Value()),
		MACAddress: strings.TrimSpace(m.grpFields[pxeGrpFieldMAC].Value()),
	}
	return func() tea.Msg {
		if database == nil {
			return pxeGroupSavedMsg{err: fmt.Errorf("no database")}
		}
		return pxeGroupSavedMsg{err: database.SavePXEGroup(g)}
	}
}

func (m PXEModel) deleteGroupCmd(id string) tea.Cmd {
	database := m.database
	return func() tea.Msg {
		if database == nil {
			return pxeGroupSavedMsg{err: fmt.Errorf("no database")}
		}
		return pxeGroupSavedMsg{err: database.DeletePXEGroup(id)}
	}
}

// cloneTemplateCmd creates a new DB profile from a built-in template.
func (m PXEModel) cloneTemplateCmd(tmpl api.PXETemplate) tea.Cmd {
	database := m.database
	return func() tea.Msg {
		if database == nil {
			return pxeProfileSavedMsg{err: fmt.Errorf("no database")}
		}
		var initrdJSON string
		if len(tmpl.Initrd) > 0 {
			b, _ := json.Marshal(tmpl.Initrd)
			initrdJSON = string(b)
		}
		p := db.PXEProfile{
			ID:          tmpl.Key,
			Name:        tmpl.Name,
			Description: tmpl.Description,
			KernelURL:   tmpl.Kernel,
			InitrdURLs:  initrdJSON,
			KernelArgs:  tmpl.Args,
			Template:    tmpl.Key,
		}
		return pxeProfileSavedMsg{err: database.SavePXEProfile(p)}
	}
}

func (m PXEModel) Update(msg tea.Msg) (PXEModel, tea.Cmd) {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case pxeLoadedMsg:
		m.loading = false
		m.profiles = msg.profiles
		m.groups = msg.groups
		m.bootLog = msg.bootLog
		return m, nil

	case matchboxStatusMsg:
		m.matchboxOnline = msg.online
		m.matchboxChecked = true
		return m, nil

	case matchboxSyncedMsg:
		m.loading = false
		if msg.err != nil {
			m.notice = "sync error: " + msg.err.Error()
		} else {
			m.notice = "synced to Matchbox"
		}
		return m, nil

	case pxeProfileSavedMsg:
		m.addingProf = false
		if msg.err != nil {
			m.notice = "error: " + msg.err.Error()
		} else {
			m.notice = "profile saved"
			m.resetProfForm()
		}
		return m, m.loadAll()

	case pxeGroupSavedMsg:
		m.addingGrp = false
		if msg.err != nil {
			m.notice = "error: " + msg.err.Error()
		} else {
			m.notice = "group saved"
			m.resetGrpForm()
		}
		return m, m.loadAll()

	case clusterStatusMsg:
		m.spawnChecking = false
		if msg.err != nil {
			m.spawnErr = "cluster status: " + msg.err.Error()
		} else {
			m.spawnClusterNodes = msg.nodes
		}
		return m, nil

	case pxeSpawnDoneMsg:
		m.spawning = false
		if msg.err != nil {
			m.spawnErr = msg.err.Error()
		} else {
			m.spawnGroupID = msg.groupID
			m.spawnStep = spawnStepLaunched
		}
		return m, m.loadAll()

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m PXEModel) capturesKeys() bool {
	if m.addingProf || m.addingGrp || m.confirmAction != "" {
		return true
	}
	// Every spawn-wizard step except the type step captures keys: tab away
	// mid-wizard would recreate the model and lose all entered state. Each
	// captured step has an esc path back to the type step (which does not
	// capture), so the wizard can always be exited.
	return m.tab == pxeTabSpawn &&
		(m.spawnStep == spawnStepProfile ||
			m.spawnStep == spawnStepHostInfo ||
			m.spawnStep == spawnStepNetwork ||
			(m.spawnStep == spawnStepCluster && m.spawnNodeType == "ha") ||
			m.spawnStep == spawnStepConfirm ||
			m.spawnStep == spawnStepLaunched)
}

func (m PXEModel) handleKey(msg tea.KeyMsg) (PXEModel, tea.Cmd) {
	key := msg.String()

	if m.confirmAction != "" {
		if confirmAnswer(key) {
			action, id := m.confirmAction, m.confirmID
			m.confirmAction, m.confirmID, m.confirmName = "", "", ""
			switch action {
			case "deleteProfile":
				return m, m.deleteProfileCmd(id)
			case "deleteGroup":
				return m, m.deleteGroupCmd(id)
			case "sync":
				m.loading = true
				m.notice = "syncing to Matchbox…"
				return m, m.syncToMatchbox(m.profiles, m.groups)
			}
			return m, nil
		}
		m.confirmAction, m.confirmID, m.confirmName = "", "", ""
		m.notice = "cancelled"
		return m, nil
	}

	if m.addingProf {
		return m.handleProfForm(key, msg)
	}
	if m.addingGrp {
		return m.handleGrpForm(key, msg)
	}

	// "q" quits at the top level, but must never fire while a text field is
	// focused (spawn wizard host/network/cluster steps) — "q" is valid input
	// there (e.g. hostnames). capturesKeys() already tracks that gating.
	if key == "q" && !m.capturesKeys() {
		return m, tea.Quit
	}

	// Tab/back navigation must not steal keys the wizard needs for text
	// input or its own step navigation (e.g. a MAC address containing 'b',
	// or esc stepping back within the spawn wizard).
	if !m.capturesKeys() {
		switch key {
		case "left", "h":
			if m.tab > 0 {
				m.tab--
				m.notice = ""
			}
			return m, nil
		case "right", "l":
			if m.tab < pxeTabCount-1 {
				m.tab++
				m.notice = ""
			}
			return m, nil
		case "b", "esc":
			return m, func() tea.Msg { return backMsg{} }
		}
	}

	switch m.tab {
	case pxeTabProfiles:
		return m.handleProfilesTab(key)
	case pxeTabGroups:
		return m.handleGroupsTab(key)
	case pxeTabBootLog:
		return m.handleBootLogTab(key)
	case pxeTabTemplates:
		return m.handleTemplatesTab(key)
	case pxeTabSpawn:
		return m.handleSpawnTab(key, msg)
	}
	return m, nil
}

func (m PXEModel) handleProfilesTab(key string) (PXEModel, tea.Cmd) {
	switch key {
	case "up", "k":
		if m.profCursor > 0 {
			m.profCursor--
		}
	case "down", "j":
		if m.profCursor < len(m.profiles)-1 {
			m.profCursor++
		}
	case "a":
		m.addingProf = true
		m.profFocus = 0
		m.profFields[0].Focus()
		return m, nil
	case "d":
		if m.profCursor < len(m.profiles) {
			p := m.profiles[m.profCursor]
			m.confirmAction = "deleteProfile"
			m.confirmID = p.ID
			m.confirmName = p.Name
		}
	case "S":
		// Sync all profiles + groups to Matchbox — confirmed first because
		// it rewrites the Matchbox state for the whole PXE setup.
		m.confirmAction = "sync"
		m.confirmName = fmt.Sprintf("%d profile(s), %d group(s)", len(m.profiles), len(m.groups))
	case "R":
		return m, m.loadAll()
	}
	return m, nil
}

func (m PXEModel) handleGroupsTab(key string) (PXEModel, tea.Cmd) {
	switch key {
	case "up", "k":
		if m.grpCursor > 0 {
			m.grpCursor--
		}
	case "down", "j":
		if m.grpCursor < len(m.groups)-1 {
			m.grpCursor++
		}
	case "a":
		m.addingGrp = true
		m.grpFocus = 0
		m.grpFields[0].Focus()
		return m, nil
	case "d":
		if m.grpCursor < len(m.groups) {
			g := m.groups[m.grpCursor]
			m.confirmAction = "deleteGroup"
			m.confirmID = g.ID
			m.confirmName = g.Name
		}
	case "R":
		return m, m.loadAll()
	}
	return m, nil
}

func (m PXEModel) handleBootLogTab(key string) (PXEModel, tea.Cmd) {
	switch key {
	case "up", "k":
		if m.bootCursor > 0 {
			m.bootCursor--
		}
	case "down", "j":
		if m.bootCursor < len(m.bootLog)-1 {
			m.bootCursor++
		}
	case "R":
		return m, m.loadAll()
	}
	return m, nil
}

func (m PXEModel) handleTemplatesTab(key string) (PXEModel, tea.Cmd) {
	switch key {
	case "up", "k":
		if m.tmplCursor > 0 {
			m.tmplCursor--
		}
	case "down", "j":
		if m.tmplCursor < len(api.PXETemplates)-1 {
			m.tmplCursor++
		}
	case "enter", "c":
		// Clone template into profiles
		tmpl := api.PXETemplates[m.tmplCursor]
		m.notice = "cloning " + tmpl.Name + "…"
		return m, m.cloneTemplateCmd(tmpl)
	}
	return m, nil
}

func (m PXEModel) handleProfForm(key string, msg tea.KeyMsg) (PXEModel, tea.Cmd) {
	switch key {
	case "esc":
		m.addingProf = false
		m.resetProfForm()
		return m, nil
	case "tab", "down":
		m.profFields[m.profFocus].Blur()
		m.profFocus = (m.profFocus + 1) % pxeProfFieldCount
		m.profFields[m.profFocus].Focus()
		return m, nil
	case "shift+tab", "up":
		m.profFields[m.profFocus].Blur()
		m.profFocus = (m.profFocus - 1 + pxeProfFieldCount) % pxeProfFieldCount
		m.profFields[m.profFocus].Focus()
		return m, nil
	case "enter":
		if m.profFocus < pxeProfFieldCount-1 {
			m.profFields[m.profFocus].Blur()
			m.profFocus++
			m.profFields[m.profFocus].Focus()
			return m, nil
		}
		id := strings.TrimSpace(m.profFields[pxeProfFieldID].Value())
		kernel := strings.TrimSpace(m.profFields[pxeProfFieldKernel].Value())
		if id == "" || kernel == "" {
			m.notice = "id and kernel URL are required"
			return m, nil
		}
		return m, m.saveProfileCmd()
	}
	var cmd tea.Cmd
	m.profFields[m.profFocus], cmd = m.profFields[m.profFocus].Update(msg)
	return m, cmd
}

func (m PXEModel) handleGrpForm(key string, msg tea.KeyMsg) (PXEModel, tea.Cmd) {
	switch key {
	case "esc":
		m.addingGrp = false
		m.resetGrpForm()
		return m, nil
	case "tab", "down":
		m.grpFields[m.grpFocus].Blur()
		m.grpFocus = (m.grpFocus + 1) % pxeGrpFieldCount
		m.grpFields[m.grpFocus].Focus()
		return m, nil
	case "shift+tab", "up":
		m.grpFields[m.grpFocus].Blur()
		m.grpFocus = (m.grpFocus - 1 + pxeGrpFieldCount) % pxeGrpFieldCount
		m.grpFields[m.grpFocus].Focus()
		return m, nil
	case "enter":
		if m.grpFocus < pxeGrpFieldCount-1 {
			m.grpFields[m.grpFocus].Blur()
			m.grpFocus++
			m.grpFields[m.grpFocus].Focus()
			return m, nil
		}
		id := strings.TrimSpace(m.grpFields[pxeGrpFieldID].Value())
		profileID := strings.TrimSpace(m.grpFields[pxeGrpFieldProfile].Value())
		if id == "" || profileID == "" {
			m.notice = "id and profile id are required"
			return m, nil
		}
		return m, m.saveGroupCmd()
	}
	var cmd tea.Cmd
	m.grpFields[m.grpFocus], cmd = m.grpFields[m.grpFocus].Update(msg)
	return m, cmd
}

func (m *PXEModel) resetProfForm() {
	for i := range m.profFields {
		m.profFields[i].SetValue("")
		m.profFields[i].Blur()
	}
	m.profFocus = 0
}

func (m *PXEModel) resetGrpForm() {
	for i := range m.grpFields {
		m.grpFields[i].SetValue("")
		m.grpFields[i].Blur()
	}
	m.grpFocus = 0
}

// ── View ──────────────────────────────────────────────────────────────────────

func (m PXEModel) View() string {
	var b strings.Builder

	// Matchbox status dot
	mbStatus := styleDim.Render("● Matchbox not configured")
	if m.matchboxChecked {
		if m.matchboxClient != nil {
			if m.matchboxOnline {
				mbStatus = styleRunning.Render("● Matchbox online")
			} else {
				mbStatus = styleStopped.Render("● Matchbox offline")
			}
		}
	}
	b.WriteString(mbStatus + "\n")

	// Tab bar
	b.WriteString(m.renderTabBar() + "\n\n")

	contentH := m.height - 7
	if contentH < 4 {
		contentH = 4
	}

	switch m.tab {
	case pxeTabProfiles:
		if m.addingProf {
			b.WriteString(m.viewProfForm())
		} else {
			b.WriteString(m.viewProfiles(contentH))
		}
	case pxeTabGroups:
		if m.addingGrp {
			b.WriteString(m.viewGrpForm())
		} else {
			b.WriteString(m.viewGroups(contentH))
		}
	case pxeTabBootLog:
		b.WriteString(m.viewBootLog(contentH))
	case pxeTabTemplates:
		b.WriteString(m.viewTemplates(contentH))
	case pxeTabSpawn:
		b.WriteString(m.viewSpawn(contentH))
	}

	if m.confirmAction != "" {
		var prompt string
		switch m.confirmAction {
		case "deleteProfile":
			prompt = fmt.Sprintf("Delete PXE profile %q?", m.confirmName)
		case "deleteGroup":
			prompt = fmt.Sprintf("Delete PXE group %q?", m.confirmName)
		case "sync":
			prompt = fmt.Sprintf("Sync all to Matchbox (%s)? This rewrites Matchbox state.", m.confirmName)
		}
		b.WriteString("\n" + styleError.Render("  "+prompt+" "+confirmLabel))
	} else if m.notice != "" {
		b.WriteString("\n" + styleDim.Render("  "+m.notice))
	}
	b.WriteString("\n" + styleDim.Render(m.helpStr()))
	return b.String()
}

func (m PXEModel) renderTabBar() string {
	return renderTabs(pxeTabLabels, int(m.tab))
}

func (m PXEModel) viewProfiles(height int) string {
	var b strings.Builder
	if len(m.profiles) == 0 {
		b.WriteString(styleDim.Render("  No PXE profiles yet. Press a to add one, or go to Templates to clone a preset.\n"))
		return b.String()
	}
	hdr := fmt.Sprintf("  %-24s %-32s %-10s  %s\n", "ID", "Name", "Template", "Kernel URL")
	b.WriteString(styleSubtle.Render(hdr))
	b.WriteString(styleDim.Render("  "+strings.Repeat("─", min(m.width-4, 100))) + "\n")
	for i, p := range m.profiles {
		if i >= height-2 {
			break
		}
		row := fmt.Sprintf("  %-24s %-32s %-10s  %s\n",
			truncate(p.ID, 24), truncate(p.Name, 32),
			truncate(p.Template, 10), truncate(p.KernelURL, 40))
		if i == m.profCursor {
			b.WriteString(styleSelected.Render(strings.TrimRight(row, "\n")) + "\n")
		} else {
			b.WriteString(row)
		}
	}
	return b.String()
}

func (m PXEModel) viewProfForm() string {
	labels := []string{"ID", "Name", "Desc", "Kernel URL", "Initrd URLs", "Kernel Args"}
	var b strings.Builder
	b.WriteString(styleSubtle.Render("  Add PXE profile\n"))
	b.WriteString(styleDim.Render("  ──────────────────────────────────────────\n"))
	for i, f := range m.profFields {
		lbl := fmt.Sprintf("  %-12s ", labels[i])
		if i == m.profFocus {
			b.WriteString(styleSelected.Render(lbl) + f.View() + "\n")
		} else {
			b.WriteString(styleDim.Render(lbl) + f.View() + "\n")
		}
	}
	b.WriteString(styleDim.Render("\n  enter advance · esc cancel\n"))
	return b.String()
}

func (m PXEModel) viewGroups(height int) string {
	var b strings.Builder
	if len(m.groups) == 0 {
		b.WriteString(styleDim.Render("  No boot groups yet. Press a to add one.\n"))
		return b.String()
	}
	hdr := fmt.Sprintf("  %-20s %-30s %-24s  %s\n", "ID", "Name", "Profile", "MAC")
	b.WriteString(styleSubtle.Render(hdr))
	b.WriteString(styleDim.Render("  "+strings.Repeat("─", min(m.width-4, 100))) + "\n")
	for i, g := range m.groups {
		if i >= height-2 {
			break
		}
		mac := g.MACAddress
		if mac == "" {
			mac = styleDim.Render("(any)")
		}
		row := fmt.Sprintf("  %-20s %-30s %-24s  %s\n",
			truncate(g.ID, 20), truncate(g.Name, 30), truncate(g.ProfileID, 24), mac)
		if i == m.grpCursor {
			b.WriteString(styleSelected.Render(strings.TrimRight(row, "\n")) + "\n")
		} else {
			b.WriteString(row)
		}
	}
	return b.String()
}

func (m PXEModel) viewGrpForm() string {
	labels := []string{"ID", "Name", "Profile ID", "MAC Address"}
	var b strings.Builder
	b.WriteString(styleSubtle.Render("  Add boot group\n"))
	b.WriteString(styleDim.Render("  ──────────────────────────────────────────\n"))
	for i, f := range m.grpFields {
		lbl := fmt.Sprintf("  %-12s ", labels[i])
		if i == m.grpFocus {
			b.WriteString(styleSelected.Render(lbl) + f.View() + "\n")
		} else {
			b.WriteString(styleDim.Render(lbl) + f.View() + "\n")
		}
	}
	b.WriteString(styleDim.Render("\n  enter advance · esc cancel\n"))
	return b.String()
}

func (m PXEModel) viewBootLog(height int) string {
	var b strings.Builder
	if len(m.bootLog) == 0 {
		b.WriteString(styleDim.Render("  No boot events recorded yet.\n"))
		return b.String()
	}
	hdr := fmt.Sprintf("  %-18s %-20s %-16s %-24s  %s\n", "When", "MAC", "IP", "Profile", "Hostname")
	b.WriteString(styleSubtle.Render(hdr))
	b.WriteString(styleDim.Render("  "+strings.Repeat("─", min(m.width-4, 100))) + "\n")
	for i, ev := range m.bootLog {
		if i >= height-2 {
			break
		}
		when := fmtAge(ev.BootedAt)
		row := fmt.Sprintf("  %-18s %-20s %-16s %-24s  %s\n",
			when, truncate(ev.MACAddress, 20), truncate(ev.IPAddress, 16),
			truncate(ev.ProfileID, 24), truncate(ev.Hostname, 20))
		if i == m.bootCursor {
			b.WriteString(styleSelected.Render(strings.TrimRight(row, "\n")) + "\n")
		} else {
			b.WriteString(row)
		}
	}
	return b.String()
}

func (m PXEModel) viewTemplates(height int) string {
	var b strings.Builder
	b.WriteString(styleDim.Render("  Built-in boot image templates — press enter/c to clone into Profiles\n\n"))
	hdr := fmt.Sprintf("  %-22s %-40s  %s\n", "Template", "Name", "Description")
	b.WriteString(styleSubtle.Render(hdr))
	b.WriteString(styleDim.Render("  "+strings.Repeat("─", min(m.width-4, 100))) + "\n")
	for i, t := range api.PXETemplates {
		if i >= height-3 {
			break
		}
		row := fmt.Sprintf("  %-22s %-40s  %s\n",
			truncate(t.Key, 22), truncate(t.Name, 40), truncate(t.Description, 40))
		if i == m.tmplCursor {
			b.WriteString(styleSelected.Render(strings.TrimRight(row, "\n")) + "\n")
		} else {
			b.WriteString(row)
		}
	}
	return b.String()
}

func (m PXEModel) helpStr() string {
	switch m.tab {
	case pxeTabProfiles:
		if m.addingProf {
			return "  tab/enter advance · esc cancel"
		}
		return "  ↑/↓ navigate · a add · d delete · S sync to Matchbox · R reload · ←/→ tab · b back · q quit"
	case pxeTabGroups:
		if m.addingGrp {
			return "  tab/enter advance · esc cancel"
		}
		return "  ↑/↓ navigate · a add · d delete · R reload · ←/→ tab · b back · q quit"
	case pxeTabBootLog:
		return "  ↑/↓ navigate · R reload · ←/→ tab · b back · q quit"
	case pxeTabTemplates:
		return "  ↑/↓ navigate · enter/c clone to profiles · ←/→ tab · b back · q quit"
	case pxeTabSpawn:
		switch m.spawnStep {
		case spawnStepType:
			return "  ←/→/space toggle type · enter next · ←/→ (outer) switch tab · b back · q quit"
		case spawnStepProfile:
			return "  ↑/↓ select profile · enter next · esc back · q quit"
		case spawnStepHostInfo, spawnStepNetwork, spawnStepCluster:
			return "  tab/enter advance field · esc cancel wizard"
		case spawnStepConfirm:
			return "  y spawn · esc go back · q quit"
		case spawnStepLaunched:
			return "  R reload boot log · esc reset wizard · b back · q quit"
		}
		return "  ←/→ tab · b back · q quit"
	}
	return "  ←/→ tab · b back · q quit"
}

// ── Helpers ───────────────────────────────────────────────────────────────────

func fmtAge(t time.Time) string {
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds ago", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return t.Format("2006-01-02")
	}
}
