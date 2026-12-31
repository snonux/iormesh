package agentspool

import (
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// Header is the ring's fixed metadata, as the agent wrote it at create.
type Header struct {
	Version  uint32
	Capacity uint64 // data bytes, a power of two
	// PID is the JVM's pid in its own pid namespace (the file name's).
	PID uint64
	// CreatedMono is CLOCK_MONOTONIC ns when the agent created the ring.
	CreatedMono uint64
	// AtStart: the agent was loaded at the JVM's start (-javaagent,
	// premain), before any of the application's code ran, so the ring
	// has held every HTTP record of the JVM since (task 0s4,
	// decisions.md #62). An older agent, and a live attach, leave it
	// false. With the HTTP records' connection id (version 9, decisions.md
	// #70) the tracer numbers by it the connections open before a session.
	AtStart        bool
	IdentityDigest [32]byte
}

// Ring is the reader side of one agent ring. Once taken (Take) it is the
// ring's only reader. It must be used from one goroutine; the agent's writers run
// concurrently in the JVM.
type Ring struct {
	mem    []byte
	hdr    Header
	tail   uint64
	mask   uint64
	losses Losses // reader-side counters (Unknown, Malformed)
	// base is the agent's drops this session does not count, set at its
	// first Take (based): see takeBase.
	base  counters
	based bool
	err   error   // sticky ErrCorrupt
	owner uint32  // the file's uid
	batch []entry // DrainTo's records, reused between drains
	// path names the file, and dev and ino are the inode it was mapped
	// from: Remove unlinks the name only while it still names that inode.
	path     string
	dev, ino uint64
	// file is the mapped file. It stays open so that Take can lock and
	// check this very inode, also once its name is gone. taken says Take
	// did, and the ring may be read.
	file  *os.File
	taken bool
	// mapped says the ring was opened through its JVM's mappings
	// (FindMapped), not found in a spool of this session's: Remove leaves
	// it to its own spool's scan.
	mapped bool
	// others says another reader consumed records of the ring before
	// the latest Take (ReadByOthers).
	others bool
}

// Open is OpenOwned without an owner check, and Take.
func Open(path string) (*Ring, error) {
	r, err := OpenOwned(path, nil)
	if err != nil {
		return nil, err
	}
	if err := r.Take(); err != nil {
		return nil, errors.Join(err, r.Close())
	}
	return r, nil
}

// OpenOwned maps the ring file and checks its header, but takes and
// changes nothing: a session finds the rings of JVMs it does not trace
// too, and another session may read those. Take makes it readable.
// ErrNotReady means the agent has not finished the header yet; retry. A
// file shorter than the header is also ErrNotReady: the agent has
// created but not yet sized it.
//
// The file's owner is checked before anything is mapped: owner, if not
// nil, gets the uid from fstat of the open descriptor, and an error from
// it rejects the file unmapped.
//
// The tracer runs as root and the spool directory is writable by the
// targets, so the file is opened without following a symlink and must be
// a regular file with one link: mapping a planted link to another file
// read-write would let a target have the tracer zero that file's bytes.
func OpenOwned(path string, owner func(uid uint32) error) (*Ring, error) {
	f, st, err := openRingFile(path)
	if err != nil {
		return nil, err
	}
	r, err := mapRing(f, st, path, owner)
	if err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return r, nil
}

// mapRing is OpenOwned on the open file f, which the ring it returns
// keeps.
func mapRing(f *os.File, st syscall.Stat_t, path string, owner func(uid uint32) error) (*Ring, error) {
	if owner != nil {
		if err := owner(st.Uid); err != nil {
			return nil, err
		}
	}
	if st.Size < headerSize {
		// The agent sizes the file right after creating it: a file this
		// short is one caught in between, not a damaged ring.
		return nil, fmt.Errorf("%s: %d bytes, header not written yet: %w", path, st.Size,
			ErrNotReady)
	}
	mem, err := syscall.Mmap(int(f.Fd()), 0, int(st.Size),
		syscall.PROT_READ|syscall.PROT_WRITE, syscall.MAP_SHARED)
	if err != nil {
		return nil, fmt.Errorf("agentspool: mmap %s: %w", path, err)
	}
	r := &Ring{mem: mem, owner: st.Uid, path: path, dev: st.Dev, ino: st.Ino, file: f}
	if err := guarded(r.checkHeader); err != nil {
		_ = syscall.Munmap(mem)
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
}

// Take makes this session the ring's reader: it locks the file
// (lockRing), checks it again (recheck), bumps its reader epoch, so the
// agent resends what an earlier reader consumed (announce), and, the
// first time, leaves an earlier reader's drops out of Losses (takeBase,
// decision #60). Only then
// may the ring be drained. Take a ring only to read it: every reader
// costs the JVM such a resend. ErrBusy means another session reads the
// ring: nothing was changed; retry. After any other error the ring is
// unlocked and must be closed.
func (r *Ring) Take() error {
	if r.taken {
		return nil
	}
	if r.mem == nil {
		return fmt.Errorf("%s: closed: %w", r.path, ErrNotTaken)
	}
	if err := lockRing(r.file, r.path); err != nil {
		return err
	}
	// Where this reader left the tail: nowhere before its first Take
	// (based is set by that Take's takeBase), so any tail past 0 then
	// was moved by someone else.
	left := r.tail
	if !r.based {
		left = 0
	}
	err := r.recheck()
	if err == nil {
		err = guarded(r.announce)
	}
	if err == nil {
		err = guarded(r.takeBase)
	}
	if err != nil {
		return errors.Join(fmt.Errorf("%s: %w", r.path, err),
			syscall.Flock(int(r.file.Fd()), syscall.LOCK_UN))
	}
	r.taken, r.others = true, r.tail != left
	return nil
}

// ReadByOthers reports whether another reader consumed records of the
// ring before this one's latest Take (task 0s4, decisions.md #62): at
// the first Take the header's tail was past 0, at a Take after a Give
// past where this reader left it. Those records are gone, so this
// reader's view of the JVM's earlier requests is not whole.
func (r *Ring) ReadByOthers() bool {
	return r.others
}

// Give hands the ring over (decision #58): it gives the lock up, so
// another session can take it, and the ring may not be drained until it
// is taken again. Nothing is unlinked, and the mapping stays, for Losses
// and a later Take, which reads on from where the last reader stopped
// (the header's tail) and bumps the epoch, as for any new reader. A ring
// not taken has nothing to give.
func (r *Ring) Give() error {
	if !r.taken {
		return nil
	}
	r.taken = false
	if err := syscall.Flock(int(r.file.Fd()), syscall.LOCK_UN); err != nil {
		return fmt.Errorf("agentspool: unlock %s: %w", r.path, err)
	}
	return nil
}

// recheck checks, with the lock held, what may have changed since the
// ring was opened, and reads on from where its last reader stopped. It
// looks at the open file, so the inode is the one that was checked. No
// link at all is fine, whether the name is gone or names another file by
// now: a JVM deletes its ring as it exits, and the session may learn only
// later that it traces it (the join keeps the process's incarnation).
func (r *Ring) recheck() error {
	var st syscall.Stat_t
	if err := syscall.Fstat(int(r.file.Fd()), &st); err != nil {
		return fmt.Errorf("agentspool: %w", err)
	}
	switch {
	case st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Nlink > 1:
		return fmt.Errorf("has another link by now: %w", ErrNotRing)
	case st.Uid != r.owner:
		return fmt.Errorf("owned by uid %d, by %d when found: %w", st.Uid, r.owner, ErrNotRing)
	case st.Size != int64(len(r.mem)):
		return fmt.Errorf("%d bytes, %d when found: %w", st.Size, len(r.mem), ErrTruncated)
	}
	found := r.hdr
	if err := guarded(r.checkHeader); err != nil {
		return err
	}
	if r.hdr != found {
		return fmt.Errorf("its header changed since it was found: %w", ErrNotRing)
	}
	return nil
}

// lockRing takes the ring's lock: a ring is consumed by its reader, so two
// at once would each lose the records the other took (decision #45). It
// is an exclusive flock of the open file, not waited for. The kernel
// drops it with the descriptor, so also when the tracer is killed, and
// Go opens files close-on-exec, so no child keeps it. Only users who may
// open the ring can take it, its JVM's own user among them, who could
// truncate the ring as well: all that user can block is the reading of
// their own JVM's ring.
func lockRing(f *os.File, path string) error {
	err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return fmt.Errorf("%s: %w", path, ErrBusy)
	}
	if err != nil {
		return fmt.Errorf("agentspool: lock %s: %w", path, err)
	}
	return nil
}

// announce tells the agent a new reader is here (task 5j4): it adds one
// to the header's reader epoch, which the agent's watermark thread polls.
// From the second reader on, the agent then resends its dictionary — the
// hook table, and each thread, stack and class again as it next shows up
// — because the earlier reader consumed the first copy. The add is atomic
// although only one reader has the ring (lockRing): a tracer from before
// that lock does not take it, and must not undo the bump.
func (r *Ring) announce() error {
	atomic.AddUint64((*uint64)(unsafe.Pointer(&r.mem[offEpoch])), 1)
	return nil
}

// openRingFile opens path without following a symlink (and without
// blocking on a FIFO) and requires a regular file with one link.
func openRingFile(path string) (*os.File, syscall.Stat_t, error) {
	var st syscall.Stat_t
	f, err := os.OpenFile(path, os.O_RDWR|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if errors.Is(err, syscall.ELOOP) {
		return nil, st, fmt.Errorf("%s: a symlink: %w", path, ErrNotRing)
	}
	if err != nil {
		return nil, st, fmt.Errorf("agentspool: %w", err)
	}
	if err := syscall.Fstat(int(f.Fd()), &st); err != nil {
		return nil, st, errors.Join(fmt.Errorf("agentspool: %w", err), f.Close())
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFREG || st.Nlink != 1 {
		return nil, st, errors.Join(fmt.Errorf("%s: not a regular file with one link: %w",
			path, ErrNotRing), f.Close())
	}
	return f, st, nil
}

// guarded runs fn, which reads the mapping, with memory faults turned
// into ErrCorrupt instead of a crash: the ring file belongs to the
// traced user, who can truncate it under the tracer's MAP_SHARED mapping,
// and the access past the new end raises SIGBUS. SetPanicOnFault is per
// goroutine, so it is set and restored around the access by the
// goroutine making it. Only the mapping's own reads run inside — never
// a caller's callback, whose nil dereference must stay a crash.
func guarded(fn func() error) (err error) {
	old := debug.SetPanicOnFault(true)
	defer debug.SetPanicOnFault(old)
	defer func() {
		r := recover()
		if r == nil {
			return
		}
		if _, fault := r.(interface{ Addr() uintptr }); !fault {
			panic(r)
		}
		err = fmt.Errorf("fault reading the mapped ring (file truncated?): %w", ErrCorrupt)
	}()
	return fn()
}

// Close unmaps the ring, then closes its file, and with it gives up the
// lock if the ring was taken. The file stays: a later session reads a
// live JVM's ring again (task 5j4); Remove deletes it once the JVM is
// dead (task 2j4).
func (r *Ring) Close() error {
	if r.mem == nil {
		return nil
	}
	err := syscall.Munmap(r.mem)
	r.mem, r.taken = nil, false
	return errors.Join(err, r.file.Close())
}

// RingID names a ring file by its inode: the device and inode it was
// mapped from. The zero RingID names none.
type RingID struct{ Dev, Ino uint64 }

// ID is the inode the ring was mapped from. A session can find one ring
// twice — in its spool and among its JVM's mappings (decision #58) — and
// must open it once: flock is per open file, so a second open's Take
// would find the first one's lock and wait for ever.
func (r *Ring) ID() RingID {
	return RingID{Dev: r.dev, Ino: r.ino}
}

// Owner is the uid owning the ring file: the JVM that created it, unless
// someone else planted it.
func (r *Ring) Owner() uint32 {
	return r.owner
}

// Header returns the ring's header.
func (r *Ring) Header() Header {
	return r.hdr
}

// Pending is the bytes the agent reserved that Drain has not consumed:
// records not yet published, or published since the last Drain. Still
// non-zero after the JVM exited means a writer died mid-record; those
// records are lost.
func (r *Ring) Pending() uint64 {
	var n uint64
	if err := guarded(func() error { n = r.word(offHead) - r.tail; return nil }); err != nil {
		r.err = err
		return 0
	}
	return n
}

// Losses returns the session's loss counters: the agent's, read from the
// header now, less those before the session's base (decision #60,
// takeBase; a ring never taken has none), and the reader's own.
func (r *Ring) Losses() Losses {
	l := r.losses
	if err := guarded(func() error { l = r.agentLosses(l); return nil }); err != nil {
		r.err = err
		return r.losses
	}
	return l
}

// checkHeader validates the header and loads the reader's state from it.
func (r *Ring) checkHeader() error {
	switch m := r.word(0); {
	case m == 0:
		return ErrNotReady
	case m != magic:
		return fmt.Errorf("bad magic %#x: %w", m, ErrCorrupt)
	}
	r.hdr = Header{
		Version:     le.Uint32(r.mem[offVersion:]),
		Capacity:    le.Uint64(r.mem[offCapacity:]),
		PID:         le.Uint64(r.mem[offPID:]),
		CreatedMono: le.Uint64(r.mem[offCreated:]),
		AtStart:     le.Uint64(r.mem[offLoaded:])&loadedAtStart != 0,
	}
	copy(r.hdr.IdentityDigest[:], r.mem[352:384])
	if r.hdr.Version < oldestVersion || r.hdr.Version > Version {
		return fmt.Errorf("version %d, want %d to %d: %w", r.hdr.Version, oldestVersion,
			Version, ErrVersion)
	}
	c := r.hdr.Capacity
	if hs := le.Uint32(r.mem[offHeaderSize:]); hs != headerSize ||
		c < minCapacity || c > maxCapacity || c&(c-1) != 0 {
		return fmt.Errorf("header size %d, capacity %d: %w", hs, c, ErrCorrupt)
	}
	if uint64(len(r.mem)) != headerSize+c {
		return fmt.Errorf("%d bytes for a %d byte ring: %w", len(r.mem), c, ErrTruncated)
	}
	r.mask = c - 1
	r.tail = r.word(offTail)
	if head := r.word(offHead); head < r.tail || head-r.tail > c || r.tail%8 != 0 {
		return fmt.Errorf("head %d, tail %d: %w", head, r.tail, ErrCorrupt)
	}
	return nil
}

// word atomically loads the u64 at off: header counters and framing words
// are written concurrently by the agent. off is 8-aligned and the mapping
// page-aligned, as sync/atomic requires.
func (r *Ring) word(off int) uint64 {
	return atomic.LoadUint64((*uint64)(unsafe.Pointer(&r.mem[off])))
}

func (r *Ring) storeWord(off int, v uint64) {
	atomic.StoreUint64((*uint64)(unsafe.Pointer(&r.mem[off])), v)
}
