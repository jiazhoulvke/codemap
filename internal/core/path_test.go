package core

import "testing"

func TestNormalizePath(t *testing.T) {
	tests := []struct {
		root, path, want string
	}{
		{"/repo", "/repo/pkg/Foo.go", "pkg/foo.go"},
		{"/repo", "./pkg/Foo.go", "pkg/foo.go"},
		{"C:/repo", "C:/repo/PKG/File.GO", "pkg/file.go"},
	}
	for _, tt := range tests {
		got := NormalizePath(tt.root, tt.path)
		if got != tt.want {
			t.Fatalf("NormalizePath(%q,%q) = %q, want %q", tt.root, tt.path, got, tt.want)
		}
	}
}
