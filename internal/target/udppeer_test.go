package target

import (
	"net/netip"
	"testing"
)

// UDP peers (decision #56): a traced socket X with its end L, and the
// remote end R one of its datagram records names.

// TestUDPSockets: both UDP tables are read, IPv6's with its dual-stack
// rows, whose mapped addresses are unmapped; a header and a row of the
// kernel's own (inode 0) are kept apart as the TCP tables' are.
func TestUDPSockets(t *testing.T) {
	f := newFakeProc(t)
	f.table(10, "udp",
		sockRow{"127.0.0.1:53", "0.0.0.0:0", "07", "111", 0},
		sockRow{"127.0.0.1:40000", "127.0.0.1:53", "01", "112", 1000})
	f.table(10, "udp6",
		sockRow{"[::]:5353", "[::]:0", "07", "113", 0},
		sockRow{"127.0.0.1:40001", "127.0.0.1:53", "01", "114", 0},
		sockRow{"[::]:4789", "[::]:0", "07", "0", 0})
	got, err := f.fs().udpSockets(10)
	if err != nil {
		t.Fatal(err)
	}
	want := []tcpSocket{
		{netip.MustParseAddrPort("127.0.0.1:53"), netip.MustParseAddrPort("0.0.0.0:0"), "07", "0", "111", false},
		{netip.MustParseAddrPort("127.0.0.1:40000"), netip.MustParseAddrPort("127.0.0.1:53"), "01", "1000", "112", false},
		{netip.MustParseAddrPort("[::]:5353"), netip.MustParseAddrPort("[::]:0"), "07", "0", "113", true},
		{netip.MustParseAddrPort("127.0.0.1:40001"), netip.MustParseAddrPort("127.0.0.1:53"), "01", "0", "114", true},
		{netip.MustParseAddrPort("[::]:4789"), netip.MustParseAddrPort("[::]:0"), "07", "0", "0", true},
	}
	if len(got) != len(want) {
		t.Fatalf("udpSockets = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
