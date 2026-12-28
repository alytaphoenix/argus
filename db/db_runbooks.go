package db

import (
	"time"
)

// ── Runbooks ─────────────────────────────────────────────────────────────────

type Runbook struct {
	ID          int64
	Name        string
	Description string
	StepsJSON   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

type RunbookRun struct {
	ID        int64
	RunbookID int64
	Status    string
	Output    string
	StartedAt *time.Time
	DoneAt    *time.Time
	CreatedAt time.Time
}

func (d *DB) SaveRunbook(rb Runbook) (int64, error) {
	now := time.Now()
	if rb.ID == 0 {
		res, err := d.sql.Exec(`
INSERT INTO runbooks (name, description, steps_json, created_at, updated_at) VALUES (?,?,?,?,?)`,
			rb.Name, rb.Description, rb.StepsJSON, now, now)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	_, err := d.sql.Exec(`
UPDATE runbooks SET name=?, description=?, steps_json=?, updated_at=? WHERE id=?`,
		rb.Name, rb.Description, rb.StepsJSON, now, rb.ID)
	return rb.ID, err
}

func (d *DB) DeleteRunbook(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM runbooks WHERE id=?`, id)
	return err
}

func (d *DB) Runbooks() ([]Runbook, error) {
	rows, err := d.sql.Query(`SELECT id,name,description,steps_json,created_at,updated_at FROM runbooks ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Runbook
	for rows.Next() {
		var rb Runbook
		if err := rows.Scan(&rb.ID, &rb.Name, &rb.Description, &rb.StepsJSON, &rb.CreatedAt, &rb.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, rb)
	}
	return out, rows.Err()
}

func (d *DB) CreateRunbookRun(runbookID int64) (int64, error) {
	res, err := d.sql.Exec(`
INSERT INTO runbook_runs (runbook_id, status, output, created_at) VALUES (?,?,?,?)`,
		runbookID, "pending", "", time.Now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) UpdateRunbookRun(runID int64, status, output string) error {
	var doneAt *time.Time
	var startedAt *time.Time
	now := time.Now()
	if status == "running" {
		startedAt = &now
	}
	if status == "done" || status == "failed" {
		doneAt = &now
	}
	_, err := d.sql.Exec(`
UPDATE runbook_runs SET status=?, output=?, started_at=COALESCE(started_at,?), done_at=? WHERE id=?`,
		status, output, startedAt, doneAt, runID)
	return err
}

func (d *DB) RecentRunbookRuns(runbookID int64, limit int) ([]RunbookRun, error) {
	rows, err := d.sql.Query(`
SELECT id, runbook_id, status, output, started_at, done_at, created_at
FROM runbook_runs WHERE runbook_id=? ORDER BY created_at DESC LIMIT ?`, runbookID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []RunbookRun
	for rows.Next() {
		var r RunbookRun
		if err := rows.Scan(&r.ID, &r.RunbookID, &r.Status, &r.Output, &r.StartedAt, &r.DoneAt, &r.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
