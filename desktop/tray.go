package main

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
)

// The tray icon carries a dot while a session is waiting on the person, so they can tell
// without opening the window. The page says how many are waiting (POST /desktop/attention).

// maxWaiting bounds what the page may say; past any real number of sessions.
const maxWaiting = 9999

// dotColor is the dot on a coloured icon. A template icon (macOS) is a mask, so its dot is
// drawn solid and takes the menu bar's colour.
var dotColor = color.NRGBA{R: 0xf5, G: 0x9e, B: 0x0b, A: 0xff}

// withDot returns the PNG icon with a filled dot in its top right corner, in fill.
func withDot(icon []byte, fill color.NRGBA) ([]byte, error) {
	src, err := png.Decode(bytes.NewReader(icon))
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	out := image.NewNRGBA(b)
	draw.Draw(out, b, src, b.Min, draw.Src)
	// A third of the shorter side across, with a clear ring around it to stand off the icon.
	r := min(b.Dx(), b.Dy()) / 6
	if r < 2 {
		return nil, fmt.Errorf("icon too small for a dot: %dx%d", b.Dx(), b.Dy())
	}
	ring := max(r/4, 1)
	cx, cy := b.Max.X-r-ring, b.Min.Y+r+ring
	for y := cy - r - ring; y <= cy+r+ring; y++ {
		for x := cx - r - ring; x <= cx+r+ring; x++ {
			if !image.Pt(x, y).In(b) {
				continue
			}
			switch d := (x-cx)*(x-cx) + (y-cy)*(y-cy); {
			case d <= r*r:
				out.SetNRGBA(x, y, fill)
			case d <= (r+ring)*(r+ring):
				out.SetNRGBA(x, y, color.NRGBA{})
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, out); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// trayTip is the tray icon's tooltip.
func trayTip(waiting int) string {
	switch {
	case waiting <= 0:
		return "Outpost"
	case waiting == 1:
		return "Outpost: 1 session needs you"
	}
	return fmt.Sprintf("Outpost: %d sessions need you", waiting)
}
