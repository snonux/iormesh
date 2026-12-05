# Decided — a JVM's ring between sessions

Part of [Following local peers](../following.md), in
[Decisions](../../../decisions.md). It builds what
[#45](local-peers.md) asks for under "An explicit session is not
harmed", on [#55](claims.md)'s claims.

- **#58 A following session hands a JVM's ring over to the session
  that targets it** — task rq4, 2026-12-03. Decided before the code.
  The owner's answers of 2026-12-03 are in "The window" and "The
  request"; the orchestrator's in "Who yields, and when", "The build
  counts once" and "Limits".

  **What #45 asks.** A session may trace a process another session
  follows; the build must count nothing twice; the explicit session
  keeps the Java attribution it would have had, although the agent
  keeps the first load's spool; a follower closes the ring on request
  without unlinking it; the explicit session finds and checks the
  JVM's real ring; a confined session may do so only for a JVM it
  explicitly traces; no file a user can write starts or blocks a
  hand-over.

  **One reader per ring.** Unchanged: the flock on the ring's inode
  (#45), taken by `Take` before the epoch is bumped. A session knows a
  ring by its inode, so a ring it finds both in its spool and by the
  lookup below is one ring: two opens of one inode would make its own
  second lock fail for ever. The spools are scanned before the lookups,
  and the copy kept takes the spool's name if it has none (the review
  of rq4): only that name lets the session remove the ring of a JVM
  killed with SIGKILL (#27), and the spool lists a file once.

  **The request.** Root-only state that exists already: the JVM's
  entry in another live session's `target_map`, read through #55's
  scanner (a signature map held by a verified root tracer, pruned at
  each tick, gone with `kill -9`). For a tracer of the session's own
  build the entry counts only if its word is TRACED with the JVM's
  exact start (or 0); for another build any entry not NONE counts.
  Pending verdicts and words not activated yet do not. Nothing is
  written for a hand-over, and no file or socket exists that a user
  could write. *The owner's answer:* any explicit target asks for the
  ring, whether its session has `-spool` or not ("Yes, hand over"). A
  session without `-spool` does not read it, so the follower then
  loses that JVM's Java attribution for nothing; the user asked for
  the explicit session.

  **Who yields, and when.** Only a ring a session reads for a process
  it *follows* (#48's class). A target of any kind never yields, so
  explicit sessions that overlap keep today's first-come rule (#45).
  A following session looks at each tick of its loop and of its final
  drain (every 200 ms; the drains since task wq4), after its prune,
  when it holds such a ring or one handed over; it brings the
  scanner up to date first (#55's round without the lock: about
  50 µs when nothing is new). On a request it
  drains the ring once more, gives its lock up (the file and its
  mapping stay; nothing is unlinked), and decides the JVM's later
  events past the ring's last watermark at once as attribution
  none, counted in its summary; one stderr line names the pid. Once no
  other session targets the JVM any more, while the JVM lives and the
  session still holds its ring (until the JVM's exit retires it), it
  takes the ring again, with the resync every new reader gets; whether
  it still follows the JVM is not asked again. *The
  orchestrator's answer:* if it cannot look, it keeps its rings and
  says so once; the explicit session waits as for any busy ring, at
  most until the scan works again (after another session's death,
  one tick, #55).

  **The lookup.** A session with `-spool` looks for the ring of a JVM
  it traces outside its spools: when it begins to trace a running or
  exec'ing process (start targets, a pattern's matches, a port's
  owners) or takes one on (a followed peer), after each of its own
  agent loads (which now says that the JVM may have had the agent
  already), and 1, 2, 4, 8 and 16 s after either; then not again for
  that process. At most 1024 processes wait for a lookup; one past
  them is named once. A traced child that execs a JVM is looked up
  only after a load of the session's own. It opens `/proc/<pid>` as
  a directory, checks the process's start, reads `maps` there and
  takes the shared read-write mappings named `<pid>.ring` or
  `<pid>.<hex>.ring`, with the pid the JVM sees, from offset 0. It
  opens such a mapping through `map_files`, so the file is the very
  inode the JVM maps and no path is resolved in another mount
  namespace, and checks it as a spool's ring is checked: a regular
  file with at most one link, owned by the JVM's user, a valid header
  naming the JVM's pid, which must be the tracer's pid for it, created
  after the JVM started. It checks the start again. Exactly one
  mapping must pass; two are refused and named. A ring not written
  yet is tried again on the backoff; a JVM in another PID namespace is
  dropped without a word. A ring found so in another spool is never
  unlinked by this session: that spool's own scan removes it once its
  JVM is gone. This covers an agent loaded by any session,
  ended or killed, or by `-javaagent` with another spool.

  **The build counts once.**
  - *Connections.* A connection one session saw both ends of, which
    its correlator fused, also offers its two ends to the fold of
    sessions (task ei4), so another session's end of the same socket
    becomes an alias of it: one socket, one edge, one row. Ends in two
    sessions of one host fuse by their ISN key, as before.
  - *Bytes and every count from kernel records.* For a process (host,
    pid, `pid_incarnation`), each session has a span from its first
    to its last record of it, on the host's boot clock. The sessions
    are ranked by when the lineage that brought the process into them
    started there (a child as its traced ancestor), later first, then
    by session key. A kernel record is counted only if no higher-ranked
    session's span holds its time; each span is widened by 1 ms, as two
    programs stamp one record nanoseconds apart, so at an edge a record
    may count once less, never twice. An `attach` event is each
    session's own, made at its take-on, and counts only for the
    top-ranked session (found by the two-session end-to-end test). So
    each instant counts one session; a session's own losses are not
    filled from another's. The build's rollup reads the records this
    way; the tally of what each session recorded reads them all. Later
    first,
    because #55 lets no follower take a process already traced, so the
    later of two overlapping sessions is the explicit one, and after
    the hand-over it reads the ring.
  - *Requests and DNS.* They come from the ring, which one reader
    consumes, so they are never duplicated and the span rule leaves
    them; an alias's requests count on its connection.
  - *The orchestrator's answer:* `iormeshctl query` shows each
    session's events as recorded, two sessions' copies of one syscall
    included: it is the evidence. The build, the report, the services
    and the conversations count once.

  **The window.** The ring is consume-once. Between
  the explicit session's start on the JVM and the hand-over, the
  follower reads the agent's records, so the explicit session's events
  of that window stay unattributed and its HTTP and DNS records of
  it are in the follower's trace (the build counts them once). The
  window is one tick of the follower (at most 200 ms) plus the
  explicit session's next poll (at most 200 ms, 50 ms while events
  come). On top comes what any new reader of a ring waits for, today
  too: the agent resends its dictionary at most once a second, and
  brackets read before it stay unattributed until their thread and
  stack show up again.
  Closing it would need a second cursor in the ring format or records
  passed between sessions. #45 says only the owner can accept this.
  *The owner's answer* ("Accept, documented"): accepted; the
  end-to-end test measures it. *Measured* (JDK 25, laptop, 2026-12-03,
  `TestFollowLocalHandover`, five runs): the hand-over came
  0.03 to 153 ms after the explicit session was ready; that session
  read the resent hook table 1.205 to 1.216 s after it was ready, the
  agent's once-a-second resync after the follower's own read making
  most of it.

  **Unprivileged users.** Only a verified root tracer that targets
  the JVM starts a hand-over; a user of the sudoers rule can do so only
  by tracing that JVM explicitly, which the rule allows, and then gets
  only that JVM's ring. Blocking stays the JVM's own user's accepted
  exception (#45); the ring is that user's 0600 file. A JVM decides
  what it maps, so it can only make up its own data (#27).

  **Limits.** A follower stopped by root, of an older build, or unable
  to look keeps the ring: the explicit session waits. A JVM in another
  PID namespace, or with two rings mapped, is not looked up. A ring of
  a SIGKILLed JVM in a spool no session scans again stays until
  reboot. *The orchestrator's answer:* UDP flows whose ends are in two
  sessions stay two rows until #56's flows have a key across sessions;
  a follow-up task adds the fold then. The rank can go the other way
  in #55's start race; counts stay single. An entry of a tracer of
  another build is taken without a start check, so a stale entry under
  a reused pid could start a hand-over of the new JVM's ring.

  **Constructions compared.**
  - *A: the other session's `target_map` is the request* (chosen): no
    new state, #55's trust and `kill -9` behaviour for free.
  - *B: a request file under `/run/iormesh`*: root-only, but stale
    after `kill -9` and needs its own liveness check. Rejected.
  - *C: a new "wants the ring" signature map*: tells a session with
    `-spool` from one without, but adds a map to every session's
    object and el9 load checks. Not built (the owner's answer under
    "The request").
  - *D: the lookup by the agent's spool path (an option file, or the
    path in `maps`)*: resolves a path the JVM controls, in its mount
    namespace. Rejected for `map_files`.
  - *E: the follower never reads a followed JVM's ring*: no window,
    but following loses Java attribution altogether. Rejected.
  - *F: dedupe events by matching records across sessions*: no stamp
    two sessions share for one syscall; time windows mispair fast
    loops. Rejected for spans.
