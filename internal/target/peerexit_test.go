package target

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// A short-lived client that exits while the lookup reads its namespace
// through it (task st4). curl, forked by a traced shell for one HTTP call,
// connects and exits within milliseconds; the lookup of its connection
// starts on the finder's worker a moment later, reads the namespace
// through curl's /proc entry while curl still lives, and finds curl gone
// when it checks that entry again after the read. The connection must
// then be read through the traced ancestor in the same namespace, as for
// a client that was gone before the lookup began (TestPeerGoneChild).

// exitDuringRead makes pid's net/tcp a FIFO that serves rows once and,
// in that same read, takes away pid's stat and ns/net: the process has
// exited by the time the reader checks it again.
func (f fakeProc) exitDuringRead(pid uint32, rows ...sockRow) {
	f.t.Helper()
	dir := filepath.Join(f.root, strconv.Itoa(int(pid)))
	path := filepath.Join(dir, "net", "tcp")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := newFIFO(path); err != nil {
		f.t.Fatal(err)
	}
	text := tableText(f.t, "tcp", rows...)
	served := make(chan struct{})
	go func() {
		defer close(served)
		w, err := os.OpenFile(path, os.O_WRONLY, 0) // waits for the reader
		if err != nil {
			return
		}
		_, _ = w.WriteString(text)
		_ = os.Remove(filepath.Join(dir, "stat"))
		_ = os.Remove(filepath.Join(dir, "ns", "net"))
		_ = w.Close()
	}()
	f.t.Cleanup(func() {
		// Opening a FIFO for reading and writing never blocks on Linux; it
		// ends the writer's wait if nothing read the table.
		if h, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
			<-served
			_ = h.Close()
		}
	})
}

// TestPeerClientExitsDuringRead: pid 12, a child of the traced pid 10,
// connected to the listener on 8080 and exits while its table is read.
// The lookup reads the namespace again through pid 10 and names the
// listener's holder, pid 20. Fails on the code before task st4, which
// answered ErrPeerGone: the connection that revealed the server was lost,
// with no line, and the server was not followed.
func TestPeerClientExitsDuringRead(t *testing.T) {
	for _, addr := range []string{"127.0.0.1", "10.0.0.5"} {
		t.Run(addr, func(t *testing.T) {
			src, dst := addr+":40000", addr+":8080"
			f := peerHost(t)
			listener := sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0}
			f.table(10, "tcp", listener)
			f.proc(12, 12, 10, 'S', 120, "/usr/bin/curl")
			f.netns(12, hostNS)
			f.net(12, "fib_trie", fibTrie("10.0.0.5"))
			f.exitDuringRead(12, listener)
			q := outbound(src, dst)
			q.PID, q.StartNS, q.Kin = 12, 120*tickNS, [maxKin]Holder{{PID: 10, StartNS: 100 * tickNS}}
			wantPeer(t, f, q, 20)
		})
	}
}

// TestPeerClientExitsNoKin: without a traced ancestor in the namespace,
// the read whose process went proves nothing, and the lookup names
// nobody: it never reads through a process it was not given. The loss is
// named ErrPeerViewLost, so the session can count it (task 2u4).
func TestPeerClientExitsNoKin(t *testing.T) {
	f := peerHost(t)
	listener := sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0}
	f.table(10, "tcp", listener)
	f.proc(12, 12, 10, 'S', 120, "/usr/bin/curl")
	f.netns(12, hostNS)
	f.exitDuringRead(12, listener)
	q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	q.PID, q.StartNS = 12, 120*tickNS
	wantNoPeer(t, f, q, ErrPeerViewLost)
}

// exitsAfterScan gives pid 12, a traced client with no traced ancestor, a
// readable table with the listener on 8080, and takes its stat and ns/net
// away after the resolver's scan of the fd tables: the client exits
// between the lookup's first read and the read that confirms it.
func exitsAfterScan(t *testing.T) (*PeerResolver, PeerQuery) {
	t.Helper()
	f, r, _ := resolverHost(t)
	f.proc(12, 12, 10, 'S', 120, "/usr/bin/curl")
	f.netns(12, hostNS)
	f.table(12, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0})
	dir := filepath.Join(f.root, "12")
	r.onScan = func() {
		_ = os.Remove(filepath.Join(dir, "stat"))
		_ = os.Remove(filepath.Join(dir, "ns", "net"))
	}
	q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	q.PID, q.StartNS = 12, 120*tickNS
	return r, q
}

// TestPeerClientExitsBeforeConfirm: the client's table was read, its
// peer's socket found and searched for, and the client exits before the
// second read that must confirm the first (decision #49). That is the
// likelier moment for a short-lived client, since the scan of all fd
// tables lies between the two reads. The peer that was found is thrown
// away, so the lookup is as lost as one whose process went during the
// first read: ErrPeerViewLost, in the last pass too (task iu4). Fails on
// the code before it, which answered a plain ErrPeerGone: the confirming
// read dropped its error, and the pass after it saw no process at all.
func TestPeerClientExitsBeforeConfirm(t *testing.T) {
	r, q := exitsAfterScan(t)
	res := r.Resolve([]PeerQuery{q})[0]
	if !errors.Is(res.Err, ErrPeerViewLost) || !errors.Is(res.Err, ErrPeerGone) || len(res.Holders) != 0 {
		t.Fatalf("scans=%d holders=%v err=%v; want ErrPeerViewLost, which is an ErrPeerGone",
			r.scans, res.Holders, res.Err)
	}
}

// TestPeerClientExitsBeforeLastConfirm: the same in the round's last pass,
// which has no pass after it to read again: the peer's live socket changed
// under the first pass's scan (as in TestPeerNotLostIsSilent, which alone
// is no loss), and the client exits under the second one's.
func TestPeerClientExitsBeforeLastConfirm(t *testing.T) {
	r, q := exitsAfterScan(t)
	exit := r.onScan
	r.onScan = func() {
		if r.scans == resolveTries {
			exit()
			return
		}
		dir := filepath.Join(r.p.Root, "12", "net")
		text := tableText(t, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "112", 0})
		if err := os.WriteFile(filepath.Join(dir, "tcp"), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	res := r.Resolve([]PeerQuery{q})[0]
	if r.scans != resolveTries || !errors.Is(res.Err, ErrPeerViewLost) || len(res.Holders) != 0 {
		t.Fatalf("scans=%d holders=%v err=%v; want %d scans and ErrPeerViewLost",
			r.scans, res.Holders, res.Err, resolveTries)
	}
}

// TestPeerNotLostIsSilent is the other side of ErrPeerViewLost: a lookup
// that never read through a process, or that read through one that lives
// on, lost nothing to an exit and stays a plain ErrPeerGone, which the
// session does not count.
func TestPeerNotLostIsSilent(t *testing.T) {
	src, dst := "127.0.0.1:40000", "127.0.0.1:8080"
	listener := sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0}
	cases := map[string]func(t *testing.T) (*PeerResolver, PeerQuery){
		"the client exited before the lookup began": func(t *testing.T) (*PeerResolver, PeerQuery) {
			_, r, _ := resolverHost(t)
			q := outbound(src, dst)
			q.PID, q.StartNS = 12, 120*tickNS
			return r, q
		},
		"nobody holds the peer's socket": func(t *testing.T) (*PeerResolver, PeerQuery) {
			f, r, _ := resolverHost(t)
			f.table(10, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "999", 0})
			return r, outbound(src, dst)
		},
		"the peer's socket keeps changing": func(t *testing.T) (*PeerResolver, PeerQuery) {
			f, r, _ := resolverHost(t)
			n := 113
			r.onScan = func() {
				n++
				f.socket(20, n, strconv.Itoa(n))
				f.table(10, "tcp", listener, sockRow{dst, src, "01", strconv.Itoa(n), 0})
			}
			f.table(10, "tcp", listener, sockRow{dst, src, "01", "113", 0})
			return r, outbound(src, dst)
		},
	}
	for name, host := range cases {
		t.Run(name, func(t *testing.T) {
			r, q := host(t)
			res := r.Resolve([]PeerQuery{q})[0]
			if !errors.Is(res.Err, ErrPeerGone) || errors.Is(res.Err, ErrPeerViewLost) || len(res.Holders) != 0 {
				t.Fatalf("holders=%v err=%v; want a plain ErrPeerGone", res.Holders, res.Err)
			}
		})
	}
}
