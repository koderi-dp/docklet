package wslsetup

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"

	"docklet/internal/model"
)

const (
	smokeImage   = "alpine:3.21"
	smokeTag     = "dockerwsl-smoke:latest"
	smokeProject = "dockerwsl-smoke"
	smokeTimeout = 5 * time.Minute
)

// verifier runs docker.exe against one engine address and collects the results.
type verifier struct {
	r      runner
	docker string
	host   string // DOCKER_HOST for the commands; empty uses what the program inherits
	checks []model.WSLSetupCheck
}

func (v *verifier) add(name string, ok bool, detail string) {
	v.checks = append(v.checks, model.WSLSetupCheck{Check: name, OK: ok, Detail: detail})
}

// run returns the non-empty output lines of a docker command and whether it exited with 0.
func (v *verifier) run(ctx context.Context, args ...string) (lines []string, ok bool) {
	ctx, cancel := context.WithTimeout(ctx, smokeTimeout)
	defer cancel()
	// Always set, also to nothing: the check must see what a new terminal sees, not
	// a DOCKER_HOST this program happened to be started with.
	env := []string{"DOCKER_HOST=" + v.host}
	exit, err := v.r.h.RunEnv(ctx, env, v.docker, args, func(l string) {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	})
	return lines, err == nil && exit == 0
}

func last(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[len(lines)-1]
}

func has(lines []string, want string) bool {
	for _, l := range lines {
		if l == want {
			return true
		}
	}
	return false
}

// verify checks that docker on Windows reaches the engine and, when something was
// changed or the tests were asked for, runs the smoke tests. If the proxy turns out
// not to work, DOCKER_HOST goes back to the TCP port.
func (r runner) verify(ctx context.Context, changed bool) []model.WSLSetupCheck {
	f := Inspect(ctx, r.h, r.ex, r.o)
	v := &verifier{r: r, docker: f.DockerExe, host: f.DockerHost}
	if v.docker == "" {
		v.add("docker CLI", false, "docker.exe was not found")
		return v.checks
	}
	where := v.host
	if where == "" {
		where = "the default address"
	}

	server := ""
	for i := 0; i < 15 && ctx.Err() == nil; i++ {
		if out, ok := v.run(ctx, "version", "--format", "{{.Server.Version}}"); ok {
			server = last(out)
			break
		}
		pause(ctx, 2*time.Second)
	}
	v.add("Engine reachable from Windows", server != "", "server "+server+" at "+where)
	out, ok := v.run(ctx, "version", "--format", "{{.Client.Version}}")
	v.add("docker CLI", ok && last(out) != "", "client "+last(out))
	out, ok = v.run(ctx, "compose", "version", "--short")
	v.add("docker compose", ok, last(out))
	out, ok = v.run(ctx, "buildx", "version")
	v.add("docker buildx", ok, last(out))

	switch {
	case r.o.SkipSmokeTest:
		r.log("Smoke tests are switched off.")
	case !changed && !r.o.Test:
		r.log("Nothing was changed, so the run / build / compose tests are skipped.")
	case server == "":
		r.log("WARNING: the smoke tests are skipped because the engine is not reachable.")
	default:
		v.smoke(ctx, f.Dirs)
	}
	v.fallback(ctx, f)
	return v.checks
}

func (v *verifier) smoke(ctx context.Context, d Dirs) {
	h, log := v.r.h, v.r.log
	// Under LOCALAPPDATA, not TEMP: TEMP can be a short 8.3 path (C:\Users\ADMINI~1\...).
	var id [8]byte
	_, _ = rand.Read(id[:])
	work := winJoin(d.LocalAppData, "Temp", "dockerwsl-smoke-"+hex.EncodeToString(id[:]))
	write := func(name, text string) bool {
		if err := h.WriteFile(winJoin(work, name), []byte(text)); err != nil {
			v.add("Smoke test files", false, err.Error())
			return false
		}
		return true
	}
	if err := h.MkdirAll(work); err != nil {
		v.add("Smoke test files", false, err.Error())
		return
	}
	composeFile := winJoin(work, "compose.yaml")
	defer func() {
		// The caller's context may be over; clean up anyway.
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		v.run(cctx, "compose", "-f", composeFile, "-p", smokeProject, "down", "--remove-orphans")
		v.run(cctx, "rmi", "-f", smokeTag)
		_ = h.RemoveAll(work)
	}()
	if !write("hello.txt", "context-ok\n") ||
		!write("Dockerfile", "FROM "+smokeImage+"\nCOPY hello.txt /hello.txt\nRUN --mount=type=cache,target=/tmp/cache cp /hello.txt /out.txt\n") ||
		!write("compose.yaml", "services:\n  web:\n    image: "+smokeImage+"\n    command: echo compose-ok\n") ||
		!write("compose.bind.yaml", "services:\n  web:\n    image: "+smokeImage+"\n    command: cat /data/hello.txt\n    volumes:\n      - ./:/data:ro\n") {
		return
	}

	log("Running a container...")
	out, ok := v.run(ctx, "run", "--rm", smokeImage, "echo", "run-ok")
	v.add("Run a container", ok && has(out, "run-ok"), "docker run alpine")

	log("Building an image with BuildKit...")
	_, built := v.run(ctx, "build", "-q", "-t", smokeTag, work)
	out = nil
	if built {
		out, built = v.run(ctx, "run", "--rm", smokeTag, "cat", "/out.txt")
	}
	v.add("Build an image (BuildKit)", built && has(out, "context-ok"), "docker build from a Windows folder")

	log("Running a Compose project...")
	out, ok = v.run(ctx, "compose", "-f", composeFile, "-p", smokeProject, "run", "--rm", "web")
	v.add("Run a Compose project", ok && has(out, "compose-ok"), "docker compose run")

	if v.host != PipeHost {
		return // only the proxy turns Windows paths into /mnt/... paths
	}
	log("Bind-mounting a Windows folder...")
	out, ok = v.run(ctx, "run", "--rm", "-v", work+":/data:ro", smokeImage, "cat", "/data/hello.txt")
	v.add(`Bind mount C:\... (docker run)`, ok && has(out, "context-ok"), "docker run -v "+work)
	out, ok = v.run(ctx, "compose", "-f", winJoin(work, "compose.bind.yaml"), "-p", smokeProject, "run", "--rm", "web")
	v.add("Bind mount ./relative (compose)", ok && has(out, "context-ok"), "compose volume ./:/data")
}

// fallback never leaves DOCKER_HOST pointing at a proxy that does not work.
func (v *verifier) fallback(ctx context.Context, f Facts) {
	if v.host != PipeHost || v.r.o.NoProxy || !proxyServesPipe(f, v.r.o) {
		return // the pipe is not ours to judge
	}
	failed := false
	for _, c := range v.checks {
		failed = failed || !c.OK
	}
	alive := v.r.h.ProcessRunning(proxyImage)
	if alive && !failed {
		return
	}
	h, log := v.r.h, v.r.log
	if v.r.o.Port == 0 {
		v.add("docker-wsl-proxy", false, "is not working, and there is no TCP port to switch DOCKER_HOST to")
		return
	}
	tcp := TCPHost(v.r.o.Port)
	log("WARNING: docker-wsl-proxy is not working. Switching DOCKER_HOST back to " + tcp + " and removing its login entry.")
	detail := "stopped working during the tests; DOCKER_HOST set back to " + tcp
	if err := h.KillProcess(proxyImage); err != nil {
		log("WARNING: " + err.Error())
	}
	if err := h.DeleteRunKey(runProxyName); err != nil {
		log("WARNING: the login entry " + runProxyName + " could not be removed: " + err.Error())
	}
	if err := h.SetUserEnv("DOCKER_HOST", tcp); err != nil {
		detail = "stopped working, and DOCKER_HOST could not be set back to " + tcp + ": " + err.Error()
	}
	v.add("docker-wsl-proxy", false, detail)
}
