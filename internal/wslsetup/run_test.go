package wslsetup

import (
	"context"
	"errors"
	"strings"
	"testing"

	"docklet/internal/model"
	"docklet/internal/wsldocker"
)

const proxyExe = `C:\Users\me\AppData\Local\Programs\docker-wsl-proxy\docker-wsl-proxy.exe`

var (
	freshProbe = []string{"@@os", "ID=debian", "VERSION_CODENAME=trixie", "@@arch", "amd64", "@@init", "init", "@@user", "root", "@@end"}

	configuredProbe = []string{"@@os", "ID=debian", "VERSION_CODENAME=trixie", "@@arch", "amd64", "@@init", "systemd", "@@user", "debian",
		"@@pkgs", "docker-ce", "@@cli", "/usr/bin/docker", "@@dockerd", "/usr/bin/dockerd", "@@server", "29.1.0", "@@active", "active", "@@docker0", "yes",
		"@@dropin", "ExecStart=/usr/bin/dockerd -H fd:// -H tcp://127.0.0.1:2375 --containerd=/run/containerd/containerd.sock",
		"@@mapcount", "yes", "@@wslconf", "[boot]", "systemd=true", "", "[user]", "default=debian", "@@repo", "sources",
		"@@groups", "docker", "sudo", "gid1000", "@@target", "exists", "group:sudo", "group:docker", "@@end"}
)

// distroExec plays a distribution: it records every command and answers the probe
// with fresh lines until the provisioning has finished (`docker info` ran).
type distroExec struct {
	cmds        []string
	provisioned bool
	fail        string // a command containing this fails
}

func (e *distroExec) Run(_ context.Context, _ string, c wsldocker.Cmd, onLine func(string)) error {
	d := wsldocker.Display(c)
	if len(c.Argv) > 2 && c.Argv[0] == "sh" && strings.Contains(c.Argv[2], "@@os") {
		lines := freshProbe
		if e.provisioned {
			lines = configuredProbe
		}
		for _, l := range lines {
			onLine(l)
		}
		return nil
	}
	e.cmds = append(e.cmds, d)
	if e.fail != "" && strings.Contains(d, e.fail) {
		return errors.New("exit status 100")
	}
	if d == "docker info" {
		e.provisioned = true
	}
	return nil
}

// configuredHost is a computer on which the whole setup has finished.
func configuredHost() *fakeHost {
	return &fakeHost{
		arch: "amd64",
		paths: map[string]string{"wsl.exe": `C:\Windows\System32\wsl.exe`, "winget.exe": "winget.exe",
			"docker.exe": links + `\docker.exe`, "docker-buildx.exe": links + `\docker-buildx.exe`, "docker-compose.exe": links + `\docker-compose.exe`},
		out: map[string][]string{
			"wsl.exe --version":                {"WSL version: 2.5.0"},
			"wsl.exe --list --quiet":           {"Debian"},
			"wsl.exe --list --quiet --running": {"Debian"},
			proxyExe + " --version":            {"docker-wsl-proxy " + ProxyVersion},
		},
		exit: map[string]int{},
		files: map[string]string{
			`C:\Users\me\.wslconfig`:          "[wsl2]\nmemory=8GB\n",
			`C:\Users\me\.docker\config.json`: `{"cliPluginsExtraDirs":["C:\\Users\\me\\AppData\\Local\\Microsoft\\WinGet\\Links"]}`,
			proxyExe:                          "",
		},
		runKeys: map[string]string{"WslDockerEngine": EngineRunValue("Debian"), "DockerWslProxy": ProxyRunValue(testDirs, "Debian")},
		env:     map[string]string{"DOCKER_HOST": PipeHost},
		pipes:   map[string]bool{"docker_engine": true},
		procs:   map[string]bool{"docker-wsl-proxy.exe": true},
		ports:   map[int]bool{2375: true},
	}
}

// changes are the programs run that are not one of Inspect's read-only questions.
func changes(h *fakeHost) []string {
	var out []string
	for _, r := range h.ran {
		if r == "wsl.exe --version" || strings.HasPrefix(r, "wsl.exe --list") || strings.HasSuffix(r, "docker-wsl-proxy.exe --version") {
			continue
		}
		out = append(out, r)
	}
	return out
}

func runSetup(h *fakeHost, ex wsldocker.Exec, o model.WSLSetupOptions) (Result, []string, error) {
	var log []string
	res, err := Run(context.Background(), h, ex, o, Reporter{
		Stage: func(t string) { log = append(log, "==> "+t) },
		Log:   func(l string) { log = append(log, l) },
	})
	return res, log, err
}

func TestRun_ConfiguredComputerIsLeftExactlyAsItIs(t *testing.T) {
	h := configuredHost()
	ex := &distroExec{provisioned: true}
	before := len(h.files)
	res, log, err := runSetup(h, ex, scriptOptions())
	if err != nil || res.Changed || len(res.Pending) != 0 {
		t.Fatalf("%v %+v\n%s", err, res, strings.Join(log, "\n"))
	}
	if c := changes(h); len(c) != 0 || len(h.elevated) != 0 || len(h.files) != before || h.files[`C:\Users\me\.wslconfig`] != "[wsl2]\nmemory=8GB\n" {
		t.Fatalf("nothing may be run or written: %v %v", c, h.elevated)
	}
	// Starting an already running distribution is the only command inside it.
	if strings.Join(ex.cmds, "\n") != "/bin/true" {
		t.Fatalf("commands inside the distribution: %v", ex.cmds)
	}
	if !strings.Contains(strings.Join(log, "\n"), "WARNING: networkingMode=mirrored is not set") {
		t.Fatal("an existing .wslconfig is warned about, not changed")
	}
}

func TestRun_MissingWSLIsInstalledElevatedAndAsksForARestart(t *testing.T) {
	newHost := func() *fakeHost {
		return &fakeHost{arch: "amd64", paths: map[string]string{"wsl.exe": "wsl.exe"}, exit: map[string]int{"wsl.exe --version": 1}}
	}
	h := newHost()
	res, _, err := runSetup(h, &distroExec{}, scriptOptions())
	if !errors.Is(err, ErrRebootRequired) || !res.Changed || strings.Join(h.elevated, "|") != "wsl.exe --install --no-distribution" || len(changes(h)) != 0 || len(h.files) != 0 {
		t.Fatalf("%v %+v elevated=%v ran=%v", err, res, h.elevated, h.ran)
	}

	h = newHost()
	h.admin = true
	if _, _, err := runSetup(h, &distroExec{}, scriptOptions()); !errors.Is(err, ErrRebootRequired) || len(h.elevated) != 0 ||
		strings.Join(changes(h), "|") != "wsl.exe --install --no-distribution" {
		t.Fatalf("an administrator needs no prompt: %v %v", err, h.ran)
	}

	h = newHost()
	h.elevErr = ErrElevationDeclined
	if res, _, err := runSetup(h, &distroExec{}, scriptOptions()); !errors.Is(err, ErrElevationDeclined) || errors.Is(err, ErrRebootRequired) || res.Changed {
		t.Fatalf("a declined prompt is a failure, not a restart: %v", err)
	}

	h = newHost()
	h.elevExit = 5
	if _, _, err := runSetup(h, &distroExec{}, scriptOptions()); err == nil || errors.Is(err, ErrRebootRequired) || !strings.Contains(err.Error(), "exit code 5") {
		t.Fatalf("%v", err)
	}

	h = &fakeHost{arch: "amd64"}
	if _, _, err := runSetup(h, &distroExec{}, scriptOptions()); err == nil || !strings.Contains(err.Error(), "wsl.exe was not found") {
		t.Fatalf("%v", err)
	}
}

func TestRun_FreshWSLGetsConfigDistributionAndEngineThenReportsTheWindowsSide(t *testing.T) {
	h := &fakeHost{arch: "amd64", paths: map[string]string{"wsl.exe": "wsl.exe", "winget.exe": "winget.exe"},
		out: map[string][]string{"wsl.exe --version": {"WSL version: 2.5.0"}}, exit: map[string]int{"wsl.exe --list --quiet --running": 1}}
	h.onRun = func(key string) {
		if key == "wsl.exe --install -d Debian --no-launch" {
			h.out["wsl.exe --list --quiet"] = []string{"Debian"}
		}
	}
	ex := &distroExec{}
	res, log, err := runSetup(h, ex, scriptOptions())
	if err != nil || !res.Changed {
		t.Fatalf("%v %+v\n%s", err, res, strings.Join(log, "\n"))
	}
	if got := strings.Join(changes(h), "|"); got != "wsl.exe --shutdown|wsl.exe --set-default-version 2|wsl.exe --install -d Debian --no-launch" {
		t.Fatalf("host commands: %s", got)
	}
	if h.files[`C:\Users\me\.wslconfig`] != DefaultWSLConfig {
		t.Fatalf(".wslconfig: %q", h.files[`C:\Users\me\.wslconfig`])
	}
	inside := strings.Join(ex.cmds, "\n")
	for _, want := range []string{"/bin/true\n", "/usr/sbin/useradd -m -s /bin/bash debian", "tee /etc/systemd/system/docker.service.d/tcp.conf",
		"install -y docker-ce", "wsl.exe --terminate Debian", "systemctl enable --now docker\ndocker version\ndocker info"} {
		if !strings.Contains(inside, want) {
			t.Errorf("missing %q in:\n%s", want, inside)
		}
	}
	var pending []string
	for _, s := range res.Pending {
		pending = append(pending, s.ID)
	}
	// The distribution is not in the fake's running list, so its engine cannot be judged in the last look.
	if got := strings.Join(pending, ","); got != "engine,cli,proxy,windows" {
		t.Fatalf("pending: %s", got)
	}
}

func TestRun_StopsAtTheFirstFailureAndNamesTheStage(t *testing.T) {
	h := configuredHost()
	h.ports = nil
	ex := &distroExec{fail: "install -y docker-ce"}
	res, _, err := runSetup(h, ex, scriptOptions())
	if err == nil || !res.Changed || !strings.Contains(err.Error(), "Docker Engine inside Debian") || !strings.Contains(err.Error(), "Install Docker Engine") {
		t.Fatalf("%v %+v", err, res)
	}
	if strings.Contains(strings.Join(ex.cmds, "\n"), "usermod") {
		t.Fatal("nothing runs after the failed step")
	}

	// Something else on the port: nothing is installed.
	h = configuredHost()
	h.out["wsl.exe --list --quiet --running"] = nil
	ex = &distroExec{}
	if _, _, err := runSetup(h, ex, scriptOptions()); err == nil || !strings.Contains(err.Error(), "2375") || len(ex.cmds) != 0 || len(changes(h)) != 0 {
		t.Fatalf("%v cmds=%v ran=%v", err, ex.cmds, changes(h))
	}

	// Another engine's docker0: the distribution is started and inspected, then left alone.
	h = configuredHost()
	h.ports = nil
	ex = &distroExec{}
	o := scriptOptions()
	foreign := &foreignExec{}
	if _, _, err := runSetup(h, foreign, o); err == nil || !strings.Contains(err.Error(), "docker0") || len(foreign.cmds) != 0 {
		t.Fatalf("%v %v", err, foreign.cmds)
	}
}

// foreignExec is a fresh distribution that sees another engine's docker0.
type foreignExec struct{ cmds []string }

func (e *foreignExec) Run(_ context.Context, _ string, c wsldocker.Cmd, onLine func(string)) error {
	if c.Argv[0] == "sh" {
		for _, l := range append(append([]string{}, freshProbe[:len(freshProbe)-1]...), "@@docker0", "yes", "@@end") {
			onLine(l)
		}
		return nil
	}
	if c.Argv[0] != "/bin/true" {
		e.cmds = append(e.cmds, wsldocker.Display(c))
	}
	return nil
}

func TestRun_CancelledContextDoesNothing(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	h := configuredHost()
	if _, err := Run(ctx, h, &distroExec{}, scriptOptions(), Reporter{}); !errors.Is(err, context.Canceled) || len(h.ran) != 0 {
		t.Fatalf("%v %v", err, h.ran)
	}
}
