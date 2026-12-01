package metrics

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/andyjmorgan/outpost/internal/host/wire"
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

// sample is a light sample at cpu% in use, mem% used and rx bytes received so far.
func sample(at string, cpu, mem float64, rx int64) wire.HostMetrics {
	return wire.HostMetrics{At: at, CPU: wire.HostMetricsCPU{Idle: 100 - cpu},
		Memory: wire.HostMetricsMemory{Total: 1000, Used: int64(mem * 10)}, Load: []float64{1, 1, 1},
		Net: []wire.HostMetricsNet{{Iface: "eth0", RxBytes: rx}}}
}

func ats(s *Service) (out []string) {
	for _, m := range s.History() {
		out = append(out, m.At)
	}
	return out
}

func TestKeepOnlyChanges(t *testing.T) {
	t0 := time.Now()
	step := 3 * time.Second
	// rx grows 100 KiB/s throughout; only cpu and memory move.
	feed := func(s *Service, i int, at string, cpu, mem float64) {
		s.keep(sample(at, cpu, mem, int64(i)*3*100*1024), t0.Add(time.Duration(i)*step))
	}
	var s Service
	feed(&s, 0, "a", 10, 50)   // first: kept
	feed(&s, 1, "b", 10, 50)   // first rate: kept
	feed(&s, 2, "c", 11.5, 51) // within 2 points: held
	feed(&s, 3, "d", 11, 50)   // still flat: replaces c
	feed(&s, 4, "e", 13, 50)   // cpu +3: kept
	feed(&s, 5, "f", 13, 53)   // memory +3: kept
	if got := ats(&s); strings.Join(got, "") != "abdef" {
		t.Fatalf("kept %v, want a b d e f", got)
	}
	// The rate rises 10%: kept. 3% more: held.
	s.keep(sample("g", 13, 53, 5*3*100*1024+3*110*1024), t0.Add(6*step))
	s.keep(sample("h", 13, 53, 5*3*100*1024+3*110*1024+3*113*1024), t0.Add(7*step))
	if got := ats(&s); strings.Join(got, "") != "abdefgh" {
		t.Fatalf("kept %v, want a b d e f g h", got)
	}
}

func TestKeepCutsFlatRunsAndWindow(t *testing.T) {
	t0 := time.Now()
	var s Service
	// Flat for 90 s: 0, 3 (the first rate), a held point that stops at 60, then one held to 87.
	for i := 0; i <= 29; i++ {
		s.keep(sample(strconv.Itoa(i*3), 10, 50, 0), t0.Add(time.Duration(i)*3*time.Second))
	}
	if got := strings.Join(ats(&s), ","); got != "0,3,60,87" {
		t.Fatalf("flat run kept %s, want 0,3,60,87", got)
	}
	// Six minutes on, everything but the newest is past the window.
	s.keep(sample("late", 90, 50, 0), t0.Add(87*time.Second+HistoryWindow+time.Second))
	if got := strings.Join(ats(&s), ","); got != "late" {
		t.Fatalf("after the window: %s", got)
	}
}

func TestKeepSeesABurstBesideABusyBridge(t *testing.T) {
	t0 := time.Now()
	var s Service
	// docker0 moves 100 MiB/s throughout; eth0 goes from 100 KiB/s to 1 MiB/s at the fourth sample.
	var eth, br int64
	for i, rate := range []int64{100 << 10, 100 << 10, 100 << 10, 1 << 20} {
		eth += 3 * rate
		br += 3 * (100 << 20)
		m := sample(strconv.Itoa(i), 10, 50, 0)
		m.Net = []wire.HostMetricsNet{{Iface: "docker0", RxBytes: br}, {Iface: "eth0", RxBytes: eth}}
		s.keep(m, t0.Add(time.Duration(i)*3*time.Second))
	}
	if got := strings.Join(ats(&s), ","); got != "0,1,2,3" {
		t.Fatalf("kept %s, want the burst at 3 kept apart from the held 2", got)
	}
}
