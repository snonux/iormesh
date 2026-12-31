package viewmodel

import (
	"fmt"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/servicedb"
	"git.buetow.org/iormesh/internal/termsafe"
)

type Identity = servicedb.Identity

func safeIdentities(rows []Identity) []Identity {
	out := slices.Clone(rows)
	for i := range out {
		r := &out[i]
		s := termsafe.String
		r.User, r.Subject, r.Outcome, r.Type = s(r.User), s(r.Subject), s(r.Outcome), s(r.Type)
		r.Direction, r.Missing, r.Process = s(r.Direction), s(r.Missing), s(r.Process)
	}
	return out
}

// WriteIdentities reports the current build's evidence for one service
// edge, or the whole mesh for a negative index. Pass a terminal-safe model.
func (m Model) WriteIdentities(b *strings.Builder, edge int) {
	var rows []Identity
	var seen, total int64
	anyEvidence := len(m.Unlinked) > 0
	for _, e := range m.AppEdges {
		for _, t := range e.Targets {
			anyEvidence = anyEvidence || len(t.Identities) > 0
			if edge < 0 || edge == t.Edge {
				total += t.Conns
				seen += t.Identified
				rows = append(rows, t.Identities...)
			}
		}
	}
	if !anyEvidence {
		return
	}
	fmt.Fprintf(b, "identities seen for %d of %d connections\n", seen, total)
	for _, r := range servicedb.CombineIdentity(rows) {
		writeIdentity(b, r)
	}
	if edge < 0 {
		var calls int64
		for _, r := range m.Unlinked {
			calls += r.Calls
		}
		fmt.Fprintf(b, "identity observations without conn_id: %d\n", calls)
		for _, r := range m.Unlinked {
			writeIdentity(b, r)
		}
	}
}

func writeIdentity(b *strings.Builder, r Identity) {
	name := r.User
	if r.Subject != "" {
		name += " [id " + r.Subject + "]"
	}
	if name == "" {
		name = "(no identity)"
	}
	fmt.Fprintf(b, "  %d × %s %s %s %s", r.Calls, r.Direction, r.Type, r.Outcome, name)
	if r.Process != "" {
		fmt.Fprintf(b, " on %s", r.Process)
	}
	if r.Missing != "" {
		fmt.Fprintf(b, " · missing rules %s", r.Missing)
	}
	b.WriteByte('\n')
}

// WriteServiceIdentities keeps both roles separate for a service that
// receives requests and makes calls of its own.
func (m Model) WriteServiceIdentities(b *strings.Builder, name string) {
	var called, calls []Identity
	for _, app := range m.AppEdges {
		for _, t := range app.Targets {
			if t.Edge < 0 || t.Edge >= len(m.Edges) {
				continue
			}
			e := m.Edges[t.Edge]
			if e.To == name {
				called = append(called, t.Identities...)
			}
			if e.From == name {
				calls = append(calls, t.Identities...)
			}
		}
	}
	for i, rows := range [][]Identity{called, calls} {
		if len(rows) == 0 {
			continue
		}
		b.WriteString([]string{"\nCalled as\n", "\nCalls as\n"}[i])
		for _, r := range servicedb.CombineIdentity(rows) {
			writeIdentity(b, r)
		}
	}
}
