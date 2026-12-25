package federate

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"
)

// TestRegistrySource: source directories are named once, survive the file,
// and go with their last one.
func TestRegistrySource(t *testing.T) {
	path := filepath.Join(t.TempDir(), "servers.yaml")
	var r Registry
	if err := r.AddSource("shop", []string{"/src/shop", "/src/lib/", "/src/shop"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Save(path); err != nil {
		t.Fatal(err)
	}
	got, err := LoadRegistry(path)
	if want := map[string][]string{"shop": {"/src/shop", "/src/lib"}}; err != nil || !reflect.DeepEqual(got.Source, want) {
		t.Fatalf("read back %v (%v), want %v", got.Source, err, want)
	}
	if err := got.RemoveSource("shop", []string{"/elsewhere"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("removing what is not there: %v", err)
	}
	if err := got.RemoveSource("shop", []string{"/src/lib/"}); err != nil || len(got.Source["shop"]) != 1 {
		t.Errorf("after one is removed: %v, %v", got.Source, err)
	}
	if err := got.RemoveSource("shop", nil); err != nil || len(got.Source) != 0 {
		t.Errorf("after all are removed: %v, %v", got.Source, err)
	}
	for name, dir := range map[string]string{"shop": "src", "../x": "/src"} {
		if err := (&Registry{}).AddSource(name, []string{dir}); !errors.Is(err, ErrInvalid) {
			t.Errorf("AddSource(%q, %q): %v", name, dir, err)
		}
		if err := (&Registry{Source: map[string][]string{name: {dir}}}).Save(path); !errors.Is(err, ErrInvalid) {
			t.Errorf("Save with %q: %q: %v", name, dir, err)
		}
	}
}
