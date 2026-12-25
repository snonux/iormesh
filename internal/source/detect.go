package source

import (
	"cmp"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Detection (decision #93): the operator points at a directory of
// checkouts, and which of them hold the source of which project is told
// from the traced functions. A checkout fits a function when it has the
// file and the function is in it at the traced line, which another program
// or another version rarely does. Nothing is guessed from a name.

// Project is what detection knows of a project: its traced functions and
// the roots named for it already.
type Project struct {
	Name    string
	Queries []Query
	Named   []Root
}

// State is what detection makes of a directory.
type State string

const (
	// Named was given by the operator before.
	Named State = "named"
	// Detected is the directory that fits best, and by more than a name.
	Detected State = "found"
	// Tie is one of several directories that fit equally well: copies of
	// one repository. Which one is meant is not in the trace.
	Tie State = "tie"
	// Weak fits by a file name and one function alone.
	Weak State = "weak"
	// Worse is another copy of what is named or found, most often an older
	// one, which fits fewer functions.
	Worse State = "worse"
)

// Candidate is a directory or archive and how it fits a project.
type Candidate struct {
	Path  string `json:"path"`
	State State  `json:"state"`
	// Fit counts the project's functions that are there at their line, Seen
	// those whose file is.
	Fit  int `json:"fit"`
	Seen int `json:"seen"`
	// Library is the name of the library, "" for a project's own source.
	Library string `json:"library,omitempty"`
	// Same are other versions of the library that fit as well: the path of a
	// Java class does not say which one ran.
	Same []string `json:"same,omitempty"`
}

// Missing is a library, or a directory of the program, whose source was
// not found, and how many functions are in it.
type Missing struct {
	// Library is its name, "" for files that no library is known of: File
	// is one of them.
	Library   string `json:"library,omitempty"`
	Lang      string `json:"lang"`
	File      string `json:"file"`
	Functions int    `json:"functions"`
	// Here are other versions of the library that this machine has.
	Here []string `json:"here,omitempty"`
}

// Detection is what was found for a project.
type Detection struct {
	Project string `json:"project"`
	// Functions counts the traced functions with a known file, the
	// language's own left out; Fit those that a named or found directory
	// has at their line.
	Functions int         `json:"functions"`
	Fit       int         `json:"fit"`
	Sources   []Candidate `json:"sources"`
	Libraries []Candidate `json:"libraries"`
	Missing   []Missing   `json:"missing"`
}

// maxLibraries caps the library directories proposed for a project.
const maxLibraries = 500

// wanted is a query of one of the projects.
type wanted struct {
	Query
	project int
	lib     Library // of the traced path, zero for the program's own
}

// hit is how a file fits a query: at says that the function is there.
type hit struct {
	fit
	at bool
}

// place is a directory that may be proposed, with what fits of it, by
// query.
type place struct {
	Candidate
	root  Root
	hits  map[int]hit
	named bool
}

// detector gathers the places while the directories are walked.
type detector struct {
	projects []Project
	queries  []wanted
	byName   map[string][]int // the queries by their file's name
	names    map[string]bool
	unit     map[string]bool // the traced libraries, without version
	java     bool
	own, lib []map[string]*place // by project and path
	seen     map[string]bool     // files looked at, by path
	homes    map[string][]string // checkout caches, by directory
	here     map[string]map[string]bool
}

// Detect looks through tops for the source of projects, and through
// caches, the places this machine keeps libraries in, for that of their
// libraries.
func Detect(projects []Project, tops, caches []string) ([]Detection, error) {
	d := &detector{projects: projects, byName: map[string][]int{}, names: map[string]bool{}, unit: map[string]bool{},
		seen: map[string]bool{}, homes: map[string][]string{}, here: map[string]map[string]bool{}}
	for i, p := range projects {
		d.own, d.lib = append(d.own, map[string]*place{}), append(d.lib, map[string]*place{})
		done := map[Query]bool{}
		for _, q := range p.Queries {
			if q.Runtime || q.File == "" || q.File[0] == '<' || done[q] {
				continue
			}
			done[q] = true
			l, _ := LibraryOf(q.File)
			name := path.Base(q.File)
			d.byName[name] = append(d.byName[name], len(d.queries))
			d.names[name] = true
			d.unit[Unversioned(l.Name)] = true
			d.java = d.java || q.Lang == "java"
			d.queries = append(d.queries, wanted{q, i, l})
		}
	}
	if err := d.walkAll(tops, caches); err != nil {
		return nil, err
	}
	out := make([]Detection, len(projects))
	for i := range projects {
		out[i] = d.decide(i)
	}
	return out, nil
}

func (d *detector) walkAll(tops, caches []string) error {
	// What is named comes first: its files are its own, wherever else they
	// would be found.
	for i, p := range d.projects {
		seen := map[string]bool{}
		for _, r := range p.Named {
			if _, err := os.Stat(r.Path); err != nil {
				continue // said by build
			}
			pl := &place{Candidate: Candidate{Path: r.Path, State: Named}, root: r, hits: map[int]hit{}, named: true}
			if r.Library {
				pl.Library = filepath.Base(r.Path)
				d.lib[i][r.Path] = pl
			} else {
				d.own[i][r.Path] = pl
			}
			if err := walk(r, d.names, nil, func(f File) error {
				if !seen[f.Path()] {
					seen[f.Path()] = true
					d.look(f, func(q wanted) []*place {
						if q.project != i {
							return nil
						}
						return []*place{pl}
					})
				}
				return nil
			}); err != nil {
				return err
			}
		}
	}
	n := 0
	for i, dir := range slices.Concat(tops, caches) {
		cache := i >= len(tops)
		if cache && !d.java && slices.Contains(javaCaches, filepath.Base(dir)) {
			continue // thousands of archives to open
		}
		err := walk(Root{Path: dir, Library: cache}, d.names, d.skip, func(f File) error {
			if n++; n > maxFiles {
				return ErrTooMany
			}
			if p := f.Path(); !d.seen[p] {
				d.seen[p] = true
				d.file(f, cache)
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// skip leaves out what cannot hold a traced file: hidden directories other
// than Python's virtual environments, and the libraries no trace names.
func (d *detector) skip(dir string) bool {
	if strings.HasPrefix(filepath.Base(dir), ".") {
		_, err := os.Lstat(filepath.Join(dir, "pyvenv.cfg"))
		return err != nil
	}
	l, ok := LibraryOf(filepath.ToSlash(dir) + "/x/x/x/x")
	return ok && l.Root == filepath.ToSlash(dir) && !strings.HasSuffix(l.Root, "-packages") && !l.vendored() &&
		!d.unit[Unversioned(l.Name)]
}

// vendored reports whether l is a copy that a checkout holds of it.
func (l Library) vendored() bool {
	return strings.HasSuffix(strings.TrimSuffix(l.Root, l.Name), "/vendor/")
}

// javaCaches are the names of Maven's and Gradle's caches.
var javaCaches = []string{"repository", "files-2.1"}

// file looks at a file of the directories walked: a library's belongs to
// that library, any other to each checkout and project directory it is in.
func (d *detector) file(f File, cache bool) {
	full := f.full()
	l, isLib := LibraryOf(full)
	if !isLib && cache {
		return
	}
	if isLib && !l.vendored() { // vendored code is part of the checkout that has it
		r := Root{Path: filepath.FromSlash(l.Root), Library: true}
		d.look(f, func(q wanted) []*place {
			p := d.lib[q.project]
			if p[l.Root] == nil {
				p[l.Root] = &place{Candidate: Candidate{Path: r.Path, Library: l.Name}, root: r, hits: map[int]hit{}}
				if strings.HasSuffix(l.Root, "-packages") {
					p[l.Root].Library = "Python packages"
				}
			}
			return []*place{p[l.Root]}
		})
		return
	}
	dirs := d.checkouts(f.Root.Path, filepath.Dir(f.Path()))
	d.look(f, func(q wanted) []*place {
		var out []*place
		p := d.own[q.project]
		for _, dir := range dirs {
			if p[dir] == nil {
				p[dir] = &place{Candidate: Candidate{Path: dir}, root: Root{Path: dir}, hits: map[int]hit{}}
			}
			out = append(out, p[dir])
		}
		return out
	})
}

// manifests are the files that make a directory a project of its own.
var manifests = []string{"go.mod", "Cargo.toml", "pom.xml", "build.gradle", "build.gradle.kts", "settings.gradle",
	"settings.gradle.kts", "pyproject.toml", "setup.py", "setup.cfg", "requirements.txt", "Gemfile", "package.json",
	"CMakeLists.txt", "meson.build", "configure.ac", "Makefile"}

// checkouts are the directories from top down to dir that may be a
// project's: those with a repository or a build file, outermost first.
// Outside of a repository the directory right below top is one too.
func (d *detector) checkouts(top, dir string) []string {
	if out, ok := d.homes[dir]; ok {
		return out
	}
	// top may be a link, and dir is below it as it was named.
	rel, err := filepath.Rel(top, dir)
	if err != nil {
		return nil
	}
	var out []string
	at, first, repo := top, top, false
	for i, e := range slices.Concat([]string{"."}, strings.Split(filepath.ToSlash(rel), "/")) {
		at = filepath.Join(at, e)
		if i == 1 {
			first = at
		}
		if fi, err := os.Lstat(filepath.Join(at, ".git")); err == nil && fi.IsDir() {
			out, repo = nil, true // of its own, not part of one around it
		}
		if isCheckout(at) && !slices.Contains(out, at) {
			out = append(out, at)
		}
	}
	if !repo && !slices.Contains(out, first) {
		out = append([]string{first}, out...)
	}
	d.homes[dir] = out
	return out
}

func isCheckout(dir string) bool {
	for _, n := range slices.Concat([]string{".git", ".hg", ".svn", ".jj"}, manifests) {
		if fi, err := os.Lstat(filepath.Join(dir, n)); err == nil && (n[0] == '.' || fi.Mode().IsRegular()) {
			return true
		}
	}
	return false
}

// look notes how f fits each query for a file of its name, in the places
// that to gives for it.
func (d *detector) look(f File, to func(wanted) []*place) {
	var lines []string
	read := false
	for _, i := range d.byName[path.Base(f.Rel)] {
		q := d.queries[i]
		m, ok := q.fits(f)
		if !ok {
			continue
		}
		if q.lib.Name != "" {
			if l, _ := LibraryOf(f.full()); l.Name != q.lib.Name && Unversioned(l.Name) != l.Name && m.same < m.n {
				key := q.lib.Name
				if d.here[key] == nil {
					d.here[key] = map[string]bool{}
				}
				d.here[key][l.Name] = true
				continue
			}
		}
		if !read {
			read = true
			lines, _ = linesOf(f)
		}
		from, _, whole := extent(lines, q.Query)
		h := hit{m, from > 0 && (!whole || m.n > 1)}
		if !h.at && m.n == 1 {
			continue
		}
		for _, p := range to(q) {
			old, there := p.hits[i]
			switch {
			case !there || h.at && !old.at || h.at == old.at && h.longer(old.fit) > 0:
				p.hits[i] = h
			case h.at == old.at && h.longer(old.fit) == 0 && !p.root.Library && f.Path() != old.file.Path():
				// Two alike, of which Find shows none.
				old.at = false
				p.hits[i] = old
			}
		}
	}
}

// fitting counts the queries of rest that p has at their line, and says
// whether one of them fits by more than the file's name.
func (p *place) fitting(rest map[int]bool) (n int, sure bool) {
	n, _, sure = p.fits(rest)
	return n, sure
}

// fits is fitting with near, how much of the traced paths the place has:
// of two copies of a library, it is higher for the one the program used.
func (p *place) fits(rest map[int]bool) (n, near int, sure bool) {
	for i, h := range p.hits {
		if h.at && rest[i] {
			n++
			near += h.n
			sure = sure || h.n > 1
		}
	}
	return n, near, sure || n > 1
}

// rival reports whether p has mostly the files o has: it is another copy. Of
// libraries, it is another version.
func (p *place) rival(o *place) bool {
	if p.root.Library {
		return strings.HasSuffix(p.Path, ".jar") && p.Library != o.Library && Unversioned(p.Library) == Unversioned(o.Library)
	}
	both := 0
	for i := range p.hits {
		if _, ok := o.hits[i]; ok {
			both++
		}
	}
	return both*2 > len(p.hits)
}

func (p *place) in(o *place) bool {
	return strings.HasPrefix(p.Path, o.Path+string(filepath.Separator))
}

// decide picks project i's directories: again and again the one that has
// the most of the functions no directory picked before has.
func (d *detector) decide(i int) Detection {
	out := Detection{Project: d.projects[i].Name, Sources: []Candidate{}, Libraries: []Candidate{}, Missing: []Missing{}}
	all, own := map[int]bool{}, map[int]bool{}
	for k, q := range d.queries {
		if q.project == i {
			all[k], own[k] = true, true
			out.Functions++
		}
	}
	rest := maps.Clone(all)
	out.Sources = pick(d.own[i], own, rest)
	// A library's version is in the traced path or, for Java, only in what
	// fits; one that fits less is no candidate the operator need see.
	out.Libraries = slices.DeleteFunc(pick(d.lib[i], own, rest), func(c Candidate) bool {
		return c.State == Tie || c.State == Worse
	})
	if len(out.Libraries) > maxLibraries {
		out.Libraries = out.Libraries[:maxLibraries]
	}
	out.Fit = out.Functions - len(rest)
	// What waits for a choice is not missing, nor is a file that is there
	// without the function: Seen says so.
	for _, places := range []map[string]*place{d.own[i], d.lib[i]} {
		for _, p := range places {
			for k, h := range p.hits {
				if p.State == Named || p.State == Detected || h.at && (p.State == Tie || p.State == Weak) {
					delete(rest, k)
				}
			}
		}
	}
	out.Missing = d.missing(rest)
	return out
}

// pick chooses among places until none has a function of rest, which it
// takes those from that it finds.
func pick(places map[string]*place, all, rest map[int]bool) []Candidate {
	out := []Candidate{}
	var picked []*place
	take := func(p *place, s State) {
		p.State, p.Seen = s, len(p.hits)
		p.Fit, _ = p.fitting(all)
		out = append(out, p.Candidate)
		if s == Named || s == Detected {
			picked = append(picked, p)
			for i, h := range p.hits {
				if h.at {
					delete(rest, i)
				}
			}
		}
	}
	left := slices.SortedFunc(maps.Values(places), func(a, b *place) int {
		return cmp.Or(cmp.Compare(len(a.Path), len(b.Path)), cmp.Compare(a.Path, b.Path))
	})
	left = slices.DeleteFunc(left, func(p *place) bool {
		if p.named {
			take(p, Named)
		}
		return p.named
	})
	for {
		// Another copy of what is picked is said, not picked for the few
		// functions that moved between the two.
		left = slices.DeleteFunc(left, func(p *place) bool {
			at := slices.IndexFunc(picked, func(o *place) bool { return p.rival(o) })
			if at < 0 {
				return false
			}
			if n, _ := p.fitting(all); n > 0 && !p.in(picked[at]) && !picked[at].in(p) {
				take(p, Worse)
			}
			return true
		})
		var best *place
		most, closest, sure := 0, 0, false
		for _, p := range left {
			if n, c, s := p.fits(rest); n > most || n == most && n > 0 && p.root.Library && c > closest {
				best, most, closest, sure = p, n, c, s
			}
		}
		if best == nil {
			return out
		}
		var ties []*place
		for _, p := range left {
			switch n, _ := p.fitting(rest); {
			case p == best || n < most || !p.rival(best) || p.in(best) || slices.ContainsFunc(ties, p.in):
			case p.root.Library:
				best.Same = append(best.Same, p.Library)
			default:
				ties = append(ties, p)
			}
		}
		s := Detected
		if !sure {
			s = Weak
		}
		if len(ties) > 0 {
			s = Tie
		}
		group := append(ties, best)
		slices.SortFunc(group, func(a, b *place) int { return cmp.Compare(a.Path, b.Path) })
		for _, p := range group {
			take(p, s)
		}
		left = slices.DeleteFunc(left, func(p *place) bool {
			return slices.Contains(group, p) || s != Detected && slices.ContainsFunc(group, p.rival)
		})
	}
}

// missing groups the queries of rest by library or directory, the ones
// with the most functions first.
func (d *detector) missing(rest map[int]bool) []Missing {
	by := map[string]*Missing{}
	for _, i := range slices.Sorted(maps.Keys(rest)) {
		q := d.queries[i]
		key := q.lib.Name
		if key == "" {
			key = "\x00" + path.Dir(q.File)
		}
		m := by[key]
		if m == nil {
			m = &Missing{Library: q.lib.Name, Lang: q.Lang, File: q.File, Here: slices.Sorted(maps.Keys(d.here[key]))}
			by[key] = m
		}
		m.Functions++
	}
	out := make([]Missing, 0, len(by))
	for _, m := range by {
		out = append(out, *m)
	}
	slices.SortFunc(out, func(a, b Missing) int {
		return cmp.Or(cmp.Compare(b.Functions, a.Functions), cmp.Compare(a.Library, b.Library), cmp.Compare(a.File, b.File))
	})
	return out
}

// Caches are the places this machine keeps libraries' source in, those
// that exist; home is the user's, getenv the environment.
func Caches(home string, getenv func(string) string) []string {
	var out []string
	add := func(globs ...string) {
		for _, g := range globs {
			if !filepath.IsAbs(g) {
				continue
			}
			found, _ := filepath.Glob(g) // only a bad pattern fails
			for _, p := range found {
				if fi, err := os.Stat(p); err == nil && fi.IsDir() && !slices.Contains(out, p) {
					out = append(out, p)
				}
			}
		}
	}
	in := func(env, def string, sub ...string) string {
		dir := getenv(env)
		if dir == "" {
			dir = filepath.Join(home, def)
		}
		return filepath.Join(append([]string{dir}, sub...)...)
	}
	add(in("GOMODCACHE", "go/pkg/mod"))
	if first := filepath.SplitList(getenv("GOPATH")); len(first) > 0 {
		add(filepath.Join(first[0], "pkg/mod"))
	}
	add(in("CARGO_HOME", ".cargo", "registry/src"), in("CARGO_HOME", ".cargo", "git/checkouts"))
	add(filepath.Join(home, ".m2/repository"), in("GRADLE_USER_HOME", ".gradle", "caches/modules-2/files-2.1"))
	add(filepath.Join(home, ".local/lib/python3*/site-packages"), "/usr/lib/python3*/dist-packages",
		"/usr/lib/python3*/site-packages", "/usr/local/lib/python3*/dist-packages", "/usr/local/lib/python3*/site-packages",
		"/opt/homebrew/lib/python3*/site-packages")
	add(in("GEM_HOME", ".gem"), filepath.Join(home, ".local/share/gem"), filepath.Join(home, ".rbenv/versions/*/lib/ruby/gems"),
		filepath.Join(home, ".rvm/gems"), "/var/lib/gems", "/usr/share/gems", "/usr/local/share/gems")
	return out
}
