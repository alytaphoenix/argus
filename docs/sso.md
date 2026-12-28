# SSO — single sign-on for services

argus wires **Authelia-style forward-auth** into Traefik so selected
services require a login before they respond. The identity provider runs as
a container (the **authelia** formula); argus manages the Traefik side.

## Setup

1. **Deploy the provider** — apply the **authelia** formula from
   Orch → Bootstrap. It runs `authelia` + `redis` with auto-generated
   secrets in `/etc/authelia/secrets.env`.
2. **Configure the provider on the node**:
   - Set `AUTHELIA_SESSION_DOMAIN` in `/etc/authelia/secrets.env` to your
     cookie domain (e.g. `home.arpa`).
   - Add users to `/etc/authelia/users_database.yml`. Generate password
     hashes on the node:
     ```sh
     docker exec authelia authelia crypto hash generate argon2
     ```
   - Restart: `docker restart authelia`.
3. **Route the portal** — add the provider as a normal service in the
   registry (e.g. name `Auth`, host `192.168.1.10`, port `9091`, scheme
   `http`) so `auth.<domain>` reaches the login page. Do **not** flag the
   portal itself for SSO.
4. **Configure argus** — set `[sso]` in the config (or the **SSO** section
   of the config editor):
   ```toml
   [sso]
   url    = "http://192.168.1.10:9091"   # internal address Traefik calls
   portal = "https://auth.home.arpa"  # login URL (default https://auth.<domain>)
   domain = "home.arpa"               # cookie domain (default globals.domain)
   ```
5. **Protect services** — press **`s`** on a service in the Services screen
   (confirmed with `y`), then press **`W`** to wire.

## What `W` writes

- `/etc/traefik/dynamic/sso-auth.yml` — a `forwardAuth` middleware pointing
  at `<url>/api/verify?rd=<portal>`, passing `Remote-User`/`Remote-Groups`/
  `Remote-Name`/`Remote-Email` headers to backends.
- Every SSO-flagged service's router gets `middlewares: [sso-auth@file]`.

Traefik's file provider watches the directory, so changes apply without a
restart. Unflagging a service and pressing `W` removes the middleware
reference.

## Preflight

When `[sso] url` is set, the preflight (`P` on the Services screen) probes
the provider's `/api/health`. An unreachable provider is a **warning** — it
does not block DNS/route/cert wiring, but SSO-flagged services cannot
authenticate until the provider is back.

## Notes

- Only `http`/`https` services can be SSO-protected (forward-auth is an
  HTTP mechanism); the flag is ignored for `tcp` services.
- The formula's default access policy is `one_factor` for all domains —
  any logged-in user can reach any SSO-flagged service. Refine with
  `access_control` rules in `/etc/authelia/configuration.yml` as needed.
- User management (add/remove users from argus) is a planned follow-up;
  today users are edited in `users_database.yml` on the node.
