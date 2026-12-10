//go:build windows

package install

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/windows"
)

// removeFile deletes path. Windows refuses to delete a program that is running, and uninstall
// is that program, so the file is renamed aside and a detached process deletes it once this
// one has exited.
func removeFile(path string) error {
	err := os.Remove(path)
	if err == nil || errors.Is(err, os.ErrNotExist) {
		return nil
	}
	ext := ""
	if strings.HasSuffix(strings.ToLower(path), ".exe") {
		ext = ".exe"
	}
	f, tmpErr := os.CreateTemp(filepath.Dir(path), ".outpost-host.old-*"+ext)
	if tmpErr != nil {
		return err
	}
	aside := f.Name()
	f.Close()
	if remErr := os.Remove(aside); remErr != nil {
		return err
	}
	if renErr := os.Rename(path, aside); renErr != nil {
		return err
	}
	if startErr := deleteLater(aside); startErr != nil {
		return fmt.Errorf("moved aside to %s, still to be deleted: %w", aside, startErr)
	}
	return nil
}

// deleteLater starts a process that retries the delete for half a minute, outliving this one.
func deleteLater(path string) error {
	script := `$p = $env:OUTPOST_UNINSTALL_PATH
for ($i = 0; $i -lt 60; $i++) {
  Remove-Item -LiteralPath $p -Force -ErrorAction SilentlyContinue
  if (-not (Test-Path -LiteralPath $p)) { exit 0 }
  Start-Sleep -Milliseconds 500
}
exit 1`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.Env = append(os.Environ(), "OUTPOST_UNINSTALL_PATH="+path)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: windows.DETACHED_PROCESS}
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
