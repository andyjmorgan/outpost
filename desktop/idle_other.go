//go:build !darwin && !windows && !linux

package main

// readInput: no way to tell on this system.
func readInput() inputState { return inputState{} }
