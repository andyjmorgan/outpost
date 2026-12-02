package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

var directions = []string{"agent", "both", "plane"}

// validate checks the OpenRPC skeleton, unique method names, every method's params and result,
// every $ref resolving, notifications without a result, x-direction set, and reserved names not
// colliding with methods.
func validate(doc *object) []string {
	var problems []string
	if v, _ := doc.get("openrpc"); !strings.HasPrefix(str(v), "1.") {
		problems = append(problems, "openrpc must be a 1.x version")
	}
	if info, ok := asObject(doc, "info"); !ok || str(info.vals["title"]) == "" || str(info.vals["version"]) == "" {
		problems = append(problems, "info.title and info.version are required")
	}
	methods, ok := doc.vals["methods"].([]any)
	if !ok || len(methods) == 0 {
		return append(problems, "methods must be a non-empty list")
	}
	components, _ := asObject(doc, "components")
	if schemas, ok := asObject(components, "schemas"); !ok || len(schemas.keys) == 0 {
		problems = append(problems, "components.schemas is empty")
	}
	walkRefs(doc, "#", func(where, ref string) {
		if _, err := resolve(doc, ref); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", where, err))
		}
	})
	seen := map[string]bool{}
	for _, mv := range methods {
		m, ok := mv.(*object)
		name := ""
		if ok {
			name = str(m.vals["name"])
		}
		if name == "" {
			problems = append(problems, "a method has no name")
			continue
		}
		if seen[name] {
			problems = append(problems, name+": duplicate method name")
		}
		seen[name] = true
		if !slices.Contains(directions, str(m.vals["x-direction"])) {
			problems = append(problems, fmt.Sprintf("%s: x-direction must be one of %v", name, directions))
		}
		if params, ok := m.vals["params"].([]any); !ok {
			problems = append(problems, name+": params must be a list")
		} else {
			for _, pv := range params {
				p, ok := pv.(*object)
				if !ok || str(p.vals["name"]) == "" {
					problems = append(problems, name+": every param needs a name and a schema")
				} else if _, ok := p.vals["schema"].(*object); !ok {
					problems = append(problems, name+": every param needs a name and a schema")
				}
			}
		}
		_, hasResult := m.vals["result"]
		if notification(m) {
			if hasResult {
				problems = append(problems, name+": a notification has no result")
			}
		} else if result, ok := m.vals["result"].(*object); !ok {
			problems = append(problems, name+": a request needs result.schema")
		} else if _, ok := result.vals["schema"].(*object); !ok {
			problems = append(problems, name+": a request needs result.schema")
		}
	}
	for _, rv := range reserved(doc) {
		if seen[rv] {
			problems = append(problems, rv+": reserved and also defined")
		}
	}
	return problems
}

// emit builds the JSON Schema bundles quicktype reads, one for Go and one for TypeScript, and
// the names of their object schemas, one --src each. Scalars referenced by name (ChannelId,
// Offset) inline as integers.
func emit(doc *object) (goBundle, tsBundle []byte, names []string, err error) {
	components, _ := asObject(doc, "components")
	schemas, _ := asObject(components, "schemas")
	for _, name := range schemas.keys {
		if s, ok := schemas.vals[name].(*object); ok && str(s.vals["type"]) == "object" {
			names = append(names, name)
		}
	}
	bundle := func(forGo bool) ([]byte, error) {
		b := &object{vals: map[string]any{}}
		b.set("$schema", "http://json-schema.org/draft-07/schema#")
		b.set("definitions", rewrite(schemas, forGo, false))
		out, err := json.MarshalIndent(b, "", " ")
		return append(out, '\n'), err
	}
	if goBundle, err = bundle(true); err != nil {
		return nil, nil, nil, err
	}
	if tsBundle, err = bundle(false); err != nil {
		return nil, nil, nil, err
	}
	return goBundle, tsBundle, names, nil
}

// rewrite points $refs at the bundle's definitions, drops what quicktype mishandles, and turns
// the Go extensions (gotypes.go) into what quicktype understands when forGo, or drops them.
// ordered is set inside a schema marked x-go-ordered.
func rewrite(node any, forGo, ordered bool) any {
	switch n := node.(type) {
	case *object:
		if ref, ok := n.vals["$ref"].(string); ok {
			// Draft 7 ignores a $ref's siblings; quicktype would merge their descriptions.
			out := &object{vals: map[string]any{}}
			out.set("$ref", strings.Replace(ref, "#/components/schemas/", "#/definitions/", 1))
			return out
		}
		if b, _ := n.vals[goOrdered].(bool); b {
			ordered = true
		}
		out := &object{vals: map[string]any{}}
		for _, k := range n.keys {
			v := n.vals[k]
			if _, isStr := v.(string); isStr && (k == "contentEncoding" || k == "format") {
				// quicktype turns date-time strings into time types and ignores encodings; the
				// wire keeps plain strings.
				continue
			}
			if k == goOrdered || k == goOmitzero {
				continue
			}
			out.set(k, rewrite(v, forGo, ordered))
			if props, ok := v.(*object); ok && k == "properties" && forGo && ordered {
				order := make([]any, len(props.keys))
				for i, name := range props.keys {
					order[i] = name
				}
				out.set("quicktypePropertyOrder", order)
			}
		}
		if b, _ := n.vals[goOmitzero].(bool); b && forGo {
			out.set("description", strings.TrimPrefix(str(n.vals["description"])+"\n"+omitzeroMark, "\n"))
		}
		return out
	case []any:
		out := make([]any, len(n))
		for i, v := range n {
			out[i] = rewrite(v, forGo, ordered)
		}
		return out
	}
	return node
}

func resolve(doc *object, ref string) (any, error) {
	if !strings.HasPrefix(ref, "#/") {
		return nil, fmt.Errorf("external $ref not allowed: %s", ref)
	}
	var node any = doc
	for _, part := range strings.Split(ref[2:], "/") {
		o, ok := node.(*object)
		if !ok {
			return nil, fmt.Errorf("unresolved $ref: %s", ref)
		}
		if node, ok = o.vals[part]; !ok {
			return nil, fmt.Errorf("unresolved $ref: %s", ref)
		}
	}
	return node, nil
}

func walkRefs(node any, path string, fn func(where, ref string)) {
	switch n := node.(type) {
	case *object:
		for _, k := range n.keys {
			if ref, ok := n.vals[k].(string); ok && k == "$ref" {
				fn(path, ref)
			} else {
				walkRefs(n.vals[k], path+"/"+k, fn)
			}
		}
	case []any:
		for i, v := range n {
			walkRefs(v, fmt.Sprintf("%s/%d", path, i), fn)
		}
	}
}

func asObject(o *object, key string) (*object, bool) {
	if o == nil {
		return nil, false
	}
	v, ok := o.vals[key].(*object)
	return v, ok
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func notification(m *object) bool {
	b, _ := m.vals["x-notification"].(bool)
	return b
}

func reserved(doc *object) []string {
	list, _ := doc.vals["x-reserved-methods"].([]any)
	var out []string
	for _, v := range list {
		out = append(out, str(v))
	}
	return out
}
