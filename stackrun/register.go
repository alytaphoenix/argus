package stackrun

import (
	"strings"

	"github.com/alytaphoenix/argus/db"
	"github.com/alytaphoenix/argus/stack"
)

// RegisterServices makes installed stack endpoints visible in the local
// service registry, so they appear under Services with health checks and can
// be wired for DNS/Traefik. Registration uses <target>.<domain> when a domain
// is configured. Existing rows with the same host and port are left alone, so
// re-applying a stack never duplicates entries.
func RegisterServices(database *db.DB, def *stack.Definition, domain string) {
	if database == nil || def == nil {
		return
	}
	existing, _ := database.Services()
	host := def.Target
	if domain != "" {
		host = def.Target + "." + domain
	}
	for _, svc := range def.Services {
		if svc.Port == 0 {
			continue
		}
		duplicate := false
		for _, row := range existing {
			if row.Port == svc.Port && strings.EqualFold(row.Host, host) {
				duplicate = true
				break
			}
		}
		if duplicate {
			continue
		}
		_, _ = database.SaveService(db.Service{
			Name: svc.Name, Node: def.Node, Host: host, Port: svc.Port,
			Scheme: "http", Notes: "stack " + def.Name, Enabled: true,
		})
	}
}
