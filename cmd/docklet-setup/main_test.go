package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"

	"docklet/internal/model"
	"docklet/internal/wsldocker"
	"docklet/internal/wslsetup"
)

func TestParseFlags_UsesTheScriptsNamesAndDefaults(t *testing.T) {
	c, err := parseFlags(nil, io.Discard)
	if err != nil || c.opts.Distro != "Debian" || c.opts.LinuxUser != "debian" || c.opts.Port != 2375 || c.check {
		t.Fatalf("%+v %v", c, err)
	}
	c, err = parseFlags(strings.Fields("-LinuxUser me -Port 2400 -NoAutostart -NoWslConfig -NoProxy -SkipSmokeTest -Test -Upgrade -Force -Distro Ubuntu-24.04 -Check"), io.Discard)
	o := c.opts
	if err != nil || o.LinuxUser != "me" || o.Port != 2400 || !o.NoAutostart || !o.NoWSLConfig || !o.NoProxy || !o.SkipSmokeTest ||
		!o.Test || !o.Upgrade || !o.Force || o.Distro != "Ubuntu-24.04" || !c.check {
		t.Fatalf("%+v %v", c, err)
	}
	for _, bad := range []string{"-Port 80", "-Port 0", "-LinuxUser root", "-LinuxUser Bob", "-Distro a;b", "extra", "-NoSuchFlag"} {
		if _, err := parseFlags(strings.Fields(bad), io.Discard); err == nil {
			t.Errorf("%q must be rejected", bad)
		}
	}
}

func TestRun_ReportsUsageErrorsAndTheVersionWithoutTouchingTheComputer(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), []string{"-Port", "1"}, &out, &errOut); code != exitUsage || errOut.Len() == 0 || out.Len() != 0 {
		t.Fatalf("code=%d err=%q", code, errOut.String())
	}
	if code := run(context.Background(), []string{"-help"}, &out, io.Discard); code != exitOK {
		t.Fatalf("code=%d", code)
	}
	out.Reset()
	if code := run(context.Background(), []string{"-version"}, &out, io.Discard); code != exitOK || !strings.HasPrefix(out.String(), "docklet-setup ") {
		t.Fatalf("code=%d out=%q", code, out.String())
	}
}

// noWSLHost is a computer without WSL: every program fails, nothing exists.
type noWSLHost struct {
	elevated []string
	elevErr  error
}

func (*noWSLHost) Run(context.Context, string, []string, func(string)) (int, error) { return 1, nil }
func (*noWSLHost) LookPath(exe string) (string, bool)                               { return exe, exe == "wsl.exe" }
func (*noWSLHost) ReadFile(string) ([]byte, error)                                  { return nil, fs.ErrNotExist }
func (*noWSLHost) Exists(string) bool                                               { return false }
func (*noWSLHost) RunKey(string) (string, bool)                                     { return "", false }
func (*noWSLHost) UserEnv(string) (string, bool)                                    { return "", false }
func (*noWSLHost) PipeExists(string) bool                                           { return false }
func (*noWSLHost) ProcessRunning(string) bool                                       { return false }
func (*noWSLHost) PortOpen(int) bool                                                { return false }
func (*noWSLHost) Arch() string                                                     { return "amd64" }
func (*noWSLHost) Dirs() wslsetup.Dirs {
	return wslsetup.Dirs{UserProfile: "C:/u", LocalAppData: "C:/l"}
}
func (*noWSLHost) IsAdmin() bool                   { return false }
func (*noWSLHost) CreateFile(string, []byte) error { return errors.New("must not write") }
func (h *noWSLHost) RunElevated(_ context.Context, exe string, args []string) (int, error) {
	h.elevated = append(h.elevated, exe+" "+strings.Join(args, " "))
	return 0, h.elevErr
}

func (*noWSLHost) WriteFile(string, []byte) error { return errors.New("must not write") }
func (*noWSLHost) MkdirAll(string) error          { return errors.New("must not write") }
func (*noWSLHost) RemoveAll(string) error         { return errors.New("must not remove") }
func (*noWSLHost) RunEnv(context.Context, []string, string, []string, func(string)) (int, error) {
	return 1, nil
}
func (*noWSLHost) SetRunKey(string, string) error  { return errors.New("must not write") }
func (*noWSLHost) DeleteRunKey(string) error       { return errors.New("must not write") }
func (*noWSLHost) SetUserEnv(string, string) error { return errors.New("must not write") }
func (*noWSLHost) KillProcess(string) error        { return errors.New("must not kill") }
func (*noWSLHost) StartDetached(string, []string) error {
	return errors.New("must not start")
}
func (*noWSLHost) Fetch(context.Context, string, int64) ([]byte, error) {
	return nil, errors.New("must not download")
}

type noExec struct{}

func (noExec) Run(context.Context, string, wsldocker.Cmd, func(string)) error {
	return errors.New("no distribution")
}

func TestSetup_ExitCodesFollowTheOutcome(t *testing.T) {
	c, _ := parseFlags(nil, io.Discard)
	var out, errOut bytes.Buffer

	h := &noWSLHost{}
	if code := setup(context.Background(), h, noExec{}, c, &out, &errOut); code != exitReboot || len(h.elevated) != 1 || !strings.Contains(out.String(), "RESTART WINDOWS") {
		t.Fatalf("code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	h = &noWSLHost{elevErr: wslsetup.ErrElevationDeclined}
	errOut.Reset()
	if code := setup(context.Background(), h, noExec{}, c, &out, &errOut); code != exitFailed || !strings.Contains(errOut.String(), "administrator rights") {
		t.Fatalf("code=%d err=%q", code, errOut.String())
	}

	h = &noWSLHost{}
	c.check = true
	out.Reset()
	if code := setup(context.Background(), h, noExec{}, c, &out, &errOut); code != exitToDo || len(h.elevated) != 0 || !strings.Contains(out.String(), "wsl.exe --install --no-distribution") {
		t.Fatalf("-Check only reports: code=%d elevated=%v", code, h.elevated)
	}
}

func TestPrintPlan_ShowsStagesStepsInputsAndTheSummary(t *testing.T) {
	var b bytes.Buffer
	printPlan(&b, model.WSLSetupPlan{Stages: []model.WSLSetupStage{
		{ID: model.WSLStageWSL, Title: "WSL", State: model.WSLSetupDone, Detail: "WSL is installed"},
		{ID: model.WSLStageWSLConfig, Title: ".wslconfig", State: model.WSLSetupTodo, Detail: "missing", NeedsAdmin: true,
			Steps:    []model.WSLInstallStep{{Title: "Create it", Command: "write x", Input: "[wsl2]\nnetworkingMode=mirrored\n"}},
			Warnings: []string{"careful"}},
		{ID: model.WSLStageCLI, Title: "CLI", State: model.WSLSetupBlocked, Detail: "no winget"},
		{ID: model.WSLStageVerify, Title: "Verification", State: model.WSLSetupTodo, Detail: "runs"},
	}})
	got := b.String()
	for _, want := range []string{
		"==> WSL\n    ok: WSL is installed\n",
		"    to do: missing\n    Needs administrator rights.\n    1. Create it\n       $ write x\n         | [wsl2]\n         | networkingMode=mirrored\n    WARNING: careful\n",
		"    BLOCKED: no winget\n",
		"To do: .wslconfig.\nBlocked: CLI.\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
	b.Reset()
	printPlan(&b, model.WSLSetupPlan{NothingToDo: true})
	if !strings.Contains(b.String(), "Nothing would be changed.") {
		t.Fatalf("%q", b.String())
	}
}

func TestReport_ExitCodeAndHintsFollowTheResult(t *testing.T) {
	o := model.WSLSetupOptions{Distro: "Debian", LinuxUser: "debian"}
	ok := []model.WSLSetupCheck{{Check: "docker CLI", OK: true, Detail: "client 29"}}
	var b bytes.Buffer
	if code := report(&b, o, wslsetup.Result{Checks: ok}); code != exitOK || !strings.Contains(b.String(), "Nothing was changed.") || strings.Contains(b.String(), "NEW terminal") {
		t.Fatalf("%d %s", code, b.String())
	}
	b.Reset()
	if code := report(&b, o, wslsetup.Result{Checks: ok, Changed: true, DockerHost: wslsetup.PipeHost}); code != exitOK ||
		!strings.Contains(b.String(), "All checks passed.") || !strings.Contains(b.String(), "passwd debian") || !strings.Contains(b.String(), "work through docker-wsl-proxy") {
		t.Fatalf("%d %s", code, b.String())
	}
	b.Reset()
	bad := append(ok[:1:1], model.WSLSetupCheck{Check: "Run a container", Detail: "docker run alpine"})
	if code := report(&b, o, wslsetup.Result{Checks: bad, Changed: true, DockerHost: "tcp://127.0.0.1:2375"}); code != exitFailed ||
		!strings.Contains(b.String(), "Run a container  FAIL") || !strings.Contains(b.String(), "1 check(s) failed.") || !strings.Contains(b.String(), "/mnt/c/") {
		t.Fatalf("%d %s", code, b.String())
	}
	b.Reset()
	pending := []model.WSLSetupStage{{Title: "docker-wsl-proxy", Detail: "not running"}}
	if code := report(&b, o, wslsetup.Result{Checks: ok, Pending: pending}); code != exitToDo || !strings.Contains(b.String(), "docker-wsl-proxy: not running") {
		t.Fatalf("%d %s", code, b.String())
	}
}
