package expand

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/csvlist"
	"git.buetow.org/iormesh/internal/federate"
)

// Family inheritance (decision #74): a host expansion enrolls traces the
// families its revealing project traces, so a network-only mesh
// (-no-trace-families=file, decision #72) stays network only as it
// grows, instead of the new host tracing files nobody asked for.
//
//   - Only the two family flags are inherited. Every other pass-through
//     flag of the revealing entry (-duration, -spool, -agent, the disk
//     bounds, …) is about that host and stays there.
//   - The peer is enrolled under one project, the first by name of those
//     that revealed it (Enroll); that project's flags count, as the
//     registered hosts that revealed the peer under it register it.
//     Another revealing project has no say and is no conflict: it gets
//     no session on the new host.
//   - A host that revealed the peer but no longer registers the project
//     says nothing. When no host says anything, the defaults apply.
//   - Hosts that disagree propose nothing: the peer is a family_conflict
//     skip naming each host's flags, and the operator adds it by hand
//     with the flags it should have. Picking one would either trace
//     files on a host of a network-only project or leave a whole one
//     without its file I/O, and neither should happen unasked.
//   - Only a new entry gets flags. A registered host is never a
//     candidate (enrolled), so no entry the operator or an earlier round
//     wrote is changed; and a pod reveals nothing and is never enrolled
//     (via_unregistered: only the registry's servers grow the mesh).

// familyKeys are the inherited flags, in the order FamilyFlags writes them.
var familyKeys = [...]string{"trace-families", "no-trace-families"}

// entry names one registry session: a project on a host.
type entry struct{ host, project string }

// FamilyFlags is the family selection among a registry entry's
// pass-through flags, in one spelling whatever the entry's:
// "-trace-families=NAMES" then "-no-trace-families=NAMES", the names
// lower-cased, sorted and each once, so that two entries with equal
// FamilyFlags select the same families. (Not the reverse: "all" and
// "all,ipc" select the same and compare unequal, which errs to a
// family_conflict.) It reads the flags
// as the tracer's flag parser does — one dash or two, the value after
// "=" or in the next element, the last of a repeated flag wins — and an
// empty value, which is the default selection, gives no flag. The names
// are not checked: the revealing session already runs with them.
func FamilyFlags(flags []string) []string {
	vals := map[string]string{}
	for i := 0; i < len(flags); i++ {
		if !strings.HasPrefix(flags[i], "-") {
			continue
		}
		key, val, hasVal := strings.Cut(strings.TrimLeft(flags[i], "-"), "=")
		if !slices.Contains(familyKeys[:], key) {
			continue
		}
		if !hasVal {
			if i+1 == len(flags) {
				continue
			}
			i++
			val = flags[i]
		}
		names := csvlist.Split(strings.ToLower(val))
		slices.Sort(names)
		vals[key] = strings.Join(slices.Compact(names), ",")
	}
	var out []string
	for _, k := range familyKeys {
		if v := vals[k]; v != "" {
			out = append(out, "-"+k+"="+v)
		}
	}
	return out
}

// entryFamilies maps every server session of reg to its FamilyFlags.
// Pods are left out: they never reveal a candidate.
func entryFamilies(reg federate.Registry) map[entry][]string {
	out := map[entry][]string{}
	for _, s := range reg.Servers {
		for _, p := range s.Projects {
			out[entry{s.Host, p.Name}] = FamilyFlags(p.Flags)
		}
	}
	return out
}

// inherit sets c's Flags from the hosts that revealed it under the
// project it would be enrolled as (revealers: project → hosts), or its
// conflict when those hosts' entries select different families.
func (ev *evidence) inherit(c *Candidate, revealers map[string]map[string]bool) {
	name := c.Projects[0]
	var hosts, said []string // the registered revealers, and each one's flags as text
	for _, h := range slices.Sorted(maps.Keys(revealers[name])) {
		flags, ok := ev.families[entry{h, name}]
		if !ok {
			continue
		}
		text := "none"
		if len(flags) > 0 {
			text = strings.Join(flags, " ")
		}
		hosts, said = append(hosts, h), append(said, text)
	}
	if len(hosts) == 0 {
		return
	}
	if !slices.ContainsFunc(said, func(s string) bool { return s != said[0] }) {
		c.Flags = slices.Clone(ev.families[entry{hosts[0], name}])
		return
	}
	for i, h := range hosts {
		said[i] = h + ": " + said[i]
	}
	c.conflict = fmt.Sprintf("the hosts that revealed it register project %s with different family flags "+
		"(%s); add it by hand with the flags it should have (iormeshctl add -project %s -listen-port %d %s FLAGS)",
		name, strings.Join(said, "; "), name, c.Port, c.Addr)
}
