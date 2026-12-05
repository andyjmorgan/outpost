package e2e

import (
	"runtime"
	"testing"
)

// needsUnixCLIs skips a test that drives the stand-in harness CLIs: they are shell scripts,
// which Windows cannot run as claude or codex.
func needsUnixCLIs(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in harness CLIs are shell scripts, which need a Unix system")
	}
}
