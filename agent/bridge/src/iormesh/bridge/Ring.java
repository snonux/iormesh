package iormesh.bridge;

import java.io.IOException;
import java.lang.invoke.MethodHandles;
import java.lang.invoke.VarHandle;
import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.channels.FileChannel;
import java.nio.charset.StandardCharsets;
import java.nio.file.FileSystemException;
import java.nio.file.Files;
import java.nio.file.LinkOption;
import java.nio.file.NoSuchFileException;
import java.nio.file.OpenOption;
import java.nio.file.Path;
import java.nio.file.StandardOpenOption;
import java.nio.file.attribute.BasicFileAttributes;
import java.nio.file.attribute.PosixFilePermissions;
import java.security.SecureRandom;
import java.util.Set;

/**
 * The agent → tracer transport (decision #27): one memory-mapped ring
 * per JVM, a file {@code <spool dir>/<pid>.ring} (or {@code
 * <pid>.<hex>.ring} when another user holds that name, see
 * {@link #create}) in the tracer-owned spool directory, mapped shared
 * by the agent (writers: every target thread that closes a bracket,
 * plus the watermark thread) and the
 * tracer (one reader, internal/agentspool). After {@link #create} a
 * record is plain memory stores and one CAS — no syscall, no allocation
 * for BRACKET and WATERMARK — so the transport adds nothing to the
 * target's syscall story.
 *
 * Layout, little endian (internal/agentspool mirrors it; bump VERSION on
 * any change):
 * <pre>
 *   0    magic "IORMRING", stored last with release: the header is complete
 *   8    version u32           12  header size u32 (4096)
 *   16   capacity u64 (data bytes, a power of two)
 *   24   writer pid u64        32  CLOCK_MONOTONIC ns at create
 *   40   reader epoch u64 — each reader adds one when it opens the ring
 *   48   load word u64: bit 0 set when the agent was loaded at the JVM's
 *        start (premain), so the ring holds every record since; the
 *        other bits are reserved, zero (task 0s4, decision #62)
 *   64   head — bytes reserved by writers (CAS), its own cache line
 *   128  tail — bytes consumed by the reader, written by the reader only
 *   192  dropped records per type, u64[16] (index = record type)
 *   320  dropped bytes        328  abandoned records (fill threw)
 *   352  SHA-256 of identity rules, zero when disabled (32 bytes)
 *   1024 reader's mark, u64[18]: 192..335 as a reader last saw them
 *        before draining the ring empty; readers only (decision #60)
 *   4096 data[capacity]
 * </pre>
 * A record is one 8-byte word {@code len | type << 32} (len counts the
 * word, a multiple of 8) and its body. Writers reserve with a CAS on
 * head, fill the body, then publish the word with a release store; the
 * reader sees 0 until then, copies the record, zeroes it and moves tail
 * with a release store, so every lap starts from zeros. A record that
 * would straddle the end of the data area is preceded by a PAD filling
 * the rest of the lap, so records are always contiguous.
 *
 * Concurrency: one shared ring with a CAS on head, not one ring per
 * thread. Per-thread rings would need a file or a slot table per thread
 * (thread count unknown at setup, so either more syscalls on target
 * threads or a fixed cap), and the reader would have to merge them to
 * keep the WATERMARK promise. The CAS costs one contended cache line;
 * the bracket's dominant cost is the stack walk (S1: ≈8 µs vs ≈0.3 µs),
 * so contention on head is not what limits the agent.
 *
 * Back-pressure: never block the target. When the reader is a full
 * capacity behind, the record is dropped and counted in the header by
 * type; the tracer turns the counters into the trace's loss accounting.
 * A ring that stays full with its tail still has no reader left: the
 * watermark thread then makes the agent dormant (task ej4, Hooks.dormant),
 * and the hooks count their records as dropped ({@link #lost}) without
 * the work of making them, until the tail moves or a reader comes.
 *
 * Readers come and go (task 5j4): a tracer session ends and the JVM
 * runs on, and the records a reader consumed are gone for the next one —
 * the dictionary records (HOOK, THREAD, STACK, CLASS) among them, which
 * the agent writes once each. So every reader bumps the reader epoch on
 * open, and the watermark thread (Watermarks.resync) resends the
 * dictionary once the epoch passed 1 (or moved after the tail had: a
 * reader too old to bump it drained the ring). The word sits in what was zero
 * padding: an agent older than 5j4 never reads it, a tracer older than
 * 5j4 never bumps it, and either pairing behaves as before, so VERSION
 * stays (an older peer misreads nothing).
 *
 * The file lives as long as the JVM (task 2j4): the agent's shutdown
 * hook unlinks it after the last watermark ({@link #removeOwn}); the
 * tracer removes the ring of a JVM that died without it.
 */
public final class Ring {
    static final int PAD = 0;
    static final int BRACKET = 1;
    static final int STACK = 2;
    static final int THREAD = 3;
    static final int WATERMARK = 4;
    static final int HOOK = 5;
    static final int HTTP = 6;
    static final int DNS = 7;
    /** A class a recorded frame names (task fe4, ClassIds). */
    static final int CLASS = 8;
    static final int AUTH = 9;
    /** Per-type drop counters in the header; record types stay below it. */
    static final int DROPPED_SLOTS = 16;
    /**
     * Format version; the reader rejects any other. 2 (task 2b4): HOOK
     * records, and THREAD's reserved word carries flags (VIRTUAL). 3
     * (task 3b4): HTTP records. 4 (task 4b4): OTEL ids — a BRACKET of
     * BRACKET_OTEL_LEN, and three more words in HTTP's fixed part. 3 was
     * never released, but a bump costs nothing and a mismatched agent
     * and tracer then fail loudly instead of misreading HTTP records.
     * 5 (task wd4): HTTP's fixed part gains the request's start stamp
     * and its body sizes (latency and sizes, docs/milestones.md M3), and DNS
     * records (decision #8) are new. 6 (task wd4, review round 2): the
     * HTTP flags HTTP_ASYNC_MARK and HTTP_NET_HTTP. 7 (task fe4): CLASS
     * records, a class id per frame in STACK, and sixteen drop counters
     * (CLASS is the ninth type), which moves dropped bytes and abandoned.
     * 8 (task mb4 review): the HTTP flag HTTP_HELD. 9 (task 9u4, decision
     * #70): HTTP's fixed part gains the connection id. The reader epoch
     * (EPOCH, task 5j4) kept its version: a word both older peers leave
     * alone.
     */
    static final int VERSION = 9;
    /** THREAD flag: the Java thread is a virtual thread (JDK 21+). */
    static final int VIRTUAL = 1;
    static final long MAGIC = 0x474e49524d524f49L; // "IORMRING", little endian
    static final int DATA = 4096;
    /** The reader epoch: written by readers only, polled by the watermark thread. */
    static final int EPOCH = 40;
    /**
     * The load word (task 0s4, decision #62): {@link #LOADED_AT_START}
     * for an agent loaded at the JVM's start. In what was zero padding,
     * written with the header before the magic, so VERSION stays: an
     * older tracer never reads it, and an older agent's zero reads as a
     * live attach, the stricter case.
     */
    static final int LOADED = 48;
    static final long LOADED_AT_START = 1;
    static final int HEAD = 64;
    static final int TAIL = 128;
    static final int DROPPED = 192;
    static final int DROPPED_BYTES = DROPPED + 8 * DROPPED_SLOTS;
    static final int ABANDONED = DROPPED_BYTES + 8;
    static final long MIN_CAPACITY = 1L << 16;
    /**
     * The tracer refuses a larger ring (internal/agentspool maxCapacity,
     * task yi4): one drain decodes a whole ring's records onto its heap.
     */
    static final long MAX_CAPACITY = 1L << 26;
    /** BRACKET body: hook, ktid, enter, exit, stack, thread. */
    static final int BRACKET_LEN = 8 + 40;
    /**
     * A BRACKET whose enter ran inside an OTEL span (Otel) appends the
     * span's trace id (upper, lower half) and span id: three words more,
     * only then, so the brackets of an app without OTEL cost what they
     * did.
     */
    static final int BRACKET_OTEL_LEN = BRACKET_LEN + 24;
    static final int WATERMARK_LEN = 8 + 8;
    /**
     * HTTP's fixed part: word, mono, stack, thread, ktid, status, n, nreq,
     * flags, exchanges, then the OTEL trace id halves and span id (all
     * zero: no span), then the request's start stamp (0: unknown), its
     * request and response body sizes (-1: unknown) and its connection's
     * per-JVM id (0: none, decision #70). Fixed rather than
     * optional as in BRACKET: HTTP records are few, and the strings start
     * at one offset.
     */
    static final int HTTP_HEAD = 8 + 104;
    /**
     * The request's numbers a probe fills (Hooks.http's long[] meta), by
     * index: status, request-header count, flags (HTTP_SERVER), exchange
     * count, start stamp (System.nanoTime(), 0 unknown), request and
     * response body bytes (-1 unknown), connection id (0 none: the
     * library has no object that lives as long as the TCP connection).
     * META is the array's length.
     */
    static final int M_STATUS = 0;
    static final int M_NREQ = 1;
    static final int M_FLAGS = 2;
    static final int M_EXCHANGES = 3;
    static final int M_START = 4;
    static final int M_REQ_BYTES = 5;
    static final int M_RESP_BYTES = 6;
    static final int M_CONN = 7;
    static final int META = 8;
    /**
     * DNS's fixed part (task wd4): word, mono, stack, thread, ktid, n, then
     * the OTEL trace id halves and span id (zero: no span); then n strings,
     * the host name and the addresses it resolved to.
     */
    static final int DNS_HEAD = 8 + 56;
    /** A DNS record keeps at most this many addresses. */
    static final int MAX_DNS_ADDRS = 32;
    /** HTTP flag: the request was answered here (a server's), not sent. */
    static final int HTTP_SERVER = 1;
    /**
     * HTTP flag (task wd4 review): the record's stamp does not follow its
     * connection's request order (a sendAsync completion): no ordinal.
     */
    static final int HTTP_UNORDERED = 2;
    /**
     * HTTP flag (task wd4 review round 2): not a request but a marker,
     * written at the entry of HttpClient.sendAsync before the request can
     * reach any connection: from its stamp on, the tracer numbers no
     * java.net.http client end of this JVM. A pooled HTTP/1.1 connection
     * goes back to the pool when an async response's body is read, before
     * its (delayed) record, so another request's record on it can arrive
     * first and take the async one's ordinal. Its strings are empty.
     */
    static final int HTTP_ASYNC_MARK = 4;
    /** HTTP flag: the request went through java.net.http's HttpClient. */
    static final int HTTP_NET_HTTP = 8;
    /**
     * HTTP flag (task mb4 review): the recording thread did the request's
     * work alone, start to completion — a synchronous library's request,
     * never Netty's event loop nor an async completion. Only on such a
     * span may a view place the thread's other calls and file work.
     */
    static final int HTTP_HELD = 16;
    /** HTTP's leading strings: method, scheme, host, path, version, local, remote. */
    static final int HTTP_FIXED = 7;
    /**
     * Bounds a record with strings, so one never needs a large share of
     * the ring. The tracer skips any record past 64 KiB (agentspool
     * maxRecord, task yi4); keep this below that.
     */
    static final int MAX_RECORD = 16 * 1024;
    /** Each frame or thread name is cut to this many chars before encoding. */
    static final int MAX_STRING = 1024;

    // VarHandle coordinates are signature-polymorphic: they must be exactly
    // (ByteBuffer, int), so offsets are ints and buf a ByteBuffer.
    private static final VarHandle LONGS = MethodHandles.byteBufferViewVarHandle(
            long[].class, ByteOrder.LITTLE_ENDIAN);

    private final ByteBuffer buf;
    private final long capacity;
    private final Path path;
    /**
     * The file's identity (device and inode) as created: {@link #removeOwn}
     * unlinks the path only while it still names this file.
     */
    private final Object fileKey;

    private Ring(ByteBuffer buf, long capacity, Path path, Object fileKey) {
        this.buf = buf;
        this.capacity = capacity;
        this.path = path;
        this.fileKey = fileKey;
    }

    /**
     * Creates and maps {@code dir/<pid>.ring}; install time only. A
     * stale file of a reused pid is deleted and a new one created, never
     * truncated in place: a tracer may still map the old inode, and
     * shrinking it would SIGBUS that reader. A {@code <pid>.ring} the
     * agent cannot delete or take — another user's, stale or planted in
     * the sticky spool to keep this JVM's agent from installing (task
     * 9j4) — is left alone, and the ring is created as {@code
     * <pid>.<hex>.ring} instead, the tag random; the tracer accepts both
     * names under the same owner and header checks (agentspool ringPID).
     * The directory is the tracer's: the agent never creates it, so a
     * missing directory means no tracer is listening and fails the
     * install. A failure after the open (a full spool, task cj4) removes
     * the file again and throws an IOException naming the cause. These
     * are the agent's own syscalls. The tracer does not tag or hide
     * them: they show as plain attribution none events (decision #27).
     */
    static Ring create(Path dir, long capacity) throws IOException {
        return create(dir, capacity, false);
    }

    /**
     * {@link #create(Path, long)}, saying whether the agent was loaded at
     * the JVM's start (premain), so the ring holds every HTTP request of
     * the JVM (decision #62). With the connection id in HTTP records
     * (M_CONN, decision #70) the tracer uses the word to number the
     * connections opened before its session.
     */
    static Ring create(Path dir, long capacity, boolean atStart) throws IOException {
        return create(dir, capacity, (b, c, pid) -> writeHeader(b, c, pid, atStart));
    }

    /** Fills a fresh mapping's header; a seam so tests can make it fail. */
    interface HeaderWriter {
        void write(ByteBuffer b, long capacity, long pid);
    }

    /** {@link #create(Path, long)} with the header written by header. */
    static Ring create(Path dir, long capacity, HeaderWriter header) throws IOException {
        if (Long.bitCount(capacity) != 1 || capacity < MIN_CAPACITY || capacity > MAX_CAPACITY) {
            throw new IllegalArgumentException("ring size must be a power of two in ["
                    + MIN_CAPACITY + ", " + MAX_CAPACITY + "], got " + capacity);
        }
        long pid = ProcessHandle.current().pid();
        Path path = dir.resolve(pid + ".ring");
        FileChannel opened = openFresh(path);
        if (opened == null) {
            path = dir.resolve(pid + "." + tag() + ".ring");
            opened = openNew(path);
        }
        Object key = null;
        try (FileChannel f = opened) {
            // The name is ours from CREATE_NEW on: in the sticky spool
            // only we (or root) can unlink or replace it. Read first, so
            // a failure below can tell this file from a replacement.
            key = Files.readAttributes(path, BasicFileAttributes.class,
                    LinkOption.NOFOLLOW_LINKS).fileKey();
            ByteBuffer b = f.map(FileChannel.MapMode.READ_WRITE, 0, DATA + capacity);
            b.order(ByteOrder.LITTLE_ENDIAN);
            header.write(b, capacity, pid);
            return new Ring(b, capacity, path, key);
        } catch (Throwable e) {
            throw failed(path, key, e);
        }
    }

    /**
     * Cleans up after a create that failed past the open (task cj4) and
     * returns what to throw. The file is deleted — it has no header, and
     * the tracer would retry it at every scan for the session's life —
     * but only while the path still names the file this attempt created
     * (removeIfSame); without a key (its read failed) it stays. The
     * cause is kept and named in the message: on a full tmpfs spool
     * mapping succeeds (the file is sparse) and the first header store
     * faults, which the JVM raises as an InternalError, not an
     * IOException; wrapped, the agent's "disabled: …" line says why.
     */
    private static IOException failed(Path path, Object key, Throwable e) {
        try {
            removeIfSame(path, key);
        } catch (IOException | RuntimeException cleanup) {
            e.addSuppressed(cleanup);
        }
        if (e instanceof IOException io) {
            return io;
        }
        return new IOException("cannot set up ring " + path + ": " + e, e);
    }

    /** The header words, magic last: a reader that sees it sees them all. */
    private static void writeHeader(ByteBuffer b, long capacity, long pid, boolean atStart) {
        b.putInt(8, VERSION);
        b.putInt(12, DATA);
        b.putLong(16, capacity);
        b.putLong(24, pid);
        b.putLong(32, System.nanoTime());
        b.putLong(LOADED, atStart ? LOADED_AT_START : 0);
        // Unused header space in v9. Older readers count unknown records.
        if (Hooks.rulesDigest != null) { b.put(352, Hooks.rulesDigest); }
        LONGS.setRelease(b, 0, MAGIC);
    }

    /**
     * Deletes a stale file under path and creates a new one there, or
     * returns null when path is not to be had: the delete or the create
     * failed for a reason other than a missing directory — in the sticky
     * spool, EPERM on another user's file, or a file or symlink someone
     * placed there after the delete. A missing directory still fails.
     */
    private static FileChannel openFresh(Path path) throws IOException {
        try {
            Files.deleteIfExists(path);
            return openNew(path);
        } catch (NoSuchFileException e) {
            throw e;
        } catch (FileSystemException e) {
            return null;
        }
    }

    /**
     * Creates path and opens it. CREATE_NEW and NOFOLLOW_LINKS: the spool
     * is writable by every user, so a file or symlink someone placed
     * under the name fails instead of being written through; 0600, so no
     * other user can read or truncate the ring. Mapping past the end
     * grows the file to its full size.
     */
    private static FileChannel openNew(Path path) throws IOException {
        return FileChannel.open(path, Set.<OpenOption>of(StandardOpenOption.CREATE_NEW,
                StandardOpenOption.READ, StandardOpenOption.WRITE, LinkOption.NOFOLLOW_LINKS),
                PosixFilePermissions.asFileAttribute(PosixFilePermissions.fromString("rw-------")));
    }

    /**
     * The fallback name's tag: 16 random hex digits (agentspool's ringPID
     * takes 1 to 32), from SecureRandom so no other user can predict the
     * name and plant it too. Only the fallback pays for it.
     */
    private static String tag() {
        return String.format("%016x", new SecureRandom().nextLong());
    }

    /**
     * How many readers have opened the ring so far (task 5j4): one plain
     * load of a header word, no syscall, polled once per watermark tick.
     */
    long readerEpoch() {
        return (long) LONGS.getAcquire(buf, EPOCH);
    }

    /**
     * Bytes the readers have consumed so far (the tail): non-zero means
     * some reader drained the ring, even one too old to bump the epoch.
     */
    long consumed() {
        return (long) LONGS.getAcquire(buf, TAIL);
    }

    /** The ring file, for the debug dump and for discard. */
    Path path() {
        return path;
    }

    /**
     * Deletes the ring file after a failed install, so the tracer does
     * not wait on a ring nobody writes. The mapping stays valid.
     */
    void discard() throws IOException {
        Files.deleteIfExists(path);
    }

    /**
     * Unlinks the ring file at JVM exit (task 2j4), after the last
     * watermark: a dead JVM's ring is nobody's, and it would otherwise
     * stay in the spool (a tmpfs under /run) until a later session's scan.
     * A tracer that will ever read it has it mapped already (it opens a
     * ring within one scan of its creation, and refuses one whose process
     * is gone), and unlink leaves mappings alone; the JVM's threads still
     * running write on into the unlinked file. Only the file this ring
     * created goes: the path is checked without following a symlink and
     * must name the same device and inode. While this JVM lives, its pid
     * — which the name carries, tagged or not — is no other JVM's, and
     * while it maps the file the inode cannot be reused, so a match is
     * this ring. False when the file was gone or replaced.
     */
    boolean removeOwn() throws IOException {
        return removeIfSame(path, fileKey);
    }

    /**
     * Unlinks path only while it names a regular file with this key
     * (device and inode), checked without following a symlink; false
     * when the file was gone or replaced, or key is null.
     */
    private static boolean removeIfSame(Path path, Object key) throws IOException {
        BasicFileAttributes a;
        try {
            a = Files.readAttributes(path, BasicFileAttributes.class, LinkOption.NOFOLLOW_LINKS);
        } catch (NoSuchFileException e) {
            return false;
        }
        if (!a.isRegularFile() || key == null || !key.equals(a.fileKey())) {
            return false;
        }
        return Files.deleteIfExists(path);
    }

    /** Writes a BRACKET outside any OTEL span (tests, RingStress). */
    boolean bracket(int hook, int ktid, long enter, long exit, long stack, long thread) {
        return bracket(hook, ktid, enter, exit, stack, thread, 0, 0, 0);
    }

    /**
     * Writes a BRACKET; false if it was dropped. No allocation. With a
     * span (span id non-zero; Otel never hands over half an id) it is
     * the BRACKET_OTEL_LEN form carrying the ids.
     */
    boolean bracket(int hook, int ktid, long enter, long exit, long stack, long thread,
                    long traceHi, long traceLo, long span) {
        int len = span != 0 ? BRACKET_OTEL_LEN : BRACKET_LEN;
        int off = reserve(len, BRACKET);
        if (off < 0) {
            return false;
        }
        try {
            buf.putInt(off + 8, hook);
            buf.putInt(off + 12, ktid);
            buf.putLong(off + 16, enter);
            buf.putLong(off + 24, exit);
            buf.putLong(off + 32, stack);
            buf.putLong(off + 40, thread);
            if (span != 0) {
                buf.putLong(off + 48, traceHi);
                buf.putLong(off + 56, traceLo);
                buf.putLong(off + 64, span);
            }
            publish(off, len, BRACKET);
            return true;
        } catch (Throwable e) {
            return abandon(off, len);
        }
    }

    /**
     * Writes a WATERMARK: every bracket that exited before mono is in
     * the ring ahead of this record (or counted as dropped). No allocation.
     */
    boolean watermark(long mono) {
        int off = reserve(WATERMARK_LEN, WATERMARK);
        if (off < 0) {
            return false;
        }
        try {
            buf.putLong(off + 8, mono);
            publish(off, WATERMARK_LEN, WATERMARK);
            return true;
        } catch (Throwable e) {
            return abandon(off, WATERMARK_LEN);
        }
    }

    /**
     * Writes a STACK: id u64, n u32, 4 zero bytes, n class ids u64 (each
     * frame's CLASS record, ClassIds; 0 = not described), then n strings
     * (u32 byte length + UTF-8), zero-padded to 8. Allocates the encoded
     * strings — once per distinct stack, not per bracket.
     */
    boolean stack(long id, long[] classes, String[] frames) {
        int n = frames.length;
        byte[][] enc = encode(frames, n);
        int len = align(8 + 16 + 8 * n + size(enc, n));
        if (len > MAX_RECORD) {
            countDrop(STACK, len);
            return false;
        }
        int off = reserve(len, STACK);
        if (off < 0) {
            return false;
        }
        try {
            buf.putLong(off + 8, id);
            buf.putInt(off + 16, n);
            buf.putInt(off + 20, 0);
            for (int i = 0; i < n; i++) {
                buf.putLong(off + 24 + 8 * i, classes[i]);
            }
            putStrings(off + 24 + 8 * n, enc, n);
            publish(off, len, STACK);
            return true;
        } catch (Throwable e) {
            return abandon(off, len);
        }
    }

    /**
     * Writes a CLASS (task fe4): class id u64 (ClassIds, from 1), n u32 =
     * 3, 4 zero bytes, then the class's binary name, its loader's label
     * and its code source (empty: none) as strings. Written once per
     * class a new stack names, ahead of that STACK.
     */
    boolean classRecord(long id, String name, String loader, String source) {
        byte[][] enc = encode(new String[] {name, loader, source}, 3);
        return strings(CLASS, align(8 + 16 + size(enc, 3)), id, 3, 0, enc);
    }

    /**
     * Writes a THREAD: Java thread id u64, kernel tid i32 (0 = unknown),
     * flags u32 (VIRTUAL), then one string, the thread's name (u32
     * length + UTF-8), padded. A virtual thread's ktid is the carrier it
     * first ran a bracket on; its brackets carry their own (Brackets).
     */
    boolean thread(long threadId, int ktid, int flags, String name) {
        byte[][] enc = {utf8(name)};
        return strings(THREAD, align(8 + 16 + 4 + enc[0].length), threadId, ktid, flags, enc);
    }

    /**
     * Writes a HOOK: one row of the agent's hook table — id u64, n u32 =
     * 5, 4 zero bytes, then kind, class, method, native and the
     * comma-separated syscall allowlist as strings. The agent writes the
     * whole table at install, into the still empty ring, so the joiner
     * learns which syscalls each bracket may stand for from the ring
     * itself, whatever table variant (or table= override) the JVM chose;
     * and again, followed by a WATERMARK, whenever a later reader asks
     * for a resync (task 5j4) — then amid other threads' records.
     */
    boolean hook(int id, String kind, String cls, String method, String nativeName,
                 String syscalls) {
        String[] f = {kind, cls, method, nativeName, syscalls};
        byte[][] enc = new byte[f.length][];
        int len = 8 + 16;
        for (int i = 0; i < f.length; i++) {
            enc[i] = utf8(f[i]);
            len += 4 + enc[i].length;
        }
        return strings(HOOK, align(len), id, f.length, 0, enc);
    }

    /**
     * Writes an HTTP record: one finished request as an HTTP hook saw it
     * (decision #22; iormesh.agent.http) — exit stamp, stack id, Java
     * thread id, kernel tid, then meta (indices M_*): status, the
     * request-header count, flags (HTTP_SERVER), the number of HTTP
     * exchanges the request took (more than 1 when the library followed a
     * redirect or answered an authentication challenge on its own: the
     * tracer then stops numbering the connection), the start stamp and the
     * body sizes, and the id of the connection (M_CONN, 0 none); the OTEL
     * span current when the request was recorded (trace id halves, span
     * id; zeros for none), then the strings: the
     * HTTP_FIXED leading ones (method, scheme, host, path, version, local
     * and remote socket address), meta[M_NREQ] request headers and the
     * response headers, each "name: value", already redacted by the probe
     * that built them. A record past MAX_RECORD loses its headers rather
     * than the request: the request is what pairs the hops.
     */
    boolean http(long mono, long stack, long thread, int ktid, String[] s, long[] meta,
                 long traceHi, long traceLo, long span) {
        int n = s.length;
        int nreq = (int) meta[M_NREQ];
        byte[][] enc = encode(s, n);
        int len = align(HTTP_HEAD + size(enc, n));
        if (len > MAX_RECORD && n > HTTP_FIXED) {
            n = HTTP_FIXED;
            nreq = 0;
            len = align(HTTP_HEAD + size(enc, n));
        }
        if (len > MAX_RECORD) {
            countDrop(HTTP, len);
            return false;
        }
        int off = reserve(len, HTTP);
        if (off < 0) {
            return false;
        }
        try {
            putHttpHead(off, mono, stack, thread, ktid, n, nreq, meta);
            buf.putLong(off + 56, traceHi);
            buf.putLong(off + 64, traceLo);
            buf.putLong(off + 72, span);
            putStrings(off + HTTP_HEAD, enc, n);
            publish(off, len, HTTP);
            return true;
        } catch (Throwable e) {
            return abandon(off, len);
        }
    }

    /** HTTP's fixed words but the OTEL ones (see http). */
    private void putHttpHead(int off, long mono, long stack, long thread, int ktid, int n,
                             int nreq, long[] meta) {
        buf.putLong(off + 8, mono);
        buf.putLong(off + 16, stack);
        buf.putLong(off + 24, thread);
        buf.putInt(off + 32, ktid);
        buf.putInt(off + 36, (int) meta[M_STATUS]);
        buf.putInt(off + 40, n);
        buf.putInt(off + 44, nreq);
        buf.putInt(off + 48, (int) meta[M_FLAGS]);
        buf.putInt(off + 52, (int) Math.max(meta[M_EXCHANGES], 1));
        buf.putLong(off + 80, meta[M_START]);
        buf.putLong(off + 88, meta[M_REQ_BYTES]);
        buf.putLong(off + 96, meta[M_RESP_BYTES]);
        buf.putLong(off + 104, meta[M_CONN]);
    }

    /**
     * Writes a DNS record: one name lookup a DNS hook saw resolve
     * (decision #8; iormesh.agent.http.JdkDns) — exit stamp, stack id,
     * Java thread id, kernel tid, the string count and the OTEL span,
     * then the host and its addresses (s), at most MAX_DNS_ADDRS of them.
     */
    boolean dns(long mono, long stack, long thread, int ktid, String[] s,
                long traceHi, long traceLo, long span) {
        int n = Math.min(s.length, 1 + MAX_DNS_ADDRS);
        byte[][] enc = encode(s, n);
        int len = align(DNS_HEAD + size(enc, n));
        if (len > MAX_RECORD) {
            countDrop(DNS, len);
            return false;
        }
        int off = reserve(len, DNS);
        if (off < 0) {
            return false;
        }
        try {
            buf.putLong(off + 8, mono);
            buf.putLong(off + 16, stack);
            buf.putLong(off + 24, thread);
            buf.putInt(off + 32, ktid);
            buf.putInt(off + 36, n);
            buf.putLong(off + 40, traceHi);
            buf.putLong(off + 48, traceLo);
            buf.putLong(off + 56, span);
            putStrings(off + DNS_HEAD, enc, n);
            publish(off, len, DNS);
            return true;
        } catch (Throwable e) {
            return abandon(off, len);
        }
    }

    private static byte[][] encode(String[] s, int n) {
        byte[][] enc = new byte[n][];
        for (int i = 0; i < n; i++) {
            enc[i] = utf8(s[i] == null ? "" : s[i]);
        }
        return enc;
    }

    /** The encoded size of the first n strings (u32 length + bytes each). */
    private static int size(byte[][] enc, int n) {
        int len = 0;
        for (int i = 0; i < n; i++) {
            len += 4 + enc[i].length;
        }
        return len;
    }

    /** Counts a record of type the caller chose not to write (StackIds' cap). */
    void lost(int type) {
        countDrop(type, 0);
    }

    /** Records dropped so far, all types (the debug dump). */
    long dropped() {
        long n = 0;
        for (int t = 0; t < DROPPED_SLOTS; t++) {
            n += (long) LONGS.getVolatile(buf, DROPPED + 8 * t);
        }
        return n;
    }

    /**
     * Fills and publishes a THREAD, HOOK or CLASS record (shared shape:
     * id, a count or tid, a flags word, strings).
     */
    private boolean strings(int type, int len, long id, int word, int flags, byte[][] enc) {
        if (len > MAX_RECORD) {
            countDrop(type, len);
            return false;
        }
        int off = reserve(len, type);
        if (off < 0) {
            return false;
        }
        try {
            buf.putLong(off + 8, id);
            buf.putInt(off + 16, word);
            buf.putInt(off + 20, flags);
            putStrings(off + 24, enc, enc.length);
            publish(off, len, type);
            return true;
        } catch (Throwable e) {
            return abandon(off, len);
        }
    }

    /** Writes the first n strings at p, each a u32 length and its bytes. */
    private void putStrings(int p, byte[][] enc, int n) {
        for (int i = 0; i < n; i++) {
            buf.putInt(p, enc[i].length);
            buf.put(p + 4, enc[i], 0, enc[i].length);
            p += 4 + enc[i].length;
        }
    }

    /**
     * Reserves len bytes (a multiple of 8) and returns the record's
     * buffer offset, or -1 after counting a drop of type when the reader
     * is too far behind. A record that does not fit before the end of
     * the data area reserves a PAD for the rest of the lap as well. Once
     * the CAS succeeded every reserved byte must end up published, or
     * the reader waits on it for ever: a PAD whose publish throws is
     * abandoned, and so is the record behind it.
     */
    int reserve(int len, int type) {
        while (true) {
            long head = (long) LONGS.getVolatile(buf, HEAD);
            long tail = (long) LONGS.getAcquire(buf, TAIL);
            long pos = head & (capacity - 1);
            long pad = pos + len > capacity ? capacity - pos : 0;
            if (head + pad + len - tail > capacity) {
                countDrop(type, len);
                return -1;
            }
            if (LONGS.compareAndSet(buf, HEAD, head, head + pad + len)) {
                if (pad > 0) {
                    return padThenRecord(DATA + (int) pos, (int) pad, len);
                }
                return DATA + (int) pos;
            }
        }
    }

    /** Publishes the lap's closing PAD; the record then starts the next lap. */
    private int padThenRecord(int padOff, int pad, int len) {
        try {
            publish(padOff, pad, PAD);
            return DATA;
        } catch (Throwable e) {
            abandon(padOff, pad);
            abandon(DATA, len);
            return -1;
        }
    }

    private void countDrop(int type, int len) {
        LONGS.getAndAdd(buf, DROPPED + 8 * type, 1L);
        LONGS.getAndAdd(buf, DROPPED_BYTES, (long) len);
    }

    /**
     * A fill that threw (e.g. StackOverflowError deep in the target)
     * must still publish its reservation, or the reader would wait on it
     * forever: it becomes a PAD, counted as abandoned.
     */
    boolean abandon(int off, int len) {
        try {
            publish(off, len, PAD);
            LONGS.getAndAdd(buf, ABANDONED, 1L);
        } catch (Throwable ignored) {
            // Nothing left to try; the reader reports the ring stalled.
        }
        return false;
    }

    /** Makes a filled record visible to the reader (release store). */
    private void publish(int off, int len, int type) {
        LONGS.setRelease(buf, off, (len & 0xffffffffL) | ((long) type << 32));
    }

    private static int align(int len) {
        return (len + 7) & ~7;
    }

    private static byte[] utf8(String s) {
        String cut = s.length() > MAX_STRING ? s.substring(0, MAX_STRING) : s;
        return cut.getBytes(StandardCharsets.UTF_8);
    }

    /** AUTH has a 48-byte fixed part and eleven redacted strings. */
    boolean auth(long mono, long stack, long thread, int ktid, long start, String[] s) {
        byte[][] enc = encode(s, s.length);
        int len = align(48 + size(enc, s.length));
        if (len > MAX_RECORD) { countDrop(AUTH, len); return false; }
        int off = reserve(len, AUTH);
        if (off < 0) { return false; }
        try {
            buf.putLong(off + 8, mono);
            buf.putLong(off + 16, stack);
            buf.putLong(off + 24, thread);
            buf.putInt(off + 32, ktid);
            buf.putInt(off + 36, s.length);
            buf.putLong(off + 40, start);
            putStrings(off + 48, enc, s.length);
            publish(off, len, AUTH);
            return true;
        } catch (Throwable ex) {
            return abandon(off, len);
        }
    }
}
