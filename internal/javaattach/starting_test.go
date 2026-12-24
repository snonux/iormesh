package javaattach

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

// thread gives the fake process a thread that started age ago.
func (p fakeProc) thread(t *testing.T, tid int, comm string, age time.Duration) {
	t.Helper()
	dir := filepath.Join(p.dir, "task", strconv.Itoa(tid))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ticks := max(int64(bootClock())-int64(age), 0) / int64(10*time.Millisecond)
	line := fmt.Sprintf("%d (%s) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 9 0 %d 0 0", tid, comm, ticks)
	if err := os.WriteFile(filepath.Join(dir, "stat"), []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestLoadWaitsForTheStart: a JVM with a SIGQUIT handler but not all of
// its startedThreads gets no signal; it gets its one when it has them.
func TestLoadWaitsForTheStart(t *testing.T) {
	p := newFakeProc(t, jvmStatus, jvmMaps, "java\x00")
	p.thread(t, fakePID, "java", time.Hour) // a script ran for an hour, then exec'd java
	p.thread(t, fakePID+1, "java", 0)
	p.thread(t, fakePID+2, startedThreads[0], 0)
	signals := 0
	a := p.attacher(func(uint32) error {
		signals++
		p.listen(t, "0\nreturn code: 0\n", make(chan string, 1))
		return nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 3*socketPoll)
	defer cancel()
	if err := a.Load(ctx, request()); !errors.Is(err, ErrStarting) || !NotYet(err) || signals != 0 {
		t.Fatalf("starting: %v with %d SIGQUITs, want ErrStarting with none", err, signals)
	}
	p.thread(t, fakePID+3, startedThreads[1], 0)
	if err := a.Load(context.Background(), request()); err != nil || signals != 1 {
		t.Fatalf("started: %v with %d SIGQUITs, want one", err, signals)
	}
}

// TestOldJVMCountsAsStarted: a JVM that names its threads otherwise is
// attached to once it is old enough.
func TestOldJVMCountsAsStarted(t *testing.T) {
	if bootClock() < uint64(2*startedAge) {
		t.Skip("the machine is up for too short a time")
	}
	p := newFakeProc(t, jvmStatus, jvmMaps, "java\x00")
	p.thread(t, fakePID, "java", 2*startedAge)
	p.thread(t, fakePID+1, "java", startedAge/2)
	if jvmStarted(p.root, uint32(fakePID)) {
		t.Error("started by its leader's age")
	}
	p.thread(t, fakePID+1, "java", startedAge+time.Second)
	if !jvmStarted(p.root, uint32(fakePID)) {
		t.Error("not started, though old enough")
	}
}

// TestLoadAsksAgainWhenTooEarly: a JVM whose listener runs but which
// refuses the load as one still starting is asked again, without a second
// SIGQUIT.
func TestLoadAsksAgainWhenTooEarly(t *testing.T) {
	p := newFakeProc(t, jvmStatus, jvmMaps, "java\x00")
	replies := []string{"-1\njava.lang.NullPointerException\n", "0\n" + notLive + "\n", "0\nreturn code: 0\n"}
	signals := 0
	err := p.attacher(func(uint32) error {
		signals++
		p.answer(t, replies)
		return nil
	}).Load(context.Background(), request())
	if err != nil || signals != 1 {
		t.Errorf("Load = %v with %d SIGQUITs, want nil with one", err, signals)
	}
}

// answer plays an attach listener that gives each request the next reply.
func (p fakeProc) answer(t *testing.T, replies []string) {
	t.Helper()
	l, err := net.Listen("unix", p.socket())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for _, r := range replies {
			c, err := l.Accept()
			if err != nil {
				return
			}
			_, _ = c.Read(make([]byte, 4096))
			_, _ = io.WriteString(c, r)
			_ = c.Close()
		}
	}()
}
