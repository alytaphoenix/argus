package db

import (
	"database/sql"
	"time"
)

// ── Security events ───────────────────────────────────────────────────────────

// SecurityEvent is a recorded security alert from CrowdSec or Wazuh.
type SecurityEvent struct {
	ID          int64
	Source      string // "crowdsec" or "wazuh"
	EventType   string // "ban", "alert", "agent_down", "agent_up"
	Severity    string // "low", "medium", "high", "critical"
	Description string
	Target      string
	RawData     string
	RecordedAt  time.Time
}

func (d *DB) RecordSecurityEvent(ev SecurityEvent) error {
	_, err := d.sql.Exec(`
INSERT INTO security_events (source,event_type,severity,description,target,raw_data,recorded_at)
VALUES (?,?,?,?,?,?,?)`,
		ev.Source, ev.EventType, ev.Severity, ev.Description,
		ev.Target, ev.RawData, time.Now())
	return err
}

func (d *DB) RecentSecurityEvents(limit int) ([]SecurityEvent, error) {
	rows, err := d.sql.Query(`
SELECT id,source,event_type,severity,description,target,raw_data,recorded_at
FROM security_events ORDER BY recorded_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SecurityEvent
	for rows.Next() {
		var ev SecurityEvent
		if err := rows.Scan(&ev.ID, &ev.Source, &ev.EventType, &ev.Severity,
			&ev.Description, &ev.Target, &ev.RawData, &ev.RecordedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

func (d *DB) SecurityEventsBySource(source string, limit int) ([]SecurityEvent, error) {
	rows, err := d.sql.Query(`
SELECT id,source,event_type,severity,description,target,raw_data,recorded_at
FROM security_events WHERE source=? ORDER BY recorded_at DESC LIMIT ?`, source, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SecurityEvent
	for rows.Next() {
		var ev SecurityEvent
		if err := rows.Scan(&ev.ID, &ev.Source, &ev.EventType, &ev.Severity,
			&ev.Description, &ev.Target, &ev.RawData, &ev.RecordedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}

// ── Per-node SSH credentials ──────────────────────────────────────────────────

// NodeSSHCred holds per-node SSH login info; the password lives in the macOS Keychain.
type NodeSSHCred struct {
	Node       string
	SSHUser    string
	KeyringKey string // key passed to keyring.Load/Save to retrieve the password
}

func (d *DB) SaveNodeSSHCred(c NodeSSHCred) error {
	_, err := d.sql.Exec(`
INSERT INTO node_ssh_credentials (node, ssh_user, keyring_key)
VALUES (?,?,?)
ON CONFLICT(node) DO UPDATE SET ssh_user=excluded.ssh_user, keyring_key=excluded.keyring_key`,
		c.Node, c.SSHUser, c.KeyringKey)
	return err
}

func (d *DB) DeleteNodeSSHCred(node string) error {
	_, err := d.sql.Exec(`DELETE FROM node_ssh_credentials WHERE node=?`, node)
	return err
}

func (d *DB) NodeSSHCreds() ([]NodeSSHCred, error) {
	rows, err := d.sql.Query(`SELECT node, ssh_user, keyring_key FROM node_ssh_credentials ORDER BY node`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NodeSSHCred
	for rows.Next() {
		var c NodeSSHCred
		if err := rows.Scan(&c.Node, &c.SSHUser, &c.KeyringKey); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DB) GetNodeSSHCred(node string) (*NodeSSHCred, error) {
	var c NodeSSHCred
	err := d.sql.QueryRow(`SELECT node, ssh_user, keyring_key FROM node_ssh_credentials WHERE node=?`, node).
		Scan(&c.Node, &c.SSHUser, &c.KeyringKey)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &c, err
}

// ── Security scan results ─────────────────────────────────────────────────────

// ScanResult is one finding from a port scan or VM firewall audit.
type ScanResult struct {
	ID          int64
	Target      string
	Node        string
	VMID        int
	ScanType    string // "port", "vm_firewall"
	CheckName   string
	Status      string // "pass", "warn", "fail", "info"
	Severity    string // "info", "low", "medium", "high", "critical"
	Detail      string
	Remediation string
	RemAction   string // programmatic action: "enable_vm_firewall", ""
	Remediated  bool
	ScannedAt   time.Time
}

func (d *DB) SaveScanResults(results []ScanResult) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck
	now := time.Now()
	for _, r := range results {
		if _, err := tx.Exec(`
INSERT INTO scan_results (target, node, vmid, scan_type, check_name, status, severity,
                          detail, remediation, rem_action, remediated, scanned_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
			r.Target, r.Node, r.VMID, r.ScanType, r.CheckName, r.Status, r.Severity,
			r.Detail, r.Remediation, r.RemAction, boolInt(r.Remediated), now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (d *DB) RecentScanResults(limit int) ([]ScanResult, error) {
	rows, err := d.sql.Query(`
SELECT id,target,node,vmid,scan_type,check_name,status,severity,detail,remediation,rem_action,remediated,scanned_at
FROM scan_results ORDER BY scanned_at DESC, severity DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanResultRows(rows)
}

func (d *DB) ScanResultsForTarget(target string, limit int) ([]ScanResult, error) {
	rows, err := d.sql.Query(`
SELECT id,target,node,vmid,scan_type,check_name,status,severity,detail,remediation,rem_action,remediated,scanned_at
FROM scan_results WHERE target=? ORDER BY scanned_at DESC, severity DESC LIMIT ?`, target, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanResultRows(rows)
}

func (d *DB) MarkScanResultRemediated(id int64) error {
	_, err := d.sql.Exec(`UPDATE scan_results SET remediated=1 WHERE id=?`, id)
	return err
}

func (d *DB) ClearScanResults() error {
	_, err := d.sql.Exec(`DELETE FROM scan_results`)
	return err
}

func scanResultRows(rows *sql.Rows) ([]ScanResult, error) {
	var out []ScanResult
	for rows.Next() {
		var r ScanResult
		var remediated int
		if err := rows.Scan(&r.ID, &r.Target, &r.Node, &r.VMID, &r.ScanType, &r.CheckName,
			&r.Status, &r.Severity, &r.Detail, &r.Remediation, &r.RemAction,
			&remediated, &r.ScannedAt); err != nil {
			return nil, err
		}
		r.Remediated = remediated == 1
		out = append(out, r)
	}
	return out, rows.Err()
}
