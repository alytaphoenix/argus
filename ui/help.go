package ui

import (
	"fmt"
	"strings"
)

//go:generate go run ../cmd/genkeybindings

// helpEntry is one "keys — description" row in the H help overlay.
type helpEntry struct {
	keys string
	desc string
}

// screenHelp is the single source of truth for the screen-specific bindings
// shown in the H help overlay. It is keyed by the ACTUAL screen (not its
// section root) so drill-down screens like Guests and Detail get their own
// help instead of their root's.
//
// When a screen's bindings change, update this table in the same edit — the
// overlay renders from here, so documented keys can never drift from this
// table. Destructive actions are marked "(confirms)" because they are gated
// behind the uniform y/Y confirmation (see confirm.go).
var screenHelp = map[screenID][]helpEntry{
	screenNodes: {
		{"enter", "open node → guests"},
		{"p", "cloud-init / salt profiles"},
		{"?", "credentials (Keys screen)"},
		{"R", "refresh nodes"},
	},
	screenGuests: {
		{"enter", "guest detail"},
		{"space", "select / deselect guest"},
		{"s / S / r", "start / stop / reboot cursor guest"},
		{"d", "destroy guest (confirms)"},
		{"t", "ssh to cursor guest"},
		{"c", "provision a new VM"},
		{"z", "right-size recommendations"},
		{"A / X / B", "bulk start / stop / reboot selected"},
		{"D", "clear selection"},
		{"R", "refresh"},
	},
	screenDetail: {
		{"s / S / r", "start / stop / reboot"},
		{"t", "ssh"},
		{"d", "delete snapshot (snapshots tab, confirms)"},
		{"L / l", "next detail tab"},
		{"R", "refresh"},
	},
	screenSalt: {
		{"enter", "minion detail"},
		{"a", "apply highstate (confirms)"},
		{"D", "distribute argus SSH pubkey to online minions (confirms)"},
		{"s", "guided salt setup / reconfigure"},
		{"K", "minion keys (accept / reject pending)"},
		{"R", "refresh"},
	},
	screenSaltDetail: {
		{"a", "apply highstate (confirms)"},
		{"A", "apply custom state (confirms)"},
		{"p", "pick saved salt profile (confirms)"},
		{"R", "refresh"},
	},
	screenOrchestrate: {
		{"←/→ or h/l", "Keys / Pending / Pillar / Bootstrap tabs"},
		{"a / r", "accept / reject pending key"},
		{"enter", "act on selected item"},
		{"x", "bootstrap: check all services"},
		{"P", "bootstrap: provision all missing"},
		{"s", "bootstrap: skip / apply pending VM"},
	},
	screenBootstrap: {
		{"x / r", "inspect platform + formula registry"},
		{"space", "select formula"},
		{"a / A", "apply selected / baseline (confirms)"},
		{"f", "filter installable formulas"},
	},
	screenNomad: {
		{"enter", "job detail"},
		{"S", "stop job (confirms)"},
		{"R", "refresh"},
	},
	screenNomadDetail: {
		{"S", "stop job (confirms)"},
		{"R", "refresh"},
	},
	screenProvision: {
		{"tab / ↓", "next field"},
		{"shift+tab / ↑", "previous field"},
		{"enter", "next field, or submit on the last field"},
		{"ctrl+s", "submit"},
		{"ctrl+l", "load cloud-init profile by name"},
		{"esc", "cancel"},
	},
	screenCredentials: {
		{"enter", "edit / paste credential"},
		{"d", "delete credential (confirms)"},
	},
	screenProfiles: {
		{"n", "new profile"},
		{"enter", "edit profile"},
		{"d", "delete profile (confirms)"},
		{"ctrl+s", "save"},
		{"←/→", "switch cloud-init / salt profiles"},
	},
	screenMetrics: {
		{"←/→ or h/l", "switch metrics tab"},
		{"c", "custom PromQL query"},
		{"f", "Loki log filter"},
		{"R", "refresh / run query"},
	},
	screenServices: {
		{"←/→ or h/l", "switch services tab"},
		{"a", "add service / DNS record"},
		{"n", "new service wizard (catalog or generic, VM or minion)"},
		{"d", "delete service / record (confirms)"},
		{"t", "toggle public Cloudflare Tunnel exposure (confirms)"},
		{"s", "toggle SSO login requirement (confirms)"},
		{"w", "push pillar + state to Salt master (confirms)"},
		{"W", "wire DNS + routes + certs for all services (preflight-gated, confirms)"},
		{"P", "base services preflight report"},
		{"ctrl+t", "pick service template"},
		{"p / D", "provision / discover host"},
		{"r", "run health checks"},
		{"IPAM tab: a / s / d / r", "add assignment / add subnet / delete (confirms) / rescan conflicts"},
	},
	screenServiceNew: {
		{"type / ↑/↓", "filter and navigate the app catalog"},
		{"enter", "select / next field / save & apply (review)"},
		{"s", "save the stack file only (review)"},
		{"e", "edit the stack file in $EDITOR (review)"},
		{"esc", "back one step / cancel"},
	},
	screenResize: {
		{"r / e / d", "apply recommended / custom / disk resize (confirms)"},
		{"A", "apply all recommendations (confirms)"},
		{"?", "ask Claude for an explanation"},
		{"R", "reload analyses"},
	},
	screenPXE: {
		{"←/→ or h/l", "switch PXE tab"},
		{"a", "add profile / group"},
		{"d", "delete profile / group (confirms)"},
		{"S", "sync all to Matchbox (confirms)"},
		{"enter", "clone template (templates tab)"},
		{"R", "reload"},
	},
	screenSecurity: {
		{"←/→ or h/l", "switch security tab"},
		{"d / u", "unban CrowdSec decision (confirms)"},
		{"r", "refresh / run scan (per tab)"},
		{"R", "reload all"},
		{"i / t", "custom scan target / toggle scan mode"},
		{"enter", "remediate finding (confirms)"},
		{"s", "set CVE scan target"},
	},
	screenSettings: {
		{"↑/↓", "navigate settings"},
		{"enter / e", "edit selected setting"},
		{"R", "reload"},
	},
	screenMaintenance: {
		{"←/→ or h/l", "runs / schedules / configure tabs"},
		{"r", "run selected schedule now (confirms)"},
		{"n", "new schedule"},
		{"d", "delete schedule (confirms)"},
		{"R", "refresh"},
	},
	screenPlex: {
		{"←/→ or h/l", "switch Plex tab"},
		{"r", "refresh"},
		{"R", "reload all"},
		{"A", "auto-configure libraries from TrueNAS (confirms)"},
	},
	screenRunbooks: {
		{"←/→ or h/l", "switch runbook tab"},
		{"n", "new runbook"},
		{"e", "edit runbook"},
		{"d", "delete runbook (confirms)"},
		{"r", "run runbook (confirms)"},
	},
	screenAlertRoutes: {
		{"n", "new alert route"},
		{"e", "edit route"},
		{"d", "delete route (confirms)"},
		{"t", "test webhook"},
	},
	screenLifecycle: {
		{"n", "new policy"},
		{"e", "edit policy"},
		{"d", "delete policy (confirms)"},
		{"r", "run policy now (confirms)"},
	},
}

// formatHelpEntries renders help entries with a padded key column, matching
// the overlay's visual style.
func formatHelpEntries(entries []helpEntry) []string {
	lines := make([]string, 0, len(entries))
	for _, e := range entries {
		lines = append(lines, fmt.Sprintf("%-18s%s", e.keys, e.desc))
	}
	return lines
}

// screenNames gives the display name of every screenID, in declaration
// order. Used by the KEYBINDINGS.md generator; keep in sync with the
// screenID const block in app.go.
var screenNames = []string{
	"Nodes (Proxmox)",    // screenNodes
	"Guests",             // screenGuests
	"Guest Detail",       // screenDetail
	"Salt Minions",       // screenSalt
	"Minion Detail",      // screenSaltDetail
	"Orchestrate",        // screenOrchestrate
	"Platform",           // screenBootstrap
	"Nomad Jobs",         // screenNomad
	"Job Detail",         // screenNomadDetail
	"Provision VM",       // screenProvision
	"Keys (Credentials)", // screenCredentials
	"Profiles",           // screenProfiles
	"Metrics",            // screenMetrics
	"Services",           // screenServices
	"Right-Sizing",       // screenResize
	"PXE",                // screenPXE
	"Security",           // screenSecurity
	"Settings",           // screenSettings
	"Maintenance",        // screenMaintenance
	"Plex",               // screenPlex
	"Runbooks",           // screenRunbooks
	"Alert Routes",       // screenAlertRoutes
	"Lifecycle",          // screenLifecycle
	"New Service",        // screenServiceNew
}

// globalHelp lists the app-level bindings shown in the H overlay and in
// the generated KEYBINDINGS.md. app.go helpLines renders from this table.
var globalHelp = []helpEntry{
	{"tab / shift+tab", "switch section (when no dialog is open)"},
	{"ctrl+p", "jump to any section (palette)"},
	{"b / esc", "back one level"},
	{"ctrl+c", "quit"},
}

// KeybindingsMarkdown renders docs/KEYBINDINGS.md from the same tables the
// H overlay uses, so the doc can never drift from the app. Regenerate with
// go generate ./ui (see cmd/genkeybindings).
func KeybindingsMarkdown() string {
	var b strings.Builder
	b.WriteString("# Keybindings\n\n")
	b.WriteString("Generated from `ui/help.go` — do not edit by hand. Regenerate with `go generate ./ui`.\n\n")
	b.WriteString("Global keys apply on every screen unless a dialog or text input captures the\n")
	b.WriteString("keyboard. Destructive actions are marked \"(confirms)\": they require an explicit\n")
	b.WriteString("`y`/`Y` — `enter` never confirms a destructive dialog.\n\n")

	writeTable := func(title string, entries []helpEntry) {
		b.WriteString("## " + title + "\n\n")
		b.WriteString("| Keys | Action |\n| --- | --- |\n")
		for _, e := range entries {
			b.WriteString("| `" + e.keys + "` | " + e.desc + " |\n")
		}
		b.WriteString("\n")
	}

	writeTable("Global", globalHelp)
	for id, name := range screenNames {
		entries, ok := screenHelp[screenID(id)]
		if !ok {
			continue
		}
		writeTable(name, entries)
	}
	return b.String()
}
