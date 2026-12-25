package ctl

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/project"
	"git.buetow.org/iormesh/internal/source"
	"git.buetow.org/iormesh/internal/viewmodel"
)

// `iormeshctl find-source` (decision #93): which directories below those
// named hold the source of which traced project, and where on this machine
// the source of its libraries is. It goes by the functions of the last
// build and only lists; -apply writes down what is certain. What is not, it
// says, for the operator or an agent with the runbook to settle.

func findSourceCommand(args []string, e env) error {
	fs := newFlagSet("find-source", e.stderr)
	var f buildFlags
	fs.Var(&f.projects, "project", "look only for this project's source (repeatable; default: every project of the last build)")
	fs.StringVar(&f.store, "store", "", "local trace store (default ~/.iormesh/store)")
	fs.StringVar(&f.builds, "builds", "", "build outputs (default ~/.iormesh/builds)")
	path := fs.String("registry", "", "registry file (default ~/.iormesh/servers.yaml)")
	apply := fs.Bool("apply", false, "write down what is found, as iormeshctl source does (default: only list it)")
	asJSON := fs.Bool("json", false, "print the findings as JSON")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	for _, n := range f.projects {
		if !project.Valid(n) {
			return fmt.Errorf("%w: project %q (%s)", errUsage, n, project.Rule)
		}
	}
	var tops []string
	for _, d := range fs.Args() {
		abs, err := absolute(d)
		if err != nil {
			return err
		}
		if fi, err := os.Stat(abs); err != nil || !fi.IsDir() {
			return fmt.Errorf("find-source: %s is not a directory", abs)
		}
		tops = append(tops, abs)
	}
	r, err := loadRegistry(*path, e)
	if err != nil {
		return err
	}
	projects, err := tracedCode(e, f, r)
	if err != nil {
		return err
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	caches := source.Caches(home, os.Getenv)
	found, err := source.Detect(projects, tops, caches)
	if err != nil {
		return fmt.Errorf("find-source: %w", err)
	}
	if *asJSON {
		err = printJSON(e.stdout, struct {
			LookedIn []string           `json:"looked_in"`
			Projects []source.Detection `json:"projects"`
		}{slices.Concat(tops, caches), found})
	} else {
		err = writeFound(e.stdout, found, *apply)
	}
	if err != nil || !*apply {
		return err
	}
	if *asJSON {
		e.stdout = io.Discard // it holds one JSON document
	}
	return applyFound(e, *path, found)
}

// tracedCode are the projects of the last build with their functions and
// the directories named for them. With -project that is the build of these,
// or, where none was made, theirs of the build of all.
func tracedCode(e env, f buildFlags, r federate.Registry) ([]source.Project, error) {
	m, err := loadModel(e, f)
	if err != nil && len(f.projects) > 0 {
		all := f
		all.projects = nil
		if whole, err2 := loadModel(e, all); err2 == nil {
			m, err = whole, nil
		}
	}
	if err != nil {
		return nil, err
	}
	var out []source.Project
	for _, fn := range m.Functions {
		if len(f.projects) > 0 && !slices.Contains(f.projects, fn.Project) {
			continue
		}
		i := slices.IndexFunc(out, func(p source.Project) bool { return p.Name == fn.Project })
		if i < 0 {
			i = len(out)
			out = append(out, source.Project{Name: fn.Project, Named: sourceRoots(r, fn.Project)})
		}
		out[i].Queries = append(out[i].Queries, source.Query{Function: fn.Name, Lang: fn.Lang, File: fn.File,
			Line: int(fn.Line), Runtime: fn.Runtime})
	}
	if len(out) == 0 {
		return nil, errors.New("find-source: " + viewmodel.NoCode)
	}
	slices.SortFunc(out, func(a, b source.Project) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// stateText says what a state means for the operator.
var stateText = map[source.State]string{
	source.Named:    "named already",
	source.Detected: "found",
	source.Tie:      "one of several alike: choose",
	source.Weak:     "perhaps: only a name and one function fit",
	source.Worse:    "another copy of the above",
}

// fitText says how well c fits, and what to make of it.
func fitText(c source.Candidate) string {
	n := fmt.Sprintf("%d functions", c.Fit)
	if c.Seen > c.Fit {
		n = fmt.Sprintf("%d of the %d functions of its files", c.Fit, c.Seen)
	}
	return n + ", " + stateText[c.State]
}

// maxMissing caps the missing libraries the text lists for a project.
const maxMissing = 20

// writeFound prints the findings, a block a project.
func writeFound(w io.Writer, found []source.Detection, applied bool) error {
	var b strings.Builder
	sure := false
	for i, d := range found {
		if i > 0 {
			b.WriteString("\n")
		}
		fmt.Fprintf(&b, "project %s: the source of %d of %d functions\n", safe(d.Project), d.Fit, d.Functions)
		for _, c := range d.Sources {
			sure = sure || c.State == source.Detected
			fmt.Fprintf(&b, "  source   %s  %s\n", safe(c.Path), safe(fitText(c)))
		}
		if len(d.Sources) == 0 {
			b.WriteString("  source   none found\n")
		}
		for _, c := range d.Libraries {
			sure = sure || c.State == source.Detected
			fmt.Fprintf(&b, "  library  %s  %s  %s\n", safe(c.Library), safe(c.Path), safe(fitText(c)))
			if len(c.Same) > 0 {
				fmt.Fprintf(&b, "           %s fits as well: check which one is deployed\n", safe(strings.Join(c.Same, ", ")))
			}
		}
		for k, m := range d.Missing {
			if k == maxMissing {
				fmt.Fprintf(&b, "  missing  %d more (-json lists them)\n", len(d.Missing)-k)
				break
			}
			what := "file " + m.File
			if m.Library != "" {
				what = "library " + m.Library
			}
			fmt.Fprintf(&b, "  missing  %s (%s)  %d functions", safe(what), safe(m.Lang), m.Functions)
			if len(m.Here) > 0 {
				fmt.Fprintf(&b, "; here is %s", safe(strings.Join(m.Here, ", ")))
			}
			b.WriteString("\n")
		}
	}
	if sure && !applied {
		b.WriteString("\n-apply writes down what is marked found; iormeshctl source -project P DIR names any other\n")
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// applyFound names what was found for certain.
func applyFound(e env, path string, found []source.Detection) error {
	n := 0
	sure := func(cs []source.Candidate) []string {
		var out []string
		for _, c := range cs {
			if c.State == source.Detected {
				out = append(out, c.Path)
				n++
			}
		}
		return out
	}
	add := func(r *federate.Registry) error {
		for _, d := range found {
			if err := r.AddSource(d.Project, sure(d.Sources)); err != nil {
				return err
			}
			if err := r.AddLibraries(d.Project, sure(d.Libraries)); err != nil {
				return err
			}
		}
		return nil
	}
	// Counted before the registry is written for nothing.
	if err := add(&federate.Registry{}); err != nil {
		return err
	}
	if n == 0 {
		_, err := fmt.Fprintln(e.stdout, "\nnothing new to write down")
		return err
	}
	return editRegistry(path, e, add, fmt.Sprintf("named %d new; the next build shows the source", n))
}
