package install

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"
	"unicode/utf16"
)

// TaskName is the Task Scheduler task's name.
const TaskName = "outpost-host"

// windowsPaths are the task's definition (kept to mark the install, and re-registered by an
// upgrade) and the log, under %LOCALAPPDATA%.
func windowsPaths(home string) (unit, logFile string) {
	base := os.Getenv("LOCALAPPDATA")
	if base == "" {
		base = filepath.Join(home, "AppData", "Local")
	}
	dir := filepath.Join(base, "outpost-host")
	return filepath.Join(dir, "service", TaskName+".xml"), filepath.Join(dir, "outpost-host.log")
}

// WindowsArg quotes one argument for a Windows command line, as CommandLineToArgvW reads it back.
func WindowsArg(s string) string {
	if s == "" {
		return `""`
	}
	if !strings.ContainsAny(s, " \t\"") {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	slashes := 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\\':
			slashes++
		case '"':
			for ; slashes > 0; slashes-- {
				b.WriteByte('\\')
			}
			b.WriteByte('\\')
		default:
			slashes = 0
		}
		b.WriteByte(s[i])
	}
	for ; slashes > 0; slashes-- {
		b.WriteByte('\\')
	}
	b.WriteByte('"')
	return b.String()
}

// taskArguments is what conhost runs: the agent, with its log file and settings.
func taskArguments(s Spec, logFile string) string {
	args := []string{"--headless", WindowsArg(s.Binary), "run", "--log-file", WindowsArg(logFile)}
	for _, p := range pairs(s.Env) {
		args = append(args, "--env", WindowsArg(p.Name+"="+p.Value))
	}
	return strings.Join(args, " ")
}

var taskTemplate = template.Must(template.New("task").Funcs(template.FuncMap{"x": xmlEscape}).Parse(`<?xml version="1.0" encoding="UTF-16"?>
<Task version="1.2" xmlns="http://schemas.microsoft.com/windows/2004/02/mit/task">
  <RegistrationInfo>
    <Description>Outpost host agent (outpost-host)</Description>
    <URI>\{{x .Name}}</URI>
  </RegistrationInfo>
  <Triggers>
    <LogonTrigger>
      <Enabled>true</Enabled>
      <UserId>{{x .User}}</UserId>
    </LogonTrigger>
  </Triggers>
  <Principals>
    <Principal id="Author">
      <UserId>{{x .User}}</UserId>
      <LogonType>InteractiveToken</LogonType>
      <RunLevel>LeastPrivilege</RunLevel>
    </Principal>
  </Principals>
  <Settings>
    <MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>
    <DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>
    <StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>
    <AllowHardTerminate>true</AllowHardTerminate>
    <StartWhenAvailable>true</StartWhenAvailable>
    <RunOnlyIfNetworkAvailable>false</RunOnlyIfNetworkAvailable>
    <IdleSettings>
      <StopOnIdleEnd>false</StopOnIdleEnd>
      <RestartOnIdle>false</RestartOnIdle>
    </IdleSettings>
    <AllowStartOnDemand>true</AllowStartOnDemand>
    <Enabled>true</Enabled>
    <Hidden>false</Hidden>
    <RunOnlyIfIdle>false</RunOnlyIfIdle>
    <ExecutionTimeLimit>PT0S</ExecutionTimeLimit>
    <Priority>7</Priority>
    <RestartOnFailure>
      <Interval>PT1M</Interval>
      <Count>999</Count>
    </RestartOnFailure>
  </Settings>
  <Actions Context="Author">
    <Exec>
      <Command>{{x .Conhost}}</Command>
      <Arguments>{{x .Arguments}}</Arguments>
    </Exec>
  </Actions>
</Task>
`))

// TaskXMLText renders the task for user (DOMAIN\name, as os/user reports it).
//
// The task runs the agent under `conhost.exe --headless`: a console with no window. Started on
// its own, a console program gets a console window at every logon (or a Windows Terminal tab),
// and every console program the agent then ran without a console of its own would flash one.
// With a headless console the agent and everything it starts share one that is never shown, and
// ending the task closes that console, which Go delivers to the agent as SIGTERM: it stops as it
// does under systemd. Task Scheduler cannot set environment variables or redirect output, so
// Spec.Env travels as `run --env NAME=VALUE` (none of it is secret: see update.ServiceEnv), and
// the log goes to a file with `run --log-file`.
func TaskXMLText(s Spec, user, logFile string) string {
	root := os.Getenv("SystemRoot")
	if root == "" {
		root = `C:\Windows`
	}
	var b bytes.Buffer
	_ = taskTemplate.Execute(&b, map[string]any{"Name": TaskName, "User": user,
		"Conhost": root + `\System32\conhost.exe`, "Arguments": taskArguments(s, logFile)})
	return strings.ReplaceAll(b.String(), "\n", "\r\n")
}

// utf16File is text as schtasks reads a task file: UTF-16, little-endian, with a byte order mark.
func utf16File(text string) []byte {
	units := utf16.Encode([]rune(text))
	out := make([]byte, 2, 2+2*len(units))
	binary.LittleEndian.PutUint16(out, 0xfeff)
	for _, u := range units {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	return out
}

func installWindows(s Spec, user, unit, logFile string, start bool, run Runner) ([]string, error) {
	if err := os.MkdirAll(filepath.Dir(logFile), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(unit, utf16File(TaskXMLText(s, user, logFile)), 0o644); err != nil {
		return nil, err
	}
	notes := []string{"wrote " + unit}
	if !start {
		return notes, nil
	}
	// Registering again replaces the task but leaves a running agent as it is: end it, so the
	// one started below runs the binary and settings now installed.
	_, _ = run("schtasks", "/End", "/TN", TaskName)
	if out, err := run("schtasks", "/Create", "/TN", TaskName, "/XML", unit, "/F"); err != nil {
		return notes, fmt.Errorf("schtasks /Create: %v: %s", err, out)
	}
	if out, err := run("schtasks", "/Run", "/TN", TaskName); err != nil {
		return notes, fmt.Errorf("schtasks /Run: %v: %s", err, out)
	}
	return append(notes, "registered and started the scheduled task "+TaskName+" (at logon); logs in "+logFile), nil
}

func uninstallWindows(run Runner) {
	_, _ = run("schtasks", "/End", "/TN", TaskName)
	_, _ = run("schtasks", "/Delete", "/TN", TaskName, "/F")
}

// restartWindows ends the task and runs it again. It reports false when the task is not
// registered.
func restartWindows(run Runner) (bool, error) {
	if _, err := run("schtasks", "/Query", "/TN", TaskName); err != nil {
		return false, nil
	}
	_, _ = run("schtasks", "/End", "/TN", TaskName)
	if out, err := run("schtasks", "/Run", "/TN", TaskName); err != nil {
		return false, fmt.Errorf("schtasks /Run: %v: %s", err, out)
	}
	return true, nil
}

// stateWindows is the task's status as Task Scheduler words it (in the system's language).
func stateWindows(run Runner) string {
	out, err := run("schtasks", "/Query", "/TN", TaskName, "/FO", "CSV", "/NH")
	if err != nil {
		return "scheduled task " + TaskName + ": not registered"
	}
	// "TaskName","Next Run Time","Status"
	fields := strings.Split(firstLine(out), `","`)
	status := "registered"
	if len(fields) >= 3 {
		status = strings.Trim(fields[2], `"`)
	}
	return "scheduled task " + TaskName + ": " + status
}

// logsWindows shows the log file with PowerShell, which every Windows has: there is no tail.
func logsWindows(logFile string, follow bool, lines int) (string, []string) {
	script := fmt.Sprintf("Get-Content -LiteralPath '%s' -Tail %d", strings.ReplaceAll(logFile, "'", "''"), lines)
	if follow {
		script += " -Wait"
	}
	return "powershell.exe", []string{"-NoProfile", "-NonInteractive", "-Command", script}
}
