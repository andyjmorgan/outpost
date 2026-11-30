package claude

import (
	"slices"
	"strings"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
)

func TestArgv(t *testing.T) {
	const skip, partial = "--dangerously-skip-permissions", "--include-partial-messages"
	cases := []struct {
		name          string
		p             wire.ClaudeSpawnParams
		skip, partial bool
		mode          string
	}{
		{name: "plain", p: wire.ClaudeSpawnParams{}},
		{name: "default mode", p: wire.ClaudeSpawnParams{PermissionMode: wire.Ptr("default")}, mode: "default"},
		{name: "bypass infers the flag", p: wire.ClaudeSpawnParams{PermissionMode: wire.Ptr("bypassPermissions")}, skip: true, mode: "bypassPermissions"},
		{name: "bypass with the flag off", p: wire.ClaudeSpawnParams{PermissionMode: wire.Ptr("bypassPermissions"), DangerouslySkipPermissions: wire.Ptr(false)}, mode: "bypassPermissions"},
		{name: "flag on with another mode", p: wire.ClaudeSpawnParams{PermissionMode: wire.Ptr("default"), DangerouslySkipPermissions: wire.Ptr(true)}, skip: true, mode: "default"},
		{name: "flag on, no mode", p: wire.ClaudeSpawnParams{DangerouslySkipPermissions: wire.Ptr(true)}, skip: true},
		{name: "partial messages", p: wire.ClaudeSpawnParams{IncludePartialMessages: wire.Ptr(true)}, partial: true},
		{name: "partial messages off", p: wire.ClaudeSpawnParams{IncludePartialMessages: wire.Ptr(false)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			argv := Argv("claude", &c.p, "s1")
			if got := slices.Contains(argv, skip); got != c.skip || SkipPermissions(&c.p) != c.skip {
				t.Errorf("skip flag %v (SkipPermissions %v), want %v: %v", got, SkipPermissions(&c.p), c.skip, argv)
			}
			if got := slices.Contains(argv, partial); got != c.partial {
				t.Errorf("partial flag %v, want %v: %v", got, c.partial, argv)
			}
			joined := strings.Join(argv, " ")
			if c.mode != "" && !strings.Contains(joined, "--permission-mode "+c.mode) {
				t.Errorf("permission mode missing: %v", argv)
			}
			if c.mode == "" && strings.Contains(joined, "--permission-mode") {
				t.Errorf("unexpected permission mode: %v", argv)
			}
			if !strings.HasPrefix(joined, "claude -p --input-format stream-json --output-format stream-json --verbose --permission-prompt-tool stdio --setting-sources project --session-id s1") {
				t.Errorf("base argv: %v", argv)
			}
		})
	}
}
