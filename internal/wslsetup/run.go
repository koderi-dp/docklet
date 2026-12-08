package wslsetup

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"docklet/internal/model"
	"docklet/internal/wsldocker"
)

// ErrRebootRequired is returned by Run after WSL was installed: Windows has to
// restart before the setup can go on. Running the setup again continues it.
var ErrRebootRequired = errors.New("WSL was installed; restart Windows, then run the setup again to continue")

// Reporter receives progress. Both functions are optional.
type Reporter struct {
	Stage func(title string) // a stage starts
	Log   func(line string)  // a line about the current stage, or output of a command
}

// Result says what a run did.
type Result struct {
	Changed bool // something was installed or changed
	// Checks are the results of the verification at the end; a failed one means the setup is not usable as it is.
	Checks []model.WSLSetupCheck
	// DockerHost is the user variable DOCKER_HOST after the run.
	DockerHost string
	// Pending are stages that still have work after the run.
	Pending []model.WSLSetupStage
}

// Failed says whether a check of the verification failed.
func (r Result) Failed() bool {
	for _, c := range r.Checks {
		if !c.OK {
			return true
		}
	}
	return false
}

// appliedStages are the stages Run carries out, in order. Verification follows them.
var appliedStages = []string{model.WSLStageWSL, model.WSLStageWSLConfig, model.WSLStageDistro, model.WSLStageEngine,
	model.WSLStageCLI, model.WSLStageProxy, model.WSLStageWindows}

type runner struct {
	h   Host
	ex  wsldocker.Exec
	o   model.WSLSetupOptions
	log func(string)
}

// Run carries out the setup: before each stage it looks at the computer again and
// does only what is still missing, so a second run changes nothing. It stops at the
// first failure and rolls nothing back. o must have been through Normalize.
func Run(ctx context.Context, h Host, ex wsldocker.Exec, o model.WSLSetupOptions, rep Reporter) (Result, error) {
	return RunStages(ctx, h, ex, o, nil, rep)
}

// RunStages is Run for the named stages only; no names means all of them. The
// verification runs when it is named too. Result.Pending covers the named stages.
func RunStages(ctx context.Context, h Host, ex wsldocker.Exec, o model.WSLSetupOptions, only []string, rep Reporter) (Result, error) {
	want := func(id string) bool { return len(only) == 0 || contains(only, id) }
	r := runner{h: h, ex: ex, o: o, log: rep.Log}
	if r.log == nil {
		r.log = func(string) {}
	}
	var res Result
	for _, id := range appliedStages {
		if !want(id) {
			continue
		}
		if err := ctx.Err(); err != nil {
			return res, err
		}
		f := Inspect(ctx, h, ex, o)
		st := stageByID(BuildPlan(f, o), id)
		if rep.Stage != nil {
			rep.Stage(st.Title)
		}
		for _, w := range st.Warnings {
			r.log("WARNING: " + w)
		}
		var changed bool
		var err error
		switch {
		case id == model.WSLStageEngine && st.State != model.WSLSetupBlocked && contains(f.Distros, o.Distro):
			// Decided inside: a stopped distribution has to be started before it can be judged.
			changed, err = r.engine(ctx)
		case id == model.WSLStageWindows && st.State != model.WSLSetupBlocked:
			// Decided inside: DOCKER_HOST depends on whether the proxy really came up.
			changed, err = r.configureWindows(ctx, f)
		case st.State == model.WSLSetupBlocked:
			err = errors.New(st.Detail)
		case st.State == model.WSLSetupTodo:
			changed, err = r.apply(ctx, id, f)
		default:
			r.log(st.Detail)
		}
		res.Changed = res.Changed || changed
		if err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return res, cerr
			}
			if errors.Is(err, ErrRebootRequired) {
				return res, err
			}
			return res, fmt.Errorf("%s: %w", st.Title, err)
		}
	}
	if want(model.WSLStageVerify) {
		if rep.Stage != nil {
			rep.Stage("Verification")
		}
		res.Checks = r.verify(ctx, res.Changed)
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	last := Inspect(ctx, h, ex, o)
	res.DockerHost = last.DockerHost
	final := BuildPlan(last, o)
	for _, st := range final.Stages {
		if st.ID != model.WSLStageVerify && want(st.ID) && (st.State == model.WSLSetupTodo || st.State == model.WSLSetupBlocked) {
			res.Pending = append(res.Pending, st)
		}
	}
	return res, nil
}

// Subset keeps the named stages of a plan and says whether those have nothing to do.
func Subset(p model.WSLSetupPlan, only []string) model.WSLSetupPlan {
	if len(only) == 0 {
		return p
	}
	out := p
	out.Stages, out.NothingToDo = []model.WSLSetupStage{}, true
	for _, s := range p.Stages {
		if !contains(only, s.ID) {
			continue
		}
		out.Stages = append(out.Stages, s)
		if s.State == model.WSLSetupTodo || s.State == model.WSLSetupBlocked {
			out.NothingToDo = false
		}
	}
	return out
}

func stageByID(p model.WSLSetupPlan, id string) model.WSLSetupStage {
	for _, s := range p.Stages {
		if s.ID == id {
			return s
		}
	}
	return model.WSLSetupStage{ID: id, Title: id}
}

func (r runner) apply(ctx context.Context, id string, f Facts) (bool, error) {
	switch id {
	case model.WSLStageWSL:
		return r.installWSL(ctx)
	case model.WSLStageWSLConfig:
		return r.createWSLConfig(ctx, f)
	case model.WSLStageDistro:
		return r.installDistro(ctx)
	case model.WSLStageCLI:
		return r.installCLI(ctx, f)
	case model.WSLStageProxy:
		return r.installProxy(ctx, f)
	}
	return false, fmt.Errorf("stage %s cannot be carried out", id)
}

// show runs a program, passes its output on and returns its exit code.
func (r runner) show(ctx context.Context, exe string, args ...string) (int, error) {
	r.log("$ " + exe + " " + strings.Join(args, " "))
	return r.h.Run(ctx, exe, args, func(l string) {
		if strings.TrimSpace(l) != "" {
			r.log(l)
		}
	})
}

func (r runner) installWSL(ctx context.Context) (bool, error) {
	if _, ok := r.h.LookPath("wsl.exe"); !ok {
		return false, errors.New("wsl.exe was not found. This setup needs Windows 10 version 2004 or later, or Windows 11")
	}
	args := []string{"--install", "--no-distribution"}
	var exit int
	var err error
	if r.h.IsAdmin() {
		r.log("WSL is not installed. Installing it...")
		exit, err = r.show(ctx, "wsl.exe", args...)
	} else {
		r.log("WSL is not installed. Installing it in a window of its own; Windows asks for administrator rights.")
		r.log("$ wsl.exe " + strings.Join(args, " "))
		exit, err = r.h.RunElevated(ctx, "wsl.exe", args)
	}
	switch {
	case err != nil:
		return false, fmt.Errorf("WSL was not installed: %w", err)
	case exit != 0:
		return false, fmt.Errorf("the WSL installation failed with exit code %d", exit)
	}
	return true, ErrRebootRequired
}

func (r runner) createWSLConfig(ctx context.Context, f Facts) (bool, error) {
	path := wslConfigPath(f.Dirs)
	if err := r.h.CreateFile(path, []byte(DefaultWSLConfig)); err != nil {
		return false, fmt.Errorf("%s was not created: %w", path, err)
	}
	r.log("Created " + path + " (mirrored networking, no idle shutdown).")
	if len(f.Running) > 0 {
		return true, nil // the stage's warning already said how to apply it
	}
	if exit, err := r.show(ctx, "wsl.exe", "--shutdown"); err != nil || exit != 0 {
		r.log("WARNING: `wsl --shutdown` did not work. The new .wslconfig applies the next time WSL starts.")
	}
	return true, nil
}

func (r runner) installDistro(ctx context.Context) (bool, error) {
	d := r.o.Distro
	if exit, err := r.show(ctx, "wsl.exe", "--set-default-version", "2"); err != nil || exit != 0 {
		r.log("WARNING: WSL 2 could not be made the default version.")
	}
	r.log("Installing " + d + "...")
	exit, err := r.show(ctx, "wsl.exe", "--install", "-d", d, "--no-launch")
	if err != nil {
		return false, err
	}
	if list, _ := run(ctx, r.h, "wsl.exe", "--list", "--quiet"); exit != 0 || !contains(list, d) {
		return exit == 0, fmt.Errorf("installing %s failed (exit code %d). If WSL was installed just now, restart Windows and run the setup again", d, exit)
	}
	return true, nil
}

// engine starts the distribution if needed, looks inside and runs what is missing.
func (r runner) engine(ctx context.Context) (bool, error) {
	d := r.o.Distro
	// Running any command starts a stopped distribution. As root: a distribution
	// that was never started has no other user yet.
	boot := wsldocker.Cmd{Argv: []string{"/bin/true"}, Root: true}
	if err := r.ex.Run(ctx, d, boot, func(string) {}); err != nil {
		return false, fmt.Errorf("%s could not be started: %w", d, err)
	}
	facts, err := wsldocker.DetectFor(ctx, r.ex, d, wsldocker.Target{User: r.o.LinuxUser})
	if err != nil {
		return false, err
	}
	plan := wsldocker.BuildProvisionPlan(facts, EngineOptions(r.o))
	for _, n := range plan.Notes {
		r.log("Note: " + n)
	}
	// Removing conflicting packages is part of asking for this setup.
	if err := plan.Preflight(true); err != nil {
		return false, err
	}
	if plan.NothingToDo() {
		r.log("Docker Engine " + facts.ServerVersion + " is set up in " + d + "; nothing to do.")
		return false, nil
	}
	if len(plan.Remove) > 0 {
		r.log("These packages conflict with Docker Engine and are removed: " + strings.Join(plan.Remove, ", ") + ".")
	}
	err = wsldocker.Run(ctx, r.ex, d, plan.Steps, wsldocker.Reporter{Log: r.log})
	return true, err
}
