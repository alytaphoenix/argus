package db

import (
	"database/sql"
	"strings"
	"time"
)

// ── Cluster pillar ───────────────────────────────────────────────────────────

// ClusterPillarEntry is one key-value pair in the cluster-wide Salt pillar.
// source identifies what populated the entry ("truenas", "manual", etc.).
type ClusterPillarEntry struct {
	Key       string
	Value     string
	Source    string
	UpdatedAt time.Time
}

// SetClusterPillar upserts a key in the cluster pillar table.
func (d *DB) SetClusterPillar(key, value, source string) error {
	_, err := d.sql.Exec(`
INSERT INTO cluster_pillar (key, value, source, updated_at) VALUES (?,?,?,?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value, source=excluded.source, updated_at=excluded.updated_at`,
		key, value, source, time.Now())
	return err
}

// ClusterPillar returns all entries ordered by key.
func (d *DB) ClusterPillar() ([]ClusterPillarEntry, error) {
	rows, err := d.sql.Query(`SELECT key,value,source,updated_at FROM cluster_pillar ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ClusterPillarEntry
	for rows.Next() {
		var e ClusterPillarEntry
		if err := rows.Scan(&e.Key, &e.Value, &e.Source, &e.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteClusterPillarKey removes a single entry from the cluster pillar.
func (d *DB) DeleteClusterPillarKey(key string) error {
	_, err := d.sql.Exec(`DELETE FROM cluster_pillar WHERE key=?`, key)
	return err
}

// GenerateClusterPillarYAML builds a YAML string from all cluster pillar
// entries suitable for writing to /srv/pillar/argus_cluster.sls.
// Each entry's Value is treated as a YAML block indented under its Key.
func (d *DB) GenerateClusterPillarYAML() (string, error) {
	entries, err := d.ClusterPillar()
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	sb.WriteString("# managed by argus — push from Orchestrate → Pillar\n")
	for _, e := range entries {
		sb.WriteString(e.Key + ":\n")
		for _, line := range strings.Split(strings.TrimRight(e.Value, "\n"), "\n") {
			sb.WriteString("  " + line + "\n")
		}
	}
	return sb.String(), nil
}

// ── Salt apply events ────────────────────────────────────────────────────────

// SaltApplyEvent records a single salt.state.apply call.
type SaltApplyEvent struct {
	ID          int64
	Minion      string
	States      string // "highstate" or comma-separated state list
	SaltProfile string // profile name if loaded from one, empty otherwise
	JID         string // Salt job ID returned by local_async
	Success     bool
	ErrorMsg    string
	TriggeredAt time.Time
}

// RecordSaltApply inserts a new salt apply event and returns its row ID.
func (d *DB) RecordSaltApply(ev SaltApplyEvent) (int64, error) {
	successInt := 1
	if !ev.Success {
		successInt = 0
	}
	res, err := d.sql.Exec(`
INSERT INTO salt_apply_events (minion, states, salt_profile, jid, success, error_msg, triggered_at)
VALUES (?,?,?,?,?,?,?)`,
		ev.Minion, ev.States, ev.SaltProfile, ev.JID, successInt, ev.ErrorMsg, time.Now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// UpdateSaltApplyResult writes the polled result back into an existing event row.
func (d *DB) UpdateSaltApplyResult(id int64, success bool, errorMsg string) error {
	successInt := 1
	if !success {
		successInt = 0
	}
	_, err := d.sql.Exec(
		`UPDATE salt_apply_events SET success=?, error_msg=? WHERE id=?`,
		successInt, errorMsg, id)
	return err
}

// SaltApplyEventsForMinion returns the most recent events for a specific minion.
func (d *DB) SaltApplyEventsForMinion(minion string, limit int) ([]SaltApplyEvent, error) {
	rows, err := d.sql.Query(`
SELECT id,minion,states,salt_profile,jid,success,error_msg,triggered_at
FROM salt_apply_events WHERE minion=?
ORDER BY triggered_at DESC LIMIT ?`, minion, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSaltEvents(rows)
}

// RecentSaltApplyEvents returns the most recent events across all minions.
func (d *DB) RecentSaltApplyEvents(limit int) ([]SaltApplyEvent, error) {
	rows, err := d.sql.Query(`
SELECT id,minion,states,salt_profile,jid,success,error_msg,triggered_at
FROM salt_apply_events ORDER BY triggered_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanSaltEvents(rows)
}

func scanSaltEvents(rows *sql.Rows) ([]SaltApplyEvent, error) {
	var out []SaltApplyEvent
	for rows.Next() {
		var ev SaltApplyEvent
		var successInt int
		if err := rows.Scan(&ev.ID, &ev.Minion, &ev.States, &ev.SaltProfile,
			&ev.JID, &successInt, &ev.ErrorMsg, &ev.TriggeredAt); err != nil {
			return nil, err
		}
		ev.Success = successInt == 1
		out = append(out, ev)
	}
	return out, rows.Err()
}
