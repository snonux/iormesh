package claims

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"slices"

	"golang.org/x/sys/unix"
)

// The claims are the kernel maps of the other live sessions (decision
// #55): what a session traces is what its target_map and follow_map hold,
// and those end with it, after kill -9 too. A Scanner finds them by map
// id, trusts one only if a verified tracer holds it, and answers whether a
// process is claimed. Its caller holds the lock (Lock) from Round to the
// last take-on of the round.

// Map is one map opened read-only.
type Map interface {
	Info() MapInfo
	// Lookup reads key's value; ok false if there is none.
	Lookup(key uint32) (value []byte, ok bool, err error)
	// FD is its descriptor in the scanner's process, which a holder search
	// of that process must not take for a holder; -1 for none.
	FD() int
	Close() error
}

// kernel is what a Scanner needs of bpf(2): the real calls, or a fake.
type kernel interface {
	MapIDs() ([]uint32, error)
	Open(id uint32) (Map, error)
}

// realKernel is bpf(2) itself.
type realKernel struct{}

func (realKernel) MapIDs() ([]uint32, error) { return MapIDs() }

func (realKernel) Open(id uint32) (Map, error) {
	m, err := openKernelMap(id)
	if err != nil {
		return nil, err
	}
	return m, nil
}

// bpfMapTypeHash is BPF_MAP_TYPE_HASH.
const bpfMapTypeHash = 1

// Signature says whether info is a session's claim map: a hash map named
// target_map or follow_map, keyed by a 4-byte pid, with a BTF object.
// Only CAP_BPF loads BTF (v5.14 bpf_btf_load) and only CAP_SYS_ADMIN gets
// one by id, so no unprivileged user makes such a map, also where
// unprivileged BPF is allowed.
func Signature(info MapInfo) bool {
	name := info.MapName()
	return (name == "target_map" || name == "follow_map") && info.Type == bpfMapTypeHash &&
		info.KeySize == 4 && info.BTFID != 0
}

// ErrCannotLook: the session cannot tell what the other sessions trace,
// so it follows nothing this round (decision #55).
var ErrCannotLook = errors.New("cannot see what other iormesh sessions trace")

// Verdict is whether a process may be followed.
type Verdict int

const (
	// Free: no other session traces it.
	Free Verdict = iota
	// Claimed: another session traces it.
	Claimed
	// Wait: it has no entry, but its parent has one in another session,
	// whose fork hook may not have run yet; ask again next round.
	Wait
)

// tracer is a verified tracer: a root iormesh process that holds
// signature maps.
type tracer struct {
	pid   uint32
	start uint64
	// same: it runs the session's own executable, so its words mean what
	// maps.h says; another build's entries count whatever they hold.
	same bool
	// ns is its PID namespace, at depth below the session's.
	ns    FileID
	depth int
	maps  []Map
	// follows: its follow_map has room for more than one process.
	follows bool
	// lockChecked and holdsLock: whether it holds the session's lock file,
	// looked at once it follows.
	lockChecked, holdsLock bool
}

// known is what a Scanner remembers of one map id: nothing for a map that
// is not a claim (no signature, or not a tracer's), else its tracer.
type known struct{ t *tracer }

// Scanner answers claim questions for one session.
type Scanner struct {
	proc    procFS
	k       kernel
	root    uint32
	self    uint32
	selfExe FileID
	lock    FileID
	nsUp    func(pid uint32, up int) (FileID, error)
	known   map[uint32]known
	tracers map[uint32]*tracer
	// waited holds the round in which each process, by pid and start,
	// first waited for its parent's session (Claimed); round counts the
	// rounds. An entry older than the last round is dropped, so the map
	// holds at most two rounds' askers.
	waited map[[2]uint64]uint64
	round  uint64
}

// NewScanner is a Scanner for this process on the real /proc and bpf(2),
// whose lock file is lock.
func NewScanner(lock FileID) (*Scanner, error) {
	p := procFS("/proc")
	self := uint32(os.Getpid())
	exe, _, err := p.exe(self)
	if err != nil {
		return nil, fmt.Errorf("%w: own executable: %v", ErrCannotLook, err)
	}
	return newScanner(p, realKernel{}, 0, self, exe, lock), nil
}

func newScanner(p procFS, k kernel, root, self uint32, exe, lock FileID) *Scanner {
	return &Scanner{proc: p, k: k, root: root, self: self, selfExe: exe, lock: lock, nsUp: p.pidNSUp,
		known: map[uint32]known{}, tracers: map[uint32]*tracer{}, waited: map[[2]uint64]uint64{}}
}

// String lists the tracers the Scanner knows, with their maps' ids, for
// tests and failure messages.
func (s *Scanner) String() string {
	var out []string
	for pid, t := range s.tracers {
		var ids []uint32
		for id, k := range s.known {
			if k.t == t {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		out = append(out, fmt.Sprintf("tracer %d (depth %d, same build %v, follows %v): maps %v",
			pid, t.depth, t.same, t.follows, ids))
	}
	slices.Sort(out)
	return fmt.Sprintf("%d map ids known; %v", len(s.known), out)
}

// Close closes every map the Scanner holds.
func (s *Scanner) Close() {
	for pid := range s.tracers {
		s.drop(pid)
	}
}

// drop forgets tracer pid and closes its maps, so they and their ids go
// with it.
func (s *Scanner) drop(pid uint32) {
	t := s.tracers[pid]
	for id, k := range s.known {
		if k.t == t {
			delete(s.known, id)
		}
	}
	for _, m := range t.maps {
		_ = m.Close()
	}
	delete(s.tracers, pid)
}

// Round brings the Scanner up to date: it forgets tracers that have
// exited, then finds every new map's tracer. An error is ErrCannotLook:
// the round must follow nothing.
func (s *Scanner) Round() error {
	s.round++
	for inc, r := range s.waited {
		if r+1 < s.round {
			delete(s.waited, inc)
		}
	}
	for pid, t := range s.tracers {
		if start, err := s.proc.startTicks(pid); err != nil || start != t.start {
			s.drop(pid)
		}
	}
	ids, err := s.k.MapIDs()
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCannotLook, err)
	}
	for id := range s.known {
		if !slices.Contains(ids, id) {
			delete(s.known, id)
		}
	}
	fresh := map[uint32]Map{}
	for _, id := range ids {
		if _, ok := s.known[id]; ok {
			continue
		}
		m, err := s.k.Open(id)
		if errors.Is(err, unix.ENOENT) {
			continue // gone since the listing
		}
		if err != nil {
			for _, f := range fresh {
				_ = f.Close()
			}
			return fmt.Errorf("%w: %v", ErrCannotLook, err)
		}
		if !Signature(m.Info()) {
			s.known[id] = known{}
			_ = m.Close()
			continue
		}
		fresh[id] = m
	}
	if err := s.place(fresh); err != nil {
		return err
	}
	return s.checkDomain()
}

// place finds the holders of fresh, the new signature maps: first among
// the processes that may be tracers, then among all of root's. A map a
// verified tracer holds joins it; one only other processes of root hold is
// no claim; one nobody visible holds is unaccounted, an error, and is
// looked at again next round.
func (s *Scanner) place(fresh map[uint32]Map) error {
	if len(fresh) == 0 {
		return nil
	}
	pids, err := s.proc.pidsOf(s.root)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrCannotLook, err)
	}
	own := s.ownFDs(fresh)
	var others []uint32
	for _, pid := range pids {
		if len(fresh) == 0 {
			return nil
		}
		ok, same, err := s.verify(pid)
		if err != nil || !ok {
			others = append(others, pid)
			continue
		}
		if err := s.join(pid, same, fresh, own); err != nil {
			for _, m := range fresh {
				_ = m.Close()
			}
			return err
		}
	}
	for _, pid := range others {
		if len(fresh) == 0 {
			return nil
		}
		held, err := s.proc.mapFDs(pid, own[pid])
		if err != nil {
			continue // gone, or not a holder we could read
		}
		for id, m := range fresh {
			if held[id] {
				s.known[id] = known{}
				_ = m.Close()
				delete(fresh, id)
			}
		}
	}
	var missing []uint32
	for id, m := range fresh {
		_ = m.Close()
		missing = append(missing, id)
	}
	if len(missing) == 0 {
		return nil
	}
	slices.Sort(missing)
	return fmt.Errorf("%w: no tracer it can see holds map %v", ErrCannotLook, missing)
}

// verify says whether pid is a tracer: all four uids root's, and its
// executable the session's own file or one named iormesh. same says the
// former.
func (s *Scanner) verify(pid uint32) (ok, same bool, err error) {
	exe, name, err := s.proc.exe(pid)
	if err != nil {
		return false, false, err
	}
	same = exe == s.selfExe
	if !same && name != "iormesh" {
		return false, false, nil
	}
	st, err := s.proc.readStatus(pid)
	if err != nil {
		return false, false, err
	}
	for _, u := range st.uids {
		if u != s.root {
			return false, false, nil
		}
	}
	return true, same, nil
}

// ownFDs are the descriptors the scanner holds itself, the maps of fresh
// and of every tracer, by its pid: they make it no holder of anything.
func (s *Scanner) ownFDs(fresh map[uint32]Map) map[uint32]map[int]bool {
	fds := map[int]bool{}
	for _, m := range fresh {
		fds[m.FD()] = true
	}
	for _, t := range s.tracers {
		for _, m := range t.maps {
			fds[m.FD()] = true
		}
	}
	return map[uint32]map[int]bool{s.self: fds}
}

// join gives tracer pid the maps of fresh it holds, and makes its record
// if it has none yet. own are descriptors that make no holder (ownFDs). An
// error is one its maps cannot be read with.
func (s *Scanner) join(pid uint32, same bool, fresh map[uint32]Map, own map[uint32]map[int]bool) error {
	held, err := s.proc.mapFDs(pid, own[pid])
	if err != nil {
		return nil // gone meanwhile: its maps are unaccounted, or someone else's
	}
	t := s.tracers[pid]
	for id, m := range fresh {
		if !held[id] {
			continue
		}
		if t == nil {
			if t, err = s.newTracer(pid, same); err != nil {
				return err
			}
		}
		t.maps = append(t.maps, m)
		if m.Info().MapName() == "follow_map" && m.Info().MaxEntries > 1 {
			t.follows = true
		}
		s.known[id] = known{t: t}
		delete(fresh, id)
	}
	return nil
}

// newTracer records tracer pid: its incarnation and PID namespace.
func (s *Scanner) newTracer(pid uint32, same bool) (*tracer, error) {
	start, err := s.proc.startTicks(pid)
	if err != nil {
		return nil, fmt.Errorf("%w: tracer %d: %v", ErrCannotLook, pid, err)
	}
	st, err := s.proc.readStatus(pid)
	if err != nil {
		return nil, fmt.Errorf("%w: tracer %d: %v", ErrCannotLook, pid, err)
	}
	ns, err := s.proc.pidNS(pid)
	if err != nil {
		return nil, fmt.Errorf("%w: tracer %d: %v", ErrCannotLook, pid, err)
	}
	t := &tracer{pid: pid, start: start, same: same, ns: ns, depth: len(st.nstgid) - 1}
	s.tracers[pid] = t
	return t, nil
}

// checkDomain fails if another tracer follows without holding the
// session's lock file: it decides under another lock, or none.
func (s *Scanner) checkDomain() error {
	for pid, t := range s.tracers {
		if pid == s.self || !t.follows {
			continue
		}
		if !t.lockChecked {
			held, err := s.proc.holds(pid, s.lock)
			if err != nil {
				return fmt.Errorf("%w: tracer %d: %v", ErrCannotLook, pid, err)
			}
			t.lockChecked, t.holdsLock = true, held
		}
		if !t.holdsLock {
			return fmt.Errorf("%w: iormesh pid %d follows without this session's lock file "+
				"(another mount namespace, or an older iormesh)", ErrCannotLook, pid)
		}
	}
	return nil
}

// Claimed answers for pid, a process of the session's PID namespace: is
// it, or its parent, in another tracer's maps? A process whose parent
// alone is waits: asked again in the next round, by when the fork hook of
// its creator's session has run, it is free, as it was forked before that
// session took its parent on (decision #55). Asked only later, it waits
// once more. An error is ErrCannotLook.
func (s *Scanner) Claimed(pid uint32) (Verdict, error) {
	st, err := s.proc.readStatus(pid)
	if err != nil {
		return Free, fmt.Errorf("%w: pid %d: %v", ErrCannotLook, pid, err)
	}
	if c, err := s.inMaps(pid, st.nstgid); c || err != nil {
		return Claimed, err
	}
	if st.ppid == 0 {
		return Free, nil
	}
	pst, err := s.proc.readStatus(st.ppid)
	if err != nil {
		return Free, nil // the parent has gone: its fork hook ran long ago
	}
	if c, err := s.inMaps(st.ppid, pst.nstgid); !c || err != nil {
		return Free, err
	}
	start, err := s.proc.startTicks(pid)
	if err != nil {
		return Free, fmt.Errorf("%w: pid %d: %v", ErrCannotLook, pid, err)
	}
	inc := [2]uint64{uint64(pid), start}
	if r, ok := s.waited[inc]; ok && r < s.round {
		delete(s.waited, inc)
		return Free, nil
	}
	s.waited[inc] = s.round
	return Wait, nil
}

// inMaps says whether pid, whose NStgid is nstgid, has an entry that
// counts in another tracer's maps.
func (s *Scanner) inMaps(pid uint32, nstgid []uint32) (bool, error) {
	for tpid, t := range s.tracers {
		if tpid == s.self {
			continue
		}
		key, ok, err := s.keyIn(t, pid, nstgid)
		if err != nil {
			return false, err
		}
		if !ok {
			continue
		}
		for _, m := range t.maps {
			v, ok, err := m.Lookup(key)
			if err != nil {
				return false, fmt.Errorf("%w: map of tracer %d: %v", ErrCannotLook, tpid, err)
			}
			if ok && counts(t, v) {
				return true, nil
			}
		}
	}
	return false, nil
}

// keyIn is pid's number in t's PID namespace, the key t's maps use; ok
// false if pid is not in that namespace or below it, where t cannot trace
// it. t is visible, so its namespace is the session's or below it.
func (s *Scanner) keyIn(t *tracer, pid uint32, nstgid []uint32) (uint32, bool, error) {
	if len(nstgid) <= t.depth {
		return 0, false, nil
	}
	if t.depth == 0 {
		return nstgid[0], true, nil
	}
	ns, err := s.nsUp(pid, len(nstgid)-1-t.depth)
	if err != nil {
		return 0, false, fmt.Errorf("%w: PID namespace of %d: %v", ErrCannotLook, pid, err)
	}
	return nstgid[t.depth], ns == t.ns, nil
}

// counts says whether value, an entry of t's, claims its process. The
// word's state is the first 8 bytes' top two bits (maps.h); NONE is a
// withdrawn entry. Only the session's own build is known to mean that.
func counts(t *tracer, value []byte) bool {
	if !t.same || len(value) < 8 {
		return true
	}
	return binary.NativeEndian.Uint64(value)>>62 != 0
}
