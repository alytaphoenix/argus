package db

import (
	"database/sql"
	"time"
)

// ── Provisioned VM tracking ──────────────────────────────────────────────────

type ProvisionedVM struct {
	ID                 int64
	VMID               int
	Name               string
	Node               string
	TemplateID         int
	CloudInitProfile   string
	SaltProfile        string
	SaltAppliedAt      *time.Time
	CloudInitAppliedAt *time.Time
	Notes              string
	ProvisionedAt      time.Time
	// v2 fields
	VMIP       string
	VMType     string // "qemu" or "lxc"
	LastStatus string // "running", "stopped", etc.
	LastSeenAt *time.Time
}

func (d *DB) RecordProvisionedVM(vm ProvisionedVM) error {
	_, err := d.sql.Exec(`
INSERT INTO provisioned_vms
    (vmid, name, node, template_id, cloud_init_profile, salt_profile,
     salt_applied_at, cloud_init_applied_at, notes, provisioned_at)
VALUES (?,?,?,?,?,?,?,?,?,?)`,
		vm.VMID, vm.Name, vm.Node, vm.TemplateID,
		vm.CloudInitProfile, vm.SaltProfile,
		vm.SaltAppliedAt, vm.CloudInitAppliedAt,
		vm.Notes, time.Now())
	return err
}

func (d *DB) UpdateVMSaltApplied(vmid int, profileName string) error {
	now := time.Now()
	_, err := d.sql.Exec(`UPDATE provisioned_vms SET salt_profile=?, salt_applied_at=? WHERE vmid=?`,
		profileName, now, vmid)
	return err
}

func (d *DB) UpdateVMCloudInitApplied(vmid int, profileName string) error {
	now := time.Now()
	_, err := d.sql.Exec(`UPDATE provisioned_vms SET cloud_init_profile=?, cloud_init_applied_at=? WHERE vmid=?`,
		profileName, now, vmid)
	return err
}

func (d *DB) ProvisionedVMs() ([]ProvisionedVM, error) {
	rows, err := d.sql.Query(`
SELECT id,vmid,name,node,template_id,cloud_init_profile,salt_profile,
       salt_applied_at,cloud_init_applied_at,notes,provisioned_at,
       coalesce(vm_ip,''),coalesce(vm_type,''),coalesce(last_status,''),last_seen_at
FROM provisioned_vms ORDER BY provisioned_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProvisionedVM
	for rows.Next() {
		var vm ProvisionedVM
		if err := rows.Scan(
			&vm.ID, &vm.VMID, &vm.Name, &vm.Node, &vm.TemplateID,
			&vm.CloudInitProfile, &vm.SaltProfile,
			&vm.SaltAppliedAt, &vm.CloudInitAppliedAt,
			&vm.Notes, &vm.ProvisionedAt,
			&vm.VMIP, &vm.VMType, &vm.LastStatus, &vm.LastSeenAt,
		); err != nil {
			return nil, err
		}
		out = append(out, vm)
	}
	return out, rows.Err()
}

// UpdateVMStatus updates the cached status/IP for the most recently
// provisioned row with this vmid (VMIDs can be reused across deletions).
func (d *DB) UpdateVMStatus(vmid int, status, ip, vmType string) error {
	now := time.Now()
	_, err := d.sql.Exec(`
UPDATE provisioned_vms SET last_status=?, vm_ip=?, vm_type=?, last_seen_at=?
WHERE id = (SELECT id FROM provisioned_vms WHERE vmid=? ORDER BY provisioned_at DESC LIMIT 1)`,
		status, ip, vmType, now, vmid)
	return err
}

// DeleteProvisionedVM removes every provisioning record for a destroyed VMID.
// VMIDs are reused, so stale rows must not outlive the guest.
func (d *DB) DeleteProvisionedVM(vmid int) error {
	_, err := d.sql.Exec(`DELETE FROM provisioned_vms WHERE vmid=?`, vmid)
	return err
}

// GetSaltProfile returns a single salt profile by name, or nil if not found.
func (d *DB) GetSaltProfile(name string) (*SaltProfile, error) {
	var p SaltProfile
	err := d.sql.QueryRow(
		`SELECT id,name,target,states,notes,coalesce(pillar_yaml,''),created_at,updated_at FROM salt_profiles WHERE name=?`, name,
	).Scan(&p.ID, &p.Name, &p.Target, &p.States, &p.Notes, &p.PillarYAML, &p.CreatedAt, &p.UpdatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &p, err
}

// PendingSaltVMs returns provisioned VMs that have a salt_profile assigned
// but have not yet had salt applied.
func (d *DB) PendingSaltVMs() ([]ProvisionedVM, error) {
	rows, err := d.sql.Query(`
SELECT id,vmid,name,node,template_id,cloud_init_profile,salt_profile,
       salt_applied_at,cloud_init_applied_at,notes,provisioned_at,
       coalesce(vm_ip,''),coalesce(vm_type,''),coalesce(last_status,''),last_seen_at
FROM provisioned_vms
WHERE (salt_profile IS NOT NULL AND salt_profile != '') AND salt_applied_at IS NULL
ORDER BY provisioned_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ProvisionedVM
	for rows.Next() {
		var vm ProvisionedVM
		if err := rows.Scan(
			&vm.ID, &vm.VMID, &vm.Name, &vm.Node, &vm.TemplateID,
			&vm.CloudInitProfile, &vm.SaltProfile,
			&vm.SaltAppliedAt, &vm.CloudInitAppliedAt,
			&vm.Notes, &vm.ProvisionedAt,
			&vm.VMIP, &vm.VMType, &vm.LastStatus, &vm.LastSeenAt,
		); err != nil {
			return nil, err
		}
		out = append(out, vm)
	}
	return out, rows.Err()
}

func (d *DB) GetProvisionedVM(vmid int) (*ProvisionedVM, error) {
	var vm ProvisionedVM
	err := d.sql.QueryRow(`
SELECT id,vmid,name,node,template_id,cloud_init_profile,salt_profile,
       salt_applied_at,cloud_init_applied_at,notes,provisioned_at,
       coalesce(vm_ip,''),coalesce(vm_type,''),coalesce(last_status,''),last_seen_at
FROM provisioned_vms WHERE vmid=? ORDER BY provisioned_at DESC LIMIT 1`, vmid).
		Scan(
			&vm.ID, &vm.VMID, &vm.Name, &vm.Node, &vm.TemplateID,
			&vm.CloudInitProfile, &vm.SaltProfile,
			&vm.SaltAppliedAt, &vm.CloudInitAppliedAt,
			&vm.Notes, &vm.ProvisionedAt,
			&vm.VMIP, &vm.VMType, &vm.LastStatus, &vm.LastSeenAt,
		)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &vm, err
}
