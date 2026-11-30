// Package ring is a bounded byte buffer addressed by absolute offsets: a process stream that
// keeps its last N bytes, so a reader that lost its connection can resume from where it was.
package ring

import (
	"errors"
	"fmt"
	"sync"
)

// ErrTrimmed means the offset asked for fell out of the buffer.
var ErrTrimmed = errors.New("offset no longer buffered")

// ErrPastEnd means the offset asked for has not been written yet.
var ErrPastEnd = errors.New("offset past the end of the stream")

// Ring keeps the last Cap bytes written. Offsets count every byte ever written.
type Ring struct {
	mu     sync.Mutex
	cap    int
	buf    []byte
	start  int64 // absolute offset of buf[0]
	closed bool
	notify chan struct{}
}

// New returns an empty ring keeping at most capacity bytes.
func New(capacity int) *Ring {
	return &Ring{cap: capacity, notify: make(chan struct{})}
}

// Write appends p, dropping the oldest bytes past the capacity, and wakes waiting readers.
func (r *Ring) Write(p []byte) {
	if len(p) == 0 {
		return
	}
	r.mu.Lock()
	r.buf = append(r.buf, p...)
	// Trim in steps of an eighth so appends stay amortised O(1).
	if over := len(r.buf) - r.cap; over > 0 && (over >= r.cap/8 || len(p) >= r.cap) {
		kept := make([]byte, r.cap, r.cap+r.cap/8)
		copy(kept, r.buf[over:])
		r.buf = kept
		r.start += int64(over)
	}
	r.wakeLocked()
	r.mu.Unlock()
}

// Close marks the end of the stream; readers see closed once they have read everything.
func (r *Ring) Close() {
	r.mu.Lock()
	if !r.closed {
		r.closed = true
		r.wakeLocked()
	}
	r.mu.Unlock()
}

func (r *Ring) wakeLocked() {
	close(r.notify)
	r.notify = make(chan struct{})
}

// Bounds returns the oldest offset still buffered, the end offset, and whether it is closed.
func (r *Ring) Bounds() (first, end int64, closed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	first = r.start
	if over := len(r.buf) - r.cap; over > 0 {
		first += int64(over)
	}
	return first, r.start + int64(len(r.buf)), r.closed
}

// End is the offset just past the last byte written.
func (r *Ring) End() int64 {
	_, end, _ := r.Bounds()
	return end
}

// Check reports whether a reader may start at offset.
func (r *Ring) Check(offset int64) error {
	first, end, _ := r.Bounds()
	switch {
	case offset < first:
		return fmt.Errorf("%w (oldest %d, asked %d)", ErrTrimmed, first, offset)
	case offset > end:
		return fmt.Errorf("%w (end %d, asked %d)", ErrPastEnd, end, offset)
	}
	return nil
}

// ReadAt copies up to max bytes from offset. With nothing to read yet it returns no data and a
// channel closed on the next write or close; closed is true once the stream ended and offset
// is at its end.
func (r *Ring) ReadAt(offset int64, max int) (data []byte, closed bool, wait <-chan struct{}, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	first := r.start
	if over := len(r.buf) - r.cap; over > 0 {
		first += int64(over)
	}
	end := r.start + int64(len(r.buf))
	if offset < first {
		return nil, false, nil, fmt.Errorf("%w (oldest %d, asked %d)", ErrTrimmed, first, offset)
	}
	if offset > end {
		return nil, false, nil, fmt.Errorf("%w (end %d, asked %d)", ErrPastEnd, end, offset)
	}
	if offset == end {
		return nil, r.closed, r.notify, nil
	}
	i := int(offset - r.start)
	n := min(max, len(r.buf)-i)
	out := make([]byte, n)
	copy(out, r.buf[i:i+n])
	return out, false, r.notify, nil
}
