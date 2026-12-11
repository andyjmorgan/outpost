package wire

import (
	"encoding/json"
	"os"
	"slices"
	"testing"
)

// Harnesses lists exactly the Harness enum of the contract, so a harness added there is added
// here too.
func TestHarnessesAreTheContractsEnum(t *testing.T) {
	raw, err := os.ReadFile("../../../wire/host.openrpc.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Enum []Harness `json:"enum"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	want := doc.Components.Schemas["Harness"].Enum
	if len(want) == 0 {
		t.Fatal("no Harness enum in the contract")
	}
	got := slices.Clone(Harnesses)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("Harnesses = %v, the contract lists %v", Harnesses, want)
	}
	if !HarnessGrok.Known() || !HarnessPi.Known() || Harness("unknown-cli").Known() || Harness("").Known() {
		t.Fatal("Known")
	}
}
