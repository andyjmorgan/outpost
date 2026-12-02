package main

import (
	"fmt"
	"strconv"
	"strings"
)

// tsIndexSignature is the line quicktype gives an object whose schema leaves additionalProperties
// open. Both sides ignore unknown fields, so the TypeScript types leave it out: with it, a
// misspelt field reads as unknown instead of failing to compile.
const tsIndexSignature = "    [property: string]: unknown;\n"

// tsTypes finishes quicktype's TypeScript: it drops the open index signatures and appends
// HostMethods, the params and result of every method by name, so a client's calls are checked.
// The output stays types only: nothing in it exists at run time.
func tsTypes(doc *object, quicktype []byte) ([]byte, error) {
	src := strings.ReplaceAll(string(quicktype), tsIndexSignature, "")
	emitted := map[string]bool{}
	for _, line := range strings.Split(src, "\n") {
		for _, prefix := range []string{"export interface ", "export type "} {
			if rest, ok := strings.CutPrefix(line, prefix); ok {
				if f := strings.FieldsFunc(rest, func(r rune) bool { return r == ' ' || r == '<' || r == '=' }); len(f) > 0 {
					emitted[f[0]] = true
				}
			}
		}
	}
	components, _ := asObject(doc, "components")
	schemas, _ := asObject(components, "schemas")
	var extra []string
	// typeName is the TypeScript type of a method's $ref. quicktype emits no type for an object
	// schema without properties (EmptyResult); it is declared here as the empty object it is.
	typeName := func(schema any) (string, error) {
		s, ok := schema.(*object)
		if !ok {
			return "", fmt.Errorf("schema is not an object")
		}
		ref := str(s.vals["$ref"])
		n, ok := strings.CutPrefix(ref, "#/components/schemas/")
		if !ok {
			return "", fmt.Errorf("schema %q is not a $ref to a component schema", ref)
		}
		if emitted[n] {
			return n, nil
		}
		def, _ := asObject(schemas, n)
		if props, _ := asObject(def, "properties"); def == nil || str(def.vals["type"]) != "object" || (props != nil && len(props.keys) > 0) {
			return "", fmt.Errorf("quicktype emitted no type for %s", n)
		}
		emitted[n] = true
		extra = append(extra, fmt.Sprintf("/**\n * %s\n */\nexport type %s = Record<string, never>;\n", str(def.vals["description"]), n))
		return n, nil
	}

	var b strings.Builder
	w := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	w("/**")
	w(" * Every method by name. params is undefined for a method without any and may be left out")
	w(" * when not required; result is void for a notification.")
	w(" */")
	w("export interface HostMethods {")
	methods, _ := doc.vals["methods"].([]any)
	for _, mv := range methods {
		m := mv.(*object)
		method := str(m.vals["name"])
		params := "undefined"
		if list, _ := m.vals["params"].([]any); len(list) > 0 {
			if len(list) > 1 {
				return nil, fmt.Errorf("%s: more than one params entry", method)
			}
			p, ok := list[0].(*object)
			if !ok {
				return nil, fmt.Errorf("%s: params entry is not an object", method)
			}
			n, err := typeName(p.vals["schema"])
			if err != nil {
				return nil, fmt.Errorf("%s params: %w", method, err)
			}
			params = n
			if required, _ := p.vals["required"].(bool); !required {
				params += " | undefined"
			}
		}
		result := "void"
		if r, ok := asObject(m, "result"); ok {
			s, _ := asObject(r, "schema")
			alts := []any{s}
			if s != nil {
				if anyOf, ok := s.vals["anyOf"].([]any); ok {
					alts = anyOf
				}
			}
			var names []string
			for _, a := range alts {
				n, err := typeName(a)
				if err != nil {
					return nil, fmt.Errorf("%s result: %w", method, err)
				}
				names = append(names, n)
			}
			result = strings.Join(names, " | ")
		}
		w("    %s: { params: %s; result: %s };", strconv.Quote(method), params, result)
	}
	w("}")
	out := strings.TrimRight(src, "\n") + "\n"
	for _, e := range extra {
		out += "\n" + e
	}
	return []byte(out + "\n" + b.String()), nil
}
