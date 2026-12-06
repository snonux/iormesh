package internal_test

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"

	ibpf "git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/types"
)

// What one seeding pass costs (task mq4): bpf.Tracer.SeedSockets walks every
// task of the tracer's PID namespace once and every open file of them twice
// (the activation pass, the listener pass and the socket pass), and seeds
// the sockets of the targets. Root only; listed in gatecmd.RootBPFTests.

// startSocketHolder starts a process of the test's own, a sleep, that holds
// n connected loopback TCP connections, both ends of each: 2n sockets. The
// test's own copies are closed, so the sockets are the child's alone.
//
// The child gets the test's raised open-file limit (raiseFileLimit): Go
// gives a child the soft limit the test started with, and under 1024, the
// default of a root shell on el9, a sleep handed 4000 files was gone
// half a second after its start, holding nothing (task vq4; the laptop's
// sudo gives 524288). The holder is checked to hold its 2n sockets.
func startSocketHolder(t *testing.T, n int) uint32 {
	t.Helper()
	raiseFileLimit(t)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	var files []*os.File
	defer func() {
		for _, f := range files {
			_ = f.Close()
		}
	}()
	for range n {
		files = append(files, connFiles(t, ln)...)
	}
	cmd := exec.Command("sleep", "600")
	cmd.ExtraFiles = files
	if err := cmd.Start(); err != nil {
		t.Fatalf("start holder: %v", err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	if held := heldSockets(t, cmd.Process.Pid); held != 2*n {
		t.Fatalf("the holder %d holds %d sockets, want %d", cmd.Process.Pid, held, 2*n)
	}
	return uint32(cmd.Process.Pid)
}

// raiseFileLimit sets the soft open-file limit to the hard one. Setting it
// through syscall.Setrlimit also makes Go give children this limit instead
// of the one the test started with.
func raiseFileLimit(t *testing.T) {
	t.Helper()
	var lim syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
		t.Fatal(err)
	}
	lim.Cur = lim.Max
	if err := syscall.Setrlimit(syscall.RLIMIT_NOFILE, &lim); err != nil {
		t.Fatal(err)
	}
}

// heldSockets counts the sockets in pid's file table.
func heldSockets(t *testing.T, pid int) int {
	t.Helper()
	dir := fmt.Sprintf("/proc/%d/fd", pid)
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("the holder's files: %v", err)
	}
	n := 0
	for _, e := range ents {
		if l, err := os.Readlink(filepath.Join(dir, e.Name())); err == nil && strings.HasPrefix(l, "socket:") {
			n++
		}
	}
	return n
}

// connFiles connects to ln once and returns both ends as files; the
// connections themselves are closed, as the files are dups.
func connFiles(t *testing.T, ln net.Listener) []*os.File {
	t.Helper()
	c, err := net.Dial("tcp4", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	s, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	cf, err := c.(*net.TCPConn).File()
	if err != nil {
		t.Fatal(err)
	}
	sf, err := s.(*net.TCPConn).File()
	if err != nil {
		t.Fatal(err)
	}
	return []*os.File{cf, sf}
}

// TestSeedPassCost measures one seeding pass with n connections of a
// target open (2n sockets): the first pass seeds them all, the later ones
// find them registered and seed nothing, so they cost the walk alone. It
// checks that the first pass seeded 2n sockets, and logs the times.
func TestSeedPassCost(t *testing.T) {
	requireRoot(t)
	for _, n := range []int{0, 500, 2000} {
		pid := startSocketHolder(t, n)
		tr := openSeqTracer(t, pid, false)
		log := collectRecords(tr)
		first := timeSeed(t, tr.SeedSockets)
		var later []time.Duration
		for range 5 {
			later = append(later, timeSeed(t, tr.SeedSockets))
		}
		time.Sleep(300 * time.Millisecond)
		close(log.stop)
		<-log.done
		seeded := 0
		for _, r := range log.recs {
			if e, ok := r.(*types.TcpStateEvent); ok && e.Pid == pid &&
				(e.Oldstate == types.TCP_STATE_INITIAL_CLIENT || e.Oldstate == types.TCP_STATE_INITIAL_SERVER) {
				seeded++
			}
		}
		t.Logf("n=%d connections: first pass %v (seeded %d sockets), later passes %v", n, first, seeded, later)
		if seeded != 2*n {
			t.Errorf("n=%d: %d sockets seeded, want %d", n, seeded, 2*n)
		}
		_ = tr.Close()
	}
}

// timeSeed times one call of seed.
func timeSeed(t *testing.T, seed func() error) time.Duration {
	t.Helper()
	start := time.Now()
	if err := seed(); err != nil {
		t.Fatalf("seed sockets: %v", err)
	}
	return time.Since(start)
}

// moduleLinks reads the length of the libbpfgo module's list of links, the
// list AttachIter appends to and Destroy never shrinks (task vt4). Both
// fields are unexported, so the test reads them through reflect and unsafe;
// a libbpfgo that renames them fails the test loudly, it does not pass it.
func moduleLinks(t *testing.T, tr *ibpf.Tracer) int {
	t.Helper()
	mod := reflect.ValueOf(tr).Elem().FieldByName("module")
	if !mod.IsValid() || mod.IsNil() {
		t.Fatal("the tracer has no module field")
	}
	links := mod.Elem().FieldByName("links")
	if !links.IsValid() {
		t.Fatal("the libbpfgo module has no links field")
	}
	return links.Len()
}

// TestSeedKeepsLinksBounded runs many seedings and activation passes and
// checks that the module's link list stays where the first seeding left
// it: a pass reuses its iterator's link instead of attaching a new one.
func TestSeedKeepsLinksBounded(t *testing.T) {
	requireRoot(t)
	tr := openSeqTracer(t, uint32(os.Getpid()), false)
	defer func() { _ = tr.Close() }()
	if err := tr.SeedSockets(); err != nil {
		t.Fatal(err)
	}
	before := moduleLinks(t, tr)
	for range 20 {
		if err := tr.SeedSockets(); err != nil {
			t.Fatal(err)
		}
		if err := tr.ActivationPassFor(0); err != nil {
			t.Fatal(err)
		}
	}
	if after := moduleLinks(t, tr); after != before {
		t.Errorf("module links grew from %d to %d over 20 seedings and 20 activation passes", before, after)
	}
}
