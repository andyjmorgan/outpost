package peer

import (
	"testing"
	"time"
)

func TestBrowserKeyShedAfterIdle(t *testing.T) {
	s := &Store{}
	now := time.Now()
	if _, err := s.Add("used", []byte{1}, "phone", AllScopes); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Add("forgotten", []byte{2}, "old laptop", AllScopes); err != nil {
		t.Fatal(err)
	}
	// The phone connects every few weeks; the laptop never again.
	later := now.Add(BrowserIdle - time.Hour)
	if s.Use("used", later) == nil {
		t.Fatal("a key in use was dropped")
	}
	gone := s.Expire(now.Add(BrowserIdle + time.Hour))
	if len(gone) != 1 || gone[0] != "forgotten" {
		t.Fatalf("shed %v, want only the forgotten key", gone)
	}
	if s.Lookup("used") == nil {
		t.Fatal("the key in use went too")
	}
	if got := s.Expire(later.Add(BrowserIdle + time.Hour)); len(got) != 1 || got[0] != "used" {
		t.Fatalf("after its own idle limit: %v", got)
	}
}
