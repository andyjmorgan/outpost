package main

/*
#cgo LDFLAGS: -ldl
#include <dlfcn.h>
#include <stdlib.h>

// The X screen saver extension gives the time since the last input on an X display. Its
// libraries are opened at run time, so the app neither needs them to build nor to start: where
// they are missing, there is no answer. The declarations are Xlib's and libXss's own.
typedef struct {
	unsigned long window;
	int state;
	int kind;
	unsigned long til_or_since;
	unsigned long idle; // milliseconds
	unsigned long eventMask;
} outpostXScreenSaverInfo;

static void *outpostDisplay;
static void *(*outpostAllocInfo)(void);
static int (*outpostQueryInfo)(void *, unsigned long, outpostXScreenSaverInfo *);
static unsigned long (*outpostRootWindow)(void *);
static int (*outpostFree)(void *);

// Opens the display once. Returns 0 when X or the extension is not there.
static int outpostXOpen(void) {
	void *x11 = dlopen("libX11.so.6", RTLD_LAZY | RTLD_GLOBAL);
	void *xss = dlopen("libXss.so.1", RTLD_LAZY | RTLD_GLOBAL);
	if (x11 == NULL || xss == NULL) {
		return 0;
	}
	void *(*openDisplay)(const char *) = (void *(*)(const char *))dlsym(x11, "XOpenDisplay");
	int (*queryExtension)(void *, int *, int *) = (int (*)(void *, int *, int *))dlsym(xss, "XScreenSaverQueryExtension");
	outpostRootWindow = (unsigned long (*)(void *))dlsym(x11, "XDefaultRootWindow");
	outpostFree = (int (*)(void *))dlsym(x11, "XFree");
	outpostAllocInfo = (void *(*)(void))dlsym(xss, "XScreenSaverAllocInfo");
	outpostQueryInfo = (int (*)(void *, unsigned long, outpostXScreenSaverInfo *))dlsym(xss, "XScreenSaverQueryInfo");
	if (openDisplay == NULL || queryExtension == NULL || outpostRootWindow == NULL || outpostFree == NULL ||
		outpostAllocInfo == NULL || outpostQueryInfo == NULL) {
		return 0;
	}
	void *display = openDisplay(NULL);
	if (display == NULL) {
		return 0;
	}
	int event, error;
	if (!queryExtension(display, &event, &error)) {
		return 0;
	}
	outpostDisplay = display;
	return 1;
}

// Milliseconds since the last input, or -1.
static long outpostXIdle(void) {
	if (outpostDisplay == NULL) {
		return -1;
	}
	outpostXScreenSaverInfo *info = (outpostXScreenSaverInfo *)outpostAllocInfo();
	if (info == NULL) {
		return -1;
	}
	long idle = -1;
	if (outpostQueryInfo(outpostDisplay, outpostRootWindow(outpostDisplay), info)) {
		idle = (long)info->idle;
	}
	outpostFree(info);
	return idle;
}
*/
import "C"

import (
	"context"
	"os"
	"sync"
	"time"

	"github.com/godbus/dbus/v5"
)

// Where the time since the last input comes from on Linux, tried in this order:
//
//   - GNOME's Mutter (org.gnome.Mutter.IdleMonitor on the session bus), on X11 and Wayland.
//   - The X screen saver extension, in an X11 session. Not under Wayland: there an X client
//     only hears of input to X windows, so the time would be wrong.
//
// Anywhere else (KDE and others on Wayland) there is no answer, and the app never takes the
// person for being at the computer. The lock comes from logind's LockedHint, which GNOME, KDE
// and most lockers set.
var linuxInput struct {
	mu      sync.Mutex
	opened  bool
	session *dbus.Conn
	system  *dbus.Conn
	x       bool
}

func readInput() inputState {
	l := &linuxInput
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.opened {
		l.opened = true
		l.session, _ = dbus.ConnectSessionBus()
		l.system, _ = dbus.ConnectSystemBus()
		if os.Getenv("WAYLAND_DISPLAY") == "" && os.Getenv("XDG_SESSION_TYPE") != "wayland" && os.Getenv("DISPLAY") != "" {
			l.x = C.outpostXOpen() != 0
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	var in inputState
	if l.system != nil {
		// "auto" is the caller's own session (systemd 243 and later).
		var v dbus.Variant
		if err := l.system.Object("org.freedesktop.login1", "/org/freedesktop/login1/session/auto").
			CallWithContext(ctx, "org.freedesktop.DBus.Properties.Get", 0, "org.freedesktop.login1.Session", "LockedHint").Store(&v); err == nil {
			in.Locked, _ = v.Value().(bool)
		}
	}
	if l.session != nil {
		var ms uint64
		if err := l.session.Object("org.gnome.Mutter.IdleMonitor", "/org/gnome/Mutter/IdleMonitor/Core").
			CallWithContext(ctx, "org.gnome.Mutter.IdleMonitor.GetIdletime", 0).Store(&ms); err == nil {
			in.Idle, in.Known = time.Duration(ms)*time.Millisecond, true
			return in
		}
	}
	if l.x {
		if ms := int64(C.outpostXIdle()); ms >= 0 {
			in.Idle, in.Known = time.Duration(ms)*time.Millisecond, true
		}
	}
	return in
}
