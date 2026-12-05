//go:build unix

package update

import "os"

// exeSuffix ends the name of a program this system runs: nothing on Unix.
const exeSuffix = ""

// replaceBinary renames the new binary over the old one. A running binary keeps its own copy of
// the file it started from, so the rename is safe while it runs.
func replaceBinary(newPath, binary string) error { return os.Rename(newPath, binary) }
