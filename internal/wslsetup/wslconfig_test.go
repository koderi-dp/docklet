package wslsetup

import (
	"context"
	"strings"
	"testing"

	"docklet/internal/model"
)

func TestMergeWSLConfig(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"empty file gets both sections", "", "[wsl2]\r\nnetworkingMode=mirrored\r\n\r\n[general]\r\ninstanceIdleTimeout=-1\r\n"},
		{"keys are added to existing sections, the rest is kept",
			"# my settings\n[wsl2]\nmemory=8GB\n\n[experimental]\nsparseVhd=true\n",
			"# my settings\n[wsl2]\nmemory=8GB\nnetworkingMode=mirrored\n\n[experimental]\nsparseVhd=true\n\n[general]\ninstanceIdleTimeout=-1\n"},
		{"another networking mode is replaced", "[wsl2]\nnetworkingMode=nat\n[general]\ninstanceIdleTimeout=-1\n",
			"[wsl2]\nnetworkingMode=mirrored\n[general]\ninstanceIdleTimeout=-1\n"},
		{"CRLF stays CRLF", "[wsl2]\r\nmemory=8GB\r\n", "[wsl2]\r\nmemory=8GB\r\nnetworkingMode=mirrored\r\n\r\n[general]\r\ninstanceIdleTimeout=-1\r\n"},
		{"vmIdleTimeout=-1 counts as no idle shutdown", "[wsl2]\nvmIdleTimeout=-1\n", "[wsl2]\nvmIdleTimeout=-1\nnetworkingMode=mirrored\n"},
		{"a commented setting is not a setting", "[wsl2]\n# networkingMode=mirrored\n[general]\ninstanceIdleTimeout=-1\n",
			"[wsl2]\n# networkingMode=mirrored\nnetworkingMode=mirrored\n[general]\ninstanceIdleTimeout=-1\n"},
		{"a byte order mark is kept and does not hide the section", "\ufeff[wsl2]\nmemory=4GB\n[general]\ninstanceIdleTimeout=-1\n",
			"\ufeff[wsl2]\nmemory=4GB\nnetworkingMode=mirrored\n[general]\ninstanceIdleTimeout=-1\n"},
		{"a complete file is returned byte for byte", "[WSL2]\r\n  NetworkingMode = Mirrored\n[general]\ninstanceIdleTimeout = -1", "[WSL2]\r\n  NetworkingMode = Mirrored\n[general]\ninstanceIdleTimeout = -1"},
	}
	for _, c := range cases {
		got := MergeWSLConfig(c.in)
		if got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
		if again := MergeWSLConfig(got); again != got {
			t.Errorf("%s: a second merge changed the file: %q", c.name, again)
		}
		if len(WSLConfigWarnings(got)) != 0 {
			t.Errorf("%s: the merged file is still warned about", c.name)
		}
	}
}

func TestWSLConfigFix(t *testing.T) {
	const path, backup = `C:\Users\me\.wslconfig`, `C:\Users\me\.wslconfig.bak-before-docklet`

	// No file: nothing to offer, nothing written.
	h := &fakeHost{}
	if fix, err := ApplyWSLConfigFix(h); err != nil || len(fix.Changes) != 0 || len(h.files) != 0 {
		t.Fatalf("%v %+v %v", err, fix, h.files)
	}

	h = &fakeHost{files: map[string]string{path: "[wsl2]\r\nmemory=8GB\r\n"}}
	fix, err := WSLConfigFix(h)
	if err != nil || strings.Join(fix.Changes, "|") != "[wsl2] networkingMode=mirrored|[general] instanceIdleTimeout=-1" ||
		fix.After != "[wsl2]\nmemory=8GB\nnetworkingMode=mirrored\n\n[general]\ninstanceIdleTimeout=-1\n" || fix.Backup != backup {
		t.Fatalf("%v %+v", err, fix)
	}
	if len(h.files) != 1 || len(h.muts) != 0 {
		t.Fatal("looking changes nothing")
	}

	if _, err := ApplyWSLConfigFix(h); err != nil {
		t.Fatal(err)
	}
	if h.files[backup] != "[wsl2]\r\nmemory=8GB\r\n" || h.files[path] != "[wsl2]\r\nmemory=8GB\r\nnetworkingMode=mirrored\r\n\r\n[general]\r\ninstanceIdleTimeout=-1\r\n" {
		t.Fatalf("%q", h.files)
	}
	// The setup now finds nothing to warn about.
	h.paths = map[string]string{"wsl.exe": "wsl.exe"}
	h.out = map[string][]string{"wsl.exe --version": {"WSL version: 2.5.0"}}
	o, _ := Normalize(model.WSLSetupOptions{})
	if st := stageByID(BuildPlan(Inspect(context.Background(), h, &fakeExec{}, o), o), model.WSLStageWSLConfig); st.State != model.WSLSetupDone || len(st.Warnings) != 0 {
		t.Fatalf("%+v", st)
	}

	// A second change keeps the first backup: it is the file from before Docklet touched it.
	h.files[path] = "[wsl2]\nnetworkingMode=nat\n"
	h.muts = nil
	if fix, err := ApplyWSLConfigFix(h); err != nil || len(fix.Changes) != 2 || h.files[backup] != "[wsl2]\r\nmemory=8GB\r\n" || len(h.muts) != 1 {
		t.Fatalf("%v %+v %v", err, fix, h.muts)
	}

	// Complete already: no write, no backup.
	h = &fakeHost{files: map[string]string{path: DefaultWSLConfig}}
	if fix, err := ApplyWSLConfigFix(h); err != nil || len(fix.Changes) != 0 || len(h.files) != 1 || len(h.muts) != 0 {
		t.Fatalf("%v %+v", err, fix)
	}

	// UTF-16: not edited.
	h = &fakeHost{files: map[string]string{path: "[\x00w\x00s\x00l\x002\x00]\x00"}}
	if _, err := ApplyWSLConfigFix(h); err == nil || len(h.files) != 1 || len(h.muts) != 0 {
		t.Fatalf("%v %v", err, h.files)
	}
}

func TestRunStages_OnlyTheNamedStagesRun(t *testing.T) {
	// A computer with WSL and a fresh Debian but nothing of the Windows side.
	h := configuredHost()
	h.paths = map[string]string{"wsl.exe": `C:\Windows\System32\wsl.exe`, "winget.exe": "winget.exe"}
	h.runKeys, h.env, h.pipes, h.procs, h.ports = nil, nil, nil, nil, nil
	delete(h.files, proxyExe)
	ex := &distroExec{}
	o, _ := Normalize(model.WSLSetupOptions{LinuxUser: "debian", NoProxy: true, NoAutostart: true, SkipSmokeTest: true})
	only := []string{model.WSLStageWSL, model.WSLStageWSLConfig, model.WSLStageDistro, model.WSLStageEngine}

	before := Subset(BuildPlan(Inspect(context.Background(), h, ex, o), o), only)
	if len(before.Stages) != 4 || before.NothingToDo {
		t.Fatalf("%+v", before)
	}

	var stages []string
	res, err := RunStages(context.Background(), h, ex, o, only, Reporter{Stage: func(s string) { stages = append(stages, s) }})
	if err != nil || !res.Changed || len(res.Checks) != 0 || len(res.Pending) != 0 {
		t.Fatalf("%v %+v", err, res)
	}
	if got := strings.Join(stages, "|"); strings.Contains(got, "Verification") || strings.Contains(got, "CLI") || len(stages) != 4 {
		t.Fatalf("stages: %s", got)
	}
	if c := changes(h); len(c) != 0 || len(h.muts) != 0 {
		t.Fatalf("nothing on the Windows side may run: %v %v", c, h.muts)
	}
	if !ex.provisioned {
		t.Fatal("the engine was not set up")
	}
	// The whole plan still has the Windows side to do; the subset is finished.
	after := BuildPlan(Inspect(context.Background(), h, ex, o), o)
	if after.NothingToDo || !Subset(after, only).NothingToDo {
		t.Fatalf("%+v", after)
	}
}
