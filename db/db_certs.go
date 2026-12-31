package db

import (
	"time"
)

// ── Certificates ─────────────────────────────────────────────────────────────

// Certificate is a discovered TLS certificate.
type Certificate struct {
	ID          int64
	Host        string
	Port        int
	CommonName  string
	SANNames    string // space-separated
	Issuer      string
	Serial      string
	NotBefore   time.Time
	NotAfter    time.Time
	Fingerprint string
	LastSeenAt  time.Time
}

// DaysUntilExpiry returns days until the cert expires (negative = already expired).
func (c Certificate) DaysUntilExpiry() int {
	return int(time.Until(c.NotAfter).Hours() / 24)
}

// UpsertCertificate inserts or updates a discovered certificate.
func (d *DB) UpsertCertificate(c Certificate) error {
	_, err := d.sql.Exec(`
INSERT INTO certificates (host, port, common_name, san_names, issuer, serial,
                          not_before, not_after, fingerprint, last_seen_at)
VALUES (?,?,?,?,?,?,?,?,?,?)
ON CONFLICT(host, port) DO UPDATE SET
    common_name=excluded.common_name, san_names=excluded.san_names,
    issuer=excluded.issuer, serial=excluded.serial,
    not_before=excluded.not_before, not_after=excluded.not_after,
    fingerprint=excluded.fingerprint,
    last_seen_at=excluded.last_seen_at`,
		c.Host, c.Port, c.CommonName, c.SANNames, c.Issuer, c.Serial,
		c.NotBefore, c.NotAfter, c.Fingerprint, time.Now())
	return err
}

// Certificates returns all tracked certificates ordered by expiry.
func (d *DB) Certificates() ([]Certificate, error) {
	rows, err := d.sql.Query(`
SELECT id,host,port,common_name,san_names,issuer,serial,not_before,not_after,fingerprint,last_seen_at
FROM certificates ORDER BY not_after ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Certificate
	for rows.Next() {
		var c Certificate
		if err := rows.Scan(&c.ID, &c.Host, &c.Port, &c.CommonName, &c.SANNames,
			&c.Issuer, &c.Serial, &c.NotBefore, &c.NotAfter, &c.Fingerprint, &c.LastSeenAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ── DNS cache ─────────────────────────────────────────────────────────────────

// DNSCacheRecord is one cached DNS record from Technitium.
type DNSCacheRecord struct {
	ID       int64
	Zone     string
	Name     string
	Type     string
	Value    string
	TTL      int
	SyncedAt time.Time
}

// SyncDNSRecords replaces all cached records for a zone.
func (d *DB) SyncDNSRecords(zone string, records []DNSCacheRecord) error {
	tx, err := d.sql.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() //nolint:errcheck

	if _, err := tx.Exec(`DELETE FROM dns_records_cache WHERE zone=?`, zone); err != nil {
		return err
	}
	now := time.Now()
	for _, r := range records {
		if _, err := tx.Exec(`
INSERT OR IGNORE INTO dns_records_cache (zone, name, type, value, ttl, synced_at)
VALUES (?,?,?,?,?,?)`, r.Zone, r.Name, r.Type, r.Value, r.TTL, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// DNSRecordsByZone returns cached records for a zone.
func (d *DB) DNSRecordsByZone(zone string) ([]DNSCacheRecord, error) {
	rows, err := d.sql.Query(`
SELECT id,zone,name,type,value,ttl,synced_at FROM dns_records_cache
WHERE zone=? ORDER BY name, type`, zone)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DNSCacheRecord
	for rows.Next() {
		var r DNSCacheRecord
		if err := rows.Scan(&r.ID, &r.Zone, &r.Name, &r.Type, &r.Value, &r.TTL, &r.SyncedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DNSRecordsAll returns every cached DNS record across zones.
func (d *DB) DNSRecordsAll() ([]DNSCacheRecord, error) {
	rows, err := d.sql.Query(`
SELECT id,zone,name,type,value,ttl,synced_at FROM dns_records_cache
ORDER BY zone, name, type`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []DNSCacheRecord
	for rows.Next() {
		var r DNSCacheRecord
		if err := rows.Scan(&r.ID, &r.Zone, &r.Name, &r.Type, &r.Value, &r.TTL, &r.SyncedAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
