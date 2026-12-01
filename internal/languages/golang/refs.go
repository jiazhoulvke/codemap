package golang

import (
	"go/ast"
	"go/token"
	"go/types"
	"sort"

	"github.com/jiazhoulvke/codemap/internal/core"
	"golang.org/x/tools/go/packages"
)

type refExtractor struct {
	pkg       *packages.Package
	root      string
	objectIDs map[types.Object]string
	// skipIdents holds identifiers that are the target of a call expression.
	// ast.Inspect descends into CallExpr.Fun after visiting the CallExpr, so
	// without this set the callee identifier would be recorded twice: once as
	// kind=call (from the CallExpr) and once as kind=use (from the Ident).
	skipIdents map[*ast.Ident]bool
	fnStack    []string
	file       string
	out        []core.Reference
}

func (e *refExtractor) currentFunction() string {
	if len(e.fnStack) == 0 {
		return ""
	}
	return e.fnStack[len(e.fnStack)-1]
}

func namedTypeName(t types.Type) string {
	if ptr, ok := t.(*types.Pointer); ok {
		t = ptr.Elem()
	}
	if named, ok := t.(*types.Named); ok {
		return named.Obj().Name()
	}
	return ""
}

func (e *refExtractor) externalID(obj types.Object) string {
	pkgPath := e.pkg.PkgPath
	if obj.Pkg() != nil {
		pkgPath = obj.Pkg().Path()
	}
	if fn, ok := obj.(*types.Func); ok {
		if sig, ok := fn.Type().(*types.Signature); ok && sig.Recv() != nil {
			if recvName := namedTypeName(sig.Recv().Type()); recvName != "" {
				return core.MemberID(goLanguage, pkgPath, recvName, fn.Name())
			}
		}
	}
	return core.PackageID(goLanguage, pkgPath, obj.Name())
}

func (e *refExtractor) resolveTarget(obj types.Object) (string, bool) {
	if obj == nil || obj.Pkg() == nil {
		return "", false
	}
	if id, known := e.objectIDs[obj]; known {
		return id, true
	}
	// Only record objects that are either indexed locally or belong to an
	// external package. Local variables and builtins are skipped.
	if obj.Pkg().Path() != e.pkg.PkgPath {
		return e.externalID(obj), true
	}
	return "", false
}

func (e *refExtractor) add(obj types.Object, pos token.Pos, kind, role string) {
	id, ok := e.resolveTarget(obj)
	if !ok {
		return
	}
	position := e.pkg.Fset.Position(pos)
	e.out = append(e.out, core.Reference{
		FromSymbolID: e.currentFunction(),
		ToSymbolID:   id,
		File:         e.file,
		Line:         position.Line,
		Col:          position.Column,
		Kind:         kind,
		Role:         role,
	})
}

func extractReferences(pkg *packages.Package, root string, objectIDs map[types.Object]string) []core.Reference {
	e := &refExtractor{
		pkg:        pkg,
		root:       root,
		objectIDs:  objectIDs,
		skipIdents: make(map[*ast.Ident]bool),
	}
	for _, file := range pkg.Syntax {
		if file.Pos().IsValid() {
			e.file = core.NormalizePath(root, pkg.Fset.Position(file.Pos()).Filename)
		}
		for _, decl := range file.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok {
				id := ""
				if obj := pkg.TypesInfo.Defs[fn.Name]; obj != nil {
					id = objectIDs[obj]
				}
				e.fnStack = append(e.fnStack, id)
				ast.Inspect(fn, e.visit)
				e.fnStack = e.fnStack[:len(e.fnStack)-1]
			} else {
				ast.Inspect(decl, e.visit)
			}
		}
	}
	sort.Slice(e.out, func(i, j int) bool {
		a, b := e.out[i], e.out[j]
		if a.File != b.File {
			return a.File < b.File
		}
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		if a.Col != b.Col {
			return a.Col < b.Col
		}
		return a.ToSymbolID < b.ToSymbolID
	})
	return e.out
}

func (e *refExtractor) visit(n ast.Node) bool {
	switch x := n.(type) {
	case *ast.CallExpr:
		var obj types.Object
		switch f := x.Fun.(type) {
		case *ast.Ident:
			obj = e.pkg.TypesInfo.Uses[f]
			// The callee identifier is visited again as a plain Ident; skip
			// its generic use record to avoid a duplicate reference.
			e.skipIdents[f] = true
		case *ast.SelectorExpr:
			obj = e.pkg.TypesInfo.Uses[f.Sel]
			if obj == nil {
				if sel := e.pkg.TypesInfo.Selections[f]; sel != nil {
					obj = sel.Obj()
				}
			}
			// Skip only the method/function name, not the receiver X: the
			// receiver is a genuine value read and must still be recorded.
			e.skipIdents[f.Sel] = true
		}
		e.add(obj, x.Fun.Pos(), "call", "read")

	case *ast.Ident:
		if e.skipIdents[x] {
			return true
		}
		role := "read"
		var obj types.Object
		if def := e.pkg.TypesInfo.Defs[x]; def != nil {
			obj, role = def, "definition"
		} else if use := e.pkg.TypesInfo.Uses[x]; use != nil {
			obj = use
		}
		kind := "use"
		if role == "definition" {
			kind = "definition"
		}
		e.add(obj, x.Pos(), kind, role)
	}
	return true
}
