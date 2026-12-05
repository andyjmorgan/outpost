//go:build windows

package update

import (
	"os"
	"path/filepath"
)

// exeSuffix ends the name of a program Windows runs.
const exeSuffix = ".exe"

// replaceBinary puts the new binary in place of the old one. Windows refuses to rename over, or
// delete, a binary that is running, but lets it be renamed: so the running one is first moved
// aside (.outpost-host.old-*.exe), then the new one takes its name. The one moved aside is
// removed when nothing runs it any more, at the latest by the next update's cleanup. If the new
// one cannot take the name, the old one is put back.
func replaceBinary(newPath, binary string) error {
	if err := os.Rename(newPath, binary); err == nil {
		return nil // nothing was running it
	}
	aside, err := tempName(filepath.Dir(binary), ".outpost-host.old-*"+exeSuffix)
	if err != nil {
		return err
	}
	if err := os.Rename(binary, aside); err != nil {
		return err
	}
	if err := os.Rename(newPath, binary); err != nil {
		_ = os.Rename(aside, binary)
		return err
	}
	_ = os.Remove(aside) // fails while it still runs
	return nil
}
