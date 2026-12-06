//go:build !windows

package fence

// remote reports whether p is on another machine. Never here: a Unix path names another
// machine only through a mount the user made, which the system does not make by being asked.
func (Fence) remote(string) bool { return false }
