package antigravity

import (
	"fmt"
	"testing"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

func TestPairedQuestions(t *testing.T) {
	var fields []session.Question
	for i := 10; i > 0; i-- {
		id := fmt.Sprintf("q%d", i)
		fields = append(fields,
			session.Question{ID: id, Optional: true, Options: []session.QuestionOption{{Label: "Blue"}}},
			session.Question{ID: id + "_other", Optional: true, FreeText: true})
	}
	if qs := pairedQuestions(fields); len(qs) != 10 || qs[1].ID != "q2" || qs[9].ID != "q10" {
		t.Fatalf("lost question order: %+v", qs)
	}
	pair := fields[len(fields)-2:]
	if qs := pairedQuestions(pair); len(qs) != 1 || qs[0].ID != "q1" || !qs[0].FreeText {
		t.Fatalf("single question: %+v", qs)
	}
	for _, change := range []func([]session.Question){
		func(p []session.Question) { p[1].ID = "q2_other" },
		func(p []session.Question) { p[0].Options = nil },
		func(p []session.Question) { p[1].FreeText = false },
		func(p []session.Question) { p[1].Input = "integer" },
		func(p []session.Question) { p[1].Optional = false },
		func(p []session.Question) { p[0].Default = []string{"Blue"} },
	} {
		changed := []session.Question{pair[0], pair[1]}
		change(changed)
		if qs := pairedQuestions(changed); len(qs) != 0 {
			t.Errorf("should keep the form for %+v", changed)
		}
	}
}
