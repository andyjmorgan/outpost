package main

/*
#cgo LDFLAGS: -framework CoreGraphics -framework CoreFoundation
#include <CoreGraphics/CoreGraphics.h>
#include <CoreFoundation/CoreFoundation.h>

// Seconds since the last keyboard or mouse event in this login session, from any app.
static double outpostIdleSeconds(void) {
	return CGEventSourceSecondsSinceLastEventType(kCGEventSourceStateCombinedSessionState, kCGAnyInputEventType);
}

// Whether the login session says its screen is locked. The key is absent when it is not.
static int outpostScreenLocked(void) {
	CFDictionaryRef session = CGSessionCopyCurrentDictionary();
	if (session == NULL) {
		return 0;
	}
	CFTypeRef locked = CFDictionaryGetValue(session, CFSTR("CGSSessionScreenIsLocked"));
	int is = locked != NULL && CFGetTypeID(locked) == CFBooleanGetTypeID() && CFBooleanGetValue((CFBooleanRef)locked);
	CFRelease(session);
	return is;
}
*/
import "C"

import "time"

// readInput asks Quartz. No permission is needed: it gives a time, not the events.
func readInput() inputState {
	secs := float64(C.outpostIdleSeconds())
	if secs < 0 {
		return inputState{Locked: C.outpostScreenLocked() != 0}
	}
	return inputState{Idle: time.Duration(secs * float64(time.Second)), Known: true, Locked: C.outpostScreenLocked() != 0}
}
