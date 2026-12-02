// Package sametest checks that a host type and its generated wire type write the same JSON.
package sametest

import (
	"bytes"
	"encoding/json"
	"testing"
)

// JSON fails unless wireType marshals to exactly the bytes record does: what the host sent
// before it served the generated types.
func JSON(t *testing.T, what string, record, wireType any) {
	t.Helper()
	want, err := json.Marshal(record)
	if err != nil {
		t.Fatal(err)
	}
	got, err := json.Marshal(wireType)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want, got) {
		t.Errorf("%s:\nrecord %s\nwire   %s", what, want, got)
	}
}
