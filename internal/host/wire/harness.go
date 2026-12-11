package wire

// Harnesses is every coding agent a session can run, in the order clients list them. A new
// harness is added to the Harness enum in wire/host.openrpc.json and here; the test holds the
// two together. The server takes any of them as the account's default agent.
var Harnesses = []Harness{HarnessClaude, HarnessCodex, HarnessAntigravity, HarnessGrok, HarnessOpencode, HarnessPi}

// Known says whether h is one of Harnesses.
func (h Harness) Known() bool {
	for _, x := range Harnesses {
		if x == h {
			return true
		}
	}
	return false
}
