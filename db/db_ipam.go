package db

import "time"

// ── IPAM: subnets + IP assignments ───────────────────────────────────────────

// Subnet is a tracked IP subnet (DCIM/IPAM building block).
type Subnet struct {
	ID        int64
	CIDR      string
	Name      string
	VLAN      int
	Notes     string
	CreatedAt time.Time
}

// IPAssignment is a static IP reservation.
type IPAssignment struct {
	ID        int64
	IP        string
	Hostname  string
	Notes     string
	CreatedAt time.Time
}

func (d *DB) SaveSubnet(s Subnet) (int64, error) {
	res, err := d.sql.Exec(`
INSERT INTO subnets (cidr, name, vlan, notes, created_at) VALUES (?,?,?,?,?)
ON CONFLICT(cidr) DO UPDATE SET name=excluded.name, vlan=excluded.vlan, notes=excluded.notes`,
		s.CIDR, s.Name, s.VLAN, s.Notes, time.Now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) DeleteSubnet(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM subnets WHERE id=?`, id)
	return err
}

func (d *DB) Subnets() ([]Subnet, error) {
	rows, err := d.sql.Query(`SELECT id,cidr,name,vlan,notes,created_at FROM subnets ORDER BY cidr`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Subnet
	for rows.Next() {
		var s Subnet
		if err := rows.Scan(&s.ID, &s.CIDR, &s.Name, &s.VLAN, &s.Notes, &s.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

func (d *DB) SaveIPAssignment(a IPAssignment) (int64, error) {
	res, err := d.sql.Exec(`
INSERT INTO ip_assignments (ip, hostname, notes, created_at) VALUES (?,?,?,?)
ON CONFLICT(ip) DO UPDATE SET hostname=excluded.hostname, notes=excluded.notes`,
		a.IP, a.Hostname, a.Notes, time.Now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) DeleteIPAssignment(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM ip_assignments WHERE id=?`, id)
	return err
}

func (d *DB) IPAssignments() ([]IPAssignment, error) {
	rows, err := d.sql.Query(`SELECT id,ip,hostname,notes,created_at FROM ip_assignments ORDER BY ip`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []IPAssignment
	for rows.Next() {
		var a IPAssignment
		if err := rows.Scan(&a.ID, &a.IP, &a.Hostname, &a.Notes, &a.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
