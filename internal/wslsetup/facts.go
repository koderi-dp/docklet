package wslsetup

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"strings"
	"time"

	"docklet/internal/model"
	"docklet/internal/wsldocker"
)

const (
	runEngineName = "WslDockerEngine"
	runProxyName  = "DockerWslProxy"
	probeTimeout  = 30 * time.Second
)

// Facts is what was found on this computer. Reading them changes nothing.
type Facts struct {
	Arch string
	Dirs Dirs

	WSLInstalled bool
	WSLVersion   string   // first line of `wsl --version`
	Distros      []string // installed distributions
	Running      []string // running distributions

	WSLConfigExists bool
	WSLConfig       string // content of %USERPROFILE%\.wslconfig

	PortBusy bool // something accepts connections on the wanted loopback port

	// Distro holds what is inside the distribution. It is nil when the distribution
	// is missing or stopped (it is never started just to be looked at), or when
	// looking failed, which DistroError then explains.
	Distro      *wsldocker.Facts
	DistroError string

	Winget     bool   // winget.exe was found
	DockerExe  string // path of docker.exe, empty when not found
	BuildxExe  string
	ComposeExe string

	PluginDirs        []string // cliPluginsExtraDirs of %USERPROFILE%\.docker\config.json
	DockerConfigError string   // set when config.json exists but cannot be read as JSON
	StalePlugins      []string // plugin files in .docker\cli-plugins that win over the installed ones

	ProxyInstalled string // output of `docker-wsl-proxy --version`, empty when it is not installed
	ProxyRunning   bool
	PipeExists     bool // \\.\pipe\docker_engine is served by some program

	DockerHost string // user variable DOCKER_HOST
	RunEngine  string // login entry that starts the distribution
	RunProxy   string // login entry that starts the proxy
}

// Paths the setup reads and writes, built with backslashes whatever system this runs on.
func winJoin(parts ...string) string { return strings.Join(parts, `\`) }

func winDir(p string) string {
	if i := strings.LastIndexAny(p, `\/`); i >= 0 {
		return p[:i]
	}
	return ""
}

func wslConfigPath(d Dirs) string    { return winJoin(d.UserProfile, ".wslconfig") }
func dockerConfigPath(d Dirs) string { return winJoin(d.UserProfile, ".docker", "config.json") }
func proxyExePath(d Dirs) string {
	return winJoin(d.LocalAppData, "Programs", "docker-wsl-proxy", proxyImage)
}
func wingetLinksDir(d Dirs) string { return winJoin(d.LocalAppData, "Microsoft", "WinGet", "Links") }

func contains(list []string, name string) bool {
	for _, l := range list {
		if strings.EqualFold(l, name) {
			return true
		}
	}
	return false
}

// run collects the non-empty output lines of a program; ok is false when it could
// not be run or did not exit with 0.
func run(ctx context.Context, h Host, exe string, args ...string) (lines []string, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	exit, err := h.Run(ctx, exe, args, func(l string) {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	})
	return lines, err == nil && exit == 0
}

// Inspect reads the state of this computer for the options o, which must have been
// through Normalize. It is read-only and never starts a stopped distribution.
func Inspect(ctx context.Context, h Host, ex wsldocker.Exec, o model.WSLSetupOptions) Facts {
	f := Facts{Arch: h.Arch(), Dirs: h.Dirs()}

	if _, found := h.LookPath("wsl.exe"); found {
		if lines, ok := run(ctx, h, "wsl.exe", "--version"); ok {
			f.WSLInstalled = true
			if len(lines) > 0 {
				f.WSLVersion = lines[0]
			}
		}
	}
	if f.WSLInstalled {
		f.Distros, _ = run(ctx, h, "wsl.exe", "--list", "--quiet")
		f.Running, _ = run(ctx, h, "wsl.exe", "--list", "--quiet", "--running")
	}

	if raw, err := h.ReadFile(wslConfigPath(f.Dirs)); err == nil {
		f.WSLConfigExists, f.WSLConfig = true, string(raw)
	} else if !errors.Is(err, fs.ErrNotExist) {
		f.WSLConfigExists = true // it is there but unreadable: still never overwritten
	}

	if o.Port > 0 {
		f.PortBusy = h.PortOpen(o.Port)
	}

	if contains(f.Distros, o.Distro) && contains(f.Running, o.Distro) {
		dctx, cancel := context.WithTimeout(ctx, probeTimeout)
		d, err := wsldocker.DetectFor(dctx, ex, o.Distro, wsldocker.Target{User: o.LinuxUser})
		cancel()
		if err != nil {
			f.DistroError = err.Error()
		} else {
			f.Distro = &d
		}
	}

	_, f.Winget = h.LookPath("winget.exe")
	f.DockerExe = found(h, "docker.exe")
	f.BuildxExe = found(h, "docker-buildx.exe")
	f.ComposeExe = found(h, "docker-compose.exe")

	f.PluginDirs, f.DockerConfigError = pluginDirs(h, dockerConfigPath(f.Dirs))
	for _, name := range []string{"docker-buildx.exe", "docker-compose.exe"} {
		if p := winJoin(f.Dirs.UserProfile, ".docker", "cli-plugins", name); h.Exists(p) {
			f.StalePlugins = append(f.StalePlugins, p)
		}
	}

	if exe := proxyExePath(f.Dirs); h.Exists(exe) {
		lines, _ := run(ctx, h, exe, "--version")
		f.ProxyInstalled = strings.TrimSpace(strings.Join(lines, " "))
		if f.ProxyInstalled == "" {
			f.ProxyInstalled = "unknown version"
		}
	}
	f.ProxyRunning = h.ProcessRunning(proxyImage)
	f.PipeExists = h.PipeExists(pipeName)

	f.DockerHost, _ = h.UserEnv("DOCKER_HOST")
	f.RunEngine, _ = h.RunKey(runEngineName)
	f.RunProxy, _ = h.RunKey(runProxyName)
	return f
}

func found(h Host, exe string) string {
	if p, ok := h.LookPath(exe); ok {
		return p
	}
	return ""
}

// pluginDirs reads cliPluginsExtraDirs from the docker CLI's config.json. A missing
// or empty file has none.
func pluginDirs(h Host, path string) (dirs []string, problem string) {
	raw, err := h.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && strings.TrimSpace(string(raw)) == "") {
		return nil, ""
	}
	if err != nil {
		return nil, path + " could not be read: " + err.Error()
	}
	var cfg struct {
		Dirs []string `json:"cliPluginsExtraDirs"`
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return nil, path + " is not valid JSON: " + err.Error()
	}
	return cfg.Dirs, ""
}
