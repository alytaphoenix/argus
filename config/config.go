package config

import (
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

type Config struct {
	Host          string              `toml:"host"`
	TokenID       string              `toml:"token_id"`
	Secret        string              `toml:"secret"`
	Username      string              `toml:"username"` // ticket auth (e.g. "root@pam"); takes priority over token
	Password      string              `toml:"password"`
	Insecure      bool                `toml:"insecure"`
	Globals       GlobalsConfig       `toml:"globals"`
	Bootstrap     BootstrapConfig     `toml:"bootstrap"`
	Salt          SaltConfig          `toml:"salt"`
	Nomad         NomadConfig         `toml:"nomad"`
	Defaults      DefaultsConfig      `toml:"defaults"`
	Prometheus    PrometheusConfig    `toml:"prometheus"`
	Technitium    TechnitiumConfig    `toml:"technitium"`
	StepCA        StepCAConfig        `toml:"stepca"`
	Traefik       TraefikConfig       `toml:"traefik"`
	TrueNAS       TrueNASConfig       `toml:"truenas"`
	Claude        ClaudeConfig        `toml:"claude"`
	Matchbox      MatchboxConfig      `toml:"matchbox"`
	CrowdSec      CrowdSecConfig      `toml:"crowdsec"`
	Wazuh         WazuhConfig         `toml:"wazuh"`
	Plex          PlexConfig          `toml:"plex"`
	Servarr       ServarrConfigs      `toml:"servarr"`
	Loki          LokiConfig          `toml:"loki"`
	HomeAssistant HomeAssistantConfig `toml:"homeassistant"`
	Hermes        HermesConfig        `toml:"hermes"`
	Tunnel        TunnelConfig        `toml:"tunnel"`
	SSO           SSOConfig           `toml:"sso"`
	Homepage      HomepageConfig      `toml:"homepage"`
	Recipes       RecipesConfig       `toml:"recipes"`
}

// PlexConfig configures the Plex Media Server integration.
type PlexConfig struct {
	URL      string `toml:"url"`      // e.g. http://192.168.1.50:32400
	Token    string `toml:"token"`    // X-Plex-Token; get from plex.tv/claim or prefs XML
	Insecure bool   `toml:"insecure"` // skip TLS verify for self-signed certs
	VMID     int    `toml:"vmid"`     // Proxmox VMID if Plex runs in a VM (for status badge)
	VMNode   string `toml:"vm_node"`  // Proxmox node name for the Plex VM
}

// ServarrConfigs holds per-app settings for the *arr family.
type ServarrConfigs struct {
	Sonarr    ServarrAppConfig `toml:"sonarr"`
	Radarr    ServarrAppConfig `toml:"radarr"`
	Lidarr    ServarrAppConfig `toml:"lidarr"`
	Readarr   ServarrAppConfig `toml:"readarr"`
	Whisparr  ServarrAppConfig `toml:"whisparr"`
	Prowlarr  ServarrAppConfig `toml:"prowlarr"`
	Bazarr    ServarrAppConfig `toml:"bazarr"`
	Overseerr ServarrAppConfig `toml:"overseerr"`
	Tautulli  ServarrAppConfig `toml:"tautulli"`
}

// ServarrAppConfig is config for one *arr app instance.
type ServarrAppConfig struct {
	URL      string `toml:"url"`
	APIKey   string `toml:"api_key"`
	Insecure bool   `toml:"insecure"`
	VMID     int    `toml:"vmid"` // Proxmox VMID if the service runs in a VM
	VMNode   string `toml:"vm_node"`
}

// GlobalsConfig sets cross-cutting defaults applied throughout argus.
// Values here are used as the base; more specific sections (e.g. [defaults])
// override them where they overlap.
type GlobalsConfig struct {
	// SSHUser is the default SSH username for all node and VM connections.
	// Overrides defaults.ssh_user if set. Default: local username
	SSHUser string `toml:"ssh_user"`

	// SSHKey is the path to an SSH private key file (e.g. ~/.ssh/id_ed25519).
	// If empty, the SSH agent / default key is used.
	SSHKey string `toml:"ssh_key"`

	// Domain is the homelab base domain (e.g. "homelab.local").
	// Used as the default searchdomain and for service hostname resolution.
	Domain string `toml:"domain"`

	// Timezone is used for log display and scheduled tasks (IANA format, e.g. "America/New_York").
	Timezone string `toml:"timezone"`

	// AdminEmail is the operator contact address for notifications / CA certs.
	AdminEmail string `toml:"admin_email"`
}

// BootstrapConfig configures the first-run platform bootstrap.
type BootstrapConfig struct {
	SSHUser      string `toml:"ssh_user"`       // SSH user for the Proxmox host (default root)
	SSHKey       string `toml:"ssh_key"`        // private key path; falls back to [globals] ssh_key
	SaltMasterID string `toml:"salt_master_id"` // optional override; defaults to [salt] master_minion
	SaltAPIURL   string `toml:"salt_api_url"`   // optional override; defaults to [salt] url or https://<host>:8000
	SaltAPIUser  string `toml:"salt_api_user"`  // optional override; defaults to [salt] username or saltapi
}

// ResolvedSaltAPI holds the effective salt-api connection settings used by
// the platform bootstrap and stack operations.
type ResolvedSaltAPI struct {
	MasterID string // minion ID of the salt master ("" → caller substitutes node name)
	APIURL   string // salt-api base URL
	APIUser  string // PAM/eauth user for salt-api
}

// ResolveSaltAPI derives the effective salt-api settings. [salt] is the
// single source of truth — configure it once and the Salt tab, bootstrap,
// and stack operations all use it. The [bootstrap] salt_* fields are
// optional overrides for operators whose salt-api lives elsewhere.
//
// Precedence per field: [bootstrap] override → [salt] value → derived
// default (API URL: same scheme/host as the Proxmox API with port 8000;
// user: "saltapi"). MasterID stays "" when underived so callers can
// substitute the first Proxmox node name before falling back to "proxmox".
func (cfg *Config) ResolveSaltAPI() ResolvedSaltAPI {
	r := ResolvedSaltAPI{
		MasterID: cfg.Bootstrap.SaltMasterID,
		APIURL:   cfg.Bootstrap.SaltAPIURL,
		APIUser:  cfg.Bootstrap.SaltAPIUser,
	}
	if r.MasterID == "" {
		r.MasterID = cfg.Salt.MasterMinion
	}
	if r.APIURL == "" {
		r.APIURL = cfg.Salt.URL
	}
	if r.APIUser == "" {
		r.APIUser = cfg.Salt.Username
	}
	if r.APIURL == "" {
		r.APIURL = deriveSaltAPIURL(cfg.Host)
	}
	if r.APIUser == "" {
		r.APIUser = "saltapi"
	}
	return r
}

// deriveSaltAPIURL derives the default salt-api URL from the Proxmox API
// address: same scheme and hostname, port 8000 (salt-api's default port).
// Schemeless hosts are treated as https. Returns "" when the host cannot
// be parsed.
func deriveSaltAPIURL(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if !strings.Contains(host, "://") {
		host = "https://" + host
	}
	u, err := url.Parse(host)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	scheme := u.Scheme
	if scheme == "" {
		scheme = "https"
	}
	return scheme + "://" + u.Hostname() + ":8000"
}

// MatchboxConfig configures the Matchbox PXE provisioning server.
type MatchboxConfig struct {
	URL   string `toml:"url"`   // e.g. http://matchbox.local:8080
	Token string `toml:"token"` // optional bearer token
}

// CrowdSecConfig configures the CrowdSec Local API.
type CrowdSecConfig struct {
	URL    string `toml:"url"`     // e.g. http://localhost:8080
	APIKey string `toml:"api_key"` // LAPI key from cscli bouncers add
}

// WazuhConfig configures the Wazuh REST API.
type WazuhConfig struct {
	URL      string `toml:"url"`      // e.g. https://wazuh-manager:55000
	Username string `toml:"username"` // wazuh-wui or similar
	Password string `toml:"password"`
	// Insecure skips TLS verification. TLS is verified by default; Wazuh
	// commonly ships with a self-signed cert, so operators who cannot install
	// the CA must explicitly set insecure = true (see NewWazuhClient).
	Insecure *bool `toml:"insecure"`
}

// ClaudeConfig configures the Anthropic Claude API for AI-powered recommendations.
type ClaudeConfig struct {
	APIKey string `toml:"api_key"` // Anthropic API key; also read from ANTHROPIC_API_KEY
	Model  string `toml:"model"`   // defaults to claude-sonnet-4-6
}

// TrueNASConfig configures TrueNAS SCALE/CORE monitoring.
type TrueNASConfig struct {
	URL      string `toml:"url"`      // e.g. https://truenas.local
	APIKey   string `toml:"api_key"`  // TrueNAS UI → System → API Keys
	Insecure bool   `toml:"insecure"` // skip TLS verify for self-signed certs
}

// TechnitiumConfig configures the Technitium DNS server integration.
type TechnitiumConfig struct {
	URL    string `toml:"url"`     // e.g. http://dns.local:5380
	Token  string `toml:"token"`   // API token from Technitium admin panel
	DoHURL string `toml:"doh_url"` // optional DNS-over-HTTPS endpoint, e.g. https://dns.example.com/dns-query — enables the Apple encrypted-DNS profile on the homepage /dns page
}

// StepCAConfig configures the Smallstep step-ca integration.
type StepCAConfig struct {
	URL             string `toml:"url"`              // e.g. https://ca.local:8443
	Fingerprint     string `toml:"fingerprint"`      // root cert fingerprint for verification
	ACMEProvisioner string `toml:"acme_provisioner"` // ACME provisioner name (default acme)
	ACMEURL         string `toml:"acme_url"`         // explicit ACME directory URL
}

// ACMEEndpoint returns the step-ca ACME directory URL, or "" when ACME is not
// configured. The default is <url>/acme/<provisioner>/directory.
func (c StepCAConfig) ACMEEndpoint() string {
	if c.ACMEURL != "" {
		return strings.TrimSpace(c.ACMEURL)
	}
	if c.URL == "" || c.ACMEProvisioner == "" {
		return ""
	}
	return strings.TrimRight(c.URL, "/") + "/acme/" + c.ACMEProvisioner + "/directory"
}

// TraefikConfig configures the ingress used for automatic service DNS/TLS.
type TraefikConfig struct {
	// IngressIP is the address clients and step-ca use to reach Traefik.
	// Defaults to the Proxmox host when empty.
	IngressIP string `toml:"ingress_ip"`
}

// SSOConfig configures single sign-on for services via an Authelia-style
// forward-auth provider on Traefik. Configured when URL is set.
type SSOConfig struct {
	// URL is the provider's internal address Traefik calls for verification
	// (e.g. http://192.168.0.42:9091 — the authelia container).
	URL string `toml:"url"`
	// Portal is the public login URL users are redirected to
	// (e.g. https://auth.example.com).
	Portal string `toml:"portal"`
	// Domain is the session cookie domain; defaults to globals.domain.
	Domain string `toml:"domain"`
	// Node is the salt minion running Authelia; defaults to the salt master
	// minion. Used by `argus sso` user-management commands.
	Node string `toml:"node"`
	// UsersPath is the path to users_database.yml on the node; defaults to
	// /etc/authelia/users_database.yml.
	UsersPath string `toml:"users_path"`
}

// HomepageConfig configures the dynamic homelab index page server.
// Empty Listen disables it.
type HomepageConfig struct {
	// Listen is the address the index server binds, e.g. "127.0.0.1:8080".
	// Defaults to loopback; only use "0.0.0.0" behind a firewall or
	// authenticated reverse proxy — the page lists every service.
	Listen string `toml:"listen"`
	// Title is the page heading; defaults to "Homelab".
	Title string `toml:"title"`
}

// HomeAssistantConfig configures the Home Assistant integration.
type HomeAssistantConfig struct {
	URL      string `toml:"url"`      // e.g. http://homeassistant.local:8123
	Token    string `toml:"token"`    // Long-lived access token
	Insecure bool   `toml:"insecure"` // skip TLS verify for self-signed certs
}

// HermesConfig configures the Hermes agent integration for AI-powered automation.
type HermesConfig struct {
	URL         string `toml:"url"`          // e.g. http://hermes.local:8080
	APIKey      string `toml:"api_key"`      // Bearer token if auth enabled
	Insecure    bool   `toml:"insecure"`     // skip TLS verify
	SaltTarget  string `toml:"salt_target"`  // minion ID where Hermes + signal-cli run
	SignalPhone string `toml:"signal_phone"` // registered Signal account number, e.g. +15555550100
}

// TunnelConfig configures the Cloudflare Tunnel used to expose selected
// services publicly. Configured when TunnelID is set.
type TunnelConfig struct {
	Node            string `toml:"node"`             // minion running cloudflared; defaults to the salt master minion
	TunnelID        string `toml:"tunnel_id"`        // Cloudflare tunnel UUID
	CredentialsFile string `toml:"credentials_file"` // path on the node, default /etc/cloudflared/credentials.json
	ConfigPath      string `toml:"config_path"`      // path on the node, default /etc/cloudflared/config.yml
	Domain          string `toml:"domain"`           // public zone for tunnel hostnames; defaults to globals.domain
}

// LokiConfig configures optional Grafana Loki log browsing in the Metrics screen.
type LokiConfig struct {
	URL      string `toml:"url"`      // e.g. http://loki:3100
	Token    string `toml:"token"`    // Bearer token (leave empty if auth disabled)
	Insecure bool   `toml:"insecure"` // skip TLS verify for self-signed certs
}

// PrometheusConfig configures optional Prometheus integration.
type PrometheusConfig struct {
	// URL is the Prometheus server to query (e.g. http://localhost:9090).
	// Leave empty to disable Prometheus-backed panels in the metrics screen.
	URL string `toml:"url"`
	// Token is an optional Bearer token for Prometheus with auth enabled.
	Token string `toml:"token"`
	// Listen is the address for argus's own metrics server
	// (e.g. ":9099"). Leave empty to disable.
	Listen string `toml:"listen"`
}

type DefaultsConfig struct {
	TemplateID    int    `toml:"template_id"`
	CPUCores      int    `toml:"cpu_cores"`
	MemoryMB      int    `toml:"memory_mb"`
	DiskGB        int    `toml:"disk_gb"`
	Storage       string `toml:"storage"`
	Bridge        string `toml:"bridge"`
	OSType        string `toml:"ostype"`
	SSHUser       string `toml:"ssh_user"`
	CIUser        string `toml:"ci_user"`
	CISSHKey      string `toml:"ci_ssh_key"`
	CIIPConfig    string `toml:"ci_ipconfig"`
	Nameserver    string `toml:"nameserver"`
	SearchDomain  string `toml:"searchdomain"`
	BackupStorage string `toml:"backup_storage"` // Proxmox storage ID for backup listing, e.g. "pbs"
}

type NomadConfig struct {
	URL   string `toml:"url"`
	Token string `toml:"token"` // ACL token; leave empty if ACLs are disabled
}

type SaltConfig struct {
	URL          string `toml:"url"`
	Username     string `toml:"username"`
	Password     string `toml:"password"`
	Eauth        string `toml:"eauth"`         // defaults to "pam"
	Insecure     bool   `toml:"insecure"`      // skip TLS verify
	MasterMinion string `toml:"master_minion"` // minion ID of the salt-master host (for file writes)
	PillarBase   string `toml:"pillar_base"`   // pillar root on master, default /srv/pillar
	StateBase    string `toml:"state_base"`    // state root on master, default /srv/salt
}

// envAny returns the first non-empty value among the given env var names,
// checked in order. Used to prefer the current ARGUS_* name while still
// honoring the pre-rename RATATASKR_* name for anyone with it already set.
func envAny(names ...string) string {
	for _, name := range names {
		if v := os.Getenv(name); v != "" {
			return v
		}
	}
	return ""
}

func Load() (*Config, error) {
	cfg := &Config{}

	if path, err := defaultPath(); err == nil {
		migrateLegacyConfig(path)
		if _, err := os.Stat(path); err == nil {
			if _, err := toml.DecodeFile(path, cfg); err != nil {
				return nil, fmt.Errorf("parsing %s: %w", path, err)
			}
		}
	}

	// Environment variables override file values
	if v := os.Getenv("PROXMOX_HOST"); v != "" {
		cfg.Host = v
	}
	if v := os.Getenv("PROXMOX_TOKEN_ID"); v != "" {
		cfg.TokenID = v
	}
	if v := os.Getenv("PROXMOX_SECRET"); v != "" {
		cfg.Secret = v
	}
	if v := os.Getenv("PROXMOX_USERNAME"); v != "" {
		cfg.Username = v
	}
	if v := os.Getenv("PROXMOX_PASSWORD"); v != "" {
		cfg.Password = v
	}
	if os.Getenv("PROXMOX_INSECURE") == "1" {
		cfg.Insecure = true
	}
	if v := os.Getenv("SALT_URL"); v != "" {
		cfg.Salt.URL = v
	}
	if v := os.Getenv("SALT_USERNAME"); v != "" {
		cfg.Salt.Username = v
	}
	if v := os.Getenv("SALT_PASSWORD"); v != "" {
		cfg.Salt.Password = v
	}
	if v := os.Getenv("NOMAD_URL"); v != "" {
		cfg.Nomad.URL = v
	}
	if v := os.Getenv("NOMAD_TOKEN"); v != "" {
		cfg.Nomad.Token = v
	}
	if v := os.Getenv("PROMETHEUS_URL"); v != "" {
		cfg.Prometheus.URL = v
	}
	if v := os.Getenv("PROMETHEUS_TOKEN"); v != "" {
		cfg.Prometheus.Token = v
	}
	if v := envAny("ARGUS_METRICS_LISTEN", "RATATASKR_METRICS_LISTEN"); v != "" {
		cfg.Prometheus.Listen = v
	}
	if v := os.Getenv("TECHNITIUM_URL"); v != "" {
		cfg.Technitium.URL = v
	}
	if v := os.Getenv("TECHNITIUM_TOKEN"); v != "" {
		cfg.Technitium.Token = v
	}
	if v := os.Getenv("STEPCA_URL"); v != "" {
		cfg.StepCA.URL = v
	}
	if v := os.Getenv("STEPCA_ACME_PROVISIONER"); v != "" {
		cfg.StepCA.ACMEProvisioner = v
	}
	if v := os.Getenv("STEPCA_ACME_URL"); v != "" {
		cfg.StepCA.ACMEURL = v
	}
	if v := os.Getenv("TRAEFIK_INGRESS_IP"); v != "" {
		cfg.Traefik.IngressIP = v
	}
	if v := os.Getenv("ANTHROPIC_API_KEY"); v != "" {
		cfg.Claude.APIKey = v
	}
	if v := os.Getenv("MATCHBOX_URL"); v != "" {
		cfg.Matchbox.URL = v
	}
	if v := os.Getenv("MATCHBOX_TOKEN"); v != "" {
		cfg.Matchbox.Token = v
	}
	if v := os.Getenv("CROWDSEC_URL"); v != "" {
		cfg.CrowdSec.URL = v
	}
	if v := os.Getenv("CROWDSEC_API_KEY"); v != "" {
		cfg.CrowdSec.APIKey = v
	}
	if v := os.Getenv("WAZUH_URL"); v != "" {
		cfg.Wazuh.URL = v
	}
	if v := os.Getenv("WAZUH_USERNAME"); v != "" {
		cfg.Wazuh.Username = v
	}
	if v := os.Getenv("WAZUH_PASSWORD"); v != "" {
		cfg.Wazuh.Password = v
	}
	if v := os.Getenv("TRUENAS_URL"); v != "" {
		cfg.TrueNAS.URL = v
	}
	if v := os.Getenv("TRUENAS_API_KEY"); v != "" {
		cfg.TrueNAS.APIKey = v
	}

	// Globals env overrides
	if v := envAny("ARGUS_SSH_USER", "RATATASKR_SSH_USER"); v != "" {
		cfg.Globals.SSHUser = v
	}
	if v := envAny("ARGUS_SSH_KEY", "RATATASKR_SSH_KEY"); v != "" {
		cfg.Globals.SSHKey = v
	}
	if v := envAny("ARGUS_DOMAIN", "RATATASKR_DOMAIN"); v != "" {
		cfg.Globals.Domain = v
	}
	if v := envAny("ARGUS_TIMEZONE", "RATATASKR_TIMEZONE"); v != "" {
		cfg.Globals.Timezone = v
	}
	if v := os.Getenv("ARGUS_BOOTSTRAP_SSH_USER"); v != "" {
		cfg.Bootstrap.SSHUser = v
	}
	if v := os.Getenv("ARGUS_BOOTSTRAP_SSH_KEY"); v != "" {
		cfg.Bootstrap.SSHKey = v
	}
	if v := os.Getenv("ARGUS_BOOTSTRAP_SALT_MASTER_ID"); v != "" {
		cfg.Bootstrap.SaltMasterID = v
	}
	if v := os.Getenv("ARGUS_BOOTSTRAP_SALT_API_URL"); v != "" {
		cfg.Bootstrap.SaltAPIURL = v
	}
	if v := os.Getenv("ARGUS_BOOTSTRAP_SALT_API_USER"); v != "" {
		cfg.Bootstrap.SaltAPIUser = v
	}

	// Apply globals → propagate to sub-sections if not already set.
	cfg.ApplyGlobals()

	return cfg, nil
}

// Validate checks that the required Proxmox credentials are present.
// Called after all sources (file, env, keyring overlay) have been merged,
// so secrets stored only in the macOS Keychain are accepted.
func (cfg *Config) Validate() error {
	if cfg.Host == "" {
		p, _ := defaultPath()
		return fmt.Errorf("PROXMOX_HOST not set and no config at %s", p)
	}
	if cfg.Username != "" {
		if cfg.Password == "" {
			return fmt.Errorf("PROXMOX_PASSWORD required for ticket auth with username %q (config, env, or Keychain)", cfg.Username)
		}
		return nil
	}
	if cfg.TokenID == "" || cfg.Secret == "" {
		return fmt.Errorf("PROXMOX_TOKEN_ID and PROXMOX_SECRET (or username/password for ticket auth) required (config, env, or Keychain)")
	}
	return nil
}

// defaultSSHUser returns the current local username, with a portable fallback.
// This keeps the public release from baking one developer's username into the
// default configuration.
func defaultSSHUser() string {
	for _, key := range []string{"USER", "USERNAME"} {
		if v := strings.TrimSpace(os.Getenv(key)); v != "" {
			return v
		}
	}
	return "root"
}

// ApplyGlobals propagates [globals] settings into sub-sections that support them.
// Called after all config sources (file + env) are merged. Sub-section values
// that are already set explicitly are never overwritten.
func (cfg *Config) ApplyGlobals() {
	g := &cfg.Globals

	// Default SSH user: globals → defaults.ssh_user → local username.
	if g.SSHUser == "" {
		g.SSHUser = defaultSSHUser()
	}
	if cfg.Defaults.SSHUser == "" {
		cfg.Defaults.SSHUser = g.SSHUser
	}

	// Default domain → defaults.searchdomain
	if g.Domain != "" && cfg.Defaults.SearchDomain == "" {
		cfg.Defaults.SearchDomain = g.Domain
	}

	// Default timezone
	if g.Timezone == "" {
		g.Timezone = "UTC"
	}

	// step-ca ACME is the default certificate path once a CA URL is present.
	// The conventional provisioner created by `step ca provisioner add acme`
	// is named "acme"; an explicit empty value is impossible to distinguish
	// from an unset one in TOML, so default it here.
	if cfg.StepCA.URL != "" && cfg.StepCA.ACMEProvisioner == "" {
		cfg.StepCA.ACMEProvisioner = "acme"
	}

	// Bootstrap defaults. The Proxmox host normally uses root over SSH.
	// Salt settings are NOT defaulted here: ResolveSaltAPI derives them from
	// [salt] at use time, so a default written here would shadow [salt].
	if cfg.Bootstrap.SSHUser == "" {
		cfg.Bootstrap.SSHUser = "root"
	}
	if cfg.Bootstrap.SSHKey == "" {
		cfg.Bootstrap.SSHKey = g.SSHKey
	}
}

func defaultPath() (string, error) {
	if v := os.Getenv("ARGUS_CONFIG"); v != "" {
		return v, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "argus", "config.toml"), nil
}

// legacyPath returns the pre-rename config location (~/.config/ratataskr/config.toml).
func legacyPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "ratataskr", "config.toml"), nil
}

// migrateLegacyConfig copies a config.toml found at the pre-rename location
// into path, if path doesn't exist yet. Best-effort; the old file is left in
// place. This lets existing ratataskr installs pick up seamlessly under the
// argus config dir without losing their Proxmox setup.
func migrateLegacyConfig(path string) {
	if _, err := os.Stat(path); err == nil {
		return
	}
	old, err := legacyPath()
	if err != nil {
		return
	}
	data, err := os.ReadFile(old)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	_ = os.WriteFile(path, data, 0o600)
}

// SaveProxmoxSetup writes a minimal config file from the first-run setup
// screen using ticket auth (username/password). The password is stored in the
// Keychain, never in the file. Other integrations are introspected at runtime
// or added to the file by hand.
//
// ciSSHKey is the canonical public key new VMs are provisioned with; it is
// always written to [defaults] ci_ssh_key so provisioning has a default.
//
// Deliberately NOT written: [globals] ssh_key. The keypair argus generates
// at first run is for cloud-init on future VMs — it is not authorized on the
// Proxmox host itself, so writing its private key path as the global SSH key
// made the platform bootstrap try (and fail) to SSH to the host with it.
// Host SSH credentials belong in [bootstrap] ssh_user/ssh_key, set explicitly
// by the operator.
func SaveProxmoxSetup(host, username string, insecure bool, ciSSHKey string) error {
	return saveProxmoxSetup(host, "username", username, "Password", "proxmox_password", insecure, ciSSHKey)
}

// SaveProxmoxTokenSetup is SaveProxmoxSetup for API-token auth: it writes
// token_id instead of username. The token secret is stored in the Keychain
// (key: proxmox_secret), never in the file.
func SaveProxmoxTokenSetup(host, tokenID string, insecure bool, ciSSHKey string) error {
	return saveProxmoxSetup(host, "token_id", tokenID, "API token secret", "proxmox_secret", insecure, ciSSHKey)
}

// saveProxmoxSetup writes the minimal first-run config shared by both auth
// modes. authField/authValue are the TOML key/value for the identity
// (username or token_id); secretDesc/keychainKey describe the secret that
// lives in the Keychain instead of the file.
func saveProxmoxSetup(host, authField, authValue, secretDesc, keychainKey string, insecure bool, ciSSHKey string) error {
	path, err := defaultPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	content := fmt.Sprintf(`# Generated by argus first-run setup.
# %s is stored in the macOS Keychain (key: %s).
# See config.toml.example for optional integrations (salt, nomad, plex, ...).
# Host SSH for the platform bootstrap: set [bootstrap] ssh_user/ssh_key.
host     = %q
%s = %q
insecure = %v
`, secretDesc, keychainKey, host, authField, authValue, insecure)
	content += fmt.Sprintf("\n[defaults]\nci_ssh_key = %q\n", ciSSHKey)
	return os.WriteFile(path, []byte(content), 0o600)
}

// RecipesConfig configures the recipe servers argus can browse and install
// shareable stack recipes from. Each server is any static HTTP(S) host
// serving an index.json plus one .toml file per recipe. Dir optionally points
// at a local recipe repository directory (which may be a git checkout): the
// TUI wizard scans it like a server, and stacks created in the wizard are
// published into it automatically.
type RecipesConfig struct {
	Dir     string               `toml:"dir"` // local recipe repo directory, ~ expanded
	Servers []RecipeServerConfig `toml:"servers"`
}

// RecipeServerConfig is one recipe source in config.toml.
type RecipeServerConfig struct {
	Name  string `toml:"name"`  // short label, e.g. "local" or "community"
	URL   string `toml:"url"`   // base URL serving index.json, e.g. "https://recipes.example.com"
	Token string `toml:"token"` // optional bearer token for private servers
}
