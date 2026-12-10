// Package mcpform maps native MCP forms to Outpost questions and back.
package mcpform

import (
	"cmp"
	"encoding/json"
	"math/big"
	"sort"
	"strconv"
	"strings"

	"github.com/andyjmorgan/outpost/internal/host/session"
)

// Form is an MCP form elicitation put as the contract's questions: one question per field, and
// what is needed to turn the answers back into the object the tool server asked for.
type Form struct {
	Questions []session.Question
	fields    map[string]field
}

// Options are what a form can be answered with: sent, refused, or put aside. How each is said
// to the agent is the harness's own.
func Options() []session.Option {
	return []session.Option{{Decision: "accept", Label: "Submit"}, {Decision: "decline", Label: "Decline"}, {Decision: "cancel", Label: "Cancel"}}
}

// option is one choice of an enum given as {const, title}.
type option struct {
	Const string `json:"const"`
	Title string `json:"title"`
}

type field struct {
	kind   string            // string | number | integer | boolean | choice | multi
	values map[string]string // for a choice: the label shown -> the value sent
}

// Parse reads a flat MCP form schema: an object whose properties are strings, numbers,
// booleans, single-choice enums and multi-choice arrays of enums. Anything else (a nested
// object, a type it does not know) is not a form this client can draw, and false says so.
func Parse(raw json.RawMessage) (*Form, bool) {
	var schema struct {
		Type       string                     `json:"type"`
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if json.Unmarshal(raw, &schema) != nil || (schema.Type != "" && schema.Type != "object") || schema.Properties == nil {
		return nil, false
	}
	type prop struct {
		Type        string          `json:"type"`
		Title       string          `json:"title"`
		Description string          `json:"description"`
		Default     json.RawMessage `json:"default"`
		Enum        []string        `json:"enum"`
		EnumNames   []string        `json:"enumNames"`
		OneOf       []option        `json:"oneOf"`
		AnyOf       []option        `json:"anyOf"`
		Items       *struct {
			Type  string   `json:"type"`
			Enum  []string `json:"enum"`
			AnyOf []option `json:"anyOf"`
			OneOf []option `json:"oneOf"`
		} `json:"items"`
	}
	required := map[string]bool{}
	for _, name := range schema.Required {
		required[name] = true
	}
	// Properties are a JSON object, so their order is not kept: the required ones come first,
	// then by name, so the same form always reads the same way.
	names := make([]string, 0, len(schema.Properties))
	for name := range schema.Properties {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if required[names[i]] != required[names[j]] {
			return required[names[i]]
		}
		return names[i] < names[j]
	})
	fm := &Form{fields: map[string]field{}, Questions: []session.Question{}}
	choices := func(enum, names []string, opts []option) map[string]string {
		values := map[string]string{}
		for i, v := range enum {
			label := v
			if i < len(names) && names[i] != "" {
				label = names[i]
			}
			values[label] = v
		}
		for _, o := range opts {
			values[cmp.Or(o.Title, o.Const)] = o.Const
		}
		return values
	}
	for _, name := range names {
		var pr prop
		if json.Unmarshal(schema.Properties[name], &pr) != nil {
			return nil, false
		}
		q := session.Question{ID: name, Text: cmp.Or(pr.Description, pr.Title, name), Optional: !required[name]}
		if pr.Description != "" && pr.Title != "" {
			q.Header = pr.Title
		}
		f := field{kind: pr.Type}
		var order []string
		switch {
		case pr.Type == "string" && (len(pr.Enum) > 0 || len(pr.OneOf) > 0 || len(pr.AnyOf) > 0):
			f.kind, f.values = "choice", choices(pr.Enum, pr.EnumNames, append(pr.OneOf, pr.AnyOf...))
			order = labels(pr.Enum, pr.EnumNames, append(pr.OneOf, pr.AnyOf...))
		case pr.Type == "array" && pr.Items != nil && (len(pr.Items.Enum) > 0 || len(pr.Items.AnyOf) > 0 || len(pr.Items.OneOf) > 0):
			opts := append(pr.Items.AnyOf, pr.Items.OneOf...)
			f.kind, f.values, q.Multi = "multi", choices(pr.Items.Enum, nil, opts), true
			order = labels(pr.Items.Enum, nil, opts)
		case pr.Type == "boolean":
			f.values = map[string]string{"Yes": "true", "No": "false"}
			order = []string{"Yes", "No"}
		case pr.Type == "string", pr.Type == "number", pr.Type == "integer":
			q.FreeText = true
			if pr.Type != "string" {
				q.Input = pr.Type
			}
		default:
			return nil, false
		}
		q.Default = f.defaults(pr.Default)
		for _, label := range order {
			q.Options = append(q.Options, session.QuestionOption{Label: label})
		}
		fm.fields[name] = f
		fm.Questions = append(fm.Questions, q)
	}
	return fm, true
}

// defaults is a field's schema default put as the answer that would send it: option labels for
// a choice, Yes or No for a boolean, the text for anything typed. One that does not fit the
// field is left out.
func (f field) defaults(raw json.RawMessage) []string {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	label := func(value string) (string, bool) {
		for l, v := range f.values {
			if v == value {
				return l, true
			}
		}
		return "", false
	}
	switch f.kind {
	case "string":
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return []string{s}
		}
	case "number":
		var n json.Number
		if json.Unmarshal(raw, &n) == nil {
			return []string{n.String()}
		}
	case "integer":
		// Written as it is read back: 2.0 or 2e0 is 2.
		// One that is not exactly a 64-bit whole number is left out.
		var n json.Number
		if json.Unmarshal(raw, &n) == nil {
			if r, ok := new(big.Rat).SetString(n.String()); ok && r.IsInt() && r.Num().IsInt64() {
				return []string{r.Num().String()}
			}
		}
	case "boolean":
		var b bool
		if json.Unmarshal(raw, &b) == nil {
			return []string{map[bool]string{true: "Yes", false: "No"}[b]}
		}
	case "choice":
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if l, ok := label(s); ok {
				return []string{l}
			}
		}
	case "multi":
		var list []string
		if json.Unmarshal(raw, &list) == nil {
			out := []string{} // a default of none chosen is still a default
			for _, s := range list {
				if l, ok := label(s); ok {
					out = append(out, l)
				}
			}
			return out
		}
	}
	return nil
}

// labels lists a choice's labels in the order the schema gives them.
func labels(enum, names []string, opts []option) []string {
	var out []string
	for i, v := range enum {
		if i < len(names) && names[i] != "" {
			v = names[i]
		}
		out = append(out, v)
	}
	for _, o := range opts {
		out = append(out, cmp.Or(o.Title, o.Const))
	}
	return out
}

// Content is the object sent back for the answers given. A field left unanswered, or given
// something its type cannot hold, is left out, and the tool server says what is missing.
func (fm *Form) Content(answers map[string][]string) map[string]any {
	out := map[string]any{}
	choose := func(f field, given string) (string, bool) {
		if v, ok := f.values[given]; ok {
			return v, true
		}
		for _, v := range f.values {
			if v == given {
				return v, true // the value itself, not its label
			}
		}
		return "", false
	}
	for name, f := range fm.fields {
		given, ok := answers[name]
		if !ok {
			continue
		}
		if len(given) == 0 {
			if f.kind == "multi" {
				out[name] = []string{} // none chosen, said so
			}
			continue
		}
		first := strings.TrimSpace(given[0])
		switch f.kind {
		case "string":
			out[name] = given[0]
		case "number":
			if n, err := strconv.ParseFloat(first, 64); err == nil {
				out[name] = n
			}
		case "integer":
			if n, err := strconv.ParseInt(first, 10, 64); err == nil {
				out[name] = n
			}
		case "boolean":
			if v, ok := choose(f, first); ok {
				out[name] = v == "true"
			}
		case "choice":
			if v, ok := choose(f, first); ok {
				out[name] = v
			}
		case "multi":
			picked := []string{}
			for _, g := range given {
				if v, ok := choose(f, g); ok {
					picked = append(picked, v)
				}
			}
			out[name] = picked
		}
	}
	return out
}
