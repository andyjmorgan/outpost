package main

import (
	"syscall"
	"time"
	"unsafe"
)

var (
	user32               = syscall.NewLazyDLL("user32.dll")
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procGetLastInputInfo = user32.NewProc("GetLastInputInfo")
	procOpenInputDesktop = user32.NewProc("OpenInputDesktop")
	procCloseDesktop     = user32.NewProc("CloseDesktop")
	procGetTickCount     = kernel32.NewProc("GetTickCount")
)

// lastInputInfo is LASTINPUTINFO.
type lastInputInfo struct {
	size uint32
	time uint32 // the tick count at the last input
}

// desktopSwitchDesktop is DESKTOP_SWITCHDESKTOP: the right a process has on the desktop that
// is taking input when that desktop is its own, and not when it is the lock screen's.
const desktopSwitchDesktop = 0x0100

// readInput asks the session for its last input (GetLastInputInfo), and takes the screen for
// locked when the desktop taking input cannot be opened: the lock screen is on one of its own.
// A UAC prompt is too, for as long as it shows.
func readInput() inputState {
	var in inputState
	if h, _, _ := procOpenInputDesktop.Call(0, 0, desktopSwitchDesktop); h == 0 {
		in.Locked = true
	} else {
		_, _, _ = procCloseDesktop.Call(h)
	}
	info := lastInputInfo{size: uint32(unsafe.Sizeof(lastInputInfo{}))}
	if ok, _, _ := procGetLastInputInfo.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		return in
	}
	now, _, _ := procGetTickCount.Call()
	// Both are 32-bit tick counts, which wrap every 49 days; the difference does not.
	in.Idle, in.Known = time.Duration(uint32(now)-info.time)*time.Millisecond, true
	return in
}
