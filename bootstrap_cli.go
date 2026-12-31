package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/bootstrap"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
	"github.com/alytaphoenix/argus/formula"
	gkr "github.com/alytaphoenix/argus/keyring"
	"github.com/alytaphoenix/argus/stack"
)

const bootstrapUsage = `Usage:
  argus bootstrap plan     [--formulas IDS] [--dry-run] [--json] [SSH/Salt flags]
  argus bootstrap apply    [--formulas IDS] --yes [--dry-run] [--json] [SSH/Salt flags]
  argus bootstrap status   [--json] [SSH/Salt flags]
  argus bootstrap formulas [--json]

Bootstrap prepares the Salt master, the Salt API PAM user, and minion keys on
the Proxmox host, then installs formulas onto it. The SSH target defaults to
the Proxmox host ([globals] ssh_host / ssh_key). apply requires --yes.
Running "argus bootstrap" with no subcommand prints this help; it never
touches the host.

SSH flags:   --ssh-host HOST --ssh-user USER --ssh-key PATH --ssh-password PW
Salt flags:  --salt-master-id ID --salt-api-url URL --salt-api-user USER
             --salt-password PW
Common:      --formulas IDS (comma-separated; plan/apply default: baseline,
             status defaults to all formulas) --dry-run
             --json --yes
`

const bootstrapPlanUsage = `Usage: argus bootstrap plan [--formulas IDS] [--dry-run] [--json] [SSH/Salt flags]

Inspect the Proxmox host over SSH and print the bootstrap plan without
changing anything. Use --dry-run with apply to preview changes.
`

const bootstrapApplyUsage = `Usage: argus bootstrap apply [--formulas IDS] --yes [--dry-run] [--json] [SSH/Salt flags]

Apply the bootstrap plan to the Proxmox host over SSH. --yes is required;
--dry-run prints the plan without changing the host.
`

const bootstrapStatusUsage = `Usage: argus bootstrap status [--json] [SSH/Salt flags]

Show the current bootstrap status (same inspection as plan, plus recorded
installation state from the local database).
`

const bootstrapFormulasUsage = `Usage: argus bootstrap formulas [--json]

List the formula registry (builtin formulas plus stacks from
~/.config/argus/stacks) with IDs, categories, and descriptions.
`

func runBootstrap(args []string) {
	if len(args) == 0 || isHelpArg(args[0]) {
		fmt.Print(bootstrapUsage)
		return
	}
	rejectLeadingFlags("argus bootstrap", bootstrapUsage, args)

	cmd, args := args[0], args[1:]
	subUsage := map[string]string{
		"plan":     bootstrapPlanUsage,
		"status":   bootstrapStatusUsage,
		"apply":    bootstrapApplyUsage,
		"formulas": bootstrapFormulasUsage,
	}
	u, ok := subUsage[cmd]
	if !ok {
		fmt.Fprintf(os.Stderr, "argus bootstrap: unknown command %q (plan, apply, status, formulas)\n\n%s", cmd, bootstrapUsage)
		os.Exit(2)
	}
	if printSubHelp(u, args) {
		return
	}

	fs := flag.NewFlagSet("argus bootstrap", flag.ExitOnError)
	jsonOut := fs.Bool("json", false, "emit JSON")
	apply := fs.Bool("yes", false, "apply the plan (required for apply)")
	dryRun := fs.Bool("dry-run", false, "print the plan without changing the host")
	formulasFlag := fs.String("formulas", "", "comma-separated formula IDs (default: baseline)")
	sshHost := fs.String("ssh-host", "", "SSH host (default: Proxmox host)")
	sshUser := fs.String("ssh-user", "", "SSH user for the Proxmox host (default [bootstrap] ssh_user or root)")
	sshKey := fs.String("ssh-key", "", "SSH private key path (default: [globals] ssh_key)")
	sshPassword := fs.String("ssh-password", "", "SSH password (prefer key/agent; also reads ssh_password keychain)")
	saltMasterID := fs.String("salt-master-id", "", "Salt minion ID for the master host (default: Proxmox node name)")
	saltAPIURL := fs.String("salt-api-url", "", "Salt API URL (default: https://<host>:8000)")
	saltAPIUser := fs.String("salt-api-user", "", "Salt API PAM user (default [bootstrap] salt_api_user or saltapi)")
	saltPassword := fs.String("salt-password", "", "existing Salt API password (default: salt_password keychain)")
	_ = fs.Parse(args)

	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", configErrorHint(err))
		os.Exit(1)
	}
	client := api.NewClient(cfg)

	var saltClient *api.SaltClient
	if cfg.Salt.URL != "" {
		saltClient, _ = api.NewSaltClient(cfg.Salt)
	}

	host := strings.TrimSpace(*sshHost)
	if host == "" {
		host = hostFromURL(cfg.Host)
	}
	if host == "" {
		fmt.Fprintln(os.Stderr, "bootstrap: no Proxmox host configured")
		os.Exit(1)
	}
	key := strings.TrimSpace(*sshKey)
	if key == "" {
		key = cfg.Bootstrap.SSHKey
	}
	if key == "" {
		key = cfg.Globals.SSHKey
	}
	user := strings.TrimSpace(*sshUser)
	if user == "" {
		user = cfg.Bootstrap.SSHUser
	}
	if user == "" {
		user = "root"
	}
	pass := *sshPassword
	if pass == "" {
		pass, _ = gkr.Load(gkr.KeySSHPassword)
	}
	runner, err := bootstrap.NewSSHRunner(host, user, key, pass)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bootstrap: %v\n", err)
		os.Exit(1)
	}

	hostIP := resolveIP(host)
	// Salt settings derive from [salt] via ResolveSaltAPI; flags and the
	// [bootstrap] salt_* overrides win over the derived values.
	resolved := cfg.ResolveSaltAPI()
	masterID := strings.TrimSpace(*saltMasterID)
	if masterID == "" {
		masterID = resolved.MasterID
	}
	if masterID == "" {
		if nodes, nErr := client.Nodes(context.Background()); nErr == nil && len(nodes) > 0 {
			masterID = nodes[0].Name
		} else {
			masterID = "proxmox"
		}
	}
	apiURL := strings.TrimSpace(*saltAPIURL)
	if apiURL == "" {
		apiURL = resolved.APIURL
	}
	if apiURL == "" {
		apiURL = "https://" + hostIP + ":8000"
	}
	apiUser := strings.TrimSpace(*saltAPIUser)
	if apiUser == "" {
		apiUser = resolved.APIUser
	}
	saltPass := *saltPassword
	if saltPass == "" {
		saltPass, _ = gkr.Load(gkr.KeySaltPassword)
	}

	registry, err := formula.BuiltinRegistry()
	if err != nil {
		fmt.Fprintf(os.Stderr, "bootstrap: formula registry: %v\n", err)
		os.Exit(1)
	}
	registry, err = formula.WithStackDir(registry, stack.DefaultDir())
	if err != nil {
		fmt.Fprintf(os.Stderr, "bootstrap: stack registry: %v\n", err)
		os.Exit(1)
	}
	selected := splitCSV(*formulasFlag)

	if cmd == "formulas" {
		printFormulas(registry, *jsonOut)
		return
	}

	database, dbErr := db.Open()
	if dbErr != nil {
		fmt.Fprintf(os.Stderr, "warning: local database unavailable: %v\n", dbErr)
		database = nil
	}
	if database != nil {
		defer database.Close()
	}

	mgr, err := bootstrap.NewManager(runner, client, saltClient, registry, masterID, apiURL, apiUser, saltPass, hostIP)
	if err != nil {
		fmt.Fprintf(os.Stderr, "bootstrap: %v\n", err)
		os.Exit(1)
	}
	mgr.DryRun = *dryRun

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
	defer cancel()

	switch cmd {
	case "plan", "status":
		if cmd == "status" && len(selected) == 0 {
			// Status is a read-only overview: show every formula with its
			// install state, not just the baseline subset, so drift and
			// untracked deployments are visible.
			for _, f := range registry.List() {
				selected = append(selected, f.ID)
			}
		}
		plan, err := mgr.Plan(ctx, selected)
		if err != nil {
			fmt.Fprintf(os.Stderr, "bootstrap plan: %v\n", err)
			os.Exit(1)
		}
		if database != nil {
			if rows, dbErr := database.FormulaInstallations(); dbErr == nil {
				for i := range plan.Formulas {
					for _, row := range rows {
						if row.FormulaID == plan.Formulas[i].Formula.ID {
							plan.Formulas[i].Installed = true
							plan.Formulas[i].Detail = "applied " + row.AppliedAt.Format("2006-01-02 15:04")
						}
					}
				}
			}
			planJSON, _ := json.Marshal(plan)
			status := "blocked"
			if plan.Ready {
				status = "ready"
			}
			_ = database.SavePlatformProfile(db.PlatformProfile{
				Host: host, SaltMasterID: masterID, SaltAPIURL: apiURL,
				SaltAPIUser: apiUser, SaltVersion: "3008.x", Status: status,
				DetailsJSON: string(planJSON), LastChecked: time.Now(),
			})
		}
		printPlan(plan, *jsonOut)
	case "apply":
		if !*apply && !*dryRun {
			fmt.Fprintln(os.Stderr, "bootstrap apply requires --yes (or use --dry-run to preview)")
			os.Exit(2)
		}
		runID := int64(0)
		if database != nil && !*dryRun {
			runID, _ = database.SaveBootstrapRun(db.BootstrapRun{
				Host: host, Mode: "apply", Status: "running", StartedAt: time.Now(),
			})
		}
		run, err := mgr.Apply(ctx, selected)
		if err != nil {
			if database != nil && runID != 0 {
				_ = database.UpdateBootstrapRun(runID, "failed", "", err.Error())
			}
			fmt.Fprintf(os.Stderr, "bootstrap apply: %v\n", err)
			os.Exit(1)
		}
		if *dryRun {
			printPlan(run.Plan, *jsonOut)
			return
		}
		if database != nil && runID != 0 {
			planJSON, _ := json.Marshal(run.Plan)
			_ = database.UpdateBootstrapRun(runID, "success", strings.Join(run.Log, "\n"), "")
			_ = database.SavePlatformProfile(db.PlatformProfile{
				Host: host, SaltMasterID: masterID, SaltAPIURL: apiURL,
				SaltAPIUser: apiUser, SaltVersion: "3008.x", Status: "ready",
				DetailsJSON: string(planJSON), LastChecked: time.Now(),
			})
			applied := run.AppliedTargets
			if len(applied) == 0 {
				for _, state := range run.Applied {
					applied = append(applied, bootstrap.AppliedState{State: state, Target: masterID})
				}
			}
			for _, row := range applied {
				target := row.Target
				if target == "" {
					target = masterID
				}
				// Record the apply event for history/drift screens. JIDs are
				// parsed from the run log ("apply <state> on <target> jid=<id>").
				jid := ""
				for _, line := range run.Log {
					if strings.HasPrefix(line, "apply "+row.State+" on "+target+" jid=") {
						jid = strings.TrimPrefix(line, "apply "+row.State+" on "+target+" jid=")
						break
					}
				}
				_, _ = database.RecordSaltApply(db.SaltApplyEvent{
					Minion: target, States: row.State, JID: jid, Success: true, TriggeredAt: time.Now(),
				})
				for _, f := range registry.List() {
					if f.StateName() != row.State {
						continue
					}
					_ = database.SaveFormulaInstallation(db.FormulaInstallation{
						FormulaID: f.ID, Target: target, State: row.State, Version: f.Version,
						Status: "applied", AppliedAt: time.Now(),
					})
				}
			}
		}
		if run.SaltAPIPassword != "" {
			if err := gkr.Save(gkr.KeySaltPassword, run.SaltAPIPassword); err != nil {
				fmt.Fprintf(os.Stderr, "warning: store salt password in keychain: %v\n", err)
			}
		}
		cfg.Salt.URL = apiURL
		cfg.Salt.Username = apiUser
		cfg.Salt.Eauth = "pam"
		cfg.Salt.MasterMinion = masterID
		cfg.Salt.PillarBase = "/srv/pillar"
		cfg.Salt.StateBase = "/srv/salt"
		cfg.Salt.Insecure = false
		cfg.Bootstrap.SSHUser = user
		// [bootstrap] salt_* are deliberately NOT written: they are optional
		// overrides that ResolveSaltAPI derives from [salt] when unset.
		if key != "" && key != cfg.Globals.SSHKey {
			cfg.Bootstrap.SSHKey = key
		}
		if err := config.SaveConfig(cfg); err != nil {
			fmt.Fprintf(os.Stderr, "warning: save config: %v\n", err)
		}
		if *jsonOut {
			_ = json.NewEncoder(os.Stdout).Encode(run)
		} else {
			fmt.Printf("bootstrap complete on %s\n", host)
			for _, line := range run.Log {
				fmt.Println("  " + line)
			}
			fmt.Printf("salt API: %s (user %s)\n", apiURL, apiUser)
			fmt.Println("next: open argus → Orch → Bootstrap and press x")
		}
	default:
		fmt.Fprintf(os.Stderr, "argus bootstrap: unknown command %q (plan, apply, status, formulas)\n", cmd)
		os.Exit(2)
	}
}

func printPlan(p bootstrap.Plan, jsonOut bool) {
	if jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(p)
		return
	}
	fmt.Printf("Bootstrap plan for %s (generated %s)\n\n", p.Host, p.GeneratedAt.Format(time.RFC3339))
	for _, s := range p.Steps {
		fmt.Printf("  [%-7s] %-24s %s\n", s.Status, s.Title, s.Detail)
		if len(s.Commands) > 0 {
			for _, c := range s.Commands {
				fmt.Printf("              %s\n", c)
			}
		}
	}
	if len(p.Formulas) > 0 {
		fmt.Println("\nFormulas:")
		for _, fs := range p.Formulas {
			fmt.Printf("  %-18s %-12s %s\n", fs.Formula.ID, fs.Formula.Category, fs.Detail)
		}
	}
	fmt.Printf("\nReady: %v\n", p.Ready)
}

func printFormulas(r *formula.Registry, jsonOut bool) {
	if jsonOut {
		_ = json.NewEncoder(os.Stdout).Encode(r.List())
		return
	}
	fmt.Printf("%-18s %-12s %-10s %s\n", "ID", "CATEGORY", "KIND", "DESCRIPTION")
	for _, f := range r.List() {
		fmt.Printf("%-18s %-12s %-10s %s\n", f.ID, f.Category, f.Kind, f.Description)
	}
	fmt.Println("\nBaseline:", strings.Join(formula.BaselineIDs, ", "))
	fmt.Println("Recommended:", strings.Join(formula.RecommendedIDs, ", "))
}

func splitCSV(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func hostFromURL(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return strings.TrimSpace(raw)
	}
	return u.Hostname()
}

func resolveIP(host string) string {
	if ip := net.ParseIP(host); ip != nil {
		return host
	}
	ips, err := net.LookupHost(host)
	if err == nil && len(ips) > 0 {
		return ips[0]
	}
	return host
}
