package main

import (
	"bytes"
	"context"
	"io"
	"strings"
	"testing"

	"docklet/internal/model"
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

func TestRun_RefusesToChangeAnythingWithoutCheckAndReportsUsageErrors(t *testing.T) {
	var out, errOut bytes.Buffer
	if code := run(context.Background(), nil, &out, &errOut); code != exitUsage || !strings.Contains(errOut.String(), "-Check") || out.Len() != 0 {
		t.Fatalf("code=%d err=%q", code, errOut.String())
	}
	if code := run(context.Background(), []string{"-Port", "1"}, &out, io.Discard); code != exitUsage {
		t.Fatalf("code=%d", code)
	}
	out.Reset()
	if code := run(context.Background(), []string{"-version"}, &out, io.Discard); code != exitOK || !strings.HasPrefix(out.String(), "docklet-setup ") {
		t.Fatalf("code=%d out=%q", code, out.String())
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
