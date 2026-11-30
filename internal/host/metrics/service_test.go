package metrics

import (
	"context"
	"testing"
	"time"
)

// The machine remembers samples taken while nobody was watching, without the costly parts.
func TestKeepRemembersLightSamples(t *testing.T) {
	old := Warmup
	Warmup = time.Millisecond
	defer func() { Warmup = old }()
	s := &Service{}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Keep(ctx); close(done) }()
	deadline := time.Now().Add(5 * time.Second)
	for len(s.History()) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	h := s.History()
	if len(h) == 0 {
		t.Fatal("nothing was remembered")
	}
	if h[0].At == "" || h[0].Memory.Total == 0 {
		t.Fatalf("the sample is empty: %+v", h[0])
	}
	if len(h[0].Top) != 0 || len(h[0].Disks) != 0 {
		t.Fatalf("a remembered sample carries processes or disks: %d, %d", len(h[0].Top), len(h[0].Disks))
	}
}
