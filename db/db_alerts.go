package db

import (
	"time"
)

// ── Alert routes ──────────────────────────────────────────────────────────────

type AlertRoute struct {
	ID         int64
	Name       string
	Source     string
	Severity   string
	WebhookURL string
	Enabled    bool
	LastFired  *time.Time
	CreatedAt  time.Time
}

func (d *DB) SaveAlertRoute(r AlertRoute) (int64, error) {
	now := time.Now()
	if r.ID == 0 {
		res, err := d.sql.Exec(`
INSERT INTO alert_routes (name, source, severity, webhook_url, enabled, created_at) VALUES (?,?,?,?,?,?)`,
			r.Name, r.Source, r.Severity, r.WebhookURL, boolInt(r.Enabled), now)
		if err != nil {
			return 0, err
		}
		return res.LastInsertId()
	}
	_, err := d.sql.Exec(`
UPDATE alert_routes SET name=?, source=?, severity=?, webhook_url=?, enabled=? WHERE id=?`,
		r.Name, r.Source, r.Severity, r.WebhookURL, boolInt(r.Enabled), r.ID)
	return r.ID, err
}

func (d *DB) DeleteAlertRoute(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM alert_routes WHERE id=?`, id)
	return err
}

func (d *DB) AlertRoutes() ([]AlertRoute, error) {
	rows, err := d.sql.Query(`SELECT id,name,source,severity,webhook_url,enabled,last_fired,created_at FROM alert_routes ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AlertRoute
	for rows.Next() {
		var r AlertRoute
		var enabled int
		if err := rows.Scan(&r.ID, &r.Name, &r.Source, &r.Severity, &r.WebhookURL, &enabled, &r.LastFired, &r.CreatedAt); err != nil {
			return nil, err
		}
		r.Enabled = enabled == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (d *DB) TouchAlertRoute(id int64) error {
	now := time.Now()
	_, err := d.sql.Exec(`UPDATE alert_routes SET last_fired=? WHERE id=?`, now, id)
	return err
}
