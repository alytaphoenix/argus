package ui

import (
	"fmt"
	"strings"

	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
)

// bsvcStatus represents the live check status of one bootstrap service.
type bsvcStatus int

const (
	bsvcUnknown       bsvcStatus = iota
	bsvcChecking                 // check in progress
	bsvcOK                       // reachable + configured
	bsvcPartial                  // reachable but not fully set up
	bsvcMissing                  // not reachable / not deployed
	bsvcNotConfigured            // not in config.toml
	bsvcSkipped                  // user skipped
)

// bootstrapService describes one homelab service in the bootstrap order.
type bootstrapService struct {
	id           string
	name         string
	description  string
	status       bsvcStatus
	detail       string // human-readable status detail
	errMsg       string
	provisioning bool // Salt apply in progress
	ingesting    bool // ingest in progress
}

// orchBootstrapActionDialog is the action menu shown when user presses enter on a service.
type orchBootstrapActionDialog struct {
	service string
	status  bsvcStatus
	opts    []string
	cursor  int
	detail  string // optional advisory note shown below service name
}

// orchProvisionConfirm is shown after the provision form is submitted, before running state.apply.
type orchProvisionConfirm struct {
	svcID         string
	svcName       string
	target        string
	state         string
	derivedURL    string // non-empty when a bootstrapSpec can derive the URL from target+domain
	targetWarning string // non-empty when target doesn't match any accepted Salt minion
}

// discoveredGuest is one Proxmox guest found during cluster discovery, tagged
// with whether argus itself provisioned it. Salt-minion matching is done
// lazily at point of use (against the current m.keys.Accepted) rather than
// stored here, since accepted-key data may not be loaded yet when discovery
// runs — they're independent async commands batched together at startup.
type discoveredGuest struct {
	Guest        api.Guest
	ArgusManaged bool // has a row in provisioned_vms
}

// bootstrapSvcSpec holds URL-derivation conventions for a bootstrap service.
// After a successful Salt provision the derived URL is written to config.toml
// and App is told to rebuild the live client.
type bootstrapSvcSpec struct {
	protocol    string
	port        int
	deps        []string                     // IDs of services that must be OK first (advisory)
	patchConfig func(*config.Config, string) // writes derived URL into cfg
}

type orchTab int

const (
	orchTabKeys      orchTab = iota // pending/rejected minion keys
	orchTabPending                  // VMs awaiting salt apply
	orchTabPillar                   // cluster pillar entries
	orchTabBootstrap                // ordered bootstrap steps
)

var orchTabLabels = []string{"Keys", "Pending", "Pillar", "Bootstrap"}

// orchConfirm holds state for the confirmation dialog shown before key
// acceptance/rejection or a cluster pillar entry delete.
type orchConfirm struct {
	action    string // "accept", "reject", or "delete_pillar"
	minion    string
	profile   string // matched salt profile name, or ""
	vmid      int    // matched provisioned_vm VMID, or 0
	pillarKey string // pillar key being deleted, for action == "delete_pillar"
}

// orchPillarForm is the inline form for adding a pillar entry or a bootstrap
// provision target+state pair.
type orchPillarForm struct {
	inputs     []textinput.Model
	focused    int
	knownHints []string // accepted minion names, shown as hints under target field
}

// OrchestrateModel manages the Salt orchestration screen: key acceptance,
// pending VM salt applies, cluster pillar management, and bootstrap execution.
type OrchestrateModel struct {
	saltClient    *api.SaltClient
	database      *db.DB
	saltCfg       config.SaltConfig
	truenas       *api.TrueNASClient
	hermesClient  *api.HermesClient
	dnsClient     *api.TechnitiumClient
	caClient      *api.StepCAClient
	plexClient    *api.PlexClient
	proxmoxClient *api.Client
	cfg           config.Config

	tab     orchTab
	cursor  int
	keys    *api.SaltKeys
	pending []db.ProvisionedVM
	pillar  []db.ClusterPillarEntry

	// Cluster discovery (Bootstrap tab) — live Proxmox inventory, refreshed
	// alongside every service check so Bootstrap knows what already exists
	// before suggesting a Salt provision action.
	clusterGuests           []discoveredGuest
	clusterDiscovered       bool
	clusterDiscoverErr      error
	clusterUnreachableNodes int   // nodes whose Guests() call failed on the last successful scan
	clusterDBErr            error // ProvisionedVMs() failure on the last scan — managed/unmanaged split may be inaccurate

	acting  bool
	notice  string
	err     error
	confirm *orchConfirm
	form    *orchPillarForm // pillar tab form

	// Bootstrap tab state
	bootstrapServices   []bootstrapService
	bsvcActionDialog    *orchBootstrapActionDialog
	provisionForm       *orchPillarForm       // bootstrap provision (target, state)
	provisionConfirm    *orchProvisionConfirm // confirm before running state.apply
	provisioningFor     string                // service id being provisioned
	provisionQueue      []string              // remaining service IDs to provision in order
	activeJID           string                // JID of currently-running provision job
	provisionDerivedURL string                // URL derived from target+domain, carried through provision→done
	hermesSetup         *HermesSetupModel     // guided Hermes setup (enter on hermes service)

	width, height int
	spinner       spinner.Model
}

func NewOrchestrateModel(
	saltClient *api.SaltClient, database *db.DB, saltCfg config.SaltConfig,
	truenas *api.TrueNASClient, hermesClient *api.HermesClient, cfg config.Config,
	dnsClient *api.TechnitiumClient, caClient *api.StepCAClient, plexClient *api.PlexClient,
	proxmoxClient *api.Client,
) OrchestrateModel {
	s := newSpinner()
	return OrchestrateModel{
		saltClient:        saltClient,
		database:          database,
		saltCfg:           saltCfg,
		truenas:           truenas,
		hermesClient:      hermesClient,
		dnsClient:         dnsClient,
		caClient:          caClient,
		plexClient:        plexClient,
		proxmoxClient:     proxmoxClient,
		cfg:               cfg,
		spinner:           s,
		bootstrapServices: defaultBootstrapServices(),
	}
}

func defaultBootstrapServices() []bootstrapService {
	return []bootstrapService{
		{id: "salt_master", name: "Salt master", description: "Salt automation backbone — required for all provisioning"},
		{id: "dns", name: "DNS (Technitium)", description: "Authoritative DNS for the homelab domain"},
		{id: "certs", name: "Certificates (step-ca)", description: "Internal CA for TLS certificates"},
		{id: "truenas", name: "TrueNAS NFS", description: "Network storage — pools, datasets, NFS shares"},
		{id: "plex", name: "Plex Media Server", description: "Media server with library configuration"},
		{id: "servarr", name: "Servarr suite", description: "Sonarr/Radarr/Prowlarr and companion apps"},
		{id: "hermes", name: "Hermes agent", description: "AI automation agent for cluster management"},
		{id: "signal", name: "Signal CLI", description: "Signal messenger gateway via Hermes"},
	}
}

func (m OrchestrateModel) Init() tea.Cmd {
	return tea.Batch(m.spinner.Tick, m.loadKeysCmd(), m.loadPendingCmd(), m.loadPillarCmd(), m.keyPollTickCmd())
}

func (m OrchestrateModel) Update(msg tea.Msg) (OrchestrateModel, tea.Cmd) {
	// Guided Hermes setup takes over while active.
	if m.hermesSetup != nil {
		next, cmd := m.hermesSetup.Update(msg)
		m.hermesSetup = &next
		switch {
		case m.hermesSetup.done:
			updated := m.hermesSetup.updated
			m.hermesSetup = nil
			return m, func() tea.Msg { return hermesSetupDoneMsg{updatedCfg: updated} }
		case m.hermesSetup.cancelled:
			m.hermesSetup = nil
			return m, nil
		}
		return m, cmd
	}

	switch msg := msg.(type) {
	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case orchKeyTickMsg:
		return m, tea.Batch(m.loadKeysCmd(), m.keyPollTickCmd())

	case orchKeysLoadedMsg:
		m.acting = false
		if msg.err != nil {
			m.err = msg.err
		} else {
			m.err = nil
			m.keys = msg.keys
		}
		return m, nil

	case orchPendingLoadedMsg:
		if msg.err == nil {
			m.pending = msg.vms
		}
		return m, nil

	case orchPillarLoadedMsg:
		if msg.err == nil {
			m.pillar = msg.entries
		}
		return m, nil

	case orchAcceptDoneMsg:
		m.acting = false
		m.confirm = nil
		if msg.err != nil {
			m.err = msg.err
		} else if len(msg.failedStates) > 0 {
			m.err = fmt.Errorf("%s: failed states: %s", msg.minion, strings.Join(msg.failedStates, ", "))
		} else {
			m.notice = fmt.Sprintf("%s: %s done", msg.action, msg.minion)
		}
		return m, tea.Batch(m.loadKeysCmd(), m.loadPendingCmd())

	case orchPillarPushedMsg:
		m.acting = false
		if msg.err != nil {
			m.err = msg.err
		} else {
			m.notice = "cluster pillar pushed to master"
		}
		return m, nil

	case orchTrueNASSyncedMsg:
		m.acting = false
		if msg.err != nil {
			m.err = msg.err
		} else {
			m.notice = "TrueNAS datasets synced to cluster pillar"
		}
		return m, m.loadPillarCmd()

	case orchBootstrapCheckMsg:
		for i := range m.bootstrapServices {
			m.bootstrapServices[i].status = bsvcChecking
			m.bootstrapServices[i].detail = ""
			m.bootstrapServices[i].errMsg = ""
		}
		m.notice = "checking all services..."
		return m, m.checkAllServicesCmd()

	case orchSvcCheckDoneMsg:
		for i, svc := range m.bootstrapServices {
			if svc.id != msg.id {
				continue
			}
			switch msg.status {
			case "ok":
				m.bootstrapServices[i].status = bsvcOK
			case "partial":
				m.bootstrapServices[i].status = bsvcPartial
			case "missing":
				m.bootstrapServices[i].status = bsvcMissing
			case "notconfigured":
				m.bootstrapServices[i].status = bsvcNotConfigured
			default:
				m.bootstrapServices[i].status = bsvcUnknown
			}
			m.bootstrapServices[i].detail = msg.detail
			if msg.err != nil {
				m.bootstrapServices[i].errMsg = msg.err.Error()
			}
			break
		}
		// Only clear the "checking all" notice when no service is still checking.
		stillChecking := false
		for _, svc := range m.bootstrapServices {
			if svc.status == bsvcChecking {
				stillChecking = true
				break
			}
		}
		if !stillChecking {
			m.notice = ""
		}
		return m, nil

	case orchSvcIngestDoneMsg:
		for i, svc := range m.bootstrapServices {
			if svc.id == msg.id {
				m.bootstrapServices[i].ingesting = false
				break
			}
		}
		if msg.err != nil {
			m.err = msg.err
		} else {
			m.notice = msg.notice
		}
		return m, m.checkSvcCmd(msg.id)

	case orchSvcProvisionStartedMsg:
		m.activeJID = msg.jid
		m.notice = fmt.Sprintf("provisioning %s — JID: %s (polling every 10s)", msg.id, msg.jid)
		return m, m.pollProvisionCmd(msg.id, msg.jid)

	case orchSvcProvisionDoneMsg:
		m.activeJID = ""
		for i, svc := range m.bootstrapServices {
			if svc.id == msg.id {
				m.bootstrapServices[i].provisioning = false
				break
			}
		}
		m.provisioningFor = ""
		var extraCmds []tea.Cmd
		if msg.err != nil {
			m.err = msg.err
		} else if len(msg.failedStates) > 0 {
			m.err = fmt.Errorf("provision %s: failed: %s", msg.id, strings.Join(msg.failedStates, ", "))
		} else {
			jidSuffix := ""
			if msg.jid != "" {
				jidSuffix = " (JID: " + msg.jid + ")"
			}
			m.notice = msg.id + " provisioned" + jidSuffix + " — re-checking..."
			// Write derived URL to config.toml and signal App to rebuild the live client.
			if m.provisionDerivedURL != "" {
				if spec, ok := bootstrapSpecs()[msg.id]; ok && spec.patchConfig != nil {
					spec.patchConfig(&m.cfg, m.provisionDerivedURL)
					if saveErr := config.SaveConfig(&m.cfg); saveErr != nil {
						m.notice += " (config.toml save failed: " + saveErr.Error() + ")"
					} else {
						updatedCfg := m.cfg
						reloadID := msg.id
						extraCmds = append(extraCmds, func() tea.Msg {
							return orchReloadClientMsg{id: reloadID, updatedCfg: updatedCfg}
						})
					}
				}
			}
			m.provisionDerivedURL = ""
		}
		cmds := append([]tea.Cmd{m.checkSvcCmd(msg.id)}, extraCmds...)
		// Advance provision queue — open form for next service.
		if len(m.provisionQueue) > 0 {
			nextID := m.provisionQueue[0]
			m.provisionQueue = m.provisionQueue[1:]
			nextSvc := m.bootstrapServiceByID(nextID)
			m.provisioningFor = nextID
			m.provisionForm = m.openProvisionFormFor(nextID)
			m.notice = fmt.Sprintf("queue: next is %s — fill in target minion", nextSvc.name)
		}
		return m, tea.Batch(cmds...)

	case orchClusterDiscoverDoneMsg:
		m.clusterDiscovered = true
		m.clusterDiscoverErr = msg.err
		if msg.err == nil {
			m.clusterGuests = msg.guests
			m.clusterUnreachableNodes = msg.unreachableNodes
			m.clusterDBErr = msg.dbErr
		}
		return m, nil

	case tea.KeyMsg:
		return m.handleKey(msg)
	}
	return m, nil
}

func (m OrchestrateModel) handleKey(msg tea.KeyMsg) (OrchestrateModel, tea.Cmd) {
	// Provision confirmation dialog (before running state.apply).
	if m.provisionConfirm != nil {
		return m.handleProvisionConfirm(msg)
	}

	// Bootstrap provision form (target + state entry).
	if m.provisionForm != nil {
		return m.handleProvisionForm(msg)
	}

	// Bootstrap action dialog.
	if m.bsvcActionDialog != nil {
		return m.handleBootstrapActionDialog(msg)
	}

	// Pillar form input mode.
	if m.form != nil {
		return m.handlePillarForm(msg)
	}

	// Confirmation dialog (key accept/reject/delete pillar).
	if m.confirm != nil {
		switch msg.String() {
		case "y", "Y":
			c := m.confirm
			if c.action == "delete_pillar" {
				m.confirm = nil
				if m.database == nil {
					m.err = fmt.Errorf("database unavailable")
					return m, nil
				}
				if err := m.database.DeleteClusterPillarKey(c.pillarKey); err != nil {
					m.err = err
				} else {
					m.notice = "deleted " + c.pillarKey
					if m.cursor > 0 {
						m.cursor--
					}
				}
				return m, m.loadPillarCmd()
			}
			if m.acting {
				return m, nil
			}
			m.acting = true
			return m, m.applyKeyActionCmd(c.action, c.minion, c.profile, c.vmid)
		case "n", "N", "esc", "enter":
			m.confirm = nil
		}
		// Ignore every other key while a confirmation is open. Previously a
		// stray arrow/tab press silently cancelled it.
		return m, nil
	}

	switch msg.String() {
	case "q", "ctrl+c":
		return m, tea.Quit
	case "esc", "b":
		return m, func() tea.Msg { return backMsg{} }
	case "right", "l":
		m.tab = (m.tab + 1) % orchTab(len(orchTabLabels))
		m.cursor = 0
		m.notice, m.err = "", nil
	case "left", "h":
		m.tab = (m.tab + orchTab(len(orchTabLabels)) - 1) % orchTab(len(orchTabLabels))
		m.cursor = 0
		m.notice, m.err = "", nil
	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}
	case "down", "j":
		if m.cursor < m.currentListLen()-1 {
			m.cursor++
		}
	case "R":
		m.notice = "refreshing..."
		return m, tea.Batch(m.loadKeysCmd(), m.loadPendingCmd(), m.loadPillarCmd())

	// Keys tab actions
	case "a":
		if m.tab == orchTabKeys && m.keys != nil && m.cursor < len(m.keys.Pending) {
			minion := m.keys.Pending[m.cursor]
			profile, vmid := m.matchMinion(minion)
			m.confirm = &orchConfirm{action: "accept", minion: minion, profile: profile, vmid: vmid}
		}
	case "r":
		if m.tab == orchTabKeys && m.keys != nil && m.cursor < len(m.keys.Pending) {
			minion := m.keys.Pending[m.cursor]
			m.confirm = &orchConfirm{action: "reject", minion: minion}
		}

	// Bootstrap tab actions
	case "x":
		if m.tab == orchTabBootstrap {
			return m, func() tea.Msg { return orchBootstrapCheckMsg{} }
		}
	case "P":
		if m.tab == orchTabBootstrap && m.activeJID == "" && m.provisionForm == nil {
			var queue []string
			for _, svc := range m.bootstrapServices {
				if svc.status == bsvcMissing {
					queue = append(queue, svc.id)
				}
			}
			if len(queue) == 0 {
				m.notice = "no missing services — run x to check first"
				return m, nil
			}
			firstID := queue[0]
			m.provisionQueue = queue[1:]
			m.provisioningFor = firstID
			m.provisionForm = m.openProvisionFormFor(firstID)
			m.notice = fmt.Sprintf("provision queue: %d service(s), starting with %s", len(queue), m.bootstrapServiceByID(firstID).name)
		}
	case "enter":
		if m.tab == orchTabBootstrap && m.cursor < len(m.bootstrapServices) {
			svc := m.bootstrapServices[m.cursor]
			blocked := m.blockedBy()
			depHint := ""
			if dep, isBlocked := blocked[svc.id]; isBlocked {
				depHint = "note: " + dep + " not yet OK — proceed anyway at your discretion"
			}
			switch svc.status {
			case bsvcNotConfigured:
				if svc.id == "salt_master" {
					// Guided setup lives on the Salt tab (s key).
					m.notice = "Open the Salt tab and press s for the guided setup, then press x here to re-check"
				} else if svc.id == "hermes" {
					// Guided setup right here — no hand-editing TOML.
					setup := NewHermesSetupModel(m.cfg)
					m.hermesSetup = &setup
					return m, setup.Init()
				} else {
					m.notice = "Add configuration for " + svc.name + " — URLs via argus config, secrets in the Keys screen (press ? from Proxmox)"
				}
			case bsvcMissing:
				opts := []string{"Provision via Salt", "Skip"}
				detail := depHint
				if svc.id == "salt_master" {
					opts = []string{"How to configure Salt", "Skip"}
				} else if dg, minionID, found := m.discoveredGuestForService(svc.id); found {
					if minionID != "" {
						detail = joinAdvisory(detail, fmt.Sprintf("found existing minion '%s' (VMID %d, node %s) — pre-filled as target", minionID, dg.Guest.VMID, dg.Guest.Node))
					} else {
						detail = joinAdvisory(detail, fmt.Sprintf("found unmanaged VM '%s' (VMID %d, node %s) — accept its Salt key on the Keys tab first, then target it here", dg.Guest.Name, dg.Guest.VMID, dg.Guest.Node))
					}
				}
				m.bsvcActionDialog = &orchBootstrapActionDialog{
					service: svc.id,
					status:  svc.status,
					opts:    opts,
					detail:  detail,
				}
			case bsvcPartial:
				detail := depHint
				if _, minionID, found := m.discoveredGuestForService(svc.id); found && minionID != "" {
					detail = joinAdvisory(detail, fmt.Sprintf("found existing minion '%s' — will be pre-filled as target if you re-apply", minionID))
				}
				m.bsvcActionDialog = &orchBootstrapActionDialog{
					service: svc.id,
					status:  svc.status,
					opts:    []string{"Wire up what exists", "Re-apply Salt state", "Skip"},
					detail:  detail,
				}
			case bsvcOK:
				m.bsvcActionDialog = &orchBootstrapActionDialog{
					service: svc.id,
					status:  svc.status,
					opts:    []string{"Ingest / wire up", "Skip"},
				}
			case bsvcUnknown, bsvcChecking:
				return m, m.checkSvcCmd(svc.id)
			case bsvcSkipped:
				m.bootstrapServices[m.cursor].status = bsvcUnknown
				return m, m.checkSvcCmd(svc.id)
			}
		}
	case "s":
		if m.tab == orchTabBootstrap && m.cursor < len(m.bootstrapServices) {
			m.bootstrapServices[m.cursor].status = bsvcSkipped
			m.bootstrapServices[m.cursor].detail = "skipped by operator"
		} else if m.tab == orchTabPending && m.cursor < len(m.pending) && !m.acting {
			vm := m.pending[m.cursor]
			m.acting = true
			m.notice = fmt.Sprintf("applying %s to %s...", vm.SaltProfile, vm.Name)
			return m, m.applyPendingVMCmd(vm)
		}

	// Pillar tab actions
	case "t":
		if m.tab == orchTabPillar && !m.acting {
			m.acting = true
			m.notice = "syncing TrueNAS datasets..."
			return m, m.syncTrueNASCmd()
		}
	case "p":
		if m.tab == orchTabPillar && !m.acting {
			m.acting = true
			m.notice = "pushing cluster pillar to master..."
			return m, m.pushClusterPillarCmd()
		}
	case "n":
		if m.tab == orchTabPillar {
			m.form = newPillarForm("", "", "manual")
		}
	case "d":
		if m.tab == orchTabPillar && m.cursor < len(m.pillar) {
			m.confirm = &orchConfirm{action: "delete_pillar", pillarKey: m.pillar[m.cursor].Key}
		}
	}
	return m, nil
}

func (m OrchestrateModel) handleProvisionConfirm(msg tea.KeyMsg) (OrchestrateModel, tea.Cmd) {
	switch msg.String() {
	case "y", "Y":
		c := m.provisionConfirm
		m.provisionConfirm = nil
		m.provisionDerivedURL = c.derivedURL
		for i, svc := range m.bootstrapServices {
			if svc.id == c.svcID {
				m.bootstrapServices[i].provisioning = true
				break
			}
		}
		m.notice = fmt.Sprintf("provisioning %s on %s...", c.svcID, c.target)
		return m, m.provisionSvcCmd(c.svcID, c.target, c.state)
	case "n", "esc":
		m.provisionConfirm = nil
	}
	return m, nil
}

func (m OrchestrateModel) handlePillarForm(msg tea.KeyMsg) (OrchestrateModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+s", "enter":
		if m.form.focused == len(m.form.inputs)-1 || msg.String() == "ctrl+s" {
			key := strings.TrimSpace(m.form.inputs[0].Value())
			val := strings.TrimSpace(m.form.inputs[1].Value())
			src := strings.TrimSpace(m.form.inputs[2].Value())
			if src == "" {
				src = "manual"
			}
			if key != "" {
				if err := m.database.SetClusterPillar(key, val, src); err != nil {
					m.err = err
				} else {
					m.notice = "saved pillar key " + key
				}
			}
			m.form = nil
			return m, m.loadPillarCmd()
		}
		m.form.inputs[m.form.focused].Blur()
		m.form.focused = (m.form.focused + 1) % len(m.form.inputs)
		m.form.inputs[m.form.focused].Focus()
		return m, textinput.Blink
	case "esc":
		m.form = nil
		return m, nil
	case "tab":
		m.form.inputs[m.form.focused].Blur()
		m.form.focused = (m.form.focused + 1) % len(m.form.inputs)
		m.form.inputs[m.form.focused].Focus()
		return m, textinput.Blink
	case "shift+tab":
		m.form.inputs[m.form.focused].Blur()
		m.form.focused = (m.form.focused - 1 + len(m.form.inputs)) % len(m.form.inputs)
		m.form.inputs[m.form.focused].Focus()
		return m, textinput.Blink
	}
	var cmd tea.Cmd
	m.form.inputs[m.form.focused], cmd = m.form.inputs[m.form.focused].Update(msg)
	return m, cmd
}

func (m OrchestrateModel) handleBootstrapActionDialog(msg tea.KeyMsg) (OrchestrateModel, tea.Cmd) {
	d := m.bsvcActionDialog
	switch msg.String() {
	case "up", "k":
		if d.cursor > 0 {
			d.cursor--
		}
	case "down", "j":
		if d.cursor < len(d.opts)-1 {
			d.cursor++
		}
	case "enter":
		opt := d.opts[d.cursor]
		svcID := d.service
		m.bsvcActionDialog = nil
		return m.executeBootstrapAction(svcID, opt)
	case "esc", "q":
		m.bsvcActionDialog = nil
	}
	return m, nil
}

func (m OrchestrateModel) executeBootstrapAction(svcID, opt string) (OrchestrateModel, tea.Cmd) {
	switch {
	case opt == "Skip":
		for i, svc := range m.bootstrapServices {
			if svc.id == svcID {
				m.bootstrapServices[i].status = bsvcSkipped
				m.bootstrapServices[i].detail = "skipped by operator"
				break
			}
		}
	case opt == "How to configure Salt":
		m.notice = "Set [salt] url via argus config, and the salt password in the Keys screen (press ? from Proxmox), then press x to re-check"
	case opt == "Provision via Salt" || opt == "Re-apply Salt state":
		m.provisionForm = m.openProvisionFormFor(svcID)
		m.provisioningFor = svcID
	case opt == "Wire up what exists" || opt == "Ingest / wire up":
		for i, svc := range m.bootstrapServices {
			if svc.id == svcID {
				m.bootstrapServices[i].ingesting = true
				break
			}
		}
		m.notice = "ingesting " + svcID + "..."
		return m, m.ingestSvcCmd(svcID)
	}
	return m, nil
}

func (m OrchestrateModel) handleProvisionForm(msg tea.KeyMsg) (OrchestrateModel, tea.Cmd) {
	switch msg.String() {
	case "ctrl+s":
		return m.submitProvisionForm()
	case "enter":
		if m.provisionForm.focused == len(m.provisionForm.inputs)-1 {
			return m.submitProvisionForm()
		}
		m.provisionForm.inputs[m.provisionForm.focused].Blur()
		m.provisionForm.focused = (m.provisionForm.focused + 1) % len(m.provisionForm.inputs)
		m.provisionForm.inputs[m.provisionForm.focused].Focus()
		return m, textinput.Blink
	case "esc":
		m.provisionForm = nil
		m.provisioningFor = ""
		m.provisionQueue = nil
		return m, nil
	case "tab":
		m.provisionForm.inputs[m.provisionForm.focused].Blur()
		m.provisionForm.focused = (m.provisionForm.focused + 1) % len(m.provisionForm.inputs)
		m.provisionForm.inputs[m.provisionForm.focused].Focus()
		return m, textinput.Blink
	case "shift+tab":
		m.provisionForm.inputs[m.provisionForm.focused].Blur()
		m.provisionForm.focused = (m.provisionForm.focused - 1 + len(m.provisionForm.inputs)) % len(m.provisionForm.inputs)
		m.provisionForm.inputs[m.provisionForm.focused].Focus()
		return m, textinput.Blink
	}
	var cmd tea.Cmd
	m.provisionForm.inputs[m.provisionForm.focused], cmd = m.provisionForm.inputs[m.provisionForm.focused].Update(msg)
	return m, cmd
}

func (m OrchestrateModel) submitProvisionForm() (OrchestrateModel, tea.Cmd) {
	target := strings.TrimSpace(m.provisionForm.inputs[0].Value())
	state := strings.TrimSpace(m.provisionForm.inputs[1].Value())
	svcID := m.provisioningFor
	svc := m.bootstrapServiceByID(svcID)
	m.provisionForm = nil
	m.provisioningFor = ""
	if target == "" || state == "" {
		m.err = fmt.Errorf("target and state are required")
		return m, nil
	}
	if m.saltClient == nil {
		m.err = fmt.Errorf("Salt not configured — cannot provision")
		return m, nil
	}
	var derivedURL string
	if spec, ok := bootstrapSpecs()[svcID]; ok && spec.patchConfig != nil {
		derivedURL = spec.deriveURL(target, m.cfg.Globals.Domain)
	}
	var targetWarning string
	if m.keys != nil {
		// Salt's default glob targeting is case-sensitive, so an exact-case
		// match is required — matchAcceptedMinion fold-matches to find a
		// candidate but returns its real casing, letting us tell "no such
		// minion" apart from "right minion, wrong case".
		if exact := m.matchAcceptedMinion(target); exact != target {
			if exact == "" {
				targetWarning = fmt.Sprintf("'%s' does not match any accepted Salt minion — state.apply may fail, or if this is a glob it could target unintended systems", target)
			} else {
				targetWarning = fmt.Sprintf("'%s' doesn't exactly match accepted minion '%s' (case differs) — Salt targeting is case-sensitive; did you mean '%s'?", target, exact, exact)
			}
		}
	}
	m.provisionConfirm = &orchProvisionConfirm{
		svcID:         svcID,
		svcName:       svc.name,
		target:        target,
		state:         state,
		derivedURL:    derivedURL,
		targetWarning: targetWarning,
	}
	return m, nil
}

// openProvisionFormFor builds the bootstrap provision form for svcID,
// prefilling the target when cluster discovery found an already-accepted
// minion candidate. Used by all three entry points into provisioning (the
// per-service action dialog, the "P" bulk-queue shortcut, and the
// queue-advance step after a provision completes) so they behave
// consistently instead of only the dialog path getting discovery's benefit.
func (m OrchestrateModel) openProvisionFormFor(svcID string) *orchPillarForm {
	target := ""
	if _, minionID, found := m.discoveredGuestForService(svcID); found && minionID != "" {
		target = minionID
	}
	return newProvisionForm(target, "services."+svcID, m.knownMinions())
}

func newProvisionForm(target, defaultState string, knownMinions []string) *orchPillarForm {
	specs := []struct{ placeholder, value string }{
		{"minion target (e.g. dns-server)", target},
		{"Salt state (e.g. services.dns)", defaultState},
	}
	inputs := make([]textinput.Model, len(specs))
	for i, s := range specs {
		ti := textinput.New()
		ti.Placeholder = s.placeholder
		ti.SetValue(s.value)
		ti.CharLimit = 256
		inputs[i] = ti
	}
	// Pre-fill target if exactly one accepted minion is known.
	if target == "" && len(knownMinions) == 1 {
		inputs[0].SetValue(knownMinions[0])
	}
	inputs[0].Focus()
	return &orchPillarForm{inputs: inputs, knownHints: knownMinions}
}

func newPillarForm(key, value, source string) *orchPillarForm {
	specs := []struct{ placeholder, value string }{
		{"key (e.g. storage)", key},
		{"value (YAML block)", value},
		{"source", source},
	}
	inputs := make([]textinput.Model, len(specs))
	for i, s := range specs {
		ti := textinput.New()
		ti.Placeholder = s.placeholder
		ti.SetValue(s.value)
		ti.CharLimit = 2048
		inputs[i] = ti
	}
	inputs[0].Focus()
	return &orchPillarForm{inputs: inputs}
}

// matchMinion attempts to match a minion ID to a provisioned VM by name.
func (m OrchestrateModel) matchMinion(minionID string) (profile string, vmid int) {
	for _, vm := range m.pending {
		if strings.EqualFold(vm.Name, minionID) || strings.EqualFold(vm.VMIP, minionID) {
			return vm.SaltProfile, vm.VMID
		}
	}
	if m.database != nil {
		if vms, err := m.database.ProvisionedVMs(); err == nil {
			for _, vm := range vms {
				if strings.EqualFold(vm.Name, minionID) {
					return vm.SaltProfile, vm.VMID
				}
			}
		}
	}
	return "", 0
}

func (m OrchestrateModel) currentListLen() int {
	switch m.tab {
	case orchTabKeys:
		if m.keys == nil {
			return 0
		}
		return len(m.keys.Pending) + len(m.keys.Rejected)
	case orchTabPending:
		return len(m.pending)
	case orchTabPillar:
		return len(m.pillar)
	case orchTabBootstrap:
		return len(m.bootstrapServices)
	}
	return 0
}

// ReloadConfig updates the orch model's clients and cfg after a provision has
// written a new service URL to config.toml. All existing bootstrap state is
// preserved; only the specified client pointers are replaced when non-nil.
func (m OrchestrateModel) ReloadConfig(cfg config.Config,
	salt *api.SaltClient, dns *api.TechnitiumClient, ca *api.StepCAClient,
	truenas *api.TrueNASClient, hermes *api.HermesClient,
) OrchestrateModel {
	m.cfg = cfg
	if salt != nil {
		m.saltClient = salt
		m.saltCfg = cfg.Salt
	}
	if dns != nil {
		m.dnsClient = dns
	}
	if ca != nil {
		m.caClient = ca
	}
	if truenas != nil {
		m.truenas = truenas
	}
	if hermes != nil {
		m.hermesClient = hermes
	}
	return m
}

// capturesKeys reports whether an open dialog/form owns the keyboard, so
// global keys (tab, ctrl+p, ctrl+a, H) must not fire. Each screen owns this
// logic in its own file — adding a form field here never requires editing
// app.go.
func (m OrchestrateModel) capturesKeys() bool {
	// Any open dialog/form owns tab: it must not be possible to navigate
	// away from a confirmation (leaving it half-answered) or to steal tab
	// from a field that uses it to move focus.
	return m.form != nil || m.provisionForm != nil ||
		m.provisionConfirm != nil || m.bsvcActionDialog != nil ||
		m.confirm != nil || m.hermesSetup != nil
}
