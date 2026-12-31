package db

import (
	"database/sql"
	"time"
)

// ── Cloud-init profiles ──────────────────────────────────────────────────────

type CloudInitProfile struct {
	ID           int64
	Name         string
	CIUser       string
	CIPassword   string
	CISSHKey     string
	CIIPConfig   string
	Nameserver   string
	SearchDomain string
	Notes        string
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (d *DB) SaveCloudInitProfile(p CloudInitProfile) error {
	now := time.Now()
	if p.ID == 0 {
		_, err := d.sql.Exec(`
INSERT INTO cloud_init_profiles
    (name, ci_user, ci_password, ci_ssh_key, ci_ipconfig, nameserver, searchdomain, notes, created_at, updated_at)
VALUES (?,?,?,?,?,?,?,?,?,?)`,
			p.Name, p.CIUser, p.CIPassword, p.CISSHKey, p.CIIPConfig,
			p.Nameserver, p.SearchDomain, p.Notes, now, now)
		return err
	}
	_, err := d.sql.Exec(`
UPDATE cloud_init_profiles SET
    name=?, ci_user=?, ci_password=?, ci_ssh_key=?, ci_ipconfig=?,
    nameserver=?, searchdomain=?, notes=?, updated_at=?
WHERE id=?`,
		p.Name, p.CIUser, p.CIPassword, p.CISSHKey, p.CIIPConfig,
		p.Nameserver, p.SearchDomain, p.Notes, now, p.ID)
	return err
}

func (d *DB) DeleteCloudInitProfile(name string) error {
	_, err := d.sql.Exec(`DELETE FROM cloud_init_profiles WHERE name=?`, name)
	return err
}

func (d *DB) CloudInitProfiles() ([]CloudInitProfile, error) {
	rows, err := d.sql.Query(`SELECT id,name,ci_user,ci_password,ci_ssh_key,ci_ipconfig,nameserver,searchdomain,notes,created_at,updated_at FROM cloud_init_profiles ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []CloudInitProfile
	for rows.Next() {
		var p CloudInitProfile
		if err := rows.Scan(&p.ID, &p.Name, &p.CIUser, &p.CIPassword, &p.CISSHKey, &p.CIIPConfig,
			&p.Nameserver, &p.SearchDomain, &p.Notes, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (d *DB) GetCloudInitProfile(name string) (*CloudInitProfile, error) {
	var p CloudInitProfile
	err := d.sql.QueryRow(`SELECT id,name,ci_user,ci_password,ci_ssh_key,ci_ipconfig,nameserver,searchdomain,notes,created_at,updated_at FROM cloud_init_profiles WHERE name=?`, name).
		Scan(&p.ID, &p.Name, &p.CIUser, &p.CIPassword, &p.CISSHKey, &p.CIIPConfig,
			&p.Nameserver, &p.SearchDomain, &p.Notes, &p.CreatedAt, &p.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &p, err
}

// ── Salt profiles ────────────────────────────────────────────────────────────

type SaltProfile struct {
	ID         int64
	Name       string
	Target     string
	States     string // comma-separated
	Notes      string
	PillarYAML string // YAML written to master before state.apply
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

func (d *DB) SaveSaltProfile(p SaltProfile) error {
	now := time.Now()
	if p.ID == 0 {
		_, err := d.sql.Exec(`
INSERT INTO salt_profiles (name, target, states, notes, pillar_yaml, created_at, updated_at)
VALUES (?,?,?,?,?,?,?)`,
			p.Name, p.Target, p.States, p.Notes, p.PillarYAML, now, now)
		return err
	}
	_, err := d.sql.Exec(`
UPDATE salt_profiles SET name=?, target=?, states=?, notes=?, pillar_yaml=?, updated_at=? WHERE id=?`,
		p.Name, p.Target, p.States, p.Notes, p.PillarYAML, now, p.ID)
	return err
}

func (d *DB) DeleteSaltProfile(name string) error {
	_, err := d.sql.Exec(`DELETE FROM salt_profiles WHERE name=?`, name)
	return err
}

func (d *DB) SaltProfiles() ([]SaltProfile, error) {
	rows, err := d.sql.Query(`SELECT id,name,target,states,notes,coalesce(pillar_yaml,''),created_at,updated_at FROM salt_profiles ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []SaltProfile
	for rows.Next() {
		var p SaltProfile
		if err := rows.Scan(&p.ID, &p.Name, &p.Target, &p.States, &p.Notes, &p.PillarYAML, &p.CreatedAt, &p.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ── Profile usage counts ─────────────────────────────────────────────────────

// ProfileUsageCounts returns maps of profile-name → number of provisioned VMs
// that reference it (ci) and number of salt apply events that reference it (salt).
func (d *DB) ProfileUsageCounts() (ci map[string]int, salt map[string]int, err error) {
	ci = make(map[string]int)
	salt = make(map[string]int)

	rows, err := d.sql.Query(`
SELECT cloud_init_profile, count(*) FROM provisioned_vms
WHERE cloud_init_profile != '' GROUP BY cloud_init_profile`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		var n int
		if err := rows.Scan(&name, &n); err != nil {
			return nil, nil, err
		}
		ci[name] = n
	}
	rows.Close()

	rows2, err := d.sql.Query(`
SELECT salt_profile, count(*) FROM salt_apply_events
WHERE salt_profile != '' GROUP BY salt_profile`)
	if err != nil {
		return nil, nil, err
	}
	defer rows2.Close()
	for rows2.Next() {
		var name string
		var n int
		if err := rows2.Scan(&name, &n); err != nil {
			return nil, nil, err
		}
		salt[name] = n
	}
	return ci, salt, rows2.Err()
}
