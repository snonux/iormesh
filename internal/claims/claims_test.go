package claims

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// A fake host for the Scanner: a /proc tree in a temporary directory and a
// fake bpf(2). Every process belongs to the test's user, which stands for
// root here.

// fakeMap is one map of fakeKernel.
type fakeMap struct {
	info   MapInfo
	values map[uint32][]byte
	// opens counts the scanner's copies not closed yet.
	opens int
}

func (m *fakeMap) Info() MapInfo { return m.info }
func (m *fakeMap) Close() error  { m.opens--; return nil }

func (m *fakeMap) Lookup(key uint32) ([]byte, bool, error) {
	v, ok := m.values[key]
	return v, ok, nil
}

// fakeKernel is bpf(2) on maps; openErr fails every Open.
type fakeKernel struct {
	maps    map[uint32]*fakeMap
	openErr error
}

func (k *fakeKernel) MapIDs() ([]uint32, error) {
	var ids []uint32
	for id := range k.maps {
		ids = append(ids, id)
	}
	return ids, nil
}

func (k *fakeKernel) Open(id uint32) (Map, error) {
	if k.openErr != nil {
		return nil, k.openErr
	}
	m, ok := k.maps[id]
	if !ok {
		return nil, unix.ENOENT
	}
	m.opens++
	return m, nil
}

// fakeHost is the fake /proc, its kernel and the files they point at.
type fakeHost struct {
	t      *testing.T
	proc   string
	files  string
	k      *fakeKernel
	nextFD map[uint32]int
	// up names the PID namespace a number of levels above a pid's own.
	up map[[2]int]FileID
}

func newFakeHost(t *testing.T) *fakeHost {
	t.Helper()
	h := &fakeHost{t: t, proc: t.TempDir(), files: t.TempDir(), k: &fakeKernel{maps: map[uint32]*fakeMap{}},
		nextFD: map[uint32]int{}, up: map[[2]int]FileID{}}
	for _, name := range []string{"tracer/iormesh", "other/iormesh", "other/sshd", "lock", "other-lock"} {
		mustDo(t, os.MkdirAll(filepath.Dir(filepath.Join(h.files, name)), 0o700))
		mustWrite(t, filepath.Join(h.files, name), 0o600)
	}
	return h
}

// id is the FileID of a file of h.
func (h *fakeHost) id(name string) FileID {
	h.t.Helper()
	var st unix.Stat_t
	mustDo(h.t, unix.Stat(filepath.Join(h.files, name), &st))
	return FileID{Dev: st.Dev, Ino: st.Ino}
}

// process makes pid: exe is a file of h, ppid its parent, nstgid its
// numbers from the host down, start its start in ticks.
func (h *fakeHost) process(pid, ppid uint32, exe string, start uint64, nstgid ...uint32) {
	h.t.Helper()
	dir := filepath.Join(h.proc, fmt.Sprint(pid))
	for _, d := range []string{"fd", "fdinfo", "ns"} {
		mustDo(h.t, os.MkdirAll(filepath.Join(dir, d), 0o700))
	}
	if len(nstgid) == 0 {
		nstgid = []uint32{pid}
	}
	tg := strings.Trim(fmt.Sprint(nstgid), "[]")
	status := fmt.Sprintf("Name:\tx\nUid:\t%d\t%d\t%d\t%d\nPPid:\t%d\nNStgid:\t%s\n", me(), me(), me(), me(), ppid,
		strings.ReplaceAll(tg, " ", "\t"))
	mustDo(h.t, os.WriteFile(filepath.Join(dir, "status"), []byte(status), 0o600))
	h.restart(pid, start)
	mustDo(h.t, os.Symlink(filepath.Join(h.files, exe), filepath.Join(dir, "exe")))
	mustWrite(h.t, filepath.Join(dir, "ns", "pid"), 0o600)
	h.nextFD[pid] = 3
}

// restart gives pid another start, as a new process of the pid would have.
func (h *fakeHost) restart(pid uint32, start uint64) {
	h.t.Helper()
	stat := fmt.Sprintf("%d (a) b) S%s %d\n", pid, strings.Repeat(" 0", 18), start)
	mustDo(h.t, os.WriteFile(filepath.Join(h.proc, fmt.Sprint(pid), "stat"), []byte(stat), 0o600))
}

// holdMap gives pid a read-write descriptor of map id, as the map's
// creator has; fd is its number there.
func (h *fakeHost) holdMap(pid, id uint32) (fd int) {
	return h.holdMapFlags(pid, id, "02000002")
}

// holdMapRO gives pid a read-only descriptor of map id, as another
// session's scanner has (BPF_F_RDONLY: O_RDONLY, close-on-exec).
func (h *fakeHost) holdMapRO(pid, id uint32) (fd int) {
	return h.holdMapFlags(pid, id, "02000000")
}

// holdMapFlags gives pid a descriptor of map id whose fdinfo has flags.
func (h *fakeHost) holdMapFlags(pid, id uint32, flags string) (fd int) {
	h.t.Helper()
	fd = h.nextFD[pid]
	h.nextFD[pid]++
	dir := filepath.Join(h.proc, fmt.Sprint(pid))
	mustDo(h.t, os.Symlink("anon_inode:bpf-map", filepath.Join(dir, "fd", fmt.Sprint(fd))))
	info := fmt.Sprintf("pos:\t0\nflags:\t%s\nmnt_id:\t15\nmap_type:\t1\nmap_id:\t%d\n", flags, id)
	mustDo(h.t, os.WriteFile(filepath.Join(dir, "fdinfo", fmt.Sprint(fd)), []byte(info), 0o600))
	return fd
}

// holdFile gives pid a descriptor of a file of h.
func (h *fakeHost) holdFile(pid uint32, name string) {
	h.t.Helper()
	fd := h.nextFD[pid]
	h.nextFD[pid]++
	mustDo(h.t, os.Symlink(filepath.Join(h.files, name), filepath.Join(h.proc, fmt.Sprint(pid), "fd", fmt.Sprint(fd))))
}

// addMap makes map id, with BTF unless noBTF, and room entries.
func (h *fakeHost) addMap(id uint32, name string, room uint32, noBTF bool) *fakeMap {
	info := MapInfo{Type: bpfMapTypeHash, ID: id, KeySize: 4, ValueSize: 16, MaxEntries: room, BTFID: 9}
	if name == "follow_map" {
		info.ValueSize = 32
	}
	if noBTF {
		info.BTFID = 0
	}
	copy(info.Name[:], name)
	m := &fakeMap{info: info, values: map[uint32][]byte{}}
	h.k.maps[id] = m
	return m
}

// word is a map value whose word has state.
func word(state uint64, size int) []byte {
	v := make([]byte, size)
	binary.NativeEndian.PutUint64(v, state<<62|12345)
	return v
}

// scanner is a Scanner of h for process 1, running the tracer file.
func (h *fakeHost) scanner() *Scanner {
	s := newScanner(procFS(h.proc), h.k, me(), 1, h.id("tracer/iormesh"), h.id("lock"))
	s.nsUp = func(pid uint32, up int) (FileID, error) {
		id, ok := h.up[[2]int{int(pid), up}]
		if !ok {
			return FileID{}, fmt.Errorf("no namespace %d above %d", up, pid)
		}
		return id, nil
	}
	return s
}

// tracer makes a tracer at pid with a target_map holding target and a
// follow_map of room holding followed; same says it runs the session's own
// executable.
func (h *fakeHost) tracer(pid uint32, same bool, room uint32, target, followed uint32) (tm, fm *fakeMap) {
	exe := "tracer/iormesh"
	if !same {
		exe = "other/iormesh"
	}
	h.process(pid, 1, exe, 50)
	tm, fm = h.addMap(pid*10, "target_map", 16384, false), h.addMap(pid*10+1, "follow_map", room, false)
	tm.values[target] = word(2, 16)
	fm.values[followed] = word(1, 32)
	h.holdMap(pid, pid*10)
	h.holdMap(pid, pid*10+1)
	h.holdFile(pid, "lock")
	return tm, fm
}

func ask(t *testing.T, s *Scanner, pid uint32) Verdict {
	t.Helper()
	v, err := s.Claimed(pid)
	if err != nil {
		t.Fatalf("Claimed(%d): %v", pid, err)
	}
	return v
}

func round(t *testing.T, s *Scanner) {
	t.Helper()
	if err := s.Round(); err != nil {
		t.Fatalf("Round: %v", err)
	}
}

// TestClaimedByTracer: another tracer's target and followed process are
// claimed, a process it does not trace is free, and a word withdrawn
// (NONE) counts only for another build, whose words may mean something
// else.
func TestClaimedByTracer(t *testing.T) {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	tm, _ := h.tracer(100, true, 16, 200, 201)
	_, om := h.tracer(110, false, 16, 210, 211)
	for _, pid := range []uint32{200, 201, 202, 203, 210, 211} {
		h.process(pid, 1, "other/sshd", 60)
	}
	tm.values[202] = word(0, 16)
	om.values[203] = word(0, 32)
	s := h.scanner()
	round(t, s)
	for pid, want := range map[uint32]Verdict{200: Claimed, 201: Claimed, 202: Free, 203: Claimed, 210: Claimed,
		211: Claimed} {
		if got := ask(t, s, pid); got != want {
			t.Errorf("pid %d: %v, want %v; %v", pid, got, want, s)
		}
	}
}

// TestParentWaitsOneRound: a process without an entry whose parent has one
// waits once, then is free; another process of the pid waits on its own.
func TestParentWaitsOneRound(t *testing.T) {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	h.tracer(100, true, 16, 200, 201)
	h.process(200, 1, "other/sshd", 60)
	h.process(300, 200, "other/sshd", 70)
	s := h.scanner()
	round(t, s)
	if got := ask(t, s, 300); got != Wait {
		t.Errorf("first ask: %v, want Wait", got)
	}
	h.restart(300, 71)
	for i, want := range []Verdict{Wait, Wait} {
		if got := ask(t, s, 300); got != want {
			t.Errorf("the pid's next process, ask %d of the round: %v, want %v", i, got, want)
		}
	}
	round(t, s)
	if got := ask(t, s, 300); got != Free {
		t.Errorf("the next round: %v, want Free", got)
	}
	ask(t, s, 300)
	round(t, s)
	round(t, s)
	if got := ask(t, s, 300); got != Wait {
		t.Errorf("two rounds later: %v, want Wait", got)
	}
}

// TestNotSignature: a map without BTF, or that is not a hash keyed by a
// pid, claims nothing, also when a tracer holds it.
func TestNotSignature(t *testing.T) {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	h.tracer(100, true, 16, 200, 201)
	h.process(300, 1, "other/sshd", 60)
	forged := h.addMap(7, "target_map", 16, true)
	forged.values[300] = word(2, 16)
	wide := h.addMap(8, "target_map", 16, false)
	wide.info.KeySize = 8
	wide.values[300] = word(2, 16)
	h.holdMap(100, 7)
	h.holdMap(100, 8)
	s := h.scanner()
	round(t, s)
	if got := ask(t, s, 300); got != Free {
		t.Errorf("%v; want free", got)
	}
}

// TestHolders: a signature map that only a process that is no tracer
// holds is ignored; one nobody visible holds makes the round fail, and so
// does one only read-only descriptors hold, such as the scanner's own copy
// of each map.
func TestHolders(t *testing.T) {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	h.process(50, 1, "other/sshd", 10)
	h.process(300, 1, "other/sshd", 60)
	m := h.addMap(7, "target_map", 16384, false)
	m.values[300] = word(2, 16)
	h.holdMap(50, 7)
	s := h.scanner()
	round(t, s)
	if got := ask(t, s, 300); got != Free {
		t.Errorf("held by no tracer: %v; want free", got)
	}
	h.addMap(8, "follow_map", 16, false)
	h.holdMapRO(1, 8)
	h.holdMapRO(50, 8)
	if err := s.Round(); !errors.Is(err, ErrCannotLook) {
		t.Errorf("held only by read-only descriptors: %v; want ErrCannotLook", err)
	}
	h.holdMap(1, 8)
	if err := s.Round(); err != nil {
		t.Errorf("held for writing by the scanner's process: %v", err)
	}
	h.addMap(9, "target_map", 16384, false)
	if err := s.Round(); !errors.Is(err, ErrCannotLook) {
		t.Errorf("held by nobody: %v; want ErrCannotLook", err)
	}
}

// readOnlyHost is a host where tracer C (pid 100, which sorts before 120)
// holds read-only copies of tracer T's maps, as C's own scanner does, and
// T (pid 120) follows in a PID namespace one level down, with P (pid 300,
// 5 there) its target. lock is the lock file T holds.
func readOnlyHost(t *testing.T, lock string) *fakeHost {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	h.tracer(100, true, 16, 200, 201)
	h.process(120, 1, "tracer/iormesh", 50, 120, 1)
	tm := h.addMap(1200, "target_map", 16384, false)
	h.addMap(1201, "follow_map", 16, false)
	tm.values[5] = word(2, 16)
	for _, id := range []uint32{1200, 1201} {
		h.holdMap(120, id)
		h.holdMapRO(100, id)
	}
	h.holdFile(120, lock)
	var ns unix.Stat_t
	mustDo(t, unix.Stat(filepath.Join(h.proc, "120", "ns", "pid"), &ns))
	h.process(300, 1, "other/sshd", 60, 300, 5)
	h.up[[2]int{300, 0}] = FileID{Dev: ns.Dev, Ino: ns.Ino}
	return h
}

// TestReadOnlyCopiesHoldNothing: a read-only descriptor of a map, such as
// another session's scanner keeps, does not make its process the map's
// holder. Only the creator's read-write one does, so T's maps are T's: P
// is claimed at T's level, and T's own lock file is the one checked.
func TestReadOnlyCopiesHoldNothing(t *testing.T) {
	s := readOnlyHost(t, "lock").scanner()
	round(t, s)
	if got := ask(t, s, 300); got != Claimed {
		t.Errorf("T's target in its namespace: %v, want claimed; %v", got, s)
	}
	s = readOnlyHost(t, "other-lock").scanner()
	if err := s.Round(); !errors.Is(err, ErrCannotLook) || !strings.Contains(err.Error(), "pid 120") {
		t.Errorf("T follows under another lock: %v; want ErrCannotLook naming pid 120; %v", err, s)
	}
}

// TestDomain: a tracer that follows must hold the session's lock file; one
// that does not follow need not.
func TestDomain(t *testing.T) {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	h.tracer(100, true, 16, 200, 201)
	h.process(110, 1, "tracer/iormesh", 50)
	h.addMap(1100, "target_map", 16384, false)
	h.addMap(1101, "follow_map", 1, false)
	h.holdMap(110, 1100)
	h.holdMap(110, 1101)
	s := h.scanner()
	round(t, s)
	h.process(120, 1, "tracer/iormesh", 50)
	h.addMap(1200, "target_map", 16384, false)
	h.addMap(1201, "follow_map", 16, false)
	h.holdMap(120, 1200)
	h.holdMap(120, 1201)
	h.holdFile(120, "other-lock")
	if err := s.Round(); !errors.Is(err, ErrCannotLook) || !strings.Contains(err.Error(), "pid 120") {
		t.Errorf("a follower under another lock: %v", err)
	}
}

// TestPidNamespaces: a tracer in a PID namespace one level below the
// session's keys its maps by the numbers there: a process of that
// namespace, or one nested below it, is found by its number at that
// level; one of a sibling namespace with the same number, or one above, is
// not.
func TestPidNamespaces(t *testing.T) {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	h.process(100, 1, "tracer/iormesh", 50, 100, 1)
	m := h.addMap(1000, "target_map", 16384, false)
	h.addMap(1001, "follow_map", 1, false)
	h.holdMap(100, 1000)
	h.holdMap(100, 1001)
	m.values[5] = word(2, 16)
	m.values[6] = word(2, 16)
	m.values[400] = word(2, 16)
	var ns unix.Stat_t
	mustDo(t, unix.Stat(filepath.Join(h.proc, "100", "ns", "pid"), &ns))
	tracerNS := FileID{Dev: ns.Dev, Ino: ns.Ino}
	h.process(300, 1, "other/sshd", 60, 300, 5)
	h.up[[2]int{300, 0}] = tracerNS
	h.process(301, 1, "other/sshd", 60, 301, 5)
	h.up[[2]int{301, 0}] = h.id("other-lock")
	h.process(302, 1, "other/sshd", 60, 302, 6, 1)
	h.up[[2]int{302, 1}] = tracerNS
	h.process(400, 1, "other/sshd", 60)
	s := h.scanner()
	round(t, s)
	for pid, want := range map[uint32]Verdict{300: Claimed, 301: Free, 302: Claimed, 400: Free} {
		if got := ask(t, s, pid); got != want {
			t.Errorf("pid %d: %v, want %v", pid, got, want)
		}
	}
	delete(h.up, [2]int{302, 1})
	if _, err := s.Claimed(302); !errors.Is(err, ErrCannotLook) {
		t.Errorf("namespace unreadable: %v; want ErrCannotLook", err)
	}
}

// TestTracerGone: a tracer whose start differs at the next round is
// dropped with its claims, and the scanner itself is no tracer it asks.
func TestTracerGone(t *testing.T) {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	own := h.addMap(10, "target_map", 16384, false)
	own.values[200] = word(2, 16)
	h.holdMap(1, 10)
	h.tracer(100, true, 16, 200, 201)
	h.process(200, 1, "other/sshd", 60)
	s := h.scanner()
	round(t, s)
	if got := ask(t, s, 200); got != Claimed {
		t.Fatalf("before: %v", got)
	}
	h.restart(100, 99)
	delete(h.k.maps, 1000)
	delete(h.k.maps, 1001)
	round(t, s)
	if got := ask(t, s, 200); got != Free {
		t.Errorf("after the tracer's end: %v, want free (the session's own map does not count); %v", got, s)
	}
}

// TestPruneClosesDeadCopies: Prune alone, without a Round, closes the
// scanner's copies of a tracer that has exited, so they keep none of its
// maps alive, and leaves a live tracer's open.
func TestPruneClosesDeadCopies(t *testing.T) {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	tm, fm := h.tracer(100, true, 16, 200, 201)
	lm, _ := h.tracer(110, true, 16, 210, 211)
	s := h.scanner()
	round(t, s)
	if tm.opens != 1 || fm.opens != 1 || lm.opens != 1 {
		t.Fatalf("copies open %d, %d, %d after the round; want 1 each", tm.opens, fm.opens, lm.opens)
	}
	h.restart(100, 99)
	s.Prune()
	if tm.opens != 0 || fm.opens != 0 {
		t.Errorf("the dead tracer's copies open after Prune: %d, %d; want 0", tm.opens, fm.opens)
	}
	if lm.opens != 1 {
		t.Errorf("the live tracer's copy open %d; want 1", lm.opens)
	}
}

// TestFailClosed: a parent whose status cannot be read for another reason
// than its end, and a tracer whose descriptors cannot be read so, fail the
// look instead of passing for gone.
func TestFailClosed(t *testing.T) {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	h.tracer(100, true, 16, 200, 201)
	h.process(250, 1, "other/sshd", 60)
	h.process(300, 250, "other/sshd", 70)
	status := filepath.Join(h.proc, "250", "status")
	mustDo(t, os.Remove(status))
	mustDo(t, os.Mkdir(status, 0o700)) // a read fails with EISDIR
	s := h.scanner()
	round(t, s)
	if _, err := s.Claimed(300); !errors.Is(err, ErrCannotLook) {
		t.Errorf("parent unreadable: %v; want ErrCannotLook", err)
	}
	h.process(120, 1, "tracer/iormesh", 50)
	h.addMap(1200, "target_map", 16384, false)
	fds := filepath.Join(h.proc, "120", "fd")
	mustDo(t, os.RemoveAll(fds))
	mustWrite(t, fds, 0o600) // a read of the directory fails with ENOTDIR
	if err := s.Round(); !errors.Is(err, ErrCannotLook) || !strings.Contains(err.Error(), "tracer 120") {
		t.Errorf("tracer's descriptors unreadable: %v; want ErrCannotLook naming tracer 120", err)
	}
}

// TestOpenFails: a map that cannot be opened for another reason than its
// end makes the round fail.
func TestOpenFails(t *testing.T) {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	h.addMap(7, "target_map", 16384, false)
	h.k.openErr = unix.EPERM
	if err := h.scanner().Round(); !errors.Is(err, ErrCannotLook) {
		t.Errorf("%v; want ErrCannotLook", err)
	}
}

// TestClaimedGone: a process gone before its answer is ErrGone, which
// fails no round; a parent gone is no claim.
func TestClaimedGone(t *testing.T) {
	h := newFakeHost(t)
	h.process(1, 0, "tracer/iormesh", 10)
	h.process(300, 299, "other/sshd", 60)
	s := h.scanner()
	round(t, s)
	if _, err := s.Claimed(301); !errors.Is(err, ErrGone) || errors.Is(err, ErrCannotLook) {
		t.Errorf("gone: %v; want ErrGone alone", err)
	}
	if got := ask(t, s, 300); got != Free {
		t.Errorf("parent gone: %v, want free", got)
	}
}

// TestStatusParse: a status without NStgid is an error, not a process of
// the host's namespace; a comm with ") (" does not shift the start.
func TestStatusParse(t *testing.T) {
	h := newFakeHost(t)
	h.process(5, 1, "other/sshd", 42)
	p := procFS(h.proc)
	if start, err := p.startTicks(5); err != nil || start != 42 {
		t.Errorf("start %d, %v; want 42", start, err)
	}
	mustDo(t, os.WriteFile(filepath.Join(h.proc, "5", "status"), []byte("Uid:\t0\t0\t0\t0\nPPid:\t1\n"), 0o600))
	if _, err := p.readStatus(5); err == nil {
		t.Error("a status without NStgid was read")
	}
}
