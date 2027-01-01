package releasenotes

import (
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	good := map[string]string{
		"## Release note\nEnter opens the typed folder.":                         "Enter opens the typed folder.",
		"Fixes the picker.\r\n\r\n## Release note\r\n\r\nEnter opens it.\r\n":    "Enter opens it.",
		"## Release notes\n- iOS: the app icon counts the Inbox.\n":              "iOS: the app icon counts the Inbox.",
		"### release note:\n<!-- one line -->\nA line.\n\n## Testing\nwent fine": "A line.",
		// The footer some tools add to a description is not part of the note.
		"## Release note\nA line.\n\n\U0001F916 Generated with [Claude Code](https://x.y)\n": "A line.",
		"## Release note\n\n\nA line.\n## Next\nmore":                                        "A line.",
	}
	for body, want := range good {
		if got, none, err := Parse(body); err != nil || none || got != want {
			t.Errorf("Parse(%q) = %q, %v, %v; want %q", body, got, none, err, want)
		}
	}
	for _, body := range []string{"## Release note\nnone", "## Release note\n\n`none`\n", "## Release note\n- None.\n\nfooter"} {
		if got, none, err := Parse(body); err != nil || !none || got != "" {
			t.Errorf("Parse(%q) = %q, %v, %v; want none", body, got, none, err)
		}
	}
	long := strings.Repeat("\u00e9", MaxLen)
	bad := map[string]string{
		"":                               "no \"## Release note\" section",
		"Release note: a line":           "no \"## Release note\" section",
		"## Release note\n":              "is empty",
		"## Release note\n<!-- hint -->": "is empty",
		"## Release note\n\n## Testing\nran the tests":          "is empty",
		"## Release note\n- \n":                                 "is empty",
		"## Release note\nOne.\nTwo.":                           "2 lines",
		"## Release note\nA.\n\n## Release note\nB.":            "more than one",
		"## Release note\n" + long + "x":                        "141 characters",
		"<!--\n## Release note\nA line.\n-->\nNothing visible.": "no \"## Release note\" section",
	}
	for body, want := range bad {
		if got, none, err := Parse(body); err == nil || none || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) = %q, %v, %v; want an error with %q", body, got, none, err, want)
		}
	}
	if _, _, err := Parse("## Release note\n" + long); err != nil {
		t.Errorf("a note of exactly %d characters: %v", MaxLen, err)
	}
}

func TestCollect(t *testing.T) {
	prs := []PR{
		{Number: 566, Title: "Web: Enter in the folder picker", Body: "## Release note\nEnter opens the typed folder."},
		{Number: 567, Title: "docs: clarify folder navigation", Body: "## Release note\nnone"},
		{Number: 568, Title: "iOS: count the Inbox on the app icon", Body: "Written before notes were asked for."},
		{Number: 566, Title: "the same pull request, from a second commit", Body: "## Release note\nAgain."},
		{Title: "Fix the tray icon (#570)"},
		{Title: "  "},
	}
	changes, untold := Collect(prs)
	want := []Change{
		{"Enter opens the typed folder.", 566},
		{"iOS: count the Inbox on the app icon", 568},
		{"Fix the tray icon", 0},
	}
	if !reflect.DeepEqual(changes, want) {
		t.Errorf("changes: %+v, want %+v", changes, want)
	}
	if len(untold) != 3 || untold[0].Number != 568 || untold[1].Title != "Fix the tray icon (#570)" {
		t.Errorf("untold: %+v", untold)
	}
	md := "## What's new\n\n- Enter opens the typed folder. (#566)\n- iOS: count the Inbox on the app icon (#568)\n- Fix the tray icon\n"
	if got := Markdown(changes); got != md {
		t.Errorf("Markdown:\n%s\nwant:\n%s", got, md)
	}
	if got := Lines(changes); !reflect.DeepEqual(got, []string{want[0].Text, want[1].Text, want[2].Text}) {
		t.Errorf("Lines: %q", got)
	}
	if Markdown(nil) != "" || len(Lines(nil)) != 0 {
		t.Error("no changes must make no section and no lines")
	}
}
