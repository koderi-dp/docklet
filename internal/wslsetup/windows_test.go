package wslsetup

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"docklet/internal/model"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
)

// proxyZip builds a release zip and pins its checksum for the test.
func proxyZip(t *testing.T, entry string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(entry)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = w.Write([]byte("MZ test program"))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	old := ProxySHA256["amd64"]
	ProxySHA256["amd64"] = hex.EncodeToString(sum[:])
	t.Cleanup(func() { ProxySHA256["amd64"] = old })
	return buf.Bytes()
}

// freshHost is a computer with WSL and winget and nothing else. Installing things
// makes them appear, as on a real computer.
func freshHost(t *testing.T) *fakeHost {
	h := &fakeHost{arch: "amd64", paths: map[string]string{"wsl.exe": "wsl.exe", "winget.exe": "winget.exe"},
		out:       map[string][]string{"wsl.exe --version": {"WSL version: 2.5.0"}, proxyExe + " --version": {"docker-wsl-proxy " + ProxyVersion}},
		exit:      map[string]int{},
		pipes:     map[string]bool{},
		procs:     map[string]bool{},
		respond:   dockerAnswers(""),
		downloads: map[string][]byte{ProxyURL("amd64"): proxyZip(t, "docker-wsl-proxy.exe")},
	}
	h.onRun = func(key string) {
		if key == "wsl.exe --install -d Debian --no-launch" {
			h.out["wsl.exe --list --quiet"] = []string{"Debian"}
			h.out["wsl.exe --list --quiet --running"] = []string{"Debian"}
		}
		for id, exe := range map[string]string{"Docker.DockerCLI": "docker.exe", "Docker.Buildx": "docker-buildx.exe", "Docker.DockerCompose": "docker-compose.exe"} {
			if strings.HasPrefix(key, "winget.exe install --id "+id+" ") {
				h.paths[exe] = links + `\` + exe
			}
		}
	}
	h.onStart = func() { h.procs["docker-wsl-proxy.exe"], h.pipes["docker_engine"] = true, true }
	return h
}

func TestRun_FreshWSLIsSetUpCompletelyAndASecondRunChangesNothing(t *testing.T) {
	h := freshHost(t)
	ex := &distroExec{}
	res, log, err := runSetup(h, ex, scriptOptions())
	if err != nil || !res.Changed || len(res.Pending) != 0 || res.Failed() || res.DockerHost != PipeHost {
		t.Fatalf("%v %+v\n%s", err, res, strings.Join(log, "\n"))
	}
	const flags = " -e --source winget --silent --accept-package-agreements --accept-source-agreements"
	wantRan := []string{"wsl.exe --shutdown", "wsl.exe --set-default-version 2", "wsl.exe --install -d Debian --no-launch",
		"winget.exe install --id Docker.DockerCLI" + flags, "winget.exe install --id Docker.Buildx" + flags, "winget.exe install --id Docker.DockerCompose" + flags}
	got := changes(h)
	if len(got) < len(wantRan) || strings.Join(got[:len(wantRan)], "|") != strings.Join(wantRan, "|") {
		t.Fatalf("host commands:\n%s", strings.Join(got, "\n"))
	}
	smoke := strings.Join(got[len(wantRan):], "\n")
	for _, want := range []string{"run --rm alpine:3.21 echo run-ok", "build -q -t dockerwsl-smoke:latest", "compose.yaml -p dockerwsl-smoke run --rm web",
		":/data:ro alpine:3.21 cat /data/hello.txt", "compose.bind.yaml -p dockerwsl-smoke run --rm web", "down --remove-orphans", "rmi -f dockerwsl-smoke:latest"} {
		if !strings.Contains(smoke, want) {
			t.Errorf("smoke tests lack %q:\n%s", want, smoke)
		}
	}
	wantMuts := []string{
		"fetch " + ProxyURL("amd64"), "write " + proxyExe, "runkey DockerWslProxy",
		`start ` + proxyExe + ` --distro Debian`,
		"env DOCKER_HOST=" + PipeHost, `write C:\Users\me\.docker\config.json`, "runkey WslDockerEngine",
	}
	if strings.Join(h.muts[:len(wantMuts)], "|") != strings.Join(wantMuts, "|") {
		t.Fatalf("changes:\n%s", strings.Join(h.muts, "\n"))
	}
	if h.files[`C:\Users\me\.wslconfig`] != DefaultWSLConfig || h.files[proxyExe] != "MZ test program" {
		t.Fatalf("files: %v", h.files)
	}
	var cfg map[string][]string
	if err := json.Unmarshal([]byte(h.files[`C:\Users\me\.docker\config.json`]), &cfg); err != nil || strings.Join(cfg["cliPluginsExtraDirs"], ",") != links {
		t.Fatalf("config.json: %q %v", h.files[`C:\Users\me\.docker\config.json`], err)
	}
	if len(res.Checks) != 9 {
		t.Fatalf("checks: %+v", res.Checks)
	}
	for _, e := range h.envs {
		if e != "DOCKER_HOST="+PipeHost {
			t.Fatalf("docker must be pointed at the configured engine: %q", e)
		}
	}
	for f := range h.files {
		if strings.Contains(f, "dockerwsl-smoke") {
			t.Errorf("smoke test file left behind: %s", f)
		}
	}
	inside := strings.Join(ex.cmds, "\n")
	for _, want := range []string{"/usr/sbin/useradd -m -s /bin/bash debian", "install -y docker-ce", "wsl.exe --terminate Debian", "docker info"} {
		if !strings.Contains(inside, want) {
			t.Errorf("missing %q in:\n%s", want, inside)
		}
	}

	// Second run: nothing is installed, written or started, and no smoke test runs.
	h.ran, h.muts, ex.cmds = nil, nil, nil
	res, log, err = runSetup(h, ex, scriptOptions())
	if err != nil || res.Changed || len(res.Pending) != 0 || res.Failed() || len(changes(h)) != 0 || len(h.muts) != 0 || strings.Join(ex.cmds, ",") != "/bin/true" {
		t.Fatalf("%v %+v ran=%v muts=%v inside=%v\n%s", err, res, changes(h), h.muts, ex.cmds, strings.Join(log, "\n"))
	}
}

func TestRun_ProxyDownloadWithWrongChecksumInstallsNothing(t *testing.T) {
	h := configuredHost()
	delete(h.files, proxyExe)
	h.procs, h.pipes = map[string]bool{}, map[string]bool{}
	h.downloads = map[string][]byte{ProxyURL("amd64"): []byte("not the release")}
	_, _, err := runSetup(h, &distroExec{provisioned: true}, scriptOptions())
	if err == nil || !strings.Contains(err.Error(), "checksum mismatch") || strings.Join(h.muts, "|") != "fetch "+ProxyURL("amd64") {
		t.Fatalf("%v %v", err, h.muts)
	}
	if _, ok := h.files[proxyExe]; ok {
		t.Fatal("an unverified download must not be written")
	}
}

func TestProxyFromZip_NeedsTheProgramInsideAndAKnownArchitecture(t *testing.T) {
	if _, err := proxyFromZip(proxyZip(t, "readme.txt"), "amd64"); err == nil || !strings.Contains(err.Error(), "not in the downloaded zip") {
		t.Fatalf("%v", err)
	}
	if _, err := proxyFromZip([]byte("x"), "riscv64"); err == nil {
		t.Fatal("an unknown architecture has no release")
	}
	if exe, err := proxyFromZip(proxyZip(t, "docker-wsl-proxy.exe"), "amd64"); err != nil || string(exe) != "MZ test program" {
		t.Fatalf("%q %v", exe, err)
	}
}

func TestRun_ProxyThatDoesNotOpenItsPipeLeavesDockerHostOnTCP(t *testing.T) {
	h := configuredHost()
	h.procs, h.pipes, h.env = map[string]bool{}, map[string]bool{}, map[string]string{}
	o := scriptOptions()
	o.SkipSmokeTest = true
	res, log, err := runSetup(h, &distroExec{provisioned: true}, o)
	if err != nil || res.DockerHost != "tcp://127.0.0.1:2375" || res.Failed() {
		t.Fatalf("%v %+v", err, res)
	}
	if got := strings.Join(h.muts, "|"); got != "start "+proxyExe+" --distro Debian|env DOCKER_HOST=tcp://127.0.0.1:2375" {
		t.Fatalf("%s", got)
	}
	if !strings.Contains(strings.Join(log, "\n"), "did not open") {
		t.Fatal("the missing pipe must be reported")
	}
}

func TestRun_FailingProxyIsSwitchedOffAndDockerHostGoesBackToTCP(t *testing.T) {
	h := configuredHost()
	h.respond = dockerAnswers("cat /data/hello.txt") // bind mounts fail
	o := scriptOptions()
	o.Test = true
	res, _, err := runSetup(h, &distroExec{provisioned: true}, o)
	if err != nil || !res.Failed() || res.Changed || res.DockerHost != "tcp://127.0.0.1:2375" {
		t.Fatalf("%v %+v", err, res)
	}
	if got := failedChecks(res); got != `Bind mount C:\... (docker run),docker-wsl-proxy` {
		t.Fatalf("failed checks: %s", got)
	}
	if got := strings.Join(h.muts[len(h.muts)-3:], "|"); got != "kill docker-wsl-proxy.exe|delete runkey DockerWslProxy|env DOCKER_HOST=tcp://127.0.0.1:2375" {
		t.Fatalf("%v", h.muts)
	}

	// Engine unreachable through someone else's pipe: nothing of theirs is touched.
	h = configuredHost()
	delete(h.procs, "docker-wsl-proxy.exe")
	h.env["DOCKER_HOST"] = "tcp://127.0.0.1:2375"
	h.respond = dockerAnswers("version")
	if res, _, _ := runSetup(h, &distroExec{provisioned: true}, scriptOptions()); !res.Failed() || len(h.muts) != 0 {
		t.Fatalf("%+v muts=%v", res, h.muts)
	}
}

func TestRun_UpgradeAsksWingetAndIgnoresNoNewerVersion(t *testing.T) {
	h := configuredHost()
	o := scriptOptions()
	o.Upgrade, o.SkipSmokeTest = true, true
	h.respond = func(key string) ([]string, int) {
		if strings.HasPrefix(key, "winget.exe upgrade") {
			return []string{"No available upgrade found."}, 1
		}
		return dockerAnswers("")(key)
	}
	ex := &distroExec{provisioned: true}
	res, _, err := runSetup(h, ex, o)
	if err != nil || !res.Changed {
		t.Fatalf("%v %+v", err, res)
	}
	got := strings.Join(changes(h), "\n")
	for _, id := range []string{"Docker.DockerCLI", "Docker.Buildx", "Docker.DockerCompose"} {
		if !strings.Contains(got, "winget.exe upgrade --id "+id+" ") {
			t.Errorf("missing upgrade of %s:\n%s", id, got)
		}
	}
	if !strings.Contains(strings.Join(ex.cmds, "\n"), "install -y docker-ce") {
		t.Fatalf("the engine packages are upgraded too: %v", ex.cmds)
	}
}

func TestRun_WithoutProxyDockerHostIsTheTCPPortAndTheConfigFileIsBackedUpOnce(t *testing.T) {
	h := configuredHost()
	h.env = map[string]string{}
	const cfg = `C:\Users\me\.docker\config.json`
	h.files[cfg] = `{"auths":{"ghcr.io":{}},"credsStore":"wincred"}`
	o := scriptOptions()
	o.NoProxy, o.SkipSmokeTest = true, true
	res, _, err := runSetup(h, &distroExec{provisioned: true}, o)
	if err != nil || res.DockerHost != "tcp://127.0.0.1:2375" || res.Failed() {
		t.Fatalf("%v %+v", err, res)
	}
	if h.files[cfg+".bak-before-setup"] != `{"auths":{"ghcr.io":{}},"credsStore":"wincred"}` {
		t.Fatalf("backup: %q", h.files[cfg+".bak-before-setup"])
	}
	var got map[string]json.RawMessage
	var auths bytes.Buffer
	if err := json.Unmarshal([]byte(h.files[cfg]), &got); err == nil {
		_ = json.Compact(&auths, got["auths"])
	}
	if string(got["credsStore"]) != `"wincred"` || auths.String() != `{"ghcr.io":{}}` || len(got) != 3 {
		t.Fatalf("other keys must survive: %s", h.files[cfg])
	}
	for _, m := range h.muts {
		if strings.Contains(m, "DockerWslProxy") || strings.HasPrefix(m, "start ") || strings.HasPrefix(m, "kill ") {
			t.Errorf("the proxy is switched off but was touched: %s", m)
		}
	}
}

func TestAddPluginDir_KeepsOtherKeysAndIsIdempotent(t *testing.T) {
	out, changed, err := AddPluginDir(nil, `C:\links`)
	if err != nil || !changed || string(out) != "{\n\t\"cliPluginsExtraDirs\": [\n\t\t\"C:\\\\links\"\n\t]\n}\n" {
		t.Fatalf("%q %v %v", out, changed, err)
	}
	if again, changed, err := AddPluginDir(out, `c:\LINKS`); err != nil || changed || string(again) != string(out) {
		t.Fatalf("the same folder in another case is already there: %q %v %v", again, changed, err)
	}
	out, changed, err = AddPluginDir([]byte(`{"cliPluginsExtraDirs":["C:\\a"],"detachKeys":"ctrl-<,q"}`), `C:\b`)
	if err != nil || !changed || !strings.Contains(string(out), `"C:\\a",`) || !strings.Contains(string(out), `"C:\\b"`) || !strings.Contains(string(out), `"detachKeys": "ctrl-<,q"`) {
		t.Fatalf("%s %v %v", out, changed, err)
	}
	for _, bad := range []string{"{not json", `{"cliPluginsExtraDirs":"C:\\a"}`, `[]`} {
		if _, _, err := AddPluginDir([]byte(bad), `C:\b`); err == nil {
			t.Errorf("%q must be refused, not overwritten", bad)
		}
	}
}

// Without a pipe of its own and without a TCP port DOCKER_HOST is left alone. The
// checks must then ask docker with no DOCKER_HOST at all, as a new terminal would,
// and not with one this program inherited from wherever it was started.
func TestVerify_WithoutADockerHostAsksWithAnEmptyOne(t *testing.T) {
	h := configuredHost()
	h.env, h.runKeys, h.ports = nil, nil, nil
	o, _ := Normalize(model.WSLSetupOptions{NoProxy: true, NoAutostart: true, NoWSLConfig: true, SkipSmokeTest: true})
	res, _, err := runSetup(h, &distroExec{provisioned: true}, o)
	if err != nil || len(res.Checks) == 0 || len(h.envs) == 0 {
		t.Fatalf("%v %+v %v", err, res, h.envs)
	}
	for _, e := range h.envs {
		if e != "DOCKER_HOST=" {
			t.Fatalf("docker was asked with %q", e)
		}
	}
}
