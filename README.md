# argus

[![CI](https://github.com/alytaphoenix/argus/actions/workflows/ci.yml/badge.svg)](https://github.com/alytaphoenix/argus/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/alytaphoenix/argus)](https://github.com/alytaphoenix/argus/releases)
[![Go Report Card](https://goreportcard.com/badge/github.com/alytaphoenix/argus)](https://goreportcard.com/report/github.com/alytaphoenix/argus)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)

![argus header](.github/header.gif)

A keyboard-first terminal UI for managing a Proxmox VE homelab, plus a
Prometheus exporter and an MCP server for AI agents.

argus brings the day-to-day homelab work into one place: nodes and guests,
provisioning, snapshots, Salt orchestration, service health, storage, media,
DNS, certificates, security alerts, maintenance windows, and runbooks. All
integrations except Proxmox are optional.

> argus is an independent project and is not affiliated with or endorsed by
> Proxmox Server Solutions GmbH.

```text
▸ Proxmox │ Salt │ Orch │ Platform │ Nomad │ Profiles │ Metrics │ Services │ PXE │ Security │
 Maintenance │ Plex │ Runbooks │ Alerts │ Lifecycle │ Settings │ Keys   tab/shift+tab · ctrl+p jump · H help
────────────────────────────────────────────────────────────────────────────────────────────────────
⚡ argus › proxmox homelab

  NODE                STATUS    CPU                  MEMORY                    CPU 24H        UPTIME
  ────────────────────────────────────────────────────────────────────────────────────────────────
  proxmox             ● online  ░░░░░░░░░░░░   0.2%  ███████░░░░░ 20.4GiB/31.1GiB  ▁▂▃▅▂▇   80d 17h

  ↑/k up  ↓/j down  enter open  p profiles  ? keys  R refresh  q quit
```

All 17 sections stay visible at all times — unconfigured integrations render
dimmed instead of disappearing, so tab positions never shift. `ctrl+p` opens
the command palette to jump straight to any screen.

## Features

- **Proxmox:** node/guest inventory, start/stop/reboot, destroy stopped
  guests (TUI or `argus vm delete`), snapshots, cloning, cloud-init
  provisioning, right-sizing recommendations, migration, and maintenance.

- **SSH access by default:** every new VM gets a cloud-init SSH public key —
  paste one or let argus generate an Ed25519 pair in `~/.ssh`, managed under
  Keys → "VM cloud-init". Provisioning refuses to clone without a valid key, and
  existing VMs are never modified.
- **Salt orchestration:** minion keys, pending VM applies, cluster pillar,
  guided Bootstrap, and service wiring.
- **Declarative service stacks:** TOML definitions under
  `~/.config/argus/stacks` render a Compose file and Salt state, target a named
  minion, and install to explicit paths. The built-in `servarr` stack covers
  Prowlarr, Sonarr, Radarr, Lidarr, and Whisparr. A TUI wizard (`n` on the
  Services tab) creates services from an app catalog with generated defaults,
  and stacks can be shared as recipes over static HTTP(S) servers or a local
  recipe repo dir. See [service stacks](docs/service-stacks.md) and
  [recipes](docs/recipes.md).
- **Platform bootstrap and formula registry:** inspects a Proxmox host, installs
  an isolated Salt master/API, and tracks an opinionated set of Salt formulas
  with apply/drift status.
- **Bootstrap:** checks DNS, certificates, TrueNAS, Plex, Servarr, Hermes, and
  Signal; inventories existing guests before proposing anything; never
  reprovisions an existing VM automatically.
- **Services:** health checks, service registry, automatic Technitium DNS
  records and Traefik routes, step-ca ACME certificates, TrueNAS
  pools/datasets, Home Assistant.
- **TrueNAS:** pools, datasets, alerts, and services on REST (≤25.10) or the
  JSON-RPC/WebSocket API (26.0+), plus `argus truenas` for dataset, service, and
  NFS share management from the shell.
- **Observability:** Prometheus queries, local resource history, Loki log
  browsing, and a built-in metrics exporter.
- **Security:** CrowdSec decisions, Wazuh agents/alerts, TCP port scanning.
- **Operations:** HA-aware maintenance schedules, runbooks, alert routes, VM
  lifecycle policies, and DB-backed settings.
- **AI:** optional Claude explanations in the TUI and a full MCP stdio server
  for agents.
- **Multi-platform:** macOS, Linux, and Windows; uses the OS keychain for
  secrets.

## Install

```bash
go install github.com/alytaphoenix/argus@latest
argus
```

Go 1.25+ is required; the module pins a patched Go 1.26.x toolchain for
security fixes. Make sure `$(go env GOPATH)/bin` is on your `PATH`.

### Build from source

```bash
git clone https://github.com/alytaphoenix/argus.git
cd argus
make build        # argus
make build-all    # argus + argus-metrics-server + argus-mcp-server
make test
```

### First run

With no working Proxmox config, `argus` shows a setup screen, tests the
connection, writes a minimal config, and stores the secret in the keychain.
Both auth modes are supported — API token (default) or username/password
(`ctrl+a` switches). On success it opens **Orch → Bootstrap** so the rest of
the homelab can be walked through in the same sitting.

```bash
argus config       # interactive config editor
argus truenas      # NAS status, datasets, services, NFS shares
argus --help
argus --version
```

## Documentation

- [Documentation index](docs/README.md) — start here.
- [Shareable recipes](docs/recipes.md) — recipe format, static HTTP(S) servers,
  the local recipe repo dir, and the `argus recipe` CLI.
- [Bootstrap and formulas](docs/bootstrap.md) — platform bootstrap, Salt runtime,
  opinionated formula registry.
- [Configuration](docs/configuration.md) — auth, secrets, env vars, sections.
- [Keybindings](docs/KEYBINDINGS.md) — every screen's keys, generated from the
  code (`go generate ./ui`).
- [TrueNAS](docs/truenas.md) — the two API generations and the `argus truenas`
  CLI reference.
- [Deployment](docs/deployment.md) — workstation, Proxmox host, systemd,
  upgrades.
- [Architecture](docs/architecture.md) — packages, screens, data flow.
- [Security and hardening](docs/security.md) — tokens, TLS, metrics, MCP,
  runbooks.
- [Troubleshooting](docs/troubleshooting.md).
- [Contributing](CONTRIBUTING.md) and [Code of Conduct](CODE_OF_CONDUCT.md).
- [Changelog](CHANGELOG.md).

## Proxmox host install

`scripts/bootstrap-pve.sh` installs the TUI binaries, a 0600 config, and the
`argus-metrics` systemd unit on a Debian/Proxmox host. It is idempotent and
non-destructive: without `--token` it does not touch `/etc/pve`, VMs,
containers, storage, networking, or Proxmox services.

```bash
# workstation
make dist-linux
scp -r dist/linux-amd64 root@pve:/root/argus-dist
scp scripts/bootstrap-pve.sh root@pve:/root/

# Proxmox host
/root/bootstrap-pve.sh --source /root/argus-dist --dry-run
/root/bootstrap-pve.sh --source /root/argus-dist
```

Add `--token` to create a Proxmox API token on first run. See
[deployment](docs/deployment.md) for the full guide, including service
management, upgrades, and token scoping.

The metrics endpoint binds to `127.0.0.1:9099` by default and has no
authentication. Put a firewall or authenticated reverse proxy in front of it
before exposing it remotely.

## Configuration

Copy [`config.toml.example`](config.toml.example) to
`~/.config/argus/config.toml`, or run `argus config`. Secrets belong in the OS
keychain; the config file is a fallback and is written with mode `0600`.

`ARGUS_CONFIG` overrides the config path. `ARGUS_*` environment variables
override individual settings; legacy `RATATASKR_*` names are still accepted.

## Security

argus can hold privileged credentials and can power-cycle VMs, reboot nodes,
apply Salt states, and run runbooks. Treat the workstation and any MCP client as
trusted administrators. See [SECURITY.md](SECURITY.md) for reporting,
[docs/security.md](docs/security.md) for the threat model and hardening
checklist, and the [October 2026 security review](docs/security-review-2026-10.md)
for recent findings.

## Contributing

Issues and pull requests are welcome. Read [CONTRIBUTING.md](CONTRIBUTING.md)
and run `make test`, `make vet`, `make lint`, and `make vuln` before opening a
PR. Please report security issues privately.

## License

[MIT](LICENSE) © 2026 Alyta Phoenix
