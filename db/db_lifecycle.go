package db

import (
	"time"
)

// ── VM lifecycle policies ─────────────────────────────────────────────────────

type VMLifecyclePolicy struct {
	ID        int64
	Name      string
	Tag       string
	Action    string
	IdleHours int
	Enabled   bool
	LastRun   *time.Time
	CreatedAt time.Time
}

func (d *DB) SaveLifecyclePolicy(p VMLifecyclePolicy) (int64, error) {
	now := time.Now()
	if p.ID == 0 {
		res, err := d.sql.Exec(`
INSERT INTO vm_lifecycle_policies (name, tag, action, idle_hours, enabled, created_at) VALUES (?,?,?,?,?,?)`,
			p.Name, p.Tag, p.Action, p.IdleHours, boolInt(p.Enabled), now)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	_, err := d.sql.Exec(`
UPDATE vm_lifecycle_policies SET name=?, tag=?, action=?, idle_hours=?, enabled=? WHERE id=?`,
		p.Name, p.Tag, p.Action, p.IdleHours, boolInt(p.Enabled), p.ID)
	return p.ID, err
}

func (d *DB) DeleteLifecyclePolicy(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM vm_lifecycle_policies WHERE id=?`, id)
	return err
}

func (d *DB) LifecyclePolicies() ([]VMLifecyclePolicy, error) {
	rows, err := d.sql.Query(`SELECT id,name,tag,action,idle_hours,enabled,last_run,created_at FROM vm_lifecycle_policies ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []VMLifecyclePolicy
	for rows.Next() {
		var p VMLifecyclePolicy
		var enabled int
		if err := rows.Scan(&p.ID, &p.Name, &p.Tag, &p.Action, &p.IdleHours, &enabled, &p.LastRun, &p.CreatedAt); err != nil {
			return nil, err
		}
		p.Enabled = enabled == 1
		out = append(out, p)
	}
	return out, rows.Err()
}

func (d *DB) TouchLifecyclePolicy(id int64) error {
	now := time.Now()
	_, err := d.sql.Exec(`UPDATE vm_lifecycle_policies SET last_run=? WHERE id=?`, now, id)
	return err
}
