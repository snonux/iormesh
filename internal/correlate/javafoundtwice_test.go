package correlate

import (
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/agentspool"
)

// procWithOwnRing stamps the ring of spoolWithOwnRing as created now (a
// lookup refuses a ring created before its process) and returns its path
// and a /proc tree in which this process maps it, as the agent maps its
// JVM's: this process's own stat and status, and one shared read-write
// mapping whose map_files entry links to the ring. Opening the real
// /proc/self/map_files needs CAP_SYS_ADMIN, which a unit test lacks.
func procWithOwnRing(t *testing.T, dir string) (path, root string) {
	t.Helper()
	pid := strconv.Itoa(os.Getpid())
	path = filepath.Join(dir, pid+".ring")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	binary.LittleEndian.PutUint64(b[32:], uint64(monoNow(t)))
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	root = t.TempDir()
	proc := filepath.Join(root, pid)
	if err := os.MkdirAll(filepath.Join(proc, "map_files"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"stat", "status"} {
		b, err := os.ReadFile(filepath.Join("/proc", pid, name))
		if err == nil {
			err = os.WriteFile(filepath.Join(proc, name), b, 0o644)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	const span = "7f0000000000-7f0000011000"
	maps := span + " rw-s 00000000 00:2a 123 " + path + "\n"
	if err := os.WriteFile(filepath.Join(proc, "maps"), []byte(maps), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(path, filepath.Join(proc, "map_files", span)); err != nil {
		t.Fatal(err)
	}
	return path, root
}

// TestJavaRingFoundTwiceRemoved (review of task rq4): a JVM's ring in the
// session's own spool is found twice — by the lookup of the JVM's
// mappings (a -pid target, a JVM the session just loaded the agent into)
// and by the spool scan — in either order. The join reads one copy;
// whichever it keeps, the spool's name of the file is the session's to
// remove once the JVM is dead (task 2j4): before, a lookup that came first
// kept the copy that never removes, the spool's scan had already listed
// the file, and every SIGKILLed JVM left its ring behind.
func TestJavaRingFoundTwiceRemoved(t *testing.T) {
	for _, lookupFirst := range []bool{true, false} {
		t.Run("lookup first "+strconv.FormatBool(lookupFirst), func(t *testing.T) {
			dir := spoolWithOwnRing(t)
			path, root := procWithOwnRing(t, dir)
			s := newRingSession(t, dir, true)
			pid := uint32(os.Getpid())
			_, start := ReadProcInfo(pid)
			spool, looked := s.j.cfg.Scan, false
			lookup := func() []AgentRing {
				if looked {
					return nil
				}
				looked = true
				r, err := agentspool.FindMapped(root, pid, start)
				if err != nil {
					t.Fatalf("lookup: %v", err)
				}
				return []AgentRing{r}
			}
			s.j.cfg.Scan = func() ([]AgentRing, error) {
				rings, err := spool()
				if lookupFirst {
					return append(lookup(), rings...), err
				}
				return append(rings, lookup()...), err
			}
			s.poll(1, 0)
			exit := s.j.boot(uint64(monoNow(t)))
			s.j.Exited(pid, exit)
			if err := s.j.poll(exit + s.j.cfg.UpstreamHold + s.j.cfg.Timeout); err != nil {
				t.Fatal(err)
			}
			if err := s.j.release(false); err != nil { // retires the dead JVM's ring
				t.Fatal(err)
			}
			if len(s.j.jvms) != 0 || len(s.warns) != 0 {
				t.Fatalf("%d rings read after the exit, warnings %v", len(s.j.jvms), s.warns)
			}
			if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("the dead JVM's ring stays (%v)", err)
			}
			s.close()
		})
	}
}

// monoNow is CLOCK_MONOTONIC now, ns.
func monoNow(t *testing.T) int64 {
	t.Helper()
	var now unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_MONOTONIC, &now); err != nil {
		t.Fatal(err)
	}
	return now.Nano()
}
