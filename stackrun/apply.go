// Package stackrun orchestrates applying a stack definition to its target:
// planning, provisioning the guest a [provision] block declares, applying the
// Salt state, recording the run, and registering the published endpoints in
// the local service registry. The CLI (argus stack apply) and the TUI "new
// service" wizard both drive this one path so the two can never drift apart.
package stackrun

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/alytaphoenix/argus/bootstrap"
	"github.com/alytaphoenix/argus/config"
	"github.com/alytaphoenix/argus/db"
	"github.com/alytaphoenix/argus/stack"
)

// Options configures one Apply call.
type Options struct {
	Manager  *bootstrap.Manager        // built with a registry that contains the stack
	Config   *config.Config            // used for [defaults] fallbacks and the domain
	Database *db.DB                    // optional; records the run and registers services
	Host     string                    // recorded on the bootstrap run row
	DryRun   bool                      // plan and describe only; never changes a host
	Log      func(line string)         // optional progress sink; nil discards lines
	PlanHook func(plan bootstrap.Plan) // optional; runs after planning, before any change
}

// Result reports what Apply accomplished.
type Result struct {
	Plan         bootstrap.Plan
	ProvisionLog []string
	Run          bootstrap.Run
	RunID        int64
	DryRunLine   string // set on a dry run that would provision a guest
}

// Apply plans and applies one stack definition. On a dry run it returns after
// planning, with DryRunLine describing any guest that would be provisioned.
// Otherwise it provisions the target when the definition declares [provision]
// (a no-op when the minion key is already accepted), applies the Salt state,
// records the run, and registers the stack's published endpoints.
func Apply(ctx context.Context, def stack.Definition, opts Options) (*Result, error) {
	log := opts.Log
	if log == nil {
		log = func(string) {}
	}
	mgr := opts.Manager
	if mgr == nil {
		return nil, fmt.Errorf("stackrun: bootstrap manager is not configured")
	}
	mgr.DryRun = opts.DryRun

	name := def.Name
	f, ok := mgr.Registry.Get(name)
	if !ok || !f.IsStack() {
		return nil, fmt.Errorf("stackrun: registry has no stack %q", name)
	}
	if f.TargetMinion == "" {
		return nil, fmt.Errorf("stackrun: %q has no target minion", name)
	}

	plan, err := mgr.Plan(ctx, []string{name})
	if err != nil {
		return nil, fmt.Errorf("stackrun plan: %w", err)
	}
	res := &Result{Plan: plan}
	if opts.PlanHook != nil {
		opts.PlanHook(plan)
	}
	if opts.DryRun {
		line, err := ProvisionDryRun(ctx, mgr, def)
		if err != nil {
			return res, err
		}
		res.DryRunLine = line
		return res, nil
	}

	// A stack with a [provision] block creates its own minion first. This is
	// skipped when the target key is already accepted (idempotent re-apply).
	provisionLog, err := EnsureTarget(ctx, mgr, opts.Config, def, opts.Database)
	res.ProvisionLog = provisionLog
	for _, line := range provisionLog {
		log(line)
	}
	if err != nil {
		return res, err
	}

	var runID int64
	if opts.Database != nil {
		runID, _ = opts.Database.SaveBootstrapRun(db.BootstrapRun{
			Host: opts.Host, Mode: "stack", Status: "running", StartedAt: time.Now(),
		})
		res.RunID = runID
	}
	run, err := mgr.Apply(ctx, []string{name})
	res.Run = run
	for _, line := range run.Log {
		log(line)
	}
	if err != nil {
		if opts.Database != nil && runID != 0 {
			_ = opts.Database.UpdateBootstrapRun(runID, "failed", "", err.Error())
		}
		return res, err
	}
	if opts.Database != nil {
		if runID != 0 {
			all := append(append([]string{}, provisionLog...), run.Log...)
			_ = opts.Database.UpdateBootstrapRun(runID, "success", strings.Join(all, "\n"), "")
		}
		for _, applied := range run.AppliedTargets {
			_ = opts.Database.SaveFormulaInstallation(db.FormulaInstallation{
				FormulaID: name, Target: applied.Target, State: applied.State,
				Version: f.Version, Status: "applied", AppliedAt: time.Now(),
			})
		}
		domain := ""
		if opts.Config != nil {
			domain = opts.Config.Globals.Domain
		}
		RegisterServices(opts.Database, &def, domain)
	}
	return res, nil
}
