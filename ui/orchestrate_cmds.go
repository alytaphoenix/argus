package ui

import (
	"context"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
	"github.com/alytaphoenix/argus/wiring"
)

// ── Commands ─────────────────────────────────────────────────────────────────
// All tea.Cmd producers and async service-check/provision logic for the
// Orchestrate screen. The model, Update, and key handlers live in
// orchestrate.go; discovery/matching helpers in orchestrate_discover.go;
// rendering in orchestrate_view.go.

func (m OrchestrateModel) keyPollTickCmd() tea.Cmd {
	return tea.Tick(30*time.Second, func(time.Time) tea.Msg { return orchKeyTickMsg{} })
}

func (m OrchestrateModel) loadKeysCmd() tea.Cmd {
	client := m.saltClient
	return func() tea.Msg {
		if client == nil {
			return orchKeysLoadedMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		keys, err := client.ListKeys(ctx)
		return orchKeysLoadedMsg{keys: keys, err: err}
	}
}

func (m OrchestrateModel) loadPendingCmd() tea.Cmd {
	database := m.database
	return func() tea.Msg {
		if database == nil {
			return orchPendingLoadedMsg{}
		}
		vms, err := database.PendingSaltVMs()
		return orchPendingLoadedMsg{vms: vms, err: err}
	}
}

func (m OrchestrateModel) loadPillarCmd() tea.Cmd {
	database := m.database
	return func() tea.Msg {
		if database == nil {
			return orchPillarLoadedMsg{}
		}
		entries, err := database.ClusterPillar()
		return orchPillarLoadedMsg{entries: entries, err: err}
	}
}

func (m OrchestrateModel) applyKeyActionCmd(action, minion, profileName string, vmid int) tea.Cmd {
	saltClient := m.saltClient
	database := m.database
	saltCfg := m.saltCfg
	dnsClient := m.dnsClient
	domain := m.cfg.Globals.Domain
	cfg := m.cfg
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()

		if action == "accept" {
			if err := saltClient.AcceptKey(ctx, minion); err != nil {
				return orchAcceptDoneMsg{minion: minion, action: action, err: err}
			}
		} else {
			if err := saltClient.RejectKey(ctx, minion); err != nil {
				return orchAcceptDoneMsg{minion: minion, action: action, err: err}
			}
			return orchAcceptDoneMsg{minion: minion, action: action}
		}

		// Key accepted — best-effort DNS A-record from provisioned_vms IP lookup.
		if dnsClient != nil && domain != "" && database != nil {
			if vms, err := database.ProvisionedVMs(); err == nil {
				for _, vm := range vms {
					if strings.EqualFold(vm.Name, minion) && vm.VMIP != "" {
						aCtx, aCancel := context.WithTimeout(context.Background(), 10*time.Second)
						_ = dnsClient.AddRecord(aCtx, api.DNSAddOptions{
							Zone:      domain,
							Domain:    minion + "." + domain,
							Type:      "A",
							IPAddress: vm.VMIP,
							Overwrite: true,
						})
						aCancel()
						break
					}
				}
			}
		}

		// After accepting: apply profile if matched.
		if profileName == "" || database == nil {
			return orchAcceptDoneMsg{minion: minion, action: action}
		}
		failed := applySaltProfile(ctx, saltClient, database, saltCfg, minion, profileName, vmid)
		if len(failed) == 0 {
			// The node is now managed; refresh DNS/Traefik/certs for any
			// services registered against it.
			autoWireServices(ctx, saltClient, database, &cfg)
		}
		return orchAcceptDoneMsg{minion: minion, action: action, failedStates: failed}
	}
}

// autoWireServices re-applies the service pillar after a provisioned node
// becomes managed. It is best-effort: a wiring failure must not turn a
// successful Salt apply into an acceptance failure.
func autoWireServices(ctx context.Context, saltClient *api.SaltClient, database *db.DB, cfg *config.Config) {
	if saltClient == nil || database == nil {
		return
	}
	services, err := database.Services()
	if err != nil || len(services) == 0 {
		return
	}
	opts := wiring.FromConfig(cfg)
	if !opts.AutoEnabled() {
		return
	}
	_, _ = wiring.Apply(ctx, saltClient, services, opts)
	syncStatusAfterWire(saltClient, database, cfg, services)
}

func (m OrchestrateModel) applyPendingVMCmd(vm db.ProvisionedVM) tea.Cmd {
	saltClient := m.saltClient
	database := m.database
	saltCfg := m.saltCfg
	cfg := m.cfg
	return func() tea.Msg {
		if saltClient == nil {
			return orchAcceptDoneMsg{minion: vm.Name, action: "apply", err: fmt.Errorf("Salt not configured")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		failed := applySaltProfile(ctx, saltClient, database, saltCfg, vm.Name, vm.SaltProfile, vm.VMID)
		if len(failed) == 0 {
			autoWireServices(ctx, saltClient, database, &cfg)
		}
		return orchAcceptDoneMsg{minion: vm.Name, action: "apply", failedStates: failed}
	}
}

// applySaltProfile writes the per-profile pillar (if any) to the master, then
// applies each state in the profile to the minion. Updates the DB on success.
func applySaltProfile(ctx context.Context, saltClient *api.SaltClient, database *db.DB, cfg config.SaltConfig, minion, profileName string, vmid int) (failedStates []string) {
	if database == nil {
		// Profiles and pillar live in the local DB. Without it we cannot know
		// which states to apply, and every later DB write would panic.
		return []string{"local database unavailable — cannot load salt profile"}
	}
	if cfg.PillarBase == "" {
		cfg.PillarBase = "/srv/pillar"
	}

	profile, err := database.GetSaltProfile(profileName)
	if err != nil || profile == nil {
		return []string{"profile not found: " + profileName}
	}

	// Write per-profile pillar to master if configured.
	if profile.PillarYAML != "" && cfg.MasterMinion != "" {
		header := fmt.Sprintf("# managed by argus — profile: %s\n", profile.Name)
		if wErr := saltClient.WritePillar(ctx, cfg.MasterMinion, cfg.PillarBase,
			"argus_profiles/"+profile.Name, header+profile.PillarYAML); wErr != nil {
			failedStates = append(failedStates, "pillar write: "+wErr.Error())
		}
	}

	// Apply each comma-separated state sequentially.
	allStates := strings.Join(strings.Fields(strings.ReplaceAll(profile.States, ",", " ")), ",")
	for _, state := range strings.Split(allStates, ",") {
		state = strings.TrimSpace(state)
		if state == "" {
			continue
		}
		jid, applyErr := saltClient.ApplyState(ctx, minion, state)
		if applyErr != nil {
			failedStates = append(failedStates, state+": "+applyErr.Error())
			continue
		}
		done := false
		for range 24 {
			time.Sleep(10 * time.Second)
			d, success, failed, pollErr := saltClient.JobResult(ctx, jid)
			if pollErr != nil {
				break
			}
			if d {
				done = true
				if !success {
					failedStates = append(failedStates, failed...)
				}
				break
			}
		}
		if !done {
			failedStates = append(failedStates, state+": timed out")
		}
	}

	success := len(failedStates) == 0
	errStr := strings.Join(failedStates, "; ")
	_, _ = database.RecordSaltApply(db.SaltApplyEvent{
		Minion:      minion,
		States:      allStates,
		SaltProfile: profileName,
		JID:         "",
		Success:     success,
		ErrorMsg:    errStr,
	})

	if success && vmid > 0 {
		_ = database.UpdateVMSaltApplied(vmid, profileName)
		_ = database.SaveServiceHost(db.ServiceHost{
			Host:        minion,
			VMID:        vmid,
			Managed:     true,
			SaltApplied: true,
		})
	}
	return failedStates
}

func (m OrchestrateModel) pushClusterPillarCmd() tea.Cmd {
	saltClient := m.saltClient
	database := m.database
	saltCfg := m.saltCfg
	return func() tea.Msg {
		if saltClient == nil {
			return orchPillarPushedMsg{err: fmt.Errorf("Salt not configured")}
		}
		if database == nil {
			return orchPillarPushedMsg{err: fmt.Errorf("database unavailable")}
		}
		if saltCfg.MasterMinion == "" {
			return orchPillarPushedMsg{err: fmt.Errorf("master_minion not set in [salt] config")}
		}
		if saltCfg.PillarBase == "" {
			saltCfg.PillarBase = "/srv/pillar"
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		yaml, err := database.GenerateClusterPillarYAML()
		if err != nil {
			return orchPillarPushedMsg{err: err}
		}
		err = saltClient.WritePillar(ctx, saltCfg.MasterMinion, saltCfg.PillarBase, "argus_cluster", yaml)
		return orchPillarPushedMsg{err: err}
	}
}

func (m OrchestrateModel) syncTrueNASCmd() tea.Cmd {
	truenas := m.truenas
	database := m.database
	return func() tea.Msg {
		if truenas == nil {
			return orchTrueNASSyncedMsg{err: fmt.Errorf("TrueNAS not configured")}
		}
		if database == nil {
			return orchTrueNASSyncedMsg{err: fmt.Errorf("database unavailable")}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		status, err := truenas.FetchAll(ctx)
		if err != nil {
			return orchTrueNASSyncedMsg{err: err}
		}
		host := truenas.Host()
		var sb strings.Builder
		for _, ds := range status.Datasets {
			slug := strings.NewReplacer("/", "_", "-", "_").Replace(ds.Name)
			mountPath := "/mnt/" + ds.Name
			sb.WriteString(slug + ":\n")
			sb.WriteString("  nfs_host: " + host + "\n")
			sb.WriteString("  nfs_export: " + mountPath + "\n")
			sb.WriteString("  mount_path: " + mountPath + "\n")
		}
		if sb.Len() == 0 {
			return orchTrueNASSyncedMsg{err: fmt.Errorf("no datasets found on TrueNAS")}
		}
		err = database.SetClusterPillar("storage", sb.String(), "truenas")
		return orchTrueNASSyncedMsg{err: err}
	}
}

// checkAllServicesCmd runs all bootstrap service checks in parallel, plus a
// live Proxmox cluster discovery so Bootstrap knows what already exists
// before suggesting a Salt provision action.
func (m OrchestrateModel) checkAllServicesCmd() tea.Cmd {
	cmds := make([]tea.Cmd, 0, len(m.bootstrapServices)+1)
	cmds = append(cmds, m.discoverClusterCmd())
	for _, svc := range m.bootstrapServices {
		cmds = append(cmds, m.checkSvcCmd(svc.id))
	}
	return tea.Batch(cmds...)
}

// discoverClusterCmd inventories every Proxmox guest across all nodes and
// cross-references it against provisioned_vms, tagging each as argus-managed
// or not. It never touches Salt minion data directly (see discoveredGuest).
func (m OrchestrateModel) discoverClusterCmd() tea.Cmd {
	client := m.proxmoxClient
	database := m.database
	return func() tea.Msg {
		if client == nil {
			return orchClusterDiscoverDoneMsg{}
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		nodes, err := client.Nodes(ctx)
		if err != nil {
			return orchClusterDiscoverDoneMsg{err: err}
		}
		managedVMIDs := map[int]bool{}
		var dbErr error
		if database != nil {
			if pvs, pvErr := database.ProvisionedVMs(); pvErr == nil {
				for _, pv := range pvs {
					managedVMIDs[pv.VMID] = true
				}
			} else {
				dbErr = pvErr
			}
		}
		var all []discoveredGuest
		unreachable := 0
		for _, n := range nodes {
			// Each node gets its own bounded sub-timeout (still capped by the
			// outer ctx) so one hung/offline node can't consume the whole
			// budget and starve every node after it in the loop.
			nodeCtx, nodeCancel := context.WithTimeout(ctx, 5*time.Second)
			guests, gErr := client.Guests(nodeCtx, n.Name)
			nodeCancel()
			if gErr != nil {
				unreachable++
				continue // best-effort per node — one unreachable node shouldn't blank the whole inventory
			}
			for _, g := range guests {
				all = append(all, discoveredGuest{Guest: g, ArgusManaged: managedVMIDs[g.VMID]})
			}
		}
		return orchClusterDiscoverDoneMsg{guests: all, unreachableNodes: unreachable, dbErr: dbErr}
	}
}

// checkSvcCmd runs a health check for one bootstrap service.
func (m OrchestrateModel) checkSvcCmd(id string) tea.Cmd {
	dns := m.dnsClient
	ca := m.caClient
	truenas := m.truenas
	plex := m.plexClient
	hermes := m.hermesClient
	salt := m.saltClient
	cfg := m.cfg

	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		switch id {
		case "salt_master":
			if cfg.Salt.URL == "" {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "set [salt] url via argus config + salt password in the Keys screen (?)"}
			}
			if salt == nil {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "client not initialised — set [salt] credentials"}
			}
			keys, err := salt.ListKeys(ctx)
			if err != nil {
				return orchSvcCheckDoneMsg{id: id, status: "missing", detail: "salt-api unreachable: " + err.Error()}
			}
			accepted := len(keys.Accepted)
			if accepted == 0 {
				return orchSvcCheckDoneMsg{id: id, status: "partial", detail: "reachable, 0 accepted minions"}
			}
			return orchSvcCheckDoneMsg{id: id, status: "ok", detail: fmt.Sprintf("%d minion(s) accepted", accepted)}

		case "dns":
			if cfg.Technitium.URL == "" {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "add [technitium] url to config.toml"}
			}
			if dns == nil {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "client not initialised"}
			}
			zones, err := dns.Zones(ctx)
			if err != nil {
				return orchSvcCheckDoneMsg{id: id, status: "missing", detail: "unreachable: " + err.Error()}
			}
			if len(zones) == 0 {
				return orchSvcCheckDoneMsg{id: id, status: "partial", detail: "reachable but 0 zones configured"}
			}
			return orchSvcCheckDoneMsg{id: id, status: "ok", detail: fmt.Sprintf("%d zone(s)", len(zones))}

		case "certs":
			if cfg.StepCA.URL == "" {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "add [stepca] url to config.toml"}
			}
			if ca == nil {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "client not initialised"}
			}
			h, err := ca.Health(ctx)
			if err != nil {
				return orchSvcCheckDoneMsg{id: id, status: "missing", detail: "unreachable: " + err.Error()}
			}
			return orchSvcCheckDoneMsg{id: id, status: "ok", detail: h.Status}

		case "truenas":
			if cfg.TrueNAS.URL == "" {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "add [truenas] url + api_key to config.toml"}
			}
			if truenas == nil {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "client not initialised"}
			}
			status, err := truenas.FetchAll(ctx)
			if err != nil {
				return orchSvcCheckDoneMsg{id: id, status: "missing", detail: "unreachable: " + err.Error()}
			}
			detail := fmt.Sprintf("%d pool(s), %d dataset(s)", len(status.Pools), len(status.Datasets))
			if len(status.Datasets) == 0 {
				return orchSvcCheckDoneMsg{id: id, status: "partial", detail: detail}
			}
			return orchSvcCheckDoneMsg{id: id, status: "ok", detail: detail}

		case "plex":
			if cfg.Plex.URL == "" {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "add [plex] url to config.toml"}
			}
			if plex == nil {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "client not initialised"}
			}
			if err := plex.Ping(ctx); err != nil {
				return orchSvcCheckDoneMsg{id: id, status: "missing", detail: "unreachable: " + err.Error()}
			}
			libs, err := plex.Libraries(ctx)
			if err != nil || len(libs) == 0 {
				return orchSvcCheckDoneMsg{id: id, status: "partial", detail: "reachable, 0 libraries configured"}
			}
			return orchSvcCheckDoneMsg{id: id, status: "ok", detail: fmt.Sprintf("%d librar(ies)", len(libs))}

		case "servarr":
			apps := servarrAppsFromCfg(cfg)
			if len(apps) == 0 {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "add [servarr.*] sections to config.toml"}
			}
			healthy, total := 0, len(apps)
			for _, a := range apps {
				c := api.NewServarrClient(a.url, a.apiKey, a.name, a.insecure)
				if c.Ping(ctx) == nil {
					healthy++
				}
			}
			if healthy == 0 {
				return orchSvcCheckDoneMsg{id: id, status: "missing", detail: fmt.Sprintf("0/%d services reachable", total)}
			}
			if healthy < total {
				return orchSvcCheckDoneMsg{id: id, status: "partial", detail: fmt.Sprintf("%d/%d services healthy", healthy, total)}
			}
			return orchSvcCheckDoneMsg{id: id, status: "ok", detail: fmt.Sprintf("%d/%d healthy", healthy, total)}

		case "hermes":
			if cfg.Hermes.URL == "" {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "add [hermes] url to config.toml"}
			}
			if hermes == nil {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "client not initialised"}
			}
			status, err := hermes.Status(ctx)
			if err != nil {
				return orchSvcCheckDoneMsg{id: id, status: "missing", detail: "unreachable: " + err.Error()}
			}
			detail := "online"
			if status.Version != "" {
				detail = "v" + status.Version
			}
			return orchSvcCheckDoneMsg{id: id, status: "ok", detail: detail}

		case "signal":
			// Two serial Salt cmd.run calls — needs more than the standard 10s.
			sctx, scancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer scancel()
			if cfg.Hermes.SaltTarget == "" {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "add salt_target to [hermes] config"}
			}
			if salt == nil {
				return orchSvcCheckDoneMsg{id: id, status: "notconfigured", detail: "Salt not configured"}
			}
			out, err := salt.RunCmd(sctx, cfg.Hermes.SaltTarget, "signal-cli --version 2>&1 || echo NOTFOUND")
			if err != nil || strings.Contains(out, "NOTFOUND") {
				return orchSvcCheckDoneMsg{id: id, status: "missing", detail: "signal-cli not found on " + cfg.Hermes.SaltTarget}
			}
			if cfg.Hermes.SignalPhone == "" {
				return orchSvcCheckDoneMsg{id: id, status: "partial", detail: strings.TrimSpace(out) + " — no signal_phone in [hermes] config"}
			}
			out2, _ := salt.RunCmd(sctx, cfg.Hermes.SaltTarget,
				"signal-cli -a '"+cfg.Hermes.SignalPhone+"' listAccounts 2>&1 || echo UNREGISTERED")
			if strings.Contains(out2, "UNREGISTERED") || strings.Contains(out2, "Error") {
				return orchSvcCheckDoneMsg{id: id, status: "partial", detail: strings.TrimSpace(out) + " installed, not registered"}
			}
			return orchSvcCheckDoneMsg{id: id, status: "ok", detail: strings.TrimSpace(out) + " registered"}
		}
		return orchSvcCheckDoneMsg{id: id, status: "unknown", detail: "unknown service"}
	}
}

// servarrApp is an ephemeral descriptor for checking a servarr service.
type servarrApp struct {
	name, url, apiKey string
	insecure          bool
}

// servarrAppsFromCfg returns all configured *arr services with their URLs.
func servarrAppsFromCfg(cfg config.Config) []servarrApp {
	var apps []servarrApp
	add := func(name, url, key string, insecure bool) {
		if url != "" {
			apps = append(apps, servarrApp{name, url, key, insecure})
		}
	}
	s := cfg.Servarr
	add("sonarr", s.Sonarr.URL, s.Sonarr.APIKey, s.Sonarr.Insecure)
	add("radarr", s.Radarr.URL, s.Radarr.APIKey, s.Radarr.Insecure)
	add("lidarr", s.Lidarr.URL, s.Lidarr.APIKey, s.Lidarr.Insecure)
	add("readarr", s.Readarr.URL, s.Readarr.APIKey, s.Readarr.Insecure)
	add("whisparr", s.Whisparr.URL, s.Whisparr.APIKey, s.Whisparr.Insecure)
	add("prowlarr", s.Prowlarr.URL, s.Prowlarr.APIKey, s.Prowlarr.Insecure)
	add("bazarr", s.Bazarr.URL, s.Bazarr.APIKey, s.Bazarr.Insecure)
	add("overseerr", s.Overseerr.URL, s.Overseerr.APIKey, s.Overseerr.Insecure)
	add("tautulli", s.Tautulli.URL, s.Tautulli.APIKey, s.Tautulli.Insecure)
	return apps
}

// pushPillarIfConfigured writes the cluster pillar to the Salt master.
// Called inside ingestSvcCmd goroutines after cluster_pillar is updated.
func pushPillarIfConfigured(database *db.DB, salt *api.SaltClient, saltCfg config.SaltConfig) {
	if salt == nil || saltCfg.MasterMinion == "" {
		return
	}
	if saltCfg.PillarBase == "" {
		saltCfg.PillarBase = "/srv/pillar"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if yaml, err := database.GenerateClusterPillarYAML(); err == nil {
		_ = salt.WritePillar(ctx, saltCfg.MasterMinion, saltCfg.PillarBase, "argus_cluster", yaml)
	}
}

// ingestSvcCmd wires up an already-running service: pulls its config into the
// DB, marks it managed in service_hosts, and pushes the updated cluster pillar.
func (m OrchestrateModel) ingestSvcCmd(id string) tea.Cmd {
	dns := m.dnsClient
	truenas := m.truenas
	plex := m.plexClient
	database := m.database
	cfg := m.cfg
	salt := m.saltClient
	saltCfg := m.saltCfg

	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		switch id {
		case "dns":
			if dns == nil || database == nil {
				return orchSvcIngestDoneMsg{id: id, err: fmt.Errorf("dns client or database unavailable")}
			}
			zones, err := dns.Zones(ctx)
			if err != nil {
				return orchSvcIngestDoneMsg{id: id, err: err}
			}
			_ = database.SaveServiceHost(db.ServiceHost{Host: hostFromURL(cfg.Technitium.URL), Managed: true})
			return orchSvcIngestDoneMsg{id: id, notice: fmt.Sprintf("DNS wired — %d zones ingested", len(zones))}

		case "certs":
			if database == nil {
				return orchSvcIngestDoneMsg{id: id, err: fmt.Errorf("database unavailable")}
			}
			_ = database.SaveServiceHost(db.ServiceHost{Host: hostFromURL(cfg.StepCA.URL), Managed: true})
			return orchSvcIngestDoneMsg{id: id, notice: "step-ca wired as managed service"}

		case "truenas":
			if truenas == nil || database == nil {
				return orchSvcIngestDoneMsg{id: id, err: fmt.Errorf("truenas client or database unavailable")}
			}
			status, err := truenas.FetchAll(ctx)
			if err != nil {
				return orchSvcIngestDoneMsg{id: id, err: err}
			}
			host := truenas.Host()
			var sb strings.Builder
			for _, ds := range status.Datasets {
				slug := strings.NewReplacer("/", "_", "-", "_").Replace(ds.Name)
				mp := "/mnt/" + ds.Name
				sb.WriteString(slug + ":\n  nfs_host: " + host + "\n  nfs_export: " + mp + "\n  mount_path: " + mp + "\n")
			}
			if sb.Len() > 0 && database != nil {
				_ = database.SetClusterPillar("storage", sb.String(), "truenas")
				pushPillarIfConfigured(database, salt, saltCfg)
			}
			_ = database.SaveServiceHost(db.ServiceHost{Host: host, Managed: true})
			return orchSvcIngestDoneMsg{id: id, notice: fmt.Sprintf("TrueNAS wired — %d dataset(s) ingested and pillar pushed", len(status.Datasets))}

		case "plex":
			if plex == nil || database == nil {
				return orchSvcIngestDoneMsg{id: id, err: fmt.Errorf("plex client or database unavailable")}
			}
			libs, err := plex.Libraries(ctx)
			if err != nil {
				return orchSvcIngestDoneMsg{id: id, err: err}
			}
			var paths []string
			for _, l := range libs {
				for _, loc := range l.Locations {
					paths = append(paths, loc.Path)
				}
			}
			if len(paths) > 0 {
				_ = database.SetClusterPillar("plex.library_paths", strings.Join(paths, "\n"), "plex")
				pushPillarIfConfigured(database, salt, saltCfg)
			}
			_ = database.SaveServiceHost(db.ServiceHost{Host: hostFromURL(cfg.Plex.URL), Managed: true})
			return orchSvcIngestDoneMsg{id: id, notice: fmt.Sprintf("Plex wired — %d librar(ies), %d path(s) ingested and pillar pushed", len(libs), len(paths))}

		case "servarr":
			if database == nil {
				return orchSvcIngestDoneMsg{id: id, err: fmt.Errorf("database unavailable")}
			}
			apps := servarrAppsFromCfg(cfg)
			wired := 0
			for _, a := range apps {
				_ = database.SaveServiceHost(db.ServiceHost{Host: hostFromURL(a.url), Managed: true})
				wired++
			}
			return orchSvcIngestDoneMsg{id: id, notice: fmt.Sprintf("%d servarr service(s) wired", wired)}

		case "hermes":
			if database == nil {
				return orchSvcIngestDoneMsg{id: id, err: fmt.Errorf("database unavailable")}
			}
			_ = database.SaveServiceHost(db.ServiceHost{Host: hostFromURL(cfg.Hermes.URL), Managed: true})
			return orchSvcIngestDoneMsg{id: id, notice: "Hermes agent wired as managed service"}

		case "signal":
			if salt == nil || database == nil {
				return orchSvcIngestDoneMsg{id: id, err: fmt.Errorf("salt or database unavailable")}
			}
			gatewayYAML := "gateway_url: http://127.0.0.1:7583\n"
			if cfg.Hermes.SignalPhone != "" {
				gatewayYAML += "signal_phone: " + cfg.Hermes.SignalPhone + "\n"
			}
			_ = database.SetClusterPillar("hermes.signal_gateway", gatewayYAML, "signal")
			pushPillarIfConfigured(database, salt, saltCfg)
			return orchSvcIngestDoneMsg{id: id, notice: "Signal CLI gateway config wired into cluster pillar and pushed"}
		}
		return orchSvcIngestDoneMsg{id: id, err: fmt.Errorf("unknown service: %s", id)}
	}
}

// provisionSvcCmd fires salt state.apply and returns immediately with the JID.
// The caller then runs pollProvisionCmd to wait for completion.
func (m OrchestrateModel) provisionSvcCmd(id, target, state string) tea.Cmd {
	salt := m.saltClient
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		jid, err := salt.ApplyState(ctx, target, state)
		if err != nil {
			return orchSvcProvisionDoneMsg{id: id, err: err}
		}
		return orchSvcProvisionStartedMsg{id: id, jid: jid}
	}
}

// pollProvisionCmd polls for a Salt job result, returning orchSvcProvisionDoneMsg when done.
func (m OrchestrateModel) pollProvisionCmd(id, jid string) tea.Cmd {
	salt := m.saltClient
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		for range 24 {
			time.Sleep(10 * time.Second)
			done, success, failed, pollErr := salt.JobResult(ctx, jid)
			if pollErr != nil {
				return orchSvcProvisionDoneMsg{id: id, jid: jid, err: pollErr}
			}
			if done {
				if !success {
					return orchSvcProvisionDoneMsg{id: id, jid: jid, failedStates: failed}
				}
				return orchSvcProvisionDoneMsg{id: id, jid: jid}
			}
		}
		return orchSvcProvisionDoneMsg{id: id, jid: jid, err: fmt.Errorf("timed out")}
	}
}

// hostFromURL extracts the host portion of a URL for use as a service_host key.
func hostFromURL(rawURL string) string {
	if rawURL == "" {
		return ""
	}
	s := rawURL
	if idx := strings.Index(s, "://"); idx >= 0 {
		s = s[idx+3:]
	}
	if idx := strings.Index(s, "/"); idx >= 0 {
		s = s[:idx]
	}
	if idx := strings.LastIndex(s, ":"); idx >= 0 {
		s = s[:idx]
	}
	return s
}

// joinAdvisory combines two optional advisory strings with a separator,
// skipping either side if empty.
func joinAdvisory(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return a + "; " + b
	}
}

// knownMinions returns the list of accepted Salt minion names for provision form hints.
func (m OrchestrateModel) knownMinions() []string {
	if m.keys == nil {
		return nil
	}
	return m.keys.Accepted
}
