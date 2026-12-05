package cli

// A followed peer's line comes after its open sockets were seeded
// (decision #45), in a real session with the real tracer. Listed in
// gatecmd.RootCLITests; `mage bpfRootTest` runs it. Its processes and its
// network namespace are those of portowner_root_test.go.

import (
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/schema"
)

// TestFollowSeededBeforeLine: the session follows the client of its
// target. While it writes the client's line, it can do nothing else, and
// in that time the client exits. So its socket is gone for any seeding
// after the line, and its one initial snapshot shows that the seeding came
// before. Nothing here depends on how fast anything is: each side waits
// for the other.
func TestFollowSeededBeforeLine(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to load BPF programs (run `mage bpfRootTest`)")
	}
	if os.Getenv(portOwnerEnv) != "session" {
		runPortOwnerSession(t)
		return
	}
	if err := portOwnerNet(); err != nil {
		t.Fatal(err)
	}
	binary := copyOfSelf(t)
	owner, peer := startPortOwnerNode(t, binary), startPortOwnerNode(t, binary)
	owner.must(t, "listen")
	line := fmt.Sprintf("following pid %d (hop 1)", peer.pid)
	said, goOn := make(chan struct{}), make(chan struct{})
	var once sync.Once
	p := startPortOwnerTrace(t, func(text string) {
		if strings.Contains(text, line) {
			once.Do(func() {
				close(said)
				<-goOn
			})
		}
	})
	peer.must(t, "connect")
	select {
	case <-said:
	case err := <-p.done:
		t.Fatalf("the session ended before it said %q: %v", line, err)
	case <-time.After(portOwnerLimit / 2):
		t.Fatalf("the session has not said %q", line)
	}
	peer.stop() // it has exited and is reaped, so its socket is closed
	close(goOn)
	p.stop()
	if err := <-p.done; err != nil {
		t.Error(err)
	}
	if n := strings.Count(p.log.String(), line); n != 1 {
		t.Errorf("the session said %q %d times, want once", line, n)
	}
	wantOneSeeded(t, readEvents(t, p.dir), peer.pid)
}

// wantOneSeeded checks that the trace has exactly one initial snapshot of
// pid's connection to the port.
func wantOneSeeded(t *testing.T, events []schema.Event, pid uint32) {
	t.Helper()
	seeded := 0
	for _, e := range events {
		a := e.Args
		if e.PID == pid && e.Event == schema.KindTCPState && a.SockSnapshot != nil &&
			*a.SockSnapshot == schema.SockSnapshotInitialClient && a.RemotePort != nil && *a.RemotePort == portOwnerPort {
			seeded++
		}
	}
	if seeded != 1 {
		t.Errorf("the trace has %d initial snapshots of the connection of pid %d, want 1", seeded, pid)
	}
}
