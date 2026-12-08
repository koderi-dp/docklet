package wsldocker

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"docklet/internal/model"
)

// conflictingPackages are the distro packages Docker's guide removes before installing docker-ce.
var conflictingPackages = []string{
	"docker.io", "docker-compose", "docker-compose-v2", "docker-doc", "docker-buildx", "podman-docker", "containerd", "runc",
}

const dockerCE = "docker-ce"

// factsScript is constant: nothing from the user is ever interpolated into it.
// The Linux user to look up is its first positional argument ($1), empty for none.
// /proc/1/comm is read instead of `ps` because minimal images do not ship procps.
const factsScript = `
echo '@@os'; cat /etc/os-release 2>/dev/null
echo '@@arch'; dpkg --print-architecture 2>/dev/null || uname -m
echo '@@init'; cat /proc/1/comm 2>/dev/null
echo '@@user'; id -un 2>/dev/null
echo '@@pkgs'
for p in docker-ce docker.io docker-compose docker-compose-v2 docker-doc docker-buildx podman-docker containerd runc; do
  dpkg-query -W -f='${Status}' "$p" 2>/dev/null | grep -q 'install ok installed' && echo "$p"
done
echo '@@cli'
# Only a docker inside the distribution counts: Windows programs on PATH (/mnt/...) are not an engine here.
bin=
oldifs=$IFS; IFS=:
for d in $PATH; do
  case "$d" in /mnt/*) continue ;; esac
  if [ -x "$d/docker" ]; then bin="$d/docker"; break; fi
done
IFS=$oldifs
if [ -n "$bin" ]; then
  echo "$bin"; readlink -f "$bin"
  head -c 4000 "$bin" 2>/dev/null | grep -qai 'docker desktop' && echo desktop-stub
fi
echo '@@dockerd'; command -v dockerd
echo '@@server'; [ -n "$bin" ] && "$bin" version --format '{{.Server.Version}}' 2>/dev/null
echo '@@active'; systemctl is-active docker 2>/dev/null
echo '@@docker0'; [ -e /sys/class/net/docker0 ] && echo yes
echo '@@dropin'; cat /etc/systemd/system/docker.service.d/tcp.conf 2>/dev/null
echo '@@mapcount'; [ -f /etc/sysctl.d/10-map-count.conf ] && echo yes
echo '@@wslconf'; cat /etc/wsl.conf 2>/dev/null
echo '@@repo'
[ -f /etc/apt/sources.list.d/docker.sources ] && echo sources
grep -qs download.docker.com /etc/apt/sources.list.d/docker.list && echo list
echo '@@groups'
getent group docker >/dev/null 2>&1 && echo docker
getent group sudo >/dev/null 2>&1 && echo sudo
getent group 1000 >/dev/null 2>&1 && echo gid1000
echo '@@target'
if [ -n "${1:-}" ] && id -u "$1" >/dev/null 2>&1; then
  echo exists
  for g in $(id -nG "$1" 2>/dev/null); do echo "group:$g"; done
fi
echo '@@end'
`

// Facts is what was found inside one running distribution.
type Facts struct {
	Distro        string
	OS            OSRelease
	Arch          string
	Systemd       bool // systemd is PID 1
	User          string
	Installed     []string // watched packages that are installed (includes docker-ce when present)
	CLIPath       string   // path of `docker`, empty when absent
	DesktopStub   bool     // docker is Docker Desktop's WSL integration proxy
	Dockerd       bool
	ServerVersion string // set when the daemon answers

	DockerActive bool   // systemd reports the docker service as active
	Docker0      bool   // a docker0 network interface exists (WSL distributions share one network stack)
	TCPPort      int    // loopback port of the tcp.conf drop-in, 0 when there is none
	MapCountSet  bool   // /etc/sysctl.d/10-map-count.conf exists
	WSLConf      string // content of /etc/wsl.conf, empty when missing
	RepoPresent  bool   // an apt source for Docker's repository exists (docker.sources or docker.list)
	DockerGroup  bool   // the docker group exists
	SudoGroup    bool   // the sudo group exists
	GID1000Used  bool   // some group already has gid 1000

	Target         string // the Linux user that was looked up, empty for none
	TargetExists   bool
	TargetInDocker bool
	TargetInSudo   bool
}

// Target names what DetectFor looks up beyond the general facts.
type Target struct {
	User string // Linux user that should exist and be able to use Docker; empty for none
}

var serverVersionRe = regexp.MustCompile(`^[0-9]+\.[0-9A-Za-z.+~-]*$`)

// Detect inspects a running distribution with one read-only command. It never
// changes anything and never starts the distribution on its own (callers check).
func Detect(ctx context.Context, ex Exec, distro string) (Facts, error) {
	return DetectFor(ctx, ex, distro, Target{})
}

// DetectFor is Detect that also looks up the target user. The name is passed as an
// argument of the script, never written into it. It is as read-only as Detect.
func DetectFor(ctx context.Context, ex Exec, distro string, t Target) (Facts, error) {
	argv := []string{"sh", "-c", factsScript}
	if t.User != "" {
		if !unixUser.MatchString(t.User) {
			return Facts{}, fmt.Errorf("%q is not a valid Linux user name", t.User)
		}
		argv = append(argv, "sh", t.User)
	}
	var lines []string
	err := ex.Run(ctx, distro, Cmd{Argv: argv}, func(l string) { lines = append(lines, l) })
	if err != nil {
		return Facts{}, fmt.Errorf("inspecting %s: %w (%s)", distro, err, tail(lines, 3))
	}
	f := parseFacts(distro, lines)
	f.Target = t.User
	return f, nil
}

func tail(lines []string, n int) string {
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, " | ")
}

func parseFacts(distro string, lines []string) Facts {
	sections := map[string][]string{}
	cur := ""
	for _, l := range lines {
		if strings.HasPrefix(l, "@@") {
			cur = strings.TrimPrefix(l, "@@")
			continue
		}
		sections[cur] = append(sections[cur], l)
	}
	first := func(k string) string {
		for _, l := range sections[k] {
			if t := strings.TrimSpace(l); t != "" {
				return t
			}
		}
		return ""
	}
	f := Facts{
		Distro:  distro,
		OS:      ParseOSRelease(strings.Join(sections["os"], "\n")),
		Arch:    first("arch"),
		Systemd: first("init") == "systemd",
		User:    first("user"),
		Dockerd: first("dockerd") != "",
	}
	for _, l := range sections["pkgs"] {
		if t := strings.TrimSpace(l); t != "" {
			f.Installed = append(f.Installed, t)
		}
	}
	if cli := sections["cli"]; len(cli) > 0 {
		f.CLIPath = strings.TrimSpace(cli[0])
		for _, l := range cli {
			if l = strings.TrimSpace(l); l == "desktop-stub" || strings.Contains(l, "docker-desktop") {
				f.DesktopStub = true
			}
		}
	}
	if v := first("server"); serverVersionRe.MatchString(v) {
		f.ServerVersion = v
	}
	has := func(k, want string) bool {
		for _, l := range sections[k] {
			if strings.TrimSpace(l) == want {
				return true
			}
		}
		return false
	}
	f.DockerActive = first("active") == "active"
	f.Docker0 = has("docker0", "yes")
	f.TCPPort = dropinPort(sections["dropin"])
	f.MapCountSet = has("mapcount", "yes")
	if conf := sections["wslconf"]; len(conf) > 0 {
		if text := strings.TrimRight(strings.Join(conf, "\n"), "\n"); strings.TrimSpace(text) != "" {
			f.WSLConf = text + "\n"
		}
	}
	f.RepoPresent = has("repo", "sources") || has("repo", "list")
	f.DockerGroup, f.SudoGroup, f.GID1000Used = has("groups", "docker"), has("groups", "sudo"), has("groups", "gid1000")
	f.TargetExists = has("target", "exists")
	f.TargetInDocker, f.TargetInSudo = has("target", "group:docker"), has("target", "group:sudo")
	return f
}

var dropinPortRe = regexp.MustCompile(`-H tcp://127\.0\.0\.1:([0-9]{1,5})(\s|$)`)

// dropinPort reads the loopback port dockerd is told to listen on by the drop-in.
func dropinPort(lines []string) int {
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if !strings.HasPrefix(t, "ExecStart=") {
			continue
		}
		if m := dropinPortRe.FindStringSubmatch(t); m != nil {
			n, _ := strconv.Atoi(m[1])
			return n
		}
	}
	return 0
}

// Up says the Docker daemon runs in this distribution: it answers, or systemd reports
// the service active (the default user may not be allowed to ask the daemon yet).
func (f Facts) Up() bool { return f.ServerVersion != "" || f.DockerActive }

// EngineInstalled says a Docker Engine of its own is installed in this distribution.
func (f Facts) EngineInstalled() bool { return f.has(dockerCE) || f.Dockerd }

// ForeignDocker0 says a docker0 interface exists although this distribution has no
// engine. All WSL distributions share one network stack, so another distribution
// (or tool) already runs a Docker engine, and a second one would fight it over the
// same bridges and firewall rules.
func (f Facts) ForeignDocker0() bool { return f.Docker0 && !f.Up() && !f.EngineInstalled() }

func (f Facts) has(pkg string) bool {
	for _, p := range f.Installed {
		if p == pkg {
			return true
		}
	}
	return false
}

// Conflicts lists the installed packages Docker's guide removes first, in the guide's order.
func (f Facts) Conflicts() []string {
	var out []string
	for _, p := range conflictingPackages {
		if f.has(p) {
			out = append(out, p)
		}
	}
	return out
}

// State classifies Docker's presence; it decides what the UI may offer.
func (f Facts) State() model.WSLInstallState {
	switch {
	case f.ServerVersion != "":
		return model.WSLStateRunning
	case f.DesktopStub:
		return model.WSLStateDockerDesktop
	case f.has(dockerCE) || f.Dockerd:
		return model.WSLStateDaemonStopped
	}
	return model.WSLStateNotInstalled
}
