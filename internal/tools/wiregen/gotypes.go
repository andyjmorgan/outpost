package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// Extensions in wire/host.openrpc.json that shape the Go types only. TypeScript has no use for
// either, so its bundle drops them.
const (
	// goOrdered on a schema keeps its properties, and those of the objects defined inside it
	// (not those it references), in the document's order in the Go struct, so the JSON the struct
	// writes has its keys in that order. Without it quicktype sorts them by name.
	goOrdered = "x-go-ordered"
	// goOmitzero on an optional property tags its Go field omitzero rather than omitempty, so an
	// empty array ([]) is written and only an absent one is left out.
	goOmitzero = "x-go-omitzero"
	// omitzeroMark carries goOmitzero through quicktype, as the last line of the field's comment.
	omitzeroMark = "wiregen:omitzero"
)

// goTypesSource finishes quicktype's Go: a field marked omitzero is tagged so, a free-form
// object is kept as the bytes it arrived in (json.RawMessage), so it passes through unchanged
// and keeps its key order, and each enum constant is named after its type (enumConsts).
func goTypesSource(src []byte) ([]byte, error) {
	lines := strings.Split(string(src), "\n")
	out := make([]string, 0, len(lines))
	raw := false
	for i := 0; i < len(lines); i++ {
		line := lines[i]
		if strings.TrimSpace(line) == "// "+omitzeroMark {
			// Drop the mark, and the blank comment line quicktype puts before it.
			if n := len(out); n > 0 && strings.TrimSpace(out[n-1]) == "//" {
				out = out[:n-1]
			}
			if i+1 == len(lines) || !strings.Contains(lines[i+1], `,omitempty"`) {
				return nil, fmt.Errorf("%s is on a property that is not optional", goOmitzero)
			}
			lines[i+1] = strings.Replace(lines[i+1], `,omitempty"`, `,omitzero"`, 1)
			continue
		}
		if strings.HasPrefix(line, "\t") && strings.Contains(line, " map[string]interface{} `json:") {
			line = strings.Replace(line, " map[string]interface{} `json:", " json.RawMessage `json:", 1)
			raw = true
		}
		out = append(out, line)
	}
	s := strings.Join(out, "\n")
	if strings.Contains(s, omitzeroMark) {
		return nil, fmt.Errorf("quicktype moved a %s mark the generator could not place", goOmitzero)
	}
	if raw {
		s = strings.Replace(s, "package wire\n", "package wire\n\nimport \"encoding/json\"\n", 1)
	}
	return []byte(enumConsts(s)), nil
}

// enumConst is one of quicktype's enum constants: its name, type and value.
var enumConst = regexp.MustCompile(`(?m)^\t(\w+)(\s+)(\w+) = "([^"]*)"$`)

// enumConsts names each enum constant <Type><Value> (SessionStatusIdle, HarnessClaude).
// quicktype names one after its value alone and prefixes it only when that clashes, so adding a
// value to one enum could rename a constant of another, and a value could clash with a
// hand-written name in the package. The types stay plain strings with no decoder of their own,
// so a value the schema does not list still decodes: enums are open (docs/contract.md).
func enumConsts(src string) string {
	return enumConst.ReplaceAllStringFunc(src, func(line string) string {
		m := enumConst.FindStringSubmatch(line)
		return "\t" + m[3] + pascal(m[4]) + " " + m[3] + " = \"" + m[4] + "\""
	})
}

// pascal is a value as part of a Go name: accept-edits is AcceptEdits, file_change FileChange.
func pascal(v string) string {
	var b strings.Builder
	up := true
	for _, r := range v {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			up = true
			continue
		}
		if up {
			r = unicode.ToUpper(r)
		}
		b.WriteRune(r)
		up = false
	}
	return b.String()
}
