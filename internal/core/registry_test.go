package core

import (
	"context"
	"encoding/json"
	"testing"
)

type mockPlugin struct{ name string }

func (m *mockPlugin) Name() string         { return m.name }
func (m *mockPlugin) Version() string      { return "1.0" }
func (m *mockPlugin) Extensions() []string { return []string{".mock"} }
func (m *mockPlugin) Index(context.Context, IndexRequest) (IndexResult, error) {
	return IndexResult{}, nil
}

func TestRegisterGetAllSorted(t *testing.T) {
	// Use a fresh registry to avoid interference from other tests.
	registryMu.Lock()
	old := registry
	registry = make(map[string]LanguagePlugin)
	registryMu.Unlock()
	defer func() {
		registryMu.Lock()
		registry = old
		registryMu.Unlock()
	}()

	if err := Register(&mockPlugin{name: "zeta"}); err != nil {
		t.Fatal(err)
	}
	if err := Register(&mockPlugin{name: "alpha"}); err != nil {
		t.Fatal(err)
	}
	if err := Register(&mockPlugin{name: "alpha"}); err == nil {
		t.Fatal("duplicate registration must fail")
	}
	if _, ok := Get("alpha"); !ok {
		t.Fatal("Get(alpha) failed")
	}
	all := All()
	if len(all) != 2 || all[0].Name() != "alpha" || all[1].Name() != "zeta" {
		t.Fatalf("All() not sorted: %v", all)
	}
}

func TestContractJSONRoundTrip(t *testing.T) {
	req := IndexRequest{
		Root:   "/repo",
		Pkgs:   []string{"example.com/p"},
		Files:  []string{"main.go"},
		Config: map[string]string{"build_tags": "linux"},
	}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var got IndexRequest
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Root != req.Root || len(got.Pkgs) != 1 || got.Pkgs[0] != req.Pkgs[0] {
		t.Fatalf("round trip mismatch: %+v", got)
	}

	res := IndexResult{
		Packages:    []PackageIndex{{PkgPath: "example.com/p"}},
		RemovedPkgs: []string{"example.com/old"},
	}
	b, err = json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	var gotRes IndexResult
	if err := json.Unmarshal(b, &gotRes); err != nil {
		t.Fatal(err)
	}
	if len(gotRes.Packages) != 1 || gotRes.RemovedPkgs[0] != "example.com/old" {
		t.Fatalf("result round trip mismatch: %+v", gotRes)
	}
}
