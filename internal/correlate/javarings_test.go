package correlate

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"git.buetow.org/iormesh/internal/agentspool"
)

// spoolWithOwnRing is a spool directory with an empty ring of this
// process, which stands for the JVM: its owner and start time are real.
func spoolWithOwnRing(t *testing.T) string {
	t.Helper()
	const header, capacity = 4096, 1 << 16
	b := make([]byte, header+capacity)
	le := binary.LittleEndian
	le.PutUint64(b, 0x474e49524d524f49)
	le.PutUint32(b[8:], agentspool.Version)
	le.PutUint32(b[12:], header)
	le.PutUint64(b[16:], capacity)
	le.PutUint64(b[24:], uint64(os.Getpid()))
	le.PutUint64(b[32:], 77)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(os.Getpid())+".ring"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

// ringSession is one session's join over a spool shared with others.
type ringSession struct {
	t     *testing.T
	j     *JavaJoin
	warns []error
	now   uint64
}

func newRingSession(t *testing.T, dir string, traced bool) *ringSession {
	t.Helper()
	s := &ringSession{t: t}
	d := agentspool.NewDir(dir)
	s.j = NewJavaJoin(JavaJoinConfig{Next: &memSink{t: t}, Tables: &memTables{t: t},
		Warn: func(err error) { s.warns = append(s.warns, err) },
		Scan: func() ([]AgentRing, error) {
			rings, skipped, err := d.Scan()
			var out []AgentRing
			for _, r := range rings {
				out = append(out, r)
			}
			return out, errors.Join(append(skipped, err)...)
		}})
	if traced {
		pid := uint32(os.Getpid())
		_, start := ReadProcInfo(pid)
		s.j.traced[pid] = []uint64{start}
	}
	return s
}

// poll polls the join and checks how many rings it reads and how many
// wait.
func (s *ringSession) poll(read, waiting int) {
	s.t.Helper()
	s.now++
	if err := s.j.poll(s.now); err != nil {
		s.t.Fatal(err)
	}
	if len(s.j.jvms) != read || len(s.j.waiting) != waiting {
		s.t.Fatalf("reads %d rings, %d wait; want %d and %d (warnings: %v)",
			len(s.j.jvms), len(s.j.waiting), read, waiting, s.warns)
	}
}

func (s *ringSession) close() {
	s.t.Helper()
	if err := s.j.Close(); err != nil {
		s.t.Fatal(err)
	}
}

// TestJavaRingOfAnotherSession (review of phase 1): two sessions share a
// spool and trace different processes. The one that does not trace the
// JVM only finds its ring, and must not keep the other from reading it,
// whichever scans first.
func TestJavaRingOfAnotherSession(t *testing.T) {
	for _, parkedFirst := range []bool{true, false} {
		t.Run(fmt.Sprintf("parked first %v", parkedFirst), func(t *testing.T) {
			dir := spoolWithOwnRing(t)
			parks, reads := newRingSession(t, dir, false), newRingSession(t, dir, true)
			if parkedFirst {
				parks.poll(0, 1)
			}
			reads.poll(1, 0)
			parks.poll(0, 1)
			if len(reads.warns)+len(parks.warns) != 0 {
				t.Fatalf("warnings %v, %v; want none", reads.warns, parks.warns)
			}
			parks.close()
			reads.close()
		})
	}
}

// TestJavaRingBusy: a traced JVM's ring that another session reads waits,
// is named once however often it is tried, and is read once that session
// ends. A session that never gets it closes it.
func TestJavaRingBusy(t *testing.T) {
	dir := spoolWithOwnRing(t)
	first, second, third := newRingSession(t, dir, true), newRingSession(t, dir, true), newRingSession(t, dir, true)
	first.poll(1, 0)
	for range 3 {
		second.poll(0, 1)
	}
	third.poll(0, 1)
	if len(second.warns) != 1 || !errors.Is(second.warns[0], agentspool.ErrBusy) {
		t.Fatalf("warnings %v, want one that names the busy ring", second.warns)
	}
	third.close()
	first.close()
	second.poll(1, 0)
	if n := second.j.Stats().Rings; n != 1 {
		t.Fatalf("%d rings counted as read, want 1", n)
	}
	second.close()
}

// TestJavaRingFoundTwice (task rq4, decision #58): one ring file found
// twice by one session — in its spool and by the lookup of the JVM's
// mappings, or by two spools naming one directory — is one ring. Two opens
// of one inode are two open files, and flock is per open file: the
// session's second take would find its own first one's lock and wait
// for ever, naming the ring busy.
func TestJavaRingFoundTwice(t *testing.T) {
	dir := spoolWithOwnRing(t)
	s := newRingSession(t, dir, true)
	again := agentspool.NewDir(dir)
	scan := s.j.cfg.Scan
	s.j.cfg.Scan = func() ([]AgentRing, error) {
		rings, err := scan()
		twice, _, err2 := again.Scan()
		for _, r := range twice {
			rings = append(rings, r)
		}
		return rings, errors.Join(err, err2)
	}
	s.poll(1, 0)
	s.poll(1, 0)
	if len(s.warns) != 0 {
		t.Fatalf("warnings %v, want none", s.warns)
	}
	if n := s.j.Stats().Rings; n != 1 {
		t.Fatalf("%d rings counted as read, want 1", n)
	}
	s.close()
}

// TestJavaRingRefusedWhenTaken: a ring that fails its check when it is
// taken is closed, named once and never tried again.
func TestJavaRingRefusedWhenTaken(t *testing.T) {
	jt := newJoinTest(t)
	var warns []error
	jt.j.cfg.Warn = func(err error) { warns = append(warns, err) }
	r := jt.loudRing(jvmPID, jt.now)
	r.takeErr = agentspool.ErrNotRing
	jt.attach(jvmPID, jvmStart)
	for range 3 {
		if err := jt.j.Poll(); err != nil {
			t.Fatal(err)
		}
	}
	if !r.closed || len(jt.j.waiting)+len(jt.j.jvms) != 0 || len(warns) != 1 || r.takes != 1 {
		t.Fatalf("closed %v, %d wait, %d read, warnings %v, %d tries; want it closed after one",
			r.closed, len(jt.j.waiting), len(jt.j.jvms), warns, r.takes)
	}
	if len(jt.tables.threads) != 0 {
		t.Fatalf("a refused ring was read: %+v", jt.tables.threads)
	}
	jt.close()
}
