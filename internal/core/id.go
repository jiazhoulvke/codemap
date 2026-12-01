package core

import "strings"

// IDSeparator separates the language prefix from the package path.
const IDSeparator = ":"

// MemberSeparator separates a type name from its member name.
const MemberSeparator = "#"

// PackageMemberSeparator separates a type name from a member in the name part.
const PackageMemberSeparator = "."

// PackageID builds a stable, name-based ID for a package-level object.
// Format: <lang>:<pkgpath>#<Name>
// Name-based IDs stay stable across edits; objectpath does not (it encodes
// positional indexes and rejects unexported package-level funcs/vars/consts).
func PackageID(lang, pkgPath, name string) string {
	return lang + IDSeparator + pkgPath + MemberSeparator + name
}

// MemberID builds a stable ID for a method or struct field.
// Format: <lang>:<pkgpath>#<TypeName>.<MemberName>
func MemberID(lang, pkgPath, typeName, member string) string {
	return lang + IDSeparator + pkgPath + MemberSeparator + typeName + PackageMemberSeparator + member
}

// ParseID splits an ID into language, package path and name part.
func ParseID(id string) (lang, pkgPath, name string, ok bool) {
	i := strings.Index(id, IDSeparator)
	if i <= 0 {
		return "", "", "", false
	}
	lang = id[:i]
	rest := id[i+1:]
	j := strings.Index(rest, MemberSeparator)
	if j <= 0 {
		return "", "", "", false
	}
	pkgPath = rest[:j]
	name = rest[j+1:]
	if name == "" {
		return "", "", "", false
	}
	return lang, pkgPath, name, true
}

// ValidateID reports whether id has the canonical name-based shape.
func ValidateID(id string) bool {
	_, _, _, ok := ParseID(id)
	return ok
}

// MemberName extracts (typeName, member) from the name part of an ID.
// It returns ok=false when the name part contains no member separator.
func MemberName(namePart string) (typeName, member string, ok bool) {
	i := strings.Index(namePart, PackageMemberSeparator)
	if i <= 0 || i == len(namePart)-1 {
		return "", "", false
	}
	return namePart[:i], namePart[i+1:], true
}
