package bpf

import (
	"fmt"
	"time"

	"git.buetow.org/iormesh/internal/types"
)

// maxBatch bounds one Records batch: large enough that a burst crosses
// the channel (and wakes its reader) once per few hundred records instead
// of once per record, small enough that a stop or a loss poll waits for
// little work.
const maxBatch = 256

// batchPause is how long the reader lets records gather after it drained
// the ring. A reader that keeps up would otherwise be woken for nearly
// every record — each wakeup an epoll return, a futex and a scheduler
// round trip costing more CPU than the record's whole handling (task
// wc4) — while a pause lets the next batch fill. At the ~2 M records/s
// of a four-thread syscall-burst it gathers ~400 records of ~40 bytes,
// nothing next to the 16 MiB ring, so the pause never turns into loss;
// and it delays a record by at most this much, nothing next to the
// correlator's own hold-back.
const batchPause = 200 * time.Microsecond

// startReader maps event_map (ringReader) and starts the goroutine that
// turns its records into batches of typed ones on t.records. buffer is
// how many decoded records may wait for the consumer, in batches; a full
// channel stops the reading, the ring fills and the kernel counts drops.
func (t *Tracer) startReader(buffer int) error {
	if buffer <= 0 {
		buffer = defaultBuffer
	}
	m, err := t.module.GetMap(ringbufMapName)
	if err != nil {
		return fmt.Errorf("ring buffer %s: %w", ringbufMapName, err)
	}
	if t.ring, err = newRingReader(m.FileDescriptor(), int(m.MaxEntries())); err != nil {
		return fmt.Errorf("ring buffer %s: %w", ringbufMapName, err)
	}
	t.records = make(chan []any, max(1, buffer/maxBatch))
	// Room for every batch that can be in flight, so Release never blocks.
	t.spent = make(chan []any, cap(t.records)+2)
	t.decoded.Add(1)
	go t.readLoop()
	return nil
}

// readLoop reads the ring until Close. It sends a batch of whatever was
// committed, up to maxBatch — one channel handoff per batch instead of
// per record (task wc4, decision #25). After a full batch it reads on at
// once; after a partial one it lets the next batch gather for batchPause;
// on an empty ring it blocks in epoll, woken by the kernel, so an idle
// trace costs nothing. A failing epoll ends the stream: the consumer then
// sees Records close and stops the trace with an error instead of
// silently tracing nothing.
func (t *Tracer) readLoop() {
	defer t.decoded.Done()
	defer close(t.records)
	for !t.stopping() {
		batch := t.collect()
		if len(batch) > 0 && !t.deliver(batch) || !t.sendMark() {
			return
		}
		switch {
		case len(batch) == maxBatch:
		case len(batch) > 0:
			time.Sleep(batchPause)
		default:
			if t.ring.wait(pollTimeoutMs) != nil {
				return
			}
		}
	}
}

// DrainMark is what MarkDrain puts into Records. It is no kernel record.
type DrainMark struct{}

// MarkDrain has the reader put a DrainMark into Records, in a batch of
// its own, after every record that has its place in the ring now. The
// kernel gives records their places in the order it reserves them, and
// the reader takes them in that order and waits for one still being
// written. It promises nothing about records reserved after the call.
// What a process does itself comes before a mark asked for once its whole
// group has ended (target.ProcFS.Ended), which is later than its exit
// record and than PF_EXITING. Its TCP sockets may change state after
// that, and their records name it. Records the kernel dropped come
// nowhere. An idle ring's mark comes within pollTimeoutMs. A later call
// before the mark came moves it. Call it before Close.
func (t *Tracer) MarkDrain() error {
	if t.closed() {
		return errClosed
	}
	t.mark.Store(t.ring.produced() + 1)
	return nil
}

// sendMark delivers the mark asked for once the records before it were;
// false when Close came first. If the mark moved meanwhile, the next call
// delivers it.
func (t *Tracer) sendMark() bool {
	at := t.mark.Load()
	if at == 0 || t.ring.consumed()+1 < at || !t.mark.CompareAndSwap(at, 0) {
		return true
	}
	return t.deliver(append(t.emptyBatch(), DrainMark{}))
}

// collect decodes up to maxBatch committed records into a recycled
// batch, counting those that do not decode. An empty batch goes back to
// the stock at once.
func (t *Tracer) collect() []any {
	t.reclaim()
	batch := t.emptyBatch()
	t.ring.read(maxBatch, func(raw []byte) { batch = t.add(batch, raw) })
	if len(batch) == 0 {
		t.free = append(t.free, batch)
		return nil
	}
	return batch
}

// Release hands a batch from Records back once every record in it has
// been handled: neither the batch nor its records may be touched after.
// The reader returns the records to their decoders' pools itself, so a
// record's sync.Pool Put and its next Get run on the same goroutine and
// mostly hit the same P's local cache, instead of the consumer's Put
// leaving every Get of the reader to steal from another P — and the
// batch's array is reused instead of grown anew per batch (task ud4,
// decision #25's budget). If the reader is gone or behind, the batch is
// recycled here.
func (t *Tracer) Release(batch []any) {
	select {
	case t.spent <- batch:
	default:
		recycleAll(batch)
	}
}

// reclaim recycles the records of every batch released since the last
// call and keeps the emptied batches.
func (t *Tracer) reclaim() {
	for {
		select {
		case b := <-t.spent:
			recycleAll(b)
			t.free = append(t.free, b[:0])
		default:
			return
		}
	}
}

// emptyBatch takes an empty batch from the stock, or makes one.
func (t *Tracer) emptyBatch() []any {
	if n := len(t.free); n > 0 {
		b := t.free[n-1]
		t.free = t.free[:n-1]
		return b
	}
	return make([]any, 0, maxBatch)
}

// recycleAll returns every record of batch to its pool and clears the
// batch, so the reused array holds no stale pointers.
func recycleAll(batch []any) {
	for _, rec := range batch {
		types.Recycle(rec)
	}
	clear(batch)
}

// deliver sends batch to the consumer; false when Close came first.
func (t *Tracer) deliver(batch []any) bool {
	select {
	case t.records <- batch:
		return true
	case <-t.done:
		return false
	}
}

// stopping reports whether Close has begun.
func (t *Tracer) stopping() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

// add decodes r onto batch, or counts why it cannot. A test's forced loss
// (Config.TestLoseForks) drops a new process's fork record here and counts
// it, as a full ring would have lost it (decision #57).
func (t *Tracer) add(batch []any, r []byte) []any {
	rec, why := decode(r)
	if why != decodedOK {
		t.losses.count(why)
		return batch
	}
	if t.loseForks && newProcessFork(rec) {
		t.losses.forced.Add(1)
		types.Recycle(rec)
		return batch
	}
	return append(batch, rec)
}

// newProcessFork says whether rec is the fork record of a new process: a
// new thread's has another tid than its pid, and a record whose creator is
// its own pid is no new process's either.
func newProcessFork(rec any) bool {
	f, ok := rec.(*types.TaskNewtaskEvent)
	return ok && f.Pid == f.Tid && f.CreatorPid != f.Pid
}

// Close stops the trace and closes Records; records in flight are dropped.
// It is safe to call more than once. The reader goes first (it notices
// done within pollTimeoutMs, or at once when blocked on a full Records),
// then its mapping, then the Java mark's links (DetachJavaMarks, which
// libbpfgo does not track), then libbpfgo's Module.Close, which detaches
// every link still attached and frees the object — so links are never
// destroyed here a second time: a failed bpf_link__destroy has already freed the
// link, and destroying it again would be a double free.
func (t *Tracer) Close() error {
	var err error
	t.closing.Do(func() {
		close(t.done)
		t.decoded.Wait()
		if t.ring != nil {
			err = t.ring.close()
		}
		// The Java mark's uprobe_multi links are not the module's: libbpfgo
		// does not record them, so they are destroyed here, once each.
		t.detachAllJavaMarks()
		if t.module != nil {
			t.module.Close()
		}
	})
	return err
}
