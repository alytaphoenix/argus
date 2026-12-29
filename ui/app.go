package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
	gkr "github.com/alytaphoenix/argus/keyring"
	"github.com/alytaphoenix/argus/maintenance"
)

type screenID int

const (
	screenNodes screenID = iota
	screenGuests
	screenDetail
	screenSalt
	screenSaltDetail
	screenOrchestrate
	screenBootstrap
	screenNomad
	screenNomadDetail
	screenProvision
	screenCredentials
	screenProfiles
	screenMetrics
	screenServices
	screenResize
	screenPXE
	screenSecurity
	screenSettings
	screenMaintenance
	screenPlex
	screenRunbooks
	screenAlertRoutes
	screenLifecycle
	screenServiceNew
)

type App struct {
	screen         screenID
	width          int
	height         int
	client         *api.Client
	saltClient     *api.SaltClient
	nomadClient    *api.NomadClient
	promClient     *api.PrometheusClient
	lokiClient     *api.LokiClient
	dnsClient      *api.TechnitiumClient
	caClient       *api.StepCAClient
	claudeClient   *api.ClaudeClient
	matchboxClient *api.MatchboxClient
	csClient       *api.CrowdSecClient
	wazuhClient    *api.WazuhClient
	trueNASClient  *api.TrueNASClient
	plexClient     *api.PlexClient
	haClient       *api.HAClient
	hermesClient   *api.HermesClient
	database       *db.DB
	sshUser        string
	sshPassword    string
	defaults       config.DefaultsConfig
	cfg            config.Config
	nodes          NodesModel
	guests         GuestsModel
	detail         DetailModel
	salt           SaltModel
	saltDetail     SaltDetailModel
	orch           OrchestrateModel
	bootstrap      BootstrapModel
	nomad          NomadModel
	nomadDetail    NomadDetailModel
	provision      ProvisionModel
	credentials    CredentialsModel
	profiles       ProfilesModel
	metrics        MetricsModel
	services       ServicesModel
	serviceNew     ServiceNewModel
	resize         ResizeModel
	pxe            PXEModel
	security       SecurityModel
	settings       SettingsModel
	maintenance    MaintenanceModel
	plex           PlexModel
	runbooks       RunbooksModel
	alertRoutes    AlertRoutesModel
	lifecycle      LifecycleModel
	claudeOverlay  ClaudeOverlayModel
	helpVisible    bool
	appSettings    db.AppSettings
	// lightweight badge state for nodes screen
	mediaBadgePlex     *bool // nil=unchecked, true=online, false=offline
	mediaBadgeServices []api.ServarrStatus
	// alert route delivery: track last-seen counts to detect new events
	lastCSBanCount     int // -1 = not yet loaded
	lastWazuhHighCount int // -1 = not yet loaded

	// navigation (Stage 2): section models are constructed on first visit
	// and then preserved, so switching sections no longer discards screen
	// state (cursor, filters, loaded data).
	initialized map[screenID]bool
	// navStack is the back-stack for esc/b: drill-down navigation pushes,
	// back pops. Lateral moves (tab cycling, palette jumps) do not push.
	navStack []screenID
	// palette is the ctrl+p section jump palette.
	palette PaletteModel
}

// Deps bundles everything the root App model needs. It replaces NewApp's
// former 21 positional parameters, so adding an integration is a one-line
// field addition instead of editing two parameter lists in lockstep.
type Deps struct {
	Client        *api.Client
	Salt          *api.SaltClient
	Nomad         *api.NomadClient
	Prometheus    *api.PrometheusClient
	Loki          *api.LokiClient
	DNS           *api.TechnitiumClient
	StepCA        *api.StepCAClient
	Claude        *api.ClaudeClient
	Matchbox      *api.MatchboxClient
	CrowdSec      *api.CrowdSecClient
	Wazuh         *api.WazuhClient
	TrueNAS       *api.TrueNASClient
	Plex          *api.PlexClient
	HomeAssistant *api.HAClient
	Hermes        *api.HermesClient
	SSHUser       string
	SSHPassword   string
	Defaults      config.DefaultsConfig
	Config        config.Config
	Database      *db.DB
	GuidedSetup   bool
}

func NewApp(d Deps) App {
	a := App{
		client:             d.Client,
		saltClient:         d.Salt,
		nomadClient:        d.Nomad,
		promClient:         d.Prometheus,
		lokiClient:         d.Loki,
		dnsClient:          d.DNS,
		caClient:           d.StepCA,
		claudeClient:       d.Claude,
		matchboxClient:     d.Matchbox,
		csClient:           d.CrowdSec,
		wazuhClient:        d.Wazuh,
		trueNASClient:      d.TrueNAS,
		plexClient:         d.Plex,
		haClient:           d.HomeAssistant,
		hermesClient:       d.Hermes,
		database:           d.Database,
		sshUser:            d.SSHUser,
		sshPassword:        d.SSHPassword,
		defaults:           d.Defaults,
		cfg:                d.Config,
		lastCSBanCount:     -1,
		lastWazuhHighCount: -1,
		nodes:              NewNodesModel(d.Client, d.Salt != nil, d.Nomad != nil, d.Database),
		// Constructed eagerly so FireMatchingRoutes has the stored routes even
		// when the Alerts screen has never been opened.
		alertRoutes:   NewAlertRoutesModel(d.Database),
		claudeOverlay: NewClaudeOverlay(d.Claude),
		initialized:   map[screenID]bool{screenNodes: true, screenAlertRoutes: true},
		palette:       NewPaletteModel(),
	}
	a.loadAppSettings()

	if d.GuidedSetup {
		// Drop straight into the Bootstrap tab after first-run Proxmox setup so
		// the rest of the homelab (Salt, DNS, certs, TrueNAS, Plex, ...) gets
		// walked through instead of leaving it to manual discovery.
		a.screen = screenOrchestrate
		a.orch = NewOrchestrateModel(a.saltClient, a.database, a.cfg.Salt, a.trueNASClient, a.hermesClient, a.cfg,
			a.dnsClient, a.caClient, a.plexClient, a.client)
		a.orch.tab = orchTabBootstrap
		a.orch.notice = "Welcome to argus — let's finish setting up your homelab. Checking service status..."
		a.initialized[screenOrchestrate] = true
	}

	return a
}

// loadAppSettings loads current settings from DB into the App. Called at init and after settings saved.
func (a *App) loadAppSettings() {
	if a.database != nil {
		a.appSettings = a.database.LoadAppSettings()
	}
}

func (a App) Init() tea.Cmd {
	cmds := []tea.Cmd{a.nodes.Init(), a.checkMediaStatusCmd(), a.schedulerTickCmd()}
	if a.screen == screenOrchestrate {
		cmds = append(cmds, a.orch.Init(), a.orch.checkAllServicesCmd())
	}
	return tea.Batch(cmds...)
}

// schedulerTickCmd re-arms the once-a-minute scheduler tick.
func (a App) schedulerTickCmd() tea.Cmd {
	return tea.Tick(time.Minute, func(time.Time) tea.Msg { return schedulerTickMsg{} })
}

// runDueSchedulesCmd fires any maintenance schedules whose run_at has passed.
// Each schedule is advanced (or disabled, for one-shots) before its run starts
// so an overlapping tick cannot fire it twice.
func (a App) runDueSchedulesCmd() tea.Cmd {
	client := a.client
	salt := a.saltClient
	database := a.database
	return func() tea.Msg {
		if database == nil {
			return nil
		}
		due, err := database.DueMaintenanceSchedules(time.Now())
		if err != nil || len(due) == 0 {
			return nil
		}
		var last tea.Msg
		for _, s := range due {
			if err := database.AdvanceMaintenanceSchedule(s, time.Now()); err != nil {
				continue
			}
			var nodeOrder []string
			_ = json.Unmarshal([]byte(s.NodeOrder), &nodeOrder)
			if len(nodeOrder) == 0 {
				continue
			}
			var tf db.MaintenanceTaskFlags
			_ = json.Unmarshal([]byte(s.TaskFlags), &tf)
			runID, err := database.CreateMaintenanceRun(db.MaintenanceRun{
				ScheduleID: s.ID,
				Name:       s.Name + " (scheduled)",
				Status:     "pending",
				NodeOrder:  s.NodeOrder,
				TaskFlags:  s.TaskFlags,
				HAAware:    s.HAAware,
			})
			if err != nil {
				continue
			}
			last = maintenance.Run(client, salt, database, runID, nodeOrder, tf, s.HAAware)
		}
		return last
	}
}

// checkMediaStatusCmd does a lightweight Plex + servarr ping for the nodes-screen badge.
func (a App) checkMediaStatusCmd() tea.Cmd {
	plexClient := a.plexClient
	cfg := a.cfg
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		var plexOnline bool
		if plexClient != nil {
			plexOnline = plexClient.Ping(ctx) == nil
		}

		cfgMap := map[string]config.ServarrAppConfig{
			"sonarr":    cfg.Servarr.Sonarr,
			"radarr":    cfg.Servarr.Radarr,
			"lidarr":    cfg.Servarr.Lidarr,
			"readarr":   cfg.Servarr.Readarr,
			"prowlarr":  cfg.Servarr.Prowlarr,
			"bazarr":    cfg.Servarr.Bazarr,
			"overseerr": cfg.Servarr.Overseerr,
			"tautulli":  cfg.Servarr.Tautulli,
		}
		var services []api.ServarrStatus
		for id, appCfg := range cfgMap {
			if appCfg.URL == "" {
				continue
			}
			client := api.NewServarrClient(appCfg.URL, appCfg.APIKey, id, appCfg.Insecure)
			s := client.FetchStatus(ctx)
			s.AppName = id
			services = append(services, s)
		}
		return mediaStatusMsg{plexOnline: plexOnline, services: services}
	}
}

// sectionRoots returns every top-level section in stable tab order. All
// sections are always present — unconfigured integrations (Salt, Nomad)
// show an inline "not configured" state instead of disappearing, so tab
// positions never shift under the user's muscle memory.
func (a App) sectionRoots() []screenID {
	return []screenID{
		screenNodes, screenSalt, screenOrchestrate, screenBootstrap, screenNomad,
		screenProfiles, screenMetrics, screenServices, screenPXE, screenSecurity,
		screenMaintenance, screenPlex, screenRunbooks, screenAlertRoutes,
		screenLifecycle, screenSettings, screenCredentials,
	}
}

func sectionOf(s screenID) screenID {
	switch s {
	case screenGuests, screenDetail, screenProvision, screenResize:
		return screenNodes
	case screenSaltDetail:
		return screenSalt
	case screenNomadDetail:
		return screenNomad
	case screenServiceNew:
		return screenServices
	default:
		return s
	}
}

// screenCapturesTab reports whether the active screen has a form or text
// input open that uses tab for field navigation, in which case tab must not
// switch sections.
// screenCapturesTab reports whether the active screen has a form, dialog,
// or text input open that owns the keyboard, in which case global keys
// (tab, ctrl+p, ctrl+a, ctrl+c, H) must not fire. The logic lives in each
// screen's own capturesKeys() method — this function only dispatches, so
// adding a form field to a screen never requires editing app.go.
func (a App) screenCapturesTab() bool {
	switch a.screen {
	case screenOrchestrate:
		return a.orch.capturesKeys()
	case screenBootstrap:
		return a.bootstrap.capturesKeys()
	case screenProvision:
		return a.provision.capturesKeys()
	case screenResize:
		return a.resize.capturesKeys()
	case screenGuests:
		return a.guests.capturesKeys()
	case screenDetail:
		return a.detail.capturesKeys()
	case screenSalt:
		return a.salt.capturesKeys()
	case screenSaltDetail:
		return a.saltDetail.capturesKeys()
	case screenNomad:
		return a.nomad.capturesKeys()
	case screenPlex:
		return a.plex.capturesKeys()
	case screenProfiles:
		return a.profiles.capturesKeys()
	case screenCredentials:
		return a.credentials.capturesKeys()
	case screenMetrics:
		return a.metrics.capturesKeys()
	case screenServices:
		return a.services.capturesKeys()
	case screenServiceNew:
		return a.serviceNew.capturesKeys()
	case screenPXE:
		return a.pxe.capturesKeys()
	case screenSecurity:
		return a.security.capturesKeys()
	case screenSettings:
		return a.settings.capturesKeys()
	case screenMaintenance:
		return a.maintenance.capturesKeys()
	case screenRunbooks:
		return a.runbooks.capturesKeys()
	case screenAlertRoutes:
		return a.alertRoutes.capturesKeys()
	case screenLifecycle:
		return a.lifecycle.capturesKeys()
	}
	return false
}

// paletteEntries builds the ctrl+p jump list in stable section order,
// annotating integrations that are not configured yet.
func (a App) paletteEntries() []paletteEntry {
	hint := func(configured bool) string {
		if configured {
			return ""
		}
		return "not configured"
	}
	return []paletteEntry{
		{label: "Proxmox — nodes & guests", screen: screenNodes},
		{label: "Salt — minions", screen: screenSalt, hint: hint(a.saltClient != nil)},
		{label: "Orch — keys, pending, pillar, bootstrap", screen: screenOrchestrate},
		{label: "Platform — bootstrap installer and formulas", screen: screenBootstrap},
		{label: "Nomad — jobs", screen: screenNomad, hint: hint(a.nomadClient != nil)},
		{label: "Profiles — cloud-init & salt", screen: screenProfiles},
		{label: "Metrics — Prometheus, history, Loki", screen: screenMetrics},
		{label: "Services — health, DNS, certs, TrueNAS, HA", screen: screenServices},
		{label: "PXE — Matchbox profiles & spawn", screen: screenPXE},
		{label: "Security — CrowdSec, Wazuh, scans", screen: screenSecurity},
		{label: "Maintenance — runs & schedules", screen: screenMaintenance},
		{label: "Plex — libraries & servarr", screen: screenPlex},
		{label: "Runbooks", screen: screenRunbooks},
		{label: "Alerts — alert routes", screen: screenAlertRoutes},
		{label: "Lifecycle — VM policies", screen: screenLifecycle},
		{label: "Settings", screen: screenSettings},
		{label: "Keys — credentials", screen: screenCredentials},
	}
}

// navigate sets the active screen. When push is true (drill-down), the
// current screen is pushed onto the back-stack so esc/b returns to it.
// Lateral moves (tab cycling, palette jumps, shortcut jumps) pass push=false.
func (a *App) navigate(to screenID, push bool) {
	if push && a.screen != to {
		a.navStack = append(a.navStack, a.screen)
		if len(a.navStack) > 32 {
			a.navStack = a.navStack[len(a.navStack)-32:]
		}
	}
	a.screen = to
}

// switchSection moves to a section root. The section's model is constructed
// on FIRST visit only; afterwards the model — and all its state (cursor,
// filters, loaded data, open tabs) — is preserved across section switches.
// Init commands run only on first construction. Unconfigured integrations
// (Salt, Nomad) still get their screen, showing a "not configured" state.
func (a App) switchSection(next screenID) (App, tea.Cmd) {
	if a.initialized == nil {
		a.initialized = map[screenID]bool{}
	}
	first := !a.initialized[next]
	var cmd tea.Cmd
	if first {
		switch next {
		case screenSalt:
			a.salt = NewSaltModel(a.saltClient, a.cfg)
			a.salt.width, a.salt.height = a.width, a.height
			if a.saltClient != nil {
				cmd = a.salt.Init()
			}
		case screenOrchestrate:
			a.orch = NewOrchestrateModel(a.saltClient, a.database, a.cfg.Salt, a.trueNASClient, a.hermesClient, a.cfg,
				a.dnsClient, a.caClient, a.plexClient, a.client)
			a.orch.width, a.orch.height = a.width, a.height
			cmd = a.orch.Init()
		case screenBootstrap:
			a.bootstrap = NewBootstrapModel(a.client, a.saltClient, a.database, a.cfg, a.sshPassword)
			a.bootstrap.width, a.bootstrap.height = a.width, a.height
			cmd = a.bootstrap.Init()
		case screenNomad:
			a.nomad = NewNomadModel(a.nomadClient, a.database)
			a.nomad.width, a.nomad.height = a.width, a.height
			if a.nomadClient != nil {
				cmd = a.nomad.Init()
			}
		case screenCredentials:
			a.credentials = NewCredentialsModel(a.database, a.cfg)
			a.credentials.width, a.credentials.height = a.width, a.height
			cmd = a.credentials.Init()
		case screenProfiles:
			a.profiles = NewProfilesModel(a.database)
			a.profiles.width, a.profiles.height = a.width, a.height
			cmd = a.profiles.Init()
		case screenMetrics:
			a.metrics = NewMetricsModel(a.database, a.promClient, a.lokiClient, a.cfg)
			a.metrics.width, a.metrics.height = a.width, a.height
			cmd = a.metrics.Init()
		case screenServices:
			a.services = NewServicesModel(a.dnsClient, a.caClient, a.trueNASClient, a.haClient, a.database, a.cfg, a.appSettings, a.saltClient)
			a.services.width, a.services.height = a.width, a.height
			cmd = a.services.Init()
		case screenPXE:
			a.pxe = NewPXEModel(a.matchboxClient, a.client, a.database)
			a.pxe.width, a.pxe.height = a.width, a.height
			cmd = a.pxe.Init()
		case screenSecurity:
			a.security = NewSecurityModel(a.csClient, a.wazuhClient, a.client, a.database, a.appSettings)
			a.security.width, a.security.height = a.width, a.height
			cmd = a.security.Init()
		case screenSettings:
			a.settings = NewSettingsModel(a.database)
			a.settings.width, a.settings.height = a.width, a.height
			cmd = a.settings.Init()
		case screenMaintenance:
			a.maintenance = NewMaintenanceModel(a.client, a.saltClient, a.database)
			a.maintenance.width, a.maintenance.height = a.width, a.height
			cmd = a.maintenance.Init()
		case screenPlex:
			a.plex = NewPlexModel(a.plexClient, a.client, a.trueNASClient, a.database, a.cfg)
			a.plex.width, a.plex.height = a.width, a.height
			cmd = a.plex.Init()
		case screenRunbooks:
			a.runbooks = NewRunbooksModel(a.database, a.saltClient)
			a.runbooks.width, a.runbooks.height = a.width, a.height
			cmd = a.runbooks.Init()
		case screenAlertRoutes:
			// constructed eagerly in NewApp so FireMatchingRoutes always
			// has the stored routes.
		case screenLifecycle:
			a.lifecycle = NewLifecycleModel(a.database, a.client)
			a.lifecycle.width, a.lifecycle.height = a.width, a.height
			cmd = a.lifecycle.Init()
		case screenNodes:
			a.nodes = NewNodesModel(a.client, a.saltClient != nil, a.nomadClient != nil, a.database)
			a.nodes.width, a.nodes.height = a.width, a.height
			cmd = a.nodes.Init()
		}
		a.initialized[next] = true
	}
	a.navigate(next, false)
	return a, cmd
}

func (a App) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		a.width, a.height = msg.Width, msg.Height
		a.nodes.width, a.nodes.height = msg.Width, msg.Height
		a.guests.width, a.guests.height = msg.Width, msg.Height
		a.detail.width, a.detail.height = msg.Width, msg.Height
		a.salt.width, a.salt.height = msg.Width, msg.Height
		a.saltDetail.width, a.saltDetail.height = msg.Width, msg.Height
		a.orch.width, a.orch.height = msg.Width, msg.Height
		a.bootstrap.width, a.bootstrap.height = msg.Width, msg.Height
		a.nomad.width, a.nomad.height = msg.Width, msg.Height
		a.nomadDetail.width, a.nomadDetail.height = msg.Width, msg.Height
		a.provision.width, a.provision.height = msg.Width, msg.Height
		a.credentials.width, a.credentials.height = msg.Width, msg.Height
		a.profiles.width, a.profiles.height = msg.Width, msg.Height
		a.metrics.width, a.metrics.height = msg.Width, msg.Height
		a.services.width, a.services.height = msg.Width, msg.Height
		a.serviceNew.width, a.serviceNew.height = msg.Width, msg.Height
		a.resize.width, a.resize.height = msg.Width, msg.Height
		a.pxe.width, a.pxe.height = msg.Width, msg.Height
		a.security.width, a.security.height = msg.Width, msg.Height
		a.settings.width, a.settings.height = msg.Width, msg.Height
		a.maintenance.width, a.maintenance.height = msg.Width, msg.Height
		a.plex.width, a.plex.height = msg.Width, msg.Height
		a.runbooks.width, a.runbooks.height = msg.Width, msg.Height
		a.alertRoutes.width, a.alertRoutes.height = msg.Width, msg.Height
		a.lifecycle.width, a.lifecycle.height = msg.Width, msg.Height
		a.claudeOverlay.width, a.claudeOverlay.height = msg.Width, msg.Height
		return a, nil

	case vmKeySavedMsg:
		// The Keys screen generated/imported/cleared the cloud-init SSH key and
		// already persisted it. Root owns the outcome: a.cfg and a.defaults are
		// what the next provisioning form reads, so leaving them stale would
		// hand a VM the previous key. On failure the old config stays as-is.
		a.credentials.vmKeySaving = false
		if msg.err != nil {
			a.credentials.err = msg.err
			return a, nil
		}
		a.cfg = msg.cfg
		a.defaults = msg.cfg.Defaults
		a.credentials.cfg = msg.cfg
		a.credentials.err = nil
		a.credentials.notice = msg.notice
		return a, nil

	case nodeSelectedMsg:
		a.navigate(screenGuests, true)
		a.guests = NewGuestsModel(a.client, msg.node, a.sshUser, a.sshPassword, a.database)
		a.guests.width, a.guests.height = a.width, a.height
		return a, a.guests.Init()

	case guestSelectedMsg:
		a.navigate(screenDetail, true)
		a.detail = NewDetailModel(a.client, a.saltClient, msg.guest, a.sshUser, a.sshPassword, a.defaults.BackupStorage)
		a.detail.width, a.detail.height = a.width, a.height
		return a, a.detail.Init()

	case openSaltMsg:
		return a.switchSection(screenSalt)

	case openOrchestrateMsg:
		return a.switchSection(screenOrchestrate)

	case orchReloadClientMsg:
		// A bootstrap service was just provisioned and its URL written to config.toml.
		// Rebuild the specific API client and refresh the live orch model copy.
		a.cfg = msg.updatedCfg
		var (
			newSalt    *api.SaltClient
			newDNS     *api.TechnitiumClient
			newCA      *api.StepCAClient
			newTrueNAS *api.TrueNASClient
			newHermes  *api.HermesClient
		)
		switch msg.id {
		case "salt_master":
			if sc, err := api.NewSaltClient(a.cfg.Salt); err == nil {
				a.saltClient = sc
				newSalt = sc
			}
		case "dns":
			newDNS = api.NewTechnitiumClient(a.cfg.Technitium)
			a.dnsClient = newDNS
		case "certs":
			newCA = api.NewStepCAClient(a.cfg.StepCA)
			a.caClient = newCA
		case "truenas":
			newTrueNAS = api.NewTrueNASClient(a.cfg.TrueNAS.URL, a.cfg.TrueNAS.APIKey, a.cfg.TrueNAS.Insecure)
			a.trueNASClient = newTrueNAS
		case "hermes":
			if a.cfg.Hermes.URL != "" {
				newHermes = api.NewHermesClient(a.cfg.Hermes.URL, a.cfg.Hermes.APIKey, a.cfg.Hermes.Insecure)
				a.hermesClient = newHermes
			}
		}
		a.orch = a.orch.ReloadConfig(a.cfg, newSalt, newDNS, newCA, newTrueNAS, newHermes)
		return a, a.orch.checkSvcCmd(msg.id)

	case minionSelectedMsg:
		a.navigate(screenSaltDetail, true)
		a.saltDetail = NewSaltDetailModel(a.saltClient, msg.minion, a.database)
		a.saltDetail.width, a.saltDetail.height = a.width, a.height
		return a, a.saltDetail.Init()

	case saltSetupDoneMsg:
		// Guided Salt setup succeeded: config file + Keychain are
		// written. Rebuild the salt client and refresh every model
		// holding one so the whole stack picks up the new connection.
		if a.initialized == nil {
			a.initialized = map[screenID]bool{}
		}
		a.cfg = msg.updatedCfg
		gkr.Overlay(&a.cfg.Salt.Password, gkr.KeySaltPassword)
		if sc, err := api.NewSaltClient(a.cfg.Salt); err == nil {
			a.saltClient = sc
		}
		// Salt screen: recreate immediately (we navigate there).
		a.salt = NewSaltModel(a.saltClient, a.cfg)
		a.salt.width, a.salt.height = a.width, a.height
		a.initialized[screenSalt] = true
		// Orch keeps its checklist state — reload clients in place.
		a.orch = a.orch.ReloadConfig(a.cfg, a.saltClient, nil, nil, nil, nil)
		// Models with heavy cached state are recreated on next visit.
		delete(a.initialized, screenMaintenance)
		delete(a.initialized, screenBootstrap)
		delete(a.initialized, screenServices)
		a.navigate(screenSalt, false)
		return a, a.salt.Init()

	case hermesSetupDoneMsg:
		// Guided Hermes setup succeeded: config + Keychain written.
		// Rebuild the client and refresh the Orch model in place.
		a.cfg = msg.updatedCfg
		gkr.Overlay(&a.cfg.Hermes.APIKey, gkr.KeyHermesAPIKey)
		var newHermes *api.HermesClient
		if a.cfg.Hermes.URL != "" {
			newHermes = api.NewHermesClient(a.cfg.Hermes.URL, a.cfg.Hermes.APIKey, a.cfg.Hermes.Insecure)
			a.hermesClient = newHermes
		}
		a.orch = a.orch.ReloadConfig(a.cfg, nil, nil, nil, nil, newHermes)
		// Re-check the hermes service so the checklist reflects the new config.
		return a, a.orch.checkSvcCmd("hermes")

	case openNomadMsg:
		return a.switchSection(screenNomad)

	case nomadJobSelectedMsg:
		a.navigate(screenNomadDetail, true)
		a.nomadDetail = NewNomadDetailModel(a.nomadClient, msg.job, a.database)
		a.nomadDetail.width, a.nomadDetail.height = a.width, a.height
		return a, a.nomadDetail.Init()

	case openProvisionMsg:
		a.navigate(screenProvision, true)
		a.provision = NewProvisionModel(a.client, msg.node, a.defaults, a.database, a.dnsClient, a.cfg.Globals.Domain)
		a.provision.width, a.provision.height = a.width, a.height
		return a, a.provision.Init()

	case openCredentialsMsg:
		return a.switchSection(screenCredentials)

	case openProfilesMsg:
		return a.switchSection(screenProfiles)

	case openMetricsMsg:
		return a.switchSection(screenMetrics)

	case openServicesMsg:
		return a.switchSection(screenServices)

	case openPXEMsg:
		return a.switchSection(screenPXE)

	case openSecurityMsg:
		return a.switchSection(screenSecurity)

	case openSettingsMsg:
		return a.switchSection(screenSettings)

	case openMaintenanceMsg:
		return a.switchSection(screenMaintenance)

	case openPlexMsg:
		return a.switchSection(screenPlex)

	case openRunbooksMsg:
		return a.switchSection(screenRunbooks)

	case openAlertRoutesMsg:
		return a.switchSection(screenAlertRoutes)

	case openLifecycleMsg:
		return a.switchSection(screenLifecycle)

	case saltPollTickMsg, saltPollResultMsg:
		// A highstate poll must reach whichever SaltModel/SaltDetailModel
		// actually started it, not just whichever screen is active — the
		// user can navigate away from Salt while a poll is still in
		// flight. Forward to both; each model's own polling-map ownership
		// guard ignores JIDs it didn't start.
		var saltCmd, saltDetailCmd tea.Cmd
		a.salt, saltCmd = a.salt.Update(msg)
		a.saltDetail, saltDetailCmd = a.saltDetail.Update(msg)
		return a, tea.Batch(saltCmd, saltDetailCmd)

	case maintRunDoneMsg:
		// Intercepted here (not left to the screen-scoped fallback dispatch
		// below) so a run's completion is never silently dropped when the
		// user has navigated away from Maintenance — a run can take hours,
		// and without this the model's run list/notice would go stale until
		// the user happens to revisit the screen and press R.
		var maintCmd tea.Cmd
		a.maintenance, maintCmd = a.maintenance.Update(msg)
		if msg.Err != nil {
			fireCmd := a.alertRoutes.FireMatchingRoutes("maintenance", "high")
			return a, tea.Batch(maintCmd, fireCmd)
		}
		return a, maintCmd

	case crowdSecLoadedMsg:
		var secCmd tea.Cmd
		a.security, secCmd = a.security.Update(msg)
		if msg.err == nil {
			banCount := 0
			for _, d := range msg.decisions {
				if d.Type == "ban" {
					banCount++
				}
			}
			if a.lastCSBanCount >= 0 && banCount > a.lastCSBanCount {
				fireCmd := a.alertRoutes.FireMatchingRoutes("crowdsec", "high")
				a.lastCSBanCount = banCount
				return a, tea.Batch(secCmd, fireCmd)
			}
			a.lastCSBanCount = banCount
		}
		return a, secCmd

	case wazuhLoadedMsg:
		var secCmd tea.Cmd
		a.security, secCmd = a.security.Update(msg)
		if msg.err == nil {
			highCount := 0
			sev := "high"
			for _, al := range msg.alerts {
				if al.Rule.Level >= a.appSettings.WazuhHighLevel {
					highCount++
				}
				if al.Rule.Level >= a.appSettings.WazuhCriticalLevel {
					sev = "critical"
				}
			}
			if a.lastWazuhHighCount >= 0 && highCount > a.lastWazuhHighCount {
				fireCmd := a.alertRoutes.FireMatchingRoutes("wazuh", sev)
				a.lastWazuhHighCount = highCount
				return a, tea.Batch(secCmd, fireCmd)
			}
			a.lastWazuhHighCount = highCount
		}
		return a, secCmd

	case claudeOverlayMsg:
		a.claudeOverlay = a.claudeOverlay.Open(a.currentContext())
		return a, a.claudeOverlay.Init()

	case claudeResponseMsg:
		var cmd tea.Cmd
		a.claudeOverlay, cmd = a.claudeOverlay.Update(msg)
		return a, cmd

	case mediaStatusMsg:
		online := msg.plexOnline
		a.mediaBadgePlex = &online
		a.mediaBadgeServices = msg.services
		return a, nil

	case schedulerTickMsg:
		// Also refresh the nodes-screen Plex/servarr badge here — it was
		// previously only ever computed once at startup (App.Init), so an
		// outage after launch would show green forever.
		return a, tea.Batch(a.runDueSchedulesCmd(), a.schedulerTickCmd(), a.checkMediaStatusCmd())

	case settingsSavedMsg:
		// Reload app settings and push to any active sub-models that hold a copy.
		a.loadAppSettings()
		a.security.appSettings = a.appSettings
		a.services.appSettings = a.appSettings

	case openResizeMsg:
		a.navigate(screenResize, true)
		a.resize = NewResizeModel(a.client, a.claudeClient, msg.node, msg.guests, a.database)
		a.resize.width, a.resize.height = a.width, a.height
		return a, a.resize.Init()

	case paletteJumpMsg:
		// Section chosen in the ctrl+p palette (the palette closes itself).
		return a.switchSection(msg.screen)

	case openServiceNewMsg:
		// The Services screen asked for the new-service wizard.
		a.navigate(screenServiceNew, true)
		a.serviceNew = NewServiceNewModel(a.client, a.saltClient, a.database, a.cfg, a.sshPassword)
		a.serviceNew.width, a.serviceNew.height = a.width, a.height
		return a, a.serviceNew.Init()

	case serviceCreatedMsg:
		// The wizard applied a stack successfully: return to where the user
		// came from (the Services screen) and reload the registry so the new
		// endpoints are visible immediately.
		if n := len(a.navStack); n > 0 {
			prev := a.navStack[n-1]
			a.navStack = a.navStack[:n-1]
			a.screen = prev
		} else {
			a.screen = screenServices
		}
		var cmd tea.Cmd
		a.services, cmd = a.services.Update(svcReloadMsg{})
		return a, cmd

	case backMsg:
		// Pop the back-stack first: drill-down navigation (nodes → guests →
		// detail, minion → detail, …) pushes, so esc/b returns to where the
		// user actually came from instead of always dumping to Nodes.
		if n := len(a.navStack); n > 0 {
			prev := a.navStack[n-1]
			a.navStack = a.navStack[:n-1]
			a.screen = prev
			return a, nil
		}
		// Fallback when the stack is empty (e.g. straight after launch).
		switch a.screen {
		case screenGuests, screenSalt, screenOrchestrate, screenBootstrap, screenNomad, screenCredentials, screenProfiles,
			screenMetrics, screenServices, screenPXE, screenSecurity, screenSettings,
			screenMaintenance, screenPlex, screenRunbooks, screenAlertRoutes, screenLifecycle:
			a.screen = screenNodes
		case screenResize:
			a.screen = screenGuests
		case screenDetail:
			a.screen = screenGuests
		case screenSaltDetail:
			a.screen = screenSalt
		case screenNomadDetail:
			a.screen = screenNomad
		case screenProvision:
			a.screen = screenGuests
		}
		return a, nil

	case tea.KeyMsg:
		// The section palette owns the keyboard while open.
		if a.palette.visible {
			if msg.String() == "ctrl+c" {
				return a, tea.Quit
			}
			var pCmd tea.Cmd
			a.palette, pCmd = a.palette.Update(msg)
			return a, pCmd
		}
		// Global keys must not fire while a form, dialog, or text input owns
		// the keyboard: ctrl+a is emacs start-of-line in every text field,
		// and ctrl+c mid-form would discard everything entered so far.
		capturesKeys := a.screenCapturesTab()
		if msg.String() == "ctrl+c" && !capturesKeys {
			return a, tea.Quit
		}
		// ctrl+p opens the section palette: direct jump to any of the
		// sections instead of tab-cycling through all of them.
		if msg.String() == "ctrl+p" && !capturesKeys {
			var pCmd tea.Cmd
			a.palette, pCmd = a.palette.Open(a.paletteEntries())
			return a, pCmd
		}
		// Global Claude overlay toggle
		if msg.String() == "ctrl+a" && a.claudeClient != nil && !capturesKeys {
			if a.claudeOverlay.visible {
				a.claudeOverlay = a.claudeOverlay.Close()
			} else {
				a.claudeOverlay = a.claudeOverlay.Open(a.currentContext())
				return a, a.claudeOverlay.Init()
			}
			return a, nil
		}
		// If overlay visible, send keys there
		if a.claudeOverlay.visible {
			var oCmd tea.Cmd
			a.claudeOverlay, oCmd = a.claudeOverlay.Update(msg)
			return a, oCmd
		}
		// Help overlay: swallow everything except the close keys.
		if a.helpVisible {
			switch msg.String() {
			case "H", "?", "esc", "q", "enter":
				a.helpVisible = false
			}
			return a, nil
		}
		// H opens context-sensitive help, but only when no form/dialog owns
		// the keyboard (otherwise H is just a character the user is typing).
		if msg.String() == "H" && !a.screenCapturesTab() {
			a.helpVisible = true
			return a, nil
		}
		cur := sectionOf(a.screen)
		if msg.String() == "tab" || msg.String() == "shift+tab" {
			if !a.screenCapturesTab() {
				roots := a.sectionRoots()
				idx := 0
				for i, r := range roots {
					if r == cur {
						idx = i
						break
					}
				}
				var next int
				if msg.String() == "tab" {
					next = (idx + 1) % len(roots)
				} else {
					next = (idx - 1 + len(roots)) % len(roots)
				}
				if roots[next] != cur {
					return a.switchSection(roots[next])
				}
				return a, nil
			}
		}
	}

	var cmd tea.Cmd
	switch a.screen {
	case screenNodes:
		a.nodes, cmd = a.nodes.Update(msg)
	case screenGuests:
		a.guests, cmd = a.guests.Update(msg)
	case screenDetail:
		a.detail, cmd = a.detail.Update(msg)
	case screenSalt:
		a.salt, cmd = a.salt.Update(msg)
	case screenSaltDetail:
		a.saltDetail, cmd = a.saltDetail.Update(msg)
	case screenOrchestrate:
		a.orch, cmd = a.orch.Update(msg)
	case screenBootstrap:
		a.bootstrap, cmd = a.bootstrap.Update(msg)
	case screenNomad:
		a.nomad, cmd = a.nomad.Update(msg)
	case screenNomadDetail:
		a.nomadDetail, cmd = a.nomadDetail.Update(msg)
	case screenProvision:
		a.provision, cmd = a.provision.Update(msg)
	case screenCredentials:
		a.credentials, cmd = a.credentials.Update(msg)
	case screenProfiles:
		a.profiles, cmd = a.profiles.Update(msg)
	case screenMetrics:
		a.metrics, cmd = a.metrics.Update(msg)
	case screenServices:
		a.services, cmd = a.services.Update(msg)
	case screenServiceNew:
		a.serviceNew, cmd = a.serviceNew.Update(msg)
	case screenResize:
		a.resize, cmd = a.resize.Update(msg)
	case screenPXE:
		a.pxe, cmd = a.pxe.Update(msg)
	case screenSecurity:
		a.security, cmd = a.security.Update(msg)
	case screenSettings:
		a.settings, cmd = a.settings.Update(msg)
	case screenMaintenance:
		a.maintenance, cmd = a.maintenance.Update(msg)
	case screenPlex:
		a.plex, cmd = a.plex.Update(msg)
	case screenRunbooks:
		a.runbooks, cmd = a.runbooks.Update(msg)
	case screenAlertRoutes:
		a.alertRoutes, cmd = a.alertRoutes.Update(msg)
	case screenLifecycle:
		a.lifecycle, cmd = a.lifecycle.Update(msg)
	}

	// Claude overlay receives updates regardless of screen if visible
	if a.claudeOverlay.visible {
		var oCmd tea.Cmd
		a.claudeOverlay, oCmd = a.claudeOverlay.Update(msg)
		if oCmd != nil {
			cmd = tea.Batch(cmd, oCmd)
		}
	}

	return a, cmd
}

func (a App) tabBar() string {
	type tabEntry struct {
		label        string
		screen       screenID
		unconfigured bool
	}
	// Stable order, always all sections: unconfigured integrations render
	// dimmed instead of disappearing, so tab positions never shift.
	entries := []tabEntry{
		{"Proxmox", screenNodes, false},
		{"Salt", screenSalt, a.saltClient == nil},
		{"Orch", screenOrchestrate, false},
		{"Platform", screenBootstrap, false},
		{"Nomad", screenNomad, a.nomadClient == nil},
		{"Profiles", screenProfiles, false},
		{"Metrics", screenMetrics, false},
		{"Services", screenServices, false},
		{"PXE", screenPXE, false},
		{"Security", screenSecurity, false},
		{"Maintenance", screenMaintenance, false},
		{"Plex", screenPlex, false},
		{"Runbooks", screenRunbooks, false},
		{"Alerts", screenAlertRoutes, false},
		{"Lifecycle", screenLifecycle, false},
		{"Settings", screenSettings, false},
		{"Keys", screenCredentials, false},
	}

	cur := sectionOf(a.screen)
	var parts []string
	for _, t := range entries {
		label := " " + t.label + " "
		switch {
		case t.screen == cur:
			parts = append(parts, styleTabActive.Render("▸"+label))
		case t.unconfigured:
			parts = append(parts, styleDim.Render(" "+label))
		default:
			parts = append(parts, styleTabInactive.Render(" "+label))
		}
	}

	maxw := max(a.width, 40)
	sep := styleDim.Render("│")
	var lines []string
	line, lineW := "", 0
	for _, p := range parts {
		w := lipgloss.Width(p)
		if lineW > 0 && lineW+1+w > maxw {
			lines = append(lines, line)
			line, lineW = "", 0
		}
		if lineW > 0 {
			line += sep
			lineW++
		}
		line += p
		lineW += w
	}
	hint := styleDim.Render(" tab/shift+tab sections · ctrl+p jump · H help")
	if lineW+2+lipgloss.Width(hint) <= maxw {
		line += "  " + hint
	}
	lines = append(lines, line)
	return strings.Join(lines, "\n") + "\n" + styleDim.Render(strings.Repeat("─", maxw)) + "\n"
}

// helpLines returns the key bindings shown by the H help overlay. Global
// bindings come first, then the screen-specific entries from screenHelp
// (ui/help.go) — the single source of truth, keyed by the actual screen so
// drill-down screens get their own help. Conditional entries (Salt/Nomad
// shortcuts, Claude) are appended only when the integration is configured.
func (a App) helpLines() []string {
	lines := formatHelpEntries(globalHelp)
	lines = append(lines, fmt.Sprintf("%-18s%s", "H / q / ? / esc", "close this help"))
	lines = append(lines, formatHelpEntries(screenHelp[a.screen])...)
	if a.screen == screenNodes {
		if a.saltClient != nil {
			lines = append(lines, fmt.Sprintf("%-18s%s", "m", "salt minions"))
		}
		if a.nomadClient != nil {
			lines = append(lines, fmt.Sprintf("%-18s%s", "n", "nomad jobs"))
		}
	}
	if a.claudeClient != nil {
		lines = append(lines, fmt.Sprintf("%-18s%s", "ctrl+a", "ask Claude about the current screen"))
	}
	return lines
}

func (a App) View() string {
	content := ""
	switch a.screen {
	case screenNodes:
		content = a.nodes.View() + a.mediaBadgeBanner()
	case screenGuests:
		content = a.guests.View()
	case screenDetail:
		content = a.detail.View()
	case screenSalt:
		content = a.salt.View()
	case screenSaltDetail:
		content = a.saltDetail.View()
	case screenOrchestrate:
		content = a.orch.View()
	case screenBootstrap:
		content = a.bootstrap.View()
	case screenNomad:
		content = a.nomad.View()
	case screenNomadDetail:
		content = a.nomadDetail.View()
	case screenProvision:
		content = a.provision.View()
	case screenCredentials:
		content = a.credentials.View()
	case screenProfiles:
		content = a.profiles.View()
	case screenMetrics:
		content = a.metrics.View()
	case screenServices:
		content = a.services.View()
	case screenServiceNew:
		content = a.serviceNew.View()
	case screenResize:
		content = a.resize.View()
	case screenPXE:
		content = a.pxe.View()
	case screenSecurity:
		content = a.security.View()
	case screenSettings:
		content = a.settings.View()
	case screenMaintenance:
		content = a.maintenance.View()
	case screenPlex:
		content = a.plex.View()
	case screenRunbooks:
		content = a.runbooks.View()
	case screenAlertRoutes:
		content = a.alertRoutes.View()
	case screenLifecycle:
		content = a.lifecycle.View()
	}

	view := a.tabBar() + content
	if a.width > 0 {
		view = lipgloss.NewStyle().MaxWidth(a.width).Render(view)
	}
	if a.helpVisible {
		w := a.width
		if w <= 0 {
			w = 80
		}
		view = a.tabBar() + renderHelpOverlay("argus — key bindings", a.helpLines(), w, a.height)
	}
	if a.palette.visible {
		view = a.tabBar() + "\n" + a.palette.View(a.width, a.height)
	}
	if a.claudeOverlay.visible {
		view = a.claudeOverlay.renderOver(view, a.width, a.height)
	}
	return view
}

// mediaBadgeBanner returns a one-line service status banner for the nodes screen.
// Shows badges for Plex and any configured servarr services.
func (a App) mediaBadgeBanner() string {
	// If no media services configured at all, show nothing
	hasAny := a.plexClient != nil || len(a.mediaBadgeServices) > 0
	if !hasAny && a.mediaBadgePlex == nil {
		return ""
	}

	var parts []string

	// Plex badge
	if a.plexClient != nil {
		if a.mediaBadgePlex == nil {
			parts = append(parts, styleDim.Render("● Plex …"))
		} else if *a.mediaBadgePlex {
			parts = append(parts, styleRunning.Render("● Plex"))
		} else {
			parts = append(parts, styleStopped.Render("● Plex"))
		}
	}

	// Servarr badges
	for _, svc := range a.mediaBadgeServices {
		name := svc.AppName
		if svc.Online {
			badge := styleRunning.Render("● " + name)
			if len(svc.Health) > 0 {
				badge += stylePaused.Render(fmt.Sprintf("⚠%d", len(svc.Health)))
			}
			parts = append(parts, badge)
		} else {
			parts = append(parts, styleStopped.Render("● "+name))
		}
	}

	if len(parts) == 0 {
		return ""
	}
	return "\n  " + styleDim.Render("Media: ") + strings.Join(parts, styleDim.Render("  ")) + "\n"
}

// currentContext returns a short summary of the current screen state for the Claude overlay.
func (a App) currentContext() string {
	switch a.screen {
	case screenNodes:
		return fmt.Sprintf("Viewing %d Proxmox nodes", len(a.nodes.nodes))
	case screenGuests:
		return fmt.Sprintf("Viewing guests on node %s (%d total)", a.guests.node.Name, len(a.guests.guests))
	case screenDetail:
		return fmt.Sprintf("Guest detail: %s (VMID %d, status: %s)", a.detail.guest.Name, a.detail.guest.VMID, a.detail.guest.Status)
	case screenSalt:
		return fmt.Sprintf("Salt minions: %d total", len(a.salt.minions))
	case screenBootstrap:
		return "Bootstrap: platform readiness and formula registry"
	case screenNomad:
		return fmt.Sprintf("Nomad jobs: %d total", len(a.nomad.jobs))
	case screenMetrics:
		return "Viewing cluster metrics and Prometheus data"
	case screenServices:
		return fmt.Sprintf("Services: %d tracked", len(a.services.services))
	case screenSecurity:
		return "Viewing security — CrowdSec, Wazuh, port scan, CVE"
	case screenMaintenance:
		return "Viewing maintenance schedules and runs"
	case screenRunbooks:
		return fmt.Sprintf("Runbooks: %d defined", len(a.runbooks.runbooks))
	default:
		return "argus homelab dashboard"
	}
}
