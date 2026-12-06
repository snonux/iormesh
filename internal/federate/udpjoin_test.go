package federate

import (
	"slices"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// udpEv is one datagram event of conn on host, as session sess's trace
// holds it: the socket's own port (local, no address: the wildcard) and
// its peer.
func udpEv(host, conn string, local, remote uint16, wall uint64) schema.Event {
	lp, rp, ra := local, remote, "127.0.0.1"
	return schema.Event{Event: schema.KindSendto, HostID: host, ConnID: conn, WallNS: wall,
		Args: schema.Args{LocalPort: &lp, RemoteAddr: &ra, RemotePort: &rp}}
}

// TestUDPJoins (decision #65): the ends of one UDP flow that two sessions
// of a host reported under their own conn ids are one flow; anything not
// unique stays apart.
func TestUDPJoins(t *testing.T) {
	const s = uint64(1e9)
	type ev struct {
		sess, host, conn string
		local, remote    uint16
		wall             uint64
	}
	cases := []struct {
		name string
		evs  []ev
		want map[string][]string // kept conn id (of host A) -> aliases
	}{
		{"two ends in two sessions", []ev{
			{"s1", "A", "c1", 41000, 9000, s}, {"s2", "A", "c2", 9000, 41000, s + 5}},
			map[string][]string{"c1": {"c2"}}},
		{"the smallest id stays", []ev{
			{"s1", "A", "c9", 41000, 9000, s}, {"s2", "A", "c2", 9000, 41000, s}},
			map[string][]string{"c2": {"c9"}}},
		{"two sessions of one end and the other end", []ev{
			{"s1", "A", "c1", 41000, 9000, s}, {"s2", "A", "c2", 41000, 9000, s},
			{"s3", "A", "c3", 9000, 41000, s}},
			map[string][]string{"c1": {"c2", "c3"}}},
		{"one session's two ids are two flows", []ev{
			{"s1", "A", "c1", 41000, 9000, s}, {"s1", "A", "c2", 9000, 41000, s}}, nil},
		{"a session that reported two of three leaves all", []ev{
			{"s1", "A", "c1", 41000, 9000, s}, {"s1", "A", "c2", 41000, 9000, s + 1},
			{"s2", "A", "c3", 9000, 41000, s}}, nil},
		{"another host", []ev{
			{"s1", "A", "c1", 41000, 9000, s}, {"s2", "B", "c2", 9000, 41000, s}}, nil},
		{"far apart in time", []ev{
			{"s1", "A", "c1", 41000, 9000, s},
			{"s2", "A", "c2", 9000, 41000, s + uint64(DefaultWindow) + 1}}, nil},
		{"another flow", []ev{
			{"s1", "A", "c1", 41000, 9000, s}, {"s2", "A", "c2", 9000, 41001, s}}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			col := newCollector()
			for _, e := range c.evs {
				col.sess = e.sess
				ev := udpEv(e.host, e.conn, e.local, e.remote, e.wall)
				col.add(&ev)
			}
			got := map[string][]string{}
			for k, aliases := range col.udpJoins(uint64(DefaultWindow)) {
				if k.Host != "A" {
					t.Errorf("a join on host %s", k.Host)
				}
				got[k.ConnID] = aliases
			}
			if len(got) != len(c.want) {
				t.Fatalf("joins %v, want %v", got, c.want)
			}
			for k, w := range c.want {
				if !slices.Equal(got[k], w) {
					t.Errorf("joins %v, want %v", got, c.want)
				}
			}
		})
	}
}

// TestUDPJoinRenames: the aliases are renamed to the kept id's final name
// and the flow is fused.
func TestUDPJoinRenames(t *testing.T) {
	renames := map[LocalConn]string{{"A", "c1"}: "requalified"}
	fused := map[string]bool{}
	joinUDP(map[LocalConn][]string{{"A", "c1"}: {"c2"}}, renames, fused)
	if renames[LocalConn{"A", "c2"}] != "requalified" || !fused["requalified"] {
		t.Errorf("renames %v, fused %v", renames, fused)
	}
}

// TestUDPJoinSkipsTCP: a conn id with TCP state records is no UDP flow.
func TestUDPJoinSkipsTCP(t *testing.T) {
	col := newCollector()
	for _, e := range []struct{ sess, conn string }{{"s1", "c1"}, {"s2", "c2"}} {
		col.sess = e.sess
		ev := udpEv("A", e.conn, 41000, 9000, 1)
		if e.conn == "c2" {
			ev = udpEv("A", e.conn, 9000, 41000, 1)
		}
		col.add(&ev)
		col.acc[LocalConn{"A", e.conn}].tcp = true
	}
	if j := col.udpJoins(uint64(DefaultWindow)); len(j) != 0 {
		t.Errorf("joined TCP ends: %v", j)
	}
}
