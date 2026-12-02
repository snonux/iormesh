package target

import (
	"errors"
	"net/netip"
	"slices"
	"testing"
)

// Equal rows, and rows that only have the same ends, in one read of a
// namespace's TCP tables (decision #49).

const repeatClient, repeatServer = "127.0.0.1:40000", "127.0.0.1:8080"

// repeatHost is peerHost with pid 40, which holds the client sockets 444
// and 445 of the traced server pid 10, and that server's query.
func repeatHost(t *testing.T) (fakeProc, PeerQuery) {
	f := peerHost(t)
	f.proc(40, 40, 1, 'S', 400, "/usr/bin/client")
	f.socket(40, 3, "444")
	f.socket(40, 4, "445")
	q := outbound(repeatServer, repeatClient)
	q.Inbound = true
	return f, q
}

// clientRow is the client's end of the connection.
func clientRow(state, inode string) sockRow {
	return sockRow{repeatClient, repeatServer, state, inode, 0}
}

// TestRepeatedRow: one socket listed several times is one socket, in both
// tables and directions.
func TestRepeatedRow(t *testing.T) {
	row := clientRow("01", "444")
	for _, table := range []string{"tcp", "tcp6"} {
		for _, inbound := range []bool{true, false} {
			f, q := repeatHost(t)
			q.Inbound = inbound
			f.table(10, table, row, sockRow{repeatServer, repeatClient, "01", "900", 0}, row, row)
			wantPeer(t, f, q, 40)
		}
	}
}

// repeatedTable is a real /proc/net/tcp (Fedora, Linux 7.3.4, trailing
// spaces removed), of a namespace with one listener and one connection:
// another listener was added before the read that found the table's end.
const repeatedTable = `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 0100007F:AA7F 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 19273960 1 00000000dabdac98 100 0 0 10 0
   1: 0100007F:AA7F 0100007F:C9EC 01 00000000:00000000 02:000005C7 00000000     0        0 19273962 2 000000008143cacc 20 0 0 10 -1
   2: 0100007F:C9EC 0100007F:AA7F 01 00000000:00000000 02:000005C7 00000000     0        0 19273961 3 00000000e455e446 20 0 0 10 -1
   3: 0100007F:C9EC 0100007F:AA7F 01 00000000:00000000 02:000005C7 00000000     0        0 19273961 3 00000000e455e446 20 0 0 10 -1
`

// TestRepeatedRowCaptured: the client whose end the kernel listed twice
// is found.
func TestRepeatedRowCaptured(t *testing.T) {
	f, q := repeatHost(t)
	f.socket(40, 5, "19273961")
	f.net(10, "tcp", repeatedTable)
	q.Local, q.Remote = netip.MustParseAddrPort("127.0.0.1:43647"), netip.MustParseAddrPort("127.0.0.1:51692")
	wantPeer(t, f, q, 40)
}

// TestSameEndsStayAmbiguous: rows that differ in anything but their
// position are not shown to be one socket. Neither are two without an
// inode, which nothing tells apart.
func TestSameEndsStayAmbiguous(t *testing.T) {
	a := clientRow("01", "444")
	otherUser := a
	otherUser.uid = 7
	cases := []struct {
		name   string
		v4, v6 []sockRow
	}{
		{"two inodes", []sockRow{a, clientRow("01", "445")}, nil},
		{"two inodes, the first one repeated", []sockRow{a, clientRow("01", "445"), a}, nil},
		{"two inodes, the second one repeated", []sockRow{a, a, clientRow("01", "445")}, nil},
		{"two inodes, the second one repeated last", []sockRow{clientRow("01", "445"), a, a}, nil},
		{"two states", []sockRow{a, clientRow("08", "444")}, nil},
		{"two users", []sockRow{a, otherUser}, nil},
		{"IPv4 and IPv4-mapped", []sockRow{a}, []sockRow{a}},
		{"IPv4 and IPv4-mapped, two inodes", []sockRow{a}, []sockRow{clientRow("01", "445")}},
		{"TIME_WAIT twice", []sockRow{clientRow("06", "0"), clientRow("06", "0")}, nil},
		{"TIME_WAIT and established", []sockRow{clientRow("06", "0"), a}, nil},
		{"established and request", []sockRow{a, clientRow("03", "0")}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, q := repeatHost(t)
			f.table(10, "tcp", c.v4...)
			f.table(10, "tcp6", c.v6...)
			wantNoPeer(t, f, q, ErrPeerAmbiguous)
			q.Inbound = false
			wantNoPeer(t, f, q, ErrPeerAmbiguous)
		})
	}
}

// TestSameEndsInTwoNamespaces: one round keeps equal ends in two network
// namespaces apart, whether or not their rows look the same.
func TestSameEndsInTwoNamespaces(t *testing.T) {
	for _, inode := range []string{"444", "446"} {
		f, q := repeatHost(t)
		f.proc(11, 11, 1, 'S', 110, "/usr/bin/a2")
		f.netns(11, 2)
		f.proc(41, 41, 1, 'S', 410, "/usr/bin/client")
		f.socket(41, 3, "446")
		f.table(10, "tcp", clientRow("01", "444"))
		f.table(11, "tcp", clientRow("01", inode))
		there := q
		there.PID, there.StartNS, there.NetNS = 11, 110*tickNS, 2
		want := map[string][]uint32{"444": {40}, "446": {41}}[inode]
		res := NewPeerResolver(f.fs(), bootClock).Resolve([]PeerQuery{q, there})
		if !slices.Equal(holderPIDs(res[0].Holders), []uint32{40}) || !slices.Equal(holderPIDs(res[1].Holders), want) {
			t.Fatalf("inode %s there: %+v; want pid 40 here, %v there", inode, res, want)
		}
	}
}

// TestAmbiguousNotRemembered: an ambiguous lookup says nothing about the
// next one, even of the same connection.
func TestAmbiguousNotRemembered(t *testing.T) {
	for _, other := range []sockRow{clientRow("01", "445"), clientRow("08", "444"), clientRow("06", "0")} {
		f, q := repeatHost(t)
		r := NewPeerResolver(f.fs(), bootClock)
		f.table(10, "tcp", clientRow("01", "444"), other)
		if res := r.Resolve([]PeerQuery{q}); !errors.Is(res[0].Err, ErrPeerAmbiguous) {
			t.Fatalf("beside %+v: %+v, want ErrPeerAmbiguous", other, res[0])
		}
		f.table(10, "tcp", clientRow("01", "444"))
		wantResolved(t, r, q, 1, 40)
	}
}

// TestMissingRowNotRemembered: a live connection whose other end a read
// left out leads to nobody, and that says nothing about the next lookup.
func TestMissingRowNotRemembered(t *testing.T) {
	for inbound, want := range map[bool]error{true: ErrPeerGone, false: ErrPeerUnproven} {
		f, q := repeatHost(t)
		q.Inbound = inbound
		r := NewPeerResolver(f.fs(), bootClock)
		own := sockRow{repeatServer, repeatClient, "01", "900", 0}
		f.table(10, "tcp", own)
		if res := r.Resolve([]PeerQuery{q}); !errors.Is(res[0].Err, want) {
			t.Fatalf("inbound %v: %+v, want %v", inbound, res[0], want)
		}
		f.table(10, "tcp", own, clientRow("01", "444"))
		wantResolved(t, r, q, 1, 40)
	}
}
