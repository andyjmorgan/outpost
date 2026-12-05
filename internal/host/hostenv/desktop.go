package hostenv

import (
	"path/filepath"
	"runtime"
	"slices"
)

// What the Outpost desktop app (desktop/) is called where its window keeps its storage: the
// macOS bundle identifier (desktop/build/darwin/Info.plist, appID in desktop/main.go), the
// program name it gives GTK on Linux (LinuxOptions.ProgramName), and its executable on Windows
// (desktop/build/windows/installer.nsi).
const (
	desktopBundleID = "app.agentoutpost.desktop"
	desktopProgram  = "outpost-desktop"
	desktopExe      = "outpost-desktop.exe"
)

// DesktopDataDirs are the directories (and, on macOS, the cookie files) in which the Outpost
// desktop app's window keeps its storage, for the user whose home directory is home. That
// storage is a browser profile: it holds the app's browser key, which the user's machines trust,
// and its sign-in's refresh token. So the fence refuses them to every client, as it refuses the
// agent's own state: a key that may only read files must not be able to read its way to the
// owner's.
//
// Each env is an environment to read the per-user directories from (the agent's own and the
// login environment); the defaults under home are always included, so a variable set in only
// one of them does not uncover the other place. Nothing here has to exist: the app may be
// installed later, or never.
//
//   - Linux: WebKitGTK keeps a default session's data in <user data dir>/<program name> and its
//     caches in <user cache dir>/<program name>.
//   - Windows: Wails gives WebView2 %APPDATA%\<executable name> as its user data folder
//     (wails/v3 internal/webview2/pkg/edge/chromium.go); WebView2 makes EBWebView inside it.
//   - macOS: Wails uses WKWebView's default data store, which for an app that is not sandboxed
//     is kept under ~/Library by bundle identifier.
func DesktopDataDirs(home string, envs ...[]string) []string {
	return desktopDataDirs(runtime.GOOS, home, envs...)
}

func desktopDataDirs(goos, home string, envs ...[]string) []string {
	var dirs []string
	add := func(base string, elem ...string) {
		if !filepath.IsAbs(base) {
			return // a variable that is unset, or no absolute path: nowhere
		}
		if p := filepath.Join(append([]string{base}, elem...)...); !slices.Contains(dirs, p) {
			dirs = append(dirs, p)
		}
	}
	switch goos {
	case "windows":
		if home != "" {
			add(filepath.Join(home, "AppData", "Roaming"), desktopExe)
		}
		for _, env := range envs {
			add(Get(env, "APPDATA"), desktopExe)
		}
	case "darwin":
		if home == "" {
			break
		}
		library := filepath.Join(home, "Library")
		for _, name := range []string{desktopBundleID, desktopProgram} { // the app, and the bare binary run outside its bundle
			add(library, "WebKit", name)
			add(library, "Caches", name)
			add(library, "HTTPStorages", name)
			add(library, "HTTPStorages", name+".binarycookies")
			add(library, "Cookies", name+".binarycookies")
		}
		// Where all of the above would move if the app were ever sandboxed.
		add(library, "Containers", desktopBundleID)
	default:
		if home != "" {
			add(filepath.Join(home, ".local", "share"), desktopProgram)
			add(filepath.Join(home, ".cache"), desktopProgram)
		}
		for _, env := range envs {
			add(Get(env, "XDG_DATA_HOME"), desktopProgram)
			add(Get(env, "XDG_CACHE_HOME"), desktopProgram)
		}
	}
	return dirs
}
