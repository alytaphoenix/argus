# Service stacks

A stack is a small TOML file that describes a group of containers, the Salt
minion that runs them, and every host path they use. argus renders the
definition into a Compose file and a Salt state, so you can review the exact
change before it reaches a host.

Stacks are installed through the existing Salt bootstrap path. argus writes
`/srv/salt/argus/<stack>/compose.yaml` on the master, then applies
`argus.<stack>` on the stack's target minion.

## Location

```text
~/.config/argus/stacks/*.toml
```

`ARGUS_STACKS_DIR` overrides the directory. Files are loaded at startup by the
TUI, `argus bootstrap`, and `argus stack`. A user file with the same name as a
built-in stack replaces it, which is how you customize the built-in `servarr`
stack without editing the binary.

## Creating a service from the TUI

Press `n` on the **Services** tab to open the new-service wizard. It walks
through five steps:

1. **Pick an app** — a filterable catalog of common self-hosted apps (Sonarr,
   Radarr, Lidarr, Prowlarr, Bazarr, Whisparr, qBittorrent, Plex, Jellyfin,
   Nextcloud, Gitea, Grafana, Uptime Kuma, Vaultwarden, Portainer, Homepage)
   with known-good images, ports, and health probes pre-filled, or **Generic
   container…** for anything else (name, image, port, health path).
2. **Choose a target** — any accepted Salt minion (the service runs as a
   Docker container on that host), or **New VM**, which adds a `[provision]`
   block: argus creates the VM on Proxmox, installs a Salt minion, accepts its
   key, and only then applies the stack.
3. **Provision form** (new VM only) — pre-filled from `[defaults]` in
   `config.toml` (cores, memory, disk, storage, bridge, cloud-init user,
   ipconfig, nameserver, SSH public key); change anything before continuing.
4. **Options** — stack name, install root, optional media root (mounted at
   `/data`), PUID/PGID, and timezone, all pre-filled with defaults.
5. **Review** — the exact stack TOML that will be written. `enter` saves and
   applies, `s` saves only, `e` saves and opens the file in `$EDITOR` (the
   edited file is re-validated and reloaded when the editor exits), `↑/↓`
   scrolls.

The generated file is written to `~/.config/argus/stacks/<name>.toml` either
way, so every default the wizard chose can be changed later with an editor or
`argus stack`. Applying runs the same orchestration as `argus stack apply`
(the shared `stackrun` package): plan, provision the target if declared, apply
the Salt state, record the run, and register each published endpoint in the
service registry — so the service shows up under **Services** immediately with
health checks and can be wired for DNS/Traefik. Re-applying is idempotent.

## Commands

```bash
argus stack list                     # built-in + user stacks
argus stack show servarr             # target, install root, services
argus stack show servarr --compose   # what Compose will receive
argus stack show servarr --sls       # what Salt will apply
argus stack init servarr             # write ~/.config/argus/stacks/servarr.toml
argus stack apply servarr --yes      # install/update on the target minion
argus stack apply servarr --dry-run  # readiness plan only
argus stack apply servarr --yes --target media01   # one-off target override
```

`apply` requires SSH access to the Proxmox host (for the Salt master) and an
accepted Salt key for the target minion. Without a target the plan reports a
warning and `apply` refuses to run.

A stack with a `[provision]` block creates the target VM itself, then installs
a Salt minion on it and applies the stack. When the target key is already
accepted, provisioning is skipped, so re-applying is safe. `--dry-run` prints
`would provision <name> on <node> (vmid <id>)` and never changes a host.

## Format

```toml
name        = "servarr"              # also the Salt state name: argus.servarr
description = "Media automation"
target      = "phoenix-servarr"      # accepted Salt minion ID
node        = "proxmox"              # Proxmox node, informational
vmid        = 101                    # Proxmox VMID, informational
install_root = "/opt/argus/servarr"  # compose.yaml and service configs
media_root   = "/mnt/media"          # mounted at /data in every service
puid         = 1000
pgid         = 1000
timezone     = "UTC"

[[service]]
id          = "sonarr"
name        = "Sonarr"
image       = "lscr.io/linuxserver/sonarr:latest"
port        = 8989                   # host:container, same port
config_path = "/opt/argus/servarr/sonarr/config"
config_owner = "ubuntu:ubuntu"       # optional owner for config_path
user = "1000:1000"                   # optional container user[:group]
command = ["gateway", "run"]         # optional container command
health_path = "/ping"
network_mode = "service:vpn"         # optional: host, none, bridge, or service:<id>
cap_add = ["NET_ADMIN"]               # optional Linux capabilities
devices = ["/dev/net/tun"]            # optional host device passthrough

[[service]]
id     = "worker"
image  = "example/worker:1"
config_path = "worker"               # relative to install_root
config_target = "/config"
env = { MODE = "batch" }

[[service.volume]]
host = "/mnt/downloads"
container = "/downloads"
read_only = false
```

Rules enforced before rendering:

- `name`, `id` must match `[a-z0-9][a-z0-9._-]*`.
- `install_root`, `media_root`, `config_path`, volume hosts and container paths
  must be absolute, clean Linux paths with no `..`.
- A relative `config_path` is resolved under `install_root`.
- Service IDs and published ports must be unique.
- Image names cannot contain whitespace.
- `command` arguments are non-empty single lines; `config_owner` and `user`
  are `user[:group]` (numeric IDs or names). A stack sets `config_owner` when
  the container runs as a non-root UID that must write its bind mount.
- `network_mode` is `host`, `none`, `bridge`, or `service:<id>` naming another
  service in the same stack (never itself). A service that joins a namespace
  publishes no port and declares no `health_path`, because docker-compose
  rejects port publishing on a joining container — the port and the probe belong
  to the service whose namespace is shared.
- `cap_add` entries are upper-case capability names; `devices` entries are
  absolute host paths, optionally `host:container`.
- An env value of `keychain:<item>` reads that Keychain item when the Compose
  file and SLS are rendered. A missing item fails `apply` before anything is
  pushed, and the reference — never the secret — is what TOML output and error
  messages carry.
- Unknown TOML keys are errors, so a typo never silently changes behavior.

### VPN sidecar

To confine one container to a VPN, give the tunnel its own service and let the
other join its namespace. The tunnel container owns the published port and the
health probe, and it is the DNS name the rest of the stack must use:

```toml
[[service]]
  id = "vpn"
  image = "qmcgaw/gluetun:latest"
  port = 8080                        # the shared namespace's published port
  config_path = "vpn/config"
  health_path = "/"                  # probes the confined app through the tunnel
  cap_add = ["NET_ADMIN"]
  devices = ["/dev/net/tun"]
  env = { VPN_SERVICE_PROVIDER = "mullvad", VPN_TYPE = "wireguard", WIREGUARD_PRIVATE_KEY = "keychain:mullvad_wg_private_key", WIREGUARD_ADDRESSES = "10.68.32.30/32" }

[[service]]
  id = "downloader"
  image = "lscr.io/linuxserver/qbittorrent:latest"
  config_path = "downloader/config"
  network_mode = "service:vpn"       # no port, no health_path
```

The confined container has no route of its own, so the tunnel's firewall is the
kill switch: if the handshake drops, the app stops sending rather than falling
back to the host's address. Point other services at `vpn:<port>`, not at the
confined service's id — it no longer has a name on the stack network.

## Provisioning the target VM

Add a `[provision]` block when the stack should own its guest. `apply` creates
the VM, waits for SSH, installs and starts `salt-minion`, accepts its key on the
master, and only then applies the stack.

```toml
[provision]
node = "proxmox"
vmid = 104
name = "phoenix-hermes"
cloud_image = "local:iso/noble-server-cloudimg-amd64.img"
storage = "local-lvm"
cores = 2
memory_mb = 4096
cpu_type = "host"           # or a migration-safe model such as x86-64-v2-AES
disk_gb = 32
bridge = "vmbr0"
ci_user = "ubuntu"          # never "admin": Ubuntu cloud images already have an admin group
ipconfig = "ip=192.168.0.104/24,gw=192.168.0.1"
nameserver = "192.168.0.42"
searchdomain = "phoenix.arpa"
ssh_public_key = "ssh-ed25519 AAAA... argus"
ssh_private_key = "/Users/alytaphoenix/.ssh/argus_bootstrap"
```

How it works:

- `cloud_image` is a Proxmox volume ID that already exists on the master
  (usually under `local:iso/`). argus runs `qm create`, `qm importdisk`,
  `qm set`, an optional `qm resize`, and `qm start` on the Proxmox host over
  SSH. The public key is written through a temporary file, never inline in a
  shell command.
- `template` (an existing VMID) is the alternative to `cloud_image`: argus
  performs a full clone, resizes it, applies cloud-init, and starts it. Exactly
  one of `template` or `cloud_image` is required.
- `node`, `name`, `storage`, `ipconfig`, and `ssh_public_key` are required.
  `vmid` is optional; argus asks Proxmox for the next free ID when it is 0.
- `minion_id` defaults to the stack's `target`.
- `cores`, `memory_mb`, `disk_gb`, `bridge`, `ci_user`, `nameserver`, and
  `searchdomain` fall back to `[defaults]` in `config.toml` when omitted.
  `ssh_private_key` falls back to `[globals] ssh_key`.
- `cpu_type` defaults to `host`. Use `host` when the guest runs a native binary
  that needs the host's instruction set (for example a GraalVM `signal-cli`
  build that requires AVX2); use `x86-64-v2-AES` when the VM must migrate
  between dissimilar CPUs.
- The target address comes from `ipconfig`; use `ip=dhcp` to wait for the QEMU
  guest agent to report a lease.
- If the target's Salt key is already accepted the whole step is skipped, and
  an existing VMID is started rather than recreated.
- Keys never appear in logs. `--dry-run` only prints
  `would provision <name> on <node> (vmid <id>)`.

## Built-in servarr stack

`stack/builtin/servarr.toml` defines seven services with standard ports:
Prowlarr, Sonarr, Radarr, Lidarr, Whisparr, a headless qBittorrent download
client, and Bazarr subtitles. Everything but Whisparr uses the LinuxServer
images; Whisparr uses `ghcr.io/hotio/whisparr:v3` because upstream ships no
official image, `lscr.io/linuxserver/whisparr` no longer exists on the registry,
and hotio's `latest` tag still tracks the 2.2 release line.

| Service | Port | Config |
| --- | --- | --- |
| Prowlarr | 9696 | `/opt/argus/servarr/prowlarr/config` |
| Sonarr | 8989 | `/opt/argus/servarr/sonarr/config` |
| Radarr | 7878 | `/opt/argus/servarr/radarr/config` |
| Lidarr | 8686 | `/opt/argus/servarr/lidarr/config` |
| Whisparr | 6969 | `/opt/argus/servarr/whisparr/config` |
| qBittorrent | 8080 | `/opt/argus/servarr/qbittorrent/config` |
| Bazarr | 6767 | `/opt/argus/servarr/bazarr/config` |

All seven mount `media_root` at `/data`, which keeps imports and hardlinks on the
same filesystem. Keep downloads and the media library under one mount to avoid
cross-device moves.

Neither new service is usable straight after `apply`, because both keep their
upstream defaults:

- qBittorrent prints a temporary `admin` password on every container start, so
  set a real one in the WebUI (Options → WebUI) before the next restart, and give
  each *arr app a download client pointing at `qbittorrent:8080` with its own
  category. Credential-free access from the other containers needs
  `bypass_auth_subnet_whitelist`, not `auth_subnet_whitelist` — the latter is
  accepted and ignored.
- Bazarr's *Use Sonarr* and *Use Radarr* toggles (Settings → Library) are off by
  default, and it does nothing while they are off. Its own REST API is dormant
  until a key exists; Bazarr generates one under the top-level `auth:` section of
  `config/config.yaml`, and it is sent as `X-Api-Key`.

Both are per-app settings held in the bind-mounted config directory, so they
survive a re-apply.

Customize it rather than applying the built-in target blindly:

```bash
argus stack init servarr --target phoenix-servarr
$EDITOR ~/.config/argus/stacks/servarr.toml
argus stack show servarr --compose
argus stack apply servarr --yes
```

## Prerequisites on the target minion

The rendered Salt state includes `argus.docker`, which installs Docker and
Compose. It does not prepare storage or secrets:

- Mount NFS/TrueNAS media at `media_root` before applying. Docker will create an
  empty directory if the mount is missing, and the apps will see an empty
  library instead of an error.
- Set `puid`/`pgid` to the owner of the media files.
- Reserve the published ports; argus does not check for conflicts on the host.
- API keys are generated by each app on first boot. Add them to
  `[servarr.<app>]` in `config.toml` (or the config editor) after the containers
  are healthy. argus intentionally does not read them from container files.

## After apply

`argus stack apply` registers each published service endpoint in the local
service registry, so it appears under **Services** with health checks and can be
wired for DNS/Traefik. Registration uses `<target>.<globals.domain>` when a
domain is configured.

Applying the same stack again is safe: Salt keeps the Compose file current and
the `cmd.wait` state restarts the project when the file changes.

## Relationship to formulas

Formulas in `formula/catalog.go` remain the opinionated platform baseline
(base, Docker, DNS, certificates, and so on). A stack is an installable formula
generated from a TOML definition: it carries the same `KindBuiltin`, file
materialisation, dependency resolution, and apply status as the built-ins. The
difference is where it runs: a stack has a `target` minion, while platform
formulas apply on the Salt master.
