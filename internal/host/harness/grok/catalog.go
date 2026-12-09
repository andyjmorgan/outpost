package grok

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/catalog"
	"github.com/andyjmorgan/outpost/internal/host/hostenv"
	"github.com/andyjmorgan/outpost/internal/host/procgroup"
	"github.com/andyjmorgan/outpost/internal/host/session"
)

// ask starts a Grok process of its own, asks it one thing after the handshake, and ends it.
// Neither question the catalog asks needs a session.
func (a *Adapter) ask(ctx context.Context, method string, result any) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd, err := a.command(ctx, "agent", "stdio")
	if err != nil {
		return err
	}
	// Not in anybody's project: Grok keeps notes of the folders it is started in.
	cmd.Dir = os.TempDir()
	procgroup.Own(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := procgroup.Start(cmd); err != nil {
		return err
	}
	// Grok and the daemon it starts go when stdin closes; the kill is for one that does not.
	defer func() {
		_ = in.Close()
		_ = procgroup.Kill(cmd.Process.Pid)
		_ = cmd.Wait()
	}()
	lines := bufio.NewScanner(out)
	lines.Buffer(make([]byte, 64*1024), 32<<20)
	call := func(id int, method string, params object, result any) error {
		line, _ := json.Marshal(object{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
		if _, err := in.Write(append(line, '\n')); err != nil {
			return err
		}
		for lines.Scan() {
			var f struct {
				ID     json.RawMessage
				Method string
				Result json.RawMessage
				Error  *struct {
					Code    int
					Message string
				}
			}
			// Grok's notifications, and anything that is not the protocol, are passed over.
			if json.Unmarshal(lines.Bytes(), &f) != nil || f.Method != "" || string(f.ID) != fmt.Sprint(id) {
				continue
			}
			if f.Error != nil {
				if f.Error.Code == -32000 {
					return signedOut()
				}
				return fmt.Errorf("%s: %s (%d)", method, f.Error.Message, f.Error.Code)
			}
			return json.Unmarshal(f.Result, result)
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("Grok CLI exited before answering " + method)
	}
	var h hello
	if err := call(1, "initialize", object{"protocolVersion": 1, "clientInfo": object{"name": "outpost", "version": "1"}, "clientCapabilities": object{}}, &h); err != nil {
		return err
	}
	if err := h.check(); err != nil {
		return err
	}
	return call(2, method, object{}, result)
}

// offered says whether a model runs on a standard Grok plan: xAI's own (grok-*), Cursor's own
// (composer-*) and "default", which is Auto. Grok lists every other provider's models too,
// but on a standard plan each of those fails at once as not included, so they are left out.
func offered(id string) bool {
	return id == "default" || strings.HasPrefix(id, "grok-") || strings.HasPrefix(id, "composer-")
}

func (a *Adapter) Models(ctx context.Context) ([]catalog.Model, error) {
	// This one extension answers with its result inside a result.
	var listed struct{ Result models }
	if err := a.ask(ctx, "_x.ai/models/list", &listed); err != nil {
		return nil, fmt.Errorf("reading Grok models: %w", err)
	}
	var out []catalog.Model
	for _, m := range listed.Result.AvailableModels {
		if !offered(m.ModelID) {
			continue
		}
		model := catalog.Model{ID: m.ModelID, Label: m.Name, Description: m.Description, Default: m.ModelID == listed.Result.CurrentModelID}
		if m.Meta.SupportsReasoningEffort {
			for _, e := range m.Meta.ReasoningEfforts {
				model.Efforts = append(model.Efforts, e.Value)
			}
		}
		out = append(out, model)
	}
	if len(out) == 0 {
		return nil, errors.New("Grok returned no model catalog")
	}
	return out, nil
}

func (a *Adapter) Usage(ctx context.Context) (catalog.Usage, error) {
	var raw json.RawMessage
	if err := a.ask(ctx, "_x.ai/account/usage", &raw); err != nil {
		return catalog.Usage{}, fmt.Errorf("reading Grok usage: %w", err)
	}
	out, err := usage(raw)
	if err != nil || len(out.Limits) == 0 {
		return out, err
	}
	// The usage answer names the plan, not the person. The same Premium sign-in on two
	// machines would otherwise show twice. The seat is the user id stored with the login.
	if user := signedInUser(a.env()); user != "" {
		out.AccountKey = catalog.AccountKey(session.HarnessGrok, user, user)
	}
	return out, nil
}

func (a *Adapter) env() []string {
	if a.Env != nil {
		return a.Env()
	}
	return os.Environ()
}

// authFile is the sign-in Grok itself reads: GROK_AUTH_PATH, else $GROK_HOME/auth.json,
// else ~/.grok/auth.json.
func authFile(env []string) string {
	if p := hostenv.Get(env, "GROK_AUTH_PATH"); p != "" {
		return p
	}
	home := hostenv.Get(env, "GROK_HOME")
	if home == "" {
		if dir := hostenv.HomeOf(env); dir != "" {
			home = filepath.Join(dir, ".grok")
		}
	}
	if home == "" {
		return ""
	}
	return filepath.Join(home, "auth.json")
}

// signedInUser is the interactive login's user id. Grok writes that under cursor::session.
// An API key stored beside it is not the plan, so it is not the seat. With no session entry,
// one other user id is used; several that disagree are not, so two seats are not merged.
func signedInUser(env []string) string {
	path := authFile(env)
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var file map[string]struct {
		UserID string `json:"user_id"`
	}
	if json.Unmarshal(data, &file) != nil {
		return ""
	}
	if id := file["cursor::session"].UserID; id != "" {
		return id
	}
	var ids []string
	for name, entry := range file {
		if entry.UserID == "" || strings.Contains(name, "api_key") {
			continue
		}
		ids = append(ids, entry.UserID)
	}
	slices.Sort(ids)
	if ids = slices.Compact(ids); len(ids) == 1 {
		return ids[0]
	}
	return ""
}

// usage maps the plan's one window. Grok measures a subscription by the week.
func usage(raw []byte) (catalog.Usage, error) {
	var v struct {
		Kind, Plan, Period string
		UsedPercent        *float64
		ResetsAtMs         int64
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return catalog.Usage{}, err
	}
	out := catalog.Usage{Plan: v.Plan}
	if v.Kind != "planUsage" || v.UsedPercent == nil {
		// An account with no plan window (an API key, say) has nothing to measure.
		out.Reason = catalog.ReasonUnsupported
		return out, nil
	}
	l := catalog.Limit{ID: cmp.Or(v.Period, "plan"), Label: "Plan", UsedPercent: math.Round(max(0, min(100, *v.UsedPercent))*100) / 100}
	if v.Period == "weekly" {
		l.Label, l.WindowSeconds = "Weekly", 7*24*3600
	}
	if v.ResetsAtMs > 0 {
		l.ResetsAt = time.UnixMilli(v.ResetsAtMs).UTC().Format(time.RFC3339)
	}
	out.Limits = []catalog.Limit{l}
	return out, nil
}
