package server

import (
	"net"
	"net/http"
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

// installPowerShell is what `irm <server>/install.ps1 | iex` runs. It is the Windows twin of
// installScript: fetch the agent into the user's own programs directory, sign the machine in,
// and start it as a per-user scheduled task. Running it again upgrades the agent in place.
// __SERVER__ is replaced with the address the request was made to, already checked by plainHost,
// and is placed in single quotes so PowerShell does not expand it.
const installPowerShell = `$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
try { [Net.ServicePointManager]::SecurityProtocol = [Net.SecurityProtocolType]::Tls12 } catch {}
$Server = '__SERVER__'

$arch = if ($env:PROCESSOR_ARCHITECTURE -eq 'ARM64' -or $env:PROCESSOR_ARCHITEW6432 -eq 'ARM64') {
  'arm64'
} elseif ($env:PROCESSOR_ARCHITECTURE -eq 'AMD64' -or $env:PROCESSOR_ARCHITEW6432 -eq 'AMD64') {
  'amd64'
} else {
  Write-Error "Outpost does not run on $env:PROCESSOR_ARCHITECTURE yet."
  exit 1
}

$dir = Join-Path $env:LOCALAPPDATA 'Programs\outpost-host'
New-Item -ItemType Directory -Force -Path $dir | Out-Null
$dest = Join-Path $dir 'outpost-host.exe'
$tmp = Join-Path $dir '.outpost-host.new.exe'

# A running agent holds its own file. The task this installer registers is named outpost-host.
schtasks.exe /End /TN outpost-host *> $null
Write-Host 'Downloading the Outpost agent...'
Invoke-WebRequest -UseBasicParsing -Uri ($Server + '/download/outpost-host-windows-' + $arch + '.exe') -OutFile $tmp
Unblock-File -LiteralPath $tmp
$moved = $false
for ($i = 0; $i -lt 10; $i++) {
  try {
    Move-Item -LiteralPath $tmp -Destination $dest -Force -ErrorAction Stop
    $moved = $true
    break
  } catch {
    Start-Sleep -Milliseconds 300
  }
}
if (-not $moved) { Write-Error "Could not replace $dest. End Outpost on this machine and run this again."; exit 1 }
Unblock-File -LiteralPath $dest

$env:OUTPOST_INSTALLER = '1'
& $dest enrol --control-plane $Server
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }
$env:OUTPOST_CONTROL_PLANE = $Server
& $dest install
if ($LASTEXITCODE -ne 0) { exit $LASTEXITCODE }

Write-Host ''
Write-Host "Done. This machine is now in your list at $Server"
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

// plainHost is a Host header that is only a DNS name, an IPv4 address or a bracketed IPv6
// address, with an optional port: nothing a shell reads as more than a word.
var plainHost = regexp.MustCompile(`^([A-Za-z0-9]([A-Za-z0-9.-]*[A-Za-z0-9])?|\[[0-9A-Fa-f:.]+\])(:[0-9]{1,5})?$`)

// serveInstall writes an install script with this request's own server address filled in.
// A Host header that is more than a name or an address is refused: the script is piped to a shell.
func serveInstall(w http.ResponseWriter, r *http.Request, script, contentType string) {
	if !plainHost.MatchString(r.Host) {
		http.Error(w, "unexpected Host header", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(strings.ReplaceAll(script, "__SERVER__", publicOrigin(r))))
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
