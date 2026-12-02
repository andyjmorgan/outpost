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
