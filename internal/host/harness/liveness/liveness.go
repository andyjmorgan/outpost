// Package liveness tells whether a harness's conversation is open in another process, for
// importing only closed ones (session.Importer). It only reads: it never takes a lock or opens
// the file for writing, so it cannot get in the way of the process that owns the conversation.
package liveness

import "errors"

// ErrUnsupported: this system gives no way to tell, so the caller must not assume closed.
var ErrUnsupported = errors.New("cannot tell whether another process has it open on this system")

// Locked reports whether any process holds a lock (flock or fcntl) on the file at path. A
// missing file is not locked.
func Locked(path string) (bool, error) { return locked(path) }

// Open reports whether any process other than this one has the file at path open. A missing
// file is not open.
func Open(path string) (bool, error) { return open(path) }
