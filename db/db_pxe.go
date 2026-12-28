package db

import (
	"time"
)

// ── PXE profiles ──────────────────────────────────────────────────────────────

// PXEProfile is a stored PXE boot profile.
type PXEProfile struct {
	ID          string
	Name        string
	Description string
	KernelURL   string
	InitrdURLs  string // JSON array
	KernelArgs  string
	Template    string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (d *DB) SavePXEProfile(p PXEProfile) error {
	now := time.Now()
	if p.CreatedAt.IsZero() {
		p.CreatedAt = now
	}
	_, err := d.sql.Exec(`
INSERT INTO pxe_profiles (id,name,description,kernel_url,initrd_urls,kernel_args,template,created_at,updated_at)
VALUES (?,?,?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
    name=excluded.name, description=excluded.description,
    kernel_url=excluded.kernel_url, initrd_urls=excluded.initrd_urls,
    kernel_args=excluded.kernel_args, template=excluded.template,
    updated_at=excluded.updated_at`,
		p.ID, p.Name, p.Description, p.KernelURL, p.InitrdURLs, p.KernelArgs,
		p.Template, p.CreatedAt, now)
	return err
}

func (d *DB) DeletePXEProfile(id string) error {
	_, err := d.sql.Exec(`DELETE FROM pxe_profiles WHERE id=?`, id)
	return err
}

func (d *DB) PXEProfiles() ([]PXEProfile, error) {
	rows, err := d.sql.Query(`SELECT id,name,description,kernel_url,initrd_urls,kernel_args,template,created_at,updated_at FROM pxe_profiles ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PXEProfile
	for rows.Next() {
		var p PXEProfile
		if err := rows.Scan(&p.ID, &p.Name, &p.Description, &p.KernelURL,
			&p.InitrdURLs, &p.KernelArgs, &p.Template, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ── PXE groups ────────────────────────────────────────────────────────────────

// PXEGroup assigns a profile to machines matched by MAC/selector.
type PXEGroup struct {
	ID         string
	Name       string
	ProfileID  string
	MACAddress string
	Selector   string // JSON
	Metadata   string // JSON
	CreatedAt  time.Time
}

func (d *DB) SavePXEGroup(g PXEGroup) error {
	if g.CreatedAt.IsZero() {
		g.CreatedAt = time.Now()
	}
	_, err := d.sql.Exec(`
INSERT INTO pxe_groups (id,name,profile_id,mac_address,selector,metadata,created_at)
VALUES (?,?,?,?,?,?,?)
ON CONFLICT(id) DO UPDATE SET
    name=excluded.name, profile_id=excluded.profile_id,
    mac_address=excluded.mac_address, selector=excluded.selector, metadata=excluded.metadata`,
		g.ID, g.Name, g.ProfileID, g.MACAddress, g.Selector, g.Metadata, g.CreatedAt)
	return err
}

func (d *DB) DeletePXEGroup(id string) error {
	_, err := d.sql.Exec(`DELETE FROM pxe_groups WHERE id=?`, id)
	return err
}

func (d *DB) PXEGroups() ([]PXEGroup, error) {
	rows, err := d.sql.Query(`SELECT id,name,profile_id,mac_address,selector,metadata,created_at FROM pxe_groups ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PXEGroup
	for rows.Next() {
		var g PXEGroup
		if err := rows.Scan(&g.ID, &g.Name, &g.ProfileID, &g.MACAddress,
			&g.Selector, &g.Metadata, &g.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ── PXE boot events ───────────────────────────────────────────────────────────

// PXEBootEvent records one observed PXE boot.
type PXEBootEvent struct {
	ID         int64
	MACAddress string
	IPAddress  string
	ProfileID  string
	GroupID    string
	Hostname   string
	BootedAt   time.Time
}

func (d *DB) RecordPXEBoot(ev PXEBootEvent) error {
	_, err := d.sql.Exec(`
INSERT INTO pxe_boot_events (mac_address,ip_address,profile_id,group_id,hostname,booted_at)
VALUES (?,?,?,?,?,?)`,
		ev.MACAddress, ev.IPAddress, ev.ProfileID, ev.GroupID, ev.Hostname, time.Now())
	return err
}

func (d *DB) RecentPXEBoots(limit int) ([]PXEBootEvent, error) {
	rows, err := d.sql.Query(`
SELECT id,mac_address,ip_address,profile_id,group_id,hostname,booted_at
FROM pxe_boot_events ORDER BY booted_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PXEBootEvent
	for rows.Next() {
		var ev PXEBootEvent
		if err := rows.Scan(&ev.ID, &ev.MACAddress, &ev.IPAddress, &ev.ProfileID,
			&ev.GroupID, &ev.Hostname, &ev.BootedAt); err != nil {
			return nil, err
		}
		out = append(out, ev)
	}
	return out, rows.Err()
}
