// Package grok drives xAI's Grok CLI (Grok Build) over ACP on stdio: `grok agent stdio`. The
// protocol is package acp's; this is what is Grok's own. Its extensions are sent and received
// with a leading underscore (_x.ai/…).
package grok

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/harness/acp"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"golang.org/x/mod/semver"
)

type object = acp.Object

type Adapter struct {
	OnWire func(sessionID, direction string, line []byte)
	// OnUnknown is told about a message from the CLI that has no mapping (the shape flywheel).
	OnUnknown func(where string, raw json.RawMessage)
	Env       func() []string
	Spawn     func(sessionID string) (env []string, started func(int), done func())
}

// MinVersion is the oldest Grok CLI this adapter drives: the only one its shapes were
// recorded from.
const MinVersion = "2.0.15"

// SupportsACP reports whether this CLI version is one the adapter drives.
func SupportsACP(version string) bool {
	return semver.IsValid("v"+version) && semver.Compare("v"+version, "v"+MinVersion) >= 0
}

func (*Adapter) Harness() string { return session.HarnessGrok }

// A message is steered into a running turn with Grok's own _x.ai/interject. Model and effort
// are session options, and every approval follows the mode live, so nothing but the two
// launch-flag modes needs a new process. A conversation is forked whole.
func (*Adapter) Capabilities() session.Capabilities {
	return session.Capabilities{Steer: true, ModesAtStart: []string{session.ModeAcceptEdits, session.ModeAuto}, Fork: session.ForkLatest}
}

func (a *Adapter) command(ctx context.Context, args ...string) (*exec.Cmd, error) {
	env := os.Environ()
	if a.Env != nil {
		env = a.Env()
	}
	// On Windows, nothing named without a path is looked for in the session's folder first.
	env = hostenv.Harness(env)
	path := hostenv.LookPath(env, "grok")
	if path == "" {
		return nil, errors.New("Grok CLI (grok) is not installed on this machine")
	}
	cmd := exec.CommandContext(ctx, path, args...)
	// A session must not find its CLI replaced under it; updates are asked for (tools.update).
	cmd.Env = append(env, "GROK_DISABLE_AUTOUPDATER=1")
	cmd.WaitDelay = 2 * time.Second
	return cmd, nil
}

// The names Outpost's own MCP servers go by in a Grok session. Grok also loads the servers in
// the person's own configuration (~/.grok/config.toml, ~/.claude.json, a project's .mcp.json),
// and one of those with the same name can leave ours without a connection. People who use
// Outpost with Claude Code already have entries called outpost and outpost-local, so those
// names are the likeliest to be taken. These say whose the servers are, keep the two side by
// side in a list, and read well in a tool name (outpost-session-local__sessions_list).
const (
	localServer  = "outpost-session-local"
	hostedServer = "outpost-session"
)

// signedOut is what a session that cannot start for want of a sign-in fails with.
func signedOut() *session.Failure {
	return &session.Failure{Class: "permission", Message: "Grok is signed out on this machine. Run `grok login --device-code` there, then send the message again."}
}
