package agentspool

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"git.buetow.org/iormesh/internal/boottime"
)

// fakeProc is a /proc tree with one process, 4242, whose mappings the
// test writes; map_files entries are symlinks to the files they stand
// for, as the kernel's are links to the mapped file.
type fakeProc struct {
	t     *testing.T
	root  string
	dir   string
	maps  string
	ticks uint64 // starttime, USER_HZ
	nspid string
	next  uint64 // next mapping's start address
	asked uint64 // the start the session asks for; 0: the stat line's
}

func newFakeProc(t *testing.T) *fakeProc {
	t.Helper()
	root := t.TempDir()
	p := &fakeProc{t: t, root: root, dir: filepath.Join(root, "4242"), ticks: 1, nspid: "4242",
		next: 0x7f0000000000}
	if err := os.MkdirAll(filepath.Join(p.dir, "map_files"), 0o755); err != nil {
		t.Fatal(err)
	}
	old := monoToBoot
	monoToBoot = func() int64 { return 1_000_000_000 }
	t.Cleanup(func() { monoToBoot = old })
	return p
}

// mapFile adds a mapping of target, named name in maps, with perms; the
// link to target is what map_files opens.
func (p *fakeProc) mapFile(target, name, perms string) {
	p.t.Helper()
	lo, hi := p.next, p.next+headerSize+testCap
	p.next = hi + 0x1000
	p.maps += fmt.Sprintf("%x-%x %s 00000000 00:2a 123 %s\n", lo, hi, perms, name)
	if err := os.Symlink(target, filepath.Join(p.dir, "map_files", fmt.Sprintf("%x-%x", lo, hi))); err != nil {
		p.t.Fatal(err)
	}
}

// find writes stat, status and maps and looks the ring up for start (0:
// the start the stat line shows).
func (p *fakeProc) find(start uint64) (*Ring, error) {
	p.t.Helper()
	write := func(name, s string) {
		if err := os.WriteFile(filepath.Join(p.dir, name), []byte(s), 0o644); err != nil {
			p.t.Fatal(err)
		}
	}
	// Fields after ')': state is field 3, starttime field 22.
	stat := "4242 (java) S"
	for i := 4; i <= 21; i++ {
		stat += " 0"
	}
	write("stat", stat+" "+strconv.FormatUint(p.ticks, 10)+" 0 0\n")
	write("status", "Name:\tjava\nNSpid:\t"+p.nspid+"\n")
	write("maps", "55d0-55e0 r-xp 00000000 08:01 9 /usr/bin/java\n"+p.maps)
	if start == 0 {
		start = p.ticks * 10_000_000 // the process the stat line shows
	}
	r, err := FindMapped(p.root, 4242, start)
	if r != nil {
		p.t.Cleanup(func() { _ = r.Close() })
	}
	return r, err
}

// TestFindMapped: a JVM's ring in a directory that is no spool of the
// session's is found through the JVM's own mapping and checked as a
// spool's ring is; everything that is not the JVM's one ring is refused.
func TestFindMapped(t *testing.T) {
	t.Run("another project's spool", func(t *testing.T) {
		p := newFakeProc(t)
		path, _ := newTestRing(t, testCap)
		p.mapFile(path, "/opt/iormesh/spool/other/4242.ring", "rw-s")
		r, err := p.find(10_000_000)
		if err != nil || r.Header().PID != 4242 {
			t.Fatalf("ring %v, err %v; want pid 4242's", r, err)
		}
		if err := r.Take(); err != nil {
			t.Fatalf("take: %v", err)
		}
		if err := r.Remove(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(path); err != nil {
			t.Fatalf("a mapped ring was removed: %v", err)
		}
	})
	t.Run("deleted", func(t *testing.T) {
		p := newFakeProc(t)
		path, _ := newTestRing(t, testCap)
		f, err := os.OpenFile(path, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = f.Close() }()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		p.mapFile("/proc/self/fd/"+strconv.Itoa(int(f.Fd())), "/tmp/s/4242.1f.ring (deleted)", "rw-s")
		if _, err := p.find(10_000_000); err != nil {
			t.Fatalf("an unlinked ring: %v, want it found", err)
		}
	})
	t.Run("one file mapped twice", func(t *testing.T) {
		p := newFakeProc(t)
		path, _ := newTestRing(t, testCap)
		p.mapFile(path, "/s/4242.ring", "rw-s")
		p.mapFile(path, "/s/4242.ring", "rw-s")
		if _, err := p.find(10_000_000); err != nil {
			t.Fatalf("%v, want the one ring", err)
		}
	})
	refused := []struct {
		name  string
		setup func(p *fakeProc)
		want  error
	}{
		{"no ring", func(p *fakeProc) {}, ErrNoMappedRing},
		{"private mapping", func(p *fakeProc) {
			path, _ := newTestRing(t, testCap)
			p.mapFile(path, "/s/4242.ring", "rw-p")
		}, ErrNoMappedRing},
		{"another pid's name", func(p *fakeProc) {
			path, _ := newTestRing(t, testCap)
			p.mapFile(path, "/s/4243.ring", "rw-s")
		}, ErrNoMappedRing},
		{"two rings", func(p *fakeProc) {
			a, _ := newTestRing(t, testCap)
			b, _ := newTestRing(t, testCap)
			p.mapFile(a, "/s/4242.ring", "rw-s")
			p.mapFile(b, "/t/4242.ring", "rw-s")
		}, ErrNotRing},
		{"another owner", func(p *fakeProc) {
			path, _ := newTestRing(t, testCap)
			p.mapFile(path, "/s/4242.ring", "rw-s")
			old := procDirUID
			procDirUID = func(int) (uint32, error) { return uint32(os.Getuid()) + 1, nil }
			p.t.Cleanup(func() { procDirUID = old }) // the subtest's: later cases see the real owner

		}, ErrNotRing},
		{"header not written yet", func(p *fakeProc) {
			path, w := newTestRing(t, testCap)
			le.PutUint64(w.mem[0:], 0)
			p.mapFile(path, "/s/4242.ring", "rw-s")
		}, ErrNotReady},
		{"header names another pid", func(p *fakeProc) {
			path, w := newTestRing(t, testCap)
			le.PutUint64(w.mem[offPID:], 999)
			p.mapFile(path, "/s/4242.ring", "rw-s")
		}, ErrNotRing},
		{"another PID namespace", func(p *fakeProc) {
			path, _ := newTestRing(t, testCap)
			p.mapFile(path, "/s/4242.ring", "rw-s")
			p.nspid = "4242\t7"
		}, ErrOtherPIDNamespace},
		{"two links", func(p *fakeProc) {
			path, _ := newTestRing(t, testCap)
			if err := os.Link(path, path+".2"); err != nil {
				t.Fatal(err)
			}
			p.mapFile(path, "/s/4242.ring", "rw-s")
		}, ErrNotRing},
		{"created before its process", func(p *fakeProc) {
			path, _ := newTestRing(t, testCap)
			p.mapFile(path, "/s/4242.ring", "rw-s")
			p.ticks = 200 // started at 2 s, the ring at about 1 s
		}, ErrNotRing},
		{"the pid's next process", func(p *fakeProc) {
			path, _ := newTestRing(t, testCap)
			p.mapFile(path, "/s/4242.ring", "rw-s")
			p.asked = 20_000_000 // the session traces another incarnation
		}, ErrGone},
	}
	for _, c := range refused {
		t.Run(c.name, func(t *testing.T) {
			p := newFakeProc(t)
			c.setup(p)
			r, err := p.find(p.asked)
			if r != nil || !errors.Is(err, c.want) {
				t.Fatalf("ring %v, err %v; want %v", r, err, c.want)
			}
		})
	}
	t.Run("gone", func(t *testing.T) {
		if _, err := FindMapped(t.TempDir(), 4242, 10_000_000); !errors.Is(err, ErrGone) {
			t.Fatalf("%v, want ErrGone", err)
		}
	})
}

// TestFindMappedTimeNS (task su4): the session's start for a process is
// on the kernel's raw boot clock (target.ProcFS.Stat), while a tracer in
// a time namespace with a boottime offset reads field 22 shifted by it.
// The ring must still be found for the raw start, and not for the
// shifted one, which names no process the session knows.
func TestFindMappedTimeNS(t *testing.T) {
	const hour = 3600_000_000_000
	defer boottime.SetForTest(hour)()
	p := newFakeProc(t)
	p.ticks = (hour + 10_000_000) / 10_000_000 // as /proc shows it there
	path, _ := newTestRing(t, testCap)
	p.mapFile(path, "/opt/iormesh/spool/other/4242.ring", "rw-s")
	if r, err := p.find(10_000_000); err != nil || r.Header().PID != 4242 {
		t.Fatalf("raw start: ring %v, err %v; want pid 4242's", r, err)
	}
	if _, err := p.find(hour + 10_000_000); !errors.Is(err, ErrGone) {
		t.Fatalf("namespaced start: %v, want ErrGone", err)
	}
}

// TestBootMinusMonoRaw (task su4): the offset that puts a ring's creation
// time next to the process's raw start is taken from the raw boot clock,
// so it is smaller by the namespace's boottime offset than the reader's
// own clocks say.
func TestBootMinusMonoRaw(t *testing.T) {
	const hour = 3600_000_000_000
	plain := bootMinusMono()
	// An hour less, not more: Raw stops at 0, so on a machine up for less
	// than an hour (a CI runner) a larger offset has no raw clock to give.
	defer boottime.SetForTest(boottime.Offset() - hour)()
	if d := bootMinusMono() - plain - hour; d > 50_000_000 || d < -50_000_000 {
		t.Fatalf("offset moved by %d ns more than the hour", d)
	}
}
