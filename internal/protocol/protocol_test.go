package protocol

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
	"testing"
)

func TestEncodeRoundTrip(t *testing.T) {
	b, err := Encode(TypeJob, "j1", Job{Action: "app.install", App: "nginx", Version: "stable"})
	if err != nil {
		t.Fatal(err)
	}
	var env Envelope
	if err := json.Unmarshal(b, &env); err != nil || env.Type != TypeJob || env.ID != "j1" {
		t.Fatalf("%s %v", b, err)
	}
	var j Job
	if err := json.Unmarshal(env.Data, &j); err != nil || j.App != "nginx" || j.Version != "stable" {
		t.Fatalf("%+v %v", j, err)
	}
	if _, err := Encode(TypeJob, "", make(chan int)); err == nil {
		t.Fatal("encoded a channel")
	}
}

// Two message types or request kinds with the same value would silently replace each
// other's handler on the agent.
func TestMessageAndRequestNamesAreUnique(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "protocol.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	n := 0
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.CONST {
			continue
		}
		for _, s := range g.Specs {
			vs := s.(*ast.ValueSpec)
			for i, name := range vs.Names {
				if !strings.HasPrefix(name.Name, "Type") && !strings.HasPrefix(name.Name, "Req") {
					continue
				}
				lit, ok := vs.Values[i].(*ast.BasicLit)
				if !ok {
					continue
				}
				v, _ := strconv.Unquote(lit.Value)
				key := name.Name[:3] + ":" + v
				if prev, dup := seen[key]; dup {
					t.Errorf("%s and %s are both %q", prev, name.Name, v)
				}
				seen[key] = name.Name
				n++
			}
		}
	}
	if n < 20 {
		t.Fatalf("found only %d names: the test no longer sees the constants", n)
	}
}
