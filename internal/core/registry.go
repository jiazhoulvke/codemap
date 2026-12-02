package core

import (
	"fmt"
	"sort"
	"sync"
)

var (
	registryMu sync.RWMutex
	registry   = make(map[string]LanguagePlugin)
)

// Register adds a plugin to the global registry. It is intended to be called
// from a plugin package's init() function, combined with a blank import in main.
func Register(p LanguagePlugin) error {
	if p == nil {
		return fmt.Errorf("core: cannot register nil plugin")
	}
	name := p.Name()
	if name == "" {
		return fmt.Errorf("core: plugin has empty name")
	}
	registryMu.Lock()
	defer registryMu.Unlock()
	if _, exists := registry[name]; exists {
		return fmt.Errorf("core: plugin %q already registered", name)
	}
	registry[name] = p
	return nil
}

// unregisterForTest removes a plugin from the registry. It exists solely so
// core tests can register test doubles without polluting other tests that
// inspect the global registry.
func unregisterForTest(name string) {
	registryMu.Lock()
	defer registryMu.Unlock()
	delete(registry, name)
}

// Get returns the plugin with the given name.
func Get(name string) (LanguagePlugin, bool) {
	registryMu.RLock()
	defer registryMu.RUnlock()
	p, ok := registry[name]
	return p, ok
}

// All returns all registered plugins sorted by name for deterministic output.
func All() []LanguagePlugin {
	registryMu.RLock()
	defer registryMu.RUnlock()
	out := make([]LanguagePlugin, 0, len(registry))
	for _, p := range registry {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name() < out[j].Name() })
	return out
}
