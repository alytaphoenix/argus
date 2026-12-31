package stack

import (
	"fmt"
	"strings"
)

// Spec describes a new service the way the TUI wizard (or any other caller)
// collects it: an optional catalog app, or a generic image/port pair, plus
// where it should run. Generate turns a Spec into a validated Definition
// with opinionated defaults, ready to encode, write, and apply.
type Spec struct {
	AppID       string            // catalog id; empty means a generic container
	Name        string            // stack name; defaults to the catalog id
	Image       string            // generic only: container image
	Port        int               // generic only: published port
	HealthPath  string            // generic only: HTTP probe path
	Description string            // optional override for the stack description
	Target      string            // Salt minion ID that runs the stack
	Node        string            // Proxmox node, informational
	VMID        int               // Proxmox VMID, informational
	InstallRoot string            // defaults to /opt/argus/<name>
	MediaRoot   string            // optional host path mounted at /data
	PUID        int               // defaults to 1000
	PGID        int               // defaults to 1000
	Timezone    string            // defaults to Etc/UTC
	Env         map[string]string // extra service env, merged over the catalog entry
	Provision   *Provision        // when set, apply creates the target VM first
}

// Generate builds a stack definition from a Spec. Catalog entries supply the
// image, port, health probe, and any extra env or volumes; a generic Spec
// supplies them directly. The result is normalized and validated, so a nil
// error means the definition is ready to render and apply.
func Generate(spec Spec) (Definition, error) {
	var def Definition

	service := Service{}
	if spec.AppID != "" {
		app, ok := LookupApp(spec.AppID)
		if !ok {
			return Definition{}, fmt.Errorf("unknown catalog app %q", spec.AppID)
		}
		service.ID = app.ID
		service.Name = app.Name
		service.Description = app.Description
		service.Image = app.Image
		service.Port = app.Port
		service.HealthPath = app.HealthPath
		service.ConfigTarget = app.ConfigTarget
		service.Env = appendEnv(nil, app.Env)
		service.Volumes = append([]Volume(nil), app.Volumes...)
		if spec.Description == "" {
			spec.Description = app.Description
		}
	} else {
		if strings.TrimSpace(spec.Image) == "" {
			return Definition{}, fmt.Errorf("image is required for a generic service")
		}
		service.Image = strings.TrimSpace(spec.Image)
		service.Port = spec.Port
		service.HealthPath = strings.TrimSpace(spec.HealthPath)
	}

	name := strings.TrimSpace(spec.Name)
	if name == "" {
		name = service.ID
	}
	if name == "" {
		return Definition{}, fmt.Errorf("name is required")
	}
	if service.ID == "" {
		service.ID = slug(name)
	}
	if service.Name == "" {
		service.Name = name
	}

	def = Definition{
		Name:        name,
		Description: strings.TrimSpace(spec.Description),
		Target:      strings.TrimSpace(spec.Target),
		Node:        strings.TrimSpace(spec.Node),
		VMID:        spec.VMID,
		InstallRoot: strings.TrimSpace(spec.InstallRoot),
		MediaRoot:   strings.TrimSpace(spec.MediaRoot),
		PUID:        spec.PUID,
		PGID:        spec.PGID,
		Timezone:    strings.TrimSpace(spec.Timezone),
		Services:    []Service{service},
		Provision:   spec.Provision,
	}
	if len(spec.Env) > 0 {
		def.Services[0].Env = appendEnv(def.Services[0].Env, spec.Env)
	}

	def = def.Normalized()
	if err := def.Validate(); err != nil {
		return Definition{}, err
	}
	return def, nil
}

func appendEnv(dst, src map[string]string) map[string]string {
	if len(src) == 0 {
		return dst
	}
	if dst == nil {
		dst = map[string]string{}
	}
	for key, value := range src {
		dst[key] = value
	}
	return dst
}
