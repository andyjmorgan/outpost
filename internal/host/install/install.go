// Package install runs the agent as a per-user service: a systemd user unit on Linux, a launchd
// agent on macOS, a Task Scheduler task on Windows. None needs root or an administrator; the
// agent always runs as the user who enrolled.
//
// On Windows the task is registered for the installing user alone, starts at their logon, and
// runs with their own token and least privilege, which a standard user may set up. The
// alternatives were worse: a Windows service needs an administrator to install and runs in
// session 0, away from the user's profile, credentials and desktop; a Run key under HKCU needs no
// rights either, but starts the agent once at logon and nothing more, with no way to end it or
// run it again from outside and nothing to start it again if it fails. A task can be ended and
// run on demand (`schtasks /End`, `/Run`), which updates use to restart it, and Task Scheduler
// retries one that fails to start (RestartOnFailure). See TaskXMLText for how it runs.
package install

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"text/template"
)

// Names.
const (
	SystemdUnit  = "outpost-host.service"
	LaunchdLabel = "ai.andrewmorgan.outpost.host"
)

// Spec is what the service runs.
type Spec struct {
	// Binary is the absolute path of outpost-host.
	Binary string
	// Env is passed to the service (OUTPOST_CONTROL_PLANE, OUTPOST_ISSUER, OUTPOST_CONFIG_DIR and
	// the update settings, when set).
	Env map[string]string
	// Home is the user's home directory.
	Home string
}

// Paths returns the unit file (on Windows, the task's definition) and the log file (macOS and
// Windows) for this OS.
func Paths(home string) (unit, logFile string, err error) {
	switch runtime.GOOS {
	case "linux":
		cfg := os.Getenv("XDG_CONFIG_HOME")
		if cfg == "" {
			cfg = filepath.Join(home, ".config")
		}
		return filepath.Join(cfg, "systemd", "user", SystemdUnit), "", nil
	case "darwin":
		return filepath.Join(home, "Library", "LaunchAgents", LaunchdLabel+".plist"),
			filepath.Join(home, "Library", "Logs", "outpost-host.log"), nil
	case "windows":
		unit, logFile := windowsPaths(home)
		return unit, logFile, nil
	}
	return "", "", fmt.Errorf("install is supported on linux, darwin and windows, not %s", runtime.GOOS)
}

type envPair struct{ Name, Value string }

func pairs(env map[string]string) []envPair {
	out := make([]envPair, 0, len(env))
	for k, v := range env {
		out = append(out, envPair{k, v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// systemd quoting: a value in double quotes with \ and " escaped, % doubled.
func systemdQuote(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	s = strings.ReplaceAll(s, "%", "%%")
	return `"` + s + `"`
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

var unitTemplate = template.Must(template.New("unit").Funcs(template.FuncMap{"q": systemdQuote}).Parse(`[Unit]
Description=Outpost host agent (outpost-host)
Documentation=https://github.com/andyjmorgan/outpost
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart={{q .Binary}} run
# A deliberate stop (revoked, replaced, signed out) exits 0 and stays stopped.
Restart=on-failure
RestartSec=10
{{range .Env}}Environment={{q (printf "%s=%s" .Name .Value)}}
{{end}}
[Install]
WantedBy=default.target
`))

var plistTemplate = template.Must(template.New("plist").Funcs(template.FuncMap{"x": xmlEscape}).Parse(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>Label</key>
  <string>{{.Label}}</string>
  <key>ProgramArguments</key>
  <array>
    <string>{{x .Binary}}</string>
    <string>run</string>
  </array>
  <key>RunAtLoad</key>
  <true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key>
    <false/>
  </dict>
  <key>ThrottleInterval</key>
  <integer>10</integer>
  <key>ProcessType</key>
  <string>Background</string>
  <key>StandardOutPath</key>
  <string>{{x .Log}}</string>
  <key>StandardErrorPath</key>
  <string>{{x .Log}}</string>
{{- if .Env}}
  <key>EnvironmentVariables</key>
  <dict>
{{- range .Env}}
    <key>{{x .Name}}</key>
    <string>{{x .Value}}</string>
{{- end}}
  </dict>
{{- end}}
</dict>
</plist>
`))

// SystemdUnitText renders the unit.
func SystemdUnitText(s Spec) string {
	var b bytes.Buffer
	_ = unitTemplate.Execute(&b, map[string]any{"Binary": s.Binary, "Env": pairs(s.Env)})
	return b.String()
}

// LaunchdPlistText renders the plist.
func LaunchdPlistText(s Spec, logFile string) string {
	var b bytes.Buffer
	_ = plistTemplate.Execute(&b, map[string]any{"Label": LaunchdLabel, "Binary": s.Binary, "Log": logFile, "Env": pairs(s.Env)})
	return b.String()
}

// Runner runs a command and returns its combined output (tests replace it).
type Runner func(name string, args ...string) (string, error)

// Exec runs commands for real.
func Exec(name string, args ...string) (string, error) {
	out, err := exec.Command(name, args...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// Install writes the unit and starts it (unless start is false). It returns notes for the user.
func Install(s Spec, start bool, run Runner) ([]string, error) {
	unit, logFile, err := Paths(s.Home)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(unit), 0o755); err != nil {
		return nil, err
	}
	var notes []string
	switch runtime.GOOS {
	case "linux":
		if err := os.WriteFile(unit, []byte(SystemdUnitText(s)), 0o644); err != nil {
			return nil, err
		}
		notes = append(notes, "wrote "+unit)
		if !start {
			return notes, nil
		}
		if out, err := run("systemctl", "--user", "daemon-reload"); err != nil {
			if noUserSystemd(out, err) {
				// A container or workspace without systemd: nothing can run the unit here, so
				// warn and say how to run the agent instead of failing the install.
				reason := firstLine(out)
				if out == "" {
					reason = err.Error()
				}
				return append(notes,
					"warning: systemd user services are unavailable here ("+reason+"); the agent was not started. Either:",
					"  - if this machine runs systemd: sudo loginctl enable-linger "+os.Getenv("USER")+", log in as that user directly (not su or sudo), and run outpost-host install again",
					"  - otherwise (a container or workspace): nohup outpost-host run >~/.outpost-host.log 2>&1 &   (add it to the startup script to survive restarts)",
				), nil
			}
			return notes, fmt.Errorf("systemctl --user daemon-reload: %v: %s", err, out)
		}
		// Already running means this is an upgrade: enable --now would leave the old binary
		// running, so restart it afterwards.
		_, activeErr := run("systemctl", "--user", "is-active", "--quiet", SystemdUnit)
		if out, err := run("systemctl", "--user", "enable", "--now", SystemdUnit); err != nil {
			return notes, fmt.Errorf("systemctl --user enable --now: %v: %s", err, out)
		}
		if activeErr == nil {
			if out, err := run("systemctl", "--user", "restart", SystemdUnit); err != nil {
				return notes, fmt.Errorf("systemctl --user restart: %v: %s", err, out)
			}
		}
		notes = append(notes, "enabled and started "+SystemdUnit)
		user := os.Getenv("USER")
		if out, err := run("loginctl", "show-user", user, "--property=Linger"); err != nil || !strings.Contains(out, "Linger=yes") {
			notes = append(notes, "to keep the agent running while you are logged out: loginctl enable-linger "+user)
		}
	case "darwin":
		if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(unit, []byte(LaunchdPlistText(s, logFile)), 0o644); err != nil {
			return nil, err
		}
		notes = append(notes, "wrote "+unit)
		if !start {
			return notes, nil
		}
		domain := fmt.Sprintf("gui/%d", os.Getuid())
		_, _ = run("launchctl", "bootout", domain+"/"+LaunchdLabel)
		if out, err := run("launchctl", "bootstrap", domain, unit); err != nil {
			return notes, fmt.Errorf("launchctl bootstrap: %v: %s", err, out)
		}
		notes = append(notes, "loaded "+LaunchdLabel+"; logs in "+logFile)
	case "windows":
		u, err := user.Current()
		if err != nil {
			return nil, err
		}
		return installWindows(s, u.Username, unit, logFile, start, run)
	}
	return notes, nil
}

// noUserSystemd reports whether a systemctl --user failure means there is no systemd user
// manager to talk to: systemctl is missing, or its bus is not there.
func noUserSystemd(out string, err error) bool {
	return errors.Is(err, exec.ErrNotFound) ||
		strings.Contains(out, "Failed to connect to bus") ||
		strings.Contains(out, "System has not been booted with systemd")
}

// Uninstall stops the service and removes the unit. A missing unit is not an error. The
// installed binaries stay: the uninstall command deletes them afterwards, and unenrol keeps
// them so the machine can be enrolled again.
func Uninstall(home string, run Runner) ([]string, error) {
	unit, _, err := Paths(home)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(unit); errors.Is(err, os.ErrNotExist) {
		return []string{"no service installed"}, nil
	}
	switch runtime.GOOS {
	case "linux":
		_, _ = run("systemctl", "--user", "disable", "--now", SystemdUnit)
	case "darwin":
		_, _ = run("launchctl", "bootout", fmt.Sprintf("gui/%d/%s", os.Getuid(), LaunchdLabel))
	case "windows":
		uninstallWindows(run)
	}
	if err := os.Remove(unit); err != nil {
		return nil, err
	}
	notes := []string{"removed " + unit}
	if runtime.GOOS == "linux" {
		_, _ = run("systemctl", "--user", "daemon-reload")
	}
	return notes, nil
}

// Restart restarts the installed service so it runs the binary now on disk. It reports false,
// with no error, when no service is installed or running: there is nothing to restart.
func Restart(home string, run Runner) (bool, error) {
	unit, _, err := Paths(home)
	if err != nil {
		return false, err
	}
	if _, err := os.Stat(unit); err != nil {
		return false, nil
	}
	switch runtime.GOOS {
	case "linux":
		if _, err := run("systemctl", "--user", "is-active", "--quiet", SystemdUnit); err != nil {
			return false, nil
		}
		if out, err := run("systemctl", "--user", "restart", SystemdUnit); err != nil {
			return false, fmt.Errorf("systemctl --user restart: %v: %s", err, out)
		}
	case "darwin":
		target := fmt.Sprintf("gui/%d/%s", os.Getuid(), LaunchdLabel)
		if _, err := run("launchctl", "print", target); err != nil {
			return false, nil
		}
		if out, err := run("launchctl", "kickstart", "-k", target); err != nil {
			return false, fmt.Errorf("launchctl kickstart: %v: %s", err, out)
		}
	case "windows":
		return restartWindows(run)
	}
	return true, nil
}

// ServiceState describes the installed service in a line ("not installed" when there is none).
func ServiceState(home string, run Runner) string {
	unit, _, err := Paths(home)
	if err != nil {
		return err.Error()
	}
	if _, err := os.Stat(unit); err != nil {
		return "not installed"
	}
	switch runtime.GOOS {
	case "linux":
		out, _ := run("systemctl", "--user", "is-active", SystemdUnit)
		return "systemd user unit " + SystemdUnit + ": " + firstLine(out)
	case "darwin":
		out, err := run("launchctl", "print", fmt.Sprintf("gui/%d/%s", os.Getuid(), LaunchdLabel))
		if err != nil {
			return "launchd agent " + LaunchdLabel + ": not loaded"
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.Contains(line, "state =") {
				return "launchd agent " + LaunchdLabel + ": " + strings.TrimSpace(line)
			}
		}
		return "launchd agent " + LaunchdLabel + ": loaded"
	case "windows":
		return stateWindows(run)
	}
	return "unknown"
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	if line == "" {
		return "unknown"
	}
	return line
}

// LogsCommand returns the command that shows the service's logs.
func LogsCommand(home string, follow bool, lines int) (string, []string, error) {
	switch runtime.GOOS {
	case "linux":
		args := []string{"--user", "-u", SystemdUnit, "-n", fmt.Sprint(lines), "--no-pager"}
		if follow {
			args = append(args, "-f")
		}
		return "journalctl", args, nil
	case "darwin":
		_, logFile, _ := Paths(home)
		args := []string{"-n", fmt.Sprint(lines)}
		if follow {
			args = append(args, "-F")
		}
		return "tail", append(args, logFile), nil
	case "windows":
		_, logFile, _ := Paths(home)
		name, args := logsWindows(logFile, follow, lines)
		return name, args, nil
	}
	return "", nil, fmt.Errorf("logs are supported on linux, darwin and windows, not %s", runtime.GOOS)
}
