package internal_test

import (
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"iormesh/internal/types"
)

// What one seeding pass costs (task mq4): bpf.Tracer.SeedSockets walks every
// task of the tracer's PID namespace once and every open file of them twice
// (the activation pass, the listener pass and the socket pass), and seeds
// the sockets of the targets. Root only; listed in gatecmd.RootBPFTests.

// startSocketHolder starts a process of the test's own, a sleep, that holds
// n connected loopback TCP connections, both ends of each: 2n sockets. The
// test's own copies are closed, so the sockets are the child's alone.
func startSocketHolder(t *testing.T, n int) uint32 {
	t.Helper()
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
	return uint32(cmd.Process.Pid)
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
