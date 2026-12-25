package federate

import (
	"fmt"
	"path/filepath"
	"slices"

	"git.buetow.org/iormesh/internal/project"
)

// The registry's source: section (decision #92): per project the
// directories on the controller's machine that hold its source code,
// absolute paths. Nothing on a server is meant by them.

// AddSource names dirs as source directories of project name, those
// already named left as they are.
func (r *Registry) AddSource(name string, dirs []string) error {
	if r.Source == nil {
		r.Source = map[string][]string{}
	}
	for _, d := range dirs {
		if d = filepath.Clean(d); !slices.Contains(r.Source[name], d) {
			r.Source[name] = append(r.Source[name], d)
		}
	}
	return r.validateSource()
}

// RemoveSource takes dirs, or without any all of them, from project name.
func (r *Registry) RemoveSource(name string, dirs []string) error {
	for _, d := range dirs {
		if !slices.Contains(r.Source[name], filepath.Clean(d)) {
			return fmt.Errorf("%w: %s is no source directory of project %q", ErrInvalid, d, name)
		}
	}
	r.Source[name] = slices.DeleteFunc(r.Source[name], func(have string) bool {
		return len(dirs) == 0 || slices.ContainsFunc(dirs, func(d string) bool { return filepath.Clean(d) == have })
	})
	if len(r.Source[name]) == 0 {
		delete(r.Source, name)
	}
	return nil
}

func (r *Registry) validateSource() error {
	for name, dirs := range r.Source {
		if !project.Valid(name) {
			return fmt.Errorf("%w: source: project %q (%s)", ErrInvalid, name, project.Rule)
		}
		for _, d := range dirs {
			if !filepath.IsAbs(d) {
				return fmt.Errorf("%w: source: project %s: %q is no absolute path", ErrInvalid, name, d)
			}
		}
	}
	return nil
}
