package db

import (
	"database/sql"
	"time"
)

// ── VM resize events ──────────────────────────────────────────────────────────

// ResizeEvent records one applied resource change.
type ResizeEvent struct {
	ID        int64
	VMID      int
	Node      string
	VMType    string
	Field     string // "cpu", "memory", "disk"
	OldValue  string
	NewValue  string
	Reason    string // "manual" or "recommended"
	AppliedAt time.Time
}

// RecordResizeEvent persists a resize action.
func (d *DB) RecordResizeEvent(ev ResizeEvent) error {
	_, err := d.sql.Exec(`
INSERT INTO vm_resize_events (vmid, node, vm_type, field, old_value, new_value, reason, applied_at)
VALUES (?,?,?,?,?,?,?,?)`,
		ev.VMID, ev.Node, ev.VMType, ev.Field, ev.OldValue, ev.NewValue, ev.Reason, time.Now())
	return err
}

// ResizeHistory returns the most recent resize events, optionally filtered by vmid (0 = all).
func (d *DB) ResizeHistory(vmid, limit int) ([]ResizeEvent, error) {
	var rows *sql.Rows
	var err error
	if vmid > 0 {
		rows, err = d.sql.Query(`
SELECT id,vmid,node,vm_type,field,old_value,new_value,reason,applied_at
FROM vm_resize_events WHERE vmid=? ORDER BY applied_at DESC LIMIT ?`, vmid, limit)
	} else {
		rows, err = d.sql.Query(`
SELECT id,vmid,node,vm_type,field,old_value,new_value,reason,applied_at
FROM vm_resize_events ORDER BY applied_at DESC LIMIT ?`, limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ResizeEvent
	for rows.Next() {
		var ev ResizeEvent
		if err := rows.Scan(&ev.ID, &ev.VMID, &ev.Node, &ev.VMType,
			&ev.Field, &ev.OldValue, &ev.NewValue, &ev.Reason, &ev.AppliedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
