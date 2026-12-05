//go:build windows

package openurl

import "os"

// browserScript is the name of the script BROWSER names: a batch file, which Windows runs by its
// extension.
const browserScript = "outpost-browser.cmd"

// scripts are the shims Start writes into BinDir, by name. Windows has no xdg-open for programs
// to look up, so only BROWSER's.
func scripts(binary string) map[string]string {
	return map[string]string{
		browserScript: "@echo off\r\nrem Written by outpost-host: sends the URL to the room instead of opening a browser.\r\n" +
			`"` + binary + `" open-url --source ` + SourceBrowser + " %*\r\n",
	}
}

// restrict does nothing on Windows: permission bits there only mark a file read-only. The files
// live in the user's profile, whose access control list already keeps other users out.
func restrict(string, os.FileMode) error { return nil }
