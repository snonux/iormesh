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
}

// Ring is the reader side of one agent ring. It is the ring's only
// reader and must be used from one goroutine; the agent's writers run
// concurrently in the JVM.
type Ring struct {
	mem    []byte
	hdr    Header
	tail   uint64
	mask   uint64
	losses Losses  // reader-side counters (Unknown, Malformed)
	err    error   // sticky ErrCorrupt
	owner  uint32  // the file's uid
	batch  []entry // DrainTo's records, reused between drains
	// path names the file, and dev and ino are the inode it was mapped
	// from: Remove unlinks the name only while it still names that inode.
	path     string
	dev, ino uint64
	// file is the mapped file, open for the lock it holds (lockRing).
	file *os.File
}

// Open maps the ring file read-write (the reader zeroes what it consumed
// and moves the tail), checks its header and bumps its reader epoch, so
// the agent resends what an earlier reader consumed (announce). Open a
// ring once per session: every open costs the JVM such a resend.
// ErrNotReady means the agent
// has not finished the header yet; retry. A file shorter than the header
// is also ErrNotReady: the agent has created but not yet sized it.
// ErrBusy means another reader has the ring (lockRing): nothing was
// mapped or changed; retry.
func Open(path string) (*Ring, error) {
	return OpenOwned(path, nil)
}

// OpenOwned is Open with the file's owner checked before anything is
// mapped: owner gets the uid from fstat of the open descriptor, and an
// error from it rejects the file unmapped.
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
	r, err := openLocked(f, st, path, owner)
	if err != nil {
		_ = f.Close() // and with it the lock, if it was taken
		return nil, err
	}
	return r, nil
}

// openLocked is OpenOwned on the open file f, which the ring it returns
// keeps. The owner is checked before the lock is taken, and the lock
// before anything is mapped.
func openLocked(f *os.File, st syscall.Stat_t, path string, owner func(uid uint32) error) (*Ring, error) {
	if owner != nil {
		if err := owner(st.Uid); err != nil {
			return nil, err
		}
	}
	if err := lockRing(f, path); err != nil {
		return nil, err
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
	if err := guarded(r.announce); err != nil {
		_ = syscall.Munmap(mem)
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return r, nil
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

// Close unmaps the ring, then lets the next reader have it. The file stays: a later session reads a live
// JVM's ring again (task 5j4); Remove deletes it once the JVM is dead
// (task 2j4).
func (r *Ring) Close() error {
	if r.mem == nil {
		return nil
	}
	err := syscall.Munmap(r.mem)
	r.mem = nil
	return errors.Join(err, r.file.Close())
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

// Losses returns the cumulative loss counters: the agent's, read from the
// header now, and the reader's own.
func (r *Ring) Losses() Losses {
	l := r.losses
	if err := guarded(func() error { l = r.agentLosses(l); return nil }); err != nil {
		r.err = err
		return r.losses
	}
	return l
}

// agentLosses adds the agent's header counters to l.
func (r *Ring) agentLosses(l Losses) Losses {
	l.DroppedBrackets = r.word(offDropped + 8*typeBracket)
	l.DroppedStacks = r.word(offDropped + 8*typeStack)
	l.DroppedThreads = r.word(offDropped + 8*typeThread)
	l.DroppedWatermarks = r.word(offDropped + 8*typeWatermark)
	l.DroppedHooks = r.word(offDropped + 8*typeHook)
	l.DroppedHTTP = r.word(offDropped + 8*typeHTTP)
	l.DroppedDNS = r.word(offDropped + 8*typeDNS)
	l.DroppedClasses = r.word(offDropped + 8*typeClass)
	// PAD and the slots past the last known type: no agent of this
	// format counts there, but a count would still be a loss.
	l.DroppedOther = r.word(offDropped + 8*typePad)
	for t := typeClass + 1; t < droppedSlots; t++ {
		l.DroppedOther += r.word(offDropped + 8*t)
	}
	l.DroppedBytes = r.word(offDroppedBytes)
	l.Abandoned = r.word(offAbandoned)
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
	}
	if r.hdr.Version != Version {
		return fmt.Errorf("version %d, want %d: %w", r.hdr.Version, Version, ErrVersion)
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
