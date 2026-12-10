// Command outpost-desktop is Outpost's desktop app for macOS, Windows and Linux (AGENTS.md "Desktop app").
//
// It is the web client in a native window. A loopback server (server.go) serves the client
// built into the app and passes the Outpost server's paths through, so the client runs exactly
// as it does in a browser. What the app adds: sign-in in the system browser, knowing which
// machine it runs on (self.go), and staying in the tray with its connections open when the
// window is closed.
package main

import (
	"embed"
	"errors"
	"fmt"
	"image/color"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"github.com/andyjmorgan/outpost/internal/host/config"
)

// version is stamped at build time: -ldflags "-X main.version=v0.1.N".
var version = "dev"

// controlPlane is the Outpost server the app works with. A test build can be pointed at a
// local one: -ldflags "-X main.controlPlane=http://127.0.0.1:8080". Only at build time, so
// nothing on the computer can redirect an installed app.
var controlPlane = config.DefaultControlPlane

// issuer is the identity provider the app signs in with. It is built in beside the server,
// not asked of it: the server must not be able to send the system browser, or a sign-in,
// anywhere else. A test build can name its own, the same way:
// -ldflags "-X main.issuer=https://auth.example/realms/test".
var issuer = config.DefaultIssuer

const (
	// loopbackPort is fixed: the window's storage, which holds this app's browser key and its
	// sign-in, belongs to the origin, port included. The identity provider also has to know the
	// address it may send the browser back to.
	loopbackPort = 47615
	appID        = "app.agentoutpost.desktop"
)

//go:embed all:frontend/dist
var embedded embed.FS

//go:embed icons/tray.png
var trayIcon []byte

//go:embed icons/tray-template.png
var trayTemplateIcon []byte

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

// launchKey makes the key the window proves itself to the loopback server with (server.go).
// It is new at every start. OUTPOST_DESKTOP_KEY sets it instead, for TestLiveHostBridge, which
// has to reach the running app from outside its window.
func launchKey() (string, error) {
	if k := os.Getenv("OUTPOST_DESKTOP_KEY"); len(k) >= 32 {
		// Not for the system browser and whatever else the app starts.
		_ = os.Unsetenv("OUTPOST_DESKTOP_KEY")
		return k, nil
	}
	return newKey()
}

func run() error {
	upstream, _ := url.Parse(controlPlane)
	idp, _ := url.Parse(issuer)
	web, err := fs.Sub(embedded, "frontend/dist")
	if err != nil {
		return err
	}
	key, err := launchKey()
	if err != nil {
		return err
	}
	origin := fmt.Sprintf("http://127.0.0.1:%d", loopbackPort)

	var window *application.WebviewWindow
	var sh *wailsShell
	show := func() {
		if window == nil {
			return
		}
		window.Show()
		window.UnMinimise()
		window.Focus()
		if sh != nil {
			sh.announce()
		}
	}

	app := application.New(application.Options{
		Name:        "Outpost",
		Description: "Your coding agents, on every machine",
		// A second launch brings the first one's window forward; the port and the storage can
		// only be used by one.
		SingleInstance: &application.SingleInstanceOptions{
			UniqueID:               appID,
			OnSecondInstanceLaunch: func(application.SecondInstanceData) { show() },
		},
		// The window loads the loopback server, never Wails's own asset server, and the app
		// binds nothing to call from a page. But that server also answers /wails/runtime, which
		// opens addresses and dialogs, reads the clipboard and moves windows for any page in
		// the window that asks, whatever its origin. So it answers nothing at all. This sits
		// in front of Wails's own handlers (pkg/application/application.go, v3.1.0). The
		// window, the tray and the single instance are driven from Go and don't use it.
		Assets: application.AssetOptions{
			Middleware: func(http.Handler) http.Handler { return http.NotFoundHandler() },
		},
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyRegular,
			// Closing the window leaves the app in the menu bar, connected.
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		Windows: application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		Linux:   application.LinuxOptions{DisableQuitOnLastWindowClosed: true, ProgramName: "outpost-desktop"},
	})

	sh = &wailsShell{app: app, origin: origin, show: show}
	sh.notes = newNotifier(sh.open)
	app.RegisterService(application.NewService(sh.notes))
	srv, err := newServer(origin, upstream, idp, key, web, sh, readSelf)
	if err != nil {
		return err
	}
	// Only a build made for another server than the real one takes "no sign-in" from it.
	srv.devServer = controlPlane != config.DefaultControlPlane
	sh.emit = srv.hub.publish
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", loopbackPort))
	if err != nil {
		return failToStart(app, fmt.Errorf("port %d on this computer is in use, and Outpost needs it: %w", loopbackPort, err))
	}
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("loopback server: %v", err)
		}
	}()

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:  "main",
		Title: "Outpost",
		// The first address carries the launch key, which the server keeps as a cookie.
		URL:              srv.entryURL(),
		Width:            1280,
		Height:           820,
		MinWidth:         380,
		MinHeight:        520,
		BackgroundColour: application.NewRGB(0xFA, 0xFA, 0xF9),
		// The client asks for none of these, so no page in the window gets them. Left unset,
		// Windows grants every request without asking and Linux grants camera and microphone.
		Permissions: map[application.PermissionType]application.Permission{
			application.PermissionMicrophone:    application.PermissionDeny,
			application.PermissionCamera:        application.PermissionDeny,
			application.PermissionGeolocation:   application.PermissionDeny,
			application.PermissionNotifications: application.PermissionDeny,
			application.PermissionClipboardRead: application.PermissionDeny,
		},
		Windows: application.WindowsWindow{Permissions: webView2Denied()},
	})
	sh.window = window
	// Closing hides: the app keeps its connections, so attention signals still arrive.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
		sh.announce()
	})
	// The page is told whenever its window shows, hides, or gains or loses the keyboard: only
	// the app knows that for certain (window.go).
	for _, e := range []events.WindowEventType{
		events.Common.WindowShow, events.Common.WindowHide, events.Common.WindowFocus, events.Common.WindowLostFocus,
		events.Common.WindowMinimise, events.Common.WindowUnMinimise, events.Common.WindowRestore,
	} {
		window.OnWindowEvent(e, func(*application.WindowEvent) { sh.announce() })
	}

	tray := app.SystemTray.New()
	// The same icon with a dot, for while a session is waiting (tray.go). Without one the
	// plain icon stays.
	plain, template := trayIcon, false
	if runtime.GOOS == "darwin" {
		plain, template = trayTemplateIcon, true
	}
	fill := dotColor
	if template {
		fill = color.NRGBA{A: 0xff}
	}
	dotted, err := withDot(plain, fill)
	if err != nil {
		log.Printf("the tray icon gets no dot: %v", err)
		dotted = plain
	}
	setTray := func(icon []byte) {
		if template {
			tray.SetTemplateIcon(icon)
		} else {
			tray.SetIcon(icon)
		}
	}
	setTray(plain)
	if runtime.GOOS == "linux" {
		// The name a Linux desktop shows above the tooltip; on macOS a label is text in the
		// menu bar, which the icon doesn't want.
		tray.SetLabel("Outpost")
	}
	tray.SetTooltip(trayTip(0))
	sh.attend = func(waiting int) {
		if waiting > 0 {
			setTray(dotted)
		} else {
			setTray(plain)
		}
		tray.SetTooltip(trayTip(waiting))
	}
	menu := application.NewMenu()
	menu.Add("Open Outpost").OnClick(func(*application.Context) { show() })
	// Keep checking available alongside an offered release.
	if ui, off := newUpdateUI(app, sh.notes, os.Getenv); ui != nil {
		ui.checkItem = menu.Add(checkLabel).OnClick(func(*application.Context) { ui.clicked() })
		ui.item = menu.Add("Update Outpost…").SetHidden(true).OnClick(func(*application.Context) { ui.clicked() })
		sh.notes.onUpdate = ui.clicked
		go ui.loop()
	} else {
		log.Printf("updates: %s", off)
	}
	menu.AddSeparator()
	menu.Add("Quit Outpost").OnClick(func(*application.Context) { app.Quit() })
	tray.SetMenu(menu)
	tray.OnClick(show)

	err = app.Run()
	_ = hs.Close()
	return err
}

// failToStart says why the app cannot start, in a dialog: a desktop app has no terminal to
// print to. Wails shows no dialog before the app runs, so it runs with no window and no tray
// until the dialog is closed, or for five minutes if the dialog never reports that.
func failToStart(app *application.App, cause error) error {
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		d := app.Dialog.Error().SetTitle("Outpost could not start").SetMessage(cause.Error())
		d.AddButton("OK").SetAsDefault().SetAsCancel().OnClick(app.Quit)
		d.Show()
	})
	time.AfterFunc(5*time.Minute, app.Quit)
	if err := app.Run(); err != nil {
		return errors.Join(cause, err)
	}
	return cause
}

// webView2Denied denies every kind of permission WebView2 can ask for. Naming any kind stops
// Wails granting them all (pkg/application/webview_window_windows.go), but a kind left out
// would still prompt. Wails v3.1.0 names kinds 0 to 6. The rest are WebView2's own numbers
// (COREWEBVIEW2_PERMISSION_KIND): several downloads at once, reading and writing files,
// autoplay, local fonts, MIDI system messages and window management.
func webView2Denied() map[application.CoreWebView2PermissionKind]application.CoreWebView2PermissionState {
	denied := map[application.CoreWebView2PermissionKind]application.CoreWebView2PermissionState{}
	for kind := application.CoreWebView2PermissionKindUnknownPermission; kind <= 12; kind++ {
		denied[kind] = application.CoreWebView2PermissionStateDeny
	}
	return denied
}

// wailsShell is the window and the system browser, for the loopback server.
type wailsShell struct {
	app    *application.App
	window *application.WebviewWindow
	origin string
	show   func()
	notes  *notifier
	// emit sends an event to the page (events.go).
	emit func(event)
	// attend shows on the tray icon how many sessions are waiting (tray.go).
	attend    func(waiting int)
	attending sync.Mutex
	waiting   int

	mu        sync.Mutex
	announcer *time.Timer
}

// Attention marks the tray icon while sessions are waiting on the person. The page says so
// on every change, and again when it loads, so only a change touches the icon.
func (s *wailsShell) Attention(waiting int) {
	s.attending.Lock()
	defer s.attending.Unlock()
	if s.waiting == waiting {
		return
	}
	s.waiting = waiting
	if s.attend != nil {
		s.attend(waiting)
	}
}

// Window asks the window and the system. It must not be called on the main thread: the
// window's answers come from there.
func (s *wailsShell) Window() windowState {
	in := readInput()
	if s.window == nil {
		return in.state(false, false, s.notes.allowed(false))
	}
	visible := s.window.IsVisible() && !s.window.IsMinimised()
	return in.state(visible, s.window.IsFocused(), s.notes.allowed(false))
}

// announce tells the page the window's state, shortly: off the caller's goroutine, which may
// be the main thread's, and once the change has settled (a show is followed by a focus).
func (s *wailsShell) announce() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.announcer != nil {
		s.announcer.Stop()
	}
	s.announcer = time.AfterFunc(50*time.Millisecond, func() {
		if s.window != nil && s.emit != nil {
			now := s.Window()
			s.emit(event{Window: &now})
		}
	})
}

// open brings the window forward and has the page go to a path of its own, without loading
// the page again: a notification was clicked.
func (s *wailsShell) open(path string) {
	if s.window == nil || s.emit == nil {
		return
	}
	s.show()
	s.emit(event{Open: path})
}

func (s *wailsShell) AllowNotifications() bool { return s.notes.allowed(true) }
func (s *wailsShell) Notify(n notice) error    { return s.notes.send(n) }
func (s *wailsShell) Withdraw(id string)       { s.notes.withdraw(id) }

func (s *wailsShell) Navigate(path string) {
	if s.window == nil {
		return
	}
	s.window.SetURL(s.origin + path)
	s.show()
}

func (s *wailsShell) OpenExternal(u string) error { return s.app.Browser.OpenURL(u) }

// SaveFile shows the system's save dialog over the window, suggesting name in Downloads.
func (s *wailsShell) SaveFile(name string) (string, error) {
	d := s.app.Dialog.SaveFile().SetFilename(name).CanCreateDirectories(true)
	if home, err := os.UserHomeDir(); err == nil {
		if dl := filepath.Join(home, "Downloads"); isDir(dl) {
			d = d.SetDirectory(dl)
		}
	}
	if s.window != nil {
		d = d.AttachToWindow(s.window)
	}
	return d.PromptForSingleSelection()
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}
