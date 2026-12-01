package core

import "testing"

func TestPackageIDAndParse(t *testing.T) {
	tests := []struct {
		lang, pkg, name string
		want            string
	}{
		{"go", "example.com/p", "Foo", "go:example.com/p#Foo"},
		{"go", "example.com/p", "helper", "go:example.com/p#helper"},
		{"go", "example.com/p", "V", "go:example.com/p#V"},
	}
	for _, tt := range tests {
		got := PackageID(tt.lang, tt.pkg, tt.name)
		if got != tt.want {
			t.Fatalf("PackageID = %q, want %q", got, tt.want)
		}
		lang, pkg, name, ok := ParseID(got)
		if !ok || lang != tt.lang || pkg != tt.pkg || name != tt.name {
			t.Fatalf("ParseID(%q) = %q,%q,%q,%v", got, lang, pkg, name, ok)
		}
		if !ValidateID(got) {
			t.Fatalf("ValidateID(%q) = false", got)
		}
	}
}

func TestMemberID(t *testing.T) {
	tests := []struct {
		lang, pkg, typ, member, want string
	}{
		{"go", "example.com/p", "Foo", "Bar", "go:example.com/p#Foo.Bar"},
		{"go", "example.com/p", "Foo", "Field", "go:example.com/p#Foo.Field"},
		{"go", "example.com/p", "foo", "method", "go:example.com/p#foo.method"},
	}
	for _, tt := range tests {
		got := MemberID(tt.lang, tt.pkg, tt.typ, tt.member)
		if got != tt.want {
			t.Fatalf("MemberID = %q, want %q", got, tt.want)
		}
		_, _, namePart, ok := ParseID(got)
		if !ok {
			t.Fatalf("ParseID(%q) failed", got)
		}
		typ, member, ok := MemberName(namePart)
		if !ok || typ != tt.typ || member != tt.member {
			t.Fatalf("MemberName(%q) = %q,%q,%v", namePart, typ, member, ok)
		}
	}
}

func TestValidateIDRejectsMalformed(t *testing.T) {
	for _, id := range []string{"", "gopkg#Name", "go:pkg", "go:pkg#", ":pkg#Name", "go:#Name"} {
		if ValidateID(id) {
			t.Fatalf("ValidateID(%q) = true, want false", id)
		}
	}
}

func TestTypeAndMemberDoNotCollide(t *testing.T) {
	// A type ID and a member ID of the same type must be distinguishable.
	typeID := PackageID("go", "example.com/p", "Foo")
	memberID := MemberID("go", "example.com/p", "Foo", "Bar")
	if typeID == memberID {
		t.Fatal("type and member IDs collide")
	}
	if _, _, ok := MemberName("Foo"); ok {
		t.Fatal("plain type name must not be parsed as a member")
	}
}
