package stack

import "sort"

// App is one entry in the built-in application catalog. The catalog powers
// the TUI "new service" wizard: picking an entry pre-fills a stack definition
// with a known-good image, port, and health probe, which the user can then
// change before anything is written or applied.
type App struct {
	ID           string            // catalog id and default stack/service name
	Name         string            // human-readable name
	Description  string            // one-line summary shown in the picker
	Image        string            // container image
	Port         int               // published port; 0 = none
	HealthPath   string            // HTTP probe path; "" = no probe
	ConfigTarget string            // container config path; "" = /config
	Env          map[string]string // extra container environment
	Volumes      []Volume          // extra bind mounts (e.g. docker.sock)
	Notes        string            // caveats shown on the review step
}

// catalog is the built-in application list. Images favour the LinuxServer
// .io builds because they honour the PUID/PGID/TZ environment the stack
// renderer already sets on every service.
var catalog = []App{
	{
		ID: "sonarr", Name: "Sonarr",
		Description: "TV series management and download automation",
		Image:       "lscr.io/linuxserver/sonarr:latest", Port: 8989, HealthPath: "/ping",
	},
	{
		ID: "radarr", Name: "Radarr",
		Description: "Movie management and download automation",
		Image:       "lscr.io/linuxserver/radarr:latest", Port: 7878, HealthPath: "/ping",
	},
	{
		ID: "lidarr", Name: "Lidarr",
		Description: "Music management and download automation",
		Image:       "lscr.io/linuxserver/lidarr:latest", Port: 8686, HealthPath: "/ping",
	},
	{
		ID: "prowlarr", Name: "Prowlarr",
		Description: "Indexer manager and proxy for the *arr apps",
		Image:       "lscr.io/linuxserver/prowlarr:latest", Port: 9696, HealthPath: "/ping",
	},
	{
		ID: "bazarr", Name: "Bazarr",
		Description: "Subtitle management for Sonarr and Radarr",
		Image:       "lscr.io/linuxserver/bazarr:latest", Port: 6767, HealthPath: "/",
		Notes: "Enable the Sonarr/Radarr toggles in Settings → Library after first boot; they are off by default.",
	},
	{
		ID: "whisparr", Name: "Whisparr",
		Description: "Adult movie management (hotio image; no official upstream)",
		Image:       "ghcr.io/hotio/whisparr:v3", Port: 6969, HealthPath: "/ping",
	},
	{
		ID: "qbittorrent", Name: "qBittorrent",
		Description: "Headless BitTorrent client with a WebUI",
		Image:       "lscr.io/linuxserver/qbittorrent:latest", Port: 8080, HealthPath: "/",
		Notes: "Set a real WebUI password after first boot; the temporary admin password is printed on every container start.",
	},
	{
		ID: "plex", Name: "Plex",
		Description: "Media server",
		Image:       "lscr.io/linuxserver/plex:latest", Port: 32400, HealthPath: "/identity",
		Notes: "Claim the server at plex.tv/claim within a few minutes of first boot.",
	},
	{
		ID: "jellyfin", Name: "Jellyfin",
		Description: "Media server (open source)",
		Image:       "lscr.io/linuxserver/jellyfin:latest", Port: 8096, HealthPath: "/health",
	},
	{
		ID: "nextcloud", Name: "Nextcloud",
		Description: "Files, calendar, and office suite",
		Image:       "lscr.io/linuxserver/nextcloud:latest", Port: 443, HealthPath: "/status.php",
		Notes: "The LinuxServer image serves HTTPS on 443; put it behind Traefik or expose the port directly.",
	},
	{
		ID: "gitea", Name: "Gitea",
		Description: "Git service with issues and CI",
		Image:       "lscr.io/linuxserver/gitea:latest", Port: 3000, HealthPath: "/api/healthz",
	},
	{
		ID: "grafana", Name: "Grafana",
		Description: "Dashboards and alerting",
		Image:       "lscr.io/linuxserver/grafana:latest", Port: 3000, HealthPath: "/api/health",
	},
	{
		ID: "uptime-kuma", Name: "Uptime Kuma",
		Description: "Uptime and status monitoring",
		Image:       "louislam/uptime-kuma:latest", Port: 3001, HealthPath: "/",
		ConfigTarget: "/app/data",
	},
	{
		ID: "vaultwarden", Name: "Vaultwarden",
		Description: "Bitwarden-compatible password server",
		Image:       "vaultwarden/server:latest", Port: 8080, HealthPath: "/alive",
		ConfigTarget: "/data",
		Env:          map[string]string{"ROCKET_PORT": "8080"},
		Notes:        "Set ADMIN_TOKEN (or an equivalent keychain: reference) before exposing the admin panel.",
	},
	{
		ID: "portainer", Name: "Portainer",
		Description: "Docker management WebUI",
		Image:       "portainer/portainer-ce:latest", Port: 9443, HealthPath: "/api/status",
		ConfigTarget: "/data",
		Volumes:      []Volume{{Host: "/var/run/docker.sock", Container: "/var/run/docker.sock"}},
		Notes:        "Mounts the host Docker socket, so anyone who reaches the WebUI controls the host's containers.",
	},
	{
		ID: "homepage", Name: "Homepage",
		Description: "Service dashboard and homepage",
		Image:       "ghcr.io/gethomepage/homepage:latest", Port: 3000, HealthPath: "/",
		ConfigTarget: "/app/config",
		Notes:        "Edit config/*.yaml under the stack's install root to add your services.",
	},
}

// Catalog returns the built-in application list, sorted by name.
func Catalog() []App {
	out := append([]App(nil), catalog...)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// LookupApp returns the catalog entry with the given id.
func LookupApp(id string) (App, bool) {
	for _, a := range catalog {
		if a.ID == id {
			return a, true
		}
	}
	return App{}, false
}
