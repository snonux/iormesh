package target

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"syscall"
	"testing"
)

// Rows that one read of a TCP table leaves out (task xr4, the amendment
// of decision #49). The kernel resumes each read call of /proc/net/tcp at
// a hash bucket and an offset within it; a socket removed before that
// offset meanwhile makes it skip the row of one that stays. A read that
// leaves out both ends of a live connection makes it look closed, and a
// closed outbound connection leads to its listener.

// listener8080 is resolverHost's listener, held by pid 20.
var listener8080 = sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0}

// tableReads makes pid's net/<name> a FIFO whose n-th read gets
// tables[n-1], and every read past the last table the last one. The
// resolver opens the file anew for each read, so a FIFO gives each read
// its own table and counts the reads, with no hook in the code under
// test. It returns how many reads were served so far.
func (f fakeProc) tableReads(pid uint32, name string, tables ...[]sockRow) func() int {
	f.t.Helper()
	dir := filepath.Join(f.root, strconv.Itoa(int(pid)), "net")
	path := filepath.Join(dir, name)
	texts := make([]string, len(tables))
	for i, rows := range tables {
		texts[i] = tableText(f.t, name, rows...)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := newFIFO(path); err != nil {
		f.t.Fatal(err)
	}
	var served atomic.Int64
	done, exited := make(chan struct{}), make(chan struct{})
	go serveReads(path, texts, &served, done, exited)
	f.t.Cleanup(func() {
		close(done)
		// Opening a FIFO for reading and writing never blocks on Linux, and
		// it ends the writer's wait for a reader.
		if h, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
			<-exited
			_ = h.Close()
		}
	})
	return func() int { return int(served.Load()) }
}

// serveReads gives each reader of path one of texts, in their order, until
// done is closed.
func serveReads(path string, texts []string, served *atomic.Int64, done, exited chan struct{}) {
	defer close(exited)
	for i := 0; ; i++ {
		w, err := os.OpenFile(path, os.O_WRONLY, 0) // waits for a reader
		if err != nil {
			return
		}
		select {
		case <-done:
			_ = w.Close()
			return
		default:
		}
		served.Add(1)
		_, _ = w.WriteString(texts[min(i, len(texts)-1)])
		// The next read must open a new FIFO, not share this writer. Its
		// reader sees the end only once w is closed, after the rename.
		err = newFIFO(path)
		_ = w.Close()
		if err != nil {
			return
		}
	}
}

// newFIFO puts a new FIFO at path, in one step.
func newFIFO(path string) error {
	next := path + ".next"
	if err := syscall.Mkfifo(next, 0o644); err != nil {
		return err
	}
	return os.Rename(next, path)
}

// forkedHost is resolverHost with pid 21, a child the server forked for
// the connection src to dst, which holds its accepted end (inode 114).
// live is the namespace's table while that connection lives.
func forkedHost(t *testing.T, src, dst string) (f fakeProc, r *PeerResolver, live []sockRow) {
	f, r, _ = resolverHost(t)
	f.proc(21, 21, 20, 'S', 210, "/usr/bin/b")
	f.socket(21, 7, "114")
	return f, r, []sockRow{listener8080, {src, dst, "01", "900", 0}, {dst, src, "01", "114", 0}}
}

// TestMissingRowsCachedListener (case 1 of task xr4): a live connection
// whose two rows one read left out looks closed. Its listener's holders,
// remembered from an earlier connection, must not be taken on that one
// read: the child that holds the connection is the peer. Over loopback
// and over one address at both ends, where a closed connection leads to
// the listener. Fails on the code before xr4, which names pid 20.
func TestMissingRowsCachedListener(t *testing.T) {
	for _, c := range []struct{ src, dst, earlier string }{
		{"127.0.0.1:40000", "127.0.0.1:8080", "127.0.0.1:40001"},
		{"10.0.0.5:40000", "10.0.0.5:8080", "10.0.0.5:40001"},
	} {
		t.Run(c.dst, func(t *testing.T) {
			f, r, live := forkedHost(t, c.src, c.dst)
			wantResolved(t, r, outbound(c.earlier, c.dst), 1, 20) // closed: remembered
			reads := f.tableReads(10, "tcp", []sockRow{listener8080}, live)
			wantResolved(t, r, outbound(c.src, c.dst), 1, 21)
			if n := reads(); n > 2*resolveTries {
				t.Fatalf("%d reads of the table, want at most %d", n, 2*resolveTries)
			}
		})
	}
}

// TestCachedListenerReadTwice: a remembered listener's holders answer a
// connection that two reads show closed, without a search, at the cost
// of the second read. Fails on the code before task xr4, which reads
// once.
func TestCachedListenerReadTwice(t *testing.T) {
	f, r, _ := resolverHost(t)
	wantResolved(t, r, outbound("127.0.0.1:40001", "127.0.0.1:8080"), 1, 20)
	reads := f.tableReads(10, "tcp", []sockRow{listener8080})
	wantResolved(t, r, outbound("127.0.0.1:40000", "127.0.0.1:8080"), 0, 20)
	if n := reads(); n != 2 {
		t.Fatalf("%d reads of the table, want 2", n)
	}
}

// TestMissingRowsFirstLookup: a listener that is not remembered is read
// again after the search for its holders. That read shows the live
// connection, and the child is found. (Passes on the code before task
// xr4: the control of TestMissingRowsCachedListener.)
func TestMissingRowsFirstLookup(t *testing.T) {
	const src, dst = "127.0.0.1:40000", "127.0.0.1:8080"
	f, r, live := forkedHost(t, src, dst)
	f.tableReads(10, "tcp", []sockRow{listener8080}, live)
	wantResolved(t, r, outbound(src, dst), 2, 21)
}

// TestMissingListenerRow: a read that leaves out the IPv4 listener's row
// makes another user's IPv6-only listener on the port the best one left.
// Remembered from an IPv6 connection, its holder must not be taken on
// that read: pid 20 is the peer. Fails on the code before task xr4,
// which names pid 30.
func TestMissingListenerRow(t *testing.T) {
	f, r, _ := resolverHost(t)
	v4 := sockRow{"127.0.0.1:8080", "0.0.0.0:0", "0A", "111", 0}
	f.proc(30, 30, 1, 'S', 300, "/usr/bin/c")
	f.socket(30, 5, "222")
	f.table(10, "tcp", v4)
	f.table(10, "tcp6", sockRow{"[::]:8080", "[::]:0", "0A", "222", 7})
	wantResolved(t, r, outbound("[::1]:40001", "[::1]:8080"), 1, 30)
	f.tableReads(10, "tcp", nil, []sockRow{v4})
	wantResolved(t, r, outbound("127.0.0.1:40000", "127.0.0.1:8080"), 1, 20)
}

// TestMissingMirrorHidesConflict (case 2): a read that leaves out one of
// two live sockets with the mirrored ends (in two VRFs, say) shows one.
// The read after the search shows both, and nobody is followed. (Passes
// on the code before task xr4.)
func TestMissingMirrorHidesConflict(t *testing.T) {
	const src, dst = "127.0.0.1:40000", "127.0.0.1:8080"
	f, r, live := forkedHost(t, src, dst)
	f.proc(22, 22, 1, 'S', 220, "/usr/bin/b")
	f.socket(22, 3, "115")
	both := append(slices.Clone(live), sockRow{dst, src, "01", "115", 0})
	f.tableReads(10, "tcp", live, both)
	res := r.Resolve([]PeerQuery{outbound(src, dst)})
	if !errors.Is(res[0].Err, ErrPeerAmbiguous) || len(res[0].Holders) != 0 {
		t.Fatalf("%+v, want ErrPeerAmbiguous", res[0])
	}
}

// TestMissingMirrorReadAgain (cases 3 and 4): a live connection over
// loopback (IPv4 and IPv6), or with one address at both ends, whose own
// end a read lists as established, and whose other end it leaves out, is
// read again within the round, and its peer is found in both directions.
// Fails on the code before task xr4: ErrPeerGone inbound, ErrPeerUnproven
// outbound.
func TestMissingMirrorReadAgain(t *testing.T) {
	for _, c := range []struct{ local, remote, table string }{
		{repeatServer, repeatClient, "tcp"},
		{"10.0.0.5:8080", "10.0.0.5:40000", "tcp"},
		{"[::1]:8080", "[::1]:40000", "tcp6"},
	} {
		for _, inbound := range []bool{true, false} {
			t.Run(fmt.Sprint(c.local, " inbound ", inbound), func(t *testing.T) {
				f, q := repeatHost(t)
				q.Local, q.Remote = netip.MustParseAddrPort(c.local), netip.MustParseAddrPort(c.remote)
				q.Inbound = inbound
				own := sockRow{c.local, c.remote, "01", "900", 0}
				peer := sockRow{c.remote, c.local, "01", "444", 0}
				f.tableReads(10, c.table, []sockRow{own}, []sockRow{own, peer})
				wantResolved(t, NewPeerResolver(f.fs(), bootClock), q, 1, 40)
			})
		}
	}
}

// TestMissingMirrorReadBounded: one that every read shows so is read once
// more per pass of the round, never searched, and keeps its reason, the
// plain error that callers compare: the client is gone inbound, the peer
// not proven outbound. Fails on the code before task xr4, which reads
// once.
func TestMissingMirrorReadBounded(t *testing.T) {
	for inbound, want := range map[bool]error{true: ErrPeerGone, false: ErrPeerUnproven} {
		f, q := repeatHost(t)
		q.Inbound = inbound
		reads := f.tableReads(10, "tcp", []sockRow{{repeatServer, repeatClient, "01", "900", 0}})
		r := NewPeerResolver(f.fs(), bootClock)
		res := r.Resolve([]PeerQuery{q})
		if n := reads(); res[0].Err != want || r.scans != 0 || n != resolveTries {
			t.Fatalf("inbound %v: %+v after %d scans and %d reads; want %v after 0 scans and %d reads",
				inbound, res[0], r.scans, n, want, resolveTries)
		}
	}
}

// TestMissingRowNoReread: a read that is not shown to have left a row out
// is not repeated: a connection with neither end listed (closed), one
// whose own end is not established (closing), and one between two
// addresses of the namespace, whose other end NAT or a VRF may have put
// elsewhere. (Passes on the code before task xr4.)
func TestMissingRowNoReread(t *testing.T) {
	cases := []struct {
		name, local, remote, own string // own: the own end's state, "" for none
		inbound                  bool
		want                     error
	}{
		{"closed", "127.0.0.1:8080", "127.0.0.1:40000", "", true, ErrPeerGone},
		{"closing", "127.0.0.1:8080", "127.0.0.1:40000", "08", true, ErrPeerGone},
		{"two addresses, inbound", "10.0.0.5:8080", "10.0.0.7:40000", "01", true, ErrPeerGone},
		{"two addresses, outbound", "10.0.0.5:40000", "10.0.0.7:8080", "01", false, ErrPeerUnproven},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := peerHost(t)
			f.net(10, "fib_trie", fibTrie("10.0.0.5", "10.0.0.7"))
			var rows []sockRow
			if c.own != "" {
				rows = append(rows, sockRow{c.local, c.remote, c.own, "900", 0})
			}
			reads := f.tableReads(10, "tcp", rows)
			q := outbound(c.local, c.remote)
			q.Inbound = c.inbound
			res := NewPeerResolver(f.fs(), bootClock).Resolve([]PeerQuery{q})
			if n := reads(); !errors.Is(res[0].Err, c.want) || n != 1 {
				t.Fatalf("%+v after %d reads, want %v after 1", res[0], n, c.want)
			}
		})
	}
}

// TestMissingRowsReadsPerRound: however many connections of a namespace a
// round looks up, remembered listeners and reads again included, it reads
// the table through one process at most twice per pass, while that
// process stays (TestReadsPerProcess: when it does not).
func TestMissingRowsReadsPerRound(t *testing.T) {
	f, r, _ := resolverHost(t)
	wantResolved(t, r, outbound("127.0.0.1:39999", "127.0.0.1:8080"), 1, 20)
	rows := []sockRow{listener8080}
	var qs []PeerQuery
	for i := range 20 {
		client := netip.AddrPortFrom(netip.MustParseAddr("127.0.0.1"), uint16(40000+i)).String()
		qs = append(qs, outbound(client, "127.0.0.1:8080")) // closed: the listener
		in := outbound("127.0.0.1:9090", client)            // its client left out
		in.Inbound = true
		qs = append(qs, in)
		rows = append(rows, sockRow{"127.0.0.1:9090", client, "01", strconv.Itoa(2000 + i), 0})
	}
	reads := f.tableReads(10, "tcp", rows)
	r.Resolve(qs)
	if n := reads(); n > 2*resolveTries {
		t.Fatalf("%d reads of the table for %d connections, want at most %d", n, len(qs), 2*resolveTries)
	}
}

// TestReadsPerProcess: a namespace's view is read anew only when the
// process it was read through exited or left the namespace. Then a round
// reads the namespace through the next lookup's process, in the read
// after the search too: more than twice per pass for the namespace, but
// at most twice per pass through each process, so never more than twice
// per lookup per pass. Pid 10's lookup comes first; before pid 11's, pid
// 10 exits (its start time changes) or moves to another namespace.
func TestReadsPerProcess(t *testing.T) {
	for _, gone := range []string{"exited", "moved"} {
		t.Run(gone, func(t *testing.T) {
			f, r, _ := resolverHost(t)
			f.proc(11, 11, 1, 'S', 110, "/usr/bin/a2")
			f.netns(11, hostNS)
			first := f.tableReads(10, "tcp", []sockRow{listener8080})
			second := f.tableReads(11, "tcp", []sockRow{listener8080})
			q1, q2 := outbound("127.0.0.1:40000", "127.0.0.1:8080"), outbound("127.0.0.1:40001", "127.0.0.1:8080")
			q2.PID, q2.StartNS = 11, 110*tickNS
			steps := 0
			res := r.Round([]PeerQuery{q1, q2}, func() bool {
				if steps++; steps == 2 { // before q2's first read
					leave(f, gone)
				}
				return true
			})
			if !errors.Is(res[0].Err, ErrPeerGone) || len(res[1].Holders) != 1 || res[1].Holders[0].PID != 20 {
				t.Fatalf("%+v; want pid 10's lookup gone, pid 20 for pid 11's", res)
			}
			if n1, n2 := first(), second(); n1 != 1 || n2 != 2 {
				t.Fatalf("reads through pid 10: %d, through pid 11: %d; want 1 and 2", n1, n2)
			}
		})
	}
}

// leave makes pid 10 another process (a new start time) or moves it to
// network namespace 2.
func leave(f fakeProc, how string) {
	if how == "moved" {
		f.netns(10, 2)
		return
	}
	f.write(filepath.Join(f.root, "10"), "stat", "10 (a) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 999 0 0")
}
