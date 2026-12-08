package model

// WSLSetupStageState says where one stage of the Docker-in-WSL setup stands.
type WSLSetupStageState string

const (
	WSLSetupDone    WSLSetupStageState = "done"    // nothing to change
	WSLSetupTodo    WSLSetupStageState = "todo"    // has steps to run
	WSLSetupBlocked WSLSetupStageState = "blocked" // cannot run until something else is done or decided
	WSLSetupSkipped WSLSetupStageState = "skipped" // switched off by an option, or does not apply
)

// Stage IDs of the Docker-in-WSL setup, in the order they run.
const (
	WSLStageWSL       = "wsl"       // the Windows Subsystem for Linux itself
	WSLStageWSLConfig = "wslconfig" // %USERPROFILE%\.wslconfig
	WSLStageDistro    = "distro"    // the Linux distribution
	WSLStageEngine    = "engine"    // Docker Engine inside the distribution
	WSLStageCLI       = "cli"       // docker, buildx and compose on Windows
	WSLStageProxy     = "proxy"     // docker-wsl-proxy and its named pipe
	WSLStageWindows   = "windows"   // DOCKER_HOST, CLI plugin directory, login autostart
	WSLStageVerify    = "verify"    // version checks and smoke tests
)

// WSLSetupOptions are the choices for the Docker-in-WSL setup.
type WSLSetupOptions struct {
	Distro        string `json:"distro"`        // distribution to use; empty means Debian
	LinuxUser     string `json:"linuxUser"`     // Linux user to create and use; empty leaves users alone
	Port          int    `json:"port"`          // loopback TCP port of dockerd; 0 for no TCP listener
	NoAutostart   bool   `json:"noAutostart"`   // do not start the distribution at Windows login
	NoWSLConfig   bool   `json:"noWslConfig"`   // do not create .wslconfig
	NoProxy       bool   `json:"noProxy"`       // do not install docker-wsl-proxy
	SkipSmokeTest bool   `json:"skipSmokeTest"` // never run the run / build / compose tests
	Test          bool   `json:"test"`          // run the tests even when nothing changed
	Upgrade       bool   `json:"upgrade"`       // also upgrade what is already installed
	Force         bool   `json:"force"`         // continue although another Docker engine seems to run
}

// WSLSetupStage is one stage of the setup: what was found and what would be done.
type WSLSetupStage struct {
	ID          string             `json:"id"`
	Title       string             `json:"title"`
	State       WSLSetupStageState `json:"state"`
	Detail      string             `json:"detail"` // one line: what was found, or why it is blocked or skipped
	NeedsAdmin  bool               `json:"needsAdmin"`
	NeedsReboot bool               `json:"needsReboot"`
	Steps       []WSLInstallStep   `json:"steps"`
	Warnings    []string           `json:"warnings"`
}

// WSLSetupPlan is the read-only result of inspecting this computer for the
// Docker-in-WSL setup.
type WSLSetupPlan struct {
	Distro      string          `json:"distro"`
	Stages      []WSLSetupStage `json:"stages"`
	NothingToDo bool            `json:"nothingToDo"`          // every stage is done or skipped
	DockerHost  string          `json:"dockerHost,omitempty"` // value DOCKER_HOST has when the setup is finished; empty when it is left alone
	// RebootPending: WSL was installed while this program ran and Windows has not restarted since.
	RebootPending bool `json:"rebootPending"`
}

// WSLConfigFix is the change an existing .wslconfig would get, shown before it is made.
type WSLConfigFix struct {
	Path    string   `json:"path"`
	Backup  string   `json:"backup"`  // where the file as it is now is kept
	Changes []string `json:"changes"` // the lines that are set, each with its section; empty when nothing is missing
	After   string   `json:"after"`   // the whole file after the change
}

// WSLSetupCheck is one line of the verification at the end of the setup.
type WSLSetupCheck struct {
	Check  string `json:"check"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}
