package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// On Linux an AppImage is replaced where it is and started again. A .deb or .rpm needs root,
// so the package is opened in the system's software installer, with the command to install it
// by hand. Any other copy (built from source, say) gets the download page.
func installFormat() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return ""
	}
	if appImage(exe, os.Getenv) {
		return "appimage"
	}
	if _, err := exec.LookPath("dpkg-query"); err == nil && exec.Command("dpkg-query", "-S", exe).Run() == nil {
		return "deb"
	}
	if _, err := exec.LookPath("rpm"); err == nil && exec.Command("rpm", "-qf", exe).Run() == nil {
		return "rpm"
	}
	return ""
}

// appImage reports whether this process runs from an AppImage of its own. APPIMAGE and APPDIR
// are inherited by whatever another AppImage starts, so the running binary must be inside
// APPDIR, the AppImage's mount, before APPIMAGE is taken as the file to replace.
func appImage(exe string, getenv func(string) string) bool {
	img, dir := getenv("APPIMAGE"), getenv("APPDIR")
	if !filepath.IsAbs(img) || !filepath.IsAbs(dir) || !strings.HasSuffix(img, ".AppImage") {
		return false
	}
	rel, err := filepath.Rel(filepath.Clean(dir), exe)
	return err == nil && rel != "." && !strings.HasPrefix(rel, "..")
}

func installNote(format string) string {
	if format == "appimage" {
		return "Outpost downloads and checks the new AppImage, puts it in place of this one and starts again."
	}
	return "Outpost downloads and checks the package, then opens it in your software installer."
}

func installCommand(format, path string) string {
	if format == "rpm" {
		return "sudo dnf install " + shellQuote(path)
	}
	return "sudo apt install " + shellQuote(path)
}

// shellQuote quotes s for a POSIX shell: nothing inside single quotes is expanded.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func installPackage(path string, o *offer) (message string, quit bool, err error) {
	if o.Format != "appimage" {
		if err := exec.Command("xdg-open", path).Start(); err != nil {
			return "", false, fmt.Errorf("opening %s: %w", path, err)
		}
		return fmt.Sprintf("The package is in your software installer. If it didn't open, install it with:\n\n%s\n\nThen quit Outpost and open it again.",
			installCommand(o.Format, path)), false, nil
	}
	target := os.Getenv("APPIMAGE")
	if err := replaceFile(path, target); err != nil {
		return "", false, fmt.Errorf("putting the new AppImage in place of %s: %w (it is at %s)", target, err, path)
	}
	_ = os.Remove(path)
	// Start the new one once this one has gone: it holds the port and the single instance.
	sh := exec.Command("/bin/sh", "-c", `while kill -0 "$1" 2>/dev/null; do sleep 0.3; done; exec "$2"`,
		"sh", strconv.Itoa(os.Getpid()), target)
	sh.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := sh.Start(); err != nil {
		return "Outpost is updated. Open it again to use the new version.", true, nil
	}
	return "", true, nil
}

// replaceFile copies src beside dst and renames it over dst, so dst is never half written.
func replaceFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".outpost-update-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := io.Copy(tmp, in); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o755); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}
