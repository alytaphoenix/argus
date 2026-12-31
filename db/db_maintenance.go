package db

import (
	"time"
)

// ── Maintenance ───────────────────────────────────────────────────────────────

// MaintenanceTaskFlags describes which tasks a maintenance run should perform.
type MaintenanceTaskFlags struct {
	OSUpdates      bool `json:"os_updates"`
	PkgUpdates     bool `json:"pkg_updates"`
	ProxmoxUpgrade bool `json:"proxmox_upgrade"`
	Reboot         bool `json:"reboot"`
}

// MaintenanceSchedule is a repeating or one-shot maintenance schedule.
type MaintenanceSchedule struct {
	ID        int64
	Name      string
	RunAt     *time.Time
	Repeat    string // "weekly" | "monthly" | "" (once)
	NodeOrder string // JSON []string
	TaskFlags string // JSON MaintenanceTaskFlags
	HAAware   bool
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// MaintenanceRun is a single execution of a maintenance run.
type MaintenanceRun struct {
	ID          int64
	ScheduleID  int64
	Name        string
	Status      string // pending|running|done|failed|cancelled
	NodeOrder   string // JSON []string — snapshot of node order at run time
	TaskFlags   string // JSON MaintenanceTaskFlags
	HAAware     bool
	StartedAt   *time.Time
	CompletedAt *time.Time
	CreatedAt   time.Time
}

// MaintenanceRunStep is a single task step within a maintenance run.
type MaintenanceRunStep struct {
	ID        int64
	RunID     int64
	Node      string
	Task      string // evacuate|os_update|pkg_update|proxmox_upgrade|reboot|unevacuate
	Status    string // pending|running|done|skipped|failed
	Output    string
	StartedAt *time.Time
	DoneAt    *time.Time
}

func (d *DB) SaveMaintenanceSchedule(s MaintenanceSchedule) (int64, error) {
	now := time.Now()
	if s.ID == 0 {
		res, err := d.sql.Exec(`
INSERT INTO maintenance_schedules
    (name, run_at, repeat, node_order, task_flags, ha_aware, enabled, created_at, updated_at)
VALUES (?,?,?,?,?,?,?,?,?)`,
			s.Name, s.RunAt, s.Repeat, s.NodeOrder, s.TaskFlags,
			boolInt(s.HAAware), boolInt(s.Enabled), now, now)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	_, err := d.sql.Exec(`
UPDATE maintenance_schedules SET
    name=?, run_at=?, repeat=?, node_order=?, task_flags=?,
    ha_aware=?, enabled=?, updated_at=?
WHERE id=?`,
		s.Name, s.RunAt, s.Repeat, s.NodeOrder, s.TaskFlags,
		boolInt(s.HAAware), boolInt(s.Enabled), now, s.ID)
	return s.ID, err
}

func (d *DB) MaintenanceSchedules() ([]MaintenanceSchedule, error) {
	rows, err := d.sql.Query(`
SELECT id,name,run_at,repeat,node_order,task_flags,ha_aware,enabled,created_at,updated_at
FROM maintenance_schedules ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MaintenanceSchedule
	for rows.Next() {
		var s MaintenanceSchedule
		var haAware, enabled int
		if err := rows.Scan(&s.ID, &s.Name, &s.RunAt, &s.Repeat, &s.NodeOrder, &s.TaskFlags,
			&haAware, &enabled, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		s.HAAware = haAware == 1
		s.Enabled = enabled == 1
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) DeleteMaintenanceSchedule(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM maintenance_schedules WHERE id=?`, id)
	return err
}

// DueMaintenanceSchedules returns enabled schedules whose run_at has passed.
func (d *DB) DueMaintenanceSchedules(now time.Time) ([]MaintenanceSchedule, error) {
	rows, err := d.sql.Query(`
SELECT id,name,run_at,repeat,node_order,task_flags,ha_aware,enabled,created_at,updated_at
FROM maintenance_schedules
WHERE enabled=1 AND run_at IS NOT NULL AND run_at <= ?
ORDER BY run_at`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MaintenanceSchedule
	for rows.Next() {
		var s MaintenanceSchedule
		var haAware, enabled int
		if err := rows.Scan(&s.ID, &s.Name, &s.RunAt, &s.Repeat, &s.NodeOrder, &s.TaskFlags,
			&haAware, &enabled, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		s.HAAware = haAware == 1
		s.Enabled = enabled == 1
		out = append(out, s)
	}
	return out, rows.Err()
}

// AdvanceMaintenanceSchedule moves a fired schedule to its next occurrence,
// or disables it if it was a one-shot. Called before the run executes so a
// crash or overlapping tick cannot fire the same schedule twice.
func (d *DB) AdvanceMaintenanceSchedule(s MaintenanceSchedule, now time.Time) error {
	if s.RunAt == nil {
		return nil
	}
	next := *s.RunAt
	switch s.Repeat {
	case "weekly":
		for !next.After(now) {
			next = next.AddDate(0, 0, 7)
		}
	case "monthly":
		for !next.After(now) {
			next = next.AddDate(0, 1, 0)
		}
	default:
		_, err := d.sql.Exec(`UPDATE maintenance_schedules SET enabled=0, updated_at=? WHERE id=?`, now, s.ID)
		return err
	}
	_, err := d.sql.Exec(`UPDATE maintenance_schedules SET run_at=?, updated_at=? WHERE id=?`, next, now, s.ID)
	return err
}

func (d *DB) CreateMaintenanceRun(r MaintenanceRun) (int64, error) {
	res, err := d.sql.Exec(`
INSERT INTO maintenance_runs
    (schedule_id, name, status, node_order, task_flags, ha_aware, created_at)
VALUES (?,?,?,?,?,?,?)`,
		r.ScheduleID, r.Name, r.Status, r.NodeOrder, r.TaskFlags,
		boolInt(r.HAAware), time.Now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) UpdateMaintenanceRunStatus(id int64, status string, completedAt *time.Time) error {
	_, err := d.sql.Exec(`
UPDATE maintenance_runs SET status=?, completed_at=? WHERE id=?`,
		status, completedAt, id)
	return err
}

func (d *DB) StartMaintenanceRun(id int64) error {
	now := time.Now()
	_, err := d.sql.Exec(`UPDATE maintenance_runs SET status='running', started_at=? WHERE id=?`, now, id)
	return err
}

func (d *DB) RecentMaintenanceRuns(limit int) ([]MaintenanceRun, error) {
	rows, err := d.sql.Query(`
SELECT id,schedule_id,name,status,node_order,task_flags,ha_aware,started_at,completed_at,created_at
FROM maintenance_runs ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MaintenanceRun
	for rows.Next() {
		var r MaintenanceRun
		var haAware int
		if err := rows.Scan(&r.ID, &r.ScheduleID, &r.Name, &r.Status, &r.NodeOrder, &r.TaskFlags,
			&haAware, &r.StartedAt, &r.CompletedAt, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.HAAware = haAware == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) MaintenanceRunSteps(runID int64) ([]MaintenanceRunStep, error) {
	rows, err := d.sql.Query(`
SELECT id,run_id,node,task,status,output,started_at,done_at
FROM maintenance_run_steps WHERE run_id=? ORDER BY id`, runID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []MaintenanceRunStep
	for rows.Next() {
		var s MaintenanceRunStep
		if err := rows.Scan(&s.ID, &s.RunID, &s.Node, &s.Task, &s.Status,
			&s.Output, &s.StartedAt, &s.DoneAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) CreateMaintenanceSteps(runID int64, steps []MaintenanceRunStep) error {
	for _, s := range steps {
		_, err := d.sql.Exec(`
INSERT INTO maintenance_run_steps (run_id, node, task, status, output)
VALUES (?,?,?,?,?)`, runID, s.Node, s.Task, s.Status, s.Output)
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) UpdateMaintenanceStep(stepID int64, status, output string) error {
	var doneAt *time.Time
	if status == "done" || status == "failed" || status == "skipped" {
		t := time.Now()
		doneAt = &t
	}
	now := time.Now()
	_, err := d.sql.Exec(`
UPDATE maintenance_run_steps SET status=?, output=?, started_at=COALESCE(started_at,?), done_at=? WHERE id=?`,
		status, output, now, doneAt, stepID)
	return err
}
