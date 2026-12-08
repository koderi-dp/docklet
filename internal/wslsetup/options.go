// Package wslsetup sets up Docker for Windows without Docker Desktop: WSL, a Linux
// distribution with Docker Engine in it, and the Windows side (the docker CLI,
// docker-wsl-proxy, DOCKER_HOST, login autostart). It inspects first, builds a plan
// from what it found, and changes only what is missing. Everything inside the
// distribution is done by package wsldocker.
package wslsetup

import (
	"errors"
	"regexp"

	"docklet/internal/model"
)

// DefaultDistro is the distribution used when none is named.
const DefaultDistro = "Debian"

var (
	distroName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	linuxUser  = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
)

// Normalize fills in defaults and reports the first invalid option.
func Normalize(o model.WSLSetupOptions) (model.WSLSetupOptions, error) {
	if o.Distro == "" {
		o.Distro = DefaultDistro
	}
	switch {
	case !distroName.MatchString(o.Distro):
		return o, errors.New("the distribution name may only contain letters, digits, dots, dashes and underscores")
	case o.LinuxUser == "root" || (o.LinuxUser != "" && !linuxUser.MatchString(o.LinuxUser)):
		return o, errors.New("the Linux user must be a lower-case name such as debian, and not root")
	case o.Port != 0 && (o.Port < 1024 || o.Port > 65535):
		return o, errors.New("the port must be between 1024 and 65535")
	}
	return o, nil
}
