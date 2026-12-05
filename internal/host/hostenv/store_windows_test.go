//go:build windows

package hostenv

import (
	"os"
	"reflect"
	"testing"
)

func TestStorePackagesNewestFirst(t *testing.T) {
	names := []string{
		"Microsoft.WindowsTerminal_1.21.3231.0_x64__8wekyb3d8bbwe",
		"OpenAI.Codex_26.1201.5006.0_x64__2p2nqsd0c76g0",
		"OpenAI.CodexPrimaryRuntime.v26-1205-35-0_26.1205.35.0_x64__3k8sg7r9htsxt", // another package
		"OpenAI.Codex_26.1130.99.0_x64__2p2nqsd0c76g0",
		"openai.codex_26.1210.7.0_arm64__2p2nqsd0c76g0",
		"NotOpenAI.Codex_99.0.0.0_x64__x",
	}
	want := []string{
		"openai.codex_26.1210.7.0_arm64__2p2nqsd0c76g0",
		"OpenAI.Codex_26.1201.5006.0_x64__2p2nqsd0c76g0",
		"OpenAI.Codex_26.1130.99.0_x64__2p2nqsd0c76g0",
	}
	if got := newestFirst(names, storeTools["codex"].pkg); !reflect.DeepEqual(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// On a machine with the Codex desktop app, its codex is found with nothing on PATH, and runs.
func TestCodexInTheStoreApp(t *testing.T) {
	none := ""
	env := Merge(os.Environ(), map[string]*string{"PATH": &none})
	path := LookPath(env, "codex")
	if path == "" {
		t.Skip("the Codex desktop app is not installed here")
	}
	t.Logf("found %s", path)
	if v := Version(env, "codex"); v == "" {
		t.Errorf("%s did not report a version", path)
	} else {
		t.Logf("version %s", v)
	}
}

func TestOnlyKnownToolsAreLookedForInStoreApps(t *testing.T) {
	if got := installed(nil, "no-such-tool"); got != "" {
		t.Errorf("found %q", got)
	}
}
