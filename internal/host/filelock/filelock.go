// Package filelock takes an exclusive, advisory lock on an open file, shared between processes:
// flock(2) on Linux and macOS, LockFileEx on Windows. The lock is the whole file's, and goes when
// the file is unlocked or closed.
package filelock
