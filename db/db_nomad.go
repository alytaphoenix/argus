package db

import (
	"database/sql"
	"time"
)

// ── Nomad job tracking ───────────────────────────────────────────────────────

// NomadSyncEntry is the minimal payload the UI passes to SyncNomadState.
type NomadSyncEntry struct {
	JobID   string
	JobType string
	Status  string
	Running int
	Failed  int
	Lost    int
}

// NomadJobEvent is one recorded state-transition for a Nomad job.
type NomadJobEvent struct {
	ID         int64
	JobID      string
	JobType    string
	EventType  string // "first_seen", "started", "stopped", "degraded", "status_change"
	PrevStatus string
	NewStatus  string
	Running    int
	Failed     int
	Lost       int
	RecordedAt time.Time
}

// SyncNomadState compares the live jobs against the stored snapshots, records
// transition events, and updates the snapshots — all in one transaction.
// Returns the newly inserted events (empty slice means nothing changed).
func (d *DB) SyncNomadState(entries []NomadSyncEntry) ([]NomadJobEvent, error) {
	tx, err := d.sql.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck

	// Load existing snapshots into a map.
	type snap struct {
		status  string
		running int
		failed  int
		lost    int
	}
	snapshots := map[string]snap{}
	rows, err := tx.Query(`SELECT job_id, status, running, failed, lost FROM nomad_job_snapshots`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var id string
		var s snap
		if err := rows.Scan(&id, &s.status, &s.running, &s.failed, &s.lost); err != nil {
			rows.Close()
			return nil, err
		}
		snapshots[id] = s
	}
	rows.Close()

	now := time.Now()
	var newEvents []NomadJobEvent

	for _, e := range entries {
		prev, known := snapshots[e.JobID]
		eventType := ""
		prevStatus := ""

		switch {
		case !known:
			eventType = "first_seen"
		case prev.status != e.Status:
			prevStatus = prev.status
			switch e.Status {
			case "running":
				eventType = "started"
			case "dead":
				eventType = "stopped"
			default:
				eventType = "status_change"
			}
		case e.Status == "running" && (e.Failed > prev.failed || e.Lost > prev.lost):
			eventType = "degraded"
		}

		if eventType != "" {
			res, err := tx.Exec(`
INSERT INTO nomad_job_events (job_id, job_type, event_type, prev_status, new_status, running, failed, lost, recorded_at)
VALUES (?,?,?,?,?,?,?,?,?)`,
				e.JobID, e.JobType, eventType, prevStatus, e.Status,
				e.Running, e.Failed, e.Lost, now)
			if err != nil {
				return nil, err
			}
			id, _ := res.LastInsertId()
			newEvents = append(newEvents, NomadJobEvent{
				ID: id, JobID: e.JobID, JobType: e.JobType,
				EventType: eventType, PrevStatus: prevStatus, NewStatus: e.Status,
				Running: e.Running, Failed: e.Failed, Lost: e.Lost,
				RecordedAt: now,
			})
		}

		// Upsert snapshot.
		if _, err := tx.Exec(`
INSERT INTO nomad_job_snapshots (job_id, job_type, status, running, failed, lost, last_seen_at)
VALUES (?,?,?,?,?,?,?)
ON CONFLICT(job_id) DO UPDATE SET
    job_type=excluded.job_type, status=excluded.status,
    running=excluded.running, failed=excluded.failed, lost=excluded.lost,
    last_seen_at=excluded.last_seen_at`,
			e.JobID, e.JobType, e.Status, e.Running, e.Failed, e.Lost, now); err != nil {
			return nil, err
		}
	}

	return newEvents, tx.Commit()
}

// RecentNomadEvents returns the most recent Nomad job events across all jobs.
func (d *DB) RecentNomadEvents(limit int) ([]NomadJobEvent, error) {
	rows, err := d.sql.Query(`
SELECT id,job_id,job_type,event_type,coalesce(prev_status,''),new_status,running,failed,lost,recorded_at
FROM nomad_job_events ORDER BY recorded_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNomadEvents(rows)
}

// NomadEventsForJob returns recent events for a single job.
func (d *DB) NomadEventsForJob(jobID string, limit int) ([]NomadJobEvent, error) {
	rows, err := d.sql.Query(`
SELECT id,job_id,job_type,event_type,coalesce(prev_status,''),new_status,running,failed,lost,recorded_at
FROM nomad_job_events WHERE job_id=? ORDER BY recorded_at DESC LIMIT ?`, jobID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNomadEvents(rows)
}

func scanNomadEvents(rows *sql.Rows) ([]NomadJobEvent, error) {
	var out []NomadJobEvent
	for rows.Next() {
		var ev NomadJobEvent
		if err := rows.Scan(&ev.ID, &ev.JobID, &ev.JobType, &ev.EventType,
			&ev.PrevStatus, &ev.NewStatus,
			&ev.Running, &ev.Failed, &ev.Lost, &ev.RecordedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
