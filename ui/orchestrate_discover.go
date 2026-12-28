package ui

import (
	"fmt"
	"strings"

	"github.com/alytaphoenix/argus/config"
)

// ── Discovery & matching ─────────────────────────────────────────────────────
// Pure hostname-matching and service-registry logic for the Orchestrate
// screen's Bootstrap tab. Kept separate from commands and rendering so it
// stays unit-testable (see orchestrate_discover_test.go).

func (s bootstrapSvcSpec) deriveURL(target, domain string) string {
	if s.port == 0 || s.protocol == "" {
		return ""
	}
	host := target
	if domain != "" {
		host = target + "." + domain
	}
	return fmt.Sprintf("%s://%s:%d", s.protocol, host, s.port)
}

// bootstrapSpecs maps service IDs to their URL conventions. It is a function
// returning a fresh map rather than a package-level var, so no caller can
// mutate shared registry state.
func bootstrapSpecs() map[string]bootstrapSvcSpec {
	return map[string]bootstrapSvcSpec{
		"salt_master": {
			protocol:    "https",
			port:        8000,
			patchConfig: func(cfg *config.Config, url string) { cfg.Salt.URL = url },
		},
		"dns": {
			protocol:    "http",
			port:        5380,
			deps:        []string{"salt_master"},
			patchConfig: func(cfg *config.Config, url string) { cfg.Technitium.URL = url },
		},
		"certs": {
			protocol:    "https",
			port:        8443,
			deps:        []string{"dns"},
			patchConfig: func(cfg *config.Config, url string) { cfg.StepCA.URL = url },
		},
		"truenas": {
			protocol:    "https",
			port:        443,
			deps:        []string{"salt_master"},
			patchConfig: func(cfg *config.Config, url string) { cfg.TrueNAS.URL = url },
		},
		"plex": {
			protocol:    "http",
			port:        32400,
			deps:        []string{"truenas"},
			patchConfig: func(cfg *config.Config, url string) { cfg.Plex.URL = url },
		},
		"hermes": {
			protocol:    "http",
			port:        7583,
			deps:        []string{"salt_master"},
			patchConfig: func(cfg *config.Config, url string) { cfg.Hermes.URL = url },
		},
	}
}

// bootstrapServiceKeywordOrder maps hostname substrings (checked against a
// canonicalized, alphanumeric-only guest name) to the bootstrap service they
// likely belong to. Keywords are long enough to avoid false positives (e.g.
// "certs"/"stepca", not a bare "ca" that would match "cache-01"). Checked in
// slice order (a plain map would iterate in randomized order in Go, making a
// hostname that matches two services' keywords classify nondeterministically
// across calls) — order follows defaultBootstrapServices()'s catalog order.
var bootstrapServiceKeywordOrder = []struct {
	svcID    string
	keywords []string
}{
	{"dns", []string{"dns", "technitium"}},
	{"certs", []string{"stepca", "certs"}},
	{"truenas", []string{"truenas"}},
	{"plex", []string{"plex"}},
	{"servarr", []string{"sonarr", "radarr", "lidarr", "readarr", "whisparr", "prowlarr", "bazarr", "overseerr", "tautulli", "servarr"}},
	{"hermes", []string{"hermes"}},
	{"signal", []string{"signal"}},
}

// canonicalizeHostname lowercases and strips everything but letters/digits,
// so "step-ca-01" and "stepCA01" both compare as "stepca01".
func canonicalizeHostname(s string) string {
	s = strings.ToLower(s)
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// matchBootstrapService returns the bootstrap service ID a guest name likely
// belongs to, or "" if none of the known keywords match.
func matchBootstrapService(guestName string) string {
	canon := canonicalizeHostname(guestName)
	if canon == "" {
		return ""
	}
	for _, entry := range bootstrapServiceKeywordOrder {
		for _, kw := range entry.keywords {
			if strings.Contains(canon, kw) {
				return entry.svcID
			}
		}
	}
	return ""
}

// matchAcceptedMinion fold-matches name against the currently accepted Salt
// minions and returns the exact accepted minion ID (correct case) if found,
// or "" otherwise. Salt's default glob targeting is case-sensitive, so
// callers that need to actually target a minion must use the returned ID,
// not the input name.
func (m OrchestrateModel) matchAcceptedMinion(name string) string {
	for _, accepted := range m.knownMinions() {
		if strings.EqualFold(accepted, name) {
			return accepted
		}
	}
	return ""
}

// discoveredGuestForService looks for a discovered, argus-unmanaged guest
// whose name suggests it already provides the given bootstrap service. It
// prefers a guest that's already an accepted Salt minion (returning its
// exact-case minion ID) over one that isn't, falling back to the first
// name-only match if no minion candidate exists.
func (m OrchestrateModel) discoveredGuestForService(svcID string) (dg discoveredGuest, minionID string, found bool) {
	var fallback discoveredGuest
	haveFallback := false
	for _, g := range m.clusterGuests {
		if g.ArgusManaged || matchBootstrapService(g.Guest.Name) != svcID {
			continue
		}
		if id := m.matchAcceptedMinion(g.Guest.Name); id != "" {
			return g, id, true
		}
		if !haveFallback {
			fallback, haveFallback = g, true
		}
	}
	if haveFallback {
		return fallback, "", true
	}
	return discoveredGuest{}, "", false
}
