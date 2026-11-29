package target

import (
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"
)

// resolverHost is peerHost with its resolver, whose clock the test moves.
// Server 20 listens on 8080 with inode 111.
func resolverHost(t *testing.T) (fakeProc, *PeerResolver, *time.Time) {
	f := peerHost(t)
	f.table(10, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0})
	now := time.Unix(1000, 0)
	r := NewPeerResolver(f.fs())
	r.now = func() time.Time { return now }
	return f, r, &now
}

func (f fakeProc) exit(pid uint32) {
	f.t.Helper()
	if err := os.RemoveAll(filepath.Join(f.root, strconv.Itoa(int(pid)))); err != nil {
		f.t.Fatal(err)
	}
}

func wantResolved(t *testing.T, r *PeerResolver, q PeerQuery, scans int, want ...uint32) {
	t.Helper()
	before := r.scans
	res := r.Resolve([]PeerQuery{q})
	if len(res) != 1 || res[0].Query != q || res[0].Err != nil || !slices.Equal(holderPIDs(res[0].Holders), want) {
		t.Fatalf("Resolve(%+v) = %+v, want pids %v", q, res, want)
	}
	if got := r.scans - before; got != scans {
		t.Fatalf("Resolve(%+v) took %d scans, want %d", q, got, scans)
	}
}

// TestResolverRepeatIsCheap: a known listener's holders are checked, not
// searched for; a server restarted on the same port, with the same
// socket (handed over by systemd) or a new one, is found.
func TestResolverRepeatIsCheap(t *testing.T) {
	f, r, _ := resolverHost(t)
	q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	wantResolved(t, r, q, 1, 20)
	for port := uint16(40001); port < 40010; port++ {
		q.Local = netip.AddrPortFrom(q.Local.Addr(), port)
		wantResolved(t, r, q, 0, 20)
	}
	f.exit(20)
	f.proc(21, 21, 1, 'S', 900, "/usr/bin/b")
	f.socket(21, 5, "111")
	wantResolved(t, r, q, 1, 21)
	f.exit(21)
	f.proc(21, 21, 1, 'S', 950, "/usr/bin/b") // the same pid again
	f.socket(21, 5, "222")
	f.table(10, "tcp", sockRow{"0.0.0.0:8080", "0.0.0.0:0", "0A", "222", 0})
	wantResolved(t, r, q, 1, 21)
}

// TestResolverOneScanPerRound: many clients of one server are found in
// one scan, and a known client's new connection in none.
func TestResolverOneScanPerRound(t *testing.T) {
	f, r, _ := resolverHost(t)
	rows := []sockRow{{"0.0.0.0:8080", "0.0.0.0:0", "0A", "111", 0}}
	var qs []PeerQuery
	for i := range 20 {
		pid := uint32(100 + i)
		inode, client := strconv.Itoa(1000+i), "127.0.0.1:"+strconv.Itoa(40000+i)
		f.proc(pid, pid, 1, 'S', 400, "/usr/bin/client")
		f.socket(pid, 3, inode)
		rows = append(rows, sockRow{client, "127.0.0.1:8080", "01", inode, 0})
		q := outbound("127.0.0.1:8080", client)
		q.Inbound = true
		qs = append(qs, q)
	}
	f.table(10, "tcp", rows...)
	for i, res := range r.Resolve(qs) {
		if res.Err != nil || !slices.Equal(holderPIDs(res.Holders), []uint32{uint32(100 + i)}) {
			t.Fatalf("client %d: %+v", i, res)
		}
	}
	if r.scans != 1 {
		t.Fatalf("%d scans for 20 clients, want 1", r.scans)
	}
	f.socket(105, 4, "5000")
	f.table(10, "tcp", append(rows, sockRow{"127.0.0.1:50000", "127.0.0.1:8080", "01", "5000", 0})...)
	q := outbound("127.0.0.1:8080", "127.0.0.1:50000")
	q.Inbound = true
	wantResolved(t, r, q, 0, 105)
}

// TestResolverUnheld: a socket without a holder is not searched for at
// every connect, but again after unheldFor: its service may have
// started. A remote peer never causes a scan.
func TestResolverUnheld(t *testing.T) {
	f, r, now := resolverHost(t)
	f.exit(20)
	q := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	for range 5 {
		if res := r.Resolve([]PeerQuery{q}); !errors.Is(res[0].Err, ErrPeerGone) {
			t.Fatalf("%+v, want ErrPeerGone", res[0])
		}
	}
	if r.scans != 1 {
		t.Fatalf("%d scans for a socket nobody holds, want 1", r.scans)
	}
	f.proc(1, 1, 0, 'S', 1, "/usr/lib/systemd/systemd")
	f.socket(1, 40, "111")
	*now = now.Add(unheldFor)
	if res := r.Resolve([]PeerQuery{q}); !errors.Is(res[0].Err, ErrManagerOnly) {
		t.Fatalf("%+v, want ErrManagerOnly", res[0])
	}
	f.proc(22, 22, 1, 'S', 900, "/usr/bin/svc")
	f.socket(22, 3, "111")
	*now = now.Add(unheldFor)
	wantResolved(t, r, q, 1, 22)

	before := r.scans
	if res := r.Resolve([]PeerQuery{outbound("10.0.0.5:1", "10.0.0.9:8080")}); !errors.Is(res[0].Err, ErrPeerRemote) {
		t.Fatalf("%+v, want ErrPeerRemote", res[0])
	}
	if r.scans != before {
		t.Fatal("a remote peer caused a scan")
	}
}

// TestResolverNamespaces: each connection is judged in its own process's
// namespace, also in one round, even if one of them has exited.
func TestResolverNamespaces(t *testing.T) {
	f, r, _ := resolverHost(t)
	f.proc(11, 11, 1, 'S', 100, "/usr/bin/a")
	for pid, ns := range map[int]string{10: "net:[1]", 11: "net:[2]"} {
		dir := filepath.Join(f.root, strconv.Itoa(pid), "ns")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(ns, filepath.Join(dir, "net")); err != nil {
			t.Fatal(err)
		}
	}
	f.table(11, "tcp") // nothing listens on 8080 there
	here := outbound("127.0.0.1:40000", "127.0.0.1:8080")
	there, gone := here, here
	there.PID, gone.PID = 11, 12
	res := r.Resolve([]PeerQuery{gone, there, here})
	if !errors.Is(res[0].Err, ErrPeerGone) || !errors.Is(res[1].Err, ErrPeerGone) ||
		!slices.Equal(holderPIDs(res[2].Holders), []uint32{20}) {
		t.Fatalf("exited, other namespace, own: %+v; want gone, gone, pid 20", res)
	}
}

// TestIsTransport: the controller's transport tools, which neither expand
// nor a following session takes on.
func TestIsTransport(t *testing.T) {
	for comm, want := range map[string]bool{"sshd": true, "sshd-session": true, "rsync": true,
		"ssh": true, "scp": true, "sftp-server": true, "java": false, "": false} {
		if IsTransport(comm) != want {
			t.Errorf("IsTransport(%q) = %v", comm, !want)
		}
	}
}
