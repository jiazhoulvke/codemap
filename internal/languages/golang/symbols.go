package golang

import (
	"go/ast"
	"go/token"
	"go/types"
	"sort"

	"github.com/jiazhoulvke/codemap/internal/core"
	"golang.org/x/tools/go/packages"
)

const goLanguage = "go"

func typeQualifier(p *types.Package) string {
	if p == nil {
		return ""
	}
	return p.Path()
}

func receiverBaseName(expr ast.Expr) string {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.StarExpr:
		return receiverBaseName(e.X)
	case *ast.IndexExpr:
		return receiverBaseName(e.X)
	case *ast.IndexListExpr:
		return receiverBaseName(e.X)
	}
	return ""
}

func extractSymbols(pkg *packages.Package, root string) ([]core.Symbol, map[types.Object]string) {
	out := make([]core.Symbol, 0)
	objectIDs := make(map[types.Object]string)
	pkgPath := pkg.PkgPath

	for _, file := range pkg.Syntax {
		filename := ""
		if file.Pos().IsValid() {
			filename = core.NormalizePath(root, pkg.Fset.Position(file.Pos()).Filename)
		}
		for _, decl := range file.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				obj := pkg.TypesInfo.Defs[d.Name]
				fn, ok := obj.(*types.Func)
				if !ok {
					continue
				}
				origin := fn
				if d.Recv == nil {
					// Go 1.19+: normalize instantiated generic functions.
					origin = fn.Origin()
				}
				name := origin.Name()
				if name == "init" || name == "_" {
					continue
				}
				kind := "function"
				id := core.PackageID(goLanguage, pkgPath, name)
				parentID := ""
				if d.Recv != nil && len(d.Recv.List) > 0 {
					typeName := receiverBaseName(d.Recv.List[0].Type)
					if typeName == "" {
						continue
					}
					kind = "method"
					id = core.MemberID(goLanguage, pkgPath, typeName, name)
					parentID = core.PackageID(goLanguage, pkgPath, typeName)
				}
				out = append(out, core.Symbol{
					ID:        id,
					Name:      name,
					Qualified: pkgPath + "." + name,
					Kind:      kind,
					Language:  goLanguage,
					File:      filename,
					Line:      pkg.Fset.Position(d.Pos()).Line,
					Col:       pkg.Fset.Position(d.Pos()).Column,
					EndLine:   pkg.Fset.Position(d.End()).Line,
					Signature: types.TypeString(origin.Type(), typeQualifier),
					ParentID:  parentID,
					Exported:  origin.Exported(),
				})
				objectIDs[obj] = id

			case *ast.GenDecl:
				for _, spec := range d.Specs {
					switch s := spec.(type) {
					case *ast.TypeSpec:
						obj := pkg.TypesInfo.Defs[s.Name]
						if obj == nil {
							continue
						}
						kind := "type"
						switch s.Type.(type) {
						case *ast.InterfaceType:
							kind = "interface"
						case *ast.StructType:
							kind = "struct"
						}
						id := core.PackageID(goLanguage, pkgPath, s.Name.Name)
						out = append(out, core.Symbol{
							ID:        id,
							Name:      s.Name.Name,
							Qualified: pkgPath + "." + s.Name.Name,
							Kind:      kind,
							Language:  goLanguage,
							File:      filename,
							Line:      pkg.Fset.Position(s.Pos()).Line,
							Col:       pkg.Fset.Position(s.Pos()).Column,
							EndLine:   pkg.Fset.Position(s.End()).Line,
							Signature: types.TypeString(obj.Type(), typeQualifier),
							ParentID:  pkgPath,
							Exported:  obj.Exported(),
						})
						objectIDs[obj] = id
						if st, ok := s.Type.(*ast.StructType); ok {
							for _, field := range st.Fields.List {
								for _, name := range field.Names {
									fobj := pkg.TypesInfo.Defs[name]
									if fobj == nil || name.Name == "_" {
										continue
									}
									fid := core.MemberID(goLanguage, pkgPath, s.Name.Name, name.Name)
									out = append(out, core.Symbol{
										ID:        fid,
										Name:      name.Name,
										Qualified: pkgPath + "." + s.Name.Name + "." + name.Name,
										Kind:      "field",
										Language:  goLanguage,
										File:      filename,
										Line:      pkg.Fset.Position(name.Pos()).Line,
										Col:       pkg.Fset.Position(name.Pos()).Column,
										EndLine:   pkg.Fset.Position(name.End()).Line,
										Signature: types.TypeString(fobj.Type(), typeQualifier),
										ParentID:  id,
										Exported:  fobj.Exported(),
									})
									objectIDs[fobj] = fid
								}
							}
						}

					case *ast.ValueSpec:
						kind := "variable"
						if d.Tok == token.CONST {
							kind = "constant"
						}
						for _, name := range s.Names {
							obj := pkg.TypesInfo.Defs[name]
							if obj == nil || name.Name == "_" {
								continue
							}
							id := core.PackageID(goLanguage, pkgPath, name.Name)
							out = append(out, core.Symbol{
								ID:        id,
								Name:      name.Name,
								Qualified: pkgPath + "." + name.Name,
								Kind:      kind,
								Language:  goLanguage,
								File:      filename,
								Line:      pkg.Fset.Position(name.Pos()).Line,
								Col:       pkg.Fset.Position(name.Pos()).Column,
								EndLine:   pkg.Fset.Position(name.End()).Line,
								Signature: types.TypeString(obj.Type(), typeQualifier),
								ParentID:  pkgPath,
								Exported:  obj.Exported(),
							})
							objectIDs[obj] = id
						}
					}
				}
			}
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, objectIDs
}
