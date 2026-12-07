//go:build !darwin && !windows && !linux

package main

import "errors"

func installFormat() string { return "" }

func installNote(string) string { return "" }

func installPackage(string, *offer) (string, bool, error) {
	return "", false, errors.New("no installer for this system")
}
