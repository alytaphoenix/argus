// Package metrics renders the local metrics snapshot in Prometheus text
// exposition format. Both the embedded server (main.go) and the standalone
// argus-metrics-server binary render through this single implementation so
// the two endpoints can never drift into conflicting metric schemas.
package metrics

import (
	"fmt"
	"io"
	"sort"
	"strings"

	"github.com/alytaphoenix/argus/db"
)

// Write renders s in Prometheus text exposition format to w. HELP/TYPE
// headers appear exactly once per metric family (Prometheus rejects
// duplicates), label sets are emitted in sorted order for deterministic
// output, and every sample carries the snapshot's computation timestamp.
func Write(w io.Writer, s *db.MetricsSnapshot) {
	ts := s.ComputedAt.UnixMilli()
	headerDone := map[string]bool{}

	header := func(name, help string) {
		if headerDone[name] {
			return
		}
		headerDone[name] = true
		fmt.Fprintf(w, "# HELP %s %s\n# TYPE %s gauge\n", name, help, name)
	}
	line := func(name, help string, labels map[string]string, value float64) {
		header(name, help)
		if len(labels) == 0 {
			fmt.Fprintf(w, "%s %g %d\n", name, value, ts)
			return
		}
		keys := make([]string, 0, len(labels))
		for k := range labels {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		parts := make([]string, 0, len(keys))
		for _, k := range keys {
			parts = append(parts, fmt.Sprintf(`%s=%q`, k, labels[k]))
		}
		fmt.Fprintf(w, "%s{%s} %g %d\n", name, strings.Join(parts, ","), value, ts)
	}
	repeat := func(name, help, labelKey string, m map[string]int) {
		header(name, help)
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(w, "%s{%s=%q} %d %d\n", name, labelKey, k, m[k], ts)
		}
	}

	// ── Provisioned VMs ──────────────────────────────────────────────────
	line("argus_provisioned_vms_total",
		"Total number of VMs tracked by argus", nil, float64(s.ProvisionedTotal))
	repeat("argus_provisioned_vms_by_status",
		"Number of provisioned VMs by last known status", "status", s.VMsByStatus)

	// ── Salt ─────────────────────────────────────────────────────────────
	line("argus_salt_applies_24h_total",
		"Salt state.apply invocations in the last 24 hours", nil, float64(s.SaltApplies24h))
	line("argus_salt_apply_successes_24h_total",
		"Successful salt state.apply invocations in the last 24 hours", nil, float64(s.SaltSuccesses24h))
	line("argus_salt_apply_failures_24h_total",
		"Failed salt state.apply invocations in the last 24 hours", nil,
		float64(s.SaltApplies24h-s.SaltSuccesses24h))
	if s.SaltApplies24h > 0 {
		line("argus_salt_apply_success_rate",
			"Fraction of salt applies that succeeded in the last 24 hours (0-1)", nil,
			float64(s.SaltSuccesses24h)/float64(s.SaltApplies24h))
	}
	repeat("argus_salt_minion_applies_24h_total",
		"Salt state.apply count per minion in the last 24 hours", "minion", s.SaltMinionActivity)

	// ── Nomad ────────────────────────────────────────────────────────────
	header("argus_nomad_jobs_by_status", "Number of Nomad jobs by last known status")
	for _, st := range []struct {
		status string
		count  int
	}{
		{"running", s.NomadJobsRunning},
		{"dead", s.NomadJobsDead},
		{"pending", s.NomadJobsPending},
	} {
		fmt.Fprintf(w, "argus_nomad_jobs_by_status{status=%q} %d %d\n", st.status, st.count, ts)
	}
	line("argus_nomad_job_events_today_total",
		"Number of Nomad job state-change events recorded today", nil, float64(s.NomadEventsToday))

	// ── Profiles ─────────────────────────────────────────────────────────
	header("argus_cloud_init_profile_vms", "Number of VMs using each cloud-init profile")
	for _, p := range s.TopCIProfiles {
		fmt.Fprintf(w, "argus_cloud_init_profile_vms{profile=%q} %d %d\n", p.Name, p.Count, ts)
	}
	header("argus_salt_profile_applies", "Number of salt applies using each salt profile")
	for _, p := range s.TopSaltProfiles {
		fmt.Fprintf(w, "argus_salt_profile_applies{profile=%q} %d %d\n", p.Name, p.Count, ts)
	}

	// ── Scrape timestamp ─────────────────────────────────────────────────
	line("argus_last_scrape_timestamp_seconds",
		"Unix timestamp of the last metrics scrape", nil, float64(s.ComputedAt.Unix()))
}
