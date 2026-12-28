package db

import (
	"time"
)

// ── Node metrics history ─────────────────────────────────────────────────────

type NodeMetricsPoint struct {
	Node       string
	CPURatio   float64
	MemRatio   float64
	MemUsedMB  int64
	MemMaxMB   int64
	RecordedAt time.Time
}

func (d *DB) RecordNodeMetrics(node string, cpuRatio, memRatio float64, memUsedMB, memMaxMB int64) error {
	_, err := d.sql.Exec(`
INSERT INTO node_metrics_history (node, cpu_ratio, mem_ratio, mem_used_mb, mem_max_mb, recorded_at)
VALUES (?,?,?,?,?,?)`, node, cpuRatio, memRatio, memUsedMB, memMaxMB, time.Now())
	return err
}

// NodeMetricsHistory returns the last n CPU/mem samples for a node.
func (d *DB) NodeMetricsHistory(node string, n int) ([]NodeMetricsPoint, error) {
	rows, err := d.sql.Query(`
SELECT node, cpu_ratio, mem_ratio, mem_used_mb, mem_max_mb, recorded_at
FROM node_metrics_history WHERE node=?
ORDER BY recorded_at DESC LIMIT ?`, node, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NodeMetricsPoint
	for rows.Next() {
		var p NodeMetricsPoint
		if err := rows.Scan(&p.Node, &p.CPURatio, &p.MemRatio, &p.MemUsedMB, &p.MemMaxMB, &p.RecordedAt); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	// Return oldest-first for sparkline rendering
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out, rows.Err()
}

// PruneNodeMetrics deletes history older than maxAge.
func (d *DB) PruneNodeMetrics(maxAge time.Duration) error {
	cutoff := time.Now().Add(-maxAge)
	_, err := d.sql.Exec(`DELETE FROM node_metrics_history WHERE recorded_at < ?`, cutoff)
	return err
}
