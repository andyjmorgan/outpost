package ring

import (
	"bytes"
	"errors"
	"testing"
)

func TestRingKeepsTheTailByAbsoluteOffset(t *testing.T) {
	r := New(16)
	var all []byte
	for i := range 10 {
		chunk := bytes.Repeat([]byte{byte('a' + i)}, 5)
		r.Write(chunk)
		all = append(all, chunk...)
	}
	first, end, closed := r.Bounds()
	if end != 50 || closed {
		t.Fatalf("end %d closed %v", end, closed)
	}
	if end-first != 16 {
		t.Fatalf("kept %d bytes, want 16", end-first)
	}
	data, _, _, err := r.ReadAt(first, 100)
	if err != nil || !bytes.Equal(data, all[first:]) {
		t.Fatalf("tail: %q %v", data, err)
	}
	if _, _, _, err := r.ReadAt(first-1, 1); !errors.Is(err, ErrTrimmed) {
		t.Fatalf("before the tail: %v", err)
	}
	if _, _, _, err := r.ReadAt(end+1, 1); !errors.Is(err, ErrPastEnd) {
		t.Fatalf("past the end: %v", err)
	}
	data, closed, wait, err := r.ReadAt(end, 10)
	if err != nil || len(data) != 0 || closed || wait == nil {
		t.Fatalf("at the end: %q %v %v", data, closed, err)
	}
	r.Close()
	select {
	case <-wait:
	default:
		t.Fatal("close did not wake the reader")
	}
	if _, closed, _, _ := r.ReadAt(end, 10); !closed {
		t.Fatal("closed not reported at the end")
	}
}

func TestRingLargeWrite(t *testing.T) {
	r := New(8)
	r.Write([]byte("0123456789abcdef"))
	first, end, _ := r.Bounds()
	data, _, _, _ := r.ReadAt(first, 100)
	if end != 16 || string(data) != "89abcdef" {
		t.Fatalf("first %d end %d data %q", first, end, data)
	}
}
