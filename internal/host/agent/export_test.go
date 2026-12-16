package agent

import (
	"testing"
	"time"
)

// SetProbeEvery changes how often a missing agent CLI is looked for, for one test.
func SetProbeEvery(t *testing.T, d time.Duration) {
	old := probeEvery
	probeEvery = d
	t.Cleanup(func() { probeEvery = old })
}

// SetRefreshEvery changes how often that look captures the login environment again, for one test.
func SetRefreshEvery(t *testing.T, d time.Duration) {
	old := refreshEvery
	refreshEvery = d
	t.Cleanup(func() { refreshEvery = old })
}
