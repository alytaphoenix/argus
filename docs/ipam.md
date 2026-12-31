# IPAM — subnets, IP assignments, and conflict detection

The **IPAM** tab on the Services screen is argus's built-in DCIM/IPAM
foundation: track your subnets, reserve IP addresses, and detect conflicts
against everything else argus knows about your homelab.

## What it tracks

- **Subnets** — CIDR (a bare IP is accepted as a host route), optional name,
  VLAN, and notes. Adding an existing CIDR updates it in place.
- **IP assignments** — a reserved IP plus hostname and notes. Adding an
  existing IP updates it in place.

Both live in argus's local database (`subnets`, `ip_assignments` tables), so
they work offline and survive restarts.

## Keys

| Key | Action |
| --- | --- |
| `↑/↓` (or `k`/`j`) | move the cursor (section headers are skipped) |
| `a` | add an IP assignment (ip, hostname, notes) |
| `s` | add a subnet (cidr, name, vlan, notes) |
| `d` | delete the selected subnet/assignment (confirmed with `y`) |
| `r` | rescan conflicts |

## Conflict detection

Pressing `r` (or visiting the tab) runs the detector over three inputs:

1. **Your assignments** — duplicate IPs, invalid IPs, and assignments that
   fall outside every tracked subnet.
2. **Your subnets** — overlapping CIDRs.
3. **The observed inventory** — everything argus already tracks:
   - the service registry (Services tab),
   - registered service hosts,
   - provisioned VMs with a known IP.

   An observed IP that matches an assignment under a *different* hostname is
   an error (`!`); an observed IP inside a subnet with no assignment is
   informational (`·`).

Conflicts are sorted by severity: errors (`!`) first, then warnings (`◐`),
then informational notes (`·`). Conflicts clear themselves when the
underlying data is fixed — rescan with `r`.

## How it fits the bigger picture

- Assignments give provisioning a source of truth for static IPs (a
  provisioning integration that auto-reserves the next free IP in a subnet
  is the natural next step).
- The service registry, DNS wiring, and tunnel exposure all read the same
  inventory, so a conflict found here usually explains a 502 or a
  misresolved hostname elsewhere.
