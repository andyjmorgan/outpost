package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
)

func TestAttention(t *testing.T) {
	s, sh, _ := newTest(t)
	if w := do(s, "POST", "/desktop/attention", strings.NewReader(`{"waiting":2}`), nil); w.Code != 403 {
		t.Fatalf("without the header: %d", w.Code)
	}
	if w := do(s, "GET", "/desktop/attention", nil, desktopHeader); w.Code != 405 {
		t.Fatalf("GET: %d", w.Code)
	}
	for _, ok := range []string{`{"waiting":2}`, `{"waiting":0}`} {
		if w := do(s, "POST", "/desktop/attention", strings.NewReader(ok), desktopHeader); w.Code != 204 {
			t.Fatalf("%s: %d %s", ok, w.Code, w.Body.String())
		}
	}
	for _, bad := range []string{`{`, `{}`, `{"waiting":-1}`, `{"waiting":10000}`, `{"waiting":"2"}`, `{"waiting":1.5}`} {
		if w := do(s, "POST", "/desktop/attention", strings.NewReader(bad), desktopHeader); w.Code != 400 {
			t.Fatalf("%s: %d", bad, w.Code)
		}
	}
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if len(sh.waiting) != 2 || sh.waiting[0] != 2 || sh.waiting[1] != 0 {
		t.Fatalf("%v", sh.waiting)
	}
}

func TestWithDot(t *testing.T) {
	for name, icon := range map[string][]byte{"tray": trayIcon, "template": trayTemplateIcon} {
		before, err := png.Decode(bytes.NewReader(icon))
		if err != nil {
			t.Fatal(name, err)
		}
		fill := color.NRGBA{R: 1, G: 2, B: 3, A: 0xff}
		dotted, err := withDot(icon, fill)
		if err != nil {
			t.Fatal(name, err)
		}
		after, err := png.Decode(bytes.NewReader(dotted))
		if err != nil {
			t.Fatal(name, err)
		}
		b := before.Bounds()
		if after.Bounds() != b {
			t.Fatalf("%s: %v became %v", name, b, after.Bounds())
		}
		same := func(x, y int) bool {
			return color.NRGBAModel.Convert(before.At(x, y)) == color.NRGBAModel.Convert(after.At(x, y))
		}
		// The dot sits in the top right corner; the rest of the icon is as it was.
		r := min(b.Dx(), b.Dy()) / 6
		ring := max(r/4, 1)
		if got := color.NRGBAModel.Convert(after.At(b.Max.X-r-ring, b.Min.Y+r+ring)); got != fill {
			t.Fatalf("%s: the dot's centre is %v", name, got)
		}
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				if (x < b.Min.X+b.Dx()/2 || y >= b.Min.Y+b.Dy()/2) && !same(x, y) {
					t.Fatalf("%s: (%d,%d) changed, outside the dot's corner", name, x, y)
				}
			}
		}
	}
	var tiny bytes.Buffer
	if err := png.Encode(&tiny, image.NewNRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	if _, err := withDot(tiny.Bytes(), dotColor); err == nil {
		t.Fatal("an 8 pixel icon has no room for a dot")
	}
	if _, err := withDot([]byte("not a png"), dotColor); err == nil {
		t.Fatal("not an image")
	}
}

func TestTrayTip(t *testing.T) {
	for n, want := range map[int]string{
		0: "Outpost", -1: "Outpost", 1: "Outpost: 1 session needs you", 3: "Outpost: 3 sessions need you",
	} {
		if got := trayTip(n); got != want {
			t.Errorf("%d: %q, want %q", n, got, want)
		}
	}
}
