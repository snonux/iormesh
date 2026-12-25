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
	if err := got.RemoveSource("shop", []string{"/elsewhere"}, false); !errors.Is(err, ErrInvalid) {
		t.Errorf("removing what is not there: %v", err)
	}
	if err := got.RemoveSource("shop", []string{"/src/lib/"}, false); err != nil || len(got.Source["shop"]) != 1 {
		t.Errorf("after one is removed: %v, %v", got.Source, err)
	}
	if err := got.RemoveSource("shop", nil, false); err != nil || len(got.Source) != 0 {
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

// TestRegistryLibraries: libraries are a project's or everybody's, and a
// project's go with its source unless only they are meant.
func TestRegistryLibraries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "servers.yaml")
	var r Registry
	for name, dir := range map[string]string{AllProjects: "/go/pkg/mod", "shop": "/venv/", "billing": "/gems"} {
		if err := r.AddLibraries(name, []string{dir, dir}); err != nil {
			t.Fatal(err)
		}
	}
	if err := r.AddSource("shop", []string{"/src/shop"}); err != nil {
		t.Fatal(err)
	}
	if err := r.Save(path); err != nil {
		t.Fatal(err)
	}
	got, err := LoadRegistry(path)
	want := map[string][]string{AllProjects: {"/go/pkg/mod"}, "shop": {"/venv"}, "billing": {"/gems"}}
	if err != nil || !reflect.DeepEqual(got.Libraries, want) {
		t.Fatalf("read back %v (%v), want %v", got.Libraries, err, want)
	}
	if err := got.RemoveSource("shop", []string{"/src/shop"}, true); !errors.Is(err, ErrInvalid) {
		t.Errorf("its source taken for a library: %v", err)
	}
	if err := got.RemoveSource("billing", nil, true); err != nil {
		t.Error(err)
	}
	if err := got.RemoveSource("shop", nil, false); err != nil || len(got.Source) != 0 || len(got.Libraries) != 1 {
		t.Errorf("after all of shop is removed: %v, %v, %v", got.Source, got.Libraries, err)
	}
	if err := (&Registry{}).AddSource(AllProjects, []string{"/src"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("source of every project: %v", err)
	}
}
