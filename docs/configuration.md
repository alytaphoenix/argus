# Configuration

argus reads TOML from:

```text
~/.config/argus/config.toml
```

Override the path with `ARGUS_CONFIG`. On first run, if the Proxmox connection
is missing or invalid, the TUI starts a setup screen instead of failing.

The interactive editor is available with:

```bash
argus config
```

`config.toml.example` in the repository is the full annotated reference.

## Secret handling

Prefer the operating-system keychain:

- macOS: Keychain
- Linux: Secret Service (GNOME Keyring / KWallet)
- Windows: Credential Manager

The Keys screen (`?` on the Proxmox screen, or the **Keys** tab) manages global
credentials and per-node SSH passwords. Config-file values are only fallbacks;
when a keychain entry exists, it wins.

The config file is written with mode `0600`. The SQLite database and log file
are also restricted to the owner. Cloud-init profile passwords are stored in
the database; Servarr API keys belong in the Keychain (Keys screen) — a
Keychain entry always wins over a config-file `api_key` value. Protect backups
of `~/.config/argus/` accordingly.

## Proxmox authentication

Use an API token where possible:

```toml
host     = "https://pve.example.com:8006"
token_id = "argus@pve!argus"
insecure = false

# Put the secret in the keychain (key: proxmox_secret), or provide it via
# the environment (PROXMOX_SECRET). Avoid committing it to this file.
```

Ticket auth is also supported:

```toml
host     = "https://pve.example.com:8006"
username = "argus@pve"
insecure = false
```

The password is read from the keychain (`proxmox_password`) or
`PROXMOX_PASSWORD`. Ticket auth takes priority when `username` is set.

Create a token on a Proxmox host:

```bash
pveum user add argus@pve --comment "argus automation"
pveum user token add argus@pve argus --privsep 0
pveum acl modify / --users argus@pve --roles PVEAdmin
```

Choose the smallest role that supports your workflows. `PVEAdmin` is broad but
does not include permission management. A root token is root-equivalent; see
[security](security.md#proxmox-api-tokens).

## Environment overrides

Common settings can be overridden with environment variables (env wins over the
config file). The five `ARGUS_*` globals also accept their legacy `RATATASKR_*`
names; all other variables have a single name.

| Setting | Environment |
| --- | --- |
| Proxmox host | `PROXMOX_HOST` |
| Proxmox token id / secret | `PROXMOX_TOKEN_ID` / `PROXMOX_SECRET` |
| Proxmox username / password | `PROXMOX_USERNAME` / `PROXMOX_PASSWORD` |
| Proxmox skip TLS verify | `PROXMOX_INSECURE` (set to `1`) |
| Bootstrap SSH user/key | `ARGUS_BOOTSTRAP_SSH_USER` / `ARGUS_BOOTSTRAP_SSH_KEY` |
| Bootstrap Salt master/API | `ARGUS_BOOTSTRAP_SALT_MASTER_ID` / `ARGUS_BOOTSTRAP_SALT_API_URL` |
| Bootstrap Salt API user | `ARGUS_BOOTSTRAP_SALT_API_USER` |
| Salt URL / user / password | `SALT_URL` / `SALT_USERNAME` / `SALT_PASSWORD` |
| Nomad URL / token | `NOMAD_URL` / `NOMAD_TOKEN` |
| Prometheus URL / token | `PROMETHEUS_URL` / `PROMETHEUS_TOKEN` |
| Metrics listener | `ARGUS_METRICS_LISTEN` |
| Technitium URL / token | `TECHNITIUM_URL` / `TECHNITIUM_TOKEN` |
| step-ca URL / ACME provisioner / ACME URL | `STEPCA_URL` / `STEPCA_ACME_PROVISIONER` / `STEPCA_ACME_URL` |
| Traefik ingress IP | `TRAEFIK_INGRESS_IP` |
| Matchbox URL / token | `MATCHBOX_URL` / `MATCHBOX_TOKEN` |
| CrowdSec URL / API key | `CROWDSEC_URL` / `CROWDSEC_API_KEY` |
| Wazuh URL / user / password | `WAZUH_URL` / `WAZUH_USERNAME` / `WAZUH_PASSWORD` |
| TrueNAS URL / API key | `TRUENAS_URL` / `TRUENAS_API_KEY` |
| Anthropic API key | `ANTHROPIC_API_KEY` |
| SSH user / key | `ARGUS_SSH_USER` / `ARGUS_SSH_KEY` |
| Homelab domain / timezone | `ARGUS_DOMAIN` / `ARGUS_TIMEZONE` |
| Config file path | `ARGUS_CONFIG` |
| Stack definitions directory | `ARGUS_STACKS_DIR` |

## Sections

Only Proxmox is required. Omit any other section to disable that integration.

| Section | What it configures |
| --- | --- |
| `[globals]` | SSH user/key, domain, timezone, admin email. |
| `[bootstrap]` | SSH target/key for `argus bootstrap`. The `salt_*` fields are optional overrides — salt settings derive from `[salt]` (see below). |
| `[defaults]` | Cloud-init VM defaults (template, CPU, memory, disk, storage, bridge, CI user/key/IP, nameserver, search domain, backup storage). |
| `[salt]` | salt-api URL, credentials, eauth, master minion, pillar/state roots. **Single source of truth for Salt** — the Salt tab, bootstrap, and stack operations all derive from it. Requires `salt-api` with CherryPy. |
| `[nomad]` | Nomad URL and optional ACL token. |
| `[prometheus]` | Prometheus query URL/token and argus's own metrics listener. |
| `[loki]` | Loki URL and optional bearer token. |
| `[truenas]` | TrueNAS URL, API key, TLS mode. Drives REST v2.0 on ≤25.10 and the JSON-RPC WebSocket API on 26.0+ automatically — see [TrueNAS](truenas.md). |
| `[technitium]` | Technitium DNS URL and API token. |
| `[stepca]` | step-ca URL, optional SHA-256 root fingerprint, and ACME provisioner/directory. |
| `[traefik]` | Traefik ingress IP used for automatic service DNS and TLS. |
| `[matchbox]` | Matchbox PXE URL and optional token. |
| `[crowdsec]` | CrowdSec Local API URL and key. |
| `[wazuh]` | Wazuh REST URL, credentials, TLS mode. |
| `[plex]` | Plex URL, token, optional VMID/node for status badges. |
| `[servarr.*]` | Sonarr/Radarr/Lidarr/Readarr/Whisparr/Prowlarr/Bazarr/Overseerr/Tautulli URL, API key, VMID/node. |
| `[homeassistant]` | Home Assistant URL and long-lived token. |
| `[hermes]` | Hermes agent URL/API key, Salt target, Signal phone. |
| `[tunnel]` | Cloudflare Tunnel ID, node, public domain, credential/config paths. Enables per-service public exposure (`t` on the Services screen). |
| `[sso]` | Forward-auth provider URL, portal, cookie domain. Enables per-service SSO protection (`s` on the Services screen). |
| `[homepage]` | Index page server bind address and title. Serves the live service index (`argus homepage`). |
| `[claude]` | Anthropic model; API key via keychain or `ANTHROPIC_API_KEY`. |

## TLS

`insecure = true` disables certificate verification. It is intended only for a
specific self-signed service on a trusted network. Prefer installing the
service's CA into the system trust store. For step-ca, set `fingerprint` to the
CA root's SHA-256; argus verifies and pins it before using TLS.

Wazuh verifies TLS by default; set `insecure = true` only if it uses a
self-signed certificate that you cannot trust another way.

## Service DNS and TLS

Once `[globals] domain`, `[technitium]`, `[salt] master_minion`, and (for
certificates) `[stepca]` are configured, argus automatically creates a DNS
record and Traefik route for every enabled service in the registry, and lets
Traefik obtain certificates from step-ca's ACME endpoint.

```toml
[globals]
domain = "home.arpa"

[traefik]
ingress_ip = "192.168.1.10"  # defaults to the Proxmox host

[stepca]
url              = "https://ca.home.arpa:8443"
acme_provisioner = "acme"    # default when url is set
# acme_url = "https://ca.home.arpa:8443/acme/acme/directory"
```

VM provisioning also creates `<vm-name>.<domain>` once the guest agent reports
an IP. See [Service DNS and TLS](service-wiring.md) for the full behavior,
requirements, and failure modes.

## Bootstrap

```toml
[bootstrap]
ssh_user = "root"
ssh_key  = "~/.ssh/argus_bootstrap"
# salt_master_id / salt_api_url / salt_api_user are optional overrides;
# leave unset to derive from [salt] (recommended).
```

`argus bootstrap apply` installs an isolated Salt 3008.x runtime, writes the
resulting `[salt]` configuration, and stores the API password in the keychain
(`salt_password`). See [bootstrap](bootstrap.md) for the full workflow and the
formula registry.

## Salt

`[salt]` is the single source of truth for every Salt interaction — the Salt
tab, the platform bootstrap, and `argus stack` all derive their salt-api
connection from it:

```toml
[salt]
url           = "https://pve.example.com:8000"
username      = "saltapi"
# password comes from the Keychain (key: salt_password), never the file
eauth         = "pam"
master_minion = "proxmox"
```

The easiest way to configure it is in the TUI: open the **Salt** tab and
press **`s`** for the guided setup — the URL is prefilled from your Proxmox
host, the connection is tested before anything is saved, and the password
goes to the Keychain. Press **`K`** on the Salt tab to manage minion keys
(accept pending keys from newly provisioned VMs, reject or delete stale
ones). If salt-api is temporarily down, the tab shows "cannot reach
salt-api" with `R` to retry instead of claiming Salt is unconfigured.

The `[bootstrap]` `salt_master_id` / `salt_api_url` / `salt_api_user` fields
remain as optional overrides for operators whose salt-api lives on a
different host than `[salt]` points to; precedence is `[bootstrap]` override
→ `[salt]` value → derived default (`https://<proxmox-host>:8000`, user
`saltapi`).

## Metrics listener

```toml
[prometheus]
listen = "127.0.0.1:9099"
```

The metrics endpoint has no authentication. Keep it on loopback, or expose it
only through a firewall/authenticated reverse proxy. Use `0.0.0.0:9099` only
when you understand that trade-off.

## MCP server

Build and register the stdio server:

```bash
go build -o argus-mcp-server ./cmd/mcp-server/
claude mcp add argus -- /path/to/argus-mcp-server
```

The MCP server uses the same config and keychain as the TUI. Treat any MCP
client as a trusted administrator: tools can power-cycle VMs and apply Salt
states.

## First-run and upgrades

With no working Proxmox configuration, `argus` walks through a setup screen,
tests the connection, writes a minimal config, and stores the secret in the
keychain. The screen supports both auth modes — API token (the default;
`ctrl+a` switches to username/password ticket auth) — and validates the token
ID shape before connecting. On success it opens **Orch → Bootstrap** (the guided checklist; the top-level Platform tab holds the Salt installer).

Existing `ratataskr` installs are migrated automatically: config and database
are copied from `~/.config/ratataskr/`, and keychain lookups fall back to the
legacy `ratataskr` service before copying values forward.
