package golang

import (
	"crypto/sha256"
	"encoding/binary"
	"go/types"
	"sort"
	"strings"

	"github.com/jiazhoulvke/codemap/internal/core"
	"golang.org/x/tools/go/packages"
)

func methodFingerprint(fn *types.Func) string {
	sig, ok := fn.Type().(*types.Signature)
	if !ok {
		return ""
	}
	params := make([]string, 0, sig.Params().Len())
	for i := 0; i < sig.Params().Len(); i++ {
		params = append(params, types.TypeString(sig.Params().At(i).Type(), typeQualifier))
	}
	results := make([]string, 0, sig.Results().Len())
	for i := 0; i < sig.Results().Len(); i++ {
		results = append(results, types.TypeString(sig.Results().At(i).Type(), typeQualifier))
	}
	return "(" + strings.Join(params, ",") + ")(" + strings.Join(results, ",") + ")"
}

func fingerprintSum(s string) uint32 {
	h := sha256.Sum256([]byte(s))
	return binary.LittleEndian.Uint32(h[:4])
}

func hasTypeParams(t types.Type) bool {
	if named, ok := t.(*types.Named); ok {
		return named.TypeParams() != nil && named.TypeParams().Len() > 0
	}
	return false
}

// methodsOfType returns the complete method set of a named type, including
// methods declared with a pointer receiver. For a concrete type T,
// types.NewMethodSet(T) only contains methods with receiver T; methods with
// receiver *T live in types.NewMethodSet(*T). Since the method set of *T
// already includes the value-receiver methods, merging both covers every
// method while staying deduplicated. Interfaces use their own method set.
func methodsOfType(typ types.Type) []core.Method {
	sets := []*types.MethodSet{types.NewMethodSet(typ)}
	if !types.IsInterface(typ) {
		sets = append(sets, types.NewMethodSet(types.NewPointer(typ)))
	}

	out := make([]core.Method, 0)
	seen := make(map[string]bool)
	for _, set := range sets {
		for i := 0; i < set.Len(); i++ {
			fn, ok := set.At(i).Obj().(*types.Func)
			if !ok {
				continue
			}
			fp := methodFingerprint(fn)
			key := fn.Name() + "|" + fp
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, core.Method{
				Name:        fn.Name(),
				Fingerprint: fp,
				Sum:         fingerprintSum(fn.Name() + fp),
			})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func extractMethodSets(pkg *packages.Package) []core.MethodSet {
	out := make([]core.MethodSet, 0)
	scope := pkg.Types.Scope()
	for _, name := range scope.Names() {
		obj := scope.Lookup(name)
		typeName, ok := obj.(*types.TypeName)
		if !ok {
			continue
		}
		methods := methodsOfType(typeName.Type())
		out = append(out, core.MethodSet{
			TypeSymbolID: core.PackageID(goLanguage, pkg.PkgPath, name),
			IsInterface:  types.IsInterface(typeName.Type()),
			Tricky:       hasTypeParams(typeName.Type()),
			Methods:      methods,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].TypeSymbolID < out[j].TypeSymbolID })
	return out
}
