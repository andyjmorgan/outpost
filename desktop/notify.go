package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
)

// notice is one system notification the page asks for (POST /desktop/notify): a session that
// needs the person, shown while they are at the computer and not in Outpost. The page writes
// it from what it knows over its encrypted channels, so the title never passes the relay.
type notice struct {
	// ID names the notification, so it can be taken back when the request is answered.
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
	// Path is where in the client a click goes: the session.
	Path string `json:"path"`
}

var errNoNotifications = errors.New("this app may not show notifications")

// localPath reports whether p is a path of the client itself: nothing that could send the
// window to another site.
func localPath(p string) bool {
	return strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") && !strings.ContainsAny(p, "\\\r\n") && len(p) <= 512
}

// notifier shows system notifications through Wails' notification service: the notification
// centre on macOS, toasts on Windows, org.freedesktop.Notifications on Linux.
//
// It wraps the service to keep the app starting where the service cannot: Wails stops an app
// whose service fails to start, and this one fails with no session bus on Linux, and on macOS
// outside a bundle (`go run`). There the app runs without notifications.
type notifier struct {
	svc     *notifications.NotificationService
	up      atomic.Bool
	onClick func(path string)
	// onUpdate is a click on the notification of a new release (updateui.go).
	onUpdate func()
}

func newNotifier(onClick func(path string)) *notifier {
	n := &notifier{svc: notifications.New(), onClick: onClick}
	n.svc.OnNotificationResponse(func(r notifications.NotificationResult) {
		if r.Error != nil {
			return
		}
		if _, ok := r.Response.UserInfo["update"].(string); ok {
			if n.onUpdate != nil {
				n.onUpdate()
			}
			return
		}
		// A click anywhere on it, or on a button were there one: open what it is about.
		if path, _ := r.Response.UserInfo["path"].(string); localPath(path) {
			n.onClick(path)
		}
	})
	return n
}

func (n *notifier) ServiceName() string { return "outpost-desktop/notifications" }

func (n *notifier) ServiceStartup(ctx context.Context, options application.ServiceOptions) error {
	if err := n.svc.ServiceStartup(ctx, options); err != nil {
		log.Printf("notifications are off: %v", err)
		return nil
	}
	n.up.Store(true)
	return nil
}

func (n *notifier) ServiceShutdown() error {
	if !n.up.Swap(false) {
		return nil
	}
	return n.svc.ServiceShutdown()
}

// allowed reports whether the system lets the app show notifications. With ask, it asks first
// where the system wants asking: macOS shows its prompt once, and remembers the answer.
func (n *notifier) allowed(ask bool) bool {
	if !n.up.Load() {
		return false
	}
	if ok, err := n.svc.CheckNotificationAuthorization(); err != nil || ok || !ask {
		return ok && err == nil
	}
	ok, err := n.svc.RequestNotificationAuthorization()
	return ok && err == nil
}

func (n *notifier) send(nt notice) error {
	if !n.allowed(false) {
		return errNoNotifications
	}
	return n.svc.SendNotification(notifications.NotificationOptions{
		ID: nt.ID, Title: nt.Title, Body: nt.Body, Data: map[string]any{"path": nt.Path},
	})
}

// withdraw takes a notification back from the screen and the notification centre, where the
// system can (not on Windows).
func (n *notifier) withdraw(id string) {
	if n.up.Load() {
		_ = n.svc.RemoveDeliveredNotification(id)
	}
}

// updateID names the notification of a new release; a newer one replaces it.
const updateID = "outpost-update"

// sendUpdate says a newer release is available, and the first thing that is new in it. A
// click asks whether to install it.
func (n *notifier) sendUpdate(version string, changes []string) error {
	if !n.allowed(false) {
		return errNoNotifications
	}
	return n.svc.SendNotification(notifications.NotificationOptions{
		ID: updateID, Title: "Outpost " + version + " is available",
		Body: updateBody(changes), Data: map[string]any{"update": version},
	})
}

// updateBody is the text under an update notification's title.
func updateBody(changes []string) string {
	switch len(changes) {
	case 0:
		return "Click to update."
	case 1:
		return changes[0] + "\nClick to update."
	}
	return fmt.Sprintf("%s\nAnd %d more. Click to update.", changes[0], len(changes)-1)
}
