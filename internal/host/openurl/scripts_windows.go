//go:build windows

package openurl

import (
	"os"
	"path/filepath"
)

// browserScript is the name of the program BROWSER names: the agent itself under another name
// (shimName), which Windows runs directly with the URL as an argument.
const browserScript = shimName

// scripts are the shims Start writes into BinDir, by name. None on Windows: there is no
// xdg-open for programs to look up, and BROWSER's is a program, not a script (install).
func scripts(string) map[string]string { return nil }

// install puts the agent's executable in dir under the name BROWSER points at, and takes away
// the batch file earlier versions left there, so nothing can still run a URL through cmd.exe.
func install(binary, dir string) error {
	if err := place(binary, filepath.Join(dir, shimName)); err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(dir, "outpost-browser.cmd")); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// RunAsShim acts as `outpost-host open-url --source BROWSER -- URL` and answers its exit code
// when the agent's executable was started under the BROWSER shim's name (install). The command
// line after that name is a URL, which main would read as a command it does not know, so main
// asks this first.
func RunAsShim() (code int, ok bool) {
	exe, err := os.Executable()
	if err != nil {
		return 0, false
	}
	args, ok := shimArgs(exe, os.Args[1:])
	if !ok {
		return 0, false
	}
	return RunHelper(args, os.Getenv, os.Stderr), true
}

// restrict does nothing on Windows: permission bits there only mark a file read-only. The files
// live in the user's profile, whose access control list already keeps other users out.
func restrict(string, os.FileMode) error { return nil }
