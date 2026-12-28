package ui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"

	"github.com/alytaphoenix/argus/config"
	gkr "github.com/alytaphoenix/argus/keyring"
)

// cfgField describes one editable row in the config editor.
type cfgField struct {
	label       string
	hint        string
	placeholder string // shown as a dim hint when empty; never pre-filled into the input
	isSecret    bool   // Keychain-managed; shown grayed out, not editable here
	isBool      bool   // toggle with space/enter
	isInt       bool   // value must parse as an integer on commit
	isURL       bool   // value must be empty or an http(s) URL on commit
	keychainKey string // for secret fields: the Keychain key name

	get func(*config.Config) string
	set func(*config.Config, string)
}

// cfgSection groups fields under a tab.
type cfgSection struct {
	title  string
	fields []*cfgField
}

// ConfigEditorModel is a Bubbletea model for editing ~/.config/argus/config.toml.
type ConfigEditorModel struct {
	cfg         *config.Config
	sections    []cfgSection
	section     int
	row         int
	editing     bool
	input       textinput.Model
	dirty       bool
	saved       bool
	confirmQuit bool // set after a first q/ctrl+c with unsaved changes; second press quits
	errMsg      string
	width       int
	height      int
}

func strField(label, hint, placeholder string,
	get func(*config.Config) string,
	set func(*config.Config, string)) *cfgField {
	return &cfgField{label: label, hint: hint, placeholder: placeholder, get: get, set: set}
}

// urlField is a strField whose value must be empty or an http(s) URL —
// validated on commit so a typo like "pve.local:8006" never gets saved.
func urlField(label, hint, placeholder string,
	get func(*config.Config) string,
	set func(*config.Config, string)) *cfgField {
	f := strField(label, hint, placeholder, get, set)
	f.isURL = true
	return f
}

func boolField(label, hint string,
	get func(*config.Config) bool,
	set func(*config.Config, bool)) *cfgField {
	return &cfgField{
		label:  label,
		hint:   hint,
		isBool: true,
		get: func(c *config.Config) string {
			return strconv.FormatBool(get(c))
		},
		set: func(c *config.Config, v string) {
			b, _ := strconv.ParseBool(v)
			set(c, b)
		},
	}
}

func intField(label, hint, placeholder string,
	get func(*config.Config) int,
	set func(*config.Config, int)) *cfgField {
	return &cfgField{
		label:       label,
		hint:        hint,
		placeholder: placeholder,
		isInt:       true,
		get: func(c *config.Config) string {
			if n := get(c); n != 0 {
				return strconv.Itoa(n)
			}
			return ""
		},
		set: func(c *config.Config, v string) {
			if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil {
				set(c, n)
			} else {
				set(c, 0)
			}
		},
	}
}

func secretField(label, hint, keychainKey string) *cfgField {
	return &cfgField{
		label:       label,
		hint:        hint,
		isSecret:    true,
		keychainKey: keychainKey,
		get:         func(*config.Config) string { return "" },
		set:         func(*config.Config, string) {},
	}
}

// concatFields joins field groups into one slice (Go cannot mix variadic
// expansions with regular arguments in a single append call).
func concatFields(groups ...[]*cfgField) []*cfgField {
	var out []*cfgField
	for _, g := range groups {
		out = append(out, g...)
	}
	return out
}

// servarrAppFields returns the five editable fields for one *arr app: URL,
// API key (Keychain-backed), insecure toggle, and the Proxmox VMID/node used
// for status badges. keyHint describes where to find the key in the app's UI.
func servarrAppFields(name, urlPlaceholder, keyHint, apiKey string, get func(*config.Config) *config.ServarrAppConfig) []*cfgField {
	return []*cfgField{
		urlField(name+" url", name, urlPlaceholder,
			func(c *config.Config) string { return get(c).URL },
			func(c *config.Config, v string) { get(c).URL = v }),
		secretField(name+" api_key", keyHint+" — store via Keys screen", apiKey),
		boolField(name+" insecure", "skip TLS verify for "+name,
			func(c *config.Config) bool { return get(c).Insecure },
			func(c *config.Config, v bool) { get(c).Insecure = v }),
		intField(name+" vmid", "Proxmox VMID of the "+name+" VM (for status badge)", "0",
			func(c *config.Config) int { return get(c).VMID },
			func(c *config.Config, v int) { get(c).VMID = v }),
		strField(name+" vm_node", "Proxmox node hosting "+name, "pve1",
			func(c *config.Config) string { return get(c).VMNode },
			func(c *config.Config, v string) { get(c).VMNode = v }),
	}
}

func buildCfgSections(cfg *config.Config) []cfgSection {
	_ = cfg // sections reference cfg via closures
	return []cfgSection{
		{
			title: "Proxmox",
			fields: []*cfgField{
				urlField("host", "required: Proxmox VE API address", "https://pve.homelab.local:8006",
					func(c *config.Config) string { return c.Host },
					func(c *config.Config, v string) { c.Host = v }),
				strField("token_id", "API token (Datacenter→Permissions→API Tokens)", "user@pam!argus",
					func(c *config.Config) string { return c.TokenID },
					func(c *config.Config, v string) { c.TokenID = v }),
				secretField("secret", "API token secret — store via Keys screen", gkr.KeyProxmoxSecret),
				strField("username", "ticket auth instead of token e.g. root@pam", "root@pam",
					func(c *config.Config) string { return c.Username },
					func(c *config.Config, v string) { c.Username = v }),
				secretField("password", "ticket auth password — store via Keys screen", gkr.KeyProxmoxPassword),
				boolField("insecure", "skip TLS verify for self-signed certs",
					func(c *config.Config) bool { return c.Insecure },
					func(c *config.Config, v bool) { c.Insecure = v }),
			},
		},
		{
			title: "Globals",
			fields: []*cfgField{
				strField("ssh_user", "default SSH username across all integrations", "admin",
					func(c *config.Config) string { return c.Globals.SSHUser },
					func(c *config.Config, v string) { c.Globals.SSHUser = v }),
				strField("ssh_key", "path to SSH private key (empty = use ssh-agent)", "~/.ssh/id_ed25519",
					func(c *config.Config) string { return c.Globals.SSHKey },
					func(c *config.Config, v string) { c.Globals.SSHKey = v }),
				strField("domain", "homelab base domain e.g. homelab.local", "homelab.local",
					func(c *config.Config) string { return c.Globals.Domain },
					func(c *config.Config, v string) { c.Globals.Domain = v }),
				strField("timezone", "IANA timezone e.g. America/New_York", "UTC",
					func(c *config.Config) string { return c.Globals.Timezone },
					func(c *config.Config, v string) { c.Globals.Timezone = v }),
				strField("admin_email", "operator email for cert SANs / notifications", "admin@homelab.local",
					func(c *config.Config) string { return c.Globals.AdminEmail },
					func(c *config.Config, v string) { c.Globals.AdminEmail = v }),
			},
		},
		{
			title: "VM Defaults",
			fields: []*cfgField{
				intField("template_id", "Proxmox VMID of your cloud-init template", "9000",
					func(c *config.Config) int { return c.Defaults.TemplateID },
					func(c *config.Config, v int) { c.Defaults.TemplateID = v }),
				intField("cpu_cores", "default vCPU count for new VMs", "2",
					func(c *config.Config) int { return c.Defaults.CPUCores },
					func(c *config.Config, v int) { c.Defaults.CPUCores = v }),
				intField("memory_mb", "default RAM in MiB", "2048",
					func(c *config.Config) int { return c.Defaults.MemoryMB },
					func(c *config.Config, v int) { c.Defaults.MemoryMB = v }),
				intField("disk_gb", "default disk size in GiB", "20",
					func(c *config.Config) int { return c.Defaults.DiskGB },
					func(c *config.Config, v int) { c.Defaults.DiskGB = v }),
				strField("storage", "Proxmox storage pool ID", "local-lvm",
					func(c *config.Config) string { return c.Defaults.Storage },
					func(c *config.Config, v string) { c.Defaults.Storage = v }),
				strField("bridge", "network bridge", "vmbr0",
					func(c *config.Config) string { return c.Defaults.Bridge },
					func(c *config.Config, v string) { c.Defaults.Bridge = v }),
				strField("ostype", "guest OS type", "l26",
					func(c *config.Config) string { return c.Defaults.OSType },
					func(c *config.Config, v string) { c.Defaults.OSType = v }),
				strField("ssh_user", "default SSH user for new VMs", "ubuntu",
					func(c *config.Config) string { return c.Defaults.SSHUser },
					func(c *config.Config, v string) { c.Defaults.SSHUser = v }),
				strField("ci_user", "cloud-init username", "ubuntu",
					func(c *config.Config) string { return c.Defaults.CIUser },
					func(c *config.Config, v string) { c.Defaults.CIUser = v }),
				strField("ci_ssh_key", "cloud-init public key (paste ssh-rsa / ed25519 pub key)", "",
					func(c *config.Config) string { return c.Defaults.CISSHKey },
					func(c *config.Config, v string) { c.Defaults.CISSHKey = v }),
				strField("ci_ipconfig", "IP config for new VMs", "ip=dhcp",
					func(c *config.Config) string { return c.Defaults.CIIPConfig },
					func(c *config.Config, v string) { c.Defaults.CIIPConfig = v }),
				strField("nameserver", "DNS server for new VMs", "1.1.1.1",
					func(c *config.Config) string { return c.Defaults.Nameserver },
					func(c *config.Config, v string) { c.Defaults.Nameserver = v }),
				strField("searchdomain", "DNS search domain for new VMs", "homelab.local",
					func(c *config.Config) string { return c.Defaults.SearchDomain },
					func(c *config.Config, v string) { c.Defaults.SearchDomain = v }),
				strField("backup_storage", "Proxmox storage ID for backup listing e.g. pbs", "pbs",
					func(c *config.Config) string { return c.Defaults.BackupStorage },
					func(c *config.Config, v string) { c.Defaults.BackupStorage = v }),
			},
		},
		{
			title: "Salt",
			fields: []*cfgField{
				urlField("url", "salt-api endpoint", "https://salt.homelab.local:8000",
					func(c *config.Config) string { return c.Salt.URL },
					func(c *config.Config, v string) { c.Salt.URL = v }),
				strField("username", "salt-api user", "saltapi",
					func(c *config.Config) string { return c.Salt.Username },
					func(c *config.Config, v string) { c.Salt.Username = v }),
				secretField("password", "salt-api password — store via Keys screen", gkr.KeySaltPassword),
				strField("eauth", "auth backend: pam, ldap, or file", "pam",
					func(c *config.Config) string { return c.Salt.Eauth },
					func(c *config.Config, v string) { c.Salt.Eauth = v }),
				boolField("insecure", "skip TLS verify",
					func(c *config.Config) bool { return c.Salt.Insecure },
					func(c *config.Config, v bool) { c.Salt.Insecure = v }),
				strField("master_minion", "minion ID of the salt-master (for pillar writes)", "salt-master",
					func(c *config.Config) string { return c.Salt.MasterMinion },
					func(c *config.Config, v string) { c.Salt.MasterMinion = v }),
				strField("pillar_base", "pillar root on master", "/srv/pillar",
					func(c *config.Config) string { return c.Salt.PillarBase },
					func(c *config.Config, v string) { c.Salt.PillarBase = v }),
				strField("state_base", "state root on master", "/srv/salt",
					func(c *config.Config) string { return c.Salt.StateBase },
					func(c *config.Config, v string) { c.Salt.StateBase = v }),
			},
		},
		{
			title: "Nomad",
			fields: []*cfgField{
				urlField("url", "Nomad API endpoint", "http://nomad.homelab.local:4646",
					func(c *config.Config) string { return c.Nomad.URL },
					func(c *config.Config, v string) { c.Nomad.URL = v }),
				secretField("token", "ACL token (leave unset if ACLs are disabled)", gkr.KeyNomadToken),
			},
		},
		{
			title: "Metrics",
			fields: []*cfgField{
				urlField("prometheus url", "Prometheus query endpoint", "http://prometheus.homelab.local:9090",
					func(c *config.Config) string { return c.Prometheus.URL },
					func(c *config.Config, v string) { c.Prometheus.URL = v }),
				secretField("prometheus token", "Bearer token if auth enabled", gkr.KeyPrometheusToken),
				strField("prometheus listen", "bind address for argus's own /metrics endpoint", ":9099",
					func(c *config.Config) string { return c.Prometheus.Listen },
					func(c *config.Config, v string) { c.Prometheus.Listen = v }),
				urlField("loki url", "Loki log query endpoint", "http://loki.homelab.local:3100",
					func(c *config.Config) string { return c.Loki.URL },
					func(c *config.Config, v string) { c.Loki.URL = v }),
				secretField("loki token", "Bearer token if Loki is behind an auth proxy", gkr.KeyLokiToken),
				boolField("loki insecure", "skip TLS verify for Loki",
					func(c *config.Config) bool { return c.Loki.Insecure },
					func(c *config.Config, v bool) { c.Loki.Insecure = v }),
			},
		},
		{
			title: "Security",
			fields: []*cfgField{
				urlField("crowdsec url", "CrowdSec LAPI address", "http://localhost:8080",
					func(c *config.Config) string { return c.CrowdSec.URL },
					func(c *config.Config, v string) { c.CrowdSec.URL = v }),
				secretField("crowdsec api_key", "cscli bouncers add argus", gkr.KeyCrowdSecAPIKey),
				urlField("wazuh url", "Wazuh REST API", "https://wazuh-manager.homelab.local:55000",
					func(c *config.Config) string { return c.Wazuh.URL },
					func(c *config.Config, v string) { c.Wazuh.URL = v }),
				strField("wazuh username", "Wazuh API user", "wazuh-wui",
					func(c *config.Config) string { return c.Wazuh.Username },
					func(c *config.Config, v string) { c.Wazuh.Username = v }),
				secretField("wazuh password", "Wazuh API password — store via Keys screen", gkr.KeyWazuhPassword),
				boolField("wazuh insecure", "skip TLS verify (default off; set only for self-signed certs you cannot trust)",
					func(c *config.Config) bool { return c.Wazuh.Insecure != nil && *c.Wazuh.Insecure },
					func(c *config.Config, v bool) { c.Wazuh.Insecure = &v }),
			},
		},
		{
			title: "Services",
			fields: []*cfgField{
				urlField("truenas url", "TrueNAS REST API", "https://truenas.homelab.local",
					func(c *config.Config) string { return c.TrueNAS.URL },
					func(c *config.Config, v string) { c.TrueNAS.URL = v }),
				secretField("truenas api_key", "TrueNAS → System → API Keys → Add", gkr.KeyTrueNASAPIKey),
				boolField("truenas insecure", "skip TLS verify for TrueNAS",
					func(c *config.Config) bool { return c.TrueNAS.Insecure },
					func(c *config.Config, v bool) { c.TrueNAS.Insecure = v }),
				urlField("technitium url", "Technitium DNS admin API", "http://dns.homelab.local:5380",
					func(c *config.Config) string { return c.Technitium.URL },
					func(c *config.Config, v string) { c.Technitium.URL = v }),
				secretField("technitium token", "Technitium → Settings → API Keys", gkr.KeyTechnitiumToken),
				urlField("stepca url", "step-ca API", "https://ca.homelab.local:8443",
					func(c *config.Config) string { return c.StepCA.URL },
					func(c *config.Config, v string) { c.StepCA.URL = v }),
				strField("stepca fingerprint", "run: step ca fingerprint", "",
					func(c *config.Config) string { return c.StepCA.Fingerprint },
					func(c *config.Config, v string) { c.StepCA.Fingerprint = v }),
				strField("stepca acme_provisioner", "ACME provisioner name (default acme)", "acme",
					func(c *config.Config) string { return c.StepCA.ACMEProvisioner },
					func(c *config.Config, v string) { c.StepCA.ACMEProvisioner = v }),
				urlField("stepca acme_url", "explicit ACME directory URL (default derived from url + provisioner)", "",
					func(c *config.Config) string { return c.StepCA.ACMEURL },
					func(c *config.Config, v string) { c.StepCA.ACMEURL = v }),
				strField("traefik ingress_ip", "Traefik ingress IP for service DNS/TLS (default: Proxmox host)", "192.168.1.10",
					func(c *config.Config) string { return c.Traefik.IngressIP },
					func(c *config.Config, v string) { c.Traefik.IngressIP = v }),
				urlField("matchbox url", "Matchbox PXE server", "http://matchbox.homelab.local:8080",
					func(c *config.Config) string { return c.Matchbox.URL },
					func(c *config.Config, v string) { c.Matchbox.URL = v }),
				secretField("matchbox token", "optional Bearer token if Matchbox is behind auth", gkr.KeyMatchboxToken),
				urlField("homeassistant url", "Home Assistant API", "http://homeassistant.local:8123",
					func(c *config.Config) string { return c.HomeAssistant.URL },
					func(c *config.Config, v string) { c.HomeAssistant.URL = v }),
				secretField("homeassistant token", "HA → Profile → Long-Lived Access Tokens", gkr.KeyHAToken),
				boolField("homeassistant insecure", "skip TLS verify for HA",
					func(c *config.Config) bool { return c.HomeAssistant.Insecure },
					func(c *config.Config, v bool) { c.HomeAssistant.Insecure = v }),
			},
		},
		{
			title: "Media",
			fields: concatFields(
				[]*cfgField{
					urlField("plex url", "Plex Media Server", "http://192.168.1.50:32400",
						func(c *config.Config) string { return c.Plex.URL },
						func(c *config.Config, v string) { c.Plex.URL = v }),
					secretField("plex token", "X-Plex-Token — store via Keys screen (key: plex_token)", gkr.KeyPlexToken),
					boolField("plex insecure", "skip TLS verify for Plex",
						func(c *config.Config) bool { return c.Plex.Insecure },
						func(c *config.Config, v bool) { c.Plex.Insecure = v }),
					intField("plex vmid", "Proxmox VMID of the Plex VM (for status badge)", "0",
						func(c *config.Config) int { return c.Plex.VMID },
						func(c *config.Config, v int) { c.Plex.VMID = v }),
					strField("plex vm_node", "Proxmox node hosting Plex", "pve1",
						func(c *config.Config) string { return c.Plex.VMNode },
						func(c *config.Config, v string) { c.Plex.VMNode = v }),
				},
				servarrAppFields("sonarr", "http://192.168.1.50:8989", "Sonarr → Settings → General → API Key", gkr.KeySonarrAPIKey,
					func(c *config.Config) *config.ServarrAppConfig { return &c.Servarr.Sonarr }),
				servarrAppFields("radarr", "http://192.168.1.50:7878", "Radarr → Settings → General → API Key", gkr.KeyRadarrAPIKey,
					func(c *config.Config) *config.ServarrAppConfig { return &c.Servarr.Radarr }),
				servarrAppFields("lidarr", "http://192.168.1.50:8686", "Lidarr → Settings → General → API Key", gkr.KeyLidarrAPIKey,
					func(c *config.Config) *config.ServarrAppConfig { return &c.Servarr.Lidarr }),
				servarrAppFields("readarr", "http://192.168.1.50:8787", "Readarr → Settings → General → API Key", gkr.KeyReadarrAPIKey,
					func(c *config.Config) *config.ServarrAppConfig { return &c.Servarr.Readarr }),
				servarrAppFields("whisparr", "http://192.168.1.50:6969", "Whisparr → Settings → General → API Key", gkr.KeyWhisparrAPIKey,
					func(c *config.Config) *config.ServarrAppConfig { return &c.Servarr.Whisparr }),
				servarrAppFields("prowlarr", "http://192.168.1.50:9696", "Prowlarr → Settings → General → API Key", gkr.KeyProwlarrAPIKey,
					func(c *config.Config) *config.ServarrAppConfig { return &c.Servarr.Prowlarr }),
				servarrAppFields("bazarr", "http://192.168.1.50:6767", "Bazarr → Settings → General → API Key", gkr.KeyBazarrAPIKey,
					func(c *config.Config) *config.ServarrAppConfig { return &c.Servarr.Bazarr }),
				servarrAppFields("overseerr", "http://192.168.1.50:5055", "Overseerr → Settings → General → API Key", gkr.KeyOverseerrAPIKey,
					func(c *config.Config) *config.ServarrAppConfig { return &c.Servarr.Overseerr }),
				servarrAppFields("tautulli", "http://192.168.1.50:8181", "Tautulli → Settings → Web Interface → API Key", gkr.KeyTautulliAPIKey,
					func(c *config.Config) *config.ServarrAppConfig { return &c.Servarr.Tautulli }),
			),
		},
		{
			title: "AI",
			fields: []*cfgField{
				secretField("anthropic api_key", "store via Keys screen or set ANTHROPIC_API_KEY env", gkr.KeyAnthropicAPIKey),
				strField("model", "leave empty for default (claude-sonnet-4-6)", "claude-sonnet-4-6",
					func(c *config.Config) string { return c.Claude.Model },
					func(c *config.Config, v string) { c.Claude.Model = v }),
			},
		},
		{
			title: "Platform Bootstrap",
			fields: []*cfgField{
				strField("ssh_user", "SSH user for the Proxmox host (default root)", "root",
					func(c *config.Config) string { return c.Bootstrap.SSHUser },
					func(c *config.Config, v string) { c.Bootstrap.SSHUser = v }),
				strField("ssh_key", "host SSH private key path — NOT the cloud-init VM key; empty = ssh-agent", "~/.ssh/id_ed25519",
					func(c *config.Config) string { return c.Bootstrap.SSHKey },
					func(c *config.Config, v string) { c.Bootstrap.SSHKey = v }),
				strField("salt_master_id", "optional override — defaults to [salt] master_minion, then node name", "proxmox",
					func(c *config.Config) string { return c.Bootstrap.SaltMasterID },
					func(c *config.Config, v string) { c.Bootstrap.SaltMasterID = v }),
				urlField("salt_api_url", "optional override — defaults to [salt] url, then https://<host>:8000", "https://pve.homelab.local:8000",
					func(c *config.Config) string { return c.Bootstrap.SaltAPIURL },
					func(c *config.Config, v string) { c.Bootstrap.SaltAPIURL = v }),
				strField("salt_api_user", "optional override — defaults to [salt] username, then saltapi", "saltapi",
					func(c *config.Config) string { return c.Bootstrap.SaltAPIUser },
					func(c *config.Config, v string) { c.Bootstrap.SaltAPIUser = v }),
			},
		},
		{
			title: "Hermes",
			fields: []*cfgField{
				urlField("url", "Hermes server URL", "http://hermes.homelab.local:8080",
					func(c *config.Config) string { return c.Hermes.URL },
					func(c *config.Config, v string) { c.Hermes.URL = v }),
				secretField("api_key", "store via Keys screen", gkr.KeyHermesAPIKey),
				boolField("insecure", "skip TLS verify for self-signed certs",
					func(c *config.Config) bool { return c.Hermes.Insecure },
					func(c *config.Config, v bool) { c.Hermes.Insecure = v }),
				strField("salt_target", "minion ID where Hermes + signal-cli run", "hermes-vm",
					func(c *config.Config) string { return c.Hermes.SaltTarget },
					func(c *config.Config, v string) { c.Hermes.SaltTarget = v }),
				strField("signal_phone", "registered Signal account number", "+15555550100",
					func(c *config.Config) string { return c.Hermes.SignalPhone },
					func(c *config.Config, v string) { c.Hermes.SignalPhone = v }),
			},
		},
		{
			title: "Tunnel",
			fields: []*cfgField{
				strField("tunnel_id", "Cloudflare tunnel UUID (leave empty to disable)", "xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx",
					func(c *config.Config) string { return c.Tunnel.TunnelID },
					func(c *config.Config, v string) { c.Tunnel.TunnelID = v }),
				strField("node", "minion running cloudflared (default: salt master minion)", "pve",
					func(c *config.Config) string { return c.Tunnel.Node },
					func(c *config.Config, v string) { c.Tunnel.Node = v }),
				strField("domain", "public zone for tunnel hostnames (default: globals.domain)", "example.com",
					func(c *config.Config) string { return c.Tunnel.Domain },
					func(c *config.Config, v string) { c.Tunnel.Domain = v }),
				strField("credentials_file", "path on the node (default /etc/cloudflared/credentials.json)", "/etc/cloudflared/credentials.json",
					func(c *config.Config) string { return c.Tunnel.CredentialsFile },
					func(c *config.Config, v string) { c.Tunnel.CredentialsFile = v }),
				strField("config_path", "path on the node (default /etc/cloudflared/config.yml)", "/etc/cloudflared/config.yml",
					func(c *config.Config) string { return c.Tunnel.ConfigPath },
					func(c *config.Config, v string) { c.Tunnel.ConfigPath = v }),
			},
		},
		{
			title: "SSO",
			fields: []*cfgField{
				strField("url", "provider internal URL for forward-auth (empty disables SSO)", "http://192.168.1.10:9091",
					func(c *config.Config) string { return c.SSO.URL },
					func(c *config.Config, v string) { c.SSO.URL = v }),
				strField("portal", "public login URL (default https://auth.<domain>)", "https://auth.example.com",
					func(c *config.Config) string { return c.SSO.Portal },
					func(c *config.Config, v string) { c.SSO.Portal = v }),
				strField("domain", "session cookie domain (default globals.domain)", "example.com",
					func(c *config.Config) string { return c.SSO.Domain },
					func(c *config.Config, v string) { c.SSO.Domain = v }),
			},
		},
		{
			title: "Homepage",
			fields: []*cfgField{
				strField("listen", "index server bind address (empty disables; loopback only unless behind auth)", "127.0.0.1:8080",
					func(c *config.Config) string { return c.Homepage.Listen },
					func(c *config.Config, v string) { c.Homepage.Listen = v }),
				strField("title", "page heading (default Homelab)", "Homelab",
					func(c *config.Config) string { return c.Homepage.Title },
					func(c *config.Config, v string) { c.Homepage.Title = v }),
			},
		},
	}
}

// NewConfigEditorModel creates the editor, loading sections from cfg.
func NewConfigEditorModel(cfg *config.Config) ConfigEditorModel {
	in := textinput.New()
	in.Width = 52
	in.CharLimit = 1024
	return ConfigEditorModel{
		cfg:      cfg,
		sections: buildCfgSections(cfg),
		input:    in,
	}
}

func (m ConfigEditorModel) Init() tea.Cmd { return textinput.Blink }

func (m *ConfigEditorModel) currentField() *cfgField {
	if m.section < 0 || m.section >= len(m.sections) {
		return nil
	}
	sec := m.sections[m.section]
	if m.row < 0 || m.row >= len(sec.fields) {
		return nil
	}
	return sec.fields[m.row]
}

func (m ConfigEditorModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		return m, nil
	case tea.KeyMsg:
		if m.editing {
			return m.handleEditKey(msg)
		}
		return m.handleNavKey(msg)
	}
	return m, nil
}

func (m ConfigEditorModel) handleNavKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() != "ctrl+c" && msg.String() != "q" {
		m.confirmQuit = false
	}
	switch msg.String() {
	case "ctrl+c", "q":
		if m.dirty && !m.confirmQuit {
			m.confirmQuit = true
			m.errMsg = "unsaved changes — s to save, " + msg.String() + " again to discard and quit"
			return m, nil
		}
		return m, tea.Quit

	case "right", "tab", "l":
		m.section = (m.section + 1) % len(m.sections)
		m.row = 0
		m.errMsg = ""
		return m, nil

	case "left", "shift+tab", "h":
		m.section = (m.section + len(m.sections) - 1) % len(m.sections)
		m.row = 0
		m.errMsg = ""
		return m, nil

	case "down", "j":
		sec := m.sections[m.section]
		m.row = (m.row + 1) % len(sec.fields)
		return m, nil

	case "up", "k":
		sec := m.sections[m.section]
		m.row = (m.row + len(sec.fields) - 1) % len(sec.fields)
		return m, nil

	case " ", "enter", "e":
		f := m.currentField()
		if f == nil || f.isSecret {
			return m, nil
		}
		if f.isBool {
			cur := f.get(m.cfg)
			if cur == "true" {
				f.set(m.cfg, "false")
			} else {
				f.set(m.cfg, "true")
			}
			m.dirty = true
			m.saved = false
			return m, nil
		}
		// Start text editing with the current value. The placeholder renders
		// as a dim hint via the textinput's own Placeholder — it is NEVER
		// pre-filled into the input, so pressing enter on an empty field
		// clears it instead of saving an example value as real config.
		m.input.Placeholder = f.placeholder
		m.input.SetValue(f.get(m.cfg))
		m.input.CursorEnd()
		m.input.Focus()
		m.editing = true
		m.errMsg = ""
		return m, textinput.Blink

	case "d":
		// Clear the current field.
		f := m.currentField()
		if f == nil || f.isSecret || f.isBool {
			return m, nil
		}
		f.set(m.cfg, "")
		m.dirty = true
		m.saved = false
		return m, nil

	case "s":
		m.errMsg = ""
		if err := config.SaveConfig(m.cfg); err != nil {
			m.errMsg = "save failed: " + err.Error()
			return m, nil
		}
		m.dirty = false
		m.saved = true
		return m, nil
	}
	return m, nil
}

func (m ConfigEditorModel) handleEditKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "ctrl+c":
		// Route through the same unsaved-changes guard as nav-mode quit,
		// instead of discarding edits unconditionally.
		m.input.Blur()
		m.editing = false
		return m.handleNavKey(msg)
	case "esc":
		m.input.Blur()
		m.editing = false
		return m, nil
	case "enter":
		f := m.currentField()
		if f != nil {
			v := strings.TrimSpace(m.input.Value())
			if f.isInt && v != "" {
				if _, err := strconv.Atoi(v); err != nil {
					// Reject unparseable integers instead of silently
					// coercing them to 0 — stay in edit mode so the
					// operator can fix the value.
					m.errMsg = "invalid integer: " + v
					return m, nil
				}
			}
			if f.isURL && v != "" &&
				!strings.HasPrefix(v, "http://") && !strings.HasPrefix(v, "https://") {
				// Reject schemeless URLs — stay in edit mode so the
				// operator can fix the value.
				m.errMsg = "URL must start with http:// or https://: " + v
				return m, nil
			}
			f.set(m.cfg, m.input.Value())
			m.dirty = true
			m.saved = false
			m.errMsg = ""
		}
		m.input.Blur()
		m.editing = false
		return m, nil
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return m, cmd
}

func (m ConfigEditorModel) View() string {
	var b strings.Builder

	// ── Title bar ───────────────────────────────────────────────────────────────
	b.WriteString(styleTitle.Render("argus config editor"))
	if m.dirty {
		b.WriteString("  " + stylePaused.Render("● unsaved"))
	} else if m.saved {
		b.WriteString("  " + styleRunning.Render("✓ saved"))
	}
	b.WriteString("\n\n")

	// ── Tab bar ─────────────────────────────────────────────────────────────────
	for i, sec := range m.sections {
		if i > 0 {
			b.WriteString(styleDim.Render(" │ "))
		}
		if i == m.section {
			b.WriteString(styleTabActive.Render(sec.title))
		} else {
			b.WriteString(styleTabInactive.Render(sec.title))
		}
	}
	b.WriteString("\n\n")

	// ── Field list ──────────────────────────────────────────────────────────────
	sec := m.sections[m.section]
	maxLabel := 0
	for _, f := range sec.fields {
		if len(f.label) > maxLabel {
			maxLabel = len(f.label)
		}
	}

	for i, f := range sec.fields {
		selected := i == m.row
		pad := strings.Repeat(" ", maxLabel-len(f.label)+2)

		var labelStr string
		if f.isSecret {
			labelStr = styleDim.Render(f.label)
		} else if selected {
			labelStr = styleCyan.Render(f.label)
		} else {
			labelStr = f.label
		}

		var valStr string
		switch {
		case f.isSecret:
			if f.keychainKey != "" && gkr.IsSet(f.keychainKey) {
				valStr = styleRunning.Render("● set") + styleDim.Render(" (Keychain: "+f.keychainKey+")")
			} else {
				valStr = styleDim.Render("○ not set") + styleDim.Render(" (Keychain: "+f.keychainKey+")")
			}
		case m.editing && selected:
			valStr = m.input.View()
		case f.isBool:
			cur := f.get(m.cfg)
			if cur == "true" {
				valStr = styleRunning.Render("true")
			} else {
				valStr = styleDim.Render("false")
			}
		default:
			cur := f.get(m.cfg)
			if cur == "" {
				if f.placeholder != "" {
					valStr = styleDim.Render("(empty — default: " + f.placeholder + ")")
				} else {
					valStr = styleDim.Render("(empty)")
				}
			} else {
				valStr = cur
			}
		}

		cursor := "  "
		if selected {
			cursor = styleCyan.Render("▶ ")
		}

		line := cursor + labelStr + pad + valStr

		// Show hint inline on the selected row.
		if selected && f.hint != "" {
			available := m.width - 4
			lineLen := len([]rune(fmt.Sprintf("  %s%s%s", f.label, pad, valStr)))
			if lineLen < available-len(f.hint)-4 {
				line += "  " + styleDim.Render("# "+f.hint)
			}
		}

		b.WriteString(line + "\n")
	}

	// ── Status / error ──────────────────────────────────────────────────────────
	b.WriteString("\n")
	if m.errMsg != "" {
		b.WriteString(styleError.Render("  "+m.errMsg) + "\n\n")
	}

	// ── Help bar ────────────────────────────────────────────────────────────────
	if m.editing {
		b.WriteString(styleHelp.Render("enter: confirm · esc: cancel · ctrl+c: quit"))
	} else {
		b.WriteString(styleHelp.Render(
			"↑↓/jk: field · ←→/hl or tab: section · enter/e: edit · space: toggle · d: clear · s: save · q: quit",
		))
	}

	return b.String()
}

// RunConfigEditor launches the full-screen config editor. cfg may be partially
// populated (e.g. from a first-run load); the editor pre-fills fields from
// placeholder defaults for any empty values.
func RunConfigEditor(cfg *config.Config) error {
	p := tea.NewProgram(NewConfigEditorModel(cfg), tea.WithAltScreen())
	_, err := p.Run()
	return err
}
