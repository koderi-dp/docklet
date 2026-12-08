//go:build windows

package wslsetup

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type winHost struct{ dirs Dirs }

// NewHost returns the real Windows host.
func NewHost() (Host, error) {
	d := Dirs{UserProfile: os.Getenv("USERPROFILE"), LocalAppData: os.Getenv("LOCALAPPDATA")}
	if d.UserProfile == "" || d.LocalAppData == "" {
		return nil, errors.New("USERPROFILE and LOCALAPPDATA must be set")
	}
	return winHost{dirs: d}, nil
}

func (winHost) Run(ctx context.Context, exe string, args []string, onLine func(string)) (int, error) {
	cmd := exec.CommandContext(ctx, exe, args...)
	cmd.Env = append(os.Environ(), "WSL_UTF8=1")                                        // wsl.exe's own messages are UTF-16 without it
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	out, err := cmd.StdoutPipe()
	if err != nil {
		return -1, err
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return -1, err
	}
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		onLine(strings.TrimRight(strings.ReplaceAll(sc.Text(), "\x00", ""), "\r \t"))
	}
	err = cmd.Wait()
	var exit *exec.ExitError
	switch {
	case err == nil:
		return 0, nil
	case ctx.Err() != nil:
		return -1, ctx.Err()
	case errors.As(err, &exit):
		return exit.ExitCode(), nil
	}
	return -1, err
}

func (h winHost) LookPath(exe string) (string, bool) {
	if p, err := exec.LookPath(exe); err == nil {
		return p, true
	}
	// A PATH change made by winget is not seen by a process that was already running.
	p := filepath.Join(h.dirs.LocalAppData, `Microsoft\WinGet\Links`, exe)
	return p, h.Exists(p)
}

func (winHost) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

func (winHost) Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func userValue(key, name string) (string, bool) {
	k, err := registry.OpenKey(registry.CURRENT_USER, key, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	return v, err == nil
}

func (winHost) RunKey(name string) (string, bool) {
	return userValue(`Software\Microsoft\Windows\CurrentVersion\Run`, name)
}

func (winHost) UserEnv(name string) (string, bool) { return userValue(`Environment`, name) }

// PipeExists lists the pipe directory instead of opening the pipe, which would
// count as a client connecting to it.
func (winHost) PipeExists(name string) bool {
	entries, err := os.ReadDir(`\\.\pipe\`)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if strings.EqualFold(e.Name(), name) {
			return true
		}
	}
	return false
}

func (winHost) ProcessRunning(image string) bool {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(snap)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if strings.EqualFold(windows.UTF16ToString(e.ExeFile[:]), image) {
			return true
		}
	}
	return false
}

func (winHost) PortOpen(port int) bool {
	c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 1500*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// Arch reads the computer's architecture, not this program's: an amd64 build also
// runs on arm64 Windows.
func (winHost) Arch() string {
	for _, name := range []string{"PROCESSOR_ARCHITEW6432", "PROCESSOR_ARCHITECTURE"} {
		if strings.EqualFold(os.Getenv(name), "ARM64") {
			return "arm64"
		}
	}
	return "amd64"
}

func (h winHost) Dirs() Dirs { return h.dirs }

func (winHost) IsAdmin() bool { return windows.GetCurrentProcessToken().IsElevated() }

func (winHost) CreateFile(path string, data []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}

// shellExecuteInfo is SHELLEXECUTEINFOW. x/sys/windows only has ShellExecute, which
// gives no process handle to wait on.
type shellExecuteInfo struct {
	size       uint32
	mask       uint32
	hwnd       uintptr
	verb       *uint16
	file       *uint16
	parameters *uint16
	directory  *uint16
	show       int32
	instApp    uintptr
	idList     uintptr
	class      *uint16
	keyClass   uintptr
	hotKey     uint32
	iconOrMon  uintptr
	process    windows.Handle
}

var shellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

func (winHost) RunElevated(ctx context.Context, exe string, args []string) (int, error) {
	quoted := make([]string, len(args))
	for i, a := range args {
		quoted[i] = windows.EscapeArg(a)
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return -1, err
	}
	params, err := windows.UTF16PtrFromString(strings.Join(quoted, " "))
	if err != nil {
		return -1, err
	}
	const (
		seeMaskNoCloseProcess = 0x00000040
		swShowNormal          = 1
	)
	info := shellExecuteInfo{mask: seeMaskNoCloseProcess, verb: verb, file: file, parameters: params, show: swShowNormal}
	info.size = uint32(unsafe.Sizeof(info))
	if ok, _, callErr := shellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		if errors.Is(callErr, windows.ERROR_CANCELLED) {
			return -1, ErrElevationDeclined
		}
		return -1, callErr
	}
	if info.process == 0 {
		return -1, errors.New("the elevated program could not be followed")
	}
	defer windows.CloseHandle(info.process)
	for {
		ev, err := windows.WaitForSingleObject(info.process, 500)
		if err != nil {
			return -1, err
		}
		if ev == windows.WAIT_OBJECT_0 {
			break
		}
		if ctx.Err() != nil { // the elevated program cannot be stopped from here
			return -1, ctx.Err()
		}
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.process, &code); err != nil {
		return -1, err
	}
	return int(code), nil
}
