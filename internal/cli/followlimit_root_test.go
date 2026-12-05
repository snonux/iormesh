package cli

// The kernel's own count of refused children (follow_limit, decision #48)
// in a real session. Listed in gatecmd.RootCLITests; `mage bpfRootTest`
// runs it.

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/target"
)

// lineProcess is a process that reads commands from its stdin, which ends
// it when it closes, and may answer each with one line.
type lineProcess struct {
	cmd *exec.Cmd
	pid uint32
	in  io.WriteCloser
	out *bufio.Scanner
}

// startLineProcess starts cmd. It ends with the test at the latest, also
// with a killed test, as that closes its stdin.
func startLineProcess(t *testing.T, cmd *exec.Cmd) *lineProcess {
	t.Helper()
	in, err1 := cmd.StdinPipe()
	out, err2 := cmd.StdoutPipe()
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	p := &lineProcess{cmd: cmd, pid: uint32(cmd.Process.Pid), in: in, out: bufio.NewScanner(out)}
	t.Cleanup(p.stop)
	return p
}

// stop ends p and waits for it. A second call does nothing.
func (p *lineProcess) stop() {
	_ = p.in.Close()
	_ = p.cmd.Wait()
}

// TestFollowLimitRealCounter: in a real session, with the real tracer, the
// kernel's own count reaches the message while it runs and the summary at
// its end. follow_map has room for one process, which the test puts there
// itself, and that process forks three children. Neither it nor the target
// has a socket, so the session looks up no peer.
//
// openTracer is a variable, so only a test changes the room: there is no
// setting for it.
func TestFollowLimitRealCounter(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to load BPF programs (run `mage bpfRootTest`)")
	}
	testFollowLock(t)
	tg := startLineProcess(t, exec.Command("bash", "-c", "read -r _"))
	peer := startLineProcess(t, exec.Command("bash", "-c", "while read -r _; do /bin/true & wait $!; echo ok; done"))
	old := openTracer
	t.Cleanup(func() { openTracer = old })
	openTracer = func(cfg bpf.Config) (tracer, error) {
		tr, err := openWithRoomForOne(cfg)
		if err != nil {
			return nil, err
		}
		if added, err := tr.AddFollowed(peer.pid); !added || err != nil {
			return nil, fmt.Errorf("AddFollowed: %v, %v (%v)", added, err, tr.Close())
		}
		return tr, nil
	}
	cfg := runConfig{project: "p", out: t.TempDir(), duration: time.Minute, followLocal: true,
		spec: target.Spec{PIDs: []uint32{tg.pid}}}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	log, done := &syncBuffer{}, make(chan error, 1)
	go func() { done <- runTrace(ctx, cfg, log) }()
	logged := func(text string) {
		t.Helper()
		waitFor(t, text, func() bool { return strings.Contains(log.String(), text) })
	}
	// The load takes seconds, so the attached line has a limit of its own.
	waitWithin(t, attachLimit, "iormesh: attached", func() bool { return strings.Contains(log.String(), "iormesh: attached") })
	for range 3 {
		if _, err := io.WriteString(peer.in, "go\n"); err != nil || !peer.out.Scan() {
			t.Fatalf("the followed process did not answer: %v, %v", err, peer.out.Err())
		}
	}
	logged("iormesh: follow_limit: ")
	_ = tg.in.Close()
	if err := <-done; err != nil {
		t.Fatalf("%v:\n%s", err, log)
	}
	if got := log.String(); strings.Count(got, "follow_limit: ") != 1 ||
		!strings.Contains(got, "stopped (targets_exited); lost records 0") ||
		!strings.Contains(got, "children of followed processes refused 3 (follow_limit)") {
		t.Errorf("stderr:\n%s\nwant one follow_limit line, no lost record, and 3 children in the summary", got)
	}
	for _, e := range readEvents(t, cfg.out) {
		if e.Event == schema.KindDrop && (e.Args.DropReason == nil || *e.Args.DropReason != schema.DropSkippedRuns) {
			t.Errorf("a drop event other than skipped runs: %+v", e.Args)
		}
	}
}

// openWithRoomForOne opens the real tracer of a session that follows, with
// room for one followed process instead of the session's default.
func openWithRoomForOne(cfg bpf.Config) (*bpf.Tracer, error) {
	if cfg.Followed != bpf.DefaultFollowed {
		return nil, fmt.Errorf("the session asks for room for %d, want %d", cfg.Followed, bpf.DefaultFollowed)
	}
	cfg.Followed = 1
	return bpf.Open(cfg)
}
