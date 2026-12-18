package agent

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/andyjmorgan/outpost/internal/agentprompt"
	"github.com/andyjmorgan/outpost/internal/host/channel"
	"github.com/andyjmorgan/outpost/internal/host/rpc"
	"github.com/andyjmorgan/outpost/internal/host/session"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

const maxAgentZIP = 64 << 20 // same as file transfers in the apps

func zipAgent(data []byte) ([]byte, error) {
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	f, err := z.Create("agent.json")
	if err != nil {
		return nil, err
	}
	if _, err = f.Write(data); err != nil {
		return nil, err
	}
	if err = z.Close(); err != nil {
		return nil, err
	}
	if buf.Len() > maxAgentZIP {
		return nil, wire.Errorf(wire.CodeBadParams, "this backup exceeds the 64 MiB ZIP limit")
	}
	return buf.Bytes(), nil
}

// Never extract a path from the archive. Bound both the declared and actual
// expanded size and read through EOF to verify the ZIP checksum.
func unzipAgent(data []byte) (*session.AgentArchive, error) {
	invalid := wire.Errorf(wire.CodeBadParams, "choose a valid Outpost agent ZIP")
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(z.File) != 1 {
		return nil, invalid
	}
	f := z.File[0]
	if f.Name != "agent.json" || !f.Mode().IsRegular() || f.UncompressedSize64 > session.MaxAgentJSON {
		return nil, invalid
	}
	r, err := f.Open()
	if err != nil {
		return nil, invalid
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, session.MaxAgentJSON+1))
	if err != nil || len(b) > session.MaxAgentJSON {
		return nil, invalid
	}
	var ar session.AgentArchive
	if err = json.Unmarshal(b, &ar); err != nil || (ar.Version != 1 && ar.Version != 2) {
		return nil, invalid
	}
	return &ar, nil
}

func (a *Agent) checkRestore(profile session.AgentSettings) error {
	h := a.Hello()
	tool := map[string]*wire.ToolVersion{"claude": h.Claude, "codex": h.Codex, "antigravity": h.Antigravity, "grok": h.Grok, "opencode": h.Opencode, "pi": h.Pi}[profile.Harness]
	if tool == nil || (profile.Harness != "claude" && profile.Harness != "codex" && len(tool.PermissionModes) == 0) {
		return wire.Errorf(wire.CodeBadParams, "install a supported version of %s on the destination first", profile.Harness)
	}
	if !slices.Contains(a.harnessModes(profile.Harness), wire.SessionMode(profile.Mode)) {
		return wire.Errorf(wire.CodeBadParams, "the destination does not support this agent's permissions")
	}
	return nil
}

func migrationOff() error {
	return wire.Errorf(403, "turn on Agent migration in Preferences → Labs first")
}

func registerAgentTransfers(router *rpc.Router, root, home string, svc *session.Service, host *Agent, mu *sync.Mutex) {
	// Read the current choice on every call, including calls from an already open browser.
	handle := func(method string, handler rpc.Handler) {
		router.Handle(method, func(c *rpc.Call) (any, error) {
			if !svc.MigrationEnabled() {
				return nil, migrationOff()
			}
			return handler(c)
		}, false)
	}
	handle(wire.MethodAgentsBackup, rpc.Typed(func(c *rpc.Call, p *wire.AgentIDParams) (any, error) {
		raw, snapshot, err := svc.BackupAgent(c.Ctx, p.ID, wire.Val(p.Revision, ""))
		if err != nil {
			return nil, session.WireError(err)
		}
		data, err := zipAgent(raw)
		if err != nil {
			return nil, err
		}
		ch, err := c.Mux.Open(channel.Options{})
		if err != nil {
			return nil, err
		}
		c.After(func() {
			go func() {
				defer ch.Close()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				if err := ch.Write(ctx, data); err != nil {
					ch.Fail(wire.CodeAgentError, err.Error())
					return
				}
				if ch.CloseWrite() == nil {
					_ = ch.WaitAcked(ctx)
				}
			}()
		})
		return wire.AgentBackupResult{Channel: ch.ID, Size: int64(len(data)), Sha256: fmt.Sprintf("%x", sha256.Sum256(data)), Snapshot: snapshot}, nil
	}))

	restore := func(ctx context.Context, p *wire.AgentRestoreParams, data []byte, revision string) error {
		ar, err := unzipAgent(data)
		if err != nil {
			return err
		}
		if p.ID != nil && ar.ID != *p.ID {
			return wire.Errorf(wire.CodeBadParams, "the agent ID does not match the move")
		}
		path, err := definitionPath(root, ar.ID)
		if err != nil {
			return err
		}
		// The folder in the backup belongs to the source machine.
		ar.Profile.Cwd = p.Cwd
		profile := profileRequest{definitionRequest: definitionRequest{ID: ar.ID, Prompt: ar.Prompt}, AgentSettings: ar.Profile}
		if err = profile.validate(true); err != nil {
			return err
		}
		ar.Profile = profile.AgentSettings
		if err = host.checkRestore(ar.Profile); err != nil {
			return err
		}
		mu.Lock()
		defer mu.Unlock()
		if _, err = os.Lstat(path); err == nil {
			return wire.Errorf(wire.CodeConflict, "an agent or definition with this ID already exists on the destination")
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		doc := agentprompt.Stable + promptDivider + session.GuardAnswerTag(ar.Prompt)
		tmp, err := stageDocument(path, doc)
		if err != nil {
			return err
		}
		defer os.Remove(tmp)
		if _, err = svc.RestoreAgent(ctx, ar, home, doc, revision); err != nil {
			return session.WireError(err)
		}
		return os.Rename(tmp, path)
	}

	handle(wire.MethodAgentsRestore, rpc.Typed(func(c *rpc.Call, p *wire.AgentRestoreParams) (any, error) {
		if p.Size <= 0 || p.Size > maxAgentZIP || len(p.Sha256) != 64 {
			return nil, wire.Errorf(wire.CodeBadParams, "provide the SHA-256 and size of an agent ZIP up to 64 MiB")
		}
		revision := "rev_" + wire.NewUUID()
		ch, err := c.Mux.Open(channel.Options{Inbound: true})
		if err != nil {
			return nil, err
		}
		c.After(func() {
			go func() {
				defer ch.Close()
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
				defer cancel()
				data, err := readAgentZIP(ctx, ch, p)
				if err == nil {
					err = restore(ctx, p, data, revision)
				}
				if err != nil {
					e := rpc.AsWireError(err)
					ch.Fail(e.Code, e.Message)
					return
				}
				_ = ch.CloseWrite()
			}()
		})
		return wire.AgentRestoreResult{Channel: ch.ID, Revision: revision}, nil
	}))

	handle(wire.MethodAgentsFinishMove, rpc.Typed(func(c *rpc.Call, p *wire.AgentFinishMoveParams) (any, error) {
		path, err := definitionPath(root, p.ID)
		if err != nil {
			return nil, err
		}
		mu.Lock()
		defer mu.Unlock()
		unpublish := func() error {
			if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			_ = os.Remove(filepath.Dir(path)) // only if empty
			return nil
		}
		restore := func(doc string) error { return restoreDocument(root, p.ID, doc) }
		return wire.EmptyResult{}, session.WireError(svc.FinishMove(c.Ctx, p.ID, p.Snapshot, unpublish, restore))
	}))

	handle(wire.MethodAgentsPendingTimers, rpc.Typed(func(c *rpc.Call, p *wire.AgentIDParams) (any, error) {
		return svc.PendingAgentTimers(c.Ctx, p.ID)
	}))
	handle(wire.MethodAgentsApplyTimers, rpc.Typed(func(c *rpc.Call, p *wire.AgentApplyTimersParams) (any, error) {
		caller, ok := c.Caller.Stored()
		if !ok {
			return nil, wire.Errorf(403, "restoring timers needs an attributed caller")
		}
		return wire.EmptyResult{}, session.WireError(svc.ApplyAgentTimers(c.Ctx, p.ID, p.Revision, wire.Val(p.Discard, false), caller))
	}))
}

func readAgentZIP(ctx context.Context, ch *channel.Channel, p *wire.AgentRestoreParams) ([]byte, error) {
	var data []byte
	for {
		chunk, err := ch.Read(ctx)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		if int64(len(data)+len(chunk)) > p.Size {
			return nil, wire.Errorf(wire.CodeBadParams, "backup exceeds its declared size")
		}
		data = append(data, chunk...)
		ch.Ack(len(chunk))
	}
	if int64(len(data)) != p.Size || fmt.Sprintf("%x", sha256.Sum256(data)) != p.Sha256 {
		return nil, wire.Errorf(wire.CodeBadParams, "backup size or SHA-256 mismatch")
	}
	return data, nil
}
