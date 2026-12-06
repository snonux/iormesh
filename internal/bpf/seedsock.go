package bpf

import (
	"errors"
	"fmt"
	"io"
	"syscall"
	"unsafe"

	bpf "github.com/aquasecurity/libbpfgo"
)

// The session-start seeding (internal/c/sock.c, iormesh_seed_listen and
// iormesh_seed_sock; decision #35, task cm4): the two task-file iterators
// and the map that carries the first one's listeners to the second.
const (
	seedListenProg    = "iormesh_seed_listen"
	seedSockProg      = "iormesh_seed_sock"
	seedListenMapName = "seed_listen_map"
	// activatePassProg is the activation pass (internal/c/activate.c,
	// decision #51), a task iterator.
	activatePassProg = "iormesh_activate_pass"
)

// ActivationPass activates every process taken on that has not made an
// event of its own yet, one blocked in accept for one, so its activation
// record is in the ring (decision #51). SeedSockets runs it first; it is
// also what bounds a held fork record's wait (internal/cli).
func (t *Tracer) ActivationPass() error {
	if t.closed() {
		return errClosed
	}
	return t.runIter(activatePassProg)
}

// ActivationPassFor runs the activation pass for pid's sake: the session
// holds pid's fork record until its process's activation record, and a
// process that makes no event of its own would hold it until the session
// ends. The pass walks every task, so it activates pid's process, if it
// waits, with all others.
func (t *Tracer) ActivationPassFor(uint32) error { return t.ActivationPass() }

// SeedSockets registers every TCP socket the traced processes already
// hold — opened before the session, or before a process became a target —
// and has the kernel emit one initial snapshot of each into the ring
// buffer (a tcp_state record with oldstate TCP_STATE_INITIAL_CLIENT or
// _SERVER), so its reads and writes name a connection from here on. A
// socket registered already (a connect or accept of the session, an
// earlier seeding) is left alone, so calling it again after adding a
// target seeds only what is new. Call it after the probes attached and
// the targets are in target_map: a socket seeded before the state
// tracepoint ran could close unseen.
//
// It empties seed_listen_map, runs the activation pass (ActivationPass),
// the listener pass, then the socket pass: each iterator is read
// to the end once — the programs
// write nothing to the reader, their work is the visit.
// It empties the map again afterwards, so the addresses and ports of
// listeners that belong to no target do not stay in the kernel until
// the next seeding.
//
// The records go into the ring buffer while the caller may not be
// draining it (session.start seeds before its loop runs): the 16 MiB
// ring holds about 140,000 of them. Past that a record is dropped and
// counted like any ring drop; its socket stays registered, so its later
// state changes still arrive, but its reads and writes name no
// connection until one of them does.
//
// The session calls it on a goroutine beside its loop (decision #54), so
// it may run while the loop makes other calls of the tracer, an activation
// pass among them (runIter), but never while Close runs: the session waits
// for it first.
func (t *Tracer) SeedSockets() (err error) {
	if t.closed() {
		return errClosed
	}
	t.seedMu.Lock()
	defer t.seedMu.Unlock()
	listeners, err := t.module.GetMap(seedListenMapName)
	if err != nil {
		return fmt.Errorf("get %s: %w", seedListenMapName, err)
	}
	if err := clearMap(listeners); err != nil {
		return fmt.Errorf("empty %s: %w", seedListenMapName, err)
	}
	defer func() {
		if cerr := clearMap(listeners); cerr != nil {
			err = errors.Join(err, fmt.Errorf("empty %s: %w", seedListenMapName, cerr))
		}
	}()
	for _, name := range []string{activatePassProg, seedListenProg, seedSockProg} {
		if err := t.runIter(name); err != nil {
			return err
		}
	}
	return nil
}

// runIter reads the task or task-file iterator name to the end. Each call
// makes its own iterator instance (BPFLink.Reader, bpf_iter_create) from
// the program's one link (iterLink), so two runs of one program, or of
// two, may overlap: the session seeds beside its loop (decision #54)
// while the loop may run an activation pass.
func (t *Tracer) runIter(name string) (err error) {
	link, err := t.iterLink(name)
	if err != nil {
		return err
	}
	r, err := link.Reader()
	if err != nil {
		return fmt.Errorf("open %s: %w", name, err)
	}
	defer func() { err = errors.Join(err, r.Close()) }()
	if err := drainIter(r); err != nil {
		return fmt.Errorf("run %s: %w", name, err)
	}
	return nil
}

// iterLink returns the link of the iterator program name, attached on the
// first call and kept for the tracer's life. libbpfgo's AttachIter appends
// every link it makes to the module's list and BPFLink.Destroy never
// removes it, so an attach and detach per pass left a dead BPFLink in that
// list for every pass (task vt4): a session that seeds on every target
// change and runs an activation pass per held fork would grow it without
// bound. One link per program keeps the list at three. A link is no
// iteration state, only the attachment: each pass reads its own instance
// (runIter), which starts at the first task, so nothing carries over
// between passes. Module.Close detaches the links with the rest. iterMu
// guards the map and, as AttachIter appends to the module's list without
// a lock of its own, the attach.
func (t *Tracer) iterLink(name string) (*bpf.BPFLink, error) {
	t.iterMu.Lock()
	defer t.iterMu.Unlock()
	if link, ok := t.iterLinks[name]; ok {
		return link, nil
	}
	link, err := t.attachIter(name)
	if err != nil {
		return nil, err
	}
	if t.iterLinks == nil {
		t.iterLinks = make(map[string]*bpf.BPFLink)
	}
	t.iterLinks[name] = link
	return link, nil
}

// attachIter attaches the iterator program name. Only iterLink calls it,
// holding iterMu. A function of its own to keep iterLink simple: only root
// tests reach either, so the unprivileged coverage run counts both as
// untested (vt4's review).
func (t *Tracer) attachIter(name string) (*bpf.BPFLink, error) {
	prog, err := t.module.GetProgram(name)
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", name, err)
	}
	link, err := prog.AttachIter(bpf.IterOpts{})
	if err != nil {
		return nil, fmt.Errorf("attach %s: %w", name, err)
	}
	return link, nil
}

// drainIter reads r until EOF. An iterator's read returns 0 at the end.
// EINTR retries, and so does EAGAIN: the kernel's bpf_seq_read
// (kernel/bpf/bpf_iter.c, since 5.8, so on el9) returns it when one
// read() visited MAX_ITER_OBJECTS (1M) objects without producing output
// — the seed programs never write any — and the walk resumes where it
// stopped on the next read. Ending there would leave every host with a
// million open files in view unseeded.
func drainIter(r io.Reader) error {
	buf := make([]byte, 4096)
	for {
		n, err := r.Read(buf)
		switch {
		case errors.Is(err, syscall.EINTR), errors.Is(err, syscall.EAGAIN):
			continue
		case err != nil:
			return err
		case n == 0:
			return nil
		}
	}
}

// clearMap deletes every key of m. Keys are collected first, so the
// deletes never disturb the walk.
func clearMap(m *bpf.BPFMap) error {
	var keys [][]byte
	it := m.Iterator()
	for it.Next() {
		keys = append(keys, append([]byte(nil), it.Key()...))
	}
	if err := it.Err(); err != nil {
		return err
	}
	for _, k := range keys {
		if err := m.DeleteKey(unsafe.Pointer(&k[0])); err != nil && !errors.Is(err, syscall.ENOENT) {
			return err
		}
	}
	return nil
}
