package servicedb

import (
	"context"
	"net/netip"
	"testing"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/schema"
)

// pairEnds are the two ends of hA's loopback pair conn, as Fuse sets them
// aside (federate.Fusion.Pairs) with the aliases other sessions gave it.
func pairEnds(conn string, aliases ...string) []federate.Half {
	cli, srv := netip.MustParseAddrPort("127.0.0.1:41000"), netip.MustParseAddrPort("127.0.0.1:9000")
	return []federate.Half{
		{Host: "hA", Project: "shop", ConnID: conn, Role: federate.RoleClient, Local: cli, Peer: srv,
			Aliases: aliases, Pair: true, Established: wall0},
		{Host: "hA", Project: "shop", ConnID: conn, Role: federate.RoleServer, Local: srv, Peer: cli,
			Aliases: aliases, Pair: true, Established: wall0},
	}
}

// pairOf is one session's record of the pair conn: curl (102) connects,
// orders (100) accepts.
func pairOf(conn string) []schema.Event {
	return []schema.Event{
		withTuple(ev("hA", "shop", 102, schema.KindConnect, wall0+50, conn), "127.0.0.1:41000", "127.0.0.1:9000"),
		withTuple(ev("hA", "shop", 100, schema.KindAccept4, wall0+51, conn), "127.0.0.1:9000", "127.0.0.1:41000"),
	}
}

// observeConns observes sources under r and returns the connections.
func observeConns(t *testing.T, sources []federate.Source, r federate.Result) []Observation {
	t.Helper()
	r.Graph = meshGraph()
	s, err := Observe(context.Background(), sources, r, nil)
	if err != nil {
		t.Fatal(err)
	}
	return s.Conns
}

// TestAliasRequests (decision #58): a request another session read on its
// own conn id of a socket counts on the connection that id is an alias
// of: a pair one session saw whole, or a fused connection's end.
func TestAliasRequests(t *testing.T) {
	x := memSource{name: "x", events: pairOf("lo")}
	y := memSource{name: "y", events: []schema.Event{
		withTuple(ev("hA", "batch", 100, schema.KindAccept4, wall0+52, "s-y"), "127.0.0.1:9000", "127.0.0.1:41000"),
		httpEv("hA", "batch", 100, wall0+60, "s-y", "http", "", "/orders"),
	}}
	r := federate.Result{Renames: map[federate.LocalConn]string{{Host: "hA", ConnID: "s-y"}: "lo"}}
	r.Pairs = pairEnds("lo", "s-y")
	got := observeConns(t, []federate.Source{x, y}, r)
	if len(got) != 1 || got[0].ConnID != "lo" {
		t.Fatalf("observations %+v, want the pair alone", got)
	}
	if len(got[0].Requests) != 1 || got[0].Requests[0].Source != "y" || got[0].Requests[0].Count != 1 {
		t.Fatalf("requests %+v, want y's one request on the pair", got[0].Requests)
	}

	a := memSource{name: "a", events: []schema.Event{
		withTuple(ev("hA", "shop", 100, schema.KindConnect, wall0+10, "a1"), "10.0.0.1:40000", "10.0.0.2:8443")}}
	b := memSource{name: "b", events: []schema.Event{
		withTuple(ev("hB", "inv", 200, schema.KindAccept4, wall0+15, "b1"), "10.0.0.2:8443", "10.0.0.1:40000")}}
	b2 := memSource{name: "b2", events: []schema.Event{
		withTuple(ev("hB", "ops", 200, schema.KindAccept4, wall0+16, "b1-ops"), "10.0.0.2:8443", "10.0.0.1:40000"),
		httpEv("hB", "ops", 200, wall0+25, "b1-ops", "https", "", "/items")}}
	f := federate.Result{Renames: map[federate.LocalConn]string{}}
	f.Conns = []federate.Conn{{ID: "m1",
		Client: federate.Half{Host: "hA", Project: "shop", ConnID: "a1", Role: federate.RoleClient},
		Server: federate.Half{Host: "hB", Project: "inv", ConnID: "b1", Role: federate.RoleServer,
			Aliases: []string{"b1-ops"}}}}
	got = observeConns(t, []federate.Source{a, b, b2}, f)
	if len(got) != 1 || len(got[0].Requests) != 1 || got[0].Requests[0].Source != "b2" {
		t.Fatalf("observations %+v, want the fused connection with b2's request", got)
	}
}

// TestTwoPairsOneRow: a socket two sessions both saw whole is one
// connection, under the pair id the merge kept.
func TestTwoPairsOneRow(t *testing.T) {
	x := memSource{name: "x", events: pairOf("lo-x")}
	y := memSource{name: "y", events: pairOf("lo-y")}
	r := federate.Result{Renames: map[federate.LocalConn]string{{Host: "hA", ConnID: "lo-y"}: "lo-x"}}
	r.Pairs = pairEnds("lo-x", "lo-y")
	got := observeConns(t, []federate.Source{x, y}, r)
	if len(got) != 1 || got[0].ConnID != "lo-x" {
		t.Fatalf("observations %+v, want lo-x alone", got)
	}
	if len(got[0].Sources) != 2 {
		t.Errorf("sources %+v, want both sessions' spans", got[0].Sources)
	}
}
