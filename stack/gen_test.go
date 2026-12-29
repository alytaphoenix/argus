package stack

import (
	"strings"
	"testing"
)

func TestCatalogEntriesAreValid(t *testing.T) {
	seen := map[string]bool{}
	for _, app := range Catalog() {
		if seen[app.ID] {
			t.Errorf("duplicate catalog id %q", app.ID)
		}
		seen[app.ID] = true
		if app.Image == "" || strings.ContainsAny(app.Image, " \t\r\n") {
			t.Errorf("%s: bad image %q", app.ID, app.Image)
		}
		if app.Port < 0 || app.Port > 65535 {
			t.Errorf("%s: port %d out of range", app.ID, app.Port)
		}
		if app.HealthPath != "" && !strings.HasPrefix(app.HealthPath, "/") {
			t.Errorf("%s: health path %q must start with /", app.ID, app.HealthPath)
		}
		// Every catalog entry must generate a definition that validates.
		if _, err := Generate(Spec{AppID: app.ID, Target: "minion1"}); err != nil {
			t.Errorf("%s: Generate: %v", app.ID, err)
		}
	}
}

func TestLookupApp(t *testing.T) {
	if _, ok := LookupApp("sonarr"); !ok {
		t.Fatal("sonarr should be in the catalog")
	}
	if _, ok := LookupApp("no-such-app"); ok {
		t.Fatal("unknown app should not resolve")
	}
}

func TestGenerateFromCatalog(t *testing.T) {
	def, err := Generate(Spec{AppID: "radarr", Target: "media01"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if def.Name != "radarr" {
		t.Errorf("name = %q, want radarr", def.Name)
	}
	if def.Target != "media01" {
		t.Errorf("target = %q, want media01", def.Target)
	}
	if def.InstallRoot != "/opt/argus/radarr" {
		t.Errorf("install root = %q", def.InstallRoot)
	}
	if len(def.Services) != 1 {
		t.Fatalf("services = %d, want 1", len(def.Services))
	}
	svc := def.Services[0]
	if svc.Image != "lscr.io/linuxserver/radarr:latest" {
		t.Errorf("image = %q", svc.Image)
	}
	if svc.Port != 7878 {
		t.Errorf("port = %d, want 7878", svc.Port)
	}
	if svc.ConfigPath != "/opt/argus/radarr/radarr/config" {
		t.Errorf("config path = %q", svc.ConfigPath)
	}
	if def.PUID != 1000 || def.PGID != 1000 {
		t.Errorf("puid/pgid = %d/%d, want 1000/1000", def.PUID, def.PGID)
	}
}

func TestGenerateCatalogEnvAndVolumes(t *testing.T) {
	def, err := Generate(Spec{AppID: "vaultwarden", Target: "minion1"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if def.Services[0].Env["ROCKET_PORT"] != "8080" {
		t.Errorf("env = %v, want ROCKET_PORT=8080", def.Services[0].Env)
	}
	if def.Services[0].ConfigTarget != "/data" {
		t.Errorf("config target = %q, want /data", def.Services[0].ConfigTarget)
	}

	def, err = Generate(Spec{AppID: "portainer", Target: "minion1"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if len(def.Services[0].Volumes) != 1 || def.Services[0].Volumes[0].Host != "/var/run/docker.sock" {
		t.Errorf("volumes = %+v, want docker.sock mount", def.Services[0].Volumes)
	}

	// The catalog entry itself must not be mutated by generation.
	app, _ := LookupApp("vaultwarden")
	if len(app.Env) != 1 {
		t.Errorf("catalog env mutated: %v", app.Env)
	}
}

func TestGenerateGeneric(t *testing.T) {
	def, err := Generate(Spec{
		Name: "myapp", Image: "example/myapp:1", Port: 8080,
		HealthPath: "/healthz", Target: "minion1",
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	svc := def.Services[0]
	if svc.ID != "myapp" || svc.Image != "example/myapp:1" || svc.Port != 8080 {
		t.Errorf("service = %+v", svc)
	}
	if svc.HealthPath != "/healthz" {
		t.Errorf("health path = %q", svc.HealthPath)
	}
}

func TestGenerateGenericRequiresImage(t *testing.T) {
	if _, err := Generate(Spec{Name: "myapp", Target: "minion1"}); err == nil {
		t.Fatal("generic spec without an image should fail")
	}
}

func TestGenerateUnknownApp(t *testing.T) {
	if _, err := Generate(Spec{AppID: "nope", Target: "minion1"}); err == nil {
		t.Fatal("unknown catalog app should fail")
	}
}

func TestGenerateOverrides(t *testing.T) {
	def, err := Generate(Spec{
		AppID: "sonarr", Name: "tv", Target: "minion1",
		InstallRoot: "/srv/tv", MediaRoot: "/mnt/media",
		PUID: 2000, PGID: 2000, Timezone: "Europe/Berlin",
		Env: map[string]string{"EXTRA": "1"},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if def.Name != "tv" || def.InstallRoot != "/srv/tv" || def.MediaRoot != "/mnt/media" {
		t.Errorf("definition = %+v", def)
	}
	if def.PUID != 2000 || def.Timezone != "Europe/Berlin" {
		t.Errorf("puid/timezone = %d/%q", def.PUID, def.Timezone)
	}
	svc := def.Services[0]
	if svc.Env["EXTRA"] != "1" {
		t.Errorf("extra env missing: %v", svc.Env)
	}
	if svc.ConfigPath != "/srv/tv/sonarr/config" {
		t.Errorf("config path = %q, want under the overridden install root", svc.ConfigPath)
	}
}

func TestGenerateCarriesProvision(t *testing.T) {
	def, err := Generate(Spec{
		AppID: "jellyfin", Target: "phoenix-jellyfin",
		Provision: &Provision{
			Node: "proxmox", Name: "phoenix-jellyfin", Storage: "local-lvm",
			CloudImage: "local:iso/noble-server-cloudimg-amd64.img",
			Cores:      2, MemoryMB: 4096, IPConfig: "ip=dhcp",
			SSHPublicKey: "ssh-ed25519 AAAA... argus",
		},
	})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	if def.Provision == nil || def.Provision.Node != "proxmox" {
		t.Fatalf("provision not carried through: %+v", def.Provision)
	}
	if def.Provision.MinionID != "phoenix-jellyfin" {
		t.Errorf("minion id = %q, want the target", def.Provision.MinionID)
	}
}

func TestGenerateRoundTripEncode(t *testing.T) {
	def, err := Generate(Spec{AppID: "gitea", Target: "minion1"})
	if err != nil {
		t.Fatalf("Generate: %v", err)
	}
	encoded, err := Encode(def)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	decoded, err := Decode(encoded)
	if err != nil {
		t.Fatalf("Decode of generated TOML: %v\n%s", err, encoded)
	}
	if decoded.Name != def.Name || decoded.Services[0].Port != def.Services[0].Port {
		t.Errorf("round trip mismatch: %+v vs %+v", decoded, def)
	}
}
