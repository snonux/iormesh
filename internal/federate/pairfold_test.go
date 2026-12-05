package federate

import (
	"context"
	"net/netip"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// pairHalves are a loopback pair's two ends as one session's correlator
// fused them (one conn id): the client end from cli to srv, the server end
// mirrored.
func pairHalves(host, conn string, cli, srv netip.AddrPort, at uint64) []Half {
	return []Half{
		{Host: host, ConnID: conn, Role: RoleClient, Local: cli, Peer: srv, Established: at, Pair: true},
		{Host: host, ConnID: conn, Role: RoleServer, Local: srv, Peer: cli, Established: at, Pair: true},
	}
}

// TestFuseFoldsPairs (decision #58): a connection one session saw both ends
// of is no half to fuse, but another session of the same host may have one
// of its ends (it traces only that process): that half is the pair's
// socket and becomes an alias of the pair's id, not a connection of its
// own. Two pairs of one socket fold too. Another host, or a time outside
// the window, is another socket. Ends in two sessions of one host still
// fuse by their key.
func TestFuseFoldsPairs(t *testing.T) {
	k := ISNPair{1, 2}
	cli, srv := netip.MustParseAddrPort("127.0.0.1:41000"), netip.MustParseAddrPort("127.0.0.1:9000")
	end := func(host, conn, role string, at uint64) Half {
		h := half(host, conn, role, k, at)
		h.Local, h.Peer = srv, cli
		if role == RoleClient {
			h.Local, h.Peer = cli, srv
		}
		return h
	}
	cases := []struct {
		name   string
		halves []Half
		want   []string
	}{
		{"pair plus a half", append(pairHalves("A", "lo", cli, srv, wall0), end("A", "s-y", RoleServer, wall0+5)),
			[]string{"pair lo+s-y"}},
		{"pair plus both ends", append(pairHalves("A", "lo", cli, srv, wall0),
			end("A", "c-y", RoleClient, wall0+5), end("A", "s-z", RoleServer, wall0+7)),
			[]string{"pair lo+c-y+s-z"}},
		{"two pairs", append(pairHalves("A", "lo-x", cli, srv, wall0), pairHalves("A", "lo-y", cli, srv, wall0+3)...),
			[]string{"pair lo-x+lo-y"}},
		{"outside the window", append(pairHalves("A", "lo", cli, srv, wall0),
			end("A", "s-y", RoleServer, wall0+uint64(DefaultWindow)+1)),
			[]string{"s-y=no_match"}},
		{"another host", append(pairHalves("A", "lo", cli, srv, wall0), end("B", "s-y", RoleServer, wall0)),
			[]string{"s-y=no_match"}},
		{"ends in two sessions", []Half{end("A", "c-x", RoleClient, wall0), end("A", "s-y", RoleServer, wall0+4)},
			[]string{"c-x<>s-y"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := Fuse(c.halves, DefaultWindow)
			var got []string
			for _, conn := range f.Conns {
				got = append(got, conn.Client.ConnID+"<>"+conn.Server.ConnID)
			}
			for _, u := range f.Unresolved {
				got = append(got, u.Half.ConnID+"="+u.Reason)
			}
			seen := map[string]bool{}
			for _, p := range f.Pairs {
				s := "pair " + strings.Join(append([]string{p.ConnID}, p.Aliases...), "+")
				if !seen[s] {
					seen[s] = true
					got = append(got, s)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, c.want) {
				t.Fatalf("got %v, want %v", got, c.want)
			}
		})
	}
}

// TestMergePairFoldsHalf: two sessions on one host, one tracing both ends
// of a loopback connection, the other only its server: the merged graph has
// one socket for it, and the server session's id is renamed to the pair's.
func TestMergePairFoldsHalf(t *testing.T) {
	k := ISNPair{0x10, 0x20}
	both := newTrace("hostA", "shop")
	both.client(100, "lo", "127.0.0.1:41000", "127.0.0.1:9000", k, wall0)
	both.server(101, "lo", "127.0.0.1:9000", "127.0.0.1:41000", k, wall0)
	one := newTrace("hostA", "batch")
	one.server(101, "s-batch", "127.0.0.1:9000", "127.0.0.1:41000", k, wall0+3)
	dir := t.TempDir()
	r, err := Merge(context.Background(), []Source{both.write(t, dir+"/both"), one.write(t, dir+"/one")}, Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Conns)+len(r.Unresolved) != 0 {
		t.Fatalf("fusion %+v, want the pair alone", r.Fusion)
	}
	if to := r.Renames[LocalConn{"hostA", "s-batch"}]; to != "lo" {
		t.Fatalf("s-batch renamed to %q, want lo", to)
	}
	var socks []string
	for _, n := range r.Graph.Nodes {
		if n.Type == schema.NodeSocket {
			socks = append(socks, n.ID)
		}
	}
	if !slices.Equal(socks, []string{schema.SocketNodeID("lo")}) {
		t.Fatalf("sockets %v, want the pair's one", socks)
	}
}
