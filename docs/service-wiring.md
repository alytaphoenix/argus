# Service DNS, Traefik, and automatic TLS

argus keeps a registry of services in the **Services** screen. When a service
is added, updated, or removed, argus regenerates a Salt pillar and applies the
`services.wiring` state on the Salt master. The same refresh runs after a
provisioned node's Salt profile is applied, so newly managed nodes pick up the
current DNS and TLS configuration.

This replaces the old manual `w` step. `w` still exists as a force-refresh.
No `/srv/pillar/top.sls` change is needed: argus passes the generated pillar to
`state.apply` inline. It also writes `/srv/pillar/argus_services.sls` (`0600`)
for inspection or for operators who prefer a conventional top-file include.

## Base services preflight and one-key wiring

The Services screen continuously checks that the **essential base services
fit** before anything is auto-configured. A status banner under the tab bar
shows each base service (Salt master, domain, DNS, ingress, certs) as
● ready / ◐ degraded / ○ missing:

- **`P`** — open the full preflight report: what each check found and how to
  fix it (for example "create a primary zone `homelab.local` in Technitium").
- **`W`** — wire everything: re-run the preflight, and only when every
  essential check passes, auto-configure **DNS records, Traefik routes, and
  TLS certificates for all enabled services** in one keystroke (confirmed
  with `y`). When a check fails, nothing is applied — the report opens
  instead so you can see exactly what to fix. Warnings (for example no
  step-ca configured) don't block: DNS and routes are still wired, just
  without automatic certificates.

The preflight verifies live reachability, not just config fields: the Salt
master minion answers `test.ping`, Technitium responds and hosts a zone for
your domain, something listens on the ingress IP's HTTP port, and the step-ca
ACME directory responds.

## What gets created

For every enabled service in the registry:

| Service scheme | DNS record | Traefik route | Certificate |
| --- | --- | --- | --- |
| `http` / `https` | `A <slug>.<domain>` → Traefik ingress | `/etc/traefik/dynamic/<slug>.yml` | step-ca ACME (when configured) |
| `tcp` (or anything else) | `A <slug>.<domain>` → service host, or `CNAME` when the host is a name | none | none |

- `<slug>` is the lower-case, hyphenated service name (for example
  `Proxmox Web UI` → `proxmox-web-ui`).
- `tcp` services are not proxied: the DNS record points directly at the
  service so tools that speak non-HTTP protocols still work.
- Disabled services are removed from Traefik on the next refresh.
- Traefik obtains and renews certificates itself through the step-ca ACME
  resolver. If ACME is not configured, Traefik serves its built-in self-signed
  certificate for `websecure`.

## Public exposure via Cloudflare Tunnel

Services can also be published on **public hostnames** through a Cloudflare
Tunnel, without opening any inbound firewall ports:

1. Create a tunnel in the Cloudflare dashboard and place its
   `credentials.json` on the tunnel node (default
   `/etc/cloudflared/credentials.json`).
2. Set `[tunnel] tunnel_id` (plus optional `node`, `domain`,
   `credentials_file`, `config_path`) — or fill in the **Tunnel** section of
   the config editor.
3. Apply the **cloudflared** formula from Orch → Bootstrap.
4. Press **`t`** on a service in the Services screen to flag it for public
   exposure (confirmed with `y` — this makes the service reachable from the
   internet), then press **`W`** to publish.

`W` writes `/etc/cloudflared/config.yml` on the tunnel node with one ingress
rule per flagged service (`<slug>.<domain>` → `http://<host>:<port>`, plus a
404 catch-all) and restarts the `cloudflared` container. Flagged services
show a `yes` in the **Tun** column. When no `domain` is set, hostnames fall
back to `<slug>.<tunnel-id>.cfargotunnel.com`. The preflight reports the
tunnel connector's status when a tunnel is configured; a missing connector
is a warning and does not block DNS/route/cert wiring.

## Requirements

```toml
[globals]
domain = "home.arpa"

[technitium]
url = "http://dns.home.arpa:5380"
# token stored in the Keychain (technitium_token)

[salt]
url           = "https://pve.home.arpa:8000"
username      = "saltapi"
master_minion = "proxmox"
# password stored in the Keychain (salt_password)

[traefik]
# Optional. Defaults to the host in the Proxmox URL. This must be the address
# clients and step-ca use to reach Traefik (port 80 for ACME HTTP-01).
ingress_ip = "192.168.1.10"

[stepca]
url              = "https://ca.home.arpa:8443"
fingerprint      = "..."      # optional, recommended
acme_provisioner = "acme"     # default when [stepca] url is set
# acme_url = "https://ca.home.arpa:8443/acme/acme/directory"  # optional
```

The Salt master must also have the Traefik formula installed:

```bash
argus bootstrap apply --yes --formulas base,docker,traefik
```

Applying the formula creates `/etc/traefik/traefik.yml`, mounts
`/etc/traefik` into the Traefik container, and enables the file provider.
Existing installations need the formula re-applied once to pick up the
`--configFile` flag and mount.

## step-ca ACME

The **stepca** formula deploys a private CA with an ACME provisioner in one
step (Orch → Bootstrap, or `argus bootstrap apply --yes --formulas base,docker,stepca`).
The container self-initializes on first start; the CA password is generated
into `/etc/stepca/secrets/password` and the root certificate lands at
`/etc/stepca/certs/root_ca.crt`.

Deployment notes from real homelab rollouts:

- **Image is pinned to `smallstep/step-ca:0.30.2`.** 0.31.x breaks the ACME
  protocol against Traefik (smallstep/certificates#2917: `bad record MAC` on
  challenge POSTs, `expected POST-as-GET` on authz polls). Do not bump to
  `:latest` without re-testing issuance.
- **State directory is owned by UID 1000** (`user: 1000`, `group: 1000` in the
  SLS) because the container entrypoint runs as the unprivileged `step` user;
  root-owned `/etc/stepca` puts the container in a restart loop.
- **ACME validation targets must resolve from inside the step-ca container.**
  When the host's local zone (e.g. `phoenix.arpa` on Technitium) does not
  resolve for containers (UDP hairpin to host-published :53 fails), set the
  `argus_ca_extra_hosts` pillar to a list of `fqdn=ip` entries — the formula
  renders them as compose `extra_hosts` so HTTP-01 validation reaches Traefik.
  `argus_ca_dns_names` (SANs for the CA's own TLS cert) and `argus_ca_dns`
  (upstream resolvers) are also supported.

Two follow-ups on the node:

1. **Trust the root in Traefik** so its ACME client accepts the CA's TLS
   certificate. The `traefik:v3` image is scratch-based (no shell, no
   `update-ca-certificates`), and Go reads `SSL_CERT_FILE` *instead of* the
   system bundle — so build a combined bundle on the host (system roots +
   `/etc/stepca/certs/root_ca.crt`), mount it via the existing `/etc/traefik`
   volume, set `SSL_CERT_FILE=/etc/traefik/certs/ca-bundle.crt` in the Traefik
   compose `environment:`, and **recreate** the container (`docker compose up
   -d`; `docker restart` preserves the old env).
2. **Point argus at the CA** — set `[stepca] url = "https://<host>:9000"`,
   `acme_provisioner = "acme"`, and `root_fingerprint` to the root's DER
   SHA-256 (lowercase, no colons) from
   `step certificate fingerprint /etc/stepca/certs/root_ca.crt` on the CA
   host — never hand-transcribe it; compute it programmatically. The config
   editor's Certificates section can fill these in.

If you run step-ca yourself instead, create an ACME provisioner on the CA
host:

```bash
step ca provisioner add acme --type ACME
systemctl restart step-ca
```

The CA must be able to reach the Traefik ingress on port 80 for the HTTP-01
challenge. The default ACME directory is:

```text
<stepca.url>/acme/<acme_provisioner>/directory
```

Use `[stepca] acme_url` if your step-ca uses a non-standard ACME path.

Check the result from the Services screen:

- **DNS** tab: the `<service>.<domain>` record points at the Traefik ingress.
- **Certificates** tab: run a health check on the service; TLS metadata is
  captured and stored.
- Traefik logs: `docker logs traefik` should show ACME orders completing.

## Provisioned nodes

When a VM is cloned from the Provision screen and `[globals] domain` +
`[technitium]` are configured, argus waits up to 90 seconds for the QEMU guest
agent to report an IPv4 address and creates:

```text
<vm-name>.<domain>  A  <guest-ip>
```

The record is best-effort: if the guest agent is not installed or does not
report an IP, provisioning still succeeds and the Provision screen shows a
warning. The IP is also written back to `provisioned_vms` for later operations.

Per-node certificates are intentionally **not** issued. Certificates are issued
for the service names that Traefik exposes, which is what browsers and clients
actually validate.

## Security and failure behavior

- The Technitium token is written to `/etc/argus/technitium.token` with mode
  `0600` and is never embedded in the pillar or the Salt state.
- The pillar is written with mode `0600`; the state is `0644`.
- DNS and Traefik updates are best-effort. A failed wiring apply is reported in
  the UI but does not fail a VM clone or a Salt profile application.
- The dynamic directory `/etc/traefik/dynamic` is argus-managed. Files ending in
  `.yml` that do not correspond to a registered service are removed on refresh.
- DNS records are **not** deleted automatically when a service is removed; a
  stale record points at the ingress and returns a Traefik 404. Delete it from
  the **DNS** tab if needed.
