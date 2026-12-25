package ctl

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/project"
	"git.buetow.org/iormesh/internal/report"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/source"
)

// `iormeshctl source` (decisions #92, #93): which directories on this machine
// hold a project's source and that of its libraries, so that build can show the code of the traced
// functions and the TUI can open it in an editor.

// sourceCommand lists the source directories, or with DIR... names more of
// them for the projects, or with -rm takes them back.
func sourceCommand(args []string, e env) error {
	fs := newFlagSet("source", e.stderr)
	var names projectList
	fs.Var(&names, "project", "a project whose source DIR... holds (repeatable)")
	library := fs.Bool("library", false, "DIR... hold libraries the projects use, or are source jars; without -project, "+
		"those of every project")
	rm := fs.Bool("rm", false, "forget DIR..., or without DIR all of the projects', with -library only their libraries "+
		"(no file is touched)")
	path := fs.String("registry", "", "registry file (default ~/.iormesh/servers.yaml)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	dirs := fs.Args()
	if len(dirs) == 0 && !*rm {
		return listSources(e, *path, names)
	}
	for _, n := range names {
		if !project.Valid(n) {
			return fmt.Errorf("%w: project %q (%s)", errUsage, n, project.Rule)
		}
	}
	if len(names) == 0 {
		if !*library {
			return fmt.Errorf("%w: source needs the -project the directories belong to", errUsage)
		}
		names = projectList{federate.AllProjects}
	}
	for i, d := range dirs {
		abs, err := absolute(d)
		if err != nil {
			return err
		}
		dirs[i] = abs
		if *rm {
			continue
		}
		if fi, err := os.Stat(abs); err != nil || !fi.IsDir() && !(*library && fi.Mode().IsRegular() && source.IsArchive(abs)) {
			what := "a directory"
			if *library {
				what += " or a source archive (.jar, .zip)"
			}
			return fmt.Errorf("source: %s is not %s", abs, what)
		}
	}
	each := func(do func(r *federate.Registry, name string) error) func(*federate.Registry) error {
		return func(r *federate.Registry) error {
			for _, n := range names {
				if err := do(r, n); err != nil {
					return err
				}
			}
			return nil
		}
	}
	of := "project " + strings.Join(names, ", ")
	if names[0] == federate.AllProjects {
		of = "every project"
	}
	switch {
	case *rm:
		return editRegistry(*path, e, each(func(r *federate.Registry, n string) error { return r.RemoveSource(n, dirs, *library) }),
			"forgot source directories of "+of)
	case *library:
		return editRegistry(*path, e, each(func(r *federate.Registry, n string) error { return r.AddLibraries(n, dirs) }),
			"libraries of "+of+" named; the next build shows their source")
	}
	return editRegistry(*path, e, each(func(r *federate.Registry, n string) error { return r.AddSource(n, dirs) }),
		"source of "+of+" named; the next build shows it")
}

// absolute is d as an absolute path, with ~ for the home directory: from
// the TUI's form no shell read it.
func absolute(d string) (string, error) {
	if rest, ok := strings.CutPrefix(d, "~"); ok && (rest == "" || rest[0] == '/') {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		d = filepath.Join(home, rest)
	}
	return filepath.Abs(d)
}

func listSources(e env, path string, names []string) error {
	r, err := loadRegistry(path, e)
	if err != nil {
		return err
	}
	n := 0
	for _, list := range []struct {
		of   map[string][]string
		what string
	}{{r.Source, ""}, {r.Libraries, "  (library)"}} {
		for _, p := range slices.Sorted(maps.Keys(list.of)) {
			if len(names) > 0 && p != federate.AllProjects && !slices.Contains(names, p) {
				continue
			}
			of := p
			if p == federate.AllProjects {
				of = "every project"
			}
			for _, d := range list.of[p] {
				n++
				if _, err := fmt.Fprintf(e.stdout, "%s  %s%s\n", safe(of), safe(d), safe(list.what)); err != nil {
					return err
				}
			}
		}
	}
	if n == 0 {
		_, err = fmt.Fprintln(e.stdout, "no source directories (iormeshctl source -project P DIR..., or iormeshctl find-source DIR...)")
	}
	return err
}

// sourceRoots are the directories named for project p: its own, its
// libraries, those of every project.
func sourceRoots(r federate.Registry, p string) []source.Root {
	var out []source.Root
	for _, d := range r.Source[p] {
		out = append(out, source.Root{Path: d})
	}
	for _, d := range slices.Concat(r.Libraries[p], r.Libraries[federate.AllProjects]) {
		if l := (source.Root{Path: d, Library: true}); !slices.Contains(out, l) {
			out = append(out, l)
		}
	}
	return out
}

// sourceNames are the names of the files a build has functions of. Only
// these are looked for: a cache of libraries has hundreds of thousands.
func sourceNames(rep report.Report, methods map[string]map[uint64]schema.Method) map[string]bool {
	out := map[string]bool{}
	for _, p := range rep.Processes {
		for _, s := range p.Stacks {
			for _, f := range s.Frames {
				out[pathpkg.Base(f.File)] = true
			}
		}
	}
	for _, table := range methods {
		for _, m := range table {
			out[m.File] = true
		}
	}
	return out
}

// openSources indexes the source directories of projects, their files
// called one of names. One that is gone or too large is said on stderr and
// left out: the mesh does not depend on it.
func openSources(ctx context.Context, e env, registry string, projects []string, names map[string]bool) (map[string]*source.Tree, error) {
	r, err := loadRegistry(registry, e)
	if err != nil {
		return nil, err
	}
	out := map[string]*source.Tree{}
	for _, p := range projects {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var roots []source.Root
		for _, d := range sourceRoots(r, p) {
			if _, err := os.Stat(d.Path); errors.Is(err, fs.ErrNotExist) {
				_, _ = fmt.Fprintf(e.stderr, "iormeshctl: source of project %s: %s is gone\n", safe(p), safe(d.Path))
				continue
			}
			roots = append(roots, d)
		}
		if len(roots) == 0 {
			continue
		}
		t, err := source.Open(roots, names)
		if err != nil {
			_, _ = fmt.Fprintf(e.stderr, "iormeshctl: source of project %s left out: %s\n", safe(p), errText(err))
			continue
		}
		out[p] = t
	}
	return out, nil
}
