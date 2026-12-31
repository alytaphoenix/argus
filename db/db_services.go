package db

import (
	"database/sql"
	"time"
)

// ── Services ─────────────────────────────────────────────────────────────────

// Service is a tracked network service.
type Service struct {
	ID        int64
	Name      string
	Node      string
	Host      string
	Port      int
	Scheme    string // "tcp", "http", "https"
	Notes     string
	Enabled   bool
	Tunnel    bool // expose publicly via the configured Cloudflare Tunnel
	SSO       bool // require single sign-on (forward-auth) via Traefik
	CreatedAt time.Time
}

// HealthCheck is one recorded result from a health check.
type HealthCheck struct {
	ID         int64
	ServiceID  int64
	Up         bool
	LatencyMs  int64
	StatusCode int
	TLSExpiry  *time.Time
	ErrorMsg   string
	CheckedAt  time.Time
}

func (d *DB) SaveService(s Service) (int64, error) {
	res, err := d.sql.Exec(`
INSERT INTO services (name, node, host, port, scheme, notes, enabled, created_at)
VALUES (?,?,?,?,?,?,?,?)`,
		s.Name, s.Node, s.Host, s.Port, s.Scheme, s.Notes, boolInt(s.Enabled), time.Now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (d *DB) DeleteService(id int64) error {
	_, err := d.sql.Exec(`DELETE FROM services WHERE id=?`, id)
	return err
}

// SetServiceTunnel flips the public-tunnel exposure flag for a service.
func (d *DB) SetServiceTunnel(id int64, tunnel bool) error {
	_, err := d.sql.Exec(`UPDATE services SET tunnel=? WHERE id=?`, boolInt(tunnel), id)
	return err
}

// UpdateServiceHost changes the backend host of a service (e.g. switching
// from a hostname to an IP so Traefik can reach it without DNS).
func (d *DB) UpdateServiceHost(id int64, host string) error {
	_, err := d.sql.Exec(`UPDATE services SET host=? WHERE id=?`, host, id)
	return err
}

// SetServiceSSO flips the single sign-on protection flag for a service.
func (d *DB) SetServiceSSO(id int64, sso bool) error {
	_, err := d.sql.Exec(`UPDATE services SET sso=? WHERE id=?`, boolInt(sso), id)
	return err
}

func (d *DB) Services() ([]Service, error) {
	rows, err := d.sql.Query(`
SELECT id,name,node,host,port,scheme,notes,enabled,tunnel,sso,created_at
FROM services ORDER BY node, name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Service
	for rows.Next() {
		var s Service
		var enabled, tunnel, sso int
		if err := rows.Scan(&s.ID, &s.Name, &s.Node, &s.Host, &s.Port,
			&s.Scheme, &s.Notes, &enabled, &tunnel, &sso, &s.CreatedAt); err != nil {
			return nil, err
		}
		s.Enabled = enabled == 1
		s.Tunnel = tunnel == 1
		s.SSO = sso == 1
		out = append(out, s)
	}
	return out, rows.Err()
}

// RecordHealthCheck persists one result and returns its row ID.
func (d *DB) RecordHealthCheck(hc HealthCheck) (int64, error) {
	res, err := d.sql.Exec(`
INSERT INTO service_health_checks (service_id, up, latency_ms, status_code, tls_expiry, error_msg, checked_at)
VALUES (?,?,?,?,?,?,?)`,
		hc.ServiceID, boolInt(hc.Up), hc.LatencyMs, hc.StatusCode,
		hc.TLSExpiry, hc.ErrorMsg, time.Now())
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// LatestHealthChecks returns the most recent check per service.
func (d *DB) LatestHealthChecks() (map[int64]HealthCheck, error) {
	rows, err := d.sql.Query(`
SELECT h.service_id, h.up, h.latency_ms, h.status_code, h.tls_expiry, h.error_msg, h.checked_at
FROM service_health_checks h
INNER JOIN (
    SELECT service_id, MAX(checked_at) AS max_at FROM service_health_checks GROUP BY service_id
) latest ON h.service_id=latest.service_id AND h.checked_at=latest.max_at`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[int64]HealthCheck)
	for rows.Next() {
		var hc HealthCheck
		var up int
		if err := rows.Scan(&hc.ServiceID, &up, &hc.LatencyMs, &hc.StatusCode,
			&hc.TLSExpiry, &hc.ErrorMsg, &hc.CheckedAt); err != nil {
			return nil, err
		}
		hc.Up = up == 1
		out[hc.ServiceID] = hc
	}
	return out, rows.Err()
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// ── Service hosts ─────────────────────────────────────────────────────────────

// ServiceHost tracks the management status of a service endpoint's host.
type ServiceHost struct {
	Host             string
	VMID             int
	Node             string
	Managed          bool   // true = managed mode (Salt + security agents)
	Registered       bool   // true = onboarded into argus
	ProvisionPending bool   // true = provision has been requested
	RegistrationType string // "managed" | "unmanaged"
	SaltApplied      bool
	WazuhEnrolled    bool
	DiscoveredPorts  string // JSON: [{port,service}, ...]
	Notes            string
	RegisteredAt     *time.Time
	LastDiscovered   *time.Time
}

func (d *DB) SaveServiceHost(h ServiceHost) error {
	_, err := d.sql.Exec(`
INSERT INTO service_hosts
    (host, vmid, node, managed, registered, provision_pending, registration_type,
     salt_applied, wazuh_enrolled, discovered_ports, notes, registered_at, last_discovered)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(host) DO UPDATE SET
    vmid=excluded.vmid, node=excluded.node,
    managed=excluded.managed, registered=excluded.registered,
    provision_pending=excluded.provision_pending,
    registration_type=excluded.registration_type,
    salt_applied=excluded.salt_applied, wazuh_enrolled=excluded.wazuh_enrolled,
    discovered_ports=excluded.discovered_ports, notes=excluded.notes,
    registered_at=excluded.registered_at, last_discovered=excluded.last_discovered`,
		h.Host, h.VMID, h.Node, boolInt(h.Managed), boolInt(h.Registered),
		boolInt(h.ProvisionPending), h.RegistrationType,
		boolInt(h.SaltApplied), boolInt(h.WazuhEnrolled),
		h.DiscoveredPorts, h.Notes, h.RegisteredAt, h.LastDiscovered)
	return err
}

func (d *DB) GetServiceHost(host string) (*ServiceHost, error) {
	var h ServiceHost
	var managed, registered, provPending, saltApplied, wazuhEnrolled int
	err := d.sql.QueryRow(`
SELECT host,vmid,node,managed,registered,provision_pending,registration_type,
       salt_applied,wazuh_enrolled,discovered_ports,notes,registered_at,last_discovered
FROM service_hosts WHERE host=?`, host).Scan(
		&h.Host, &h.VMID, &h.Node, &managed, &registered, &provPending,
		&h.RegistrationType, &saltApplied, &wazuhEnrolled,
		&h.DiscoveredPorts, &h.Notes, &h.RegisteredAt, &h.LastDiscovered)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	h.Managed = managed == 1
	h.Registered = registered == 1
	h.ProvisionPending = provPending == 1
	h.SaltApplied = saltApplied == 1
	h.WazuhEnrolled = wazuhEnrolled == 1
	return &h, nil
}

func (d *DB) ServiceHosts() (map[string]ServiceHost, error) {
	rows, err := d.sql.Query(`
SELECT host,vmid,node,managed,registered,provision_pending,registration_type,
       salt_applied,wazuh_enrolled,discovered_ports,notes,registered_at,last_discovered
FROM service_hosts ORDER BY host`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]ServiceHost)
	for rows.Next() {
		var h ServiceHost
		var managed, registered, provPending, saltApplied, wazuhEnrolled int
		if err := rows.Scan(
			&h.Host, &h.VMID, &h.Node, &managed, &registered, &provPending,
			&h.RegistrationType, &saltApplied, &wazuhEnrolled,
			&h.DiscoveredPorts, &h.Notes, &h.RegisteredAt, &h.LastDiscovered); err != nil {
			return nil, err
		}
		h.Managed = managed == 1
		h.Registered = registered == 1
		h.ProvisionPending = provPending == 1
		h.SaltApplied = saltApplied == 1
		h.WazuhEnrolled = wazuhEnrolled == 1
		out[h.Host] = h
	}
	return out, rows.Err()
}

// ProvisionedVMByIP looks for a provisioned VM whose vm_ip matches the given address.
func (d *DB) ProvisionedVMByIP(ip string) (*ProvisionedVM, error) {
	var vm ProvisionedVM
	err := d.sql.QueryRow(`
SELECT id,vmid,name,node,template_id,cloud_init_profile,salt_profile,
       salt_applied_at,cloud_init_applied_at,notes,provisioned_at,
       coalesce(vm_ip,''),coalesce(vm_type,''),coalesce(last_status,''),last_seen_at
FROM provisioned_vms WHERE vm_ip=? ORDER BY provisioned_at DESC LIMIT 1`, ip).Scan(
		&vm.ID, &vm.VMID, &vm.Name, &vm.Node, &vm.TemplateID,
		&vm.CloudInitProfile, &vm.SaltProfile,
		&vm.SaltAppliedAt, &vm.CloudInitAppliedAt,
		&vm.Notes, &vm.ProvisionedAt,
		&vm.VMIP, &vm.VMType, &vm.LastStatus, &vm.LastSeenAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return &vm, err
}

// UpdateDiscoveredPorts updates the discovered_ports and last_discovered fields for a service host.
// If the host row does not yet exist the update is a no-op (caller should SaveServiceHost first).
func (d *DB) UpdateDiscoveredPorts(host, ports string) error {
	now := time.Now()
	_, err := d.sql.Exec(
		`UPDATE service_hosts SET discovered_ports=?, last_discovered=? WHERE host=?`,
		ports, now, host)
	return err
}

// RecentBannedHosts returns the IPs/hostnames that have had a CrowdSec ban recorded in
// the security_events table within the last `hours` hours.
func (d *DB) RecentBannedHosts(hours int) ([]string, error) {
	cutoff := time.Now().Add(-time.Duration(hours) * time.Hour)
	rows, err := d.sql.Query(
		`SELECT DISTINCT target FROM security_events
         WHERE source='crowdsec' AND event_type='ban' AND recorded_at > ?
         ORDER BY target`, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var t string
		if err := rows.Scan(&t); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ── Service uptime ───────────────────────────────────────────────────────────

func (d *DB) RecordServiceUptime(serviceID int64, up bool) error {
	v := 0
	if up {
		v = 1
	}
	_, err := d.sql.Exec(`
INSERT INTO service_uptime_events (service_id, up, checked_at) VALUES (?,?,?)`,
		serviceID, v, time.Now())
	return err
}

// ServiceUptimePct returns the uptime percentage (0-1) for a service over the last 24h.
func (d *DB) ServiceUptimePct(serviceID int64) float64 {
	cutoff := time.Now().Add(-24 * time.Hour)
	var total, upCount int
	d.sql.QueryRow(`SELECT COUNT(*), SUM(up) FROM service_uptime_events WHERE service_id=? AND checked_at>?`,
		serviceID, cutoff).Scan(&total, &upCount) //nolint:errcheck
	if total == 0 {
		return -1 // no data
	}
	return float64(upCount) / float64(total)
}
