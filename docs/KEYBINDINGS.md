# Keybindings

Generated from `ui/help.go` — do not edit by hand. Regenerate with `go generate ./ui`.

Global keys apply on every screen unless a dialog or text input captures the
keyboard. Destructive actions are marked "(confirms)": they require an explicit
`y`/`Y` — `enter` never confirms a destructive dialog.

## Global

| Keys | Action |
| --- | --- |
| `tab / shift+tab` | switch section (when no dialog is open) |
| `ctrl+p` | jump to any section (palette) |
| `b / esc` | back one level |
| `ctrl+c` | quit |

## Nodes (Proxmox)

| Keys | Action |
| --- | --- |
| `enter` | open node → guests |
| `p` | cloud-init / salt profiles |
| `?` | credentials (Keys screen) |
| `R` | refresh nodes |

## Guests

| Keys | Action |
| --- | --- |
| `enter` | guest detail |
| `space` | select / deselect guest |
| `s / S / r` | start / stop / reboot cursor guest |
| `d` | destroy guest (confirms) |
| `t` | ssh to cursor guest |
| `c` | provision a new VM |
| `z` | right-size recommendations |
| `A / X / B` | bulk start / stop / reboot selected |
| `D` | clear selection |
| `R` | refresh |

## Guest Detail

| Keys | Action |
| --- | --- |
| `s / S / r` | start / stop / reboot |
| `t` | ssh |
| `d` | delete snapshot (snapshots tab, confirms) |
| `L / l` | next detail tab |
| `R` | refresh |

## Salt Minions

| Keys | Action |
| --- | --- |
| `enter` | minion detail |
| `a` | apply highstate (confirms) |
| `D` | distribute argus SSH pubkey to online minions (confirms) |
| `s` | guided salt setup / reconfigure |
| `K` | minion keys (accept / reject pending) |
| `R` | refresh |

## Minion Detail

| Keys | Action |
| --- | --- |
| `a` | apply highstate (confirms) |
| `A` | apply custom state (confirms) |
| `p` | pick saved salt profile (confirms) |
| `R` | refresh |

## Orchestrate

| Keys | Action |
| --- | --- |
| `←/→ or h/l` | Keys / Pending / Pillar / Bootstrap tabs |
| `a / r` | accept / reject pending key |
| `enter` | act on selected item |
| `x` | bootstrap: check all services |
| `P` | bootstrap: provision all missing |
| `s` | bootstrap: skip / apply pending VM |

## Platform

| Keys | Action |
| --- | --- |
| `x / r` | inspect platform + formula registry |
| `space` | select formula |
| `a / A` | apply selected / baseline (confirms) |
| `f` | filter installable formulas |

## Nomad Jobs

| Keys | Action |
| --- | --- |
| `enter` | job detail |
| `S` | stop job (confirms) |
| `R` | refresh |

## Job Detail

| Keys | Action |
| --- | --- |
| `S` | stop job (confirms) |
| `R` | refresh |

## Provision VM

| Keys | Action |
| --- | --- |
| `tab / ↓` | next field |
| `shift+tab / ↑` | previous field |
| `enter` | next field, or submit on the last field |
| `ctrl+s` | submit |
| `ctrl+l` | load cloud-init profile by name |
| `esc` | cancel |

## Keys (Credentials)

| Keys | Action |
| --- | --- |
| `enter` | edit / paste credential |
| `d` | delete credential (confirms) |

## Profiles

| Keys | Action |
| --- | --- |
| `n` | new profile |
| `enter` | edit profile |
| `d` | delete profile (confirms) |
| `ctrl+s` | save |
| `←/→` | switch cloud-init / salt profiles |

## Metrics

| Keys | Action |
| --- | --- |
| `←/→ or h/l` | switch metrics tab |
| `c` | custom PromQL query |
| `f` | Loki log filter |
| `R` | refresh / run query |

## Services

| Keys | Action |
| --- | --- |
| `←/→ or h/l` | switch services tab |
| `a` | add service / DNS record |
| `n` | new service wizard (catalog or generic, VM or minion) |
| `d` | delete service / record (confirms) |
| `t` | toggle public Cloudflare Tunnel exposure (confirms) |
| `s` | toggle SSO login requirement (confirms) |
| `w` | push pillar + state to Salt master (confirms) |
| `W` | wire DNS + routes + certs for all services (preflight-gated, confirms) |
| `P` | base services preflight report |
| `ctrl+t` | pick service template |
| `p / D` | provision / discover host |
| `r` | run health checks |
| `IPAM tab: a / s / d / r` | add assignment / add subnet / delete (confirms) / rescan conflicts |

## Right-Sizing

| Keys | Action |
| --- | --- |
| `r / e / d` | apply recommended / custom / disk resize (confirms) |
| `A` | apply all recommendations (confirms) |
| `?` | ask Claude for an explanation |
| `R` | reload analyses |

## PXE

| Keys | Action |
| --- | --- |
| `←/→ or h/l` | switch PXE tab |
| `a` | add profile / group |
| `d` | delete profile / group (confirms) |
| `S` | sync all to Matchbox (confirms) |
| `enter` | clone template (templates tab) |
| `R` | reload |

## Security

| Keys | Action |
| --- | --- |
| `←/→ or h/l` | switch security tab |
| `d / u` | unban CrowdSec decision (confirms) |
| `r` | refresh / run scan (per tab) |
| `R` | reload all |
| `i / t` | custom scan target / toggle scan mode |
| `enter` | remediate finding (confirms) |
| `s` | set CVE scan target |

## Settings

| Keys | Action |
| --- | --- |
| `↑/↓` | navigate settings |
| `enter / e` | edit selected setting |
| `R` | reload |

## Maintenance

| Keys | Action |
| --- | --- |
| `←/→ or h/l` | runs / schedules / configure tabs |
| `r` | run selected schedule now (confirms) |
| `n` | new schedule |
| `d` | delete schedule (confirms) |
| `R` | refresh |

## Plex

| Keys | Action |
| --- | --- |
| `←/→ or h/l` | switch Plex tab |
| `r` | refresh |
| `R` | reload all |
| `A` | auto-configure libraries from TrueNAS (confirms) |

## Runbooks

| Keys | Action |
| --- | --- |
| `←/→ or h/l` | switch runbook tab |
| `n` | new runbook |
| `e` | edit runbook |
| `d` | delete runbook (confirms) |
| `r` | run runbook (confirms) |

## Alert Routes

| Keys | Action |
| --- | --- |
| `n` | new alert route |
| `e` | edit route |
| `d` | delete route (confirms) |
| `t` | test webhook |

## Lifecycle

| Keys | Action |
| --- | --- |
| `n` | new policy |
| `e` | edit policy |
| `d` | delete policy (confirms) |
| `r` | run policy now (confirms) |

## New Service

| Keys | Action |
| --- | --- |
| `type / ↑/↓` | filter and navigate the app catalog |
| `enter` | select / next field / save & apply (review) |
| `s` | save the stack file only (review) |
| `e` | edit the stack file in $EDITOR (review) |
| `esc` | back one step / cancel |

