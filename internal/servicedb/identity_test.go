package servicedb

import (
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

func TestIdentityCoverage(t *testing.T) {
	sources, res := mesh()
	add := func(i int, host, conn, dir, user, outcome string) {
		s := sources[i].(memSource)
		e := ev(host, "shop", 100, schema.KindAuth, wall0+90, conn)
		e.Auth = &schema.Auth{Direction: dir, Type: "demo", Outcome: outcome, User: user, Rule: "example"}
		s.events = append(s.events, e)
		sources[i] = s
	}
	add(0, "hA", "a1", "out", "client", "sent")
	add(1, "hB", "b1", "in", "account", "verified")
	add(1, "hB", "b1", "in", "account", "verified")
	add(1, "hB", "b2", "in", "unknown", "claimed")
	add(1, "hB", "", "in", "unlinked", "rejected")
	snap, err := Observe(t.Context(), sources, res, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(snap.Unlinked) != 1 || snap.Unlinked[0].User != "unlinked" {
		t.Fatal(snap.Unlinked)
	}
	d, _ := openTemp(t)
	importSnap(t, d, snap)
	eps, err := d.Endpoints(t.Context(), Filter{})
	if err != nil {
		t.Fatal(err)
	}
	_, dests, err := d.Mesh(t.Context(), Filter{}, eps, nil)
	if err != nil {
		t.Fatal(err)
	}
	ApplyIdentities(dests, snap.Conns)
	var calls, seen int64
	for _, d := range dests {
		seen += d.Identified
		for _, r := range d.Identities {
			if r.Direction != "in" {
				t.Errorf("counted both ends: %+v", r)
			}
			calls += r.Calls
		}
	}
	if calls != 3 || seen != 2 {
		t.Fatalf("calls=%d connections=%d: %+v", calls, seen, dests)
	}
}
