package wslsetup

import (
	"regexp"
	"strconv"
	"strings"

	"docklet/internal/model"
	"docklet/internal/wsldocker"
)

// DefaultWSLConfig is written to %USERPROFILE%\.wslconfig only when the file is missing.
const DefaultWSLConfig = "[wsl2]\r\nnetworkingMode=mirrored\r\n\r\n[general]\r\ninstanceIdleTimeout=-1\r\n"

var (
	mirroredRe    = regexp.MustCompile(`(?im)^\s*networkingMode\s*=\s*mirrored`)
	idleTimeoutRe = regexp.MustCompile(`(?im)^\s*(instanceIdleTimeout|vmIdleTimeout)\s*=\s*-1`)
)

// WSLConfigWarnings says what an existing .wslconfig lacks. The file is never changed here.
func WSLConfigWarnings(conf string) []string {
	var w []string
	if !mirroredRe.MatchString(conf) {
		w = append(w, "networkingMode=mirrored is not set. Docker still works; ports are reached through localhost forwarding.")
	}
	if !idleTimeoutRe.MatchString(conf) {
		w = append(w, `No idle timeout of -1 is set. If Docker stops after a while, add "instanceIdleTimeout=-1" under [general].`)
	}
	return w
}

// TCPHost is the DOCKER_HOST value for dockerd's loopback listener.
func TCPHost(port int) string { return "tcp://127.0.0.1:" + strconv.Itoa(port) }

// EngineRunValue is the login entry that starts the distribution, and with it Docker.
func EngineRunValue(distro string) string {
	return "conhost.exe --headless wsl.exe -d " + distro + " --exec /bin/true"
}

// ProxyRunValue is the login entry that starts docker-wsl-proxy. --distro: it must
// not depend on which distribution happens to be the default.
func ProxyRunValue(d Dirs, distro string) string {
	return `conhost.exe --headless "` + proxyExePath(d) + `" --distro ` + distro
}

// EngineOptions are the in-distribution choices that go with the setup options.
func EngineOptions(o model.WSLSetupOptions) wsldocker.Options {
	return wsldocker.Options{EnableSystemd: true, LinuxUser: o.LinuxUser, Port: o.Port, MapCount: true, Upgrade: o.Upgrade, Force: o.Force}
}

var wingetPackages = []struct{ id, exe string }{
	{"Docker.DockerCLI", "docker.exe"},
	{"Docker.Buildx", "docker-buildx.exe"},
	{"Docker.DockerCompose", "docker-compose.exe"},
}

const runKeyPath = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

func step(title, why, command string) model.WSLInstallStep {
	return model.WSLInstallStep{Title: title, Why: why, Command: command}
}

// winQuote quotes an argument for display when it has spaces.
func winQuote(s string) string {
	if strings.ContainsAny(s, " \t") && !strings.HasPrefix(s, `"`) {
		return `"` + strings.ReplaceAll(s, `"`, `\"`) + `"`
	}
	return s
}

// proxyServesPipe says the pipe will be the proxy's: it is not already served by
// another program such as Docker Desktop.
func proxyServesPipe(f Facts, o model.WSLSetupOptions) bool {
	return !o.NoProxy && !(f.PipeExists && !f.ProxyRunning)
}

// TargetDockerHost is the value DOCKER_HOST should have, or "" to leave it alone.
func TargetDockerHost(f Facts, o model.WSLSetupOptions) string {
	switch {
	case proxyServesPipe(f, o):
		return PipeHost
	case o.Port > 0:
		return TCPHost(o.Port)
	}
	return ""
}

// BuildPlan turns facts into the stages of the setup. It is pure. o must have been
// through Normalize.
func BuildPlan(f Facts, o model.WSLSetupOptions) model.WSLSetupPlan {
	stages := []model.WSLSetupStage{
		wslStage(f), wslConfigStage(f, o), distroStage(f, o), engineStage(f, o),
		cliStage(f, o), proxyStage(f, o), windowsStage(f, o),
	}
	if !f.WSLInstalled {
		for i := 1; i < len(stages); i++ {
			if stages[i].State != model.WSLSetupSkipped {
				stages[i] = model.WSLSetupStage{ID: stages[i].ID, Title: stages[i].Title, State: model.WSLSetupBlocked,
					Detail: "Waits until WSL is installed and Windows has restarted."}
			}
		}
	}
	p := model.WSLSetupPlan{Distro: o.Distro, NothingToDo: true, DockerHost: TargetDockerHost(f, o)}
	for _, s := range stages {
		if s.State == model.WSLSetupTodo || s.State == model.WSLSetupBlocked {
			p.NothingToDo = false
		}
	}
	stages = append(stages, verifyStage(o, p.NothingToDo))
	for i := range stages {
		if stages[i].Steps == nil {
			stages[i].Steps = []model.WSLInstallStep{}
		}
		if stages[i].Warnings == nil {
			stages[i].Warnings = []string{}
		}
	}
	p.Stages = stages
	return p
}

func wslStage(f Facts) model.WSLSetupStage {
	s := model.WSLSetupStage{ID: model.WSLStageWSL, Title: "WSL"}
	if f.WSLInstalled {
		s.State, s.Detail = model.WSLSetupDone, "WSL is installed"
		if f.WSLVersion != "" {
			s.Detail += " (" + f.WSLVersion + ")"
		}
		return s
	}
	s.State, s.Detail, s.NeedsAdmin, s.NeedsReboot = model.WSLSetupTodo, "WSL is not installed.", true, true
	s.Steps = []model.WSLInstallStep{step("Install WSL",
		"Installs the Windows Subsystem for Linux without a distribution. It needs administrator rights, and Windows must restart afterwards.",
		"wsl.exe --install --no-distribution")}
	return s
}

func wslConfigStage(f Facts, o model.WSLSetupOptions) model.WSLSetupStage {
	s := model.WSLSetupStage{ID: model.WSLStageWSLConfig, Title: ".wslconfig"}
	path := wslConfigPath(f.Dirs)
	switch {
	case o.NoWSLConfig:
		s.State, s.Detail = model.WSLSetupSkipped, "Switched off."
	case f.WSLConfigExists:
		s.State, s.Detail = model.WSLSetupDone, path+" exists and is left unchanged."
		s.Warnings = WSLConfigWarnings(f.WSLConfig)
	default:
		s.State, s.Detail = model.WSLSetupTodo, path+" does not exist."
		st := step("Create "+path, "Mirrored networking makes container ports reachable on localhost; no idle shutdown keeps Docker running.", "write "+path)
		st.Input = strings.ReplaceAll(DefaultWSLConfig, "\r\n", "\n")
		s.Steps = []model.WSLInstallStep{st}
		if len(f.Running) > 0 {
			s.Warnings = []string{"WSL distributions are running (" + strings.Join(f.Running, ", ") + "). The new .wslconfig applies after `wsl --shutdown`, which is not run for you."}
		} else {
			s.Steps = append(s.Steps, step("Shut WSL down", "Nothing is running in WSL, so the new settings can apply at once.", "wsl.exe --shutdown"))
		}
	}
	return s
}

func distroStage(f Facts, o model.WSLSetupOptions) model.WSLSetupStage {
	s := model.WSLSetupStage{ID: model.WSLStageDistro, Title: o.Distro + " distribution"}
	// A listener on the port that is not this distribution's Docker is another engine.
	if f.PortBusy && !(f.Distro != nil && f.Distro.Up()) {
		msg := "Something already listens on 127.0.0.1:" + strconv.Itoa(o.Port) + " and it is not Docker in " + o.Distro + ". Another Docker engine may be running."
		if !o.Force {
			s.State, s.Detail = model.WSLSetupBlocked, msg+" Stop it, choose another port, or force the setup."
			return s
		}
		s.Warnings = []string{msg + " Continuing because the setup is forced."}
	}
	if contains(f.Distros, o.Distro) {
		s.State, s.Detail = model.WSLSetupDone, o.Distro+" is installed."
		return s
	}
	s.State, s.Detail = model.WSLSetupTodo, o.Distro+" is not installed."
	s.Steps = []model.WSLInstallStep{step("Install "+o.Distro, "Downloads the distribution from Microsoft. It is not started yet.",
		"wsl.exe --install -d "+o.Distro+" --no-launch")}
	return s
}

func engineStage(f Facts, o model.WSLSetupOptions) model.WSLSetupStage {
	s := model.WSLSetupStage{ID: model.WSLStageEngine, Title: "Docker Engine inside " + o.Distro}
	switch {
	case !contains(f.Distros, o.Distro):
		s.State, s.Detail = model.WSLSetupTodo, "Docker Engine is installed once "+o.Distro+" is there. What exactly is needed is known then."
		return s
	case f.DistroError != "":
		s.State, s.Detail = model.WSLSetupBlocked, f.DistroError
		return s
	case f.Distro == nil:
		s.State = model.WSLSetupTodo
		s.Detail = o.Distro + " is stopped, so Docker was not looked for (that would start it). The setup starts it and does what is missing."
		return s
	}
	plan := wsldocker.BuildProvisionPlan(*f.Distro, EngineOptions(o))
	dto := plan.DTO()
	s.Warnings = dto.Notes
	switch {
	case !plan.Supported:
		s.State, s.Detail = model.WSLSetupBlocked, plan.Reason
	case plan.NothingToDo():
		s.State, s.Detail = model.WSLSetupDone, "Docker Engine "+f.Distro.ServerVersion+" is set up in "+o.Distro+"."
	default:
		s.State, s.Steps = model.WSLSetupTodo, dto.Steps
		s.Detail = strconv.Itoa(len(dto.Steps)) + " steps as root inside " + o.Distro + "."
		// Removing conflicting packages is part of asking for the setup, so only a real stop blocks.
		if err := plan.Preflight(true); err != nil {
			s.State, s.Detail = model.WSLSetupBlocked, err.Error()
		} else if len(plan.Remove) > 0 {
			s.Warnings = append(s.Warnings, "These packages conflict with Docker Engine and are removed: "+strings.Join(plan.Remove, ", ")+".")
		}
	}
	return s
}

func cliStage(f Facts, o model.WSLSetupOptions) model.WSLSetupStage {
	s := model.WSLSetupStage{ID: model.WSLStageCLI, Title: "Docker command-line tools on Windows"}
	have := map[string]string{"docker.exe": f.DockerExe, "docker-buildx.exe": f.BuildxExe, "docker-compose.exe": f.ComposeExe}
	const flags = " -e --source winget --silent --accept-package-agreements --accept-source-agreements"
	var missing []string
	for _, p := range wingetPackages {
		switch {
		case have[p.exe] == "":
			missing = append(missing, p.exe)
			s.Steps = append(s.Steps, step("Install "+p.id, "Installs "+p.exe+" with winget.", "winget.exe install --id "+p.id+flags))
		case o.Upgrade:
			s.Steps = append(s.Steps, step("Upgrade "+p.id, "Installs a newer "+p.exe+" when winget has one.", "winget.exe upgrade --id "+p.id+flags))
		}
	}
	switch {
	case len(s.Steps) == 0:
		s.State, s.Detail = model.WSLSetupDone, "docker, docker buildx and docker compose are installed."
	case !f.Winget:
		s.State, s.Steps = model.WSLSetupBlocked, nil
		s.Detail = `winget was not found. Install "App Installer" from the Microsoft Store first.`
	case len(missing) > 0:
		s.State, s.Detail = model.WSLSetupTodo, "Not found: "+strings.Join(missing, ", ")+"."
	default:
		s.State, s.Detail = model.WSLSetupTodo, "Installed; newer versions are looked for."
	}
	return s
}

func proxyStage(f Facts, o model.WSLSetupOptions) model.WSLSetupStage {
	s := model.WSLSetupStage{ID: model.WSLStageProxy, Title: "docker-wsl-proxy"}
	pipe := `\\.\pipe\` + pipeName
	switch {
	case o.NoProxy:
		s.State, s.Detail = model.WSLSetupSkipped, "Switched off. Bind mounts of Windows folders must then be written as /mnt/c/..."
		return s
	case !proxyServesPipe(f, o):
		s.State = model.WSLSetupSkipped
		s.Detail = pipe + " is already served by another program (Docker Desktop?), so the proxy is not installed."
		return s
	}
	exe := proxyExePath(f.Dirs)
	reinstall := f.ProxyInstalled != "docker-wsl-proxy "+ProxyVersion
	if reinstall {
		s.Steps = append(s.Steps, step("Install docker-wsl-proxy "+ProxyVersion,
			"Downloads the pinned release, checks its SHA-256 ("+ProxySHA256[f.Arch]+") and puts it in "+winDir(exe)+". A running copy is stopped first.",
			"download "+ProxyURL(f.Arch)))
	}
	if want := ProxyRunValue(f.Dirs, o.Distro); f.RunProxy != want {
		st := step("Start docker-wsl-proxy at Windows login", "Adds the value "+runProxyName+" under "+runKeyPath+".", "set login entry "+runProxyName)
		st.Input = want
		s.Steps = append(s.Steps, st)
	}
	// Installing stops the running copy; a changed login entry means the running copy
	// serves another distribution or path.
	if !f.ProxyRunning || reinstall || (f.RunProxy != "" && f.RunProxy != ProxyRunValue(f.Dirs, o.Distro)) {
		s.Steps = append(s.Steps, step("Start docker-wsl-proxy", "It serves "+pipe+" and turns C:\\... bind mount paths into /mnt/c/...",
			"conhost.exe --headless "+winQuote(exe)+" --distro "+o.Distro))
	}
	if len(s.Steps) == 0 {
		s.State, s.Detail = model.WSLSetupDone, "docker-wsl-proxy "+ProxyVersion+" is installed, running and starts at login."
		return s
	}
	s.State = model.WSLSetupTodo
	switch {
	case f.ProxyInstalled == "":
		s.Detail = "docker-wsl-proxy is not installed."
	case reinstall:
		s.Detail = "Installed: " + f.ProxyInstalled + "; wanted: " + ProxyVersion + "."
	case !f.ProxyRunning:
		s.Detail = "docker-wsl-proxy is installed but not running."
	default:
		s.Detail = "docker-wsl-proxy does not start at login as expected."
	}
	return s
}

func windowsStage(f Facts, o model.WSLSetupOptions) model.WSLSetupStage {
	s := model.WSLSetupStage{ID: model.WSLStageWindows, Title: "Windows configuration"}
	if f.DockerConfigError != "" {
		s.State, s.Detail = model.WSLSetupBlocked, f.DockerConfigError
		return s
	}
	var found []string
	if host := TargetDockerHost(f, o); host != "" && f.DockerHost != host {
		st := step("Set DOCKER_HOST", "The user variable tells docker and other tools on Windows where the engine is. New terminals pick it up.", "set user variable DOCKER_HOST")
		st.Input = host
		s.Steps = append(s.Steps, st)
		if f.DockerHost == "" {
			found = append(found, "DOCKER_HOST is not set")
		} else {
			found = append(found, "DOCKER_HOST is "+f.DockerHost)
		}
	}
	// Where winget keeps the plugins, so "docker compose" and "docker buildx" work and follow winget upgrades.
	pluginDir := wingetLinksDir(f.Dirs)
	if f.ComposeExe != "" {
		pluginDir = winDir(f.ComposeExe)
	}
	if !contains(f.PluginDirs, pluginDir) {
		cfg := dockerConfigPath(f.Dirs)
		st := step("Register the CLI plugin directory", "Adds the folder to cliPluginsExtraDirs in "+cfg+" and keeps everything else in the file. A copy of the file is kept as config.json.bak-before-setup.", "edit "+cfg)
		st.Input = pluginDir
		s.Steps = append(s.Steps, st)
		found = append(found, "the CLI plugin directory is not registered")
	}
	if want := EngineRunValue(o.Distro); !o.NoAutostart && f.RunEngine != want {
		st := step("Start "+o.Distro+" at Windows login", "Adds the value "+runEngineName+" under "+runKeyPath+", so the engine is up after every login.", "set login entry "+runEngineName)
		st.Input = want
		s.Steps = append(s.Steps, st)
		found = append(found, o.Distro+" does not start at login")
	}
	for _, p := range f.StalePlugins {
		s.Warnings = append(s.Warnings, p+" takes priority over the winget version. Delete it to use the winget one.")
	}
	if len(s.Steps) == 0 {
		s.State, s.Detail = model.WSLSetupDone, "DOCKER_HOST, the CLI plugin directory and login autostart are as wanted."
		if o.NoAutostart {
			s.Detail = "DOCKER_HOST and the CLI plugin directory are as wanted; login autostart is switched off."
		}
		return s
	}
	s.State = model.WSLSetupTodo
	s.Detail = strings.ToUpper(found[0][:1]) + found[0][1:]
	if len(found) > 1 {
		s.Detail += "; " + strings.Join(found[1:], "; ")
	}
	s.Detail += "."
	return s
}

func verifyStage(o model.WSLSetupOptions, nothingToDo bool) model.WSLSetupStage {
	s := model.WSLSetupStage{ID: model.WSLStageVerify, Title: "Verification"}
	switch {
	case o.SkipSmokeTest:
		s.State, s.Detail = model.WSLSetupSkipped, "Smoke tests are switched off; only the versions are checked."
	case nothingToDo && !o.Test:
		s.State, s.Detail = model.WSLSetupSkipped, "Nothing changes, so the run / build / compose tests are not run."
	default:
		s.State, s.Detail = model.WSLSetupTodo, "Runs after the setup: a container, a BuildKit build, a Compose project and, through the proxy, a bind mount of a Windows folder."
	}
	return s
}
