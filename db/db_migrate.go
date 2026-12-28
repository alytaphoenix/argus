package db

import (
	"os"
)

// migrateLegacyDB copies the SQLite file (plus WAL/SHM sidecars, if present)
// from the pre-rename location to path, if path doesn't exist yet. Best-effort;
// the old files are left in place.
func migrateLegacyDB(path string) {
	if _, err := os.Stat(path); err == nil {
		return
	}
	old, err := legacyPath()
	if err != nil {
		return
	}
	if _, err := os.Stat(old); err != nil {
		return
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		data, err := os.ReadFile(old + suffix)
		if err != nil {
			continue
		}
		_ = os.WriteFile(path+suffix, data, 0o600)
	}
}

func (d *DB) migrate() error {
	// v1 — original tables
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS cloud_init_profiles (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    name         TEXT NOT NULL UNIQUE,
    ci_user      TEXT,
    ci_password  TEXT,
    ci_ssh_key   TEXT,
    ci_ipconfig  TEXT,
    nameserver   TEXT,
    searchdomain TEXT,
    notes        TEXT,
    created_at   DATETIME NOT NULL,
    updated_at   DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS salt_profiles (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL UNIQUE,
    target     TEXT NOT NULL,
    states     TEXT NOT NULL,
    notes      TEXT,
    created_at DATETIME NOT NULL,
    updated_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS provisioned_vms (
    id                    INTEGER PRIMARY KEY AUTOINCREMENT,
    vmid                  INTEGER NOT NULL,
    name                  TEXT NOT NULL,
    node                  TEXT NOT NULL,
    template_id           INTEGER,
    cloud_init_profile    TEXT,
    salt_profile          TEXT,
    salt_applied_at       DATETIME,
    cloud_init_applied_at DATETIME,
    notes                 TEXT,
    provisioned_at        DATETIME NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_vms_vmid ON provisioned_vms(vmid);
CREATE INDEX IF NOT EXISTS idx_vms_node ON provisioned_vms(node);
`); err != nil {
		return err
	}

	// v2 — salt apply event log
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS salt_apply_events (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    minion       TEXT NOT NULL,
    states       TEXT NOT NULL,
    salt_profile TEXT,
    jid          TEXT,
    success      INTEGER NOT NULL DEFAULT 1,
    error_msg    TEXT,
    triggered_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_salt_events_minion ON salt_apply_events(minion);
CREATE INDEX IF NOT EXISTS idx_salt_events_at    ON salt_apply_events(triggered_at);
`); err != nil {
		return err
	}

	// v2 — new columns on provisioned_vms (ignore "duplicate column" errors)
	for _, stmt := range []string{
		`ALTER TABLE provisioned_vms ADD COLUMN vm_ip      TEXT`,
		`ALTER TABLE provisioned_vms ADD COLUMN vm_type    TEXT`,
		`ALTER TABLE provisioned_vms ADD COLUMN last_status TEXT`,
		`ALTER TABLE provisioned_vms ADD COLUMN last_seen_at DATETIME`,
	} {
		d.sql.Exec(stmt) //nolint:errcheck — harmless if column already exists
	}

	// v3 — nomad job tracking
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS nomad_job_snapshots (
    job_id       TEXT PRIMARY KEY,
    job_type     TEXT NOT NULL,
    status       TEXT NOT NULL,
    running      INTEGER NOT NULL DEFAULT 0,
    failed       INTEGER NOT NULL DEFAULT 0,
    lost         INTEGER NOT NULL DEFAULT 0,
    last_seen_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS nomad_job_events (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    job_id      TEXT NOT NULL,
    job_type    TEXT NOT NULL,
    event_type  TEXT NOT NULL,
    prev_status TEXT,
    new_status  TEXT NOT NULL,
    running     INTEGER NOT NULL DEFAULT 0,
    failed      INTEGER NOT NULL DEFAULT 0,
    lost        INTEGER NOT NULL DEFAULT 0,
    recorded_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_nomad_events_job ON nomad_job_events(job_id);
CREATE INDEX IF NOT EXISTS idx_nomad_events_at  ON nomad_job_events(recorded_at);
`); err != nil {
		return err
	}

	// v4 — services, health checks, DNS cache, certificates
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS services (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    name       TEXT NOT NULL,
    node       TEXT NOT NULL DEFAULT '',
    host       TEXT NOT NULL,
    port       INTEGER NOT NULL,
    scheme     TEXT NOT NULL DEFAULT 'tcp',
    notes      TEXT NOT NULL DEFAULT '',
    enabled    INTEGER NOT NULL DEFAULT 1,
    tunnel     INTEGER NOT NULL DEFAULT 0,
    sso        INTEGER NOT NULL DEFAULT 0,
    created_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_services_node ON services(node);

CREATE TABLE IF NOT EXISTS service_health_checks (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    service_id  INTEGER NOT NULL,
    up          INTEGER NOT NULL,
    latency_ms  INTEGER,
    status_code INTEGER,
    tls_expiry  DATETIME,
    error_msg   TEXT,
    checked_at  DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_health_service ON service_health_checks(service_id);
CREATE INDEX IF NOT EXISTS idx_health_at      ON service_health_checks(checked_at);

CREATE TABLE IF NOT EXISTS certificates (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    host         TEXT NOT NULL,
    port         INTEGER NOT NULL DEFAULT 443,
    common_name  TEXT NOT NULL DEFAULT '',
    san_names    TEXT NOT NULL DEFAULT '',
    issuer       TEXT NOT NULL DEFAULT '',
    serial       TEXT NOT NULL DEFAULT '',
    not_before   DATETIME NOT NULL,
    not_after    DATETIME NOT NULL,
    fingerprint  TEXT NOT NULL DEFAULT '',
    last_seen_at DATETIME NOT NULL,
    UNIQUE(host, port, fingerprint)
);
CREATE INDEX IF NOT EXISTS idx_certs_expiry ON certificates(not_after);

CREATE TABLE IF NOT EXISTS dns_records_cache (
    id        INTEGER PRIMARY KEY AUTOINCREMENT,
    zone      TEXT NOT NULL,
    name      TEXT NOT NULL,
    type      TEXT NOT NULL,
    value     TEXT NOT NULL,
    ttl       INTEGER NOT NULL DEFAULT 300,
    synced_at DATETIME NOT NULL,
    UNIQUE(zone, name, type, value)
);
CREATE INDEX IF NOT EXISTS idx_dns_zone ON dns_records_cache(zone);
`); err != nil {
		return err
	}

	// v5 — VM resize/right-sizing history
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS vm_resize_events (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    vmid        INTEGER NOT NULL,
    node        TEXT NOT NULL,
    vm_type     TEXT NOT NULL,
    field       TEXT NOT NULL,   -- "cpu", "memory", "disk"
    old_value   TEXT NOT NULL,
    new_value   TEXT NOT NULL,
    reason      TEXT NOT NULL DEFAULT 'manual', -- "manual" or "recommended"
    applied_at  DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_resize_vmid ON vm_resize_events(vmid);
CREATE INDEX IF NOT EXISTS idx_resize_at   ON vm_resize_events(applied_at);
`); err != nil {
		return err
	}

	// v6 — PXE provisioning + security monitoring
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS pxe_profiles (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    kernel_url  TEXT NOT NULL,
    initrd_urls TEXT NOT NULL DEFAULT '',
    kernel_args TEXT NOT NULL DEFAULT '',
    template    TEXT NOT NULL DEFAULT '',
    created_at  DATETIME NOT NULL,
    updated_at  DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS pxe_groups (
    id          TEXT PRIMARY KEY,
    name        TEXT NOT NULL,
    profile_id  TEXT NOT NULL,
    mac_address TEXT NOT NULL DEFAULT '',
    selector    TEXT NOT NULL DEFAULT '',
    metadata    TEXT NOT NULL DEFAULT '',
    created_at  DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS pxe_boot_events (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    mac_address TEXT NOT NULL DEFAULT '',
    ip_address  TEXT NOT NULL DEFAULT '',
    profile_id  TEXT NOT NULL,
    group_id    TEXT NOT NULL DEFAULT '',
    hostname    TEXT NOT NULL DEFAULT '',
    booted_at   DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_pxe_boot_mac ON pxe_boot_events(mac_address);
CREATE INDEX IF NOT EXISTS idx_pxe_boot_at  ON pxe_boot_events(booted_at);

CREATE TABLE IF NOT EXISTS security_events (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    source      TEXT NOT NULL,
    event_type  TEXT NOT NULL,
    severity    TEXT NOT NULL DEFAULT 'low',
    description TEXT NOT NULL,
    target      TEXT NOT NULL DEFAULT '',
    raw_data    TEXT NOT NULL DEFAULT '',
    recorded_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_sec_events_at  ON security_events(recorded_at);
CREATE INDEX IF NOT EXISTS idx_sec_events_src ON security_events(source);
`); err != nil {
		return err
	}

	// v8 — service host registration (provision / managed / unmanaged)
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS service_hosts (
    host              TEXT PRIMARY KEY,
    vmid              INTEGER NOT NULL DEFAULT 0,   -- Proxmox VMID if known
    node              TEXT NOT NULL DEFAULT '',     -- Proxmox node name if known
    managed           INTEGER NOT NULL DEFAULT 0,   -- 1 = managed, 0 = unmanaged
    registered        INTEGER NOT NULL DEFAULT 0,   -- 1 = registered
    provision_pending INTEGER NOT NULL DEFAULT 0,   -- 1 = provision requested, not complete
    registration_type TEXT NOT NULL DEFAULT '',     -- "managed" | "unmanaged" | ""
    salt_applied      INTEGER NOT NULL DEFAULT 0,
    wazuh_enrolled    INTEGER NOT NULL DEFAULT 0,
    discovered_ports  TEXT NOT NULL DEFAULT '',     -- JSON: [{port,service}, ...]
    notes             TEXT NOT NULL DEFAULT '',
    registered_at     DATETIME,
    last_discovered   DATETIME
);
CREATE INDEX IF NOT EXISTS idx_svc_hosts_vmid ON service_hosts(vmid);
`); err != nil {
		return err
	}

	// v7 — per-node SSH credentials + security scan results
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS node_ssh_credentials (
    node        TEXT PRIMARY KEY,
    ssh_user    TEXT NOT NULL DEFAULT 'root',
    keyring_key TEXT NOT NULL   -- actual password stored in macOS Keychain under this key
);

CREATE TABLE IF NOT EXISTS scan_results (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    target      TEXT NOT NULL,
    node        TEXT NOT NULL DEFAULT '',
    vmid        INTEGER NOT NULL DEFAULT 0,
    scan_type   TEXT NOT NULL,   -- "port", "vm_firewall"
    check_name  TEXT NOT NULL,
    status      TEXT NOT NULL,   -- "pass", "warn", "fail", "info"
    severity    TEXT NOT NULL DEFAULT 'info',
    detail      TEXT NOT NULL DEFAULT '',
    remediation TEXT NOT NULL DEFAULT '',
    rem_action  TEXT NOT NULL DEFAULT '',  -- programmatic action type
    remediated  INTEGER NOT NULL DEFAULT 0,
    scanned_at  DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_scan_target ON scan_results(target);
CREATE INDEX IF NOT EXISTS idx_scan_at     ON scan_results(scanned_at);
`); err != nil {
		return err
	}

	// v9 — app-wide configurable settings
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS app_settings (
    key         TEXT PRIMARY KEY,
    value       TEXT NOT NULL DEFAULT '',
    description TEXT NOT NULL DEFAULT '',
    updated_at  DATETIME NOT NULL
);
`); err != nil {
		return err
	}

	// Seed default settings (only inserts if key doesn't exist).
	if err := d.seedDefaultSettings(); err != nil {
		return err
	}

	// v11 — node metrics history for sparklines + trend charts
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS node_metrics_history (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    node        TEXT NOT NULL,
    cpu_ratio   REAL NOT NULL DEFAULT 0,
    mem_ratio   REAL NOT NULL DEFAULT 0,
    mem_used_mb INTEGER NOT NULL DEFAULT 0,
    mem_max_mb  INTEGER NOT NULL DEFAULT 0,
    recorded_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_node_metrics_node ON node_metrics_history(node);
CREATE INDEX IF NOT EXISTS idx_node_metrics_at   ON node_metrics_history(recorded_at);
`); err != nil {
		return err
	}

	// v12 — service uptime tracking
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS service_uptime_events (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    service_id INTEGER NOT NULL,
    up         INTEGER NOT NULL,
    checked_at DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_uptime_svc ON service_uptime_events(service_id);
CREATE INDEX IF NOT EXISTS idx_uptime_at  ON service_uptime_events(checked_at);
`); err != nil {
		return err
	}

	// v13 — runbook executor
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS runbooks (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL UNIQUE,
    description TEXT NOT NULL DEFAULT '',
    steps_json  TEXT NOT NULL DEFAULT '[]',
    created_at  DATETIME NOT NULL,
    updated_at  DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS runbook_runs (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    runbook_id  INTEGER NOT NULL,
    status      TEXT NOT NULL DEFAULT 'pending',
    output      TEXT NOT NULL DEFAULT '',
    started_at  DATETIME,
    done_at     DATETIME,
    created_at  DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_runbook_runs_book ON runbook_runs(runbook_id);
`); err != nil {
		return err
	}

	// v14 — alert routing rules
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS alert_routes (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    name         TEXT NOT NULL,
    source       TEXT NOT NULL DEFAULT '',
    severity     TEXT NOT NULL DEFAULT '',
    webhook_url  TEXT NOT NULL DEFAULT '',
    enabled      INTEGER NOT NULL DEFAULT 1,
    last_fired   DATETIME,
    created_at   DATETIME NOT NULL
);
`); err != nil {
		return err
	}

	// v15 — VM lifecycle policies
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS vm_lifecycle_policies (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    name        TEXT NOT NULL,
    tag         TEXT NOT NULL DEFAULT '',
    action      TEXT NOT NULL DEFAULT 'stop',
    idle_hours  INTEGER NOT NULL DEFAULT 168,
    enabled     INTEGER NOT NULL DEFAULT 1,
    last_run    DATETIME,
    created_at  DATETIME NOT NULL
);
`); err != nil {
		return err
	}

	// v10 — cluster maintenance schedules and run history
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS maintenance_schedules (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    name         TEXT NOT NULL DEFAULT 'Cluster Maintenance',
    run_at       DATETIME,            -- NULL = manual / run-now trigger
    repeat       TEXT NOT NULL DEFAULT '',  -- 'weekly','monthly','' = once
    node_order   TEXT NOT NULL DEFAULT '', -- JSON array of node names in order
    task_flags   TEXT NOT NULL DEFAULT '', -- JSON: {os_updates,pkg_updates,proxmox_upgrade,reboot}
    ha_aware     INTEGER NOT NULL DEFAULT 1,  -- 1 = evacuate VMs before rebooting HA nodes
    enabled      INTEGER NOT NULL DEFAULT 1,
    created_at   DATETIME NOT NULL,
    updated_at   DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS maintenance_runs (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    schedule_id     INTEGER,           -- FK to maintenance_schedules (0 = ad-hoc)
    name            TEXT NOT NULL DEFAULT 'Maintenance Run',
    status          TEXT NOT NULL DEFAULT 'pending', -- pending|running|done|failed|cancelled
    node_order      TEXT NOT NULL DEFAULT '',        -- snapshot at run time
    task_flags      TEXT NOT NULL DEFAULT '',
    ha_aware        INTEGER NOT NULL DEFAULT 1,
    started_at      DATETIME,
    completed_at    DATETIME,
    created_at      DATETIME NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_maint_run_sched ON maintenance_runs(schedule_id);
CREATE INDEX IF NOT EXISTS idx_maint_run_at    ON maintenance_runs(started_at);

CREATE TABLE IF NOT EXISTS maintenance_run_steps (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    run_id     INTEGER NOT NULL,
    node       TEXT NOT NULL,
    task       TEXT NOT NULL,   -- 'evacuate','os_update','pkg_update','proxmox_upgrade','reboot','unevacuate'
    status     TEXT NOT NULL DEFAULT 'pending',  -- pending|running|done|skipped|failed
    output     TEXT NOT NULL DEFAULT '',
    started_at DATETIME,
    done_at    DATETIME
);
CREATE INDEX IF NOT EXISTS idx_maint_steps_run ON maintenance_run_steps(run_id);
`); err != nil {
		return err
	}

	// v16 — rebuild certificates table with UNIQUE(host, port) so fingerprint
	// format changes across upgrades don't cause duplicate rows. Guarded by
	// PRAGMA user_version and wrapped in a transaction: the rebuild drops and
	// renames tables, so it must run exactly once and never partially.
	var schemaVersion int
	if err := d.sql.QueryRow(`PRAGMA user_version`).Scan(&schemaVersion); err != nil {
		return err
	}
	if schemaVersion < 16 {
		tx, err := d.sql.Begin()
		if err != nil {
			return err
		}
		defer tx.Rollback() //nolint:errcheck
		if _, err := tx.Exec(`
CREATE TABLE IF NOT EXISTS certificates_new (
    id           INTEGER PRIMARY KEY AUTOINCREMENT,
    host         TEXT NOT NULL,
    port         INTEGER NOT NULL DEFAULT 443,
    common_name  TEXT NOT NULL DEFAULT '',
    san_names    TEXT NOT NULL DEFAULT '',
    issuer       TEXT NOT NULL DEFAULT '',
    serial       TEXT NOT NULL DEFAULT '',
    not_before   DATETIME,
    not_after    DATETIME,
    fingerprint  TEXT NOT NULL DEFAULT '',
    last_seen_at DATETIME,
    UNIQUE(host, port)
);
INSERT OR REPLACE INTO certificates_new
    (host, port, common_name, san_names, issuer, serial,
     not_before, not_after, fingerprint, last_seen_at)
    SELECT host, port, common_name, san_names, issuer, serial,
           not_before, not_after, fingerprint, last_seen_at
    FROM certificates
    GROUP BY host, port;
DROP TABLE IF EXISTS certificates;
ALTER TABLE certificates_new RENAME TO certificates;
CREATE INDEX IF NOT EXISTS idx_certs_expiry ON certificates(not_after);
PRAGMA user_version = 16;
`); err != nil {
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
	}

	// v17 — per-profile pillar YAML + cluster-wide shared pillar table
	d.sql.Exec(`ALTER TABLE salt_profiles ADD COLUMN pillar_yaml TEXT NOT NULL DEFAULT ''`) //nolint:errcheck
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS cluster_pillar (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL DEFAULT '',
    source     TEXT NOT NULL DEFAULT '',
    updated_at DATETIME NOT NULL
);
`); err != nil {
		return err
	}

	// v18 — bootstrap platform state and formula registry tracking.
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS formula_installations (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    formula_id    TEXT NOT NULL,
    target        TEXT NOT NULL,
    state         TEXT NOT NULL DEFAULT '',
    version       TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT '',
    pillar_json   TEXT NOT NULL DEFAULT '{}',
    error         TEXT NOT NULL DEFAULT '',
    applied_at    DATETIME NOT NULL,
    updated_at    DATETIME NOT NULL,
    UNIQUE(formula_id, target)
);

CREATE TABLE IF NOT EXISTS bootstrap_runs (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    host          TEXT NOT NULL,
    mode          TEXT NOT NULL,
    status        TEXT NOT NULL,
    plan_json     TEXT NOT NULL DEFAULT '',
    log           TEXT NOT NULL DEFAULT '',
    error         TEXT NOT NULL DEFAULT '',
    started_at    DATETIME NOT NULL,
    finished_at   DATETIME
);

CREATE TABLE IF NOT EXISTS platform_profiles (
    host            TEXT PRIMARY KEY,
    salt_master_id  TEXT NOT NULL DEFAULT '',
    salt_api_url    TEXT NOT NULL DEFAULT '',
    salt_api_user   TEXT NOT NULL DEFAULT '',
    salt_version    TEXT NOT NULL DEFAULT '',
    status          TEXT NOT NULL DEFAULT '',
    details_json    TEXT NOT NULL DEFAULT '{}',
    last_checked    DATETIME NOT NULL
);
`); err != nil {
		return err
	}

	// v19 — per-service Cloudflare Tunnel exposure flag (ignore "duplicate column")
	d.sql.Exec(`ALTER TABLE services ADD COLUMN tunnel INTEGER NOT NULL DEFAULT 0`) //nolint:errcheck

	// v20 — IPAM: subnets + IP assignments
	if _, err := d.sql.Exec(`
CREATE TABLE IF NOT EXISTS subnets (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    cidr       TEXT NOT NULL UNIQUE,
    name       TEXT NOT NULL DEFAULT '',
    vlan       INTEGER NOT NULL DEFAULT 0,
    notes      TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS ip_assignments (
    id         INTEGER PRIMARY KEY AUTOINCREMENT,
    ip         TEXT NOT NULL UNIQUE,
    hostname   TEXT NOT NULL DEFAULT '',
    notes      TEXT NOT NULL DEFAULT '',
    created_at DATETIME NOT NULL
);
`); err != nil {
		return err
	}

	// v21 — per-service SSO (forward-auth) protection flag
	d.sql.Exec(`ALTER TABLE services ADD COLUMN sso INTEGER NOT NULL DEFAULT 0`) //nolint:errcheck

	return nil
}
