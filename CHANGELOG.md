# Changelog

All notable changes to argus are documented here. The format is based on
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project
follows [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [0.5.1] - 2026-12-29

### Added

- **DNS device onboarding on the homepage**: `GET /dns` serves a
  connect-your-device page (server address, per-platform manual instructions,
  router-DHCP recommendation) and `GET /dns/apple.mobileconfig` generates an
  Apple configuration profile on the fly — an encrypted-DNS (DoH) payload
  plus the step-ca root certificate — so iPhones and iPads install the
  homelab DNS in one tap (link or QR code). Enabled with the new
  `[technitium] doh_url` option; the step-ca client gained `RootPEM` for
  embedding the root. New `dnsprofile` package renders the profile.
- **Technitium formula publishes the DoH-HTTP backend port**
  (`8053:8053/tcp`) so Technitium's DNS-over-HTTP endpoint can sit behind a
  TLS-terminating reverse proxy. `docs/homepage.md` gained a server-side
  enablement guide: DoH-HTTP settings + reverse-proxy ACL, the DNS record
  for the DoH hostname, the Traefik route, and the step-ca `extra_hosts`
  entry needed for the ACME HTTP-01 challenge.

## [0.5.0] - 2026-12-29

### Added

- **SSO user management** — new `argus sso` command suite for managing
  Authelia users without touching config files on the node:
  - `argus sso ui` — interactive TUI (list users, reset passwords, add/remove)
  - `argus sso users` — list all users
  - `argus sso passwd <user>` — reset password (generates secure random,
    saves to keychain)
  - `argus sso add-user [flags] <user>` — add a new user
  - `argus sso remove-user <user>` — remove a user (with confirmation)
  - Passwords use an unambiguous charset (no 0/O, 1/l/I) and are saved to
    the macOS Keychain under `sso_user_<username>`.
  - New `[sso] node` and `[sso] users_path` config options.
  - New `sso` package with test coverage for parsing, rendering,
    password generation, and username validation.

- **Local recipe repo dir**: `[recipes] dir` points at a local recipe
  repository directory (which may be a git checkout). The TUI new-service
  wizard scans it fresh from disk on open and lists its recipes in the picker
  under `local repo`; saving or applying a created service publishes it into
  the dir automatically (overwrite-confirmed, index.json rebuilt, repo-sourced
  recipes not re-published, publish failures non-fatal). The CLI honors the
  dir too — `argus recipe list/show/install` treat it as a `local repo`
  source alongside HTTP servers.

- **Shareable stack recipes**: a recipe is a full stack definition plus a
  `[recipe]` metadata block (author, version, app, tags, notes), published on
  any static HTTP(S) server as `index.json` + one `.toml` per recipe. New
  `argus recipe` command group: `servers`, `list [TERM]`, `show NAME`,
  `install NAME [--force] [--target MINION]` (sha256-verified against the
  index, name-mismatch and path-traversal refused, never auto-applies), and
  `publish NAME --dir DIR` (writes the recipe file and rebuilds `index.json`
  for serving or syncing). Servers are configured as `[[recipes.servers]]`
  entries with an optional bearer token. The TUI new-service wizard fetches
  configured servers' indexes on open and lists their recipes in the app
  picker; selecting one downloads it and switches the wizard to recipe mode
  (pick a target, review the full multi-service TOML, save/apply). See
  docs/recipes.md.

- A **new-service wizard** in the TUI: press `n` on the Services tab to create
  a service end to end. Pick an app from the built-in catalog (Sonarr, Radarr,
  Plex, Jellyfin, Nextcloud, Gitea, Grafana, Uptime Kuma, Vaultwarden,
  Portainer, Homepage, and the rest of the *arr apps) or a generic image, choose
  an existing Salt minion or a new VM to provision, review the generated stack
  TOML (edit it in `$EDITOR` before applying if you like), then save and apply.
  Applying registers the published endpoints in the service registry, so the
  service immediately appears under Services with health checks and DNS/Traefik
  wiring. The generated file lands in `~/.config/argus/stacks/`, so every
  default the wizard chose can be changed later with an editor or
  `argus stack`. The apply path is shared with `argus stack apply` through the
  new `stackrun` package, so the TUI and CLI can never drift apart.

### Fixed

- **Tunnel wiring** now fixes config file ownership after writing. The
  cloudflared distroless image runs as UID 65532 (nonroot), but salt writes
  files as root — without the chown, the next wiring run would write
  config.yml as root and cloudflared would fail with "permission denied"
  on restart. ApplyTunnel now chowns the config directory to 65532:65532
  after writing, matching the container user.

- The **traefik** formula now renders its compose file inline via Jinja with
  an `argus_traefik_ssl_cert_file` pillar that sets `SSL_CERT_FILE` inside the
  container. Previously the compose was a static file, so re-applying the
  formula (e.g. as a dependency of another formula) silently removed the
  `SSL_CERT_FILE` environment variable that Traefik needs to trust a private
  step-ca when its ACME client calls the CA API. Also switched from
  `docker-compose` (v1) to `docker compose` (v2) for consistency with the
  other formulas.
- The **authelia** formula was modernized for Authelia 4.38+: the image is
  pinned to `authelia/authelia:4.39.28`, the configuration uses the current
  key names (`server.address`, `session.cookies`, `session.remember_me`,
  `identity_validation.reset_password.jwt_secret`), secrets use the modern
  environment variable names, and a default admin user is generated on first
  deploy with a random password stored at `/etc/authelia/ADMIN_PASSWORD`.
  Previously the formula shipped an empty `users: {}` database which caused
  Authelia 4.39+ to crash-loop on startup ("users: non zero value required"),
  and the old-style config keys produced deprecation warnings and conflicts
  (`session.domain` vs `session.cookies`).
- The **stepca** formula survived its first real deployment: the image is
  pinned to `smallstep/step-ca:0.30.2` (0.31.x breaks ACME against Traefik,
  smallstep/certificates#2917), the state directory is owned by UID 1000 so
  the unprivileged `step` entrypoint user can write to it, and the compose
  file is rendered inline via Jinja with `argus_ca_name`, `argus_ca_dns_names`,
  `argus_ca_dns`, and `argus_ca_extra_hosts` pillars — the last renders
  compose `extra_hosts` entries so ACME HTTP-01 validation targets resolve
  from inside the container when local zones do not. See
  [docs/service-wiring.md](docs/service-wiring.md#step-ca-acme) for the
  full deployment notes (Traefik trust via an `SSL_CERT_FILE` bundle on the
  scratch-based image, fingerprint handling).

## [0.4.0] - 2026-12-28

### Added

- Stacks can confine one container to a VPN. `[[service]]` gained
  `network_mode` (`host`, `none`, `bridge`, or `service:<id>`), `cap_add`, and
  `devices`; a service that joins another namespace may publish no port and
  declare no health check, because docker-compose rejects port publishing on a
  joining container. Env values also accept `keychain:<item>`, resolved only
  while rendering the Compose file and SLS, so a stack can reference a WireGuard
  private key without carrying it. See
  [docs/service-stacks.md](docs/service-stacks.md).
- Stack-driven provisioning: an optional `[provision]` block creates the
  stack's target VM from a Proxmox cloud image or template, injects cloud-init
  SSH access, installs and accepts the Salt minion key, then applies the stack.
  Stacks also gained per-service `command` and `config_owner` fields, so a
  container can run a non-default command and own its bind-mounted config
  directory, and `[provision] cpu_type` pins the guest CPU model (`host` for
  guests whose binaries need the host instruction set). See
  [docs/service-stacks.md](docs/service-stacks.md).
- Declarative service stacks: TOML definitions under
  `~/.config/argus/stacks/*.toml` describe a target Salt minion, install root,
  media mount, PUID/PGID, timezone, and `[[service]]` containers. argus renders
  a deterministic Compose file and Salt SLS, merges the stack into the formula
  registry, and applies `argus.<stack>` on the declared minion. Includes a
  built-in `servarr` stack for Prowlarr, Sonarr, Radarr, Lidarr, Whisparr, a
  headless qBittorrent download client, and Bazarr subtitles,
  plus `argus stack list|show|init|apply`. See
  [docs/service-stacks.md](docs/service-stacks.md).
- Guest destroy: `DELETE /nodes/<node>/<type>/<vmid>` in the Proxmox client,
  `argus vm list|delete` (stopped-only, `--yes`, optional `--name` identity
  check, purge and task wait), and a TUI `d` action with an explicit
  confirmation banner. Local provisioning rows are removed on success.
- Whisparr support in `[servarr.whisparr]`, the config editor, orchestration
  health checks, and the media service catalog.
- [docs/review-servarr-orchestration.md](docs/review-servarr-orchestration.md):
  orchestrator/DCIM and usability review from the phoenix-servarr case.

- VM SSH key bootstrap: every new QEMU VM is now created with a working SSH
  public key. First-run setup gained an optional "SSH key" field; leaving it
  blank generates an Ed25519 keypair at `~/.ssh/argus_ed25519` (directory `0700`,
  private key `0600`, public `0644`) before the connection test runs.
- Keys screen third section "VM cloud-init": shows the injected key's SHA-256
  fingerprint and the managed private key path, with `g` generate, `i` paste and
  `d` clear. Rotating or clearing asks first, and only `[defaults] ci_ssh_key`
  is cleared — private key files and `[globals] ssh_key` are left alone.
- `sshkey/` package: Ed25519 generation with atomic writes, `Ensure` reuse of an
  existing valid pair, line-strict authorized-keys normalization, fingerprints.
  Only public material is ever stored in the config or shown in the UI.
- Generating the keypair records its path in `[globals] ssh_key` only when that
  setting is empty or already points at the managed pair. An operator key living
  there is the node SSH / bootstrap key, and repointing it at a key no host
  authorizes would break SSH behind an action that promises "future VMs only".

- TrueNAS 26.0/27.x are supported. TrueNAS 26 deleted the REST v2.0 API, so
  `TrueNASClient` now probes `GET /api/v2.0/system/info` once and falls back to
  the JSON-RPC 2.0 WebSocket API at `/api/current`
  (`auth.login_with_api_key`), mapping each internal REST-style path onto the
  matching method (`pool.query`, `pool.dataset.query`, `alert.list`,
  `service.query`, `sharing.nfs.query|create|delete`,
  `service.start|stop|restart`). One binary drives a 25.10 and a 27.x box with
  no configuration change, and `[truenas] insecure` governs the first dial *and*
  every reconnect.
- `argus truenas` CLI: `status`, `datasets`, `services`,
  `start|stop|restart <service>`, `nfs-list`, `nfs-create <path> <network>`,
  `nfs-delete <id>`, `ds-create <name> [type]`, `ds-delete <name>`. Backed by
  new client methods — `CreateDataset`, `DeleteDataset`, `StartService`,
  `StopService`, `RestartService`, `NFSShares`, `CreateNFSShare`,
  `DeleteNFSShare` — and `TrueNASClient.Host()` for NFS mount devices.
- [docs/truenas.md](docs/truenas.md): transport matrix, per-subcommand
  REST/JSON-RPC mapping, and behaviour notes. Verified against
  `TrueNAS-27.0.0-RC.1`.
- Usability overhaul across the CLI and TUI: per-subcommand help with
  consistent exit codes (2=usage, 1=runtime, 0=help), uniform `y`/`Y`
  confirmation for destructive actions, a shared styles kit, a
  context-sensitive help registry (`H`), stable tab navigation with a
  back-stack and a `ctrl+p` section palette, `--json` output and command
  aliases, and a generated `docs/KEYBINDINGS.md` (`go generate ./ui`).
- Salt as a first-class integration: `[salt]` is the single source of truth
  for salt-api (`[bootstrap] salt_*` become optional overrides), the client
  logs in lazily so a down salt-api no longer disables the Salt tab, the
  guided setup (`s`) tests the connection before saving, and key management
  (`K`) accepts/rejects/deletes minion keys.
- Base-services preflight and one-key wiring on the Services screen: a live
  status banner, `P` for the full report (Salt master, domain, Technitium
  DNS + zone, Traefik ingress, step-ca ACME), and `W` to auto-configure DNS
  records, Traefik routes, and certificates for all enabled services when
  the preflight passes. Warnings (e.g. no step-ca) don't block.
- Cloudflare Tunnel support: `[tunnel]` config, a `cloudflared` formula,
  per-service public exposure toggled with `t`, and `W` publishing
  cloudflared ingress rules (`<slug>.<domain>`, or
  `<slug>.<tunnel-id>.cfargotunnel.com` without a domain).
- IPAM: subnets and IP assignments (Services → IPAM tab) with conflict
  detection against the service registry, service hosts, and provisioned
  VMs — duplicate IPs, assignments outside every subnet, observed-hostname
  mismatches, and overlapping subnets. New `ipam/` package.
- `argus inventory`: generates a markdown/JSON inventory document from live
  Proxmox (nodes, guests with agent- or config-discovered IPs) plus the
  local registry, IPAM data, and provisioning records (`--out`, `--json`,
  `--offline`).
- SSO for services: `[sso]` config, an `authelia` formula (Authelia + Redis
  with auto-generated secrets), forward-auth middleware written by `W`, and
  per-service login requirements toggled with `s`.
- `argus homepage`: builds and serves a dynamic index page of all services
  with live status probes and links to the right address (Traefik FQDN when
  a domain is configured, direct `host:port` otherwise). `--once` renders
  static HTML; `[homepage] listen` embeds the server in the TUI.
- SSH key distribution: the Salt tab's `D` pushes the argus public key
  (`~/.ssh/argus_ed25519.pub`) to every online minion's `authorized_keys`
  idempotently, with permission and ownership enforcement. The `sshkey`
  package gains `AuthorizedKeysCommand`/`RemoveAuthorizedKeyCommand` for
  rotation tooling.
- `stepca` formula: deploys `smallstep/step-ca` with an ACME provisioner
  (self-initializing container, generated CA password), completing
  automatic certificates for wired routes.
- Hermes guided setup from the orchestration checklist: tests the
  connection before saving, stores the API key in the OS keychain.

### Changed

- The Services list gained `Tun` and `SSO` badge columns, and service
  registry rows can be repointed at a new backend host
  (`db.UpdateServiceHost`).
- TrueNAS writes over REST send an explicit `Content-Length` instead of relying
  on chunked framing.
- Provisioning resolves the cloud-init key the same way on every path — form
  field first, then `[defaults].ci_ssh_key` — and refuses to clone with a clear
  error when neither yields a valid key, instead of creating a VM nobody can log
  into. A cloud-init profile with a malformed key no longer silently loads
  nothing. Existing VMs are never modified.
- `proxmox_clone_vm` (MCP) falls back to `[defaults].ci_ssh_key` and validates
  the key before asking Proxmox for a VMID or starting a clone.
- The new Keys section keeps `tab`/`shift+tab` while its paste dialog or a
  confirmation is open, like every other form screen.

### Fixed

- Technitium reachability checks misread authentication failures as "server
  down": the API returns auth errors as HTTP 200 with an error payload, which
  the old ping treated as unreachable. Any API response now counts as
  reachable, with distinct preflight hints for unreachable vs bad token
  (also fixes the DNS tab status).
- Servarr and edge services returned 502 through Traefik because their
  registry hostnames did not resolve from the Traefik container. Registry
  entries can now be repointed at IP backends and re-wired (`W`).
- `argus stack`, `argus vm`, and `argus bootstrap` ignored their help flags.
  The subcommand default (`list`, `plan`) only applied to a non-dash first
  argument, so `argus stack --help` ran `list` and printed that command's flag
  usage instead. The help check now runs before dispatch, and `argus bootstrap`
  gained the usage block it never had.
- Prowlarr and Lidarr showed as offline in orchestration and status views. The
  *arr client hardcoded `/api/v3`, but both apps only serve `/api/v1` (Sonarr,
  Radarr, and Whisparr serve `/api/v3`), so every call returned 404. The client
  now selects the API version per app, so system status, health, and queue work
  for all five.
- The built-in `servarr` stack pulled `lscr.io/linuxserver/whisparr:latest`,
  which no longer exists on the registry (`denied` / Docker Hub 404), so
  `stack apply` failed while pulling Whisparr. Whisparr now uses
  `ghcr.io/hotio/whisparr:v3`: upstream publishes no official image and the
  Servarr wiki points at hotio, whose `latest` tag still tracks the 2.2 line.
- TrueNAS datasets came back as pool roots only. `pool.dataset.query` nests
  children inside their parent row unless the query asks for
  `extra={"flat":true}`, so the Plex screen's media-root picker (which matches
  dataset names like `media`/`movies`/`tv` and builds `/mnt/<name>`) found no
  library path on a pool named `PhoenixNest`, and the orchestrator's TrueNAS
  ingest wrote the pool root `/mnt/PhoenixNest` into the cluster pillar instead
  of `/mnt/PhoenixNest/Media`. Both transports request flat rows now; entries
  deeper than one level stay filtered out as content folders.
- TrueNAS readiness: `system.info` stopped reporting `system_ready` on 26+, which
  decoded to `false` and made the Services → TrueNAS badge and the
  `truenas_status` MCP tool call a healthy NAS "not ready". Readiness now comes
  from `system.ready`.
- `salt_apply_highstate` (MCP) passed the literal `"highstate"` to
  `state.apply`, which newer Salt interprets as an SLS name and rejects.
  Highstate is `state.apply` with no positional argument, so the tool now passes
  an empty state.
- Cancelling a VM cloud-init rotate/clear left the action armed, so a later
  `d` + `Y` on a Global or Per-node credential row ran the stale cloud-init
  action instead of deleting the selected row. Arming a delete now resets it.
- Keys screen text was shoved to the right because lipgloss pads the blank lines
  created by a newline inside `Render()`; newlines now stay outside the styled
  string (also fixes the Per-node SSH header).
- `ui` tests no longer read the developer's real OS keychain; they run against
  go-keyring's in-memory mock instead of triggering an authorization prompt.

## [0.3.0] - 2026-10-19

### Added

- Automatic service wiring: enabled services in the Services registry now get
  a Technitium DNS record and, for HTTP/HTTPS services, a Traefik route without
  pressing `w`. Wiring refreshes after add/delete and after a provisioned node's
  Salt profile is applied.
- Automatic TLS through a step-ca ACME resolver. Traefik obtains and renews
  certificates for service names when `[stepca]` is configured; non-ACME setups
  fall back to Traefik's self-signed certificate.
- `[traefik] ingress_ip` and `[stepca] acme_provisioner` / `acme_url` settings,
  including environment overrides.
- Provisioning creates `<vm-name>.<domain>` once the QEMU guest agent reports
  an IP, records the IP in `provisioned_vms`, and shows a warning when DNS could
  not be created.
- `wiring/` package with tests for pillar generation, DNS record type selection,
  static Traefik config, and config defaults.

### Changed

- The Traefik formula now runs from `/etc/traefik/traefik.yml`, mounts
  `/etc/traefik` into the container, and enables the file provider. Re-apply the
  `traefik` formula on existing hosts.
- The Technitium token is written to `/etc/argus/technitium.token` with mode
  `0600`; the generated pillar is also `0600` and contains no tokens.
- Service wiring removes stale `*.yml` routes from `/etc/traefik/dynamic` when a
  service is deleted.

### Fixed

- Service wiring previously hard-coded `cert: false` and required a manual `w`
  press, so services never received certificates.
- Traefik dynamic configuration was written to a directory the container did not
  mount, so routes were not loaded.

## [0.2.0] - 2026-10-19

### Added

- `argus bootstrap plan|apply|status|formulas` with an idempotent,
  state-aware platform bootstrap.
- Isolated Salt 3008.x runtime on Proxmox hosts: venv install, systemd units,
  PVE-CA-signed salt-api TLS, dedicated `saltapi` PAM user, local minion, and
  firewall-friendly ports.
- Opinionated Salt formula registry with dependency resolution, built-in SLS
  files, integration entries, baseline/recommended sets, and health metadata.
- Top-level **Bootstrap** TUI screen showing platform readiness and formula
  apply status, with select/apply/baseline/filter actions.
- SQLite tracking for `platform_profiles`, `formula_installations`, and
  `bootstrap_runs`.
- `[bootstrap]` configuration and environment overrides.

### Security

- Salt API is TLS-only with a PVE-CA certificate, a non-root PAM user, and a
  minimal `netapi_enable_clients` list (`local`, `local_async`, `wheel`,
  `runner`).
- Bootstrap only reports and applies additive states; it never deletes guests,
  storage, or Proxmox configuration.

## [0.1.1] - 2026-10-19

First public release. Includes the security hardening, host deployment
tooling, and documentation prepared for public distribution.

### Added

- `H` help overlay with context-sensitive key bindings on every screen.
- `argus --version` and version reporting from the MCP server.
- Idempotent `scripts/bootstrap-pve.sh` installer for Proxmox VE hosts,
  including `--dry-run`, `--no-systemd`, `--build`, and additive `--token`
  modes.
- `make dist-linux` for Linux/amd64 release binaries.
- Public-release documentation: architecture, configuration, deployment,
  security, troubleshooting, contributing, and changelog.
- CI, GoReleaser release automation, Dependabot, and issue/PR templates.

### Changed

- Provision/Resize forms and confirmation dialogs now own the Tab key; global
  section navigation no longer steals focus or bypasses confirmations.
- Provision form: `q` is typed into fields instead of quitting; Enter submits
  from the last field; numeric/VMID/template inputs are validated.
- Proxmox auth failures now show an actionable hint on the Nodes screen.
- Metrics exporter binds to `127.0.0.1:9099` by default and uses explicit
  HTTP server timeouts.
- Proxmox API tokens are preferred; the default SSH user is now the local
  username instead of a hard-coded developer name.
- Wazuh TLS verification is on by default (`insecure = true` is opt-in).
- Plex authentication uses the `X-Plex-Token` header instead of a URL query
  parameter.
- The SQLite database and log file are created/forced to mode `0600`.

### Fixed

- Nil-database panics in Salt profile application, pillar push, TrueNAS sync,
  and TrueNAS ingest.
- Confirmations are no longer dismissed by unrelated keys.
- step-ca fingerprint pinning now verifies the CA root and trusts it for
  subsequent TLS requests instead of merely disabling verification.
- Health-check and Salt-detail staticcheck findings.
- Terminal escape/control-character injection through remote names, logs,
  alerts, and media metadata is sanitized before rendering.
- SSH sessions pass passwords via `SSHPASS` (not argv) and use
  `StrictHostKeyChecking=accept-new` rather than disabling host-key checks.

### Security

- Updated the build toolchain to a patched Go release; `govulncheck ./...`
  reports no known vulnerabilities for the module.
- Added a security policy and hardening checklist.
- Removed agent-local editor state from the public tree.
- Hardened the reference Proxmox deployment: scoped `argus@pve` token, revoked
  the root token, enabled the Proxmox firewall with an explicit LAN allow rule,
  loopback-only metrics, verified TLS, and removed the stale password keychain
  entry.
