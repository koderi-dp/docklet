package wsldocker

import (
	"context"
	"strings"
	"testing"
)

const aptCmd = "env DEBIAN_FRONTEND=noninteractive apt-get -o DPkg::Lock::Timeout=120 "

// scriptOptions are the choices the PowerShell setup script makes.
func scriptOptions() Options {
	return Options{LinuxUser: "debian", Port: 2375, MapCount: true}
}

// freshDebian is a just installed Debian: root only, no systemd, nothing of Docker.
func freshDebian() Facts {
	return Facts{Distro: "Debian", OS: ParseOSRelease(debianOSRelease), Arch: "amd64", User: "root", Target: "debian"}
}

// configuredDebian is what a finished setup looks like.
func configuredDebian() Facts {
	return Facts{
		Distro: "Debian", OS: ParseOSRelease(debianOSRelease), Arch: "amd64", Systemd: true, User: "debian",
		Installed: []string{"docker-ce"}, CLIPath: "/usr/bin/docker", Dockerd: true, ServerVersion: "29.1.0",
		DockerActive: true, Docker0: true, TCPPort: 2375, MapCountSet: true,
		WSLConf:     "[boot]\nsystemd=true\n\n[user]\ndefault=debian\n",
		RepoPresent: true, DockerGroup: true, SudoGroup: true, GID1000Used: true,
		Target: "debian", TargetExists: true, TargetInDocker: true, TargetInSudo: true,
	}
}

func TestProvision_FreshDebianGetsEverythingInTheOrderThatNeedsOneStart(t *testing.T) {
	p := BuildProvisionPlan(freshDebian(), scriptOptions())
	if !p.Supported || p.DaemonStart != "systemd" || p.Preflight(false) != nil {
		t.Fatalf("%+v", p)
	}
	want := []string{
		"/usr/sbin/groupadd -g 1000 docker",
		"/usr/sbin/useradd -m -s /bin/bash debian",
		"install -m 0755 -d /etc/systemd/system/docker.service.d",
		"tee /etc/systemd/system/docker.service.d/tcp.conf",
		"tee /etc/sysctl.d/10-map-count.conf",
		"sh -c 'echo 1048576 > /proc/sys/vm/max_map_count'",
		"edit /etc/wsl.conf",
		aptCmd + "update",
		aptCmd + "install -y ca-certificates curl",
		"install -m 0755 -d /etc/apt/keyrings",
		"curl -fsSL https://download.docker.com/linux/debian/gpg -o /etc/apt/keyrings/docker.asc",
		"chmod a+r /etc/apt/keyrings/docker.asc",
		"tee /etc/apt/sources.list.d/docker.sources",
		aptCmd + "update",
		aptCmd + "install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin",
		aptCmd + "install -y sudo",
		"/usr/sbin/usermod -aG sudo,docker debian",
		"wsl.exe --terminate Debian",
		"systemctl enable --now docker",
		"docker version",
		"docker info",
	}
	if got := commands(p.Steps); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("steps:\n%s", strings.Join(got, "\n"))
	}
	dropin := stepAbout(t, p.Steps, "tcp.conf").Cmd.Stdin
	if !strings.Contains(dropin, "ExecStart=\nExecStart=/usr/bin/dockerd -H fd:// -H tcp://127.0.0.1:2375 --containerd=") {
		t.Fatalf("drop-in: %q", dropin)
	}
	edit := stepAbout(t, p.Steps, "wsl.conf").Edit
	if got := edit.Transform(""); got != "[boot]\nsystemd=true\n\n[user]\ndefault=debian\n" {
		t.Fatalf("wsl.conf: %q", got)
	}
	mustContain(t, p.Notes, "passwd debian")
	mustContain(t, p.Notes, "without authentication")
}

func TestProvision_ConfiguredDistributionHasNothingToDo(t *testing.T) {
	p := BuildProvisionPlan(configuredDebian(), scriptOptions())
	if !p.NothingToDo() || len(p.Steps) != 0 || p.Preflight(false) != nil {
		t.Fatalf("a configured distribution must be left alone: %v %+v", commands(p.Steps), p)
	}
	// The script wrote docker.list instead of docker.sources: the repository is not written again.
	f := configuredDebian()
	f.WSLConf = "[boot]\nsystemd=true\n[user]\ndefault=debian\n[network]\nhostname=box\n"
	if p := BuildProvisionPlan(f, scriptOptions()); !p.NothingToDo() {
		t.Fatalf("other wsl.conf content must not count as a difference: %v", commands(p.Steps))
	}
}

func TestProvision_OnlyTheMissingPartIsDone(t *testing.T) {
	cases := map[string]struct {
		change func(*Facts)
		opts   func(*Options)
		want   []string
	}{
		"port changed: reload and restart, no reinstall": {
			change: func(f *Facts) { f.TCPPort = 2376 },
			want: []string{"install -m 0755 -d /etc/systemd/system/docker.service.d", "tee /etc/systemd/system/docker.service.d/tcp.conf",
				"systemctl daemon-reload", "systemctl restart docker", "docker version", "docker info"},
		},
		"daemon stopped: started": {
			change: func(f *Facts) { f.ServerVersion, f.DockerActive = "", false },
			want:   []string{"systemctl enable --now docker", "docker version", "docker info"},
		},
		"user not in the groups": {
			change: func(f *Facts) { f.TargetInDocker = false },
			want:   []string{"/usr/sbin/usermod -aG sudo,docker debian", "docker version", "docker info"},
		},
		"default user not applied yet: restart only": {
			change: func(f *Facts) { f.User = "root" },
			want:   []string{"wsl.exe --terminate Debian", "systemctl enable --now docker", "docker version", "docker info"},
		},
		"sudo missing on an installed engine refreshes apt first": {
			change: func(f *Facts) { f.SudoGroup, f.TargetInSudo = false, false },
			want: []string{aptCmd + "update", aptCmd + "install -y sudo", "/usr/sbin/usermod -aG sudo,docker debian",
				"docker version", "docker info"},
		},
		"upgrade reinstalls the packages": {
			opts: func(o *Options) { o.Upgrade = true },
			want: []string{aptCmd + "update",
				aptCmd + "install -y docker-ce docker-ce-cli containerd.io docker-buildx-plugin docker-compose-plugin",
				"docker version", "docker info"},
		},
		"map count file missing": {
			change: func(f *Facts) { f.MapCountSet = false },
			want: []string{"tee /etc/sysctl.d/10-map-count.conf", "sh -c 'echo 1048576 > /proc/sys/vm/max_map_count'",
				"docker version", "docker info"},
		},
	}
	for name, c := range cases {
		f, o := configuredDebian(), scriptOptions()
		if c.change != nil {
			c.change(&f)
		}
		if c.opts != nil {
			c.opts(&o)
		}
		if got := commands(BuildProvisionPlan(f, o).Steps); strings.Join(got, "\n") != strings.Join(c.want, "\n") {
			t.Errorf("%s:\n%s", name, strings.Join(got, "\n"))
		}
	}
}

func TestProvision_ExistingRepositoryFileAndGroupAreKept(t *testing.T) {
	f := freshDebian()
	f.RepoPresent, f.DockerGroup, f.GID1000Used = true, true, true
	got := commands(BuildProvisionPlan(f, scriptOptions()).Steps)
	mustNotContain(t, got, "docker.sources")
	mustNotContain(t, got, "docker.asc")
	mustNotContain(t, got, "groupadd")
	mustContain(t, got, "install -y docker-ce")

	f = freshDebian()
	f.GID1000Used = true
	mustContain(t, commands(BuildProvisionPlan(f, scriptOptions()).Steps), "/usr/sbin/groupadd docker")
}

func TestProvision_ZeroOptionsInstallLikeTheInstallPlanAndTouchNothingElse(t *testing.T) {
	f := debianFacts() // no systemd, default user bob
	got := commands(BuildProvisionPlan(f, Options{}).Steps)
	want := commands(BuildPlan(f).Steps)
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	running := configuredDebian()
	running.Target, running.TCPPort, running.MapCountSet, running.WSLConf = "", 0, false, ""
	if p := BuildProvisionPlan(running, Options{}); !p.NothingToDo() {
		t.Fatalf("a running engine needs nothing without options: %v", commands(p.Steps))
	}
}

func TestProvision_ForeignDocker0StopsUnlessForced(t *testing.T) {
	f := freshDebian()
	f.Docker0 = true
	if err := BuildProvisionPlan(f, scriptOptions()).Preflight(false); err == nil || !strings.Contains(err.Error(), "docker0") {
		t.Fatalf("another engine in WSL must stop the setup: %v", err)
	}
	o := scriptOptions()
	o.Force = true
	if err := BuildProvisionPlan(f, o).Preflight(false); err != nil {
		t.Fatalf("force must continue: %v", err)
	}
	// docker0 of this distribution's own engine is not foreign, running or stopped.
	own := configuredDebian()
	own.ServerVersion, own.DockerActive = "", false
	if own.ForeignDocker0() || configuredDebian().ForeignDocker0() {
		t.Fatal("the own engine's docker0 is not foreign")
	}
}

func TestProvision_ConflictingPackagesNeedConfirmationOnlyWhenInstalling(t *testing.T) {
	f := freshDebian()
	f.Installed = []string{"docker.io"}
	p := BuildProvisionPlan(f, scriptOptions())
	if p.Preflight(false) == nil || p.Preflight(true) != nil {
		t.Fatal("removal must be confirmed")
	}
	mustContain(t, commands(p.Steps), "remove -y docker.io")
}

func TestProvision_RefusesWhatItCannotDo(t *testing.T) {
	desktop := freshDebian()
	desktop.CLIPath, desktop.DesktopStub = "/usr/bin/docker", true
	fedora := Facts{Distro: "F", OS: ParseOSRelease(fedoraOSRelease), Arch: "amd64", Target: "debian"}
	notInspected := freshDebian()
	notInspected.Target = ""
	cases := map[string]struct {
		f Facts
		o Options
	}{
		"docker desktop":    {desktop, scriptOptions()},
		"fedora":            {fedora, scriptOptions()},
		"user root":         {freshDebian(), Options{LinuxUser: "root"}},
		"bad user":          {freshDebian(), Options{LinuxUser: "Bad Name"}},
		"low port":          {freshDebian(), Options{LinuxUser: "debian", Port: 80}},
		"user not looked":   {notInspected, scriptOptions()},
		"port out of range": {freshDebian(), Options{LinuxUser: "debian", Port: 70000}},
	}
	for name, c := range cases {
		p := BuildProvisionPlan(c.f, c.o)
		if p.Supported || len(p.Steps) != 0 || p.Reason == "" || p.Preflight(true) == nil || p.NothingToDo() {
			t.Errorf("%s: %+v", name, p)
		}
	}
}

func TestParseFacts_ReadsTheProvisioningSections(t *testing.T) {
	out := probeOutput("@@os", debianOSRelease, "@@init", "systemd", "@@user", "debian", "@@pkgs", "docker-ce", "@@server", "",
		"@@active", "active", "@@docker0", "yes",
		"@@dropin", "[Service]", "ExecStart=", "ExecStart=/usr/bin/dockerd -H fd:// -H tcp://127.0.0.1:2375 --containerd=/run/containerd/containerd.sock",
		"@@mapcount", "yes", "@@wslconf", "[boot]", "systemd=true", "", "[user]", "default=debian", "",
		"@@repo", "list", "@@groups", "docker", "sudo", "gid1000", "@@target", "exists", "group:debian", "group:sudo", "group:docker", "@@end")
	f := parseFacts("Debian", out)
	if !f.DockerActive || !f.Docker0 || f.TCPPort != 2375 || !f.MapCountSet || !f.RepoPresent || !f.DockerGroup || !f.SudoGroup ||
		!f.GID1000Used || !f.TargetExists || !f.TargetInDocker || !f.TargetInSudo {
		t.Fatalf("%+v", f)
	}
	if f.WSLConf != "[boot]\nsystemd=true\n\n[user]\ndefault=debian\n" {
		t.Fatalf("wsl.conf: %q", f.WSLConf)
	}
	if !f.Up() || f.ForeignDocker0() {
		t.Fatal("an active service counts as up even when the daemon does not answer this user")
	}
	empty := parseFacts("D", probeOutput("@@active", "inactive", "@@docker0", "@@dropin", "@@mapcount", "@@wslconf", "@@repo", "@@groups", "@@target", "@@end"))
	if empty.DockerActive || empty.Docker0 || empty.TCPPort != 0 || empty.WSLConf != "" || empty.RepoPresent || empty.TargetExists {
		t.Fatalf("%+v", empty)
	}
	// A port in a comment or another address is not the listener.
	if dropinPort([]string{"# ExecStart=/usr/bin/dockerd -H tcp://127.0.0.1:2375", "ExecStart=/usr/bin/dockerd -H tcp://0.0.0.0:2375"}) != 0 {
		t.Fatal("only an ExecStart line with the loopback address counts")
	}
}

func TestDetectFor_PassesTheUserAsAnArgumentAndRejectsBadNames(t *testing.T) {
	ex := &fakeExec{}
	f, err := DetectFor(context.Background(), ex, "Debian", Target{User: "debian"})
	if err != nil || f.Target != "debian" {
		t.Fatalf("%v %+v", err, f)
	}
	argv := ex.calls[0].Argv
	if len(argv) != 5 || argv[2] != factsScript || argv[4] != "debian" || ex.calls[0].Root {
		t.Fatalf("the script must stay constant and the name a separate argument: %q", argv[3:])
	}
	if _, err := DetectFor(context.Background(), ex, "Debian", Target{User: "x; rm -rf /"}); err == nil || len(ex.calls) != 1 {
		t.Fatal("a bad user name must not reach the distribution")
	}
}

func TestSetDefaultUser_KeepsOtherContentAndIsIdempotent(t *testing.T) {
	cases := map[string]string{
		"":                              "[user]\ndefault=debian\n",
		"[boot]\nsystemd=true\n":        "[boot]\nsystemd=true\n\n[user]\ndefault=debian\n",
		"[user]\ndefault=root\n":        "[user]\ndefault=debian\n",
		"[user]\n\n[boot]\ncommand=x\n": "[user]\ndefault=debian\n\n[boot]\ncommand=x\n",
		"# mine\n[USER]\ndefault = a\n[network]\nhostname=h\n": "# mine\n[USER]\ndefault=debian\n[network]\nhostname=h\n",
	}
	for in, want := range cases {
		got := SetDefaultUser(in, "debian")
		if got != want {
			t.Errorf("input %q:\n got %q\nwant %q", in, got, want)
		}
		if again := SetDefaultUser(got, "debian"); again != got {
			t.Errorf("input %q is not idempotent: %q", in, again)
		}
	}
}

// stepAbout returns the first step whose command line contains part.
func stepAbout(t *testing.T, steps []Step, part string) Step {
	t.Helper()
	for i, c := range commands(steps) {
		if strings.Contains(c, part) {
			return steps[i]
		}
	}
	t.Fatalf("no step about %s", part)
	return Step{}
}
