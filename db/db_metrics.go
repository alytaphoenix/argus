package db

import (
	"time"
)

// ── Metrics ──────────────────────────────────────────────────────────────────

// ProfileCount pairs a profile name with how many times it has been used.
type ProfileCount struct {
	Name  string
	Count int
}

// MetricsSnapshot is a point-in-time view of all argus DB stats.
type MetricsSnapshot struct {
	// Provisioned VMs
	ProvisionedTotal int
	VMsByStatus      map[string]int // last_status → count

	// Salt (last 24 h)
	SaltApplies24h     int
	SaltSuccesses24h   int
	SaltMinionActivity map[string]int // minion → apply count

	// Nomad (from snapshots table)
	NomadJobsRunning int
	NomadJobsDead    int
	NomadJobsPending int
	NomadEventsToday int

	// Top profiles by usage
	TopCIProfiles   []ProfileCount
	TopSaltProfiles []ProfileCount

	ComputedAt time.Time
}

// ComputeMetrics derives a MetricsSnapshot from the local SQLite DB.
func (d *DB) ComputeMetrics() (*MetricsSnapshot, error) {
	s := &MetricsSnapshot{
		VMsByStatus:        make(map[string]int),
		SaltMinionActivity: make(map[string]int),
		ComputedAt:         time.Now(),
	}

	// Total provisioned VMs + status breakdown
	rows, err := d.sql.Query(`
SELECT count(*), coalesce(last_status,'unknown') FROM provisioned_vms GROUP BY last_status`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var n int
		var status string
		if err := rows.Scan(&n, &status); err != nil {
			rows.Close()
			return nil, err
		}
		s.ProvisionedTotal += n
		s.VMsByStatus[status] = n
	}
	rows.Close()

	// Salt applies in the last 24 h
	cutoff := time.Now().Add(-24 * time.Hour)
	rows, err = d.sql.Query(`
SELECT minion, success FROM salt_apply_events WHERE triggered_at >= ?`, cutoff)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var minion string
		var success int
		if err := rows.Scan(&minion, &success); err != nil {
			rows.Close()
			return nil, err
		}
		s.SaltApplies24h++
		if success == 1 {
			s.SaltSuccesses24h++
		}
		s.SaltMinionActivity[minion]++
	}
	rows.Close()

	// Nomad job status from snapshots
	rows, err = d.sql.Query(`SELECT status, count(*) FROM nomad_job_snapshots GROUP BY status`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			rows.Close()
			return nil, err
		}
		switch status {
		case "running":
			s.NomadJobsRunning = n
		case "dead":
			s.NomadJobsDead = n
		case "pending":
			s.NomadJobsPending = n
		}
	}
	rows.Close()

	// Nomad events today
	today := time.Now().Truncate(24 * time.Hour)
	d.sql.QueryRow(`SELECT count(*) FROM nomad_job_events WHERE recorded_at >= ?`, today).
		Scan(&s.NomadEventsToday) //nolint:errcheck

	// Top cloud-init profiles
	rows, err = d.sql.Query(`
SELECT cloud_init_profile, count(*) AS n FROM provisioned_vms
WHERE cloud_init_profile != '' GROUP BY cloud_init_profile ORDER BY n DESC LIMIT 5`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p ProfileCount
		if err := rows.Scan(&p.Name, &p.Count); err != nil {
			rows.Close()
			return nil, err
		}
		s.TopCIProfiles = append(s.TopCIProfiles, p)
	}
	rows.Close()

	// Top salt profiles
	rows, err = d.sql.Query(`
SELECT salt_profile, count(*) AS n FROM salt_apply_events
WHERE salt_profile != '' GROUP BY salt_profile ORDER BY n DESC LIMIT 5`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var p ProfileCount
		if err := rows.Scan(&p.Name, &p.Count); err != nil {
			rows.Close()
			return nil, err
		}
		s.TopSaltProfiles = append(s.TopSaltProfiles, p)
	}
	rows.Close()

	return s, nil
}
