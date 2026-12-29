package wiring

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
)

const (
	// DefaultTunnelConfigPath is where argus writes cloudflared's ingress config.
	DefaultTunnelConfigPath = "/etc/cloudflared/config.yml"
	// DefaultTunnelCredentialsFile is where the Cloudflare-issued credentials live.
	DefaultTunnelCredentialsFile = "/etc/cloudflared/credentials.json"
	// TunnelContainerName is the container the cloudflared formula creates.
	TunnelContainerName = "cloudflared"
)

// TunnelOptions describes the Cloudflare Tunnel used to expose services publicly.
type TunnelOptions struct {
	Node            string // minion running cloudflared; defaults to MasterMinion
	TunnelID        string
	CredentialsFile string
	ConfigPath      string
	Domain          string // public zone for tunnel hostnames
}

// TunnelFromConfig builds tunnel options from the loaded configuration.
func TunnelFromConfig(cfg *config.Config, masterMinion, globalDomain string) TunnelOptions {
	if cfg == nil {
		return TunnelOptions{}
	}
	t := cfg.Tunnel
	node := strings.TrimSpace(t.Node)
	if node == "" {
		node = masterMinion
	}
	domain := strings.TrimSpace(t.Domain)
	if domain == "" {
		domain = globalDomain
	}
	return TunnelOptions{
		Node:            node,
		TunnelID:        strings.TrimSpace(t.TunnelID),
		CredentialsFile: strings.TrimSpace(t.CredentialsFile),
		ConfigPath:      strings.TrimSpace(t.ConfigPath),
		Domain:          domain,
	}
}

// withDefaults fills unset paths and the node.
func (o TunnelOptions) withDefaults(masterMinion string) TunnelOptions {
	if o.Node == "" {
		o.Node = masterMinion
	}
	if o.ConfigPath == "" {
		o.ConfigPath = DefaultTunnelConfigPath
	}
	if o.CredentialsFile == "" {
		o.CredentialsFile = DefaultTunnelCredentialsFile
	}
	return o
}

// Enabled reports whether a tunnel is configured.
func (o TunnelOptions) Enabled() bool { return strings.TrimSpace(o.TunnelID) != "" }

// PublicHostname returns the public hostname for a service slug:
// <slug>.<domain> when a domain is set, else <slug>.<tunnel-id>.cfargotunnel.com.
func (o TunnelOptions) PublicHostname(slug string) string {
	if o.Domain != "" {
		return slug + "." + o.Domain
	}
	return slug + "." + o.TunnelID + ".cfargotunnel.com"
}

// TunnelConfigYAML renders cloudflared's config.yml: one ingress rule per
// enabled service flagged for tunnel exposure, plus a 404 catch-all.
func TunnelConfigYAML(services []db.Service, o TunnelOptions) string {
	var b strings.Builder
	b.WriteString("# Managed by argus — Cloudflare Tunnel ingress rules.\n")
	b.WriteString("# Toggle exposure with `t` on the Services screen, then press `W`.\n")
	fmt.Fprintf(&b, "tunnel: %s\n", o.TunnelID)
	fmt.Fprintf(&b, "credentials-file: %s\n", o.CredentialsFile)
	b.WriteString("ingress:\n")

	tunneled := make([]db.Service, 0, len(services))
	for _, s := range services {
		if s.Enabled && s.Tunnel {
			tunneled = append(tunneled, s)
		}
	}
	sort.Slice(tunneled, func(i, j int) bool { return tunneled[i].Name < tunneled[j].Name })
	for _, s := range tunneled {
		scheme := s.Scheme
		if scheme != "http" && scheme != "https" {
			scheme = "http"
		}
		fmt.Fprintf(&b, "  - hostname: %s\n", o.PublicHostname(Slug(s.Name)))
		fmt.Fprintf(&b, "    service: %s://%s:%d\n", scheme, s.Host, s.Port)
	}
	b.WriteString("  - service: http_status:404\n")
	return b.String()
}

// ApplyTunnel writes the cloudflared ingress config to the tunnel node and
// restarts the connector so the rules take effect. It is a no-op when no
// tunnel is configured or no service is flagged for exposure.
func ApplyTunnel(ctx context.Context, salt *api.SaltClient, services []db.Service, o TunnelOptions, masterMinion string) error {
	if salt == nil {
		return fmt.Errorf("salt client is not configured")
	}
	o = o.withDefaults(masterMinion)
	if !o.Enabled() {
		return nil
	}
	if o.Node == "" {
		return fmt.Errorf("set [tunnel] node (or [salt] master_minion) to enable tunneling")
	}

	any := false
	for _, s := range services {
		if s.Enabled && s.Tunnel {
			any = true
			break
		}
	}
	if !any {
		return nil
	}

	cfgPath := o.ConfigPath
	if !path.IsAbs(cfgPath) {
		return fmt.Errorf("tunnel config_path must be absolute, got %q", cfgPath)
	}
	if err := salt.WriteFileMode(ctx, o.Node, cfgPath, TunnelConfigYAML(services, o), 0o600); err != nil {
		return fmt.Errorf("write tunnel config: %w", err)
	}
	// The cloudflared distroless image runs as UID 65532 (nonroot), not root.
	// Salt writes files as root, so fix ownership to match the container user
	// or cloudflared will fail with "permission denied" on the next restart.
	// The config directory is the parent of cfgPath; chown the whole directory
	// so the credentials file is covered too.
	cfgDir := path.Dir(cfgPath)
	if _, err := salt.RunCmd(ctx, o.Node, "chown -R 65532:65532 "+cfgDir+" 2>/dev/null || true"); err != nil {
		// Non-fatal: the file may already be correctly owned (e.g. on a
		// token-mode tunnel that was manually switched to config-mode).
		_ = err
	}
	if _, err := salt.RunCmd(ctx, o.Node, "docker restart "+TunnelContainerName); err != nil {
		return fmt.Errorf("restart cloudflared: %w", err)
	}
	return nil
}

// TunnelStatus probes the tunnel node for a running cloudflared container.
// Used by the preflight; returns a human-readable detail string.
func TunnelStatus(ctx context.Context, salt *api.SaltClient, o TunnelOptions, masterMinion string) (ok bool, detail string) {
	o = o.withDefaults(masterMinion)
	if !o.Enabled() {
		return true, "not configured"
	}
	if salt == nil {
		return false, "salt client is not configured"
	}
	if o.Node == "" {
		return false, "no tunnel node set"
	}
	out, err := salt.RunCmd(ctx, o.Node,
		"docker ps --format '{{.Names}}' | grep -qx "+TunnelContainerName+" && echo running || echo missing")
	if err != nil {
		return false, fmt.Sprintf("cannot reach node %s: %v", o.Node, err)
	}
	if strings.Contains(out, "running") {
		return true, "cloudflared running on " + o.Node
	}
	return false, "cloudflared container not running on " + o.Node + " (apply the cloudflared formula)"
}
