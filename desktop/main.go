// Command outpost-desktop is Outpost's desktop app for macOS, Windows and Linux (docs/desktop.md).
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
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// version is stamped at build time: -ldflags "-X main.version=v0.1.N".
var version = "dev"

const (
	// controlPlane is the Outpost server the app works with.
	controlPlane = "https://dash.agentoutpost.app"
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

func run() error {
	upstream, _ := url.Parse(controlPlane)
	web, err := fs.Sub(embedded, "frontend/dist")
	if err != nil {
		return err
	}
	origin := fmt.Sprintf("http://127.0.0.1:%d", loopbackPort)

	var window *application.WebviewWindow
	show := func() {
		if window == nil {
			return
		}
		window.Show()
		window.UnMinimise()
		window.Focus()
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
		Mac: application.MacOptions{
			ActivationPolicy: application.ActivationPolicyRegular,
			// Closing the window leaves the app in the menu bar, connected.
			ApplicationShouldTerminateAfterLastWindowClosed: false,
		},
		Windows: application.WindowsOptions{DisableQuitOnLastWindowClosed: true},
		Linux:   application.LinuxOptions{DisableQuitOnLastWindowClosed: true, ProgramName: "outpost-desktop"},
	})

	sh := &wailsShell{app: app, origin: origin, show: show}
	srv, err := newServer(origin, upstream, web, sh, readSelf)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", loopbackPort))
	if err != nil {
		return fmt.Errorf("port %d on this computer is in use, and Outpost needs it: %w", loopbackPort, err)
	}
	hs := &http.Server{Handler: srv, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		if err := hs.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("loopback server: %v", err)
		}
	}()

	window = app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "Outpost",
		URL:              origin + "/",
		Width:            1280,
		Height:           820,
		MinWidth:         380,
		MinHeight:        520,
		BackgroundColour: application.NewRGB(0xFA, 0xFA, 0xF9),
	})
	sh.window = window
	// Closing hides: the app keeps its connections, so attention signals still arrive.
	window.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		window.Hide()
		e.Cancel()
	})

	tray := app.SystemTray.New()
	if runtime.GOOS == "darwin" {
		tray.SetTemplateIcon(trayTemplateIcon)
	} else {
		tray.SetIcon(trayIcon)
	}
	tray.SetTooltip("Outpost")
	menu := application.NewMenu()
	menu.Add("Open Outpost").OnClick(func(*application.Context) { show() })
	menu.AddSeparator()
	menu.Add("Quit Outpost").OnClick(func(*application.Context) { app.Quit() })
	tray.SetMenu(menu)
	tray.OnClick(show)

	err = app.Run()
	_ = hs.Close()
	return err
}

// wailsShell is the window and the system browser, for the loopback server.
type wailsShell struct {
	app    *application.App
	window *application.WebviewWindow
	origin string
	show   func()
}

func (s *wailsShell) Navigate(path string) {
	if s.window == nil {
		return
	}
	s.window.SetURL(s.origin + path)
	s.show()
}

func (s *wailsShell) OpenExternal(u string) error { return s.app.Browser.OpenURL(u) }
