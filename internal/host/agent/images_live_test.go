//go:build unix

// They drive stand-in CLIs that are shell scripts (testdata), so they need a Unix system.

package agent_test

// Opt-in, real CLI tests through the real host-agent WebSocket and stream channels.
// OUTPOST_LIVE_IMAGES=1 OUTPOST_IMAGE_TEST_PNG=/tmp/input.png OUTPOST_IMAGE_TEST_EXPECT=PIC-... \
//   go test ./internal/agent -run TestLiveImage -v -timeout 8m
// Uses existing local CLI logins and incurs two model calls. Only scratch sessions are created.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/agent"
	"github.com/andyjmorgan/outpost/internal/host/conn"
	"github.com/andyjmorgan/outpost/internal/host/hubtest"
	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func liveImageRig(t *testing.T) (*rig, string, []byte, string) {
	t.Helper()
	if os.Getenv("OUTPOST_LIVE_IMAGES") != "1" {
		t.Skip("set OUTPOST_LIVE_IMAGES=1 for real harness calls")
	}
	data, err := os.ReadFile(os.Getenv("OUTPOST_IMAGE_TEST_PNG"))
	must(t, err)
	expected := os.Getenv("OUTPOST_IMAGE_TEST_EXPECT")
	if expected == "" {
		t.Fatal("OUTPOST_IMAGE_TEST_EXPECT is required")
	}
	home, err := os.UserHomeDir()
	must(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	hub := hubtest.New()
	// Test expectations must never be exposed to a child harness.
	env := []string{}
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "OUTPOST_IMAGE_TEST_") && !strings.HasPrefix(value, "OUTPOST_LIVE_IMAGES=") {
			env = append(env, value)
		}
	}
	a := agent.New(agent.Options{DeviceID: "image-live-test", Home: home, StateDir: t.TempDir(), Env: func() []string { return env }})
	client := conn.New(conn.Config{URL: hub.URL, DeviceID: "image-live-test", Router: a.Router, Hello: a.Hello})
	r := &rig{hub: hub, client: client, agent: a, home: home, ctx: ctx, runErr: make(chan error, 1)}
	go func() { r.runErr <- client.Run(ctx) }()
	t.Cleanup(func() { cancel(); <-r.runErr; a.Shutdown(2 * time.Second); hub.Close() })
	r.host = r.next(t)
	cwd := t.TempDir()
	path := filepath.Join(cwd, ".fabric", "attachments", "screenshot.png")
	sum := sha256.Sum256(data)
	var push wire.FilesPushResult
	must(t, r.host.Call(ctx, wire.MethodFilesPush, wire.FilesPushParams{Path: path, Size: int64(len(data)), Sha256: hex.EncodeToString(sum[:]), Mkdirs: wire.Ptr(true), AllowOutsideHome: wire.Ptr(true), Mode: wire.Ptr[int64](0600)}, &push))
	must(t, r.host.Chan(push.Channel).Send(ctx, data))
	must(t, r.host.Chan(push.Channel).EOF())
	note, err := r.host.Notification(ctx, wire.MethodFilesPushDone)
	must(t, err)
	var done wire.FilesPushDoneParams
	must(t, json.Unmarshal(note.Params, &done))
	if !done.Ok || done.Written != int64(len(data)) || done.Sha256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("upload acknowledgement: %+v", done)
	}
	onDisk, err := os.ReadFile(path)
	must(t, err)
	if !bytes.Equal(data, onDisk) {
		t.Fatal("uploaded bytes differ on disk")
	}
	var pull wire.FilesPullResult
	must(t, r.host.Call(ctx, wire.MethodFilesPull, wire.FilesPullParams{Path: path, AllowOutsideHome: wire.Ptr(true)}, &pull))
	readBack, err := r.host.Chan(pull.Channel).ReadAll(ctx)
	must(t, err)
	if !bytes.Equal(data, readBack) {
		t.Fatal("files.pull changed the image")
	}
	t.Logf("host files.push acknowledgement, disk bytes and files.pull: PASS (%d bytes)", len(data))
	return r, cwd, data, expected
}

func sendJSON(t *testing.T, r *rig, channel int64, value any) {
	t.Helper()
	data, err := json.Marshal(value)
	must(t, err)
	must(t, r.host.Chan(channel).Send(r.ctx, append(data, '\n')))
}

// Inspect only complete JSON lines: stream chunks may split a large base64-bearing frame.
func liveFrames(data []byte) []map[string]any {
	var frames []map[string]any
	parts := bytes.Split(data, []byte{'\n'})
	for _, line := range parts[:len(parts)-1] {
		var frame map[string]any
		if json.Unmarshal(line, &frame) == nil {
			frames = append(frames, frame)
		}
	}
	return frames
}

const imageQuestion = "Read the code printed in the attached image and describe the two colored shapes. Do not use tools. Reply only with the code and the shapes."

func TestLiveImageCodex(t *testing.T) {
	r, cwd, data, expected := liveImageRig(t)
	var attached wire.CodexAttachResult
	must(t, r.host.Call(r.ctx, wire.MethodCodexAttach, wire.CodexAttachParams{Daemon: wire.Ptr("process")}, &attached))
	out := r.host.Chan(attached.Channel)
	id := 0
	call := func(method string, params any) map[string]any {
		id++
		sendJSON(t, r, attached.Channel, map[string]any{"id": id, "method": method, "params": params})
		var reply map[string]any
		_, err := out.Wait(r.ctx, func(state hubtest.State) bool {
			for _, frame := range liveFrames(state.Data) {
				if frame["id"] == float64(id) {
					reply = frame
					return true
				}
			}
			return state.Err != ""
		})
		must(t, err)
		if reply == nil || reply["error"] != nil {
			t.Fatalf("%s: %v", method, reply)
		}
		return reply["result"].(map[string]any)
	}
	call("initialize", map[string]any{"clientInfo": map[string]any{"name": "image-host-test", "version": "1"}, "capabilities": map[string]any{"experimentalApi": true}})
	sendJSON(t, r, attached.Channel, map[string]any{"method": "initialized"})
	thread := call("thread/start", map[string]any{"cwd": cwd, "approvalPolicy": "never", "sandbox": "read-only"})["thread"].(map[string]any)["id"].(string)
	t.Cleanup(func() {
		if r.ctx.Err() == nil {
			call("thread/archive", map[string]any{"threadId": thread})
		}
	})
	url := "data:image/png;base64," + base64.StdEncoding.EncodeToString(data)
	call("turn/start", map[string]any{"threadId": thread, "input": []any{
		map[string]any{"type": "text", "text": imageQuestion},
		map[string]any{"type": "text", "text": "Attached image saved at: " + filepath.Join(cwd, ".fabric", "attachments", "screenshot.png")},
		map[string]any{"type": "image", "url": url},
	}})
	state, err := out.Wait(r.ctx, func(state hubtest.State) bool {
		for _, f := range liveFrames(state.Data) {
			if f["method"] == "turn/completed" {
				return true
			}
		}
		return state.Err != ""
	})
	must(t, err)
	answer := ""
	for _, f := range liveFrames(state.Data) {
		if f["method"] == "turn/completed" {
			turn := f["params"].(map[string]any)["turn"].(map[string]any)
			if turn["status"] != "completed" {
				t.Fatalf("turn failed: %v", turn["error"])
			}
		}
		if f["method"] == "item/completed" {
			item := f["params"].(map[string]any)["item"].(map[string]any)
			if item["type"] == "agentMessage" {
				answer += fmt.Sprint(item["text"])
			}
		}
	}
	if !strings.Contains(answer, expected) || !strings.Contains(strings.ToLower(answer), "red") || !strings.Contains(strings.ToLower(answer), "blue") {
		t.Fatalf("image was not read: %s", answer)
	}
	t.Logf("native image through codex.attach: PASS: %s", answer)
	history := call("thread/turns/list", map[string]any{"threadId": thread, "limit": 10})
	encoded, err := json.Marshal(history)
	must(t, err)
	if !bytes.Contains(encoded, []byte(base64.StdEncoding.EncodeToString(data))) {
		t.Fatal("image missing from Codex history")
	}
	t.Log("Codex reloaded history retains image pixels: PASS")
}

func TestLiveImageClaude(t *testing.T) {
	r, cwd, data, expected := liveImageRig(t)
	var spawned wire.ClaudeSpawnResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSpawn, wire.ClaudeSpawnParams{Cwd: cwd, PermissionMode: wire.Ptr("dontAsk"), AllowOutsideHome: wire.Ptr(true)}, &spawned))
	out := r.host.Chan(*spawned.Channels.Stdout)
	sendJSON(t, r, *spawned.Channels.Stdin, map[string]any{"type": "control_request", "request_id": "init", "request": map[string]any{"subtype": "initialize"}})
	_, err := out.Wait(r.ctx, func(s hubtest.State) bool {
		for _, f := range liveFrames(s.Data) {
			if f["type"] == "control_response" {
				return true
			}
		}
		return s.Err != ""
	})
	must(t, err)
	sendJSON(t, r, *spawned.Channels.Stdin, map[string]any{"type": "user", "uuid": wire.NewUUID(), "session_id": spawned.SessionID,
		"message": map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "text", "text": imageQuestion},
			map[string]any{"type": "text", "text": "Attached image saved at: " + filepath.Join(cwd, ".fabric", "attachments", "screenshot.png")},
			map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": base64.StdEncoding.EncodeToString(data)}},
		}},
	})
	state, err := out.Wait(r.ctx, func(s hubtest.State) bool {
		for _, f := range liveFrames(s.Data) {
			if f["type"] == "result" {
				return true
			}
		}
		return s.Err != ""
	})
	must(t, err)
	answer := ""
	for _, f := range liveFrames(state.Data) {
		if f["type"] == "result" {
			if f["is_error"] == true {
				t.Fatalf("Claude result: %v", f["result"])
			}
			answer = fmt.Sprint(f["result"])
		}
	}
	if !strings.Contains(answer, expected) || !strings.Contains(strings.ToLower(answer), "red") || !strings.Contains(strings.ToLower(answer), "blue") {
		t.Fatalf("image was not read: %s", answer)
	}
	t.Logf("native image through claude.spawn: PASS: %s", answer)
	var history wire.ClaudeHistoryResult
	must(t, r.host.Call(r.ctx, wire.MethodClaudeSessionsHistory, wire.ClaudeHistoryParams{SessionID: spawned.SessionID}, &history))
	encoded, err := json.Marshal(history)
	must(t, err)
	if !bytes.Contains(encoded, []byte(`"type":"image"`)) || !bytes.Contains(encoded, []byte(filepath.Join(cwd, ".fabric", "attachments", "screenshot.png"))) || bytes.Contains(encoded, []byte(base64.StdEncoding.EncodeToString(data))) {
		t.Error("Claude history must retain the image's file reference without its pixel payload")
	}
	t.Log("Claude reloaded history retains the saved image reference: PASS")
	must(t, r.host.Call(r.ctx, wire.MethodProcessKill, wire.ProcessKillParams{ID: spawned.ProcessID}, nil))
}
