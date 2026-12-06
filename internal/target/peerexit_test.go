package target

import (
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
