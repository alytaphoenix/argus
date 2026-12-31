package db

import (
	"fmt"
	"time"
)

// ── App settings ─────────────────────────────────────────────────────────────

// AppSetting is a single key-value configuration entry.
type AppSetting struct {
	Key         string
	Value       string
	Description string
	UpdatedAt   time.Time
}

// AppSettings is a parsed view of the most-used settings, ready for use in commands.
type AppSettings struct {
	WazuhCriticalLevel     int
	WazuhHighLevel         int
	WazuhMediumLevel       int
	ScanTimeoutMs          int
	ScanExtraPorts         string // comma-separated extra ports, empty = none
	BanLookbackHours       int
	HealthCheckTimeoutS    int
	MaintenanceRebootWaitS int
}

var defaultSettings = []struct {
	key, value, desc string
}{
	{"wazuh.critical_level", "12", "Wazuh rule level threshold for critical severity"},
	{"wazuh.high_level", "10", "Wazuh rule level threshold for high severity"},
	{"wazuh.medium_level", "7", "Wazuh rule level threshold for medium severity"},
	{"scan.timeout_ms", "600", "Port scan TCP connect timeout (milliseconds)"},
	{"scan.extra_ports", "", "Additional ports to scan (comma-separated, e.g. 8080,8443)"},
	{"services.ban_lookback_hours", "48", "Hours to look back when checking CrowdSec bans"},
	{"services.healthcheck_timeout_s", "15", "HTTP/TCP health check timeout (seconds)"},
	{"maintenance.reboot_wait_s", "30", "Seconds to wait after a node reboot before polling for it to come back"},
}

func (d *DB) seedDefaultSettings() error {
	for _, s := range defaultSettings {
		_, err := d.sql.Exec(`
INSERT INTO app_settings (key, value, description, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT(key) DO NOTHING`,
			s.key, s.value, s.desc, time.Now())
		if err != nil {
			return err
		}
	}
	return nil
}

// GetSetting returns the stored value for key, or defaultVal if not found.
func (d *DB) GetSetting(key, defaultVal string) string {
	var val string
	err := d.sql.QueryRow(`SELECT value FROM app_settings WHERE key=?`, key).Scan(&val)
	if err != nil {
		return defaultVal
	}
	return val
}

// SetSetting persists a setting value, inserting the key if it doesn't exist yet.
func (d *DB) SetSetting(key, value string) error {
	_, err := d.sql.Exec(`
INSERT INTO app_settings(key, value, description, updated_at) VALUES(?, ?, '', ?)
ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`,
		key, value, time.Now())
	return err
}

// AllSettings returns all settings ordered by key.
func (d *DB) AllSettings() ([]AppSetting, error) {
	rows, err := d.sql.Query(`SELECT key, value, description, updated_at FROM app_settings ORDER BY key`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AppSetting
	for rows.Next() {
		var s AppSetting
		if err := rows.Scan(&s.Key, &s.Value, &s.Description, &s.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, rows.Err()
}

// LoadAppSettings reads all settings from DB and returns a parsed AppSettings struct.
func (d *DB) LoadAppSettings() AppSettings {
	parseIntOr := func(key string, def int) int {
		v := d.GetSetting(key, "")
		if v == "" {
			return def
		}
		var n int
		if _, err := fmt.Sscanf(v, "%d", &n); err != nil {
			return def
		}
		return n
	}
	return AppSettings{
		WazuhCriticalLevel:     parseIntOr("wazuh.critical_level", 12),
		WazuhHighLevel:         parseIntOr("wazuh.high_level", 10),
		WazuhMediumLevel:       parseIntOr("wazuh.medium_level", 7),
		ScanTimeoutMs:          parseIntOr("scan.timeout_ms", 600),
		ScanExtraPorts:         d.GetSetting("scan.extra_ports", ""),
		BanLookbackHours:       parseIntOr("services.ban_lookback_hours", 48),
		HealthCheckTimeoutS:    parseIntOr("services.healthcheck_timeout_s", 15),
		MaintenanceRebootWaitS: parseIntOr("maintenance.reboot_wait_s", 30),
	}
}
