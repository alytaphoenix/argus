// Package maintenance implements the maintenance-run execution engine:
// HA evacuation, OS/package updates, Proxmox upgrades, and reboots across
// an ordered node list. It is deliberately free of UI dependencies so the
// engine can be tested and reused outside the TUI (the Maintenance screen
// and the app-level scheduler both drive it).
package maintenance

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/alytaphoenix/argus/api"
	"github.com/alytaphoenix/argus/db"
)

// RunDoneMsg reports the outcome of a maintenance run.
type RunDoneMsg struct {
	RunID int64
	Err   error
}

// sleepCtx sleeps for d or until ctx is cancelled, whichever comes first.
func sleepCtx(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// waitForEvacuation polls HA resources until none remain on node (or timeout).
func waitForEvacuation(ctx context.Context, proxmox *api.Client, node string, timeout time.Duration) (int, error) {
	deadline := time.Now().Add(timeout)
	remaining := 0
	for {
		ha, err := proxmox.HAResources(ctx)
		if err == nil {
			remaining = 0
			for _, r := range ha {
				if r.Node == node && r.State != "stopped" {
					remaining++
				}
			}
			if remaining == 0 {
				return 0, nil
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return remaining, fmt.Errorf("%d HA resource(s) still on %s after %s", remaining, node, timeout)
		}
		sleepCtx(ctx, 10*time.Second)
	}
}

// waitForSaltJob polls a Salt async job until it returns (or timeout).
func waitForSaltJob(ctx context.Context, salt *api.SaltClient, jid string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		done, success, failed, err := salt.JobResult(ctx, jid)
		if err == nil && done {
			if !success {
				return fmt.Errorf("failed states: %s", strings.Join(failed, ", "))
			}
			return nil
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("job %s did not complete within %s", jid, timeout)
		}
		sleepCtx(ctx, 5*time.Second)
	}
}

// waitForNodeOnline polls the cluster until node reports online status (or timeout).
func waitForNodeOnline(ctx context.Context, proxmox *api.Client, node string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		nodes, err := proxmox.Nodes(ctx)
		if err == nil {
			for _, n := range nodes {
				if n.Name == node && n.Status == "online" {
					return nil
				}
			}
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			return fmt.Errorf("node %s not back online within %s", node, timeout)
		}
		sleepCtx(ctx, 10*time.Second)
	}
}

// runMaintenance executes a maintenance run synchronously. It is shared by the
// Maintenance screen and the app-level scheduler. Steps wait for completion
// before advancing: evacuation is polled until VMs have moved, Salt updates are
// polled until the job returns, and reboots are polled until the node is back
// online. A failed step skips the remaining steps for that node and marks the
// whole run failed.
func Run(proxmox *api.Client, salt *api.SaltClient, database *db.DB,
	runID int64, nodeOrder []string, taskFlags db.MaintenanceTaskFlags, haAware bool) RunDoneMsg {

	if database == nil {
		return RunDoneMsg{RunID: runID, Err: fmt.Errorf("no database")}
	}
	if err := database.StartMaintenanceRun(runID); err != nil {
		return RunDoneMsg{RunID: runID, Err: err}
	}

	rebootWait := time.Duration(database.LoadAppSettings().MaintenanceRebootWaitS) * time.Second
	if rebootWait <= 0 {
		rebootWait = 30 * time.Second
	}

	// Build ordered step list
	var steps []db.MaintenanceRunStep
	for _, node := range nodeOrder {
		if haAware {
			steps = append(steps, db.MaintenanceRunStep{RunID: runID, Node: node, Task: "evacuate", Status: "pending"})
		}
		if taskFlags.OSUpdates || taskFlags.PkgUpdates {
			steps = append(steps, db.MaintenanceRunStep{RunID: runID, Node: node, Task: "os_update", Status: "pending"})
		}
		if taskFlags.ProxmoxUpgrade {
			steps = append(steps, db.MaintenanceRunStep{RunID: runID, Node: node, Task: "proxmox_upgrade", Status: "pending"})
		}
		if taskFlags.Reboot {
			steps = append(steps, db.MaintenanceRunStep{RunID: runID, Node: node, Task: "reboot", Status: "pending"})
		}
		if haAware {
			steps = append(steps, db.MaintenanceRunStep{RunID: runID, Node: node, Task: "unevacuate", Status: "pending"})
		}
	}

	if err := database.CreateMaintenanceSteps(runID, steps); err != nil {
		now := time.Now()
		_ = database.UpdateMaintenanceRunStatus(runID, "failed", &now)
		return RunDoneMsg{RunID: runID, Err: err}
	}

	// Reload steps with IDs
	steps, err := database.MaintenanceRunSteps(runID)
	if err != nil {
		return RunDoneMsg{RunID: runID, Err: err}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Hour)
	defer cancel()

	anyFailed := false
	skipNode := "" // node whose remaining steps are skipped after a failure

	for _, step := range steps {
		if step.Node == skipNode {
			_ = database.UpdateMaintenanceStep(step.ID, "skipped", "skipped after earlier failure on this node")
			continue
		}
		skipNode = ""
		_ = database.UpdateMaintenanceStep(step.ID, "running", "")

		var output string
		var stepErr error

		switch step.Task {
		case "evacuate":
			if proxmox != nil {
				ha, _ := proxmox.HAResources(ctx)
				onNode := 0
				for _, r := range ha {
					if r.Node == step.Node {
						onNode++
					}
				}
				errs := proxmox.MigrateHAResourcesOffNode(ctx, step.Node, ha)
				if len(errs) > 0 {
					stepErr = fmt.Errorf("evacuate: %d migration error(s): %v", len(errs), errs[0])
				} else if onNode > 0 {
					if _, err := waitForEvacuation(ctx, proxmox, step.Node, 15*time.Minute); err != nil {
						stepErr = err
					} else {
						output = fmt.Sprintf("evacuated %d HA resource(s)", onNode)
					}
				} else {
					output = "no HA resources on node"
				}
			} else {
				output = "skipped (no Proxmox client)"
			}

		case "os_update":
			// Try Salt first, fall back to Proxmox APT API
			if salt != nil {
				jid, err := salt.ApplyState(ctx, step.Node, "system.update")
				if err != nil {
					// Fall back to Proxmox APT
					output = fmt.Sprintf("salt: %v; trying proxmox apt…", err)
					if proxmox != nil {
						upid, err := proxmox.NodeAPTUpdate(ctx, step.Node)
						if err != nil {
							stepErr = err
						} else if upid != "" {
							exit, _ := proxmox.WaitForTask(ctx, step.Node, upid)
							output += fmt.Sprintf(" apt: %s", exit)
							if exit != "OK" {
								stepErr = fmt.Errorf("apt task: %s", exit)
							}
						}
					}
				} else if err := waitForSaltJob(ctx, salt, jid, 30*time.Minute); err != nil {
					stepErr = fmt.Errorf("salt job %s: %w", jid, err)
				} else {
					output = "salt state.apply completed (jid=" + jid + ")"
				}
			} else if proxmox != nil {
				upid, err := proxmox.NodeAPTUpdate(ctx, step.Node)
				if err != nil {
					stepErr = err
				} else if upid != "" {
					exit, _ := proxmox.WaitForTask(ctx, step.Node, upid)
					output = "apt: " + exit
					if exit != "OK" {
						stepErr = fmt.Errorf("apt task: %s", exit)
					}
				} else {
					output = "apt update triggered"
				}
			} else {
				output = "skipped (no salt or proxmox client)"
			}

		case "proxmox_upgrade":
			if proxmox != nil {
				upid, err := proxmox.NodeAPTUpdate(ctx, step.Node)
				if err != nil {
					stepErr = err
				} else if upid != "" {
					exit, _ := proxmox.WaitForTask(ctx, step.Node, upid)
					output = "pve-upgrade: " + exit
					if exit != "OK" {
						stepErr = fmt.Errorf("pve-upgrade task: %s", exit)
					}
				} else {
					output = "proxmox upgrade triggered"
				}
			} else {
				output = "skipped (no proxmox client)"
			}

		case "reboot":
			if proxmox != nil {
				if err := proxmox.NodeReboot(ctx, step.Node); err != nil {
					stepErr = err
				} else {
					sleepCtx(ctx, rebootWait)
					if err := waitForNodeOnline(ctx, proxmox, step.Node, 15*time.Minute); err != nil {
						stepErr = err
					} else {
						output = "rebooted and back online"
					}
				}
			} else {
				output = "skipped (no proxmox client)"
			}

		case "unevacuate":
			// HA resources migrate back automatically once the node is online.
			output = "node available; HA resources will re-balance automatically"
		}

		status := "done"
		if stepErr != nil {
			status = "failed"
			anyFailed = true
			skipNode = step.Node
			if output != "" {
				output += "; "
			}
			output += stepErr.Error()
		}
		_ = database.UpdateMaintenanceStep(step.ID, status, output)
	}

	now := time.Now()
	finalStatus := "done"
	if anyFailed {
		finalStatus = "failed"
	}
	_ = database.UpdateMaintenanceRunStatus(runID, finalStatus, &now)
	if anyFailed {
		return RunDoneMsg{RunID: runID, Err: fmt.Errorf("one or more steps failed — see run steps")}
	}
	return RunDoneMsg{RunID: runID}
}
