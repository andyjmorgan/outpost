package wire

import (
	"encoding/json"
	"testing"
	"time"
)

func TestTimeWritesWhatEncodingJSONDoes(t *testing.T) {
	for _, at := range []time.Time{
		{},
		time.Date(2026, 12, 2, 10, 11, 12, 0, time.UTC),
		time.Date(2026, 12, 2, 10, 11, 12, 120000000, time.UTC),
		time.Date(2026, 12, 2, 10, 11, 12, 1, time.FixedZone("", -(5*3600+1800))),
		time.Now(),
	} {
		want, _ := json.Marshal(at)
		got, _ := json.Marshal(Time(at))
		if string(got) != string(want) {
			t.Errorf("Time(%v) = %s, encoding/json writes %s", at, got, want)
		}
	}
}

func TestOptAndEach(t *testing.T) {
	if Opt("") != nil || Opt(0) != nil || Opt(false) != nil || *Opt("x") != "x" {
		t.Fatal("Opt")
	}
	if Each([]int(nil), func(i int) int { return i }) != nil {
		t.Fatal("Each made nil empty")
	}
	if out := Each([]int{}, func(i int) int { return i }); out == nil || len(out) != 0 {
		t.Fatal("Each made empty nil")
	}
}
