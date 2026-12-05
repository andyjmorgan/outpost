package server

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// installScript is what `curl -fsSL <server>/install.sh | sh` runs: fetch the agent for this
// platform into the user's own bin directory, sign the machine in, and start it as a user
// service. Running it again upgrades the agent in place.
const installScript = `#!/bin/sh
set -eu
SERVER="__SERVER__"

os=$(uname -s | tr '[:upper:]' '[:lower:]')
arch=$(uname -m)
case "$arch" in
  x86_64|amd64) arch=amd64 ;;
  arm64|aarch64) arch=arm64 ;;
  *) echo "Outpost does not run on $arch yet." >&2; exit 1 ;;
esac
case "$os" in
  linux|darwin) ;;
  *) echo "Outpost runs on macOS and Linux. This looks like $os." >&2; exit 1 ;;
esac

dir="$HOME/.local/bin"
mkdir -p "$dir"
echo "Downloading the Outpost agent..."
curl -fsSL "$SERVER/download/outpost-host-$os-$arch" -o "$dir/.outpost-host.new"
chmod +x "$dir/.outpost-host.new"
mv "$dir/.outpost-host.new" "$dir/outpost-host"

OUTPOST_INSTALLER=1 "$dir/outpost-host" enrol --control-plane "$SERVER"
OUTPOST_CONTROL_PLANE="$SERVER" "$dir/outpost-host" install >/dev/null

echo
echo "Done. This machine is now in your list at $SERVER"
case ":$PATH:" in
  *":$dir:"*) ;;
  *) echo "To use the outpost-host command yourself, add $dir to your PATH." ;;
esac
`

var downloadName = regexp.MustCompile(`^outpost-host-(linux|darwin|windows)-(amd64|arm64)(\.exe)?$`)

// agentBinary reads an agent binary's name: outpost-host-<os>-<arch>, with .exe for Windows and
// only for Windows. ok is false for any other name.
func agentBinary(name string) (goos, goarch string, ok bool) {
	m := downloadName.FindStringSubmatch(name)
	if m == nil || (m[1] == "windows") != (m[3] == ".exe") {
		return "", "", false
	}
	return m[1], m[2], true
}

// publicOrigin is the address this request was made to, as the person typed it.
func publicOrigin(r *http.Request) string {
	scheme := "https"
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
		scheme = "http"
	}
	return scheme + "://" + r.Host
}

// Installer serves the agent binaries in dir and the script that installs them.
func Installer(dir string) http.Handler {
	mux := http.NewServeMux()
	// What installed agents ask to keep themselves current. Public, like the binaries.
	mux.Handle("GET /api/v1/agent/latest", &agentRelease{dir: dir})
	mux.HandleFunc("GET /install.sh", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/x-shellscript; charset=utf-8")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write([]byte(strings.ReplaceAll(installScript, "__SERVER__", publicOrigin(r))))
	})
	mux.HandleFunc("GET /download/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		// The agents, and the release's signed checksums the updating agents check them against.
		if _, _, agent := agentBinary(name); !agent && name != "SHA256SUMS" && name != "SHA256SUMS.sig" {
			http.NotFound(w, r)
			return
		}
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err != nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/octet-stream")
		w.Header().Set("Cache-Control", "no-cache")
		http.ServeFile(w, r, path)
	})
	return mux
}
