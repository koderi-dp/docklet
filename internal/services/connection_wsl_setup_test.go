package services

import (
	"context"
	"io/fs"
	"strings"
	"testing"

	"docklet/internal/model"
	"docklet/internal/ops"
	"docklet/internal/wsldocker"
	"docklet/internal/wslsetup"
)

// setupHost is a Windows without WSL. Methods it does not define panic through the
// nil embedded interface, which is the point: the engine path must not reach them.
type setupHost struct {
	wslsetup.Host
	files    map[string]string
	elevated []string
	ran      []string
}

func (h *setupHost) Run(_ context.Context, exe string, args []string, _ func(string)) (int, error) {
	h.ran = append(h.ran, exe+" "+strings.Join(args, " "))
	return 1, nil // wsl.exe --version fails: WSL is not installed
}
func (h *setupHost) LookPath(exe string) (string, bool) { return exe, exe == "wsl.exe" }
func (h *setupHost) ReadFile(p string) ([]byte, error) {
	if s, ok := h.files[p]; ok {
		return []byte(s), nil
	}
	return nil, fs.ErrNotExist
}
func (h *setupHost) Exists(p string) bool          { _, ok := h.files[p]; return ok }
func (h *setupHost) RunKey(string) (string, bool)  { return "", false }
func (h *setupHost) UserEnv(string) (string, bool) { return "", false }
func (h *setupHost) PipeExists(string) bool        { return false }
func (h *setupHost) ProcessRunning(string) bool    { return false }
func (h *setupHost) PortOpen(int) bool             { return false }
func (h *setupHost) Arch() string                  { return "amd64" }
func (h *setupHost) Dirs() wslsetup.Dirs {
	return wslsetup.Dirs{UserProfile: `C:\Users\me`, LocalAppData: `C:\Users\me\AppData\Local`}
}
func (h *setupHost) IsAdmin() bool                       { return false }
func (h *setupHost) CreateFile(p string, d []byte) error { h.files[p] = string(d); return nil }
func (h *setupHost) WriteFile(p string, d []byte) error  { h.files[p] = string(d); return nil }
func (h *setupHost) RunElevated(_ context.Context, exe string, args []string) (int, error) {
	h.elevated = append(h.elevated, exe+" "+strings.Join(args, " "))
	return 0, nil
}

// noDistro fails the test when anything is run inside a distribution.
type noDistro struct{ t *testing.T }

func (e noDistro) Run(_ context.Context, d string, c wsldocker.Cmd, _ func(string)) error {
	e.t.Errorf("nothing may run inside %s: %s", d, wsldocker.Display(c))
	return nil
}

var enginePath = []string{model.WSLStageWSL, model.WSLStageWSLConfig, model.WSLStageDistro, model.WSLStageEngine}

func TestWSLSetup_PlanThenInstallWSLThenWaitForRestart(t *testing.T) {
	t.Cleanup(func() { wslRebootPending.Store(false) })
	h := &setupHost{files: map[string]string{}}
	m := ops.New(nil)
	s := &ConnectionService{Ops: m, WSLHost: h, WSLExec: noDistro{t}}
	ctx := context.Background()
	opts := model.WSLSetupOptions{LinuxUser: "debian", NoProxy: true, NoAutostart: true, SkipSmokeTest: true}

	plan, err := s.WSLSetupPlan(ctx, opts, enginePath)
	if err != nil || plan.Distro != "Debian" || len(plan.Stages) != 4 || plan.NothingToDo || plan.RebootPending {
		t.Fatalf("%v %+v", err, plan)
	}
	if st := plan.Stages[0]; st.ID != model.WSLStageWSL || st.State != model.WSLSetupTodo || !st.NeedsAdmin || !st.NeedsReboot || len(st.Steps) != 1 {
		t.Fatalf("%+v", st)
	}
	if st := plan.Stages[3]; st.State != model.WSLSetupBlocked {
		t.Fatalf("the engine waits for WSL: %+v", st)
	}
	if len(h.elevated) != 0 || len(h.files) != 0 {
		t.Fatal("the plan changes nothing")
	}

	op, err := s.RunWSLSetup(ctx, opts, enginePath)
	if err != nil {
		t.Fatal(err)
	}
	if op.Kind != kindWSLSetup || op.Resource != "Debian" {
		t.Fatalf("%+v", op)
	}
	done := waitOp(t, m, op.ID)
	logs, _ := m.Logs(op.ID)
	if done.Status != model.OpSucceeded || strings.Join(h.elevated, "|") != "wsl.exe --install --no-distribution" ||
		!strings.Contains(strings.Join(logs, "\n"), "Restart Windows") || len(h.files) != 0 {
		t.Fatalf("%+v elevated=%v\n%s", done, h.elevated, strings.Join(logs, "\n"))
	}

	plan, _ = s.WSLSetupPlan(ctx, opts, enginePath)
	if !plan.RebootPending {
		t.Fatal("the plan must say that Windows has to restart")
	}
	if _, err := s.RunWSLSetup(ctx, opts, enginePath); err == nil || !strings.Contains(err.Error(), "restart Windows") || len(h.elevated) != 1 {
		t.Fatalf("no second install before the restart: %v", err)
	}
}

func TestWSLSetup_RejectsBadInput(t *testing.T) {
	h := &setupHost{files: map[string]string{}}
	s := &ConnectionService{Ops: ops.New(nil), WSLHost: h, WSLExec: noDistro{t}}
	ctx := context.Background()
	if _, err := s.RunWSLSetup(ctx, model.WSLSetupOptions{LinuxUser: "root"}, nil); err == nil {
		t.Fatal("root is not a user to create")
	}
	if _, err := s.RunWSLSetup(ctx, model.WSLSetupOptions{}, []string{"engine", "everything"}); err == nil || !strings.Contains(err.Error(), "everything") {
		t.Fatalf("%v", err)
	}
	if _, err := s.WSLSetupPlan(ctx, model.WSLSetupOptions{Distro: "De bian"}, nil); err == nil {
		t.Fatal("invalid distribution name")
	}
	if _, err := (&ConnectionService{WSLHost: h}).RunWSLSetup(ctx, model.WSLSetupOptions{}, nil); err == nil {
		t.Fatal("no operations manager")
	}
	if len(h.elevated) != 0 || len(h.ran) != 0 || setupRunning.Load() {
		t.Fatalf("nothing may have started: %v %v", h.elevated, h.ran)
	}
}

func TestWSLConfigFix_ShownThenApplied(t *testing.T) {
	const path = `C:\Users\me\.wslconfig`
	h := &setupHost{files: map[string]string{path: "[wsl2]\nmemory=8GB\n"}}
	s := &ConnectionService{WSLHost: h}
	fix, err := s.WSLConfigFix(context.Background())
	if err != nil || len(fix.Changes) != 2 || fix.Path != path || len(h.files) != 1 || h.files[path] != "[wsl2]\nmemory=8GB\n" {
		t.Fatalf("%v %+v", err, fix)
	}
	if _, err := s.ApplyWSLConfigFix(context.Background()); err != nil {
		t.Fatal(err)
	}
	if h.files[fix.Backup] != "[wsl2]\nmemory=8GB\n" || h.files[path] != fix.After {
		t.Fatalf("%q", h.files)
	}
	if fix, _ := s.WSLConfigFix(context.Background()); len(fix.Changes) != 0 {
		t.Fatalf("%+v", fix)
	}
}

func TestWSLSetup_WindowsSideIsItsOwnKindOfOperation(t *testing.T) {
	h := &setupHost{files: map[string]string{}}
	m := ops.New(nil)
	s := &ConnectionService{Ops: m, WSLHost: h, WSLExec: noDistro{t}}
	op, err := s.RunWSLSetup(context.Background(), model.WSLSetupOptions{Distro: "Ubuntu", NoWSLConfig: true, SkipSmokeTest: true},
		[]string{model.WSLStageCLI, model.WSLStageProxy, model.WSLStageWindows, model.WSLStageVerify})
	if err != nil || op.Kind != kindWSLTools || op.Resource != "Ubuntu" {
		t.Fatalf("%v %+v", err, op)
	}
	// Without WSL the Windows side cannot be set up, and it must not install WSL on its own.
	done := waitOp(t, m, op.ID)
	if done.Status != model.OpFailed || !strings.Contains(done.Error, "WSL is installed") || len(h.elevated) != 0 || len(h.files) != 0 {
		t.Fatalf("%+v elevated=%v", done, h.elevated)
	}
}
