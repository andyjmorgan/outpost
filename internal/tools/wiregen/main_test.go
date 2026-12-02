package main

import (
	"bytes"
	"go/format"
	"os"
	"path/filepath"
	"testing"
)

func TestIdent(t *testing.T) {
	for in, want := range map[string]string{
		"process.stdin.close": "ProcessStdinClose",
		"git.worktreeCreate":  "GitWorktreeCreate",
		"command":             "Command",
		"session.mcp-sign_in": "SessionMcpSignIn",
	} {
		if got := ident(in); got != want {
			t.Errorf("ident(%q) = %q, want %q", in, got, want)
		}
	}
}

func loadDoc(t *testing.T) (*object, string) {
	t.Helper()
	root, err := findRoot()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, docPath))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	return doc.(*object), root
}

// The method table needs no Node, so go test catches a stale one too.
func TestMethodsUpToDate(t *testing.T) {
	doc, root := loadDoc(t)
	if problems := validate(doc); len(problems) > 0 {
		t.Fatalf("%s is invalid: %v", docPath, problems)
	}
	src, err := methodsGo(doc)
	if err != nil {
		t.Fatal(err)
	}
	want, err := format.Source(src)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(root, goMethods))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("%s is stale: run go generate ./internal/host/wire", goMethods)
	}
}

func TestValidateCatchesProblems(t *testing.T) {
	doc, _ := loadDoc(t)
	methods := doc.vals["methods"].([]any)
	first := methods[0].(*object)
	first.set("x-direction", "sideways")
	doc.set("methods", append(methods, first))
	doc.set("x-reserved-methods", []any{str(first.vals["name"])})
	bad := &object{vals: map[string]any{}}
	bad.set("$ref", "#/components/schemas/Nope")
	doc.vals["components"].(*object).set("extra", bad)

	problems := validate(doc)
	for _, want := range []string{"duplicate method name", "x-direction must be one of", "reserved and also defined", "unresolved $ref"} {
		found := false
		for _, p := range problems {
			if bytes.Contains([]byte(p), []byte(want)) {
				found = true
			}
		}
		if !found {
			t.Errorf("no problem mentions %q in %v", want, problems)
		}
	}
}
