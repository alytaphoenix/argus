package formula

import (
	"fmt"

	"github.com/alytaphoenix/argus/stack"
)

// BuiltinRegistry returns argus's opinionated formula catalog.
//
// The baseline is deliberately small and safe: packages/chrony/unattended
// upgrades plus node exporter. Everything that publishes ports, installs a
// container runtime, or replaces a service is opt-in from the registry.
func BuiltinRegistry() (*Registry, error) {
	formulas := catalog()
	defs, err := stack.Builtins()
	if err != nil {
		return nil, err
	}
	for _, def := range defs {
		f, err := FromStack(def)
		if err != nil {
			return nil, fmt.Errorf("builtin stack %q: %w", def.Name, err)
		}
		formulas = append(formulas, f)
	}
	r, err := NewRegistry(formulas...)
	if err != nil {
		return nil, err
	}
	return r, nil
}

func catalog() []Formula {
	return []Formula{
		{
			ID:          "base",
			Name:        "Base system",
			Description: "Baseline packages, time sync, and unattended security updates.",
			Category:    "Platform",
			Version:     "1.0.0",
			Kind:        KindBuiltin,
			Priority:    10,
			Target:      "any",
			Provides:    []string{"base"},
			States:      []string{"argus.base"},
			Files: map[string]string{
				"init.sls": baseSLS,
			},
			Docs: "Installs ca-certificates, chrony, curl, jq, and unattended-upgrades. It does not change SSH or firewall settings.",
		},
		{
			ID:          "salt-minion",
			Name:        "Salt minion",
			Description: "Connects a host to the argus Salt master.",
			Category:    "Platform",
			Version:     "1.0.0",
			Kind:        KindBuiltin,
			Priority:    15,
			DependsOn:   []string{"base"},
			Target:      "minion",
			Provides:    []string{"salt-minion"},
			States:      []string{"argus.salt_minion"},
			Pillar:      map[string]any{"salt_master": "127.0.0.1"},
			Files:       map[string]string{"init.sls": saltMinionSLS},
			Docs:        "Requires the salt-minion package to already be present; the bootstrap installer handles the first minion.",
		},
		{
			ID:          "docker",
			Name:        "Docker Engine",
			Description: "Docker runtime and compose for containerized platform services.",
			Category:    "Runtime",
			Version:     "1.0.0",
			Kind:        KindBuiltin,
			Priority:    20,
			DependsOn:   []string{"base"},
			Target:      "any",
			Provides:    []string{"docker"},
			States:      []string{"argus.docker"},
			Files:       map[string]string{"init.sls": dockerSLS},
			Docs:        "Installs the Debian docker.io and docker-compose packages. Docker socket access is a privileged boundary.",
		},
		{
			ID:          "node-exporter",
			Name:        "Prometheus node exporter",
			Description: "Host CPU, memory, disk, and network metrics for Prometheus.",
			Category:    "Observability",
			Version:     "1.0.0",
			Kind:        KindBuiltin,
			Priority:    30,
			DependsOn:   []string{"base"},
			Target:      "any",
			Provides:    []string{"node-exporter"},
			States:      []string{"argus.node_exporter"},
			Health:      &Health{TCP: "127.0.0.1:9100", Path: "/metrics"},
			Files:       map[string]string{"init.sls": nodeExporterSLS},
			Docs:        "Installs prometheus-node-exporter and exposes :9100 on the minion.",
		},
		{
			ID:          "technitium",
			Name:        "Technitium DNS",
			Description: "Authoritative DNS for the homelab domain.",
			Category:    "Network",
			Version:     "1.0.0",
			Kind:        KindBuiltin,
			Priority:    40,
			DependsOn:   []string{"docker"},
			Target:      "any",
			Provides:    []string{"dns"},
			States:      []string{"argus.technitium"},
			Health:      &Health{TCP: "127.0.0.1:5380"},
			Files: map[string]string{
				"init.sls":     technitiumSLS,
				"compose.yaml": technitiumCompose,
			},
			Docs: "Runs technitium/dns-server with DNS on :53, the admin UI on :5380 and the DoH-HTTP backend on :8053 (put it behind a TLS-terminating reverse proxy such as Traefik — see docs/homepage.md). Configure zones before switching clients to it.",
		},
		{
			ID:          "uptime-kuma",
			Name:        "Uptime Kuma",
			Description: "Self-hosted uptime and service monitoring.",
			Category:    "Observability",
			Version:     "1.0.0",
			Kind:        KindBuiltin,
			Priority:    40,
			DependsOn:   []string{"docker"},
			Target:      "any",
			Provides:    []string{"uptime-kuma"},
			States:      []string{"argus.uptime_kuma"},
			Health:      &Health{TCP: "127.0.0.1:3001"},
			Files: map[string]string{
				"init.sls":     uptimeKumaSLS,
				"compose.yaml": uptimeKumaCompose,
			},
			Docs: "Runs louislam/uptime-kuma:1 on :3001 with a named volume.",
		},
		{
			ID:          "traefik",
			Name:        "Traefik",
			Description: "Reverse proxy and TLS termination for platform services.",
			Category:    "Network",
			Version:     "1.0.0",
			Kind:        KindBuiltin,
			Priority:    40,
			DependsOn:   []string{"docker"},
			Target:      "any",
			Provides:    []string{"traefik"},
			States:      []string{"argus.traefik"},
			Health:      &Health{TCP: "127.0.0.1:80"},
			Files: map[string]string{
				"init.sls":    traefikSLS,
				"traefik.yml": traefikStaticConfig,
			},
			Docs: "Runs traefik:v3 with :80/:443. The docker socket is mounted read-only; this is still a privileged interface. " +
				"Pillar argus_traefik_ssl_cert_file sets SSL_CERT_FILE to a CA bundle path inside the container " +
				"(needed for Traefik to trust a private step-ca when its ACME client calls the CA API).",
		},
		{
			ID:          "cloudflared",
			Name:        "Cloudflare Tunnel (cloudflared)",
			Description: "Outbound-only tunnel that publishes selected argus services on public hostnames.",
			Category:    "Network",
			Version:     "1.0.0",
			Kind:        KindBuiltin,
			Priority:    45,
			DependsOn:   []string{"docker"},
			Target:      "any",
			Provides:    []string{"tunnel"},
			States:      []string{"argus.cloudflared"},
			Files: map[string]string{
				"init.sls":     cloudflaredSLS,
				"compose.yaml": cloudflaredCompose,
			},
			Docs: "Runs cloudflare/cloudflared with the tunnel config argus writes to /etc/cloudflared/config.yml. " +
				"Create the tunnel and credentials.json in the Cloudflare dashboard first, then set [tunnel] in argus. " +
				"Mark services for public exposure with `t` on the Services screen and press `W` to publish ingress rules.",
		},
		{
			ID:          "authelia",
			Name:        "Authelia (SSO)",
			Description: "Single sign-on portal with forward-auth for Traefik-protected services.",
			Category:    "Network",
			Version:     "1.0.0",
			Kind:        KindBuiltin,
			Priority:    46,
			DependsOn:   []string{"docker", "traefik"},
			Target:      "any",
			Provides:    []string{"sso", "auth"},
			States:      []string{"argus.authelia"},
			Health:      &Health{TCP: "127.0.0.1:9091", Path: "/api/health"},
			Files: map[string]string{
				"init.sls":          autheliaSLS,
				"compose.yaml":      autheliaCompose,
				"configuration.yml": autheliaConfig,
			},
			Docs: "Runs authelia/authelia:4.39.28 + redis with auto-generated secrets in /etc/authelia/secrets.env. " +
				"A default admin user is created on first deploy; the random password is at /etc/authelia/ADMIN_PASSWORD " +
				"(change it after first login). Pillars: argus_sso_domain (cookie domain), argus_sso_portal (public URL). " +
				"Then set [sso] url/portal in argus and flag services with `s` on the Services screen. Press `W` to wire forward-auth.",
		},
		{
			ID:          "stepca",
			Name:        "step-ca (private CA)",
			Description: "Private certificate authority with an ACME provisioner for automatic service certificates.",
			Category:    "Network",
			Version:     "1.0.0",
			Kind:        KindBuiltin,
			Priority:    35,
			DependsOn:   []string{"docker"},
			Target:      "any",
			Provides:    []string{"certs", "ca", "step-ca"},
			States:      []string{"argus.stepca"},
			Health:      &Health{TCP: "127.0.0.1:9000", Path: "/health"},
			Files: map[string]string{
				"init.sls": stepcaSLS,
			},
			Docs: "Runs smallstep/step-ca with an ACME provisioner on :9000; the container self-initializes on first " +
				"start (password auto-generated into /etc/stepca/secrets/password). Pillars: argus_ca_name, " +
				"argus_ca_dns_names (SANs for the CA cert, default localhost), argus_ca_dns (container resolver, " +
				"needed when local zones only resolve via your internal DNS). After installing: trust " +
				"/etc/stepca/certs/root_ca.crt in the Traefik container, then set [stepca] url=https://<host>:9000 " +
				"and acme_provisioner=acme in argus and press `W` — services get automatic certificates.",
		},
		{
			ID:          "truenas",
			Name:        "TrueNAS",
			Description: "Existing TrueNAS storage appliance, wired into argus services.",
			Category:    "Storage",
			Version:     "external",
			Kind:        KindIntegration,
			Priority:    50,
			Target:      "any",
			Provides:    []string{"truenas"},
			Health:      &Health{TCP: "443", Path: "/api/v2.0/system/info"},
			Docs:        "Integration only: configure [truenas] url + api_key in argus.",
		},
		{
			ID:          "plex",
			Name:        "Plex Media Server",
			Description: "Existing Plex server, wired into argus media and health checks.",
			Category:    "Media",
			Version:     "external",
			Kind:        KindIntegration,
			Priority:    60,
			Target:      "any",
			Provides:    []string{"plex"},
			Health:      &Health{TCP: "32400"},
			Docs:        "Integration only: configure [plex] url + token in argus.",
		},
		{
			ID:          "hermes",
			Name:        "Hermes agent",
			Description: "Existing Hermes automation agent.",
			Category:    "Automation",
			Version:     "external",
			Kind:        KindIntegration,
			Priority:    70,
			Target:      "any",
			Provides:    []string{"hermes"},
			Health:      &Health{TCP: "7583"},
			Docs:        "Integration only: configure [hermes] url + api_key in argus.",
		},
	}
}

const baseSLS = `# Managed by argus — opinionated platform baseline.
argus-base-packages:
  pkg.installed:
    - names:
      - ca-certificates
      - chrony
      - curl
      - jq
      - unattended-upgrades

argus-base-chrony:
  service.running:
    - name: chrony
    - enable: True
    - require:
      - pkg: argus-base-packages

argus-base-unattended:
  service.running:
    - name: unattended-upgrades
    - enable: True
    - require:
      - pkg: argus-base-packages
`

const saltMinionSLS = `# Managed by argus — connect this host to the Salt master.
argus-salt-minion-config:
  file.managed:
    - name: /etc/salt/minion.d/argus.conf
    - contents:
      - "master: {{ pillar.get('salt_master', '127.0.0.1') }}"
      - "id: {{ grains.get('id', grains.get('host', 'minion')) }}"
    - makedirs: True

argus-salt-minion:
  pkg.installed:
    - name: salt-minion

argus-salt-minion-service:
  service.running:
    - name: salt-minion
    - enable: True
    - require:
      - pkg: argus-salt-minion
      - file: argus-salt-minion-config
`

const dockerSLS = `# Managed by argus — container runtime.
argus-docker-packages:
  pkg.installed:
    - names:
      - docker.io
      - docker-compose

argus-docker-service:
  service.running:
    - name: docker
    - enable: True
    - require:
      - pkg: argus-docker-packages
`

const nodeExporterSLS = `# Managed by argus — host metrics.
argus-node-exporter:
  pkg.installed:
    - name: prometheus-node-exporter

argus-node-exporter-service:
  service.running:
    - name: prometheus-node-exporter
    - enable: True
    - require:
      - pkg: argus-node-exporter
`

const technitiumSLS = `# Managed by argus — Technitium DNS container.
include:
  - argus.docker

/opt/argus/technitium:
  file.directory:
    - makedirs: True

argus-technitium-compose:
  file.managed:
    - name: /opt/argus/technitium/compose.yaml
    - source: salt://argus/technitium/compose.yaml
    - makedirs: True

argus-technitium-up:
  cmd.run:
    - name: docker-compose up -d
    - cwd: /opt/argus/technitium
    - unless: docker-compose ps --services --filter status=running | grep -qx technitium
    - require:
      - file: argus-technitium-compose
      - pkg: argus-docker-packages
      - service: argus-docker-service
`

const technitiumCompose = `services:
  technitium:
    image: technitium/dns-server:latest
    container_name: technitium
    restart: unless-stopped
    ports:
      - "53:53/tcp"
      - "53:53/udp"
      - "5380:5380/tcp"
      - "8053:8053/tcp"
    volumes:
      - technitium-config:/etc/dns
volumes:
  technitium-config:
`

const uptimeKumaSLS = `# Managed by argus — Uptime Kuma container.
include:
  - argus.docker

/opt/argus/uptime-kuma:
  file.directory:
    - makedirs: True

argus-uptime-kuma-compose:
  file.managed:
    - name: /opt/argus/uptime-kuma/compose.yaml
    - source: salt://argus/uptime_kuma/compose.yaml
    - makedirs: True

argus-uptime-kuma-up:
  cmd.run:
    - name: docker-compose up -d
    - cwd: /opt/argus/uptime-kuma
    - unless: docker-compose ps --services --filter status=running | grep -qx uptime-kuma
    - require:
      - file: argus-uptime-kuma-compose
      - pkg: argus-docker-packages
      - service: argus-docker-service
`

const uptimeKumaCompose = `services:
  uptime-kuma:
    image: louislam/uptime-kuma:1
    container_name: uptime-kuma
    restart: unless-stopped
    ports:
      - "3001:3001"
    volumes:
      - uptime-kuma:/app/data
volumes:
  uptime-kuma:
`

const traefikSLS = `# Managed by argus — Traefik container.
# Pillars:
#   argus_traefik_ssl_cert_file  path to a CA bundle inside the container
#                                (e.g. /etc/traefik/certs/ca-bundle.crt) set as
#                                SSL_CERT_FILE so Traefik trusts a private CA
#                                when its ACME client calls the CA API.
#                                The traefik:v3 image is scratch-based: Go
#                                reads SSL_CERT_FILE *instead of* the system
#                                bundle, so the bundle must include both
#                                system roots and the private CA root.
include:
  - argus.docker

/opt/argus/traefik:
  file.directory:
    - makedirs: True

/etc/traefik:
  file.directory:
    - makedirs: True

# replace: False keeps an ACME-enabled config written by argus service wiring.
/etc/traefik/traefik.yml:
  file.managed:
    - source: salt://argus/traefik/traefik.yml
    - makedirs: True
    - replace: False

argus-traefik-compose:
  file.managed:
    - name: /opt/argus/traefik/compose.yaml
    - makedirs: True
    - contents: |
        services:
          traefik:
            image: traefik:v3
            container_name: traefik
            restart: unless-stopped
            command:
              - --configFile=/etc/traefik/traefik.yml
            ports:
              - "80:80"
              - "443:443"
{%- set ssl_cert_file = pillar.get('argus_traefik_ssl_cert_file', '') %}
{%- if ssl_cert_file %}
            environment:
              - SSL_CERT_FILE={{ ssl_cert_file }}
{%- endif %}
            volumes:
              - /var/run/docker.sock:/var/run/docker.sock:ro
              - /etc/traefik:/etc/traefik

argus-traefik-up:
  cmd.run:
    - name: docker compose up -d
    - cwd: /opt/argus/traefik
    - unless: docker compose ps --services --filter status=running | grep -qx traefik
    - require:
      - file: argus-traefik-compose
      - file: /etc/traefik/traefik.yml
      - pkg: argus-docker-packages
      - service: argus-docker-service

# Recreate the container when the compose definition changes (for example when
# upgrading to the configFile + /etc/traefik mount layout, or when the
# SSL_CERT_FILE pillar changes).
argus-traefik-reload:
  cmd.wait:
    - name: docker compose up -d
    - cwd: /opt/argus/traefik
    - watch:
      - file: argus-traefik-compose
`

const traefikStaticConfig = `# Managed by argus — Traefik static configuration.
# Service wiring replaces this file when step-ca ACME is configured.
entryPoints:
  web:
    address: ":80"
  websecure:
    address: ":443"
providers:
  file:
    directory: /etc/traefik/dynamic
    watch: true
`

const cloudflaredSLS = `# Managed by argus — Cloudflare Tunnel connector.
# Requires /etc/cloudflared/credentials.json (from the Cloudflare dashboard)
# and /etc/cloudflared/config.yml (written by argus service wiring).
include:
  - argus.docker

/etc/cloudflared:
  file.directory:
    - makedirs: True

argus-cloudflared-compose:
  file.managed:
    - name: /opt/argus/cloudflared/compose.yaml
    - source: salt://argus/cloudflared/compose.yaml
    - makedirs: True

argus-cloudflared-up:
  cmd.run:
    - name: docker compose -f /opt/argus/cloudflared/compose.yaml up -d
    - require:
      - file: argus-cloudflared-compose
`

const cloudflaredCompose = `services:
  cloudflared:
    image: cloudflare/cloudflared:latest
    container_name: cloudflared
    restart: unless-stopped
    command: tunnel --no-autoupdate --config /etc/cloudflared/config.yml run
    volumes:
      - /etc/cloudflared:/etc/cloudflared:ro
`

const autheliaSLS = `# Managed by argus — Authelia SSO portal + redis.
# Secrets are generated once on the node into /etc/authelia/secrets.env.
# A default admin user is created on first deploy with a random password
# printed to /etc/authelia/ADMIN_PASSWORD (read it with: cat /etc/authelia/ADMIN_PASSWORD).
# Pillars:
#   argus_sso_domain   session cookie domain (default: localhost)
#   argus_sso_portal   public portal URL (default: https://auth.<argus_sso_domain>)
include:
  - argus.docker

/etc/authelia:
  file.directory:
    - makedirs: True

argus-authelia-secrets:
  cmd.run:
    - name: |
        if [ ! -f /etc/authelia/secrets.env ]; then
          echo "AUTHELIA_IDENTITY_VALIDATION_RESET_PASSWORD_JWT_SECRET=$(openssl rand -hex 32)" > /etc/authelia/secrets.env
          echo "AUTHELIA_SESSION_SECRET=$(openssl rand -hex 32)" >> /etc/authelia/secrets.env
          echo "AUTHELIA_STORAGE_ENCRYPTION_KEY=$(openssl rand -hex 32)" >> /etc/authelia/secrets.env
          chmod 600 /etc/authelia/secrets.env
        fi
    - unless: test -f /etc/authelia/secrets.env

# Generate a default admin user on first deploy. The random password is
# stored at /etc/authelia/ADMIN_PASSWORD (mode 600) for the operator to
# retrieve and then change after first login.
argus-authelia-admin:
  cmd.run:
    - name: |
        if [ ! -f /etc/authelia/users_database.yml ]; then
          ADMIN_PASSWORD=$(openssl rand -base64 18 | tr -d '/+=' | head -c 16)
          echo "$ADMIN_PASSWORD" > /etc/authelia/ADMIN_PASSWORD
          chmod 600 /etc/authelia/ADMIN_PASSWORD
          HASH=$(docker run --rm authelia/authelia:4.39.28 authelia crypto hash generate argon2 --password "$ADMIN_PASSWORD" 2>/dev/null | grep '^Digest:' | cut -d' ' -f2)
          cat > /etc/authelia/users_database.yml <<YAML
        # Managed by argus — Authelia file-based user database.
        # Default admin password is in /etc/authelia/ADMIN_PASSWORD (change after first login).
        # To add users: docker exec authelia authelia crypto hash generate argon2
        users:
          admin:
            displayname: Argus Admin
            email: admin@{{ pillar.get('argus_sso_domain', 'localhost') }}
            password: "$HASH"
            groups:
              - admins
              - dev
        YAML
          chmod 600 /etc/authelia/users_database.yml
        fi
    - unless: test -f /etc/authelia/users_database.yml
    - require:
      - cmd: argus-authelia-secrets

argus-authelia-config:
  file.managed:
    - name: /etc/authelia/configuration.yml
    - source: salt://argus/authelia/configuration.yml
    - makedirs: True
    - replace: False

# The redis server runs as the image's redis user; a root-owned bind-mounted
# /data makes RDB snapshots fail (MISCONF stop-writes-on-bgsave-error) and
# Authelia's session backend then refuses to start. Resolve the ids from the
# image itself so a redis:alpine tag bump cannot silently break this again.
argus-authelia-redis-perms:
  cmd.run:
    - name: |
        set -e
        mkdir -p /etc/authelia/redis
        ids=$(docker run --rm --entrypoint id redis:alpine redis 2>/dev/null || true)
        uid=$(echo "$ids" | sed -n 's/.*uid=\([0-9][0-9]*\).*/\1/p')
        gid=$(echo "$ids" | sed -n 's/.*gid=\([0-9][0-9]*\).*/\1/p')
        chown -R "${uid:-999}:${gid:-1000}" /etc/authelia/redis
    - require:
      - file: /etc/authelia

argus-authelia-compose:
  file.managed:
    - name: /opt/argus/authelia/compose.yaml
    - source: salt://argus/authelia/compose.yaml
    - makedirs: True

argus-authelia-up:
  cmd.run:
    - name: docker compose -f /opt/argus/authelia/compose.yaml up -d
    - require:
      - file: argus-authelia-compose
      - cmd: argus-authelia-secrets
      - cmd: argus-authelia-admin
      - cmd: argus-authelia-redis-perms
`

const autheliaCompose = `services:
  redis:
    image: redis:alpine
    container_name: authelia-redis
    restart: unless-stopped
    volumes:
      - /etc/authelia/redis:/data

  authelia:
    image: authelia/authelia:4.39.28
    container_name: authelia
    restart: unless-stopped
    env_file:
      - /etc/authelia/secrets.env
    volumes:
      - /etc/authelia:/config
    ports:
      - "9091:9091"
    depends_on:
      - redis
`

// Authelia 4.38+ configuration. Secrets come from environment variables
// (see /etc/authelia/secrets.env) using the modern env var names:
//
//	AUTHELIA_IDENTITY_VALIDATION_RESET_PASSWORD_JWT_SECRET
//	AUTHELIA_SESSION_SECRET
//	AUTHELIA_STORAGE_ENCRYPTION_KEY
//
// The session domain and portal URL are set via Jinja pillars below.
const autheliaConfig = `# Managed by argus — Authelia configuration.
# Secrets come from environment variables (see /etc/authelia/secrets.env).
theme: auto
server:
  address: "tcp://0.0.0.0:9091/"
log:
  level: info
session:
  name: authelia_session
  same_site: lax
  expiration: 1h
  inactivity: 5m
  remember_me: 1M
  cookies:
    - domain: {{ pillar.get('argus_sso_domain', 'localhost') }}
      authelia_url: {{ pillar.get('argus_sso_portal', 'https://auth.' + pillar.get('argus_sso_domain', 'localhost')) }}
  redis:
    host: redis
    port: 6379
storage:
  local:
    path: /config/db.sqlite3
authentication_backend:
  file:
    path: /config/users_database.yml
access_control:
  default_policy: one_factor
notifier:
  filesystem:
    filename: /config/notification.txt
`

const stepcaSLS = `# Managed by argus — step-ca private CA with ACME provisioner.
# The smallstep/step-ca entrypoint self-initializes the CA on first start
# (empty /home/step volume) using the DOCKER_STEPCA_INIT_* environment.
# Pillars:
#   argus_ca_name       CA name (default "Argus Homelab CA")
#   argus_ca_dns_names  SANs for the CA certificate (default "localhost");
#                       include every name/IP clients use to reach the CA
#   argus_ca_dns        container DNS resolver (optional); set this to your
#                       internal DNS server when local zones (used by ACME
#                       HTTP-01 challenges) do not resolve publicly
#   argus_ca_extra_hosts list of "fqdn=ip" entries added to the container's
#                       /etc/hosts — use this when ACME validation targets
#                       (your service FQDNs) cannot resolve via DNS at all
include:
  - argus.docker

# The smallstep/step-ca image runs as the unprivileged "step" user (UID 1000),
# so the state directory and secrets must be owned by it.
/etc/stepca:
  file.directory:
    - user: 1000
    - group: 1000
    - mode: 750

/etc/stepca/secrets:
  file.directory:
    - user: 1000
    - group: 1000
    - mode: 700

argus-stepca-password:
  cmd.run:
    - name: openssl rand -hex 32 > /etc/stepca/secrets/password && chmod 600 /etc/stepca/secrets/password && chown 1000:1000 /etc/stepca/secrets/password
    - unless: test -f /etc/stepca/secrets/password

argus-stepca-compose:
  file.managed:
    - name: /opt/argus/stepca/compose.yaml
    - makedirs: True
    - contents: |
        services:
          step-ca:
            # Pinned: step-ca 0.31.x breaks ACME with Traefik's client
            # (smallstep/certificates#2917: TLS bad record MAC on challenge
            # POSTs); 0.30.2 works.
            image: smallstep/step-ca:0.30.2
            container_name: step-ca
            restart: unless-stopped
            environment:
              - DOCKER_STEPCA_INIT_NAME={{ pillar.get('argus_ca_name', 'Argus Homelab CA') }}
              - DOCKER_STEPCA_INIT_DNS_NAMES={{ pillar.get('argus_ca_dns_names', 'localhost') }}
              - DOCKER_STEPCA_INIT_PASSWORD_FILE=/home/step/secrets/password
              - DOCKER_STEPCA_INIT_ACME=true
{% if pillar.get('argus_ca_dns', '') %}            dns: {{ pillar.get('argus_ca_dns') }}
{% endif %}{% if pillar.get('argus_ca_extra_hosts', []) %}            extra_hosts:
{% for h in pillar.get('argus_ca_extra_hosts', []) %}              - "{{ h }}"
{% endfor %}{% endif %}            volumes:
              - /etc/stepca:/home/step
            ports:
              - "9000:9000"

argus-stepca-up:
  cmd.run:
    - name: docker compose -f /opt/argus/stepca/compose.yaml up -d
    - require:
      - file: argus-stepca-compose
      - cmd: argus-stepca-password
`
