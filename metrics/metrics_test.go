package metrics

import (
	"strings"
	"testing"
	"time"

	"github.com/alytaphoenix/argus/db"
)

func sampleSnapshot() *db.MetricsSnapshot {
	return &db.MetricsSnapshot{
		ComputedAt:       time.Unix(1700000000, 0),
		ProvisionedTotal: 3,
		VMsByStatus:      map[string]int{"running": 2, "stopped": 1},
		SaltApplies24h:   10,
		SaltSuccesses24h: 8,
		SaltMinionActivity: map[string]int{
			"minion-b": 3,
			"minion-a": 7,
		},
		NomadJobsRunning: 4,
		NomadJobsDead:    1,
		NomadJobsPending: 2,
		NomadEventsToday: 5,
	}
}

func TestWritePrometheusFormat(t *testing.T) {
	var b strings.Builder
	Write(&b, sampleSnapshot())
	out := b.String()

	for _, want := range []string{
		"argus_provisioned_vms_total 3",
		`argus_provisioned_vms_by_status{status="running"} 2`,
		"argus_salt_applies_24h_total 10",
		"argus_salt_apply_success_rate 0.8",
		`argus_nomad_jobs_by_status{status="running"} 4`,
		"argus_last_scrape_timestamp_seconds",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
}

// Prometheus rejects scrape output where a metric family's HELP/TYPE appears
// more than once.
func TestWriteHeadersAppearOncePerFamily(t *testing.T) {
	var b strings.Builder
	Write(&b, sampleSnapshot())
	out := b.String()
	for _, family := range []string{
		"argus_provisioned_vms_total",
		"argus_provisioned_vms_by_status",
		"argus_salt_applies_24h_total",
		"argus_nomad_jobs_by_status",
		"argus_last_scrape_timestamp_seconds",
	} {
		if n := strings.Count(out, "# HELP "+family+" "); n != 1 {
			t.Errorf("HELP for %s appears %d times, want 1", family, n)
		}
		if n := strings.Count(out, "# TYPE "+family+" "); n != 1 {
			t.Errorf("TYPE for %s appears %d times, want 1", family, n)
		}
	}
}

// Label maps iterate in random order; output must be deterministic so
// scrapes and tests are stable.
func TestWriteDeterministic(t *testing.T) {
	var a, b strings.Builder
	Write(&a, sampleSnapshot())
	Write(&b, sampleSnapshot())
	if a.String() != b.String() {
		t.Error("two writes of the same snapshot produced different output")
	}
	// Sorted label order: minion-a before minion-b.
	out := a.String()
	if strings.Index(out, `minion-a`) > strings.Index(out, `minion-b`) {
		t.Error("minion labels not emitted in sorted order")
	}
}
