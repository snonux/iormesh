package iormesh.bridge;

import java.lang.invoke.VarHandle;
import java.util.Set;
import java.util.concurrent.ConcurrentHashMap;

/**
 * WATERMARK records: the promise "every bracket that exited before this
 * time is in the ring ahead of this record, or counted as dropped".
 * Brackets are written at exit, so the joiner holds a syscall until a
 * watermark has passed it (docs/implementation.md M3 step 4); without
 * watermarks it would have to guess how long to wait.
 *
 * Why the promise holds: a closing bracket enters its thread in the
 * set of closing threads and sets its {@code closing} to its enter
 * stamp before stamping its exit, and clears both after publishing
 * ({@link #closing}, {@link #leave}). A watermark reads the clock first,
 * then scans that set: a thread not in it (or seen idle) either
 * published already (so its record precedes the watermark's
 * reservation) or will stamp its exit after the scan, hence after the
 * clock read; a thread seen closing lowers the watermark to its enter
 * stamp, which no exit precedes. Watermarks never go backwards. Both
 * sides fence between their volatile access and their clock read
 * (Dekker): the JMM does not order System.nanoTime() against volatiles
 * by itself. The set's insertion is a volatile write the scan's
 * iterator reads (ConcurrentHashMap: an element added before the
 * iterator is created, and not removed, is seen), so the fences order
 * it like the closing store itself.
 *
 * Only closing threads are scanned (task dj4): a tick costs the brackets
 * being written at that instant, not the threads alive. A JVM with tens
 * of thousands of parked (virtual) threads once burned most of a core
 * here, scanning them all every tick.
 *
 * The same thread serves later readers (task 5j4): each tick it polls
 * the ring's reader epoch and, when a reader came after the first one,
 * resends the dictionary records that reader missed ({@link #resync}).
 * With watermark=0 there is no thread and so no resync either.
 *
 * It also notices when nobody reads the ring any more (task ej4): the
 * tail stands still while the ring stays full for DORMANT_AFTER_MS. It
 * then sets Hooks.dormant, and the hooks stop walking stacks for records
 * the ring would drop; it clears the flag through a resync once the tail
 * moves or a reader comes ({@link #doze}). With watermark=0 the agent
 * never goes dormant.
 */
final class Watermarks {
    /**
     * The thread's name, written in its THREAD record: a reader of the
     * trace's thread table can tell its syscalls from the target's by it.
     * The tracer itself does not tag or hide them (decision #27).
     */
    static final String THREAD_NAME = "iormesh-agent-watermark";
    /**
     * The threads writing a record under the watermark promise right now
     * (closing not IDLE, or about to be or just been): the only ones a
     * watermark scans. A thread is in it from {@link #closing} to
     * {@link #leave} only, so it holds no thread longer than a record's
     * write, and needs no pruning.
     */
    private static final Set<Brackets> CLOSING = ConcurrentHashMap.newKeySet();
    private static long last = Long.MIN_VALUE;

    private Watermarks() {}

    /**
     * Marks t closing from stamp; no watermark passes stamp until the
     * caller ends the mark. was is t.closing as the caller read it
     * before its try, which its finally restores with a plain store and
     * then calls {@link #leave}: assigned before anything that can throw
     * (a StackOverflowError on entering this method), so a throw never
     * clears an outer mark nor leaves t closing for good. The caller
     * fences before its clock read (see the class comment). Nested in an
     * open mark (an HTTP marker written inside a probe's record), the
     * older stamp stays in force and t stays in the set: the inner write
     * must not lift the floor the outer record still needs. t enters the
     * set before its mark is stored, so a failed insertion (it allocates)
     * leaves t idle, never closing but unseen.
     */
    static void closing(Brackets t, long was, long stamp) {
        if (was == Brackets.IDLE) {
            CLOSING.add(t);
        }
        t.closing = Math.min(was, stamp);
    }

    /**
     * Takes t out of the set once its caller restored t.closing to was,
     * after the record is published — unless was is an outer mark still
     * open. A remove that never happened (a throw on entering here)
     * leaves an IDLE entry, which lowers no watermark and goes at the
     * thread's next leave.
     */
    static void leave(Brackets t, long was) {
        if (was == Brackets.IDLE) {
            CLOSING.remove(t);
        }
    }

    /**
     * Writes a watermark now if it is newer than the last one; the
     * timer thread and the agent's shutdown hook both call this.
     */
    static synchronized void emit(Ring ring) {
        emit(ring, false);
    }

    /**
     * emit, or with force a watermark even when no newer one is due: the
     * newer of now's and the last one, so watermarks still never go
     * backwards. A resync forces one to close its hook table (resend).
     */
    private static synchronized void emit(Ring ring, boolean force) {
        long now = System.nanoTime();
        // Orders the clock read before the scan's volatile loads, which
        // the JMM alone does not; pairs with the fence in Hooks.close.
        VarHandle.fullFence();
        long w = now;
        for (Brackets b : CLOSING) {
            w = Math.min(w, b.closing);   // IDLE (entering or leaving) lowers nothing
        }
        long v = force ? Math.max(w, last) : w;
        if ((force || w > last) && ring.watermark(v)) {
            last = v;
        }
    }

    /** The least time between two resyncs (Resync.gapNs's default). */
    static final long RESYNC_GAP_NS = 1_000_000_000L;

    /**
     * How long the ring must stay full and unread before the agent goes
     * dormant (task ej4), turned into ticks by {@link #dormantTicks}:
     * long enough that a live tracer stalled by a loaded host is never
     * taken for a gone one, short enough that a JVM outliving its session
     * stops paying its walks soon.
     */
    static final long DORMANT_AFTER_MS = 10_000;

    /**
     * The watermark thread's resync state (task 5j4), touched by that
     * thread only: the reader epoch it last acted on and the ring's tail
     * read just before (what earlier readers consumed), whether a resync
     * was asked for but waits out gapNs since the last one (pending), and
     * whether the hook table still has to be resent (due: a row or the
     * THREAD was dropped last time). Also the dormancy state (task ej4,
     * {@link #doze}): the tail, epoch and drop count of the last tick and
     * how many ticks in a row found the tail still and the ring full.
     */
    static final class Resync {
        long seen;
        long seenTail;
        boolean pending;
        boolean due;
        long gapNs = RESYNC_GAP_NS;
        long lastNs = System.nanoTime() - RESYNC_GAP_NS;
        long dozeTail;
        long dozeEpoch;
        long dozeDropped;
        int stuck;
        int dormantTicks = dormantTicks(10);
    }

    /** DORMANT_AFTER_MS in ticks of intervalMs, at least two. */
    static int dormantTicks(long intervalMs) {
        return (int) Math.max(2, Math.min(Integer.MAX_VALUE, DORMANT_AFTER_MS / intervalMs));
    }

    /**
     * Puts the agent to sleep when nobody reads the ring, and wakes it
     * (task ej4). Asleep after dormantTicks ticks in a row in which the
     * tail did not move, no reader came (the epoch stood) and the ring
     * dropped a record (it is full — the tick's own watermark drops when
     * the app is quiet): the session ended or the tracer died, and every
     * record would be dropped anyway. Awake as soon as the tail moves or
     * the epoch does (a new reader, task 5j4), and a wake asks for a
     * resync, as a new reader does: the reader then gets the dictionary
     * again before brackets that need it, and the drops a dormant agent
     * counted in the header (Hooks.lostDormant) keep the watermarks
     * honest about the time it slept. A repeated agent load wakes it too
     * (resync reads that request, see tick). Reads three header words per
     * tick; app threads read only Hooks.dormant.
     */
    static void doze(Ring ring, Resync s) {
        long tail = ring.consumed();
        long epoch = ring.readerEpoch();
        long dropped = ring.dropped();
        boolean moved = tail != s.dozeTail || epoch != s.dozeEpoch;
        boolean full = dropped != s.dozeDropped;
        s.dozeTail = tail;
        s.dozeEpoch = epoch;
        s.dozeDropped = dropped;
        if (Hooks.dormant) {
            if (moved) {
                wake(s);
            }
            return;
        }
        s.stuck = !moved && full ? s.stuck + 1 : 0;
        if (s.stuck >= s.dormantTicks) {
            Hooks.dormant = true;
        }
    }

    /** Wakes the agent through a resync (see doze). */
    private static void wake(Resync s) {
        Hooks.dormant = false;
        s.stuck = 0;
        s.pending = true;
    }

    /**
     * Resends the dictionary when a reader came after an earlier one or
     * a repeated agent load asked for it (Hooks.requestResync): an earlier
     * reader consumed the HOOK, THREAD, STACK and CLASS records written so
     * far. The first reader needs none — everything it did not consume is
     * still in the ring. An earlier reader is one whose open moved the
     * epoch past 1, or one that consumed records without moving it (a
     * tracer older than 5j4: the tail had moved before the epoch did).
     * The tail is read before the epoch, so a new reader's own drains are
     * never taken for an earlier one's. A resync bumps the generation,
     * which makes each thread's THREAD and each class's CLASS due again
     * at their next bracket or stack, forgets the known stacks so each is
     * written again at its next sighting, and writes the hook table again
     * (resend). App threads pay only what they paid at their first
     * bracket; nothing here waits on them. Bounded: at most one resync per
     * gapNs (a second), however fast readers come; one asked for sooner
     * waits for the gap, never dropped.
     */
    static void resync(Ring ring, Resync s) {
        long tail = ring.consumed();
        long epoch = ring.readerEpoch();
        if (Hooks.resyncRequested()) {
            s.pending = true;
            if (Hooks.dormant) {
                wake(s);   // a new session's load (task ej4)
            }
        }
        if (epoch != s.seen) {
            s.pending |= epoch > 1 || s.seenTail > 0;
            s.seen = epoch;
        }
        s.seenTail = tail;
        long now = System.nanoTime();
        if (s.pending && now - s.lastNs >= s.gapNs) {
            s.pending = false;
            s.lastNs = now;
            Hooks.generation = (Hooks.generation + 1) & Integer.MAX_VALUE;
            StackIds.forget();
            s.due = true;
        }
        if (s.due) {
            s.due = !resend(ring);
        }
    }

    /**
     * Writes the hook table, this thread's THREAD and then a watermark,
     * under emit's lock, so no other watermark lands among the rows: the
     * tracer takes the first WATERMARK after a resent HOOK row as the end
     * of the table (internal/correlate, jvm.tableRead) before it probes
     * the natives the rows name. App threads' records may interleave with
     * the rows; a watermark never does. False if a row or the THREAD was
     * dropped: the next tick tries again (rows repeated are harmless).
     */
    private static synchronized boolean resend(Ring ring) {
        boolean ok = Hooks.writeHooks(ring) & describeSelf(ring);
        if (ok) {
            emit(ring, true);
        }
        return ok;
    }

    /** Writes the watermark thread's THREAD record; false if dropped. */
    private static boolean describeSelf(Ring ring) {
        return ring.thread(Thread.currentThread().getId(), Hooks.state().kernelTid(), 0,
                THREAD_NAME);
    }

    /**
     * Starts the daemon thread that emits a watermark every intervalMs.
     * Its sleeps are the agent's syscalls on the agent's own thread,
     * which it names in a THREAD record (by its name), so a reader of
     * the trace's thread table can tell them from the target's. The
     * tracer itself does not tag or hide them (decision #27). The thread
     * never opens a bracket.
     */
    static void start(Ring ring, long intervalMs) {
        Thread t = new Thread(() -> run(ring, intervalMs), THREAD_NAME);
        t.setDaemon(true);
        t.start();
    }

    private static void run(Ring ring, long intervalMs) {
        Brackets self = Hooks.state();
        self.busy = true;  // whatever it calls is never bracketed
        while (self.described == null) {
            if (describeSelf(ring)) {
                self.described = THREAD_NAME;
            } else if (!pause(intervalMs)) {
                return;
            }
        }
        Resync s = new Resync();
        s.dormantTicks = dormantTicks(intervalMs);
        while (pause(intervalMs)) {
            tick(ring, s);
        }
    }

    /**
     * One tick: dormancy first (doze: a wake asks for a resync, which then
     * runs in the same tick), a resync if a new reader asked for one, then
     * the watermark — but none while a resend is still due (review of 5j4).
     * The tracer takes the first WATERMARK after resent HOOK rows as the
     * table's end and probes the natives of the rows it has: a watermark
     * after a resend whose rows the full ring partly dropped would close
     * a partial table, and the full one resent later would come too late.
     * So watermarks wait until the resend lands whole (resend closes it
     * itself); meanwhile the tracer holds the JVM's syscalls up to its
     * join timeout, as it would with watermarks dropped by the same full
     * ring. A resync that throws (it must not) costs that resync, never
     * the watermarks.
     */
    static void tick(Ring ring, Resync s) {
        try {
            doze(ring, s);
        } catch (Throwable e) {
            Hooks.dormant = false;   // in doubt, awake: costs walks, loses nothing
        }
        try {
            resync(ring, s);
        } catch (Throwable e) {
            s.due = false;
        }
        if (!s.due) {
            emit(ring);
        }
    }

    /** Sleeps; false once interrupted, which ends the thread. */
    private static boolean pause(long ms) {
        try {
            Thread.sleep(ms);
            return true;
        } catch (InterruptedException e) {
            return false;
        }
    }
}
