// Package db provides a local SQLite store for tracking VM profiles and
// provisioning history. The database lives at ~/.config/argus/argus.db.
package db

import (
	"database/sql"
	"fmt"
	_ "modernc.org/sqlite"
	"os"
	"path/filepath"
)

// DB wraps a SQLite connection with all argus-specific queries.
type DB struct {
	sql *sql.DB
}

// Open opens (or creates) the argus database at the default per-user path.
func Open() (*DB, error) {
	path, err := defaultPath()
	if err != nil {
		return nil, err
	}
	return OpenPath(path)
}

// OpenPath opens (or creates) the argus database at an explicit path. It
// exists so tests and tools can use a temporary database instead of the
// per-user one Open picks.
func OpenPath(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	migrateLegacyDB(path)
	conn, err := sql.Open("sqlite", path+"?_journal=WAL&_timeout=5000")
	if err != nil {
		return nil, fmt.Errorf("open db: %w", err)
	}
	d := &DB{sql: conn}
	if err := d.migrate(); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	secureDBFiles(path)
	return d, nil
}

// secureDBFiles restricts the SQLite database and its WAL/SHM sidecars to the
// owner. The parent directory is already 0700, but making the files 0600 too
// keeps profile passwords/SSH keys unreadable if the directory permissions are
// ever loosened (e.g. by a backup or manual chmod).
func secureDBFiles(path string) {
	for _, p := range []string{path, path + "-wal", path + "-shm"} {
		if _, err := os.Stat(p); err == nil {
			_ = os.Chmod(p, 0o600)
		}
	}
}

func (d *DB) Close() error { return d.sql.Close() }

func defaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "argus", "argus.db"), nil
}

// legacyPath returns the pre-rename database location (~/.config/ratataskr/ratataskr.db).
func legacyPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "ratataskr", "ratataskr.db"), nil
}
