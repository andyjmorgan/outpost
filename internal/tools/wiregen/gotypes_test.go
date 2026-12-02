package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestGoExtensionsReachOnlyTheGoBundle(t *testing.T) {
	doc, err := decode([]byte(`{"components": {"schemas": {
		"Outer": {"type": "object", "x-go-ordered": true, "properties": {
			"zed": {"type": "string"},
			"inner": {"type": "object", "properties": {"b": {"type": "string"}, "a": {"type": "string"}}},
			"ref": {"$ref": "#/components/schemas/Other"},
			"list": {"type": "array", "items": {"type": "string"}, "x-go-omitzero": true, "description": "Some."}
		}},
		"Other": {"type": "object", "properties": {"y": {"type": "string"}, "x": {"type": "string"}}}
	}}}`))
	if err != nil {
		t.Fatal(err)
	}
	goBundle, tsBundle, names, err := emit(doc.(*object))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(names, ",") != "Outer,Other" {
		t.Fatalf("names: %v", names)
	}
	var g, ts struct {
		Definitions map[string]struct {
			Order      []string `json:"quicktypePropertyOrder"`
			Properties map[string]struct {
				Order       []string `json:"quicktypePropertyOrder"`
				Description string
				Omitzero    any `json:"x-go-omitzero"`
			}
			Ordered any `json:"x-go-ordered"`
		}
	}
	if err := json.Unmarshal(goBundle, &g); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(tsBundle, &ts); err != nil {
		t.Fatal(err)
	}
	outer := g.Definitions["Outer"]
	if strings.Join(outer.Order, ",") != "zed,inner,ref,list" || strings.Join(outer.Properties["inner"].Order, ",") != "b,a" {
		t.Fatalf("Go order: %v, inner %v", outer.Order, outer.Properties["inner"].Order)
	}
	if g.Definitions["Other"].Order != nil {
		t.Fatal("an ordered schema ordered the one it references")
	}
	if outer.Ordered != nil || outer.Properties["list"].Omitzero != nil || outer.Properties["list"].Description != "Some.\n"+omitzeroMark {
		t.Fatalf("Go bundle extensions: %+v", outer)
	}
	tsOuter := ts.Definitions["Outer"]
	if tsOuter.Order != nil || tsOuter.Ordered != nil || tsOuter.Properties["list"].Omitzero != nil || tsOuter.Properties["list"].Description != "Some." {
		t.Fatalf("TypeScript bundle: %+v", tsOuter)
	}
}

func TestGoTypesSource(t *testing.T) {
	in := "package wire\n\ntype A struct {\n\t// Some.\n\t//\n\t// " + omitzeroMark + "\n\tList []string `json:\"list,omitempty\"`\n" +
		"\tBody map[string]interface{} `json:\"body\"`\n}\n\ntype EmptyResult map[string]interface{}\n"
	out, err := goTypesSource([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	want := "package wire\n\nimport \"encoding/json\"\n\ntype A struct {\n\t// Some.\n\tList []string `json:\"list,omitzero\"`\n" +
		"\tBody json.RawMessage `json:\"body\"`\n}\n\ntype EmptyResult map[string]interface{}\n"
	if string(out) != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
	if _, err := goTypesSource([]byte("package wire\n\ntype A struct {\n\t// " + omitzeroMark + "\n\tList []string `json:\"list\"`\n}\n")); err == nil {
		t.Fatal("omitzero on a required field was accepted")
	}
}
