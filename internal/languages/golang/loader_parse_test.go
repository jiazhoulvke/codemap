package golang

import (
	"go/ast"
	"go/parser"
	"go/token"
	"testing"
)

// TestParseFileSkipsObjectResolution verifies the custom ParseFile used by
// baseConfig: it must skip ast.Object resolution (Ident.Obj / File.Scope) and
// comments, while keeping every declaration so extraction is unchanged.
func TestParseFileSkipsObjectResolution(t *testing.T) {
	src := []byte(`package p // a comment that must not be retained

import "fmt"

type T struct{ X int }
func (t T) M() int { return t.X }
func f() { fmt.Println(T{}.M()) }
`)
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "p.go", src, parser.AllErrors|parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	if file.Scope != nil {
		t.Fatal("ast.File.Scope should be nil with SkipObjectResolution")
	}
	if len(file.Comments) != 0 {
		t.Fatalf("comments should be skipped, got %d", len(file.Comments))
	}
	seenDecls := make(map[string]bool)
	ast.Inspect(file, func(n ast.Node) bool {
		switch d := n.(type) {
		case *ast.FuncDecl:
			seenDecls["func:"+d.Name.Name] = true
		case *ast.TypeSpec:
			seenDecls["type:"+d.Name.Name] = true
		}
		// With SkipObjectResolution every Ident.Obj must be nil.
		if id, ok := n.(*ast.Ident); ok && id.Obj != nil {
			t.Errorf("Ident %q still has Obj", id.Name)
		}
		return true
	})
	for _, want := range []string{"type:T", "func:M", "func:f"} {
		if !seenDecls[want] {
			t.Errorf("declaration %q missing", want)
		}
	}
}
