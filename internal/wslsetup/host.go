package wslsetup

import "context"

// Dirs are the Windows folders the setup works in.
type Dirs struct {
	UserProfile  string
	LocalAppData string
}

// Host is the only door to Windows, so tests can replace it. Every method here is
// read-only.
type Host interface {
	// Run runs a program without a window and reports each output line. exit is the
	// program's exit code; err is set only when it could not be run at all.
	Run(ctx context.Context, exe string, args []string, onLine func(string)) (exit int, err error)
	// LookPath finds a program on PATH, also where winget puts its links.
	LookPath(exe string) (string, bool)
	ReadFile(path string) ([]byte, error)
	Exists(path string) bool
	// RunKey reads a value of the user's login autostart entries.
	RunKey(name string) (string, bool)
	// UserEnv reads a user environment variable as stored, not as this process sees it.
	UserEnv(name string) (string, bool)
	// PipeExists says whether \\.\pipe\<name> is served by some program.
	PipeExists(name string) bool
	ProcessRunning(image string) bool
	// PortOpen says whether something accepts connections on 127.0.0.1:<port>.
	PortOpen(port int) bool
	// Arch is the computer's architecture, amd64 or arm64.
	Arch() string
	Dirs() Dirs
}
