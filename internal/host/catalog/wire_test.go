package catalog

import (
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/wire/sametest"
)

func TestCatalogWritesWhatItDid(t *testing.T) {
	for _, r := range []ModelsResult{
		{Models: []Model{
			{ID: "opus", Label: "Opus", Description: "d", Efforts: []string{"low", "high"}, Default: true, Resolved: "claude-opus-5-5"},
			{ID: "m", Label: "M", Efforts: []string{}},
		}, FetchedAt: "2026-12-02T10:00:00Z"},
		{Models: []Model{}},
		{},
	} {
		sametest.JSON(t, "models", r, r.wire())
	}
	for _, r := range []UsageResult{
		{Limits: []Limit{{ID: "five_hour", Label: "Session", UsedPercent: 42.5, ResetsAt: "2026-12-02T10:00:00.5Z", WindowSeconds: 18000}, {ID: "x", Label: "X"}},
			AccountKey: "seat", Plan: "max", Reason: ReasonFailed, FetchedAt: "2026-12-02T10:00:00Z"},
		{Limits: []Limit{}},
		{},
	} {
		sametest.JSON(t, "usage", r, r.wire())
	}
}
