package wslsetup

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strings"
	"time"

	"docklet/internal/model"
)

const (
	maxProxyZip = 64 << 20
	maxProxyExe = 128 << 20
	wingetFlags = "-e --source winget --silent --accept-package-agreements --accept-source-agreements"
)

// pause waits, or returns early when ctx ends. Tests replace it.
var pause = func(ctx context.Context, d time.Duration) {
	select {
	case <-ctx.Done():
	case <-time.After(d):
	}
}

// installCLI installs the missing docker command-line tools with winget and, when
// asked, upgrades the ones that are there.
func (r runner) installCLI(ctx context.Context, f Facts) (bool, error) {
	if !f.Winget {
		return false, errors.New(`winget was not found. Install "App Installer" from the Microsoft Store, then run the setup again`)
	}
	have := map[string]string{"docker.exe": f.DockerExe, "docker-buildx.exe": f.BuildxExe, "docker-compose.exe": f.ComposeExe}
	changed := false
	for _, p := range wingetPackages {
		verb := "install"
		switch {
		case have[p.exe] == "":
			r.log("Installing " + p.id + "...")
		case r.o.Upgrade:
			verb = "upgrade"
			r.log(p.id + " is installed; upgrading if a newer version exists...")
		default:
			continue
		}
		changed = true
		exit, err := r.show(ctx, "winget.exe", append([]string{verb, "--id", p.id}, strings.Fields(wingetFlags)...)...)
		if err != nil {
			return changed, err
		}
		// For an upgrade a non-zero exit code only means "no newer version".
		if exit != 0 && verb == "install" {
			return changed, fmt.Errorf("winget could not install %s (exit code %d)", p.id, exit)
		}
	}
	for _, p := range wingetPackages {
		if _, ok := r.h.LookPath(p.exe); !ok {
			return changed, fmt.Errorf("%s was not found after the installation. Open a new terminal and run the setup again", p.exe)
		}
	}
	return changed, nil
}

// proxyFromZip checks the release zip against the pinned checksum and returns the
// program inside it. Nothing is trusted before the checksum matches.
func proxyFromZip(data []byte, arch string) ([]byte, error) {
	want, ok := ProxySHA256[arch]
	if !ok {
		return nil, fmt.Errorf("there is no docker-wsl-proxy release for %s", arch)
	}
	sum := sha256.Sum256(data)
	if got := hex.EncodeToString(sum[:]); got != want {
		return nil, fmt.Errorf("checksum mismatch for the docker-wsl-proxy download: expected %s, got %s. Nothing was installed", want, got)
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	for _, zf := range zr.File {
		if !strings.EqualFold(zf.Name, proxyImage) {
			continue
		}
		rc, err := zf.Open()
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		exe, err := io.ReadAll(io.LimitReader(rc, maxProxyExe+1))
		if err != nil {
			return nil, err
		}
		if len(exe) > maxProxyExe {
			return nil, errors.New("the program in the docker-wsl-proxy download is unexpectedly large")
		}
		return exe, nil
	}
	return nil, errors.New(proxyImage + " is not in the downloaded zip")
}

// installProxy installs the pinned docker-wsl-proxy, makes it start at login,
// starts it and waits for its pipe. A pipe that does not appear is not an error:
// the Windows stage then points DOCKER_HOST at the TCP port instead.
func (r runner) installProxy(ctx context.Context, f Facts) (bool, error) {
	exe := proxyExePath(f.Dirs)
	changed := false
	reinstall := f.ProxyInstalled != "docker-wsl-proxy "+ProxyVersion
	wantRun := ProxyRunValue(f.Dirs, r.o.Distro)
	// A changed login entry means the running copy serves another distribution or path.
	restart := reinstall || (f.ProxyRunning && f.RunProxy != "" && f.RunProxy != wantRun)

	if reinstall {
		url := ProxyURL(f.Arch)
		r.log("Downloading " + url)
		data, err := r.h.Fetch(ctx, url, maxProxyZip)
		if err != nil {
			return false, fmt.Errorf("downloading docker-wsl-proxy: %w", err)
		}
		program, err := proxyFromZip(data, f.Arch)
		if err != nil {
			return false, err
		}
		r.log("Checksum verified.")
		// The running copy has to stop before its file can be replaced.
		if f.ProxyRunning {
			if err := r.h.KillProcess(proxyImage); err != nil {
				return false, err
			}
			pause(ctx, 500*time.Millisecond)
		}
		changed = true
		if err := r.h.MkdirAll(winDir(exe)); err != nil {
			return changed, err
		}
		if err := r.h.WriteFile(exe, program); err != nil {
			return changed, fmt.Errorf("writing %s: %w", exe, err)
		}
		r.log("Installed docker-wsl-proxy " + ProxyVersion + " to " + winDir(exe) + ".")
	} else if restart {
		if err := r.h.KillProcess(proxyImage); err != nil {
			return false, err
		}
		pause(ctx, 500*time.Millisecond)
		changed = true
	}

	if f.RunProxy != wantRun {
		if err := r.h.SetRunKey(runProxyName, wantRun); err != nil {
			return changed, fmt.Errorf("adding the login entry %s: %w", runProxyName, err)
		}
		changed = true
		r.log("docker-wsl-proxy now starts at Windows login (Run entry '" + runProxyName + "').")
	}

	if !f.ProxyRunning || restart {
		// Started directly, not through conhost as the login entry does: conhost
		// --headless takes this process's redirected standard handles for its
		// terminal and exits without starting anything.
		if err := r.h.StartDetached(exe, []string{"--distro", r.o.Distro}); err != nil {
			return changed, fmt.Errorf("starting docker-wsl-proxy: %w", err)
		}
		changed = true
		r.log("Started docker-wsl-proxy.")
	}
	for i := 0; i < 20 && ctx.Err() == nil; i++ {
		if r.h.PipeExists(pipeName) {
			return changed, nil
		}
		pause(ctx, 500*time.Millisecond)
	}
	r.log(`WARNING: docker-wsl-proxy did not open \\.\pipe\` + pipeName + ".")
	return changed, nil
}

// dockerHostNow is the DOCKER_HOST value to set once the proxy stage has run: the
// pipe only when the proxy really serves it.
func dockerHostNow(f Facts, o model.WSLSetupOptions) string {
	if proxyServesPipe(f, o) && f.ProxyRunning && f.PipeExists {
		return PipeHost
	}
	if o.Port > 0 {
		return TCPHost(o.Port)
	}
	return ""
}

// configureWindows sets DOCKER_HOST, registers the CLI plugin directory and adds
// the login entry that starts the distribution. Each part compares first.
func (r runner) configureWindows(ctx context.Context, f Facts) (bool, error) {
	if f.DockerConfigError != "" {
		return false, errors.New(f.DockerConfigError)
	}
	changed := false
	host := dockerHostNow(f, r.o)
	switch {
	case host == "":
		r.log("DOCKER_HOST is left as it is: there is neither a proxy nor a TCP port to point it at.")
	case f.DockerHost == host:
		r.log("DOCKER_HOST is already " + host + ".")
	default:
		if err := r.h.SetUserEnv("DOCKER_HOST", host); err != nil {
			return changed, fmt.Errorf("setting DOCKER_HOST: %w", err)
		}
		changed = true
		r.log("Set DOCKER_HOST (user variable) to " + host + ".")
	}
	if host != PipeHost && !r.o.NoProxy && proxyServesPipe(f, r.o) {
		r.log("WARNING: docker-wsl-proxy is not serving its pipe, so bind mounts of Windows folders must be written as /mnt/c/...")
	}

	// Where winget keeps the plugins, so "docker compose" and "docker buildx" work and follow winget upgrades.
	if f.ComposeExe == "" {
		return changed, errors.New("docker-compose.exe was not found, so the CLI plugin directory is unknown")
	}
	dir := winDir(f.ComposeExe)
	cfgPath := dockerConfigPath(f.Dirs)
	raw, err := r.h.ReadFile(cfgPath)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return changed, err
	}
	next, add, err := AddPluginDir(raw, dir)
	switch {
	case err != nil:
		return changed, fmt.Errorf("%s: %w", cfgPath, err)
	case !add:
		r.log("The Docker CLI plugin directory is already registered.")
	default:
		if err := r.h.MkdirAll(winDir(cfgPath)); err != nil {
			return changed, err
		}
		if backup := cfgPath + ".bak-before-setup"; len(raw) > 0 && !r.h.Exists(backup) {
			if err := r.h.CreateFile(backup, raw); err != nil {
				return changed, fmt.Errorf("keeping a copy of %s: %w", cfgPath, err)
			}
		}
		if err := r.h.WriteFile(cfgPath, next); err != nil {
			return changed, err
		}
		changed = true
		r.log("Registered " + dir + " as a Docker CLI plugin directory.")
	}

	switch want := EngineRunValue(r.o.Distro); {
	case r.o.NoAutostart:
		r.log("Login autostart is switched off.")
	case f.RunEngine == want:
		r.log(r.o.Distro + " already starts at Windows login.")
	default:
		if err := r.h.SetRunKey(runEngineName, want); err != nil {
			return changed, fmt.Errorf("adding the login entry %s: %w", runEngineName, err)
		}
		changed = true
		r.log(r.o.Distro + " now starts at Windows login (Run entry '" + runEngineName + "').")
	}
	return changed, nil
}
