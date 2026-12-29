# Homepage — dynamic homelab index page

`argus homepage` builds and hosts a **live index page** of the homelab from
the service inventory: every enabled service gets a card with a link to the
right address and a live status dot. No manual dashboard to maintain — add a
service in argus and it appears on the page.

## Build vs host

```sh
argus homepage --once > index.html   # static build: render once to stdout
argus homepage                       # host: serve live on 127.0.0.1:8080
argus homepage --listen 0.0.0.0:8080 # serve on all interfaces
```

The TUI also embeds the server when `[homepage] listen` is set in the config
(logs go to `~/.config/argus/argus.log`, like the metrics server).

## What the page shows

- **One card per enabled service**, sorted by name (disabled services grayed
  at the end), with tunnel/SSO badges.
- **Links go to the right address**: when a homelab domain is configured,
  HTTP(S) services link to their Traefik route (`https://<slug>.<domain>`);
  otherwise they link directly to `scheme://host:port`. TCP services show
  their `host:port` as text (no clickable link).
- **Live status**: each card is probed with a TCP dial on render
  (green/red/gray dot + latency). The served page re-probes every 30 seconds
  and auto-refreshes in the browser.
- Header shows `up/total` counts, the domain, and the render time.

## Configuration

```toml
[homepage]
listen = "127.0.0.1:8080"   # empty disables the embedded server
title  = "Homelab"           # page heading
```

Also editable in the config editor's **Homepage** section.

## Security

The page lists every service and its address — treat it as sensitive. Keep
`listen` on loopback, or bind `0.0.0.0` only behind a firewall or
authenticated reverse proxy (for example Traefik with the SSO middleware:
add the homepage as a service and flag it with `s`).

## DNS setup page (`/dns`)

The server also hosts a **device onboarding page** at `/dns` (linked from the
index header as "DNS setup"). It shows the DNS server address and per-platform
instructions, and — when encrypted DNS is configured — a **one-tap Apple
profile install** with a QR code:

- `GET /dns` — HTML page: server address, manual instructions for iOS,
  Android, Windows, macOS, and Linux, plus the router-DHCP recommendation.
- `GET /dns/apple.mobileconfig` — generates an Apple configuration profile
  on the fly: an encrypted-DNS payload (`com.apple.dnsSettings.managed`,
  iOS 14+) pointing at your DoH endpoint, bundled with the step-ca root
  certificate (`com.apple.security.root`) so the device trusts it. iPhones
  and iPads install it via Safari → Settings → Profile Downloaded.

Enable the profile endpoint with:

```toml
[technitium]
url     = "http://192.168.0.53:5380"
doh_url = "https://dns.example.com/dns-query"  # your Technitium DoH endpoint

[stepca]
url = "https://ca.example.com:9000"            # root is embedded in the profile
```

Without `doh_url` (or without step-ca), `/dns` still renders with manual
instructions and the profile endpoint returns 404. Absolute URLs in the page
and QR code honor `X-Forwarded-Proto`, so they work behind Traefik.

### Server side: exposing the DoH endpoint

Technitium serves DoH as plain HTTP behind a TLS-terminating reverse proxy
(its `enableDnsOverHttp` mode). The recipe used on the homelab, with Traefik
terminating TLS via a step-ca ACME certificate:

1. **Publish the DoH-HTTP port** on the Technitium container — the argus
   formula's `compose.yaml` now maps `8053:8053/tcp` (add it manually on
   existing installs, then `docker compose up -d`; recreating the container
   causes a few seconds of DNS downtime on port 53).
2. **Enable DoH-HTTP in Technitium** (web console → Settings → DNS-over-HTTP,
   or `GET /api/settings/set`): `enableDnsOverHttp=true`,
   `dnsOverHttpPort=8053`, set `dnsReverseProxyNetworkACL` to the networks
   the proxy connects from (e.g. `127.0.0.0/8,172.16.0.0/12,<host-ip>` — the
   ACL is parsed as a comma-separated CIDR list), and set
   `dnsOverHttpRealIpHeader=X-Forwarded-For` so Traefik's automatic header
   provides the real client IP.
3. **Add a DNS record** for the DoH hostname (e.g. `dns.phoenix.arpa` A →
   the Traefik ingress IP) so clients can resolve the DoH server name.
   Registry services wired through argus get this automatically.
4. **Add a Traefik route** (`/etc/traefik/dynamic/dns.yml`): a `websecure`
   router with rule ``Host(`dns.phoenix.arpa`)`` and
   `tls.certResolver: stepca`, forwarding to `http://<host>:8053`.
5. **Let step-ca resolve the DoH hostname** for the ACME HTTP-01 challenge:
   add an `extra_hosts` entry (`dns.phoenix.arpa=192.168.0.42`) to the
   step-ca container and recreate it. Traefik then obtains the certificate
   automatically on first request.
6. **Set `doh_url`** in the argus config (above) and verify with a real
   query, e.g. `curl -H 'accept: application/dns-message'
   'https://dns.phoenix.arpa/dns-query?dns=<base64url-wire-query>'`.

Note: iOS cannot install *plain* DNS from a profile — only encrypted DNS.
Plain DNS on Apple devices is manual (Settings → Wi-Fi → ⓘ → Configure DNS)
or automatic via your router's DHCP settings. Android's Private DNS requires
a publicly trusted certificate, so a homelab CA won't validate there.
