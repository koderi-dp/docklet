package wsldocker

import (
	"strconv"
	"time"

	"docklet/internal/model"
)

const (
	groupaddBin = "/usr/sbin/groupadd"
	useraddBin  = "/usr/sbin/useradd"

	dropinDir    = "/etc/systemd/system/docker.service.d"
	dropinPath   = dropinDir + "/tcp.conf"
	mapCountPath = "/etc/sysctl.d/10-map-count.conf"
	mapCount     = "1048576"
	// Constant: the value is written straight to the kernel, so procps (sysctl) is not needed.
	mapCountScript = "echo " + mapCount + " > /proc/sys/vm/max_map_count"
)

// TCPDropin is the systemd drop-in that makes dockerd also listen on a loopback port.
func TCPDropin(port int) string {
	return "[Service]\n" +
		"ExecStart=\n" +
		"ExecStart=/usr/bin/dockerd -H fd:// -H tcp://127.0.0.1:" + strconv.Itoa(port) + " --containerd=/run/containerd/containerd.sock\n"
}

// NothingToDo says the plan is valid and has no step left: everything is set up.
func (p Plan) NothingToDo() bool { return p.Supported && len(p.Steps) == 0 }

// BuildProvisionPlan turns facts into the steps that are still missing for a
// distribution set up the way o asks: engine installed and running, and, when
// asked for, the Linux user, the loopback TCP listener, vm.max_map_count and
// systemd. Unlike BuildPlan it accepts a distribution that already has an engine,
// and it returns no steps when nothing is missing. It is pure. When o.LinuxUser is
// set, f must come from DetectFor with the same user.
func BuildProvisionPlan(f Facts, o Options) Plan {
	p := Plan{Facts: f, State: f.State(), DocsURL: f.OS.DocsURL(), Remove: []string{}, provision: true, force: o.Force}
	user := o.LinuxUser
	switch {
	case p.State == model.WSLStateDockerDesktop:
		p.Reason = "This distribution uses Docker Desktop's WSL integration: the docker command here is a proxy to Docker Desktop. Docklet will not install an engine over it."
	case unsupportedReason(f) != "":
		p.Reason = unsupportedReason(f)
	case user != "" && (user == "root" || !unixUser.MatchString(user)):
		p.Reason = "\"" + user + "\" cannot be used as the Linux user: use a lower-case name that is not root."
	case user != f.Target:
		p.Reason = "The distribution was not inspected for the user " + user + "."
	case o.Port != 0 && (o.Port < 1024 || o.Port > 65535):
		p.Reason = "The Docker TCP port must be between 1024 and 65535."
	}
	if p.Reason != "" {
		return p
	}
	p.Supported = true

	installed := f.EngineInstalled()
	wantSystemd := o.EnableSystemd || o.Port > 0
	willSystemd := f.Systemd || wantSystemd
	p.DaemonStart = "service"
	if willSystemd {
		p.DaemonStart = "systemd"
	}
	if !installed {
		if c := f.Conflicts(); c != nil {
			p.Remove = c
		}
	}

	var s []Step
	if user != "" {
		s = append(s, accountSteps(f, user)...)
	}
	dropinChanged := o.Port > 0 && f.TCPPort != o.Port
	if dropinChanged {
		s = append(s, dropinSteps(o.Port)...)
	}
	if o.MapCount && !f.MapCountSet {
		s = append(s, mapCountSteps()...)
	}
	if edit := wslConfEdit(f.WSLConf, wantSystemd, user); edit != nil {
		s = append(s, Step{Title: "Update /etc/wsl.conf", Why: "Sets only the keys shown and keeps the rest of the file as it is.", Edit: edit, Timeout: shortTime})
	}

	aptFresh := false
	switch {
	case !installed:
		s = append(s, packageSteps(f, p.Remove, f.RepoPresent)...)
		aptFresh = true
	case o.Upgrade:
		s = append(s, updateStep(), Step{Title: "Upgrade Docker Engine",
			Why: "Installs newer Docker packages when Docker's repository has them. A newer engine restarts the running containers.",
			Cmd: root(apt(append([]string{"install", "-y"}, dockerPackages...)...)...), Timeout: 20 * time.Minute})
		aptFresh = true
	}
	if user != "" {
		if !f.SudoGroup {
			if !aptFresh {
				s = append(s, updateStep())
			}
			s = append(s, Step{Title: "Install sudo", Why: "Lets " + user + " run commands as root once a password is set.",
				Cmd: root(apt("install", "-y", "sudo")...), Timeout: aptTimeout})
		}
		if !f.TargetExists || !f.TargetInDocker || !f.TargetInSudo {
			s = append(s, Step{Title: "Add " + user + " to the sudo and docker groups",
				Why: "Lets " + user + " use Docker without sudo. It applies the next time the distribution restarts.",
				Cmd: root(usermodBin, "-aG", "sudo,docker", user), Timeout: shortTime})
		}
	} else if !installed {
		if g, ok := groupStep(f); ok {
			s = append(s, g)
		}
	}

	// wsl.conf is only read when the distribution starts.
	restart := (wantSystemd && !f.Systemd) || (user != "" && f.User != user)
	switch {
	case restart:
		s = append(s, restartSteps(f, willSystemd)...)
	case dropinChanged && installed && f.Systemd:
		s = append(s,
			Step{Title: "Reload systemd", Why: "Makes systemd read the changed Docker service settings.",
				Cmd: root("systemctl", "daemon-reload"), Timeout: shortTime},
			Step{Title: "Restart Docker", Why: "Applies the new listener. This restarts the running containers.",
				Cmd: root("systemctl", "restart", "docker"), Timeout: shortTime})
	case !installed || !f.Up():
		s = append(s, startStep(f))
	}
	if len(s) == 0 {
		p.Reason = "Docker Engine is already set up in this distribution. Nothing to do."
		return p
	}
	p.Steps = append(s, verifySteps()...)
	p.Notes = provisionNotes(f, o, restart)
	return p
}

// accountSteps creates the docker group and the user when they are missing.
func accountSteps(f Facts, user string) []Step {
	var s []Step
	if !f.DockerGroup {
		// gid 1000 when free: containers that mount /var/run/docker.sock often expect it.
		cmd := root(groupaddBin, "-g", "1000", "docker")
		if f.GID1000Used {
			cmd = root(groupaddBin, "docker")
		}
		s = append(s, Step{Title: "Create the docker group", Why: "Members of this group may use Docker. It is created before the user so it can get group id 1000 when that is free.",
			Cmd: cmd, Timeout: shortTime})
	}
	if !f.TargetExists {
		s = append(s, Step{Title: "Create the user " + user, Why: "The Linux user Docker is used as. No password is set.",
			Cmd: root(useraddBin, "-m", "-s", "/bin/bash", user), Timeout: shortTime})
	}
	return s
}

func dropinSteps(port int) []Step {
	return []Step{
		{Title: "Create the Docker service settings directory", Why: "systemd reads extra service settings from this directory.",
			Cmd: root("install", "-m", "0755", "-d", dropinDir), Timeout: shortTime},
		{Title: "Make Docker listen on 127.0.0.1:" + strconv.Itoa(port),
			Why: "Windows programs can reach the engine on this loopback port. It has no authentication: any program on this computer can control Docker through it.",
			Cmd: Cmd{Argv: []string{"tee", dropinPath}, Root: true, Stdin: TCPDropin(port)}, Timeout: shortTime},
	}
}

func mapCountSteps() []Step {
	return []Step{
		{Title: "Raise vm.max_map_count at every start", Why: "Search engines and databases in containers refuse to start with the default limit.",
			Cmd: Cmd{Argv: []string{"tee", mapCountPath}, Root: true, Stdin: "vm.max_map_count=" + mapCount + "\n"}, Timeout: shortTime},
		{Title: "Raise vm.max_map_count now", Why: "Applies the same limit without a restart.",
			Cmd: root("sh", "-c", mapCountScript), Timeout: shortTime},
	}
}

// wslConfEdit returns the edit that brings /etc/wsl.conf to the wanted settings, or
// nil when the file already has them.
func wslConfEdit(conf string, systemd bool, user string) *FileEdit {
	transform := func(old string) string {
		if systemd {
			old = EnableSystemd(old)
		}
		if user != "" {
			old = SetDefaultUser(old, user)
		}
		return old
	}
	if transform(conf) == conf {
		return nil
	}
	preview := ""
	if systemd {
		preview += "[boot]\nsystemd=true\n"
	}
	if user != "" {
		if preview != "" {
			preview += "\n"
		}
		preview += "[user]\ndefault=" + user + "\n"
	}
	return &FileEdit{Path: "/etc/wsl.conf", Transform: transform, Preview: preview}
}

// restartSteps restarts the distribution and brings Docker up again.
func restartSteps(f Facts, systemd bool) []Step {
	start := Step{Title: "Start the Docker service", Why: "Starting a command boots the distribution again.",
		Cmd: root(serviceBin, "docker", "start"), Timeout: 2 * time.Minute, Wait: 30 * time.Second}
	if systemd {
		start = Step{Title: "Start Docker under systemd", Why: "Starting a command boots the distribution again, now with systemd.",
			Cmd: root("systemctl", "enable", "--now", "docker"), Timeout: 2 * time.Minute, Wait: 60 * time.Second}
	}
	return []Step{
		{Title: "Restart the distribution", Why: "wsl.conf is only read at start. This stops everything running in " + f.Distro + ".",
			Cmd: Cmd{Argv: []string{"--terminate", f.Distro}, Host: true}, Timeout: time.Minute},
		start,
	}
}

func provisionNotes(f Facts, o Options, restart bool) []string {
	n := []string{}
	if restart {
		n = append(n, "The distribution is restarted, which stops everything running in "+f.Distro+", containers included.")
	}
	if o.Port > 0 && f.TCPPort != o.Port {
		n = append(n, "Docker will listen on 127.0.0.1:"+strconv.Itoa(o.Port)+" without authentication: any program on this computer can control Docker through it.")
	}
	if o.LinuxUser != "" && !f.TargetExists {
		n = append(n, "No password is set for "+o.LinuxUser+". To use sudo, set one with: wsl -d "+f.Distro+" -u root passwd "+o.LinuxUser)
	}
	if f.ForeignDocker0() {
		n = append(n, "A docker0 network interface already exists, so another WSL distribution probably runs Docker. Two engines running at once disturb each other.")
	}
	return n
}
