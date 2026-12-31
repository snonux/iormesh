# Decided — runtime control, explorer and the Java agent

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).

- **#19 Runtime control** — the transient systemd unit (M4):
  graceful stop via SIGTERM, flag changes via stop-and-restart.
  No control file, no socket. Built by task 9b4 (`start`,
  `stop`, `status`, `uninstall`); `state.json` is a status
  record the run writes, read-only to the control commands —
  not a control file.
- **#11 Explorer form factor** — all three, on one view model:
  a generated static site (HTML/JS/SVG, no server, opens from
  `file://`), a Bubble Tea terminal UI, and plain text. A
  local web server was rejected: it adds a listening socket
  for nothing the static site cannot do at these sizes. Design
  in docs/visualization.md.

- **#2 Java agent attach strategy** — `-javaagent` at launch
  is primary; live attach is supported (decided by S1,
  2026-11-18). Live attach works on JDK 25 and 27-ea and prints
  JEP 451's warning on the target's stderr;
  `-XX:+EnableDynamicAgentLoading` silences it,
  `-XX:-EnableDynamicAgentLoading` (and a future default) makes
  the load fail, which the tracer reports instead of retrying.
  A root attacher reaches a JVM of another uid; the handshake is
  a client connection to the target's own attach socket, so the
  tracer still listens on nothing. Documented caveats: the
  warning, the retransformation of loaded classes, and that a
  live-attached agent misses all I/O before the attach. The k8s
  flavour is #14. Built and tested end to end by task ge4
  (`run -agent`, `iormesh attach`; 21, 25 and 27-ea warn and
  refuse under `-EnableDynamicAgentLoading` alike, 17 attaches
  silently).
- **#6 Java stack source** — the agent captures the stack at
  the I/O boundary with `StackWalker` (decided by S1,
  2026-11-18); blanket method entry/exit instrumentation is a
  non-goal; a plain BPF stack walk gave only unsymbolized Java
  frames, and a HotSpot-aware eBPF unwinder is not needed for
  v1. No async-profiler-style sampling between I/O events
  in v1. The walk is the agent's largest cost (≈8 µs per I/O
  call, S1), so M3 must reduce it and measure it against #25.
- **#27 Agent → tracer transport** — a memory-mapped ring per
  JVM (decided by S1, 2026-11-18): a file in the tracer-owned
  spool directory (reached through `/proc/<pid>/root` in k8s),
  mapped shared by agent and tracer; lock-free reservation,
  records published with a release store, zero syscalls per
  record. Back-pressure: when the reader is a ring behind, the
  agent drops the record and counts it in the ring header; the
  tracer turns the counters into the trace's loss accounting.
  The agent's own syscalls are its ring setup and one
  `/proc/thread-self` lookup per thread, plus the sleeps of its
  watermark thread, which names itself in the ring. Corrected
  (task 5u4): the tracer does not tag or hide these — the
  first draft said it would, and no code ever did. They show
  as plain `none` events (readlink of `/proc/thread-self`, the
  ring's open, ftruncate and mmap, the watermark's sleeps).
  Reason: the envelope's attribution is only `java` or `none`,
  and the one lookup that identifies the agent is by path
  alone — the program may readlink the same path, and a
  virtual thread's carrier lookup repeats per bracket — so a
  path filter would hide or mislabel the program's I/O; a
  missing attribution is data (schema/envelope.md). An
  append-only file was rejected: every flush is a target-thread
  syscall to filter, and it grows unbounded when the tracer
  lags. Built in M3 (task 1b4): one shared ring with a CAS on
  `head`, not a ring per thread — the thread count is unknown at
  setup, and the stack walk, not the CAS, bounds a bracket's
  cost; format versioned in the header, reader strict
  (`internal/agentspool`). The spool is untrusted input (task
  yi4): the tracer reads a ring only once its process is traced
  — an event of that pid and incarnation (its attach or fork
  event, at the latest) has reached the Java join; a ring found
  earlier is held unread, never drained, emitted or probed for,
  and a ring of a process never traced stays unread, as does
  one whose process's start time is unknown when it is found
  (only the ring's writer-chosen stamp would be left to match);
  only the newest waiting ring per pid stays mapped. A ring's
  capacity is at most 64 MiB (the agent refuses a larger
  `ringsize=`, the tracer a larger header) and a record other
  than PAD at most 64 KiB, four times the agent's own 16 KiB
  cap: a longer one is skipped as malformed, undecoded, so one
  ring puts at most about its capacity on the tracer's heap.
  Readers come and go while the JVM runs on (task 5j4): the
  ring is consume-once, and the agent writes its dictionary
  records (HOOK, THREAD, STACK, CLASS) once, so a later session
  would read brackets it can never attribute. Each reader
  therefore adds one to a reader-epoch word in the header (offset
  40) when it opens the ring; once the epoch passes 1 (or moves
  after an older tracer drained the ring: the tail had moved),
  the agent's watermark thread resends the hook table, closed by
  a WATERMARK, and bumps a generation that makes each thread,
  stack and class be written again at its next sighting. No
  watermark is written until the whole table landed, so the
  tracer never takes a partly dropped resend for the table. At
  most one resync per second; app threads pay only what their
  first bracket cost. A repeated agent load asks for the same
  resync instead of doing nothing. The word was zero padding:
  an older agent never reads it and an older tracer never bumps
  it, so the format version stays and either mix behaves as
  before (a later session on an older agent stays attribution
  none). Between sessions the agent goes dormant (task ej4): when
  the tail stood still for 10 s while the ring kept dropping and
  the epoch did not move, the watermark thread sets a flag the
  hooks read first among their work (one volatile read when
  awake); a dormant hook walks no stack and runs no probe, and
  counts its record as dropped in the header, as the full ring
  would. A moving tail or epoch, or a repeated load, wakes it
  through the same resync as a new reader. A ring lives as long
  as its JVM, not as long as a session (task 2j4): the agent
  unlinks its own ring in its shutdown hook after the last
  watermark (a tracer reading it has it mapped); the Java join
  retires a JVM once its group-dead exit was handled and nothing
  can ask for its ring (the fuse window plus the join timeout
  past the exit, none of its events held): a last drain, then
  close and unlink; and the spool scan unlinks a ring whose
  process is gone (SIGKILL, or a JVM that died while no session
  ran). Every unlink goes
  through the directory's descriptor and only if the name still
  names the regular, single-link inode meant — the one mapped,
  or the one listed — so a reused pid's new ring survives. A
  live JVM's ring is never removed: a later session reads it. A
  virtual thread's entry in the join goes with its last bracket
  (Retain past the watermark); its agent rewrites its THREAD
  record after 5 s without one, so the thread is known again
  before its next bracket.
  *Amended 2026-12-02 (task yr4): only records of the session.*
  The agent records while no session reads the ring, and the
  next reader drains all of it: a later session, or the first
  one on a JVM that has had the agent since its start. An HTTP or
  DNS record gets an event only if it completed (its exit stamp)
  at or after the moment the session began to trace its process,
  compared on the agent's clock, CLOCK_MONOTONIC, so a suspend
  changes nothing. That moment is when the tracer had attached its
  programs, for the start targets; right after its insert into
  the target map, for a running process taken on later (a
  pattern's start scan, a port's new owner); its exec, for a
  pattern's exec match; and none for a followed child, whose
  birth the session saw. Not the session or attach event: they
  come up to a second after the first traced syscall. The owner
  decided (2026-12-02) that a late first reader follows the rule
  too, so no trace shows activity from before tracing began. A
  request that began earlier and completed later is kept whole,
  the only event that may begin before the start. An earlier
  record keeps no ordinal on a connection open before the
  session, which neither end numbers (#62), and the session
  saw no other connection carry it; an earlier sendAsync marker
  still stops the numbering JVM-wide. Brackets and the
  dictionary are left alone. The
  skipped records are no loss: the summary line counts them
  (`, before the session N`), and the schema does not change.
  Names from THREAD records the agent wrote meanwhile stay in the
  thread table: new events need them. A JVM in another time
  namespace has another monotonic clock, a documented limit. The
  rule is the tracer's alone, so agents already loaded keep
  working. Rejected: skipping the ring's content at open (it
  holds the dictionary and the session's first records, and the
  tracer cannot tell old from new without their times), and an
  agent that records nothing without a reader (no help for the
  agents already loaded, nor for a first reader).
- **#60 A session counts the agent's drops since the ring was
  last read empty** (task zr4, 2026-12-05) — the agent's drop
  counters in the ring header run for the ring's lifetime, as
  long as its JVM, so a later session reported an earlier one's
  drops as its own `agent lost`, and one dropped HTTP record of
  any earlier session stopped `req_seq` for every request of
  that JVM in every later session. Now a reader that drains the
  ring up to its head copies the counters it read before that
  drain into the header at offset 1024 (the reader's mark,
  eighteen words laid out like the counters at 192), and a
  session subtracts the mark it finds at its first take. Every
  record dropped before the copy would have sat at or before
  that head, so that reader, not the next one, would have read
  it. Drops after the mark count for the next session, even
  those from before it began (the gap): the agent kept
  recording until the ring was full, the next session reads
  that content, and its earlier records still take their
  ordinals (#27, amended by task yr4), so a drop among them
  stops `req_seq` as before — over-counted loss, never silent
  loss. A drain that stops short of the head (a reserved
  record not yet published) leaves the mark alone. A take
  after a give (#58) keeps the session's first base, so its
  count goes on and holds the drops of the session that read in
  between. A mark word past its counter (the traced user owns
  the file) counts from zero; that guards against a stale or
  broken mark, not against a hostile owner, who can lower the
  counters themselves, so their loss counts were never proof.
  The tracer alone writes and reads the mark, in what was zero
  padding: the agent never reads it and the format version
  stays; a tracer without it leaves the last mark (or none), so
  the next session counts more, never less. Rejected: a base at
  take from the counters as they are (it hides the gap's drops,
  and with them a broken numbering), and per-session counters in
  the agent (a format change, no help for the agents already
  loaded).
- **#61 A JDK's own plumbing stays unattributed; `FileInputStream`'s
  `length` is hooked** — decided 2026-12-05 (task jr4). After
  Corretto 21's live attach on el9 (task bq4) 42–48 % of a simple
  JVM's events from the first Java event on had no Java method.
  The same program under `strace -f -k` on the laptop, with
  Corretto 21.0.13.1 and with stock OpenJDK 25.0.5, and the JDK 21
  sources (Corretto's `src.zip`, the same as jdk21u in these
  classes) name the native behind every group. Per round of a file
  read and one request through the JDK's `HttpServer` and
  `HttpClient`:
  1. *one of the two `fstat`s of a `readAllBytes`* —
     `FileInputStream.readAllBytes` (and `readNBytes(int)`,
     `transferTo`) sizes the file through `length()`, whose native
     `length0` calls `fstat(2)`; the table bracketed `open`, not
     `length`. This is the application's own file I/O, so it is a
     gap: `FileInputStream.length()J` (kind `stat`, native
     `length0`, `fstat` only) joins all three table variants (in
     17.0.9, 21 and 25, by `javap`). `position()`'s `lseek` stays
     out: the tracer does not trace `lseek`.
  2. *8-byte reads and writes on two descriptors* — eventfds. Each
     NIO selector (`EPollSelectorImpl`) has one: `wakeup()` writes 8
     bytes (`EventFD.set0`), and the selector's thread reads them
     back after its `epoll_wait` (`IOUtil.drain`). The server's
     dispatcher wakes its own selector once per exchange, when the
     response body closes; the client's caller and workers wake the
     client's selector thread three to four times per request.
  3. *`fcntl`s on the server's end of the connection* —
     `F_GETFL` and `F_SETFL` of `IOUtil.configureBlocking`: the
     `HttpServer` dispatcher makes each connection blocking before
     it runs the handler and non-blocking again when it re-registers
     it, four `fcntl`s per request.
  4. *the rest* — the JVM's own work: HotSpot's
     `os::available_memory` reads `/proc/meminfo` for every class
     the attach retransforms (`VM_RedefineClasses`: twice on the
     attaching thread, once on the VM thread; the call stands
     outside the log statement it feeds, in jdk21u as in 25), class
     loading (stats on the class path, reads of a jar and of
     `lib/modules`), the attach listener's reply, and the agent's
     own `/proc/thread-self` lookup per thread (#27).

  2 and 3 stay `none`, a documented limit
  ([schema/java.md](../../schema/java.md)): no byte reaches a file
  or a peer — an eventfd wakes one JVM thread from another, a
  `fcntl` sets a flag —, the reading side runs on the selector's
  thread, whose stack has JDK frames only, and bracketing them
  would add a stack walk, the agent's largest cost (#6), to every
  wakeup and every switch of blocking mode: about 13 per round
  against about 15 attributed events, so it would nearly double the
  agent's work per request for events whose meaning is fixed.
  `fcntl` would also need a hook kind of its own. 4 has no Java
  method to name. Corretto does not differ: Corretto 21 and
  OpenJDK 25 issue the same calls from the same natives. #25 is
  unchanged: the row adds one probed native (38 instead of 37) on a
  call whose `fstat` event the tracer already emits, so it emits no
  more events; the agent walks one more stack per sized read.
- **#62 An end numbers only a connection its ring holds whole**
  (task 0s4, 2026-12-05) — `req_seq` counts a connection's
  requests per process and end from the first record the
  session reads, so the two ends pair only if both rings hold
  the connection's every request. They need not: an earlier
  session may have read one JVM's ring (it is consume-once), or
  a later one loaded the agent into a JVM whose connection had
  already carried requests; that end counts from a later
  request, and its ordinals pair with the other end's earlier
  requests. A test with the server's ring read before, or its
  agent loaded after the connection's first requests, paired
  `/a` with `/c`. Now an end numbers a connection only if the
  session saw the connection start in that process (a connect,
  an accept, or a handshake or ESTABLISHED transition; not an
  initial snapshot, #35) no earlier than the ring's creation
  and, when the session took a ring whose tail another reader
  had moved (at its first take: past 0; at a take after a give,
  #58: past where it left it), no earlier than that take. Every
  request on such a connection completed after it began, so its
  record is in the ring. A connection already open when the
  session began has no known start, so without #70's connection id
  it gets no ordinal on either end, whatever its agent. The agent
  writes a load word into the ring header (offset 48, in what was
  zero padding, before the magic; bit 0: loaded by premain, at the
  JVM's start, before any application code ran; an older agent
  reads as a live attach). Amended by #70 (task 9u4): a request
  whose record carries a connection id, in a ring that has the
  load bit and that no other reader had taken from, is numbered
  by that id, also when its connection was open before the
  session; every other request keeps the rule above. The owner
  chose (2026-12-05) "strict now, conn id later". No ordinal
  is a lost pair, the hops still pair by time; a wrong ordinal
  is a wrong pair. The ring's creation is converted with the
  clock offset of the poll that found it, which a suspend only
  makes later (stricter). One edge remains, documented: a live
  attach's ring exists before its HTTP hooks are in
  (`retransformHttp`), so a connection begun and used within
  that window can still be numbered short. Rejected: an
  agent-side ordinal (an agent loaded late cannot know the
  earlier requests either); a start guessed from the ring's
  creation against the process's start (a live attach can come
  right after the start); and, for a ring with the load bit and
  no other reader, counting an open connection's requests from
  before the session by tallying them by the ends they name (the
  review's round 2): a tally names a 4-tuple, not a connection,
  so an earlier connection on the same ends, closed before the
  session, counts too, and on a reused port the two ends count
  differently — a server counts the requests of another client
  process that held the client's port before, which that client
  never made, and a client counts those it sent to an earlier
  server on the same address and port (a restarted server JVM,
  another server since), which the server's ring does not hold.
  Either way the ordinals pair the wrong requests.
- **#69 Size queries and `available()` are hooked** — decided
  2026-12-06 (task 6u4, found in jr4; amended the same day by task
  ju4, 6u4's review). #61 hooked `FileInputStream.length` because
  the application's own file I/O made an `fstat` no row bracketed.
  Three more natives call `fstat(2)` for Java code the same way,
  checked with `javap` on 17.0.9, 21.0.6 and 25.0.5:
  - `RandomAccessFile.length()` — `length0`, which only does
    `fstat`. Hooked (kind `stat`, native `length0`, `fstat`) in
    the 21 and 25 tables. In 17 `length()` is itself `native`:
    the transformer skips native methods (nothing to bracket
    inside), so 17 stays `none` for it, a documented limit.
  - `FileChannel.size()` — `FileChannelImpl.size` calls the
    dispatcher's `size(FileDescriptor)`, whose native `size0`
    does only `fstat`. Hooked at the dispatcher, where the table
    already brackets reads, writes and seeks of channels
    (`UnixFileDispatcherImpl` in 21 and 25, `FileDispatcherImpl` in
    17): kind `stat`, native `size0`, `fstat`.
  - `FileInputStream.available()` — `available0`
    (`handleAvailable` in `io_util_md.c`, the same branches in
    17.0.9, 21.0.6 and 25) starts with an `fstat` on every
    descriptor. On a regular file it takes the size from that
    `fstat` and the position from one `lseek(fd, 0, SEEK_CUR)`
    and returns the difference; on a pipe, a tty or a socket the
    `fstat` only tells the kind and `ioctl(FIONREAD)` gives the
    answer; a regular file whose position is beyond its size, and
    any other kind, get up to three `lseek`s. `strace` under the three JDKs: a
    5000-byte file after one byte read gives `fstat` (`S_IFREG`,
    `st_size=5000`), `lseek(SEEK_CUR) = 1` and 4999; a pipe and a
    pty give `fstat`, `ioctl(FIONREAD)`. The tracer's default set
    has `fstat` and neither `lseek` nor `ioctl`, so each call was
    one `newfstat` event without a Java method. `available()` has
    a body in all three JDKs (in 21 with `Blocker` calls around
    the native). Hooked in all three tables: kind `stat`, native
    `available0`, `fstat`, `lseek` and `ioctl`, the native's own
    calls.

  All are one call by the application's own code — its own or a
  wrapper's on its behalf (`BufferedInputStream.available`, a
  reader's `ready()`) — whose `fstat` the tracer already emits, so
  #61's reasons apply: the `fstat` is attributable to a stack, and
  the rows add three probed natives (two in 17) and no events (#25
  unchanged). The price is the agent's usual one per hooked call,
  a stack walk (#6). `length` and `size` precede much larger I/O.
  `available()` can be polled in a loop
  (`while (in.available() > 0)`), and the loop then pays the walk
  per poll, as a loop of single-byte `read()`s, hooked from the
  first table on, pays it per byte: on the laptop (JDK 21.0.6,
  200 000 calls on one file, agent with a ring, no tracer, load
  15) `available()` took 0.8–0.9 µs unhooked and 6.4–7.9 µs
  hooked, `read()` 0.6 µs without the agent and 6.1–7.6 µs with
  it; under a tracer the native's uprobe pair comes on top for
  both (about 3.5 µs in S1). The first text of this decision left
  `available()` out, calling its `fstat` "a readiness check, not a
  size query" before "two `lseek`s"; on a regular file that was
  wrong (the review of 6u4 found it with `strace`), and what
  remained, the cost of a polled call, is no other than the cost
  the table already accepts for `read()`. The agent's `nostack`
  option drops the walks of every hook alike, and with them the
  attribution ([schema/java.md](../../schema/java.md)).
- **#70 HTTP records carry a per-connection id; it numbers
  connections open before the session** — decided 2026-12-06 (task
  9u4, the follow-up #62 promised). #62 gave a connection already
  open at the session's start no `req_seq`, because the requests
  from before the session could be matched to it only by its ends,
  and a 4-tuple is not a connection: after ephemeral port reuse
  the server's count includes another client process's earlier
  requests. A counter per connection object has no such gap, so:
  - *The id.* The agent gives each connection object a HTTP hook
    sees a per-JVM id on first sight (a counter from 1, kept in a
    weak map, so a closed connection frees its entry) and writes
    it into the HTTP record: ring format version 9, one more u64
    at the end of the fixed part (`HTTP_HEAD` 104 to 112 bytes; 0:
    no id). The map is a `WeakHashMap`, keyed by the object's own
    `equals`/`hashCode`, not by identity as this text first said
    (task lu4); that is the same thing for the classes named next,
    checked on JDK 25 and Netty 4.1 and 4.2: `Socket`, `SSLSocket` and
    `HttpConnection` declare neither method, and Netty's
    `AbstractChannel` has a final `equals` that is `this == o`. A
    connection class that compared by value could give two live
    connections one id; none of the hooked ones does. The object
    is the one that lives as long as the TCP connection and no
    longer: a Netty `Channel`, OkHttp's and `HttpURLConnection`'s
    `Socket`, the JDK `HttpServer`'s `HttpConnection`. Apache's
    connection object can reconnect on
    a new socket and keep its identity, a servlet request names no
    connection and `java.net.http` hides its channel, so those
    three write 0 and keep #62's rule. An id is meaningful only
    inside its ring (pid and incarnation): every agent counts from
    1.
  - *The tracer.* It reads versions 8 and 9 (a version 8 record
    has no id: 0); an agent of 9 against a tracer of 8 fails with
    the version error, as every bump has. A request with an id
    counts per (ring, id), not per kernel connection, from the
    ring's first record, and only when the ring holds every
    request of the JVM: the load bit is set and no other reader
    took from it (#62's whole-from test, its `born` part dropped
    because the id replaces it). Then it counts a request from
    before the session too (it is skipped, #27, but takes its
    ordinal) and gives the session's requests the ordinal that
    follows. The existing stops stay: HTTP/2, a lost HTTP record,
    several exchanges, an unordered record, `sendAsync`. A request
    without a kernel connection gets no ordinal as before. A
    ring's counters end with the ring (task lu4, the review of
    9u4, which found them kept per pid for the session, so that a
    restarted JVM under the same pid continued the dead one's
    counts and its requests paired wrongly): they are dropped when
    the ring is closed (replaced by a later ring of the pid, or
    retired after its JVM's exit) and its last queued record has
    been numbered, which also keeps a long session from holding
    the counters of every JVM it saw.
  - *Why it pairs.* Both ends of one connection count from its
    first request, since both agents saw it from the JVM's start;
    a reused port is another connection object, so another id.
    Rejected, as in #62: counting by the ends.
  - *Cost.* One weak-map lookup per recorded request, no syscall,
    measured in task 9u4 (docs/schema/java.md) beside the stack
    walk the record already costs.
  The schema does not change: `req_seq` keeps its meaning.

- **#104 Opt-in caller identity at application boundaries.** Masked HTTP
  headers cannot establish a caller. Allow trusted local version 1 rules
  to describe application request scopes and observations by exact JVM
  method signature. Check jars offline. Resolve accessors lazily, within
  the defining loader. No rules means no instrumentation of these methods.
  Do not read credentials or infer an identity from traffic. Reject
  sensitive selectors and withhold credential-like values before the
  ring. Scope by direction and thread, limiting each scope to four
  schemes. A claim is weaker than a successful check. Rejection takes
  precedence over failure, success and claim. Missing coverage cannot
  establish anonymity.
- **#105 Append auth evidence to trace v1.** A custom library can have
  no HTTP hook. Carry separate unsampled records with the span, Java
  context, checked outcome and optional identity. Use the existing
  unique socket match or, without endpoints, a unique socket seen
  within the span. Ambiguity stays unlinked. Prefer incoming evidence
  per connection to avoid counting the same call on two hosts. Keep
  unlinked records and coverage visible. A shared account establishes
  neither application ownership nor a successful request.
- **#106 Deploy signed project rules.** A rule chooses code that runs
  with the application's privileges. Confined sessions can use only
  the project's pinned file in the installed lib directory. Sign this
  file separately and explicitly, verify it on both hosts and check
  the version like the agent. Compare the digest of the requested
  bytes to the first agent's ring. Ignore observations from other
  configurations and tell the operator when a JVM needs a restart.
