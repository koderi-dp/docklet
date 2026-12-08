package wslsetup

// docker-wsl-proxy serves \\.\pipe\docker_engine, where Windows programs look for
// Docker, and turns C:\... bind mount paths into /mnt/c/.... It is a fork of
// felipecrs/docker-wsl-proxy built by the fork's own GitHub Actions workflow.
// To move to a newer release, change the tag, the version and the two SHA-256
// values (from the release's checksums.txt).
//
// Never use v0.1.1-koderi.1 or upstream v0.1.0: built with Go 1.27.0, they crash
// with "fatal error: unknown caller pc" on the first docker run.
const (
	ProxyRepo    = "koderi-dp/docker-wsl-proxy"
	ProxyTag     = "v0.1.1-koderi.2"
	ProxyVersion = "0.1.1-koderi.2"

	proxyImage = "docker-wsl-proxy.exe"
	pipeName   = "docker_engine"
	// PipeHost is the DOCKER_HOST value for the pipe the proxy serves.
	PipeHost = "npipe:////./pipe/docker_engine"
)

// ProxySHA256 is the checksum of the release zip for each architecture.
var ProxySHA256 = map[string]string{
	"amd64": "68bcb487b32e41c94feb61f3cf246bb2134b968204c64654891ea8c375e58440",
	"arm64": "080c589edd33bc6d1d5b9b27a1dd45d4c5a9dd5c2df43b1bb013ce4ca41f9608",
}

// ProxyURL is the download address of the release zip for an architecture.
func ProxyURL(arch string) string {
	return "https://github.com/" + ProxyRepo + "/releases/download/" + ProxyTag + "/docker-wsl-proxy-windows-" + arch + ".zip"
}
