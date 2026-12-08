// Command docklet-setup sets up Docker for Windows without Docker Desktop: WSL, a
// Linux distribution with Docker Engine, the docker command-line tools,
// docker-wsl-proxy, DOCKER_HOST and login autostart. It needs no installed Docklet
// and shares its logic with Docklet's own setup screens (package wslsetup).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"

	"docklet/internal/model"
	"docklet/internal/version"
	"docklet/internal/wsldocker"
	"docklet/internal/wslsetup"
)

// Exit codes. 3010 is what Windows installers use for "restart required".
const (
	exitOK       = 0
	exitFailed   = 1
	exitUsage    = 2
	exitToDo     = 10
	exitReboot   = 3010
	defaultUser  = "debian"
	defaultPort  = 2375
	programName  = "docklet-setup"
	usageSummary = `Sets up Docker Engine inside a WSL distribution and the Docker command-line
tools on Windows, then checks they work. Safe to run more than once: every step
looks at the current state first and is skipped when it is already done.

Usage: ` + programName + ` [options]

`
)

type config struct {
	opts    model.WSLSetupOptions
	check   bool
	version bool
}

// parseFlags reads the command line. The option names are those of Setup-DockerWsl.ps1.
func parseFlags(args []string, errOut io.Writer) (config, error) {
	var c config
	fs := flag.NewFlagSet(programName, flag.ContinueOnError)
	fs.SetOutput(errOut)
	fs.Usage = func() {
		fmt.Fprint(errOut, usageSummary)
		fs.PrintDefaults()
	}
	o := &c.opts
	fs.StringVar(&o.Distro, "Distro", wslsetup.DefaultDistro, "WSL distribution to install Docker Engine in")
	fs.StringVar(&o.LinuxUser, "LinuxUser", defaultUser, "name of the Linux user to create in the distribution")
	fs.IntVar(&o.Port, "Port", defaultPort, "loopback TCP port dockerd listens on")
	fs.BoolVar(&o.NoAutostart, "NoAutostart", false, "do not add the login entry that starts the distribution")
	fs.BoolVar(&o.NoWSLConfig, "NoWslConfig", false, `do not create %USERPROFILE%\.wslconfig`)
	fs.BoolVar(&o.NoProxy, "NoProxy", false, "do not install docker-wsl-proxy; DOCKER_HOST then points at the TCP port")
	fs.BoolVar(&o.SkipSmokeTest, "SkipSmokeTest", false, "never run the run / build / compose tests at the end")
	fs.BoolVar(&o.Test, "Test", false, "run the run / build / compose tests even when nothing was changed")
	fs.BoolVar(&o.Upgrade, "Upgrade", false, "also upgrade what is already installed (restarts containers when the engine is newer)")
	fs.BoolVar(&o.Force, "Force", false, "continue even if another Docker engine seems to be running already")
	fs.BoolVar(&c.check, "Check", false, "only report what would be done; changes nothing (exit code 0: nothing to do, 10: something to do)")
	fs.BoolVar(&c.version, "version", false, "print the version and exit")
	if err := fs.Parse(args); err != nil {
		return c, err
	}
	if fs.NArg() > 0 {
		return c, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	}
	if o.Port == 0 {
		return c, fmt.Errorf("the port must be between 1024 and 65535")
	}
	var err error
	c.opts, err = wslsetup.Normalize(c.opts)
	return c, err
}

var stateLabel = map[model.WSLSetupStageState]string{
	model.WSLSetupDone:    "ok",
	model.WSLSetupTodo:    "to do",
	model.WSLSetupBlocked: "BLOCKED",
	model.WSLSetupSkipped: "skipped",
}

// printPlan writes the plan the way the PowerShell script reports its steps.
func printPlan(w io.Writer, p model.WSLSetupPlan) {
	for _, s := range p.Stages {
		fmt.Fprintf(w, "\n==> %s\n", s.Title)
		fmt.Fprintf(w, "    %s: %s\n", stateLabel[s.State], s.Detail)
		if s.NeedsAdmin {
			fmt.Fprintln(w, "    Needs administrator rights.")
		}
		if s.NeedsReboot {
			fmt.Fprintln(w, "    Windows must restart afterwards.")
		}
		for i, st := range s.Steps {
			fmt.Fprintf(w, "    %d. %s\n       $ %s\n", i+1, st.Title, st.Command)
			for _, l := range strings.Split(strings.TrimRight(st.Input, "\n"), "\n") {
				if st.Input != "" {
					fmt.Fprintf(w, "         | %s\n", l)
				}
			}
		}
		for _, warn := range s.Warnings {
			fmt.Fprintf(w, "    WARNING: %s\n", warn)
		}
	}
	fmt.Fprintln(w)
	if p.NothingToDo {
		fmt.Fprintln(w, "Everything is already configured. Nothing would be changed.")
		return
	}
	var todo, blocked []string
	for _, s := range p.Stages {
		switch {
		case s.ID == model.WSLStageVerify:
		case s.State == model.WSLSetupTodo:
			todo = append(todo, s.Title)
		case s.State == model.WSLSetupBlocked:
			blocked = append(blocked, s.Title)
		}
	}
	if len(todo) > 0 {
		fmt.Fprintf(w, "To do: %s.\n", strings.Join(todo, "; "))
	}
	if len(blocked) > 0 {
		fmt.Fprintf(w, "Blocked: %s.\n", strings.Join(blocked, "; "))
	}
}

func run(ctx context.Context, args []string, out, errOut io.Writer) int {
	c, err := parseFlags(args, errOut)
	switch {
	case err == flag.ErrHelp:
		return exitOK
	case err != nil:
		fmt.Fprintf(errOut, "%s: %v\n", programName, err)
		return exitUsage
	case c.version:
		fmt.Fprintln(out, programName+" "+version.Version)
		return exitOK
	}
	host, err := wslsetup.NewHost()
	if err != nil {
		fmt.Fprintf(errOut, "%s: %v\n", programName, err)
		return exitFailed
	}
	return setup(ctx, host, wsldocker.NewExec(), c, out, errOut)
}

// setup reports (with -Check) or carries out the setup and returns the exit code.
func setup(ctx context.Context, host wslsetup.Host, ex wsldocker.Exec, c config, out, errOut io.Writer) int {
	if c.check {
		plan := wslsetup.BuildPlan(wslsetup.Inspect(ctx, host, ex, c.opts), c.opts)
		if ctx.Err() != nil {
			fmt.Fprintf(errOut, "%s: interrupted\n", programName)
			return exitFailed
		}
		printPlan(out, plan)
		if plan.NothingToDo {
			return exitOK
		}
		return exitToDo
	}
	res, err := wslsetup.Run(ctx, host, ex, c.opts, wslsetup.Reporter{
		Stage: func(title string) { fmt.Fprintf(out, "\n==> %s\n", title) },
		Log:   func(line string) { fmt.Fprintf(out, "    %s\n", line) },
	})
	fmt.Fprintln(out)
	switch {
	case errors.Is(err, wslsetup.ErrRebootRequired):
		fmt.Fprintln(out, "WSL was installed. RESTART WINDOWS, then run this program again to continue.")
		return exitReboot
	case err != nil:
		fmt.Fprintf(errOut, "%s: %v\n", programName, err)
		if res.Changed {
			fmt.Fprintln(errOut, "What was done before the failure is left in place. Running the program again continues from there.")
		}
		return exitFailed
	}
	return report(out, c.opts, res)
}

// report prints the result table and the closing hints and returns the exit code.
func report(out io.Writer, o model.WSLSetupOptions, res wslsetup.Result) int {
	fmt.Fprintln(out, "==> Summary")
	width := len("Check")
	for _, ck := range res.Checks {
		if len(ck.Check) > width {
			width = len(ck.Check)
		}
	}
	fmt.Fprintf(out, "    %-*s  %-6s  %s\n", width, "Check", "Result", "Detail")
	failed := 0
	for _, ck := range res.Checks {
		state := "ok"
		if !ck.OK {
			state, failed = "FAIL", failed+1
		}
		fmt.Fprintf(out, "    %-*s  %-6s  %s\n", width, ck.Check, state, ck.Detail)
	}
	fmt.Fprintln(out)
	if res.Changed {
		if o.LinuxUser != "" {
			fmt.Fprintf(out, "This program does not set a password for the Linux user '%s'. To use sudo, set one with:\n    wsl -d %s -u root passwd %s\n", o.LinuxUser, o.Distro, o.LinuxUser)
		}
		fmt.Fprintln(out, "Open a NEW terminal so DOCKER_HOST and PATH are picked up.")
		if res.DockerHost == wslsetup.PipeHost {
			fmt.Fprintln(out, `Bind mounts of Windows folders (C:\..., ./relative in Compose) work through docker-wsl-proxy.`)
		} else {
			fmt.Fprintln(out, `Bind mounts of Windows folders must be written as /mnt/c/... (C:\... is rejected by the engine).`)
		}
		fmt.Fprintln(out)
	}
	if len(res.Pending) > 0 {
		fmt.Fprintln(out, "Still to do:")
		for _, s := range res.Pending {
			fmt.Fprintf(out, "    %s: %s\n", s.Title, s.Detail)
		}
		fmt.Fprintf(out, "Run %s -Check to see the steps.\n", programName)
	}
	switch {
	case failed > 0:
		fmt.Fprintf(out, "%d check(s) failed.\n", failed)
		return exitFailed
	case len(res.Pending) > 0:
		return exitToDo
	case res.Changed:
		fmt.Fprintln(out, "Setup finished. All checks passed.")
	default:
		fmt.Fprintln(out, "Everything was already configured. Nothing was changed.")
	}
	return exitOK
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], os.Stdout, os.Stderr))
}
