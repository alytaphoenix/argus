package main

import (
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
	gkr "github.com/alytaphoenix/argus/keyring"
	"github.com/alytaphoenix/argus/metrics"
	"github.com/alytaphoenix/argus/ui"
)

// version is overridden by GoReleaser via -ldflags "-X main.version=...".
var version = "dev"

const usage = `argus — Bubble Tea TUI for managing a Proxmox homelab

Usage:
  argus              Launch the TUI (first-run setup runs automatically if unconfigured)
  argus config       Launch the interactive config editor
  argus bootstrap    Inspect/apply the Salt platform bootstrap
  argus stack        List/show/init/apply declarative service stacks
  argus recipe       Browse/install/publish shareable stack recipes
  argus vm           List guests or destroy a stopped guest
  argus truenas      Configure/manage TrueNAS (datasets, services, NFS)
  argus inventory    Generate a markdown inventory doc (live Proxmox + local DB)
  argus homepage     Serve/build the dynamic homelab index page
  argus sso          Manage Authelia SSO users (list, passwd, add, remove, ui)
  argus help <cmd>   Show help for a command
  argus --version    Print the version
  argus --help       Show this help

Companion binaries: argus-metrics-server (Prometheus exporter) and
argus-mcp-server (MCP stdio server for AI agents).

Config file: ~/.config/argus/config.toml (override with the ARGUS_CONFIG env var)
See config.toml.example in the repo for all available settings.`

const configUsage = `Usage: argus config

Launch the interactive config editor. Sections: Proxmox, globals, VM
defaults, Salt, Nomad, metrics, security, services, media, AI.
Secrets (passwords, tokens, API keys) are stored in the OS keychain via the
TUI Keys screen (?); the editor shows them as read-only.

Config file: ~/.config/argus/config.toml (override with ARGUS_CONFIG).
`

func main() {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "-h", "--help":
			fmt.Println(usage)
			os.Exit(0)
		case "help":
			// argus help <cmd> dispatches to that command's usage.
			if len(os.Args) > 2 {
				switch os.Args[2] {
				case "config":
					fmt.Print(configUsage)
				case "bootstrap":
					fmt.Print(bootstrapUsage)
				case "stack":
					fmt.Print(stackUsage)
				case "recipe":
					fmt.Print(recipeUsage)
				case "vm":
					fmt.Print(vmUsage)
				case "truenas":
					fmt.Println(trueNASUsage)
				case "inventory":
					fmt.Print(inventoryUsage)
				case "homepage":
					fmt.Print(homepageUsage)
				case "sso":
					fmt.Print(ssoUsage)
				default:
					fmt.Fprintf(os.Stderr, "argus: unknown command %q\n\n%s\n", os.Args[2], usage)
					os.Exit(2)
				}
				os.Exit(0)
			}
			fmt.Println(usage)
			os.Exit(0)
		case "-v", "--version", "version":
			fmt.Println("argus " + version)
			os.Exit(0)
		case "config":
			if len(os.Args) > 2 && isHelpArg(os.Args[2]) {
				fmt.Print(configUsage)
				os.Exit(0)
			}
			runConfigEditor()
		case "bootstrap":
			runBootstrap(os.Args[2:])
			os.Exit(0)
		case "stack":
			runStack(os.Args[2:])
			os.Exit(0)
		case "recipe":
			runRecipe(os.Args[2:])
			os.Exit(0)
		case "vm":
			runVM(os.Args[2:])
			os.Exit(0)
		case "truenas":
			runTrueNASCLI(os.Args[2:])
			os.Exit(0)
		case "inventory":
			runInventory(os.Args[2:])
			os.Exit(0)
		case "homepage":
			runHomepage(os.Args[2:])
			os.Exit(0)
		case "sso":
			runSSO(os.Args[2:])
			os.Exit(0)
		default:
			fmt.Fprintf(os.Stderr, "argus: unknown command %q\n\n%s\n", os.Args[1], usage)
			os.Exit(2)
		}
	}

	cfg, err := loadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		os.Exit(1)
	}

	// First-run setup: show the Proxmox config screen instead of bailing out.
	// On success, the main app launches straight into the Bootstrap wizard so
	// the rest of the homelab (Salt, DNS, certs, TrueNAS, Plex, ...) gets set
	// up in the same sitting instead of requiring a second manual pass.
	guidedSetup := false
	if verr := cfg.Validate(); verr != nil {
		done, err := ui.RunSetup(verr.Error())
		if err != nil {
			fmt.Fprintf(os.Stderr, "setup error: %v\n", err)
			os.Exit(1)
		}
		if !done {
			fmt.Fprintln(os.Stderr, "setup aborted")
			os.Exit(0) // deliberate user cancellation, not a program error
		}
		if cfg, err = loadConfig(); err != nil {
			fmt.Fprintf(os.Stderr, "config error: %v\n", err)
			os.Exit(1)
		}
		if err := cfg.Validate(); err != nil {
			fmt.Fprintf(os.Stderr, "config error: %v\n", err)
			os.Exit(1)
		}
		guidedSetup = true
	}

	sshPassword, _ := gkr.Load(gkr.KeySSHPassword)

	proxmoxClient := api.NewClient(cfg)

	// Login is lazy (first request authenticates), so a temporarily-down
	// salt-api no longer disables Salt at startup — screens show
	// "unreachable, R to retry" instead of "not configured".
	var saltClient *api.SaltClient
	if cfg.Salt.URL != "" {
		if sc, err := api.NewSaltClient(cfg.Salt); err == nil {
			saltClient = sc
		} else {
			fmt.Fprintf(os.Stderr, "salt warning: %v (continuing without Salt)\n", err)
		}
	}

	var nomadClient *api.NomadClient
	if cfg.Nomad.URL != "" {
		nomadClient = api.NewNomadClient(cfg.Nomad)
	}

	promClient := api.NewPrometheusClient(cfg.Prometheus)
	dnsClient := api.NewTechnitiumClient(cfg.Technitium)
	caClient := api.NewStepCAClient(cfg.StepCA)
	claudeClient := api.NewClaudeClient(cfg.Claude)
	matchboxClient := api.NewMatchboxClient(cfg.Matchbox)
	csClient := api.NewCrowdSecClient(cfg.CrowdSec)
	wazuhClient := api.NewWazuhClient(cfg.Wazuh)
	trueNASClient := api.NewTrueNASClient(cfg.TrueNAS.URL, cfg.TrueNAS.APIKey, cfg.TrueNAS.Insecure)

	var plexClient *api.PlexClient
	if cfg.Plex.URL != "" {
		plexClient = api.NewPlexClient(cfg.Plex.URL, cfg.Plex.Token, cfg.Plex.Insecure)
	}

	var lokiClient *api.LokiClient
	if cfg.Loki.URL != "" {
		lokiClient = api.NewLokiClient(cfg.Loki.URL, cfg.Loki.Token, cfg.Loki.Insecure)
	}

	var haClient *api.HAClient
	if cfg.HomeAssistant.URL != "" {
		haClient = api.NewHAClient(cfg.HomeAssistant.URL, cfg.HomeAssistant.Token, cfg.HomeAssistant.Insecure)
	}

	var hermesClient *api.HermesClient
	if cfg.Hermes.URL != "" {
		hermesClient = api.NewHermesClient(cfg.Hermes.URL, cfg.Hermes.APIKey, cfg.Hermes.Insecure)
	}

	// cfg.Globals.SSHUser is always populated by ApplyGlobals (local username).
	// cfg.Defaults.SSHUser mirrors it unless explicitly set to something else.
	sshUser := cfg.Globals.SSHUser

	database, err := db.Open()
	if err != nil {
		fmt.Fprintf(os.Stderr, "db warning: %v (continuing without local database)\n", err)
		database = nil
	}
	if database != nil {
		defer database.Close()
	}

	// Start the embedded metrics server in the background if configured.
	if cfg.Prometheus.Listen != "" {
		go func() {
			// Log to a file, not stderr — the TUI owns the terminal's
			// alt-screen once it launches, and a log line written there
			// mid-session corrupts the display.
			logger := embeddedServerLogger()
			if err := startMetricsServer(cfg.Prometheus.Listen, database, cfg, logger); err != nil {
				logger.Printf("metrics server error: %v", err)
			}
		}()
	}

	// Start the embedded homelab index server in the background if configured.
	if cfg.Homepage.Listen != "" {
		go func() {
			logger := embeddedServerLogger()
			if err := startHomepageServer(cfg.Homepage.Listen, database, cfg, logger); err != nil {
				logger.Printf("homepage server error: %v", err)
			}
		}()
	}

	p := tea.NewProgram(
		ui.NewApp(ui.Deps{
			Client: proxmoxClient, Salt: saltClient, Nomad: nomadClient,
			Prometheus: promClient, Loki: lokiClient, DNS: dnsClient, StepCA: caClient,
			Claude: claudeClient, Matchbox: matchboxClient, CrowdSec: csClient, Wazuh: wazuhClient,
			TrueNAS: trueNASClient, Plex: plexClient, HomeAssistant: haClient, Hermes: hermesClient,
			SSHUser: sshUser, SSHPassword: sshPassword,
			Defaults: cfg.Defaults, Config: *cfg, Database: database, GuidedSetup: guidedSetup,
		}),
		tea.WithAltScreen(),
	)

	if _, err := p.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "error: %v\n", err)
		os.Exit(1)
	}
}

// runConfigEditor launches the interactive config editor and exits; it never returns.
func runConfigEditor() {
	rawCfg, err := config.Load() // load without Keychain overlay; missing file is not an error
	if err != nil {
		fmt.Fprintf(os.Stderr, "argus config: %v\n", err)
		fmt.Fprintln(os.Stderr, "fix the file manually or move it aside, then re-run argus config")
		os.Exit(1)
	}
	if rawCfg == nil {
		rawCfg = &config.Config{}
	}
	if err := ui.RunConfigEditor(rawCfg); err != nil {
		fmt.Fprintf(os.Stderr, "config editor error: %v\n", err)
		os.Exit(1)
	}
	os.Exit(0)
}

// loadConfig loads config from file/env and overlays keyring credentials.
func loadConfig() (*config.Config, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	gkr.Overlay(&cfg.Secret, gkr.KeyProxmoxSecret)
	gkr.Overlay(&cfg.Password, gkr.KeyProxmoxPassword)
	gkr.Overlay(&cfg.Salt.Password, gkr.KeySaltPassword)
	gkr.Overlay(&cfg.Nomad.Token, gkr.KeyNomadToken)
	gkr.Overlay(&cfg.Wazuh.Password, gkr.KeyWazuhPassword)
	gkr.Overlay(&cfg.CrowdSec.APIKey, gkr.KeyCrowdSecAPIKey)
	gkr.Overlay(&cfg.Matchbox.Token, gkr.KeyMatchboxToken)
	gkr.Overlay(&cfg.Technitium.Token, gkr.KeyTechnitiumToken)
	gkr.Overlay(&cfg.Prometheus.Token, gkr.KeyPrometheusToken)
	gkr.Overlay(&cfg.Claude.APIKey, gkr.KeyAnthropicAPIKey)
	gkr.Overlay(&cfg.TrueNAS.APIKey, gkr.KeyTrueNASAPIKey)
	gkr.Overlay(&cfg.Plex.Token, gkr.KeyPlexToken)
	gkr.Overlay(&cfg.Loki.Token, gkr.KeyLokiToken)
	gkr.Overlay(&cfg.HomeAssistant.Token, gkr.KeyHAToken)
	gkr.Overlay(&cfg.Hermes.APIKey, gkr.KeyHermesAPIKey)
	gkr.OverlayServarr(cfg)
	return cfg, nil
}

// embeddedServerLogger returns a logger writing to ~/.config/argus/argus.log,
// falling back to a discard logger if the file can't be opened — never to
// stderr, which the TUI owns once it launches.
func embeddedServerLogger() *log.Logger {
	home, err := os.UserHomeDir()
	if err != nil {
		return log.New(io.Discard, "", 0)
	}
	dir := filepath.Join(home, ".config", "argus")
	_ = os.MkdirAll(dir, 0o700)
	logPath := filepath.Join(dir, "argus.log")
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return log.New(io.Discard, "", 0)
	}
	_ = f.Chmod(0o600)
	return log.New(f, "", log.LstdFlags)
}

// startMetricsServer runs an embedded Prometheus metrics HTTP server.
// This is a lighter version of cmd/metrics-server; both share the same DB.
func startMetricsServer(listen string, database *db.DB, cfg *config.Config, logger *log.Logger) error {
	mux := http.NewServeMux()

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintln(w, "ok")
	})

	mux.HandleFunc("/metrics", func(w http.ResponseWriter, _ *http.Request) {
		if database == nil {
			http.Error(w, "database not available", http.StatusServiceUnavailable)
			return
		}
		snap, err := database.ComputeMetrics()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
		metrics.Write(w, snap)
	})

	logger.Printf("argus metrics listening on %s/metrics", listen)
	srv := &http.Server{
		Addr:              listen,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
	return srv.ListenAndServe()
}
