package main

import (
	"fmt"
	"os/exec"
)

// On macOS the update is the signed and notarized disk image, opened for the person to drag
// Outpost onto Applications as they did the first time. The app quits first: Finder won't
// replace an app that is running.
func installFormat() string { return "dmg" }

func installNote(string) string {
	return "Outpost downloads and checks the disk image, opens it and quits. Drag Outpost onto Applications to replace the old one, then open it again."
}

func installPackage(path string, _ *offer) (message string, quit bool, err error) {
	if err := exec.Command("open", path).Run(); err != nil {
		return "", false, fmt.Errorf("opening %s: %w", path, err)
	}
	return "The disk image is open. Drag Outpost onto Applications to replace the old one, then open it again. Outpost quits now.", true, nil
}
