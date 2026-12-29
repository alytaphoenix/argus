package ui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/bootstrap"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
	"github.com/alytaphoenix/argus/formula"
	"github.com/alytaphoenix/argus/recipe"
	"github.com/alytaphoenix/argus/stack"
	"github.com/alytaphoenix/argus/stackrun"
)

// openServiceNewMsg is emitted by the Services screen when the user asks for
// the new-service wizard; app.go opens the screen in response.
type openServiceNewMsg struct{}

// serviceCreatedMsg is emitted when the wizard finishes successfully, so
// app.go can return to the Services screen and reload the registry.
type serviceCreatedMsg struct{}

// svcReloadMsg asks the Services screen to reload its lists.
type svcReloadMsg struct{}

type newSvcMinionsMsg struct {
	minions []string
	err     error
}

type newSvcNodesMsg struct {
	nodes []string
	err   error
}

type newSvcLogMsg struct{ line string }

type newSvcDoneMsg struct{ err error }

type newSvcEditorDoneMsg struct{ err error }

// newSvcIndexMsg carries one server's recipe index (or its fetch error).
type newSvcIndexMsg struct {
	server string
	index  *recipe.Index
	err    error
}

// newSvcRecipeMsg carries a fetched recipe definition (or its fetch error).
type newSvcRecipeMsg struct {
	server string
	entry  recipe.Entry
	def    *stack.Definition
	err    error
}

// newSvcStep is one screen of the wizard.
type newSvcStep int

const (
	newSvcStepApp newSvcStep = iota
	newSvcStepGeneric
	newSvcStepTarget
	newSvcStepProvision
	newSvcStepOptions
	newSvcStepReview
	newSvcStepApply
	newSvcStepDone
)

// Generic-form fields.
const (
	nwGenFieldName = iota
	nwGenFieldImage
	nwGenFieldPort
	nwGenFieldHealth
	nwGenFieldCount
)

// Options-form fields.
const (
	nwOptFieldName = iota
	nwOptFieldInstallRoot
	nwOptFieldMediaRoot
	nwOptFieldPUID
	nwOptFieldPGID
	nwOptFieldTimezone
	nwOptFieldCount
)

// Provision-form fields.
const (
	nwProvFieldNode = iota
	nwProvFieldName
	nwProvFieldVMID
	nwProvFieldCores
	nwProvFieldMemory
	nwProvFieldDisk
	nwProvFieldStorage
	nwProvFieldBridge
	nwProvFieldCIUser
	nwProvFieldIPConfig
	nwProvFieldNameserver
	nwProvFieldSearchDomain
	nwProvFieldCloudImage
	nwProvFieldTemplate
	nwProvFieldSSHPublicKey
	nwProvFieldCount
)

// ServiceNewModel is the "new service" wizard: pick an app (or a generic
// image), pick where it runs (an existing Salt minion or a new VM), review
// the generated stack, then save and apply it. The generated TOML is written
// to the stacks directory either way, so everything the wizard decided can be
// changed later with an editor or `argus stack`.
type ServiceNewModel struct {
	width, height int
	step          newSvcStep

	cfg         config.Config
	database    *db.DB
	client      *api.Client
	salt        *api.SaltClient
	sshPassword string

	spinner spinner.Model

	// App picker.
	catalog   []stack.App
	appCursor int
	appFilter textinput.Model

	// Recipe servers (shareable stacks from configured [[recipes.servers]]
	// plus the local [recipes] dir, which is scanned like a server).
	recipeClient  *recipe.Client
	recipeServers []recipe.Server
	recipeIndexes map[string]*recipe.Index
	recipeLoading bool
	loadingRecipe bool
	recipeMode    bool   // the wizard is installing a fetched recipe, not generating one
	recipeSource  string // server name a loaded recipe came from ("" for generated stacks)
	repoDir       string // local recipe repository directory ([recipes] dir), "" when unset

	// Generic form.
	genFields [nwGenFieldCount]textinput.Model
	genFocus  int

	// Target picker.
	minions       []string
	minionsLoaded bool
	nodes         []string
	targetCursor  int

	// Provision form.
	provFields [nwProvFieldCount]textinput.Model
	provFocus  int

	// Options form.
	optFields [nwOptFieldCount]textinput.Model
	optFocus  int

	// Chosen values.
	appID     string // "" = generic
	appNotes  string
	target    string
	provision *stack.Provision

	// Review.
	def           stack.Definition
	tomlText      string
	reviewScroll  int
	savedPath     string
	repoPublished string // set when saveStack also published to the repo dir

	// Overwrite confirmation: the pending action ("apply", "save", "edit").
	confirmAction string

	// Apply.
	applying bool
	logCh    chan tea.Msg
	logLines []string

	done       bool
	err        error
	notice     string
	registered int
}

// NewServiceNewModel constructs the wizard. The Services screen opens it via
// openServiceNewMsg; app.go owns construction so the model gets the same
// clients the other screens use.
func NewServiceNewModel(client *api.Client, salt *api.SaltClient, database *db.DB, cfg config.Config, sshPassword string) ServiceNewModel {
	m := ServiceNewModel{
		step:        newSvcStepApp,
		cfg:         cfg,
		database:    database,
		client:      client,
		salt:        salt,
		sshPassword: sshPassword,
		spinner:     newSpinner(),
		catalog:     stack.Catalog(),
	}
	m.appFilter = textinput.New()
	m.appFilter.Placeholder = "filter apps…"
	m.appFilter.CharLimit = 64
	m.appFilter.Focus()

	genPlaceholders := []string{"name", "image (e.g. lscr.io/linuxserver/sonarr:latest)", "port", "health path (optional)"}
	for i := range m.genFields {
		ti := textinput.New()
		ti.Placeholder = genPlaceholders[i]
		ti.CharLimit = 200
		m.genFields[i] = ti
	}

	optPlaceholders := []string{"stack name", "install root", "media root (optional, mounted at /data)", "PUID", "PGID", "timezone"}
	for i := range m.optFields {
		ti := textinput.New()
		ti.Placeholder = optPlaceholders[i]
		ti.CharLimit = 200
		m.optFields[i] = ti
	}

	provPlaceholders := []string{
		"Proxmox node", "VM / minion name", "VMID (blank = auto)", "cores", "memory MB", "disk GB",
		"storage", "bridge", "cloud-init user", "ipconfig (e.g. ip=dhcp)", "nameserver", "search domain",
		"cloud image (e.g. local:iso/noble-server-cloudimg-amd64.img)", "template VMID (alternative to cloud image)",
		"SSH public key",
	}
	for i := range m.provFields {
		ti := textinput.New()
		ti.Placeholder = provPlaceholders[i]
		ti.CharLimit = 300
		m.provFields[i] = ti
	}

	if salt == nil {
		m.minionsLoaded = true
	}
	m.recipeClient = recipe.NewClient()
	m.recipeIndexes = map[string]*recipe.Index{}
	// Config errors surface when the user tries to browse; a broken server
	// entry must not prevent the wizard from opening at all.
	if servers, err := recipe.ServersFromConfig(cfg.Recipes.Servers); err == nil {
		m.recipeServers = servers
	} else {
		m.notice = "recipe servers: " + err.Error()
	}
	if dir := recipe.ExpandHome(cfg.Recipes.Dir); dir != "" {
		m.repoDir = dir
	}
	return m
}

// repoServerName is the pseudo-server name under which the local
// [recipes] dir is indexed in recipeIndexes and shown in the picker.
const repoServerName = "local repo"

// sources returns every recipe source: the configured HTTP(S) servers plus
// the local recipe repo directory when [recipes] dir is set. The dir appears
// as a file:// server so the picker and fetch paths treat it uniformly.
func (m ServiceNewModel) sources() []recipe.Server {
	out := append([]recipe.Server{}, m.recipeServers...)
	if m.repoDir != "" {
		out = append(out, recipe.Server{Name: repoServerName, URL: "file://" + m.repoDir})
	}
	return out
}

func (m ServiceNewModel) Init() tea.Cmd {
	cmds := []tea.Cmd{m.spinner.Tick, textinput.Blink}
	if m.salt != nil {
		cmds = append(cmds, m.loadMinions())
	}
	if m.client != nil {
		cmds = append(cmds, m.loadNodes())
	}
	if len(m.sources()) > 0 {
		m.recipeLoading = true
		cmds = append(cmds, m.loadRecipeIndexes())
	}
	return tea.Batch(cmds...)
}

// loadRecipeIndexes fetches every configured server's index concurrently and
// scans the local recipe dir, returning all results as one batch message.
func (m ServiceNewModel) loadRecipeIndexes() tea.Cmd {
	servers := m.sources()
	client := m.recipeClient
	repoDir := m.repoDir
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		results := make(chan newSvcIndexMsg, len(servers))
		for _, s := range servers {
			go func(s recipe.Server) {
				if strings.HasPrefix(s.URL, "file://") {
					// Local repo dir: scan fresh from disk so stale or
					// missing index.json never hides recipes.
					idx, err := recipe.ScanDir(repoDir)
					results <- newSvcIndexMsg{server: s.Name, index: idx, err: err}
					return
				}
				idx, err := client.FetchIndex(ctx, s)
				results <- newSvcIndexMsg{server: s.Name, index: idx, err: err}
			}(s)
		}
		batch := make(newSvcIndexBatchMsg, 0, len(servers))
		for range servers {
			batch = append(batch, <-results)
		}
		return batch
	}
}

// newSvcIndexBatchMsg carries all index fetch results from one refresh.
type newSvcIndexBatchMsg []newSvcIndexMsg

func (m ServiceNewModel) loadMinions() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		keys, err := m.salt.ListKeys(ctx)
		if err != nil {
			return newSvcMinionsMsg{err: err}
		}
		return newSvcMinionsMsg{minions: keys.Accepted}
	}
}

func (m ServiceNewModel) loadNodes() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		nodes, err := m.client.Nodes(ctx)
		if err != nil {
			return newSvcNodesMsg{err: err}
		}
		names := make([]string, 0, len(nodes))
		for _, n := range nodes {
			names = append(names, n.Name)
		}
		return newSvcNodesMsg{nodes: names}
	}
}

// ── Update ───────────────────────────────────────────────────────────────────

func (m ServiceNewModel) Update(msg tea.Msg) (ServiceNewModel, tea.Cmd) {
	switch msg := msg.(type) {
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case newSvcMinionsMsg:
		m.minionsLoaded = true
		if msg.err != nil {
			m.notice = "could not list Salt minions: " + msg.err.Error()
			return m, nil
		}
		m.minions = msg.minions
		return m, nil

	case newSvcNodesMsg:
		if msg.err == nil {
			m.nodes = msg.nodes
			// Prefill the provision node field if the user already opened the
			// form before the node list arrived.
			if m.step == newSvcStepProvision && strings.TrimSpace(m.provFields[nwProvFieldNode].Value()) == "" && len(m.nodes) > 0 {
				m.provFields[nwProvFieldNode].SetValue(m.nodes[0])
			}
		}
		return m, nil

	case newSvcIndexBatchMsg:
		m.recipeLoading = false
		var failed []string
		for _, result := range msg {
			if result.err != nil {
				failed = append(failed, result.server+": "+result.err.Error())
				continue
			}
			m.recipeIndexes[result.server] = result.index
		}
		if len(failed) > 0 {
			m.notice = "recipe index fetch failed — " + strings.Join(failed, "; ")
		}
		return m, nil

	case newSvcRecipeMsg:
		m.loadingRecipe = false
		if msg.err != nil {
			m.err = msg.err
			return m, nil
		}
		// Recipe mode: the fetched definition becomes the stack under
		// construction; the user only picks a target before reviewing.
		m.err = nil
		m.recipeMode = true
		m.recipeSource = msg.server
		m.def = *msg.def
		m.appNotes = msg.entry.Notes
		if m.appNotes == "" {
			m.appNotes = msg.entry.Description
		}
		m.tomlText, _ = stack.Encode(m.def)
		m.target = m.def.Target
		m.step = newSvcStepTarget
		m.targetCursor = 0
		m.notice = "recipe " + msg.entry.Name + " from " + msg.server
		return m, nil

	case newSvcLogMsg:
		m.logLines = append(m.logLines, msg.line)
		return m, waitNewSvcMsg(m.logCh)

	case newSvcDoneMsg:
		m.applying = false
		m.done = true
		m.err = msg.err
		if msg.err == nil {
			for _, svc := range m.def.Services {
				if svc.Port != 0 {
					m.registered++
				}
			}
		}
		return m, nil

	case newSvcEditorDoneMsg:
		if msg.err != nil {
			m.err = fmt.Errorf("editor: %w", msg.err)
			return m, nil
		}
		def, err := stack.LoadFile(m.savedPath)
		if err != nil {
			m.err = fmt.Errorf("edited file does not validate: %w", err)
			return m, nil
		}
		m.def = def
		m.tomlText, _ = stack.Encode(def)
		m.err = nil
		m.notice = "reloaded " + m.savedPath
		return m, nil

	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	}

	keyMsg, ok := msg.(tea.KeyMsg)
	if !ok {
		return m, nil
	}
	key := keyMsg.String()

	// Overwrite confirmation owns the keyboard while pending.
	if m.confirmAction != "" {
		action := m.confirmAction
		m.confirmAction = ""
		if !confirmAnswer(key) {
			m.notice = "cancelled"
			return m, nil
		}
		switch action {
		case "apply":
			return m.beginApply()
		case "save":
			return m.saveOnly()
		case "edit":
			return m.openEditor()
		}
		return m, nil
	}

	switch m.step {
	case newSvcStepApp:
		return m.handleAppStep(key, keyMsg)
	case newSvcStepGeneric:
		return m.handleGenericStep(key, keyMsg)
	case newSvcStepTarget:
		return m.handleTargetStep(key)
	case newSvcStepProvision:
		return m.handleProvisionStep(key, keyMsg)
	case newSvcStepOptions:
		return m.handleOptionsStep(key, keyMsg)
	case newSvcStepReview:
		return m.handleReviewStep(key)
	case newSvcStepApply:
		// Keys are ignored while apply runs; esc does not abandon a live apply.
		return m, nil
	case newSvcStepDone:
		if m.err != nil {
			// Failure: esc/enter goes back to review to fix and retry.
			if key == "esc" || key == "enter" || key == "b" {
				m.step = newSvcStepReview
				m.done = false
				m.err = nil
				m.logLines = nil
			}
			return m, nil
		}
		if key == "esc" || key == "enter" || key == "b" {
			return m, func() tea.Msg { return serviceCreatedMsg{} }
		}
		return m, nil
	}
	return m, nil
}

// ── Step: app picker ─────────────────────────────────────────────────────────

// newSvcRowKind identifies what one picker row selects.
type newSvcRowKind int

const (
	newSvcRowCatalog newSvcRowKind = iota
	newSvcRowRecipe
	newSvcRowGeneric
)

// newSvcRow is one selectable entry in the app picker: a built-in catalog
// app, a recipe from a configured server, or the generic container entry.
type newSvcRow struct {
	kind   newSvcRowKind
	app    stack.App
	entry  recipe.Entry
	server string
}

// rows returns the picker list: filtered catalog apps, then filtered recipe
// entries grouped by server, then the generic entry (always last).
func (m ServiceNewModel) rows() []newSvcRow {
	filter := strings.ToLower(strings.TrimSpace(m.appFilter.Value()))
	matches := func(name, description string, tags []string) bool {
		if filter == "" {
			return true
		}
		if strings.Contains(strings.ToLower(name), filter) || strings.Contains(strings.ToLower(description), filter) {
			return true
		}
		for _, tag := range tags {
			if strings.Contains(strings.ToLower(tag), filter) {
				return true
			}
		}
		return false
	}
	var out []newSvcRow
	for _, app := range m.catalog {
		if matches(app.Name+" "+app.ID, app.Description, nil) {
			out = append(out, newSvcRow{kind: newSvcRowCatalog, app: app})
		}
	}
	// Recipes grouped by server, in configured server order (the local repo
	// dir comes last).
	for _, server := range m.sources() {
		idx := m.recipeIndexes[server.Name]
		if idx == nil {
			continue
		}
		for _, entry := range idx.Recipes {
			if matches(entry.Name, entry.Description, entry.Tags) {
				out = append(out, newSvcRow{kind: newSvcRowRecipe, entry: entry, server: server.Name})
			}
		}
	}
	out = append(out, newSvcRow{kind: newSvcRowGeneric})
	return out
}

func (m ServiceNewModel) handleAppStep(key string, msg tea.KeyMsg) (ServiceNewModel, tea.Cmd) {
	rows := m.rows()

	switch key {
	case "esc":
		return m, func() tea.Msg { return backMsg{} }
	case "up", "k":
		if m.appCursor > 0 {
			m.appCursor--
		}
		return m, nil
	case "down", "j":
		if m.appCursor < len(rows)-1 {
			m.appCursor++
		}
		return m, nil
	case "enter":
		if m.appCursor >= len(rows) {
			m.appCursor = 0
			return m, nil
		}
		row := rows[m.appCursor]
		switch row.kind {
		case newSvcRowGeneric:
			m.appID = ""
			m.appNotes = ""
			m.recipeMode = false
			m.step = newSvcStepGeneric
			m.genFocus = 0
			m.genFields[0].Focus()
			return m, textinput.Blink
		case newSvcRowCatalog:
			m.appID = row.app.ID
			m.appNotes = row.app.Notes
			m.recipeMode = false
			m.prefillOptions(row.app.ID)
			m.step = newSvcStepTarget
			m.targetCursor = 0
			return m, nil
		case newSvcRowRecipe:
			// Fetch the recipe file, then continue in recipe mode.
			m.loadingRecipe = true
			m.err = nil
			m.notice = "fetching recipe " + row.entry.Name + " from " + row.server + "…"
			return m, m.fetchRecipeCmd(row.server, row.entry)
		}
		return m, nil
	}

	// Everything else types into the filter.
	var cmd tea.Cmd
	m.appFilter, cmd = m.appFilter.Update(msg)
	if m.appCursor >= len(m.rows()) {
		m.appCursor = 0
	}
	return m, cmd
}

// fetchRecipeCmd downloads one recipe file from its server (HTTP) or reads it
// from the local recipe repo dir (file://).
func (m ServiceNewModel) fetchRecipeCmd(serverName string, entry recipe.Entry) tea.Cmd {
	client := m.recipeClient
	repoDir := m.repoDir
	var server recipe.Server
	for _, s := range m.sources() {
		if s.Name == serverName {
			server = s
			break
		}
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var def stack.Definition
		var err error
		if strings.HasPrefix(server.URL, "file://") {
			def, err = recipe.FetchDirRecipe(repoDir, entry)
		} else {
			def, err = client.FetchRecipe(ctx, server, entry)
		}
		if err != nil {
			return newSvcRecipeMsg{server: serverName, entry: entry, err: err}
		}
		return newSvcRecipeMsg{server: serverName, entry: entry, def: &def}
	}
}

// prefillOptions sets the options form to the defaults for a stack name.
func (m *ServiceNewModel) prefillOptions(name string) {
	m.optFields[nwOptFieldName].SetValue(name)
	m.optFields[nwOptFieldInstallRoot].SetValue("/opt/argus/" + name)
	m.optFields[nwOptFieldMediaRoot].SetValue("")
	m.optFields[nwOptFieldPUID].SetValue("1000")
	m.optFields[nwOptFieldPGID].SetValue("1000")
	m.optFields[nwOptFieldTimezone].SetValue("Etc/UTC")
}

// ── Step: generic form ───────────────────────────────────────────────────────

func (m ServiceNewModel) handleGenericStep(key string, msg tea.KeyMsg) (ServiceNewModel, tea.Cmd) {
	switch key {
	case "esc":
		m.step = newSvcStepApp
		m.genFields[m.genFocus].Blur()
		m.appFilter.Focus()
		return m, nil
	case "tab", "down", "enter":
		if key == "enter" && m.genFocus == nwGenFieldCount-1 {
			return m.submitGeneric()
		}
		m.genFields[m.genFocus].Blur()
		m.genFocus = (m.genFocus + 1) % nwGenFieldCount
		m.genFields[m.genFocus].Focus()
		return m, nil
	case "shift+tab", "up":
		m.genFields[m.genFocus].Blur()
		m.genFocus = (m.genFocus - 1 + nwGenFieldCount) % nwGenFieldCount
		m.genFields[m.genFocus].Focus()
		return m, nil
	}
	var cmd tea.Cmd
	m.genFields[m.genFocus], cmd = m.genFields[m.genFocus].Update(msg)
	return m, cmd
}

func (m ServiceNewModel) submitGeneric() (ServiceNewModel, tea.Cmd) {
	name := strings.TrimSpace(m.genFields[nwGenFieldName].Value())
	image := strings.TrimSpace(m.genFields[nwGenFieldImage].Value())
	if name == "" || image == "" {
		m.err = fmt.Errorf("name and image are required")
		return m, nil
	}
	m.err = nil
	m.appID = ""
	m.appNotes = ""
	m.recipeMode = false
	m.prefillOptions(name)
	m.step = newSvcStepTarget
	m.targetCursor = 0
	m.genFields[m.genFocus].Blur()
	return m, nil
}

// ── Step: target picker ──────────────────────────────────────────────────────

// targetEntries is the picker list: a "new VM" entry first, then every
// accepted Salt minion.
func (m ServiceNewModel) targetEntries() []string {
	entries := []string{"+ New VM (provision it, then install the service)"}
	entries = append(entries, m.minions...)
	return entries
}

func (m ServiceNewModel) handleTargetStep(key string) (ServiceNewModel, tea.Cmd) {
	entries := m.targetEntries()
	switch key {
	case "esc":
		// Recipe mode returns to the picker; generated flows walk back
		// through their own steps.
		if m.recipeMode || m.appID != "" {
			m.step = newSvcStepApp
			m.appFilter.Focus()
			return m, nil
		}
		m.step = newSvcStepGeneric
		m.genFields[m.genFocus].Focus()
		return m, textinput.Blink
	case "up", "k":
		if m.targetCursor > 0 {
			m.targetCursor--
		}
		return m, nil
	case "down", "j":
		if m.targetCursor < len(entries)-1 {
			m.targetCursor++
		}
		return m, nil
	case "enter":
		if m.targetCursor == 0 {
			m.openProvisionForm()
			return m, textinput.Blink
		}
		m.target = entries[m.targetCursor]
		m.provision = nil
		if m.recipeMode {
			// A recipe targets the chosen minion directly; any provision
			// block it shipped with is dropped in favour of the existing host.
			m.def.Target = m.target
			m.def.Provision = nil
			m.tomlText, _ = stack.Encode(m.def)
			m.step = newSvcStepReview
			m.reviewScroll = 0
			return m, nil
		}
		m.step = newSvcStepOptions
		m.optFocus = 0
		m.optFields[0].Focus()
		return m, textinput.Blink
	}
	return m, nil
}

// openProvisionForm switches to the provision step and prefills it from
// config defaults.
func (m *ServiceNewModel) openProvisionForm() {
	d := m.cfg.Defaults
	name := m.optFields[nwOptFieldName].Value()
	if m.recipeMode {
		name = m.def.Name
	}
	if strings.TrimSpace(name) == "" {
		name = m.appID
	}
	m.provFields[nwProvFieldNode].SetValue(firstOr(m.nodes, ""))
	m.provFields[nwProvFieldName].SetValue(name)
	m.provFields[nwProvFieldVMID].SetValue("")
	m.provFields[nwProvFieldCores].SetValue(strconv.Itoa(d.CPUCores))
	m.provFields[nwProvFieldMemory].SetValue(strconv.Itoa(d.MemoryMB))
	m.provFields[nwProvFieldDisk].SetValue(strconv.Itoa(d.DiskGB))
	m.provFields[nwProvFieldStorage].SetValue(d.Storage)
	bridge := d.Bridge
	if bridge == "" {
		bridge = "vmbr0"
	}
	m.provFields[nwProvFieldBridge].SetValue(bridge)
	ciUser := d.CIUser
	if ciUser == "" {
		ciUser = "ubuntu"
	}
	m.provFields[nwProvFieldCIUser].SetValue(ciUser)
	ipconfig := d.CIIPConfig
	if ipconfig == "" {
		ipconfig = "ip=dhcp"
	}
	m.provFields[nwProvFieldIPConfig].SetValue(ipconfig)
	m.provFields[nwProvFieldNameserver].SetValue(d.Nameserver)
	m.provFields[nwProvFieldSearchDomain].SetValue(d.SearchDomain)
	m.provFields[nwProvFieldCloudImage].SetValue("")
	m.provFields[nwProvFieldTemplate].SetValue("")
	m.provFields[nwProvFieldSSHPublicKey].SetValue(d.CISSHKey)
	m.step = newSvcStepProvision
	m.provFocus = 0
	m.provFields[0].Focus()
}

func firstOr(list []string, fallback string) string {
	if len(list) > 0 {
		return list[0]
	}
	return fallback
}

// ── Step: provision form ─────────────────────────────────────────────────────

func (m ServiceNewModel) handleProvisionStep(key string, msg tea.KeyMsg) (ServiceNewModel, tea.Cmd) {
	switch key {
	case "esc":
		m.provFields[m.provFocus].Blur()
		m.step = newSvcStepTarget
		return m, nil
	case "tab", "down", "enter":
		if key == "enter" && m.provFocus == nwProvFieldCount-1 {
			return m.submitProvision()
		}
		m.provFields[m.provFocus].Blur()
		m.provFocus = (m.provFocus + 1) % nwProvFieldCount
		m.provFields[m.provFocus].Focus()
		return m, nil
	case "shift+tab", "up":
		m.provFields[m.provFocus].Blur()
		m.provFocus = (m.provFocus - 1 + nwProvFieldCount) % nwProvFieldCount
		m.provFields[m.provFocus].Focus()
		return m, nil
	}
	var cmd tea.Cmd
	m.provFields[m.provFocus], cmd = m.provFields[m.provFocus].Update(msg)
	return m, cmd
}

func (m ServiceNewModel) submitProvision() (ServiceNewModel, tea.Cmd) {
	intField := func(i int) int {
		v, _ := strconv.Atoi(strings.TrimSpace(m.provFields[i].Value()))
		return v
	}
	p := &stack.Provision{
		Node:          strings.TrimSpace(m.provFields[nwProvFieldNode].Value()),
		Name:          strings.TrimSpace(m.provFields[nwProvFieldName].Value()),
		VMID:          intField(nwProvFieldVMID),
		Cores:         intField(nwProvFieldCores),
		MemoryMB:      intField(nwProvFieldMemory),
		DiskGB:        intField(nwProvFieldDisk),
		Storage:       strings.TrimSpace(m.provFields[nwProvFieldStorage].Value()),
		Bridge:        strings.TrimSpace(m.provFields[nwProvFieldBridge].Value()),
		CIUser:        strings.TrimSpace(m.provFields[nwProvFieldCIUser].Value()),
		IPConfig:      strings.TrimSpace(m.provFields[nwProvFieldIPConfig].Value()),
		Nameserver:    strings.TrimSpace(m.provFields[nwProvFieldNameserver].Value()),
		SearchDomain:  strings.TrimSpace(m.provFields[nwProvFieldSearchDomain].Value()),
		CloudImage:    strings.TrimSpace(m.provFields[nwProvFieldCloudImage].Value()),
		Template:      intField(nwProvFieldTemplate),
		SSHPublicKey:  strings.TrimSpace(m.provFields[nwProvFieldSSHPublicKey].Value()),
		SSHPrivateKey: strings.TrimSpace(m.cfg.Globals.SSHKey),
	}
	if p.Name == "" {
		m.err = fmt.Errorf("VM / minion name is required")
		return m, nil
	}
	// The new VM becomes the stack's target minion.
	m.target = p.Name
	m.provision = p
	m.provFields[m.provFocus].Blur()
	m.err = nil
	if m.recipeMode {
		// Attach the fresh provision block to the recipe definition and
		// go straight to review.
		m.def.Target = p.Name
		m.def.Provision = p
		m.def.Node = p.Node
		m.def.VMID = p.VMID
		m.tomlText, _ = stack.Encode(m.def)
		m.step = newSvcStepReview
		m.reviewScroll = 0
		return m, nil
	}
	m.step = newSvcStepOptions
	m.optFocus = 0
	m.optFields[0].Focus()
	return m, textinput.Blink
}

// ── Step: options form ───────────────────────────────────────────────────────

func (m ServiceNewModel) handleOptionsStep(key string, msg tea.KeyMsg) (ServiceNewModel, tea.Cmd) {
	switch key {
	case "esc":
		m.optFields[m.optFocus].Blur()
		if m.provision != nil {
			m.step = newSvcStepProvision
			m.provFields[m.provFocus].Focus()
			return m, textinput.Blink
		}
		m.step = newSvcStepTarget
		return m, nil
	case "tab", "down", "enter":
		if key == "enter" && m.optFocus == nwOptFieldCount-1 {
			return m.submitOptions()
		}
		m.optFields[m.optFocus].Blur()
		m.optFocus = (m.optFocus + 1) % nwOptFieldCount
		m.optFields[m.optFocus].Focus()
		return m, nil
	case "shift+tab", "up":
		m.optFields[m.optFocus].Blur()
		m.optFocus = (m.optFocus - 1 + nwOptFieldCount) % nwOptFieldCount
		m.optFields[m.optFocus].Focus()
		return m, nil
	}
	var cmd tea.Cmd
	m.optFields[m.optFocus], cmd = m.optFields[m.optFocus].Update(msg)
	return m, cmd
}

// buildSpec assembles the generator input from everything the wizard collected.
func (m ServiceNewModel) buildSpec() stack.Spec {
	intField := func(fields []textinput.Model, i int) int {
		v, _ := strconv.Atoi(strings.TrimSpace(fields[i].Value()))
		return v
	}
	spec := stack.Spec{
		AppID:       m.appID,
		Name:        strings.TrimSpace(m.optFields[nwOptFieldName].Value()),
		Target:      m.target,
		InstallRoot: strings.TrimSpace(m.optFields[nwOptFieldInstallRoot].Value()),
		MediaRoot:   strings.TrimSpace(m.optFields[nwOptFieldMediaRoot].Value()),
		PUID:        intField(m.optFields[:], nwOptFieldPUID),
		PGID:        intField(m.optFields[:], nwOptFieldPGID),
		Timezone:    strings.TrimSpace(m.optFields[nwOptFieldTimezone].Value()),
		Provision:   m.provision,
	}
	if m.provision != nil {
		spec.Node = m.provision.Node
		spec.VMID = m.provision.VMID
	}
	if m.appID == "" {
		spec.Image = strings.TrimSpace(m.genFields[nwGenFieldImage].Value())
		spec.Port = intField(m.genFields[:], nwGenFieldPort)
		spec.HealthPath = strings.TrimSpace(m.genFields[nwGenFieldHealth].Value())
	}
	return spec
}

func (m ServiceNewModel) submitOptions() (ServiceNewModel, tea.Cmd) {
	def, err := stack.Generate(m.buildSpec())
	if err != nil {
		m.err = err
		return m, nil
	}
	m.err = nil
	m.def = def
	m.tomlText, err = stack.Encode(def)
	if err != nil {
		m.err = err
		return m, nil
	}
	m.optFields[m.optFocus].Blur()
	m.step = newSvcStepReview
	m.reviewScroll = 0
	return m, nil
}

// ── Step: review ─────────────────────────────────────────────────────────────

// maxReviewLines is how many TOML lines the review step can show at once.
func (m ServiceNewModel) maxReviewLines() int {
	maxLines := m.height - 14
	if maxLines < 5 {
		maxLines = 5
	}
	return maxLines
}

func (m ServiceNewModel) handleReviewStep(key string) (ServiceNewModel, tea.Cmd) {
	lines := strings.Count(m.tomlText, "\n") + 1
	maxScroll := lines - m.maxReviewLines()
	if maxScroll < 0 {
		maxScroll = 0
	}
	switch key {
	case "esc", "b":
		if m.recipeMode {
			m.step = newSvcStepTarget
			return m, nil
		}
		m.step = newSvcStepOptions
		m.optFields[m.optFocus].Focus()
		return m, textinput.Blink
	case "up", "k":
		if m.reviewScroll > 0 {
			m.reviewScroll--
		}
		return m, nil
	case "down", "j":
		if m.reviewScroll < maxScroll {
			m.reviewScroll++
		}
		return m, nil
	case "enter":
		return m.requestSave("apply")
	case "s":
		return m.requestSave("save")
	case "e":
		return m.requestSave("edit")
	}
	return m, nil
}

// requestSave checks for existing stack files (local stacks dir and the
// recipe repo dir) before running a save action.
func (m ServiceNewModel) requestSave(action string) (ServiceNewModel, tea.Cmd) {
	exists := false
	if _, err := os.Stat(filepath.Join(stack.DefaultDir(), m.def.Name+".toml")); err == nil {
		exists = true
	}
	if m.repoDir != "" && !(m.recipeMode && m.recipeSource == repoServerName) {
		if _, err := os.Stat(filepath.Join(m.repoDir, m.def.Name+".toml")); err == nil {
			exists = true
		}
	}
	if exists {
		m.confirmAction = action
		m.notice = ""
		return m, nil
	}
	switch action {
	case "apply":
		return m.beginApply()
	case "save":
		return m.saveOnly()
	case "edit":
		return m.openEditor()
	}
	return m, nil
}

// saveStack writes the generated definition to the stacks directory and, when
// a local recipe repo dir is configured, publishes it there too (rebuilding
// the dir's index.json) so created services are shared automatically. A recipe
// that came from the repo dir itself is not re-published. A repo publish
// failure is reported as a notice but never blocks the local save.
func (m *ServiceNewModel) saveStack() error {
	m.notice = ""
	m.repoPublished = ""
	dir := stack.DefaultDir()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := stack.Encode(m.def)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, m.def.Name+".toml")
	if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
		return err
	}
	m.savedPath = path

	if m.repoDir != "" && !(m.recipeMode && m.recipeSource == repoServerName) {
		if err := recipe.Publish(m.repoDir, m.def); err != nil {
			m.notice = "saved locally, but publishing to " + m.repoDir + " failed: " + err.Error()
		} else {
			m.repoPublished = filepath.Join(m.repoDir, m.def.Name+".toml")
		}
	}
	return nil
}

func (m ServiceNewModel) saveOnly() (ServiceNewModel, tea.Cmd) {
	if err := m.saveStack(); err != nil {
		m.err = fmt.Errorf("save: %w", err)
		return m, nil
	}
	m.err = nil
	if m.notice == "" {
		m.notice = "saved " + m.savedPath
		if m.repoPublished != "" {
			m.notice += " · published to " + m.repoPublished
		}
	}
	return m, nil
}

func (m ServiceNewModel) openEditor() (ServiceNewModel, tea.Cmd) {
	if err := m.saveStack(); err != nil {
		m.err = fmt.Errorf("save: %w", err)
		return m, nil
	}
	editor := strings.TrimSpace(os.Getenv("EDITOR"))
	if editor == "" {
		editor = strings.TrimSpace(os.Getenv("VISUAL"))
	}
	if editor == "" {
		editor = "vi"
	}
	args := append(strings.Fields(editor), m.savedPath)
	cmd := exec.Command(args[0], args[1:]...)
	return m, tea.ExecProcess(cmd, func(err error) tea.Msg {
		return newSvcEditorDoneMsg{err: err}
	})
}

// ── Step: apply ──────────────────────────────────────────────────────────────

func waitNewSvcMsg(ch chan tea.Msg) tea.Cmd {
	return func() tea.Msg { return <-ch }
}

// beginApply saves the stack file, then runs the shared stackrun.Apply
// orchestration on a goroutine, streaming log lines back through a channel.
func (m ServiceNewModel) beginApply() (ServiceNewModel, tea.Cmd) {
	if err := m.saveStack(); err != nil {
		m.err = fmt.Errorf("save: %w", err)
		return m, nil
	}
	m.err = nil
	// saveStack already reset the notice; a repo-publish warning survives.
	m.step = newSvcStepApply
	m.applying = true
	m.done = false
	m.logLines = nil
	m.registered = 0

	ch := make(chan tea.Msg, 128)
	m.logCh = ch

	def := m.def
	cfg := m.cfg
	database := m.database
	client := m.client
	salt := m.salt
	sshPassword := m.sshPassword

	go func() {
		send := func(msg tea.Msg) { ch <- msg }
		registry, err := formula.BuiltinRegistry()
		if err == nil {
			registry, err = formula.WithStacks(registry, []stack.Definition{def})
		}
		if err != nil {
			send(newSvcDoneMsg{err: err})
			return
		}
		mgr, err := newBootstrapManager(cfg, client, salt, registry, sshPassword)
		if err != nil {
			send(newSvcDoneMsg{err: err})
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		_, err = stackrun.Apply(ctx, def, stackrun.Options{
			Manager:  mgr,
			Config:   &cfg,
			Database: database,
			Host:     hostFromURL(cfg.Host),
			Log:      func(line string) { send(newSvcLogMsg{line: line}) },
			PlanHook: func(plan bootstrap.Plan) {
				for _, step := range plan.Steps {
					send(newSvcLogMsg{line: fmt.Sprintf("[%-5s] %s: %s", step.Status, step.Title, step.Detail)})
				}
			},
		})
		send(newSvcDoneMsg{err: err})
	}()

	return m, waitNewSvcMsg(ch)
}

// ── View ─────────────────────────────────────────────────────────────────────

func (m ServiceNewModel) View() string {
	var b strings.Builder

	titles := []string{
		"New service — 1/5 pick an app",
		"New service — 2/5 generic container",
		"New service — 3/5 choose a target",
		"New service — 4/5 provision a VM",
		"New service — 4/5 options",
		"New service — 5/5 review",
		"New service — applying",
		"New service — done",
	}
	b.WriteString(styleBold.Render("  " + titles[m.step]))
	b.WriteString("\n\n")

	switch m.step {
	case newSvcStepApp:
		b.WriteString(m.viewAppStep())
	case newSvcStepGeneric:
		b.WriteString(m.viewGenericStep())
	case newSvcStepTarget:
		b.WriteString(m.viewTargetStep())
	case newSvcStepProvision:
		b.WriteString(m.viewProvisionStep())
	case newSvcStepOptions:
		b.WriteString(m.viewOptionsStep())
	case newSvcStepReview:
		b.WriteString(m.viewReviewStep())
	case newSvcStepApply:
		b.WriteString(m.viewApplyStep())
	case newSvcStepDone:
		b.WriteString(m.viewDoneStep())
	}

	b.WriteString("\n")
	if m.confirmAction != "" {
		prompt := fmt.Sprintf("  Overwrite %s? %s", filepath.Join(stack.DefaultDir(), m.def.Name+".toml"), confirmLabel)
		if m.repoDir != "" && !(m.recipeMode && m.recipeSource == repoServerName) {
			prompt = fmt.Sprintf("  Overwrite existing files in %s and %s? %s", stack.DefaultDir(), m.repoDir, confirmLabel)
		}
		b.WriteString(styleError.Render(prompt))
		b.WriteString("\n")
	} else if m.err != nil {
		b.WriteString(styleError.Render("  " + m.err.Error()))
		b.WriteString("\n")
	} else if m.notice != "" {
		b.WriteString(styleDim.Render("  " + m.notice))
		b.WriteString("\n")
	}
	b.WriteString(styleDim.Render(m.helpString()))
	return b.String()
}

func (m ServiceNewModel) viewAppStep() string {
	var b strings.Builder
	b.WriteString("  " + m.appFilter.View() + "\n\n")
	if m.repoDir != "" {
		count := 0
		if idx := m.recipeIndexes[repoServerName]; idx != nil {
			count = len(idx.Recipes)
		}
		b.WriteString(styleDim.Render(fmt.Sprintf("  recipe repo: %s (%d recipes) — created services are published here automatically", m.repoDir, count)) + "\n\n")
	}
	if m.recipeLoading {
		b.WriteString(styleDim.Render("  "+m.spinner.View()+" loading recipe indexes…") + "\n\n")
	}
	rows := m.rows()
	lastServer := ""
	for i, row := range rows {
		cursor := " "
		if i == m.appCursor {
			cursor = "▸"
		}
		var line, detail string
		switch row.kind {
		case newSvcRowCatalog:
			line = fmt.Sprintf("  %s %-24s :%d", cursor, row.app.Name, row.app.Port)
			if row.app.Port == 0 {
				line = fmt.Sprintf("  %s %-24s", cursor, row.app.Name)
			}
			detail = row.app.Description
		case newSvcRowRecipe:
			if row.server != lastServer {
				b.WriteString(styleDim.Render("  ── recipes: "+row.server+" ──") + "\n")
				lastServer = row.server
			}
			version := row.entry.Version
			if version == "" {
				version = "?"
			}
			line = fmt.Sprintf("  %s %-24s v%-8s", cursor, row.entry.Name, version)
			detail = row.entry.Description
			if row.entry.Notes != "" {
				detail = row.entry.Notes
			}
		case newSvcRowGeneric:
			line = "  " + cursor + " Generic container…"
		}
		if i == m.appCursor {
			b.WriteString(styleBold.Render(line) + "\n")
			if detail != "" {
				b.WriteString(styleDim.Render("      "+detail) + "\n")
			}
		} else {
			b.WriteString(line + "\n")
		}
	}
	if m.loadingRecipe {
		b.WriteString(styleDim.Render("\n  "+m.spinner.View()+" fetching recipe…") + "\n")
	}
	return b.String()
}

func (m ServiceNewModel) viewGenericStep() string {
	var b strings.Builder
	labels := []string{"Name", "Image", "Port", "Health path"}
	for i := range m.genFields {
		b.WriteString(fmt.Sprintf("  %-12s %s\n", labels[i], m.genFields[i].View()))
	}
	return b.String()
}

func (m ServiceNewModel) viewTargetStep() string {
	var b strings.Builder
	entries := m.targetEntries()
	if !m.minionsLoaded && m.salt != nil {
		b.WriteString("  " + m.spinner.View() + " loading Salt minions…\n\n")
	}
	for i, entry := range entries {
		cursor := " "
		if i == m.targetCursor {
			cursor = "▸"
		}
		if i == m.targetCursor {
			b.WriteString(styleBold.Render("  "+cursor+" "+entry) + "\n")
		} else {
			b.WriteString("  " + cursor + " " + entry + "\n")
		}
	}
	if m.salt == nil {
		b.WriteString(styleDim.Render("\n  Salt is not configured, so only a new VM can be targeted."))
		b.WriteString("\n")
	} else if m.minionsLoaded && len(m.minions) == 0 {
		b.WriteString(styleDim.Render("\n  No accepted Salt minions yet — provision a new VM, or accept a key on the Salt screen."))
		b.WriteString("\n")
	}
	return b.String()
}

func (m ServiceNewModel) viewProvisionStep() string {
	var b strings.Builder
	labels := []string{
		"Node", "VM name", "VMID", "Cores", "Memory MB", "Disk GB", "Storage", "Bridge",
		"CI user", "IP config", "Nameserver", "Search domain", "Cloud image", "Template VMID", "SSH public key",
	}
	b.WriteString(styleDim.Render("  Blank VMID allocates the next free ID. Exactly one of cloud image / template is required."))
	b.WriteString("\n\n")
	for i := range m.provFields {
		b.WriteString(fmt.Sprintf("  %-14s %s\n", labels[i], m.provFields[i].View()))
	}
	return b.String()
}

func (m ServiceNewModel) viewOptionsStep() string {
	var b strings.Builder
	labels := []string{"Name", "Install root", "Media root", "PUID", "PGID", "Timezone"}
	for i := range m.optFields {
		b.WriteString(fmt.Sprintf("  %-13s %s\n", labels[i], m.optFields[i].View()))
	}
	return b.String()
}

func (m ServiceNewModel) viewReviewStep() string {
	var b strings.Builder
	b.WriteString(fmt.Sprintf("  Stack %q → minion %s\n", m.def.Name, m.def.Target))
	if len(m.def.Services) == 1 {
		svc := m.def.Services[0]
		b.WriteString(fmt.Sprintf("  Image %s · port %d · install root %s\n", svc.Image, svc.Port, m.def.InstallRoot))
	} else {
		b.WriteString(fmt.Sprintf("  %d services · install root %s\n", len(m.def.Services), m.def.InstallRoot))
		for _, svc := range m.def.Services {
			port := "no port"
			if svc.Port != 0 {
				port = fmt.Sprintf(":%d", svc.Port)
			}
			b.WriteString(fmt.Sprintf("    %-16s %s%s\n", svc.Name, svc.Image, port))
		}
	}
	if m.def.MediaRoot != "" {
		b.WriteString(fmt.Sprintf("  Media root %s (mounted at /data)\n", m.def.MediaRoot))
	}
	provision := m.provision
	if provision == nil {
		provision = m.def.Provision
	}
	if provision != nil {
		b.WriteString(fmt.Sprintf("  Provisions VM %s on node %s first (vmid %d)\n", provision.Name, provision.Node, provision.VMID))
	}
	if m.appNotes != "" {
		b.WriteString(styleDim.Render("  Note: "+m.appNotes) + "\n")
	}
	b.WriteString("\n")
	b.WriteString(styleDim.Render("  Stack definition (written to " + filepath.Join(stack.DefaultDir(), m.def.Name+".toml") + "):"))
	b.WriteString("\n\n")

	lines := strings.Split(m.tomlText, "\n")
	maxLines := m.maxReviewLines()
	if m.reviewScroll > len(lines)-maxLines {
		m.reviewScroll = len(lines) - maxLines
	}
	if m.reviewScroll < 0 {
		m.reviewScroll = 0
	}
	end := m.reviewScroll + maxLines
	if end > len(lines) {
		end = len(lines)
	}
	for _, line := range lines[m.reviewScroll:end] {
		b.WriteString("  " + line + "\n")
	}
	if len(lines) > maxLines {
		b.WriteString(styleDim.Render(fmt.Sprintf("  … %d/%d lines (↑/↓ scroll)", m.reviewScroll+1, len(lines))) + "\n")
	}
	return b.String()
}

func (m ServiceNewModel) viewApplyStep() string {
	var b strings.Builder
	if m.applying {
		b.WriteString("  " + m.spinner.View() + " applying stack " + m.def.Name + " on " + m.def.Target + "…\n\n")
	} else {
		b.WriteString("  applying stack " + m.def.Name + " on " + m.def.Target + "…\n\n")
	}
	maxLines := m.height - 8
	if maxLines < 5 {
		maxLines = 5
	}
	start := 0
	if len(m.logLines) > maxLines {
		start = len(m.logLines) - maxLines
	}
	for _, line := range m.logLines[start:] {
		b.WriteString("  " + line + "\n")
	}
	return b.String()
}

func (m ServiceNewModel) viewDoneStep() string {
	var b strings.Builder
	if m.err != nil {
		b.WriteString(styleError.Render("  Apply failed: "+m.err.Error()) + "\n")
		b.WriteString(styleDim.Render("\n  The stack file is saved at " + m.savedPath))
		b.WriteString("\n")
		return b.String()
	}
	b.WriteString(styleBold.Render("  Applied stack "+m.def.Name+" on "+m.def.Target) + "\n\n")
	b.WriteString(fmt.Sprintf("  Stack file: %s\n", m.savedPath))
	if m.repoPublished != "" {
		b.WriteString(fmt.Sprintf("  Published to recipe repo: %s\n", m.repoPublished))
	}
	if m.registered > 0 {
		b.WriteString(fmt.Sprintf("  Registered %d endpoint(s) in the service registry — see the Services tab.\n", m.registered))
	}
	if m.provision != nil {
		b.WriteString(fmt.Sprintf("  VM %s is managed through the Proxmox guests screen; re-applying the stack is idempotent.\n", m.provision.Name))
	}
	return b.String()
}

func (m ServiceNewModel) helpString() string {
	switch m.step {
	case newSvcStepApp:
		return "  type to filter · ↑/↓ navigate · enter select · esc cancel"
	case newSvcStepGeneric:
		return "  tab/enter next field · enter on last field continues · esc back"
	case newSvcStepTarget:
		return "  ↑/↓ navigate · enter select · esc back"
	case newSvcStepProvision:
		return "  tab/enter next field · enter on last field continues · esc back"
	case newSvcStepOptions:
		return "  tab/enter next field · enter on last field reviews · esc back"
	case newSvcStepReview:
		return "  enter save & apply · s save only · e edit in $EDITOR · ↑/↓ scroll · esc back"
	case newSvcStepApply:
		return "  applying…"
	case newSvcStepDone:
		if m.err != nil {
			return "  esc/enter back to review"
		}
		return "  enter/esc back to Services"
	}
	return ""
}

// capturesKeys reports whether the wizard owns the keyboard, so global keys
// (tab section cycling, ctrl+p, ctrl+c, H) do not fire mid-flow.
func (m ServiceNewModel) capturesKeys() bool {
	return m.step != newSvcStepDone
}
