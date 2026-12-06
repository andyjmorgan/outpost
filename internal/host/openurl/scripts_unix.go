//go:build unix

package openurl

import (
	"fmt"
	"os"
	"strings"
)

// browserScript is the name of the script BROWSER names.
const browserScript = "outpost-browser"

// scripts are the shims Start writes into BinDir, by name: BROWSER's, and an xdg-open first on
// PATH.
func scripts(binary string) map[string]string {
	out := map[string]string{}
	for name, source := range map[string]string{browserScript: SourceBrowser, "xdg-open": SourceXdgOpen} {
		out[name] = fmt.Sprintf("#!/bin/sh\n# Written by outpost-host: sends the URL to the room instead of opening a browser.\nexec %s open-url --source %s \"$@\"\n",
			shellQuote(binary), source)
	}
	return out
}

// install has nothing more to put in dir: the scripts are all of it.
func install(string, string) error { return nil }

func shellQuote(v string) string { return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'" }

// restrict sets path's permission bits.
func restrict(path string, mode os.FileMode) error { return os.Chmod(path, mode) }

// RunAsShim is for Windows, where BROWSER is the agent under another name: here it is a script.
func RunAsShim() (code int, ok bool) { return 0, false }
