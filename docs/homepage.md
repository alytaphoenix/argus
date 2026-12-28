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
