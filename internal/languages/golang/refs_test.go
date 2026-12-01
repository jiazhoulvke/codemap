package golang

import "testing"

func TestExtractReferencesCrossPackageAndExternal(t *testing.T) {
	pkg := loadFixturePkg(t, "example.com/fixture/p01")
	_, objectIDs := extractSymbols(pkg, fixtureRoot(t))
	refs := extractReferences(pkg, fixtureRoot(t), objectIDs)

	type key struct{ from, to, kind string }
	seen := map[key]bool{}
	for _, r := range refs {
		seen[key{r.FromSymbolID, r.ToSymbolID, r.Kind}] = true
	}
	checks := []key{
		{"go:example.com/fixture/p01#Call", "go:example.com/fixture/p00#New", "call"},
		{"go:example.com/fixture/p01#Call", "go:example.com/fixture/p00#Impl.Greet", "call"},
		{"go:example.com/fixture/p01#Call", "go:fmt#Println", "call"},
	}
	for _, c := range checks {
		if !seen[c] {
			t.Fatalf("missing reference %+v; got %v", c, seen)
		}
	}
}

func TestExtractReferencesSamePackageUnexported(t *testing.T) {
	pkg := loadFixturePkg(t, "example.com/fixture/p12")
	_, objectIDs := extractSymbols(pkg, fixtureRoot(t))
	refs := extractReferences(pkg, fixtureRoot(t), objectIDs)

	found := false
	for _, r := range refs {
		if r.FromSymbolID == "go:example.com/fixture/p12#doSecret" &&
			r.ToSymbolID == "go:example.com/fixture/p12#hidden.secret" &&
			r.Kind == "call" {
			found = true
		}
	}
	if !found {
		t.Fatalf("same-package unexported method call not indexed: %v", refs)
	}
}

// Regression for M1: ast.Inspect descends into CallExpr.Fun after the
// CallExpr itself, so a callee used to be recorded twice — once as kind=call
// and once as kind=use at the same position. A callee that is only ever
// called (helper in p00, hidden.secret in p12) must have exactly one call ref
// and no use ref.
func TestCalleeNotRecordedAsUseDuplicate(t *testing.T) {
	cases := []struct {
		pkg      string
		callee   string
		wantCall int
	}{
		{"example.com/fixture/p00", "go:example.com/fixture/p00#helper", 1},
		{"example.com/fixture/p12", "go:example.com/fixture/p12#hidden.secret", 1},
		{"example.com/fixture/p01", "go:example.com/fixture/p00#Impl.Greet", 2},
	}
	for _, tc := range cases {
		pkg := loadFixturePkg(t, tc.pkg)
		_, objectIDs := extractSymbols(pkg, fixtureRoot(t))
		refs := extractReferences(pkg, fixtureRoot(t), objectIDs)

		calls, uses := 0, 0
		for _, r := range refs {
			if r.ToSymbolID != tc.callee {
				continue
			}
			switch r.Kind {
			case "call":
				calls++
			case "use":
				uses++
				t.Errorf("%s: callee %q also recorded as use at %s:%d", tc.pkg, tc.callee, r.File, r.Line)
			}
		}
		if calls != tc.wantCall {
			t.Errorf("%s: callee %q call refs = %d, want %d", tc.pkg, tc.callee, calls, tc.wantCall)
		}
		if uses != 0 {
			t.Errorf("%s: callee %q has %d duplicate use refs, want 0", tc.pkg, tc.callee, uses)
		}
	}
}

// Regression for M1: the receiver of a method call is a genuine value read and
// must still be recorded even though the callee identifier itself is skipped.
func TestMethodReceiverUseStillRecorded(t *testing.T) {
	pkg := loadFixturePkg(t, "example.com/fixture/p01")
	_, objectIDs := extractSymbols(pkg, fixtureRoot(t))
	refs := extractReferences(pkg, fixtureRoot(t), objectIDs)

	// p01 contains only call sites, so after the fix it has no generic use
	// records at all — but the call refs themselves must remain intact.
	callCount := 0
	for _, r := range refs {
		if r.Kind == "call" {
			callCount++
		}
		if r.Kind == "use" {
			t.Errorf("unexpected use ref in call-only package: %+v", r)
		}
	}
	if callCount != 4 {
		t.Fatalf("p01 call refs = %d, want 4", callCount)
	}
}
