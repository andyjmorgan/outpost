package main

import "time"

// windowState is what the app knows about its window and about the person at the computer.
// The page reads it from GET /desktop/window and is told when the window's part of it changes
// (events.go), and works out its presence from it (web/src/outpost/presence.ts): the page
// is in use only while its window is showing and focused, whatever the web view itself reports
// for a window hidden to the tray.
type windowState struct {
	// Visible: the window is on screen, not hidden to the tray and not minimised.
	Visible bool `json:"visible"`
	// Focused: it is also the window with the keyboard.
	Focused bool `json:"focused"`
	// IdleSeconds is how long ago the keyboard or mouse was last used, in any app. Absent where
	// the system has no way to say (idle_*.go). It is read on this computer and stays on it.
	IdleSeconds *int `json:"idleSeconds,omitempty"`
	// Locked: the screen is locked.
	Locked bool `json:"locked"`
	// Notifications: the app may show system notifications.
	Notifications bool `json:"notifications"`
}

// inputState is the person's last input and the lock, as the system reports them.
type inputState struct {
	// Idle is how long since the last keyboard or mouse input in any app; Known is false where
	// the system has no way to say.
	Idle   time.Duration
	Known  bool
	Locked bool
}

// state joins what the window says with what the system says of the person.
func (in inputState) state(visible, focused, notifications bool) windowState {
	st := windowState{Visible: visible, Focused: visible && focused, Locked: in.Locked, Notifications: notifications}
	if in.Known {
		secs := int(in.Idle / time.Second)
		st.IdleSeconds = &secs
	}
	return st
}
