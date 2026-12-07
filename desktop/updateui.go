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

// updateUI offers updates: a tray menu item that checks, or names the newer release, a
// notification once a release is found, and a dialog that asks before anything is fetched.
type updateUI struct {
	app    *application.App
	u      *updater
	item   *application.MenuItem
	notes  *notifier
	browse func(string) error

	mu       sync.Mutex
	offered  *offer
	notified string
	busy     bool
}

const checkLabel = "Check for updates…"

// loop checks a little after the start, then about every six hours.
func (ui *updateUI) loop() {
	time.Sleep(firstCheck)
	for {
		ui.check(false)
		time.Sleep(nextCheck())
	}
}

func (ui *updateUI) setItem(label string, enabled bool) {
	application.InvokeSync(func() { ui.item.SetLabel(label).SetEnabled(enabled) })
}

// check reads the catalog. asked is a check the person asked for, who is told the outcome.
func (ui *updateUI) check(asked bool) {
	ui.mu.Lock()
	if ui.busy {
		ui.mu.Unlock()
		return
	}
	ui.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	o, err := ui.u.check(ctx)
	if err != nil {
		log.Printf("update check: %v", err)
		if asked {
			ui.app.Dialog.Error().SetTitle("Outpost could not check for updates").SetMessage(err.Error()).Show()
		}
		return
	}
	if o == nil {
		if asked {
			ui.app.Dialog.Info().SetTitle("Outpost is up to date").SetMessage("You have " + ui.u.current + ", the newest release.").Show()
		}
		return
	}
	ui.mu.Lock()
	ui.offered = o
	first := ui.notified != o.Version()
	ui.mu.Unlock()
	ui.setItem("Update to "+o.Version()+"…", true)
	switch {
	case asked:
		ui.prompt(o)
	case first:
		// Counted only once shown: without permission yet, the next check tries again.
		if ui.notes.sendUpdate(o.Version()) == nil {
			ui.mu.Lock()
			ui.notified = o.Version()
			ui.mu.Unlock()
		}
	}
}

// clicked is the tray item, or the notification: ask about the release found, or look for one.
func (ui *updateUI) clicked() {
	ui.mu.Lock()
	o, busy := ui.offered, ui.busy
	ui.mu.Unlock()
	switch {
	case busy:
	case o != nil:
		go ui.prompt(o)
	default:
		go ui.check(true)
	}
}

// prompt asks before anything is fetched.
func (ui *updateUI) prompt(o *offer) {
	msg := fmt.Sprintf("Outpost %s is available. You have %s.", o.Version(), ui.u.current)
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
	d := ui.app.Dialog.Question().SetTitle("Update Outpost").SetMessage(msg)
	d.AddButton(action).SetAsDefault().OnClick(func() { go ui.apply(o) })
	d.AddButton("Later").SetAsCancel()
	d.Show()
}

// apply fetches and checks the package, then installs or opens it.
func (ui *updateUI) apply(o *offer) {
	if o.Format == "" {
		if err := ui.browse(downloadPage); err != nil {
			log.Printf("opening the download page: %v", err)
		}
		return
	}
	ui.mu.Lock()
	if ui.busy {
		ui.mu.Unlock()
		return
	}
	ui.busy = true
	ui.mu.Unlock()
	defer func() {
		ui.mu.Lock()
		ui.busy = false
		ui.mu.Unlock()
	}()
	ui.setItem("Downloading "+o.Version()+"…", false)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	path, err := ui.u.download(ctx, o)
	ui.setItem("Update to "+o.Version()+"…", true)
	if err != nil {
		log.Printf("update to %s: %v", o.Version(), err)
		ui.app.Dialog.Error().SetTitle("Outpost could not update").
			SetMessage(err.Error() + "\n\nNothing was installed.").Show()
		return
	}
	msg, quit, err := installPackage(path, o)
	if err != nil {
		log.Printf("update to %s: %v", o.Version(), err)
		ui.app.Dialog.Error().SetTitle("Outpost could not update").SetMessage(err.Error()).Show()
		return
	}
	switch {
	case msg == "" && quit:
		ui.app.Quit()
	case msg != "":
		// Quit once the message is read: a dialog does not hold the app open on every system.
		d := ui.app.Dialog.Info().SetTitle("Update Outpost").SetMessage(msg)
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
