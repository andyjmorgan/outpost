package main

import (
	"runtime"

	"github.com/andyjmorgan/outpost/internal/host/config"
)

// desktopSelf is what /desktop/self answers (web/src/desktop.ts, DesktopSelf).
type desktopSelf struct {
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	// ControlPlane is the Outpost server the app works with, as an origin (https://host). The
	// page's own origin is the app's loopback address, which is no use in a command to copy.
	ControlPlane string     `json:"controlPlane"`
	Host         *localHost `json:"host,omitempty"`
}

// localHost is the host agent's enrolment on this computer.
type localHost struct {
	DeviceID string `json:"deviceId"`
	Name     string `json:"name,omitempty"`
	State    string `json:"state,omitempty"`
	Version  string `json:"version,omitempty"`
	Running  bool   `json:"running"`
	// HostKey is the running agent's public key, in hex, when it takes clients on this computer
	// directly (/desktop/host). The window pins it as it pins the key the relay lists.
	HostKey string `json:"hostKey,omitempty"`
	// socket is where the running agent takes those clients.
	socket string
}

// readSelf reads the host agent's own state directory: device.json says which machine this
// is, status.json what its daemon last said it was doing. The app trusts these files as much as
// the agent does: they belong to the same user.
func readSelf() desktopSelf {
	out := desktopSelf{Version: version, OS: runtime.GOOS, Arch: runtime.GOARCH}
	dir, err := config.Dir()
	if err != nil {
		return out
	}
	dev, err := config.LoadDevice(dir)
	if err != nil || dev.DeviceID == "" {
		return out
	}
	out.Host = &localHost{DeviceID: dev.DeviceID, Name: dev.Name}
	if st, err := config.LoadStatus(dir); err == nil {
		out.Host.Running = st.PID > 0 && pidAlive(st.PID)
		out.Host.Version = st.Version
		if out.Host.Running {
			out.Host.State = st.State
			if st.ClientSocket != "" && st.HostKey != "" {
				out.Host.HostKey, out.Host.socket = st.HostKey, st.ClientSocket
			}
		}
	}
	return out
}
