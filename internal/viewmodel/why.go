package viewmodel

import (
	"fmt"
	"slices"
	"time"

	"git.buetow.org/iormesh/internal/servicedb"
)

// Why an edge has connections seen from one end only, in the words an
// operator needs (decision #81). Sessions on several hosts never start in
// the same instant, so most one-sided connections are the harmless ones
// made in between; without the reason beside it, each reads as a fault.

// startSlack is how much later than a session's first record the far end
// may stamp a connection the session missed: two hosts' clocks differ, and
// a call begun before the probes attached ends after.
const startSlack = 2 * time.Second

// tracedSince is a session of a service: who, and its first record.
type tracedSince struct {
	who   string // project/host
	first time.Time
}

// whys explains the edges' unresolved connections from the sessions of the
// build and from which program serves which endpoint.
type whys struct {
	service map[string]tracedSince // the latest of a service's first sessions
	served  map[string]bool        // services some session accepted for
	all     tracedSince            // the latest of every project's
	runs    map[string][]Session   // a service's sessions, by start
	traced  map[string][]Session   // a project/host's sessions, by start
}

func newWhys(sessions []Session, eps []servicedb.Endpoint) whys {
	w := whys{service: map[string]tracedSince{}, served: map[string]bool{}, runs: map[string][]Session{},
		traced: map[string][]Session{}}
	// A project on one host counts from its first session: a restart's gap
	// is a gap in the trace (gap), not the time before it.
	first := map[string]tracedSince{}
	byProject := map[string][]string{}
	sessions = slices.SortedStableFunc(slices.Values(sessions), func(a, b Session) int {
		return a.First.Compare(b.First)
	})
	for _, s := range sessions {
		who := s.Project + "/" + s.Host
		w.traced[who] = append(w.traced[who], s)
		old, ok := first[who]
		if !ok {
			byProject[s.Project] = append(byProject[s.Project], who)
		}
		if !ok || s.First.Before(old.first) {
			first[who] = tracedSince{who, s.First}
		}
	}
	for _, t := range first {
		w.all = later(w.all, t)
	}
	projects := map[string]map[string]bool{} // the projects serving a service
	for _, e := range eps {
		for _, g := range e.Servers {
			w.served[e.Label()] = true
			if projects[e.Label()] == nil {
				projects[e.Label()] = map[string]bool{}
			}
			projects[e.Label()][g.Project] = true
			for _, who := range byProject[g.Project] {
				w.service[e.Label()] = later(w.service[e.Label()], first[who])
			}
		}
	}
	for label := range w.served {
		for _, s := range sessions {
			if projects[label][s.Project] {
				w.runs[label] = append(w.runs[label], s)
			}
		}
	}
	return w
}

// gap says when no session of service to ran around t though one had
// before: between two of them, or after the last. "" when one ran, or
// when several hosts serve it, since which one was meant is not known.
func (w whys) gap(to string, t time.Time) string {
	runs := w.runs[to]
	for _, s := range runs {
		if s.Host != runs[0].Host || s.Project != runs[0].Project {
			return ""
		}
	}
	from, until, in := gapAt(runs, t)
	switch {
	case !in:
		return ""
	case until.IsZero():
		return fmt.Sprintf("newest %s, after the last session of %s was over (%s)", t.Format(time.TimeOnly), to,
			from.Format(time.TimeOnly))
	}
	return fmt.Sprintf("newest %s, while %s/%s was not traced (%s to %s)", t.Format(time.TimeOnly),
		runs[0].Project, runs[0].Host, from.Format(time.TimeOnly), until.Format(time.TimeOnly))
}

// gapAt finds the time without a session of runs (one project's on one
// host, by start) that t lies in: from the end of one until the start of
// the next, zero when there is none.
func gapAt(runs []Session, t time.Time) (from, until time.Time, in bool) {
	for i, s := range runs {
		if t.Before(s.First.Add(startSlack)) {
			return from, s.First, i > 0
		}
		if s.Last.After(t) {
			return from, until, false
		}
		from = s.Last
	}
	return from, until, len(runs) > 0
}

// absent says why the client of a connection of time t is unknown. Which
// process it was the server's side does not say; but while a session is
// restarted its processes are such clients, so the ones between two
// sessions then are named.
func (w whys) absent(t time.Time) string {
	var out []string
	for who, runs := range w.traced {
		if _, until, in := gapAt(runs, t); in && !until.IsZero() {
			out = append(out, who)
		}
	}
	slices.Sort(out)
	switch len(out) {
	case 0:
		return "no session traces the client"
	case 1:
		return fmt.Sprintf("newest %s, while %s was not traced", t.Format(time.TimeOnly), out[0])
	}
	return fmt.Sprintf("newest %s, while %s and %d more were not traced", t.Format(time.TimeOnly), out[0],
		len(out)-1)
}

// later is the later start; of two equal ones the first by name, so equal
// inputs give equal models.
func later(a, b tracedSince) tracedSince {
	if b.first.After(a.first) || b.first.Equal(a.first) && (a.who == "" || b.who < a.who) {
		return b
	}
	return a
}

// of says why in has unresolved connections; "" when it has none. The
// newest one decides: when it is older than the far end's session, all are.
func (w whys) of(in servicedb.Interaction) string {
	if in.Unresolved == 0 {
		return ""
	}
	newest := wallTime(in.LastUnresolved)
	before := func(t tracedSince) bool { return t.who != "" && newest.Before(t.first.Add(startSlack)) }
	since := func(t tracedSince) string {
		return fmt.Sprintf("all before %s was traced (since %s)", t.who, t.first.Format(time.TimeOnly))
	}
	if in.From == servicedb.Untraced {
		if before(w.all) {
			return since(w.all)
		}
		return w.absent(newest)
	}
	if t := w.service[in.To]; before(t) {
		return since(t)
	}
	if !w.served[in.To] {
		return "no session traces the server"
	}
	if g := w.gap(in.To, newest); g != "" {
		return g
	}
	return "newest " + newest.Format(time.TimeOnly) + ", while the server was traced"
}

// sessionNames are the sessions' "project/host", sorted, each once.
func sessionNames(ss []Session) []string {
	var out []string
	for _, s := range ss {
		out = append(out, s.Project+"/"+s.Host)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
