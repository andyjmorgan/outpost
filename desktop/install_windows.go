package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// On Windows the update is the per-user installer, run as if the person had opened it: it
// closes the running copy, installs over it, and offers to open Outpost when it finishes. A
// copy that wasn't installed with it (the bare .exe) gets the download page instead.
func installFormat() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	dir := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "Outpost")
	if os.Getenv("LOCALAPPDATA") == "" || !strings.EqualFold(filepath.Dir(exe), dir) {
		return ""
	}
	return "installer"
}

func installNote(string) string {
	return "Outpost downloads and checks the installer, then runs it. The installer closes Outpost and can open it again when it finishes."
}

func installPackage(path string, _ *offer) (message string, quit bool, err error) {
	if err := exec.Command(path).Start(); err != nil {
		return "", false, fmt.Errorf("starting %s: %w", path, err)
	}
	return "", true, nil
}
