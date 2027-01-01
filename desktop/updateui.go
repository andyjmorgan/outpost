//go:build !darwin

package main

import (
	"context"
	"fmt"
	"log"
	"runtime"
	"sync"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/andyjmorgan/outpost/internal/host/update"
)

// downloadPage is where a copy with no package of its own to update from is sent.
const downloadPage = "https://agentoutpost.app/#download-desktop"

// updateUI offers updates: separate tray items to check and install a newer release, a
// notification once a release is found, and a dialog that asks before anything is fetched.
type updateUI struct {
	app       *application.App
	u         *updater
	item      *application.MenuItem
	checkItem *application.MenuItem
	notes     *notifier
	browse    func(string) error

	mu       sync.Mutex
	notified string
	busy     bool
	checking bool
}

const checkLabel = "Check for updates…"

// dialog gives update messages the app's owner and mark. On Windows SetIcon uses the
// executable's icon resource; attaching the window also avoids an unowned dialog with a
// generic taskbar icon. Errors keep their standard error symbol.
func (ui *updateUI) dialog(kind application.DialogType) *application.MessageDialog {
	d := &application.MessageDialog{MessageDialogOptions: application.MessageDialogOptions{DialogType: kind}}
	if kind == application.InfoDialogType || kind == application.QuestionDialogType {
		d.SetIcon(appIcon)
	}
	if window, ok := ui.app.Window.GetByName("main"); ok {
		d.AttachToWindow(window)
	}
	return d
}

// Windows and Linux use the catalog updater. macOS uses Sparkle instead.
func setupUpdates(app *application.App, notes *notifier, menu *application.Menu, getenv func(string) string) {
	if ui, off := newUpdateUI(app, notes, getenv); ui != nil {
		ui.checkItem = menu.Add(checkLabel).OnClick(func(*application.Context) { ui.clicked() })
		ui.item = menu.Add("Update Outpost…").SetHidden(true).OnClick(func(*application.Context) { ui.clicked() })
		notes.onUpdate = ui.clicked
		go ui.loop()
	} else {
		log.Printf("updates: %s", off)
	}
}

// loop checks a little after the start, then about every six hours.
func (ui *updateUI) loop() {
	time.Sleep(firstCheck)
	for {
		ui.check(false)
		time.Sleep(nextCheck())
	}
}

func (ui *updateUI) setItem(label string, enabled bool) {
	application.InvokeSync(func() { ui.item.SetLabel(label).SetHidden(false).SetEnabled(enabled) })
}

// check reads the catalog. asked is a check the person asked for, who is told the outcome.
func (ui *updateUI) check(asked bool) {
	ui.mu.Lock()
	if ui.busy || ui.checking {
		ui.mu.Unlock()
		return
	}
	ui.checking = true
	ui.mu.Unlock()
	application.InvokeSync(func() {
		ui.checkItem.SetLabel("Checking for updates…").SetEnabled(false)
		ui.item.SetEnabled(false)
	})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o, err := ui.u.check(ctx)
	ui.mu.Lock()
	ui.checking = false
	first := o != nil && ui.notified != o.Version()
	ui.mu.Unlock()
	// Release the check before showing a native modal dialog: its callback can run before
	// Show returns on some platforms.
	application.InvokeSync(func() {
		ui.checkItem.SetLabel(checkLabel).SetEnabled(true)
		ui.item.SetEnabled(true)
		if err == nil {
			ui.item.SetHidden(o == nil)
			if o != nil {
				ui.item.SetLabel("Update to " + o.Version() + "…")
			}
		}
	})
	if err != nil {
		log.Printf("update check: %v", err)
		if asked {
			ui.dialog(application.ErrorDialogType).SetTitle("Outpost could not check for updates").SetMessage(err.Error()).Show()
		}
		return
	}
	if o == nil {
		if asked {
			ui.dialog(application.InfoDialogType).SetTitle("Outpost is up to date").SetMessage("You have " + ui.u.current + ", the newest release.").Show()
		}
		return
	}
	switch {
	case asked:
		ui.prompt(o)
	case first:
		// Counted only once shown: without permission yet, the next check tries again.
		if ui.notes.sendUpdate(o.Version(), o.changes()) == nil {
			ui.mu.Lock()
			ui.notified = o.Version()
			ui.mu.Unlock()
		}
	}
}

// Every click refreshes the catalog, including an old notification or an offered update.
// Otherwise a person can install an old offer and immediately have to update a second time.
func (ui *updateUI) clicked() {
	go ui.check(true)
}

// prompt asks before anything is fetched.
func (ui *updateUI) prompt(o *offer) {
	msg := fmt.Sprintf("Outpost %s is available. You have %s.", o.Version(), ui.u.current)
	if news := o.whatsNew(); news != "" {
		msg += "\n\n" + news
	}
	action := "Open the download page"
	if o.Format != "" {
		msg += "\n\n" + installNote(o.Format)
		action = map[string]string{
			"dmg": "Download and open", "installer": "Download and install",
			"appimage": "Download and restart", "deb": "Download", "rpm": "Download",
		}[o.Format]
	} else {
		msg += "\n\nThis copy of Outpost can't update itself. Get the new one from the download page."
	}
	d := ui.dialog(application.QuestionDialogType).SetTitle("Update Outpost").SetMessage(msg)
	d.AddButton(action).SetAsDefault().OnClick(func() { go ui.apply(o) })
	// The notes open in the browser and the question goes away, so it is not left on top of
	// them. The tray's update item and the notification ask it again.
	if notes := o.notesURL(); notes != "" {
		d.AddButton("Release notes").OnClick(func() {
			if err := ui.browse(notes); err != nil {
				log.Printf("opening the release notes: %v", err)
			}
		})
	}
	d.AddButton("Later").SetAsCancel()
	d.Show()
}

// apply fetches and checks the package, then installs or opens it.
func (ui *updateUI) apply(o *offer) {
	ui.mu.Lock()
	if ui.busy || ui.checking {
		ui.mu.Unlock()
		return
	}
	ui.busy = true
	ui.mu.Unlock()
	application.InvokeSync(func() { ui.checkItem.SetEnabled(false) })
	finish := sync.OnceFunc(func() {
		ui.mu.Lock()
		ui.busy = false
		ui.mu.Unlock()
		application.InvokeSync(func() { ui.checkItem.SetEnabled(true) })
	})
	defer finish()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	// A confirmation can stay open for hours. Refresh once more before fetching its package.
	checkCtx, checkCancel := context.WithTimeout(ctx, time.Minute)
	latest, err := ui.u.check(checkCtx)
	checkCancel()
	if err != nil {
		ui.dialog(application.ErrorDialogType).SetTitle("Outpost could not check for updates").SetMessage(err.Error()).Show()
		return
	}
	if latest == nil {
		application.InvokeSync(func() { ui.item.SetHidden(true) })
		ui.dialog(application.InfoDialogType).SetTitle("Outpost is up to date").SetMessage("No newer release is offered.").Show()
		return
	}
	if latest.Version() != o.Version() || latest.Format != o.Format {
		ui.setItem("Update to "+latest.Version()+"…", true)
		finish()
		ui.prompt(latest)
		return
	}
	o = latest
	if o.Format == "" {
		if err := ui.browse(downloadPage); err != nil {
			log.Printf("opening the download page: %v", err)
		}
		return
	}
	ui.setItem("Downloading "+o.Version()+"…", false)
	path, err := ui.u.download(ctx, o)
	ui.setItem("Update to "+o.Version()+"…", true)
	if err != nil {
		log.Printf("update to %s: %v", o.Version(), err)
		ui.dialog(application.ErrorDialogType).SetTitle("Outpost could not update").
			SetMessage(err.Error() + "\n\nNothing was installed.").Show()
		return
	}
	msg, quit, err := installPackage(path, o)
	if err != nil {
		log.Printf("update to %s: %v", o.Version(), err)
		ui.dialog(application.ErrorDialogType).SetTitle("Outpost could not update").SetMessage(err.Error()).Show()
		return
	}
	switch {
	case msg == "" && quit:
		ui.app.Quit()
	case msg != "":
		// Quit once the message is read: a dialog does not hold the app open on every system.
		d := ui.dialog(application.InfoDialogType).SetTitle("Update Outpost").SetMessage(msg)
		ok := d.AddButton("OK").SetAsDefault().SetAsCancel()
		if quit {
			ok.OnClick(ui.app.Quit)
		}
		d.Show()
	}
}

// newUpdateUI makes the updater for this copy, or nil when it doesn't update.
func newUpdateUI(app *application.App, notes *notifier, getenv func(string) string) (*updateUI, string) {
	if why := updatesOff(version, getenv); why != "" {
		return nil, why
	}
	return &updateUI{
		app:   app,
		notes: notes,
		u: &updater{
			catalog: catalogURL,
			current: version,
			goos:    catalogOS(runtime.GOOS),
			goarch:  runtime.GOARCH,
			format:  installFormat(),
			dir:     downloadDir(),
			keys:    update.ReleaseKeys(),
			client:  update.Client(),
		},
		browse: app.Browser.OpenURL,
	}, ""
}
