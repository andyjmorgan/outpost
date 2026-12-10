//go:build darwin && !sparkle

package main

import (
	"log"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// Plain go run / go test builds need no downloaded framework. Packaged apps always use sparkle.
func setupUpdates(_ *application.App, _ *notifier, _ *application.Menu, _ func(string) string) {
	log.Print("updates: this build does not include Sparkle")
}
