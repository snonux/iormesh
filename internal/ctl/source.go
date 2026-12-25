package ctl

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/project"
	"git.buetow.org/iormesh/internal/source"
)

// `iormeshctl source` (decision #92): which directories on this machine
// hold a project's source, so that build can show the code of the traced
// functions and the TUI can open it in an editor.

// sourceCommand lists the source directories, or with DIR... names more of
// them for -project, or with -rm takes them back.
func sourceCommand(args []string, e env) error {
	fs := newFlagSet("source", e.stderr)
	name := fs.String("project", "", "the project whose source DIR... holds")
	rm := fs.Bool("rm", false, "forget DIR..., or without DIR all of the project's (no file is touched)")
	path := fs.String("registry", "", "registry file (default ~/.iormesh/servers.yaml)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	dirs := fs.Args()
	if len(dirs) == 0 && !*rm {
		return listSources(e, *path, *name)
	}
	if !project.Valid(*name) {
		return fmt.Errorf("%w: source needs the -project the directories belong to (%s)", errUsage, project.Rule)
	}
	for i, d := range dirs {
		if rest, ok := strings.CutPrefix(d, "~/"); ok { // from the TUI's form, which no shell read
			home, err := os.UserHomeDir()
			if err != nil {
				return err
			}
			d = filepath.Join(home, rest)
		}
		abs, err := filepath.Abs(d)
		if err != nil {
			return err
		}
		dirs[i] = abs
		if fi, err := os.Stat(abs); !*rm && (err != nil || !fi.IsDir()) {
			return fmt.Errorf("source: %s is not a directory", abs)
		}
	}
	if *rm {
		return editRegistry(*path, e, func(r *federate.Registry) error { return r.RemoveSource(*name, dirs) },
			"forgot source directories of project "+*name)
	}
	return editRegistry(*path, e, func(r *federate.Registry) error { return r.AddSource(*name, dirs) },
		"source of project "+*name+" named; the next build shows it")
}

func listSources(e env, path, name string) error {
	r, err := loadRegistry(path, e)
	if err != nil {
		return err
	}
	n := 0
	for _, p := range slices.Sorted(maps.Keys(r.Source)) {
		if name != "" && p != name {
			continue
		}
		for _, d := range r.Source[p] {
			n++
			if _, err := fmt.Fprintf(e.stdout, "%s  %s\n", safe(p), safe(d)); err != nil {
				return err
			}
		}
	}
	if n == 0 {
		_, err = fmt.Fprintln(e.stdout, "no source directories (iormeshctl source -project P DIR...)")
	}
	return err
}

// openSources indexes the source directories of projects. One that is gone
// or too large is said on stderr and left out: the mesh does not depend on
// it.
func openSources(ctx context.Context, e env, registry string, projects []string) (map[string]*source.Tree, error) {
	r, err := loadRegistry(registry, e)
	if err != nil {
		return nil, err
	}
	out := map[string]*source.Tree{}
	for _, p := range projects {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if len(r.Source[p]) == 0 {
			continue
		}
		var dirs []string
		for _, d := range r.Source[p] {
			if _, err := os.Stat(d); errors.Is(err, fs.ErrNotExist) {
				_, _ = fmt.Fprintf(e.stderr, "iormeshctl: source of project %s: %s is gone\n", safe(p), safe(d))
				continue
			}
			dirs = append(dirs, d)
		}
		t, err := source.Open(dirs)
		if err != nil {
			_, _ = fmt.Fprintf(e.stderr, "iormeshctl: source of project %s left out: %s\n", safe(p), errText(err))
			continue
		}
		out[p] = t
	}
	return out, nil
}
