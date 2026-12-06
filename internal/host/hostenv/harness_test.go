package hostenv

import (
	"runtime"
	"slices"
	"testing"
)

// On Windows an agent CLI is started with the variable that stops cmd.exe looking in the
// current directory, the session's repository, before PATH; whatever value it had is replaced,
// and the rest of the environment is kept. Elsewhere nothing is added.
func TestHarnessEnvironmentKeepsCmdOutOfTheRepository(t *testing.T) {
	base := []string{"PATH=C:\\Windows\\system32", "USERPROFILE=C:\\Users\\me", NoCurrentDirectory + "=", "BROWSER=x"}
	env := harness("windows", base)
	if got := Get(env, NoCurrentDirectory); got != "1" {
		t.Fatalf("%s = %q in %q", NoCurrentDirectory, got, env)
	}
	n := 0
	for _, kv := range env {
		if len(kv) > len(NoCurrentDirectory) && kv[:len(NoCurrentDirectory)+1] == NoCurrentDirectory+"=" {
			n++
		}
	}
	if n != 1 || len(env) != len(base) {
		t.Fatalf("the variable is set %d times in %q", n, env)
	}
	for _, kv := range []string{"PATH=C:\\Windows\\system32", "USERPROFILE=C:\\Users\\me", "BROWSER=x"} {
		if !slices.Contains(env, kv) {
			t.Fatalf("%s was lost: %q", kv, env)
		}
	}
	if got := harness("windows", nil); !slices.Equal(got, []string{NoCurrentDirectory + "=1"}) {
		t.Fatalf("from nothing: %q", got)
	}
	for _, goos := range []string{"linux", "darwin"} {
		if got := harness(goos, base); !slices.Equal(got, base) {
			t.Fatalf("%s: %q", goos, got)
		}
	}
	// What the adapters call is the one for this system.
	if got, want := Get(Harness([]string{"PATH=x"}), NoCurrentDirectory) == "1", runtime.GOOS == "windows"; got != want {
		t.Fatalf("Harness on %s sets the variable: %v", runtime.GOOS, got)
	}
}
