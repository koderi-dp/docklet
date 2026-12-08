package services

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync/atomic"

	"docklet/internal/model"
	"docklet/internal/ops"
	"docklet/internal/wslsetup"
)

const (
	kindWSLSetup = "wsl.setup"
	// kindWSLTools is a run that leaves the distribution stage out: the Windows side of an engine that exists.
	kindWSLTools = "wsl.setup-windows"
)

var (
	// setupRunning guards against two setups at once: they would install the same things.
	setupRunning atomic.Bool
	// wslRebootPending is set once WSL was installed by this process. A restart of
	// Windows ends the process, which clears it.
	wslRebootPending atomic.Bool

	setupStageIDs = []string{model.WSLStageWSL, model.WSLStageWSLConfig, model.WSLStageDistro, model.WSLStageEngine,
		model.WSLStageCLI, model.WSLStageProxy, model.WSLStageWindows, model.WSLStageVerify}
)

func (s *ConnectionService) wslHost() (wslsetup.Host, error) {
	if s.WSLHost != nil {
		return s.WSLHost, nil
	}
	return wslsetup.NewHost()
}

func checkStages(stages []string) error {
	for _, id := range stages {
		if !slices.Contains(setupStageIDs, id) {
			return fmt.Errorf("unknown setup stage %q", id)
		}
	}
	return nil
}

// WSLSetupPlan inspects this computer and returns what the Docker-in-WSL setup
// would do, stage by stage. It changes nothing and starts no distribution.
// stages limits the answer to those stages; none means all.
func (s *ConnectionService) WSLSetupPlan(ctx context.Context, opts model.WSLSetupOptions, stages []string) (model.WSLSetupPlan, error) {
	opts, err := wslsetup.Normalize(opts)
	if err != nil {
		return model.WSLSetupPlan{}, err
	}
	if err := checkStages(stages); err != nil {
		return model.WSLSetupPlan{}, err
	}
	h, err := s.wslHost()
	if err != nil {
		return model.WSLSetupPlan{}, err
	}
	plan := wslsetup.Subset(wslsetup.BuildPlan(wslsetup.Inspect(ctx, h, s.wslExec(), opts), opts), stages)
	plan.RebootPending = wslRebootPending.Load()
	return plan, nil
}

// RunWSLSetup carries out the named stages of the setup (none means all) as one
// cancellable operation. Each stage looks at the computer again before it acts, so
// a stale plan in the UI cannot make it redo or overwrite anything. When WSL had to
// be installed the operation ends there: Windows must restart first.
func (s *ConnectionService) RunWSLSetup(ctx context.Context, opts model.WSLSetupOptions, stages []string) (model.Operation, error) {
	if s.Ops == nil {
		return model.Operation{}, errors.New("operations are not available")
	}
	opts, err := wslsetup.Normalize(opts)
	if err != nil {
		return model.Operation{}, err
	}
	if err := checkStages(stages); err != nil {
		return model.Operation{}, err
	}
	h, err := s.wslHost()
	if err != nil {
		return model.Operation{}, err
	}
	if wslRebootPending.Load() {
		return model.Operation{}, errors.New("WSL was installed; restart Windows before continuing the setup")
	}
	if !setupRunning.CompareAndSwap(false, true) {
		return model.Operation{}, errors.New("a setup is already running")
	}
	if _, busy := installing.LoadOrStore(opts.Distro, true); busy {
		setupRunning.Store(false)
		return model.Operation{}, fmt.Errorf("an install is already running in %s", opts.Distro)
	}
	ex := s.wslExec()
	total := len(stages)
	if total == 0 {
		total = len(setupStageIDs)
	}
	kind, title := kindWSLSetup, "Set up Docker in WSL ("+opts.Distro+")"
	if len(stages) > 0 && !slices.Contains(stages, model.WSLStageDistro) {
		kind, title = kindWSLTools, "Set up Docker for Windows terminals ("+opts.Distro+")"
	}
	return s.Ops.Start(ops.Spec{Kind: kind, Title: title, Resource: opts.Distro, Cancellable: true},
		func(ctx context.Context, op *ops.Handle) error {
			defer setupRunning.Store(false)
			defer installing.Delete(opts.Distro)
			n := 0
			res, err := wslsetup.RunStages(ctx, h, ex, opts, stages, wslsetup.Reporter{
				Log: op.Log,
				Stage: func(title string) {
					op.Progress(float64(n) / float64(total))
					n++
					op.Log("==> " + title)
				},
			})
			if errors.Is(err, wslsetup.ErrRebootRequired) {
				wslRebootPending.Store(true)
				op.Log("WSL was installed. Restart Windows, then open Docklet again to continue the setup.")
				return nil
			}
			if err != nil {
				return err
			}
			for _, c := range res.Checks {
				state := "ok"
				if !c.OK {
					state = "FAILED"
				}
				op.Log(fmt.Sprintf("%s: %s  %s", c.Check, state, c.Detail))
			}
			if res.Failed() {
				return errors.New("the setup finished, but a check failed; see the log")
			}
			if len(res.Pending) > 0 {
				return fmt.Errorf("the setup ran, but %s still has something to do: %s", res.Pending[0].Title, res.Pending[0].Detail)
			}
			if !res.Changed {
				op.Log("Everything was already set up. Nothing was changed.")
			}
			return nil
		}), nil
}

// WSLConfigFix says which settings an existing .wslconfig lacks and how the file
// would look with them. It reads only.
func (s *ConnectionService) WSLConfigFix(ctx context.Context) (model.WSLConfigFix, error) {
	h, err := s.wslHost()
	if err != nil {
		return model.WSLConfigFix{}, err
	}
	return wslsetup.WSLConfigFix(h)
}

// ApplyWSLConfigFix adds the missing settings to the existing .wslconfig after
// saving the file as it is next to it. Explicit user action only; WSL is not
// restarted, so the change applies the next time WSL starts.
func (s *ConnectionService) ApplyWSLConfigFix(ctx context.Context) (model.WSLConfigFix, error) {
	h, err := s.wslHost()
	if err != nil {
		return model.WSLConfigFix{}, err
	}
	return wslsetup.ApplyWSLConfigFix(h)
}
