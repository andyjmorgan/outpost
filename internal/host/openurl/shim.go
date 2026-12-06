package openurl

import (
	"io"
	"os"
	"strings"
)

// shimName is the agent's own executable under the name BROWSER points at on Windows. A program
// that honours BROWSER runs it with the URL as its argument, and the agent, finding itself
// started under this name, acts as `open-url` (shimArgs). No script stands between them: a
// batch file hands its arguments to cmd.exe, which reads an `&` in a URL as the end of one
// command and the start of another, so a login link could run a program, and any link with
// more than one parameter lost the rest.
const shimName = "outpost-browser.exe"

// shimArgs reports whether a process whose executable is exe is the BROWSER shim, and gives the
// open-url arguments its own (args) stand for. The name is taken from the executable the
// system started, not from what the caller wrote as argv[0]. Everything after the name is a
// URL, never a flag, and a pair of quotes left around one by a caller that quoted it for a
// shell is taken off.
func shimArgs(exe string, args []string) ([]string, bool) {
	name := exe
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	if !strings.EqualFold(name, shimName) {
		return nil, false
	}
	out := []string{"--source", SourceBrowser, "--"}
	for _, a := range args {
		if len(a) >= 2 && a[0] == '"' && a[len(a)-1] == '"' {
			a = a[1 : len(a)-1]
		}
		out = append(out, a)
	}
	return out, true
}

// place makes path the same program as binary: a hard link where both are on one volume, which
// costs nothing and is what the system already trusts, else a copy. One that is already there
// is replaced unless it is this very file, so an agent that has updated itself does not leave
// last version's helper behind.
func place(binary, path string) error {
	want, err := os.Stat(binary)
	if err != nil {
		return err
	}
	if have, err := os.Stat(path); err == nil && (os.SameFile(want, have) || isCopy(want, have)) {
		return nil
	}
	tmp := path + ".tmp"
	_ = os.Remove(tmp)
	if os.Link(binary, tmp) != nil {
		err := copyFile(binary, tmp, want.Mode().Perm()|0o700)
		if err == nil {
			// Stamped as the original, which is how the next start knows it for a copy of it.
			err = os.Chtimes(tmp, want.ModTime(), want.ModTime())
		}
		if err != nil {
			_ = os.Remove(tmp)
			return err
		}
	}
	err = os.Rename(tmp, path)
	if err != nil {
		// Windows does not replace a program while it runs (a helper in the middle of a
		// call): the old one is moved aside first, which it does allow.
		old := path + ".old"
		_ = os.Remove(old)
		if os.Rename(path, old) == nil {
			if err = os.Rename(tmp, path); err == nil {
				_ = os.Remove(old)
			}
		}
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

// isCopy reports whether have is the copy place made of want: the same size, stamped with the
// same time.
func isCopy(want, have os.FileInfo) bool {
	return have.Mode().IsRegular() && have.Size() == want.Size() && have.ModTime().Equal(want.ModTime())
}

func copyFile(from, to string, mode os.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
