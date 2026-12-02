package core

import (
	"context"
	"testing"
)

type detectPlugin struct {
	name   string
	detect bool
}

func (f *detectPlugin) Name() string         { return f.name }
func (f *detectPlugin) Version() string      { return "0" }
func (f *detectPlugin) Extensions() []string { return nil }
func (f *detectPlugin) Index(ctx context.Context, req IndexRequest) (IndexResult, error) {
	return IndexResult{}, nil
}
func (f *detectPlugin) LooksLike(root string) bool { return f.detect }

func TestDetectLanguageOrder(t *testing.T) {
	// Register test doubles only if the real plugins are absent (core tests
	// do not blank-import language packages).
	var registered []string
	if _, ok := Get("go"); !ok {
		if err := Register(&detectPlugin{name: "go", detect: true}); err != nil {
			t.Fatal(err)
		}
		registered = append(registered, "go")
	}
	if _, ok := Get("typescript"); !ok {
		if err := Register(&detectPlugin{name: "typescript", detect: true}); err != nil {
			t.Fatal(err)
		}
		registered = append(registered, "typescript")
	}
	defer func() {
		for _, name := range registered {
			unregisterForTest(name)
		}
	}()
	// Go wins when both match.
	if got := DetectLanguage("anywhere"); got != "go" {
		t.Fatalf("DetectLanguage = %q, want go", got)
	}
}
