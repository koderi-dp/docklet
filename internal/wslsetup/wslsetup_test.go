package wslsetup

import (
	"context"
	"io/fs"
	"strings"
	"testing"
	"time"

	"docklet/internal/model"
	"docklet/internal/wsldocker"
)

var testDirs = Dirs{UserProfile: `C:\Users\me`, LocalAppData: `C:\Users\me\AppData\Local`}

const links = `C:\Users\me\AppData\Local\Microsoft\WinGet\Links`

// fakeHost answers from maps and records every program that was run.
type fakeHost struct {
	out     map[string][]string // "exe arg arg" -> output lines
	exit    map[string]int
	paths   map[string]string // exe -> path
	files   map[string]string
	runKeys map[string]string
	env     map[string]string
	pipes   map[string]bool
	procs   map[string]bool
	ports   map[int]bool
	arch    string
	ran     []string

	admin    bool
	elevated []string // programs run through RunElevated
	elevExit int
	elevErr  error
	onRun    func(key string) // called before a program "runs", to change what later calls see

	muts      []string                         // everything that was changed, in order
	envs      []string                         // extra environment of each RunEnv call
	onStart   func()                           // called when a program is started detached
	downloads map[string][]byte                // url -> content
	respond   func(key string) ([]string, int) // answers programs that are not in out
}

// pause never waits in tests.
func init() { pause = func(context.Context, time.Duration) {} }

func (h *fakeHost) note(what string) { h.muts = append(h.muts, what) }

func (h *fakeHost) RunEnv(ctx context.Context, env []string, exe string, args []string, onLine func(string)) (int, error) {
	h.envs = append(h.envs, strings.Join(env, ","))
	return h.Run(ctx, exe, args, onLine)
}
func (h *fakeHost) WriteFile(p string, data []byte) error {
	if h.files == nil {
		h.files = map[string]string{}
	}
	h.files[p] = string(data)
	h.note("write " + p)
	return nil
}
func (h *fakeHost) MkdirAll(string) error { return nil }
func (h *fakeHost) RemoveAll(p string) error {
	for f := range h.files {
		if strings.HasPrefix(f, p) {
			delete(h.files, f)
		}
	}
	return nil
}
func (h *fakeHost) SetRunKey(name, value string) error {
	if h.runKeys == nil {
		h.runKeys = map[string]string{}
	}
	h.runKeys[name] = value
	h.note("runkey " + name)
	return nil
}
func (h *fakeHost) DeleteRunKey(name string) error {
	delete(h.runKeys, name)
	h.note("delete runkey " + name)
	return nil
}
func (h *fakeHost) SetUserEnv(name, value string) error {
	if h.env == nil {
		h.env = map[string]string{}
	}
	h.env[name] = value
	h.note("env " + name + "=" + value)
	return nil
}
func (h *fakeHost) KillProcess(image string) error {
	delete(h.procs, image)
	h.note("kill " + image)
	return nil
}
func (h *fakeHost) StartDetached(exe string, args []string) error {
	h.note("start " + exe + " " + strings.Join(args, " "))
	if h.onStart != nil {
		h.onStart()
	}
	return nil
}
func (h *fakeHost) Fetch(_ context.Context, url string, _ int64) ([]byte, error) {
	h.note("fetch " + url)
	if d, ok := h.downloads[url]; ok {
		return d, nil
	}
	return nil, fs.ErrNotExist
}

func (h *fakeHost) IsAdmin() bool { return h.admin }
func (h *fakeHost) RunElevated(_ context.Context, exe string, args []string) (int, error) {
	h.elevated = append(h.elevated, strings.Join(append([]string{exe}, args...), " "))
	return h.elevExit, h.elevErr
}
func (h *fakeHost) CreateFile(p string, data []byte) error {
	if _, ok := h.files[p]; ok {
		return fs.ErrExist
	}
	if h.files == nil {
		h.files = map[string]string{}
	}
	h.files[p] = string(data)
	return nil
}

func (h *fakeHost) Run(_ context.Context, exe string, args []string, onLine func(string)) (int, error) {
	key := strings.Join(append([]string{exe}, args...), " ")
	h.ran = append(h.ran, key)
	if h.onRun != nil {
		h.onRun(key)
	}
	if lines, ok := h.out[key]; ok || h.respond == nil {
		for _, l := range lines {
			onLine(l)
		}
		return h.exit[key], nil
	}
	lines, exit := h.respond(key)
	for _, l := range lines {
		onLine(l)
	}
	return exit, nil
}
func (h *fakeHost) LookPath(exe string) (string, bool) { p, ok := h.paths[exe]; return p, ok }
func (h *fakeHost) ReadFile(p string) ([]byte, error) {
	if s, ok := h.files[p]; ok {
		return []byte(s), nil
	}
	return nil, fs.ErrNotExist
}
func (h *fakeHost) Exists(p string) bool             { _, ok := h.files[p]; return ok }
func (h *fakeHost) RunKey(n string) (string, bool)   { v, ok := h.runKeys[n]; return v, ok }
func (h *fakeHost) UserEnv(n string) (string, bool)  { v, ok := h.env[n]; return v, ok }
func (h *fakeHost) PipeExists(n string) bool         { return h.pipes[n] }
func (h *fakeHost) ProcessRunning(image string) bool { return h.procs[image] }
func (h *fakeHost) PortOpen(p int) bool              { return h.ports[p] }
func (h *fakeHost) Arch() string                     { return h.arch }
func (h *fakeHost) Dirs() Dirs                       { return testDirs }

// fakeExec answers the in-distribution probe with fixed lines.
type fakeExec struct {
	lines []string
	calls int
}

func (e *fakeExec) Run(_ context.Context, _ string, _ wsldocker.Cmd, onLine func(string)) error {
	e.calls++
	for _, l := range e.lines {
		onLine(l)
	}
	return nil
}

func scriptOptions() model.WSLSetupOptions {
	o, _ := Normalize(model.WSLSetupOptions{LinuxUser: "debian", Port: 2375})
	return o
}

// configuredDistro is the inside of a distribution after a finished setup.
func configuredDistro() *wsldocker.Facts {
	return &wsldocker.Facts{
		Distro: "Debian", OS: wsldocker.ParseOSRelease("ID=debian\nVERSION_CODENAME=trixie\n"), Arch: "amd64", Systemd: true, User: "debian",
		Installed: []string{"docker-ce"}, CLIPath: "/usr/bin/docker", Dockerd: true, ServerVersion: "29.1.0",
		DockerActive: true, Docker0: true, TCPPort: 2375, MapCountSet: true,
		WSLConf:     "[boot]\nsystemd=true\n\n[user]\ndefault=debian\n",
		RepoPresent: true, DockerGroup: true, SudoGroup: true, GID1000Used: true,
		Target: "debian", TargetExists: true, TargetInDocker: true, TargetInSudo: true,
	}
}

// configured is a computer on which the setup has finished.
func configured() Facts {
	return Facts{
		Arch: "amd64", Dirs: testDirs,
		WSLInstalled: true, WSLVersion: "WSL version: 2.5.0", Distros: []string{"Debian"}, Running: []string{"Debian"},
		WSLConfigExists: true, WSLConfig: "[wsl2]\nnetworkingMode=mirrored\n[general]\ninstanceIdleTimeout=-1\n",
		PortBusy: true, Distro: configuredDistro(),
		Winget: true, DockerExe: links + `\docker.exe`, BuildxExe: links + `\docker-buildx.exe`, ComposeExe: links + `\docker-compose.exe`,
		PluginDirs:     []string{links},
		ProxyInstalled: "docker-wsl-proxy " + ProxyVersion, ProxyRunning: true, PipeExists: true,
		DockerHost: PipeHost, RunEngine: EngineRunValue("Debian"), RunProxy: ProxyRunValue(testDirs, "Debian"),
	}
}

func stage(t *testing.T, p model.WSLSetupPlan, id string) model.WSLSetupStage {
	t.Helper()
	for _, s := range p.Stages {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no stage %s", id)
	return model.WSLSetupStage{}
}

func commands(s model.WSLSetupStage) string {
	var out []string
	for _, st := range s.Steps {
		out = append(out, st.Command)
	}
	return strings.Join(out, "\n")
}

func TestBuildPlan_ConfiguredComputerHasNothingToDo(t *testing.T) {
	p := BuildPlan(configured(), scriptOptions())
	if !p.NothingToDo || p.DockerHost != PipeHost || len(p.Stages) != 8 {
		t.Fatalf("%+v", p)
	}
	for _, s := range p.Stages {
		want := model.WSLSetupDone
		if s.ID == model.WSLStageVerify {
			want = model.WSLSetupSkipped
		}
		if s.State != want || len(s.Steps) != 0 || s.Steps == nil || s.Warnings == nil || s.Detail == "" {
			t.Errorf("%s: %+v", s.ID, s)
		}
	}
}

func TestBuildPlan_ComputerWithoutWSLInstallsItAndBlocksTheRest(t *testing.T) {
	p := BuildPlan(Facts{Arch: "amd64", Dirs: testDirs, Winget: true}, scriptOptions())
	wsl := stage(t, p, model.WSLStageWSL)
	if wsl.State != model.WSLSetupTodo || !wsl.NeedsAdmin || !wsl.NeedsReboot || commands(wsl) != "wsl.exe --install --no-distribution" {
		t.Fatalf("%+v", wsl)
	}
	for _, s := range p.Stages[1:7] {
		if s.State != model.WSLSetupBlocked || len(s.Steps) != 0 {
			t.Errorf("%s must wait for WSL: %+v", s.ID, s)
		}
	}
	if p.NothingToDo {
		t.Fatal("there is work to do")
	}
}

func TestBuildPlan_FreshWSLListsEveryWindowsStep(t *testing.T) {
	f := Facts{Arch: "arm64", Dirs: testDirs, WSLInstalled: true, Winget: true}
	p := BuildPlan(f, scriptOptions())

	conf := stage(t, p, model.WSLStageWSLConfig)
	if conf.State != model.WSLSetupTodo || commands(conf) != "write C:\\Users\\me\\.wslconfig\nwsl.exe --shutdown" ||
		!strings.Contains(conf.Steps[0].Input, "networkingMode=mirrored") {
		t.Fatalf("%+v", conf)
	}
	if d := stage(t, p, model.WSLStageDistro); commands(d) != "wsl.exe --install -d Debian --no-launch" {
		t.Fatalf("%+v", d)
	}
	if e := stage(t, p, model.WSLStageEngine); e.State != model.WSLSetupTodo || len(e.Steps) != 0 {
		t.Fatalf("the engine steps are not known before the distribution exists: %+v", e)
	}
	cli := stage(t, p, model.WSLStageCLI)
	for _, id := range []string{"Docker.DockerCLI", "Docker.Buildx", "Docker.DockerCompose"} {
		if !strings.Contains(commands(cli), "winget.exe install --id "+id+" -e --source winget --silent") {
			t.Errorf("missing %s:\n%s", id, commands(cli))
		}
	}
	proxy := stage(t, p, model.WSLStageProxy)
	wantProxy := "download https://github.com/koderi-dp/docker-wsl-proxy/releases/download/v0.1.1-koderi.2/docker-wsl-proxy-windows-arm64.zip\n" +
		"set login entry DockerWslProxy\n" +
		`C:\Users\me\AppData\Local\Programs\docker-wsl-proxy\docker-wsl-proxy.exe --distro Debian`
	if commands(proxy) != wantProxy || !strings.Contains(proxy.Steps[0].Why, ProxySHA256["arm64"]) {
		t.Fatalf("%s\n%+v", commands(proxy), proxy.Steps[0])
	}
	if proxy.Steps[1].Input != `conhost.exe --headless "C:\Users\me\AppData\Local\Programs\docker-wsl-proxy\docker-wsl-proxy.exe" --distro Debian` {
		t.Fatalf("run entry: %s", proxy.Steps[1].Input)
	}
	win := stage(t, p, model.WSLStageWindows)
	if commands(win) != "set user variable DOCKER_HOST\nedit C:\\Users\\me\\.docker\\config.json\nset login entry WslDockerEngine" {
		t.Fatalf("%s", commands(win))
	}
	if win.Steps[0].Input != PipeHost || win.Steps[1].Input != links || win.Steps[2].Input != "conhost.exe --headless wsl.exe -d Debian --exec /bin/true" {
		t.Fatalf("%+v", win.Steps)
	}
	if v := stage(t, p, model.WSLStageVerify); v.State != model.WSLSetupTodo {
		t.Fatalf("changes are followed by the tests: %+v", v)
	}
}

func TestBuildPlan_ExistingWSLConfigIsNeverTouchedOnlyWarnedAbout(t *testing.T) {
	f := configured()
	f.WSLConfig = "[wsl2]\nmemory=8GB\n"
	s := stage(t, BuildPlan(f, scriptOptions()), model.WSLStageWSLConfig)
	if s.State != model.WSLSetupDone || len(s.Steps) != 0 || len(s.Warnings) != 2 {
		t.Fatalf("%+v", s)
	}
	f.WSLConfig = "[wsl2]\n networkingMode = Mirrored\n[general]\nvmIdleTimeout=-1\n"
	if s := stage(t, BuildPlan(f, scriptOptions()), model.WSLStageWSLConfig); len(s.Warnings) != 0 {
		t.Fatalf("%v", s.Warnings)
	}
	// Running distributions are not shut down for a new file.
	f.WSLConfigExists, f.WSLConfig = false, ""
	s = stage(t, BuildPlan(f, scriptOptions()), model.WSLStageWSLConfig)
	if commands(s) != `write C:\Users\me\.wslconfig` || len(s.Warnings) != 1 {
		t.Fatalf("%+v", s)
	}
	o := scriptOptions()
	o.NoWSLConfig = true
	if s := stage(t, BuildPlan(f, o), model.WSLStageWSLConfig); s.State != model.WSLSetupSkipped {
		t.Fatalf("%+v", s)
	}
}

func TestBuildPlan_PortTakenBySomethingElseBlocksUnlessForced(t *testing.T) {
	f := configured()
	f.Distro.ServerVersion, f.Distro.DockerActive = "", false
	if s := stage(t, BuildPlan(f, scriptOptions()), model.WSLStageDistro); s.State != model.WSLSetupBlocked || !strings.Contains(s.Detail, "2375") {
		t.Fatalf("%+v", s)
	}
	o := scriptOptions()
	o.Force = true
	if s := stage(t, BuildPlan(f, o), model.WSLStageDistro); s.State != model.WSLSetupDone || len(s.Warnings) != 1 {
		t.Fatalf("%+v", s)
	}
}

func TestBuildPlan_EngineStageFollowsTheDistribution(t *testing.T) {
	f := configured()
	f.Running, f.Distro, f.PortBusy = nil, nil, false
	if s := stage(t, BuildPlan(f, scriptOptions()), model.WSLStageEngine); s.State != model.WSLSetupTodo || !strings.Contains(s.Detail, "stopped") {
		t.Fatalf("a stopped distribution is not known to be set up: %+v", s)
	}

	f = configured()
	f.Distro.TCPPort = 0
	s := stage(t, BuildPlan(f, scriptOptions()), model.WSLStageEngine)
	if s.State != model.WSLSetupTodo || !strings.Contains(commands(s), "tee /etc/systemd/system/docker.service.d/tcp.conf") ||
		!strings.Contains(commands(s), "systemctl restart docker") {
		t.Fatalf("%+v", s)
	}

	f = configured()
	f.Distro = &wsldocker.Facts{Distro: "Debian", OS: wsldocker.ParseOSRelease("ID=debian\nVERSION_CODENAME=trixie\n"), Arch: "amd64",
		User: "root", Target: "debian", Docker0: true}
	f.PortBusy = false
	if s := stage(t, BuildPlan(f, scriptOptions()), model.WSLStageEngine); s.State != model.WSLSetupBlocked || !strings.Contains(s.Detail, "docker0") {
		t.Fatalf("another engine in WSL must block: %+v", s)
	}

	f = configured()
	f.Distro, f.DistroError = nil, "inspecting Debian: exit status 1"
	if s := stage(t, BuildPlan(f, scriptOptions()), model.WSLStageEngine); s.State != model.WSLSetupBlocked {
		t.Fatalf("%+v", s)
	}
}

func TestBuildPlan_CLIStageNeedsWingetOnlyWhenSomethingIsMissing(t *testing.T) {
	f := configured()
	f.Winget = false
	if s := stage(t, BuildPlan(f, scriptOptions()), model.WSLStageCLI); s.State != model.WSLSetupDone {
		t.Fatalf("%+v", s)
	}
	f.BuildxExe = ""
	if s := stage(t, BuildPlan(f, scriptOptions()), model.WSLStageCLI); s.State != model.WSLSetupBlocked || len(s.Steps) != 0 {
		t.Fatalf("%+v", s)
	}
	f.Winget = true
	o := scriptOptions()
	o.Upgrade = true
	got := commands(stage(t, BuildPlan(f, o), model.WSLStageCLI))
	if !strings.Contains(got, "upgrade --id Docker.DockerCLI") || !strings.Contains(got, "install --id Docker.Buildx") || !strings.Contains(got, "upgrade --id Docker.DockerCompose") {
		t.Fatalf("%s", got)
	}
}

func TestBuildPlan_ProxyIsLeftOutWhenThePipeBelongsToAnotherProgram(t *testing.T) {
	f := configured()
	f.ProxyRunning, f.ProxyInstalled, f.RunProxy, f.DockerHost = false, "", "", ""
	p := BuildPlan(f, scriptOptions())
	if s := stage(t, p, model.WSLStageProxy); s.State != model.WSLSetupSkipped || !strings.Contains(s.Detail, "another program") {
		t.Fatalf("%+v", s)
	}
	if p.DockerHost != "tcp://127.0.0.1:2375" || stage(t, p, model.WSLStageWindows).Steps[0].Input != "tcp://127.0.0.1:2375" {
		t.Fatalf("without the proxy DOCKER_HOST is the TCP port: %+v", p)
	}

	o := scriptOptions()
	o.NoProxy, o.Port = true, 0
	p = BuildPlan(f, o)
	if p.DockerHost != "" || strings.Contains(commands(stage(t, p, model.WSLStageWindows)), "DOCKER_HOST") {
		t.Fatalf("with neither proxy nor port DOCKER_HOST is left alone: %+v", p)
	}
}

func TestBuildPlan_ProxyStepsCoverOnlyWhatDiffers(t *testing.T) {
	f := configured()
	f.ProxyRunning, f.PipeExists = false, false
	if got := commands(stage(t, BuildPlan(f, scriptOptions()), model.WSLStageProxy)); !strings.HasSuffix(got, "docker-wsl-proxy.exe --distro Debian") || strings.Contains(got, "conhost") || strings.Contains(got, "\n") {
		t.Fatalf("only a start is needed: %s", got)
	}
	f = configured()
	f.ProxyInstalled = "docker-wsl-proxy 0.1.1-koderi.1"
	s := stage(t, BuildPlan(f, scriptOptions()), model.WSLStageProxy)
	if len(s.Steps) != 2 || !strings.HasPrefix(s.Steps[0].Command, "download ") || !strings.HasSuffix(s.Steps[1].Command, "docker-wsl-proxy.exe --distro Debian") {
		t.Fatalf("another version is replaced and started again: %s", commands(s))
	}
	f = configured()
	f.RunProxy = `conhost.exe --headless "C:\old\docker-wsl-proxy.exe"`
	// A changed login entry means the running copy serves another distribution or path: it is started again.
	s = stage(t, BuildPlan(f, scriptOptions()), model.WSLStageProxy)
	if len(s.Steps) != 2 || s.Steps[0].Command != "set login entry DockerWslProxy" || !strings.HasSuffix(s.Steps[1].Command, "docker-wsl-proxy.exe --distro Debian") {
		t.Fatalf("%s", commands(s))
	}
}

func TestBuildPlan_WindowsStageComparesExactValues(t *testing.T) {
	f := configured()
	f.DockerHost = "tcp://127.0.0.1:2375"
	f.PluginDirs = []string{`c:\users\me\appdata\local\microsoft\winget\links`} // same folder, other case
	f.StalePlugins = []string{`C:\Users\me\.docker\cli-plugins\docker-compose.exe`}
	s := stage(t, BuildPlan(f, scriptOptions()), model.WSLStageWindows)
	if commands(s) != "set user variable DOCKER_HOST" || len(s.Warnings) != 1 || !strings.Contains(s.Detail, "tcp://127.0.0.1:2375") {
		t.Fatalf("%+v", s)
	}
	f = configured()
	f.RunEngine = ""
	o := scriptOptions()
	o.NoAutostart = true
	if s := stage(t, BuildPlan(f, o), model.WSLStageWindows); s.State != model.WSLSetupDone {
		t.Fatalf("%+v", s)
	}
	f.DockerConfigError = "config.json is not valid JSON"
	if s := stage(t, BuildPlan(f, o), model.WSLStageWindows); s.State != model.WSLSetupBlocked {
		t.Fatalf("a broken config.json is not edited: %+v", s)
	}
}

func TestBuildPlan_VerifyRunsOnChangesOrOnRequest(t *testing.T) {
	o := scriptOptions()
	o.Test = true
	p := BuildPlan(configured(), o)
	if stage(t, p, model.WSLStageVerify).State != model.WSLSetupTodo || !p.NothingToDo {
		t.Fatalf("asked-for tests run, and are not a change: %+v", p)
	}
	o.SkipSmokeTest = true
	if stage(t, BuildPlan(configured(), o), model.WSLStageVerify).State != model.WSLSetupSkipped {
		t.Fatal("switched off wins")
	}
}

func TestInspect_ReadsWithoutStartingAStoppedDistribution(t *testing.T) {
	proxy := `C:\Users\me\AppData\Local\Programs\docker-wsl-proxy\docker-wsl-proxy.exe`
	h := &fakeHost{
		arch:  "amd64",
		paths: map[string]string{"wsl.exe": `C:\Windows\System32\wsl.exe`, "docker.exe": links + `\docker.exe`, "winget.exe": "winget.exe"},
		out: map[string][]string{
			"wsl.exe --version":                {"WSL version: 2.5.0", "", "Kernel version: 6.6"},
			"wsl.exe --list --quiet":           {"Ubuntu", "Debian", ""},
			"wsl.exe --list --quiet --running": {"Ubuntu"},
			proxy + " --version":               {"docker-wsl-proxy 0.1.1-koderi.2"},
		},
		files: map[string]string{
			`C:\Users\me\.wslconfig`:                             "[wsl2]\n",
			`C:\Users\me\.docker\config.json`:                    `{"auths":{},"cliPluginsExtraDirs":["C:\\x"]}`,
			`C:\Users\me\.docker\cli-plugins\docker-compose.exe`: "",
			proxy: "",
		},
		runKeys: map[string]string{"WslDockerEngine": "a", "DockerWslProxy": "b"},
		env:     map[string]string{"DOCKER_HOST": PipeHost},
		pipes:   map[string]bool{"docker_engine": true},
		procs:   map[string]bool{"docker-wsl-proxy.exe": true},
		ports:   map[int]bool{2375: true},
	}
	ex := &fakeExec{}
	f := Inspect(context.Background(), h, ex, scriptOptions())
	if ex.calls != 0 || f.Distro != nil {
		t.Fatal("Debian is stopped and must not be started to look inside")
	}
	if !f.WSLInstalled || f.WSLVersion != "WSL version: 2.5.0" || strings.Join(f.Distros, ",") != "Ubuntu,Debian" || strings.Join(f.Running, ",") != "Ubuntu" ||
		!f.WSLConfigExists || !f.PortBusy || !f.Winget || f.DockerExe == "" || f.BuildxExe != "" ||
		strings.Join(f.PluginDirs, ",") != `C:\x` || len(f.StalePlugins) != 1 ||
		f.ProxyInstalled != "docker-wsl-proxy 0.1.1-koderi.2" || !f.ProxyRunning || !f.PipeExists ||
		f.DockerHost != PipeHost || f.RunEngine != "a" || f.RunProxy != "b" {
		t.Fatalf("%+v", f)
	}
	for _, r := range h.ran {
		if !strings.HasPrefix(r, "wsl.exe --version") && !strings.HasPrefix(r, "wsl.exe --list") && r != proxy+" --version" {
			t.Errorf("unexpected program run while inspecting: %s", r)
		}
	}

	// Running: the inside is read, with the user as the probe's argument.
	h.out["wsl.exe --list --quiet --running"] = []string{"Debian"}
	ex.lines = []string{"@@os", "ID=debian", "VERSION_CODENAME=trixie", "@@server", "29.1.0", "@@end"}
	f = Inspect(context.Background(), h, ex, scriptOptions())
	if ex.calls != 1 || f.Distro == nil || f.Distro.ServerVersion != "29.1.0" || f.Distro.Target != "debian" {
		t.Fatalf("%+v", f.Distro)
	}
}

func TestInspect_MissingWSLAndBrokenConfigAreReported(t *testing.T) {
	h := &fakeHost{arch: "amd64", paths: map[string]string{"wsl.exe": "wsl.exe"}, exit: map[string]int{"wsl.exe --version": 1},
		files: map[string]string{`C:\Users\me\.docker\config.json`: "{not json"}}
	f := Inspect(context.Background(), h, &fakeExec{}, scriptOptions())
	if f.WSLInstalled || len(h.ran) != 1 || f.WSLConfigExists || f.DockerConfigError == "" {
		t.Fatalf("%+v ran=%v", f, h.ran)
	}
	h.files[`C:\Users\me\.docker\config.json`] = "  \n"
	if f := Inspect(context.Background(), h, &fakeExec{}, scriptOptions()); f.DockerConfigError != "" {
		t.Fatal("an empty config.json is fine")
	}
}

func TestNormalize_DefaultsAndRejectsBadValues(t *testing.T) {
	o, err := Normalize(model.WSLSetupOptions{})
	if err != nil || o.Distro != "Debian" || o.Port != 0 || o.LinuxUser != "" {
		t.Fatalf("%+v %v", o, err)
	}
	for name, bad := range map[string]model.WSLSetupOptions{
		"distro":    {Distro: "De bian"},
		"injection": {Distro: "Debian;calc"},
		"root":      {LinuxUser: "root"},
		"user":      {LinuxUser: "Bob"},
		"low port":  {Port: 80},
		"high port": {Port: 65536},
	} {
		if _, err := Normalize(bad); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}
