package hostenv

import "runtime"

// NoCurrentDirectory is the variable that tells Windows not to look in the current directory
// before PATH when a program is named without a path. cmd.exe asks through
// NeedCurrentDirectoryForExePath, which answers no when it is set, whatever its value.
const NoCurrentDirectory = "NoDefaultCurrentDirectoryInExePath"

// Harness is the environment an agent CLI (claude, codex, agy) is started in, from the
// environment children are given. On Windows it adds NoCurrentDirectory. The CLIs installed
// through npm are .cmd scripts that run `node` by its bare name, and cmd.exe would look for
// that first in the directory it was started in, which for a session is a repository: a
// node.exe or node.cmd checked into one would run as the user the moment a session opened
// there. Programs the CLI starts inherit it, so the same holds for what its tools run by name.
// Elsewhere the environment comes back as it is: a Unix shell never looks in the current
// directory unless PATH says so.
func Harness(env []string) []string { return harness(runtime.GOOS, env) }

func harness(goos string, env []string) []string {
	if goos != "windows" {
		return env
	}
	one := "1"
	return Merge(env, map[string]*string{NoCurrentDirectory: &one})
}
