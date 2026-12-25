package federate

import (
	"fmt"
	"path/filepath"
	"slices"

	"git.buetow.org/iormesh/internal/project"
)

// The registry's source: and libraries: sections (decisions #92, #93): per
// project the directories on the controller's machine that hold its source
// code, and the directories and archives that hold that of the libraries it
// uses, absolute paths. Nothing on a server is meant by them.

// AllProjects is the key in Libraries of what every project may use.
const AllProjects = "*"

// AddSource names dirs as source directories of project name, those
// already named left as they are.
func (r *Registry) AddSource(name string, dirs []string) error {
	return r.addPaths(&r.Source, name, dirs)
}

// AddLibraries names paths as the source of libraries that project name
// uses, or with AllProjects every project.
func (r *Registry) AddLibraries(name string, paths []string) error {
	return r.addPaths(&r.Libraries, name, paths)
}

func (r *Registry) addPaths(to *map[string][]string, name string, paths []string) error {
	if *to == nil {
		*to = map[string][]string{}
	}
	for _, p := range paths {
		if p = filepath.Clean(p); !slices.Contains((*to)[name], p) {
			(*to)[name] = append((*to)[name], p)
		}
	}
	return r.validateSource()
}

// RemoveSource takes dirs, or without any all of them, from project name:
// from its source and its libraries, or with libraries from these alone.
func (r *Registry) RemoveSource(name string, dirs []string, libraries bool) error {
	from := []map[string][]string{r.Libraries}
	if !libraries {
		from = append(from, r.Source)
	}
	for _, d := range dirs {
		if !slices.ContainsFunc(from, func(m map[string][]string) bool { return slices.Contains(m[name], filepath.Clean(d)) }) {
			return fmt.Errorf("%w: %s is no source directory of project %q", ErrInvalid, d, name)
		}
	}
	for _, m := range from {
		left := slices.DeleteFunc(m[name], func(have string) bool {
			return len(dirs) == 0 || slices.ContainsFunc(dirs, func(d string) bool { return filepath.Clean(d) == have })
		})
		if len(left) == 0 {
			delete(m, name)
		} else {
			m[name] = left
		}
	}
	return nil
}

func (r *Registry) validateSource() error {
	for section, paths := range map[string]map[string][]string{"source": r.Source, "libraries": r.Libraries} {
		for name, dirs := range paths {
			if !project.Valid(name) && (section != "libraries" || name != AllProjects) {
				return fmt.Errorf("%w: %s: project %q (%s)", ErrInvalid, section, name, project.Rule)
			}
			for _, d := range dirs {
				if !filepath.IsAbs(d) {
					return fmt.Errorf("%w: %s: project %s: %q is no absolute path", ErrInvalid, section, name, d)
				}
			}
		}
	}
	return nil
}
