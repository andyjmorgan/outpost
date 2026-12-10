//go:build darwin && sparkle

package main

/*
#cgo CFLAGS: -F${SRCDIR}/.sparkle -fblocks -mmacosx-version-min=12.0
#cgo LDFLAGS: -F${SRCDIR}/.sparkle -framework Sparkle -framework Cocoa
void outpostSparkleStart(void);
void outpostSparkleCheck(void);
*/
import "C"

import (
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// Sparkle owns the schedule, update dialogs and installation on macOS. The bridge dispatches
// every call to the Cocoa main thread, including callbacks arriving from Wails goroutines.
// package.sh sets the bundle-relative rpath; unbundled tests use DYLD_FRAMEWORK_PATH instead.
func setupUpdates(app *application.App, _ *notifier, menu *application.Menu, getenv func(string) string) {
	if why := updatesOff(version, getenv); why != "" {
		log.Printf("updates: %s", why)
		return
	}
	menu.Add("Check for updates…").OnClick(func(*application.Context) { C.outpostSparkleCheck() })
	app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) {
		C.outpostSparkleStart()
	})
}
