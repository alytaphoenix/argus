# Inventory docs — auto-generated homelab documentation

`argus inventory` generates a markdown document of the whole homelab from
**live Proxmox data** combined with argus's **local inventory** — no manual
documentation to keep in sync.

## Usage

```sh
argus inventory                 # markdown to stdout
argus inventory --out INV.md    # write to a file
argus inventory --json          # machine-readable JSON
argus inventory --offline       # local database only, no Proxmox queries
```

## What's in the document

| Section | Source |
| --- | --- |
| Cluster (nodes, CPU/memory/uptime) | live Proxmox |
| Guests per node (ID, name, type, status, IP, resources) | live Proxmox |
| Subnets + IP assignments (IPAM) | local database |
| Services registry (host, port, scheme, enabled, tunnel flag) | local database |
| Provisioned VMs | local database |
| IPAM conflicts | computed (see [IPAM](ipam.md)) |

Empty sections are omitted, so `--offline` on a fresh install still produces
a valid (minimal) document.

## How guest IPs are discovered

1. **qemu guest agent** (`network-get-interfaces`) for running VMs — the
   most accurate source.
2. **Static network config fallback** — when the agent doesn't answer, argus
   reads the guest's cloud-init `ipconfigN` (qemu) or `netN` (lxc) config and
   documents the static IPv4 there. DHCP guests show `—`.

## Tips

- Commit the generated file to your infra repo and regenerate it in CI or
  after changes: `argus inventory --out docs/INVENTORY.md`.
- Pair with the [IPAM tab](ipam.md): assignments and conflicts in the doc
  come from the same data the TUI edits.
