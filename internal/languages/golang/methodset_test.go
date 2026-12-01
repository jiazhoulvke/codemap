package golang

import (
	"testing"

	"github.com/jiazhoulvke/codemap/internal/core"
)

func setsByID(sets []core.MethodSet) map[string]core.MethodSet {
	out := make(map[string]core.MethodSet)
	for _, s := range sets {
		out[s.TypeSymbolID] = s
	}
	return out
}

func TestMethodSetInterfaceAndImplementationFingerprints(t *testing.T) {
	pkg := loadFixturePkg(t, "example.com/fixture/p00")
	byID := setsByID(extractMethodSets(pkg))

	iface, ok := byID["go:example.com/fixture/p00#Greeter"]
	if !ok || !iface.IsInterface {
		t.Fatalf("Greeter interface missing: %+v", byID)
	}
	impl, ok := byID["go:example.com/fixture/p00#Impl"]
	if !ok || impl.IsInterface {
		t.Fatalf("Impl concrete method set missing: %+v", byID)
	}
	if len(iface.Methods) != 1 || len(impl.Methods) != 1 {
		t.Fatalf("method counts: iface=%d impl=%d", len(iface.Methods), len(impl.Methods))
	}
	if iface.Methods[0].Fingerprint != impl.Methods[0].Fingerprint {
		t.Fatalf("fingerprints differ: %q vs %q", iface.Methods[0].Fingerprint, impl.Methods[0].Fingerprint)
	}
	if iface.Methods[0].Sum != impl.Methods[0].Sum {
		t.Fatalf("sums differ: %d vs %d", iface.Methods[0].Sum, impl.Methods[0].Sum)
	}
}

func TestMethodSetIncludesPromotedMethods(t *testing.T) {
	pkg := loadFixturePkg(t, "example.com/fixture/p11")
	byID := setsByID(extractMethodSets(pkg))
	derived, ok := byID["go:example.com/fixture/p11#Derived"]
	if !ok {
		t.Fatalf("Derived method set missing: %+v", byID)
	}
	found := false
	for _, m := range derived.Methods {
		if m.Name == "Speak" {
			found = true
		}
	}
	if !found {
		t.Fatalf("promoted method Speak missing: %+v", derived.Methods)
	}
}

func TestMethodSetTrickyForGenericType(t *testing.T) {
	pkg := loadFixturePkg(t, "example.com/fixture/p10")
	byID := setsByID(extractMethodSets(pkg))
	box, ok := byID["go:example.com/fixture/p10#Box"]
	if !ok {
		t.Fatalf("Box method set missing: %+v", byID)
	}
	if !box.Tricky {
		t.Fatal("generic Box must be marked tricky")
	}
}

// Regression for M5: methods declared with a pointer receiver must be part
// of the type's method set. Without them, impls cannot find types like
// *MemStore that satisfy an interface solely via pointer receivers.
func TestMethodSetIncludesPointerReceiverMethods(t *testing.T) {
	pkg := loadFixturePkg(t, "example.com/fixture/ptrrecv")
	byID := setsByID(extractMethodSets(pkg))

	mem, ok := byID["go:example.com/fixture/ptrrecv#MemStore"]
	if !ok {
		t.Fatalf("MemStore method set missing: %+v", byID)
	}
	wantNames := []string{"Get", "Put"}
	if len(mem.Methods) != len(wantNames) {
		t.Fatalf("MemStore methods = %v, want %v", mem.Methods, wantNames)
	}
	for i, name := range wantNames {
		if mem.Methods[i].Name != name {
			t.Fatalf("MemStore method[%d] = %q, want %q", i, mem.Methods[i].Name, name)
		}
	}

	// The interface's method fingerprints must match the pointer-receiver
	// implementation exactly, otherwise impls will still reject it.
	iface := byID["go:example.com/fixture/ptrrecv#Store"]
	if !iface.IsInterface || len(iface.Methods) != 2 {
		t.Fatalf("Store interface method set wrong: %+v", iface)
	}
	for i := range wantNames {
		if iface.Methods[i].Fingerprint != mem.Methods[i].Fingerprint || iface.Methods[i].Sum != mem.Methods[i].Sum {
			t.Fatalf("method %q fingerprint mismatch: iface=%+v impl=%+v",
				wantNames[i], iface.Methods[i], mem.Methods[i])
		}
	}

	// Control: value receivers must still be present (no duplicates).
	value := byID["go:example.com/fixture/ptrrecv#ValueStore"]
	if len(value.Methods) != 2 {
		t.Fatalf("ValueStore methods = %v, want 2", value.Methods)
	}
}

// Regression for M5: merging T and *T method sets must not duplicate methods
// that have a value receiver (they appear in both sets).
func TestMethodSetMergeDeduplicatesValueReceivers(t *testing.T) {
	pkg := loadFixturePkg(t, "example.com/fixture/ptrrecv")
	byID := setsByID(extractMethodSets(pkg))
	value := byID["go:example.com/fixture/ptrrecv#ValueStore"]
	seen := make(map[string]bool)
	for _, m := range value.Methods {
		if seen[m.Name] {
			t.Fatalf("duplicate method %q in merged method set", m.Name)
		}
		seen[m.Name] = true
	}
}
