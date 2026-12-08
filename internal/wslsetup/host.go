package wslsetup

import (
	"context"
	"errors"
)

// Dirs are the Windows folders the setup works in.
type Dirs struct {
	UserProfile  string
	LocalAppData string
}

// ErrElevationDeclined is returned by RunElevated when the user said no to the
// administrator prompt.
var ErrElevationDeclined = errors.New("administrator rights were not given")

// Host is the only door to Windows, so tests can replace it. Inspect uses only the
// reading methods; the three at the end are the ones that change something.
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

	// IsAdmin says whether this program already runs with administrator rights.
	IsAdmin() bool
	// RunElevated runs a program with administrator rights (Windows asks the user)
	// in a window of its own and waits for it. Its output cannot be read.
	RunElevated(ctx context.Context, exe string, args []string) (exit int, err error)
	// CreateFile writes a new file and fails when the file already exists.
	CreateFile(path string, data []byte) error
	// WriteFile writes a file, replacing one that exists.
	WriteFile(path string, data []byte) error
	MkdirAll(path string) error
	RemoveAll(path string) error
	// RunEnv is Run with extra environment variables ("NAME=value") for the program.
	RunEnv(ctx context.Context, env []string, exe string, args []string, onLine func(string)) (exit int, err error)
	SetRunKey(name, value string) error
	DeleteRunKey(name string) error
	// SetUserEnv stores a user environment variable and tells running programs about it.
	SetUserEnv(name, value string) error
	// KillProcess stops every process with this image name; none running is not an error.
	KillProcess(image string) error
	// StartDetached starts a program without a window that keeps running after this one ends.
	StartDetached(exe string, args []string) error
	// Fetch downloads an https address into memory and fails when it is larger than max bytes.
	Fetch(ctx context.Context, url string, max int64) ([]byte, error)
}
