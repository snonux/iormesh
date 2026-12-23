package viewmodel

import (
	"fmt"
	"slices"
	"strings"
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
}

func newWhys(sessions []Session, eps []servicedb.Endpoint) whys {
	w := whys{service: map[string]tracedSince{}, served: map[string]bool{}}
	// A project on one host counts from its first session: a restart's gap
	// is a gap in the trace, not the time before it.
	first := map[string]tracedSince{}
	byProject := map[string][]string{}
	for _, s := range sessions {
		who := s.Project + "/" + s.Host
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
	for _, e := range eps {
		for _, g := range e.Servers {
			w.served[e.Label()] = true
			for _, who := range byProject[g.Project] {
				w.service[e.Label()] = later(w.service[e.Label()], first[who])
			}
		}
	}
	return w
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
		return "no session traces the client"
	}
	if t := w.service[in.To]; before(t) {
		return since(t)
	}
	if !w.served[in.To] {
		return "no session traces the server"
	}
	return "newest " + newest.Format(time.TimeOnly) + ", while the server was traced"
}

// Harmless reports whether every unresolved connection of e predates the
// far end's session: nothing is wrong, and nothing new adds to them.
func (e Edge) Harmless() bool { return strings.HasPrefix(e.Why, "all before ") }

// sessionNames are the sessions' "project/host", sorted, each once.
func sessionNames(ss []Session) []string {
	var out []string
	for _, s := range ss {
		out = append(out, s.Project+"/"+s.Host)
	}
	slices.Sort(out)
	return slices.Compact(out)
}
