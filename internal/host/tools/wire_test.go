package tools

import (
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire"
	"github.com/andyjmorgan/outpost/internal/host/wire/sametest"
)

func TestToolsWriteWhatTheyDid(t *testing.T) {
	statuses := []Status{{Tool: "claude", Current: "1", Latest: "2", Available: true}, {Tool: "codex"}}
	sametest.JSON(t, "statuses", map[string]any{"tools": statuses}, wire.ToolsCheckResult{Tools: wire.Each(statuses, Status.wire)})
	sametest.JSON(t, "no statuses", map[string]any{"tools": []Status(nil)}, wire.ToolsCheckResult{Tools: wire.Each([]Status(nil), Status.wire)})
}
