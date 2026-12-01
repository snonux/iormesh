package cli

// The way of the kernel's count of refused children (follow_limit,
// decision #48) to the session's message and summary.

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"iormesh/internal/bpf"
	"iormesh/internal/schema"
	"iormesh/internal/target"
)

// TestFollowLimitSummary: the line a session ends with has the count that
// the last look at the losses gave, and only if the session follows.
func TestFollowLimitSummary(t *testing.T) {
	for _, follow := range []bool{true, false} {
		dir, tr := t.TempDir(), newFakeTracer()
		tr.setLosses(bpf.Losses{Refused: 5}, nil)
		var stderr bytes.Buffer
		if err := finish(runConfig{out: dir, followLocal: follow}, tr, testCorrelator(t, dir), outputs{},
			schema.EndStop, &stderr); err != nil {
			t.Fatal(err)
		}
		const text = "untraced children of followed processes 5 (follow_limit)"
		if got := stderr.String(); strings.Contains(got, text) != follow || !strings.Contains(got, "lost records 0") {
			t.Errorf("following %v: the summary is %q; want %q only if it follows, and no lost record", follow, got, text)
		}
	}
}

// limitProcess is a bash process that runs script until its stdin closes.
type limitProcess struct {
	pid uint32
	in  io.WriteCloser
	out *bufio.Scanner
}

func startLimitProcess(t *testing.T, script string) *limitProcess {
	t.Helper()
	cmd := exec.Command("bash", "-c", script)
	in, err1 := cmd.StdinPipe()
	out, err2 := cmd.StdoutPipe()
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = in.Close(); _ = cmd.Wait() })
	return &limitProcess{pid: uint32(cmd.Process.Pid), in: in, out: bufio.NewScanner(out)}
}

// TestFollowLimitRealCounter: in a real session, with the real tracer, the
// kernel's own count reaches the message while it runs and the summary at
// its end. follow_map has room for one process, which the test puts there
// itself, and that process forks three children. Neither it nor the target
// has a socket, so the session looks up no peer.
//
// openTracer is a variable, so only this test changes the room: there is
// no setting for it. It needs root, and no mage target runs it (see
// docs/testing/sockets.md).
func TestFollowLimitRealCounter(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("needs root to load BPF programs")
	}
	tg := startLimitProcess(t, "read -r _")
	peer := startLimitProcess(t, "while read -r _; do /bin/true & wait $!; echo ok; done")
	old := openTracer
	t.Cleanup(func() { openTracer = old })
	openTracer = func(cfg bpf.Config) (tracer, error) {
		if cfg.Followed != bpf.DefaultFollowed {
			return nil, fmt.Errorf("the session asks for room for %d, want %d", cfg.Followed, bpf.DefaultFollowed)
		}
		cfg.Followed = 1
		tr, err := bpf.Open(cfg)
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
	logged("iormesh: attached")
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
		!strings.Contains(got, "untraced children of followed processes 3 (follow_limit)") {
		t.Errorf("stderr:\n%s\nwant one follow_limit line, no lost record, and 3 children in the summary", got)
	}
	for _, e := range readEvents(t, cfg.out) {
		if e.Event == schema.KindDrop && (e.Args.DropReason == nil || *e.Args.DropReason != schema.DropSkippedRuns) {
			t.Errorf("a drop event other than skipped runs: %+v", e.Args)
		}
	}
}
