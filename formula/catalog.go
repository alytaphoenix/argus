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
			Docs: "Runs technitium/dns-server with DNS on :53 and the admin UI on :5380. Configure zones before switching clients to it.",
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
				"init.sls":     traefikSLS,
				"compose.yaml": traefikCompose,
				"traefik.yml":  traefikStaticConfig,
			},
			Docs: "Runs traefik:v3 with :80/:443. The docker socket is mounted read-only; this is still a privileged interface.",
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
				"init.sls":           autheliaSLS,
				"compose.yaml":       autheliaCompose,
				"configuration.yml":  autheliaConfig,
				"users_database.yml": autheliaUsers,
			},
			Docs: "Runs authelia + redis with auto-generated secrets in /etc/authelia/secrets.env. " +
				"After installing: set AUTHELIA_SESSION_DOMAIN in that file to your cookie domain, add users to " +
				"/etc/authelia/users_database.yml (hash passwords with `docker exec authelia authelia crypto hash generate argon2`), " +
				"then set [sso] url/portal in argus and flag services with `s` on the Services screen. Press `W` to wire forward-auth.",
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
    - source: salt://argus/traefik/compose.yaml
    - makedirs: True

argus-traefik-up:
  cmd.run:
    - name: docker-compose up -d
    - cwd: /opt/argus/traefik
    - unless: docker-compose ps --services --filter status=running | grep -qx traefik
    - require:
      - file: argus-traefik-compose
      - file: /etc/traefik/traefik.yml
      - pkg: argus-docker-packages
      - service: argus-docker-service

# Recreate the container when the compose definition changes (for example when
# upgrading to the configFile + /etc/traefik mount layout).
argus-traefik-reload:
  cmd.wait:
    - name: docker-compose up -d
    - cwd: /opt/argus/traefik
    - watch:
      - file: argus-traefik-compose
`

const traefikCompose = `services:
  traefik:
    image: traefik:v3
    container_name: traefik
    restart: unless-stopped
    command:
      - --configFile=/etc/traefik/traefik.yml
    ports:
      - "80:80"
      - "443:443"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
      - /etc/traefik:/etc/traefik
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
# Set AUTHELIA_SESSION_DOMAIN there to your cookie domain (e.g. example.com),
# and add users to /etc/authelia/users_database.yml.
include:
  - argus.docker

/etc/authelia:
  file.directory:
    - makedirs: True

argus-authelia-secrets:
  cmd.run:
    - name: |
        if [ ! -f /etc/authelia/secrets.env ]; then
          echo "AUTHELIA_JWT_SECRET=$(openssl rand -hex 32)" > /etc/authelia/secrets.env
          echo "AUTHELIA_SESSION_SECRET=$(openssl rand -hex 32)" >> /etc/authelia/secrets.env
          echo "AUTHELIA_STORAGE_ENCRYPTION_KEY=$(openssl rand -hex 32)" >> /etc/authelia/secrets.env
          echo "AUTHELIA_SESSION_DOMAIN={{ pillar.get('argus_sso_domain', 'localhost') }}" >> /etc/authelia/secrets.env
          chmod 600 /etc/authelia/secrets.env
        fi
    - unless: test -f /etc/authelia/secrets.env

argus-authelia-config:
  file.managed:
    - name: /etc/authelia/configuration.yml
    - source: salt://argus/authelia/configuration.yml
    - makedirs: True
    - replace: False

argus-authelia-users:
  file.managed:
    - name: /etc/authelia/users_database.yml
    - source: salt://argus/authelia/users_database.yml
    - makedirs: True
    - replace: False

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
`

const autheliaCompose = `services:
  redis:
    image: redis:alpine
    container_name: authelia-redis
    restart: unless-stopped
    volumes:
      - /etc/authelia/redis:/data

  authelia:
    image: authelia/authelia:latest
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

// Authelia reads secrets and the session domain from environment variables
// (AUTHELIA_JWT_SECRET, AUTHELIA_SESSION_SECRET, AUTHELIA_STORAGE_ENCRYPTION_KEY,
// AUTHELIA_SESSION_DOMAIN) provided by /etc/authelia/secrets.env.
const autheliaConfig = `# Managed by argus — Authelia configuration.
# Secrets come from environment variables (see /etc/authelia/secrets.env).
theme: auto
server:
  host: 0.0.0.0
  port: 9091
log:
  level: info
session:
  name: authelia_session
  same_site: lax
  expiration: 1h
  inactivity: 5m
  remember_me_duration: 1M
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
  # MVP default: any logged-in user may access SSO-flagged services.
  # Refine with rules per domain as needed.
  default_policy: one_factor
notifier:
  filesystem:
    filename: /config/notification.txt
`

const autheliaUsers = `# Managed by argus — Authelia file-based user database.
# Add users below; generate password hashes on the node with:
#   docker exec authelia authelia crypto hash generate argon2
# Example:
# users:
#   alice:
#     displayname: Alice
#     email: alice@example.com
#     password: "$argon2id$v=19$m=65536,t=3,p=4$..."
#     groups:
#       - admins
users: {}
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
