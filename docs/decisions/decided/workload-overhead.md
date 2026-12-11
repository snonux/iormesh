# Decided — test workload and overhead budget

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).

- **#5 Test workload scope** — same repo, `workload/`
  (adopted with M0, 2026-11-18). A plain Java 21 app built with
  the JDK alone (`javac` + `jar` via `mage workloadBuild`, no
  Maven or Gradle), so the thing being traced never has an
  excuse to behave differently from a real app. The OTEL
  flavor (M3, task za4) is the one dependency, kept outside the
  core jar: its own module and jar, run against the vendored
  OpenTelemetry API jars (`workload/otel/third_party`). The
  third-party HTTP libraries of decision #22 (task de4) follow
  the same pattern: `workload/libs`, `workload-libs.jar`,
  vendored under `workload/libs/third_party/<library>`.
  Decided (review of de4): the repo carries these jars — about
  13 MB, each SHA-256-pinned in the magefiles and documented in a
  PROVENANCE file — so the workload builds offline and
  reproducibly; the size is accepted as the price of that.
- **#25 Tracer overhead and volume budget** — settled by S3
  (2026-11-18; numbers and method in
  [docs/spikes/s3-overhead.md](../../spikes/s3-overhead.md)). The
  four numbers, as M1 measured them on `syscall-burst`, and the
  budget M2 onward is accepted against:
  1. *tracer CPU* — M1: 6.6–13 µs per event (medians). Budget:
     ≤ 2 µs per emitted event on `syscall-burst` (median) — one
     core then sustains 500 k events/s, five times M1, which
     together with aggregation covers the burst (task
     wc4 brought it to ~1.5–2 µs on a busy host; task md4
     measured 1.2 µs at 1 thread and 1.7 µs at 4, unfolded,
     medians of 5 — s3-overhead.md, "Follow-up (wc4)" and
     "Follow-up (md4)"; at md4's load, 4.6–9, the item passes).
     Task ae4 (after 8e4's dispatch, load 9.8–11.8): 3.0 µs at
     1 thread and 3.1 µs at 4, over budget; interleaved against
     the build before 8e4 at load 8–14, 2.18 / 3.55 µs before
     and 2.08 / 2.15 µs after — no 8e4 regression, but both
     builds over 2 µs at load ≥ 10 (s3-overhead.md, "Follow-up
     (ae4)"); task ee4 re-measures it on M4's segment writer
     (it gates M4's acceptance), the limit unchanged. With the
     Java join (`-spool`, every event joined): 5.2 µs, over
     budget (2b4; td4's Java mark measured +0.7 µs per marked
     event on top, within the host's noise, s3-overhead.md
     "Follow-up (td4)"). Task ud4 cut the
     consumer's per-event work (a per-event clock syscall, the
     mark's reflective decode, the join's map keys, the event's
     copies, integer and string encoding): instructions per event
     −34 % with `-spool` and −19 % without; at load 8–13 the
     `-spool` tracer still spends 3.8 µs at 1 thread and 5.6 µs at
     4 (from 7.6 / 9.2, task clock, medians of 5); the plain
     unfolded burst is under at 1 thread (1.7 µs) and over at 4
     (2.28 µs, 30–58 % of records lost), load 6.5–10 — `-spool` stays
     **over** budget, its next step being M4's output format
     (s3-overhead.md, "Follow-up (ud4)"); task ee4 re-measures
     on M4's segment writer, the limit unchanged. That writer
     (task 8b4) costs ≈ 3× the NDJSON sink per event (≈ 10.4 k
     vs ≈ 3.4 k instructions on the burst event), so the
     parquet path starts further over, not under;
     `DataPageStatistics(false)` (≈ −7 %) is the one known
     cheap lever. Task ee4 (2026-11-20) replaced the events
     file's `parquet-go` writer with a columnar encoder of its
     own (writer 11.2 k → 2.5 k instructions per event) and
     measured the segment path, interleaved against the build
     before it, medians of 5: plain unfolded **passes** —
     0.85 µs at 1 thread and 1.62 µs at 4 (from 2.68 / 3.14;
     5.8 k / 6.0 k instructions, 2.6 k / 3.1 k cycles per event,
     load 2.5–3.6); `-spool` with every event joined stays
     **over** — 2.89 µs at 1 thread (load 3–41) and 4.82 µs at 4
     (load 41–46), 11.5 k / 12.0 k instructions and 5.8 k /
     7.7 k cycles per event (from 4.43 / 5.82 µs). Owner
     decision (2026-11-20, delegated to an advisor): the
     original ≤ 2 µs covered `-spool` with every event joined and
     was not met (2.89 / 4.82 µs after ee4). The limit is hereby
     changed for that case only: ≤ 4 µs per emitted event and
     ≤ 12.5 k instructions per event, valid at load ≤ 10 with
     every event attributed and zero loss. This is a relaxation,
     argued by the extra agent records each joined event consumes
     (one core still sustains 250 k joined events/s) and by the
     default fold keeping JVM hot loops out of the join. Plain
     stays ≤ 2 µs.
     Re-measured by those rules after one more round of join cuts
     (task ee4: unboxed agent-ring drain, chunked bracket lists,
     no per-event java allocation), interleaved, medians of 5, load
     4.4–8.7, every `-spool` run attributed and lossless: `-spool`
     1.90 µs and 11.1 k instructions at 1 thread, 3.75 µs and
     11.8 k at 4 — **passes** the changed limit; plain 1.59 µs at
     1 thread and 1.95 µs at 4 (5.8 k instructions both, unchanged
     by the cuts) — **passes** 2 µs, though the unfolded plain
     4-thread runs lost 30–50 % of their records to a full ring
     (recorded, not gated). Both CPU-time passes are narrow: the
     medians sit inside the ~±20 % run-to-run noise (2 of 5 runs
     over the limit at 4 threads in each case), so the instruction
     counts — well under 12.5 k — are the robust part of the pass
     (s3-overhead.md, "Follow-up (ee4): owner decision").
     Measured as the tracer's own user+sys CPU time per event
     from its ready file to its exit (load and attach excluded),
     which host load moves less than wall time — not nothing: on
     a loaded SMT host one thread's CPU time still spreads 2–3×,
     hence medians of ≥ 5 runs. Task ak4 (2026-11-26, Rocky 9.9 on
     the 2-vCPU `iom1`, after the msghdr handlers, ti4, wi4 and
     lh4): 1.06 / 1.05 µs at 1 / 4 threads, the build before them
     1.02 / 1.00 — passes; a msghdr event on a netlink-heavy load
     costs 3.9 µs (not gated; task am4), 1.50 µs after am4's
     reflection-free decode (task 9m4, same VM). Task uq4
     (2026-12-04, laptop, Linux 7.3, the cq4 branch, under the
     deployed one-core and 1 GiB caps): 1.05 / 1.20 µs at 1 / 4
     threads with following off, 1.03 / 1.13 µs on, and 1.26 /
     1.34 µs for a followed process's events — passes; peak memory
     0.24 GB; bystander 1.13× off, 1.11× on; following on adds
     61 % verified instructions and ~1.5 s of CPU at load, which
     #25 does not budget. A connection waiting for its fuse held
     every later event in memory for up to 5 s, near the cap at
     ~100 000 events/s, with following off or on: reported
     ([s3-overhead/following.md](../../spikes/s3-overhead/following.md))
     and its memory bounded by #66 (task lt4; re-measured by task
     hu4, 2026-12-06: peak 0.32–0.38 GB against 0.59–0.88 GB, the
     per-event cost and the loss of such a burst not brought back
     to a run without the connection). Task 2v4 (2026-12-08, same
     method, not measured on el9) found why, the queue copying
     what it held each time it grew, and stopped it (#66,
     *Storage*): 1.16–2.08 µs at 1 thread, 1.11–1.24× the run
     without the connection in the same round (before: 1.6–2.9×),
     and no record lost in 3 of 4 rounds (before: 123 910 –
     283 268 in every round);
  2. *bystander cost* (host-wide, every untraced process) — M1:
     ~1.14× per traced-kind syscall at 4 and 16 threads. Budget: ≤ 1.25× on
     `syscall-burst` at 4 threads, paid only while a trace runs.
     Measured as the median of ≥ 10 interleaved traced/untraced
     pairs, pinned with taskset (tracer on its own core), on the
     bystander's user+sys CPU time; the wall-clock ratio is
     recorded alongside, and if its median exceeds 1.25× while
     CPU time passes, the item stays open and one run is taken
     on a host with its background load paused (2026-11-19: the
     quiet-host rule replaced, the limits unchanged). Task md4:
     1.19× and 1.15× (CPU time) in two sets of 10 pairs, wall
     clock 1.21× and 1.14×, so the guard did not trip. Task
     ae4, after 8e4's `raw_syscalls` dispatch: 1.16× and 1.14×
     (wall clock 1.16× and 1.19×) — passes; a bystander of a
     kind no family traces (a `getppid` loop) pays ~2.0×,
     recorded, not gated (s3-overhead.md, "Follow-up (ae4)").
     Task 4f4 (M7's PID-namespace targeting): host mode
     unchanged; for a tracer in a PID namespace the item was
     open — on a quiet host (load ~2) 1.25× / 1.30× CPU and
     1.28× / 1.27× wall clock at 1 / 4 threads, beside host mode's
     1.27× / 1.20× (wall 1.30× / 1.23×) in the same set
     (s3-overhead.md, "Follow-up (4f4)"). Task 9f4 cut the
     tracer's kernel cost per bystander syscall by 17 % in both
     modes (a target-hint bitmap before `target_map`, the scope
     test in the dispatcher): the namespace item **passes**, 1.23×
     / 1.23× CPU, wall 1.22× / 1.21× (20 pairs per thread count,
     load 2–9), beside host mode's 1.19× / 1.15× and the old
     build's namespace 1.23× / 1.23× (wall 1.24× / 1.25×) in the
     same set — a thin margin the burst barely resolves; the
     instruction counts are the firm part (s3-overhead.md,
     "Follow-up (9f4)"). On el9 (task ak4, `iom1`, 30 pairs):
     1.255× after the msghdr handlers and 1.245× before them, wall
     1.269× / 1.261× — the handlers change nothing, but the item
     is **over** by a hair on el9 in both builds, task 9m4
     (s3-overhead.md, "Re-measure on Rocky 9.9"). Task 9m4
     (2026-11-26, same VM): **1.252×** CPU, wall 1.265× (50
     pairs) — on the line. The trace adds ~0.32 µs to each
     bystander read or write, no more than on the laptop
     (0.28–0.37 µs); 70 % of it is the `raw_syscalls` tracepoint
     path with an empty program (1.18× alone), the rest the
     dispatcher's mirror lookup and scope test, which no cheap
     change removes. The ratio is higher because the el9 guest's
     syscall is cheap (1.26 µs on xfs, one CPU, against
     1.9–2.7 µs on the laptop's btrfs) and because the guest runs
     retpolines, PTI and MDS clearing (bhyve hides the N100's
     `ARCH_CAPABILITIES`): booted with `mitigations=off` the same
     VM measures 1.195× (wall 1.22×) (s3-overhead.md, "Follow-up
     (9m4)"). *Amended (owner, 2026-11-26):* keep ≤ 1.25× as
     the gate on a host whose CPU mitigations are the hardware's
     own (bare metal or a
     hypervisor that passes `ARCH_CAPABILITIES`), and accept the
     measured **1.25× (CPU) / 1.27× (wall)** as el9's figure in a
     guest running the full software mitigation set, with the
     added CPU per bystander read or write (≤ 0.35 µs there) as
     the figure that must not grow;
  3. *loss* — M1: 16–42 % of ring records on a sustained burst,
     0 on a short burst and on the M0 scenarios. Budget: zero
     lost records on every M0/M2 scenario, and < 1 % on
     `syscall-burst` at 1 and 4 threads with aggregation on, both
     counted in lost records — skipped program runs are reported
     apart as possible loss, not in the budget (task vd4, "Trace
     output contract"). Any loss is an explicit `drop` event.
     Task vc4's aggregation lost 0 in 3 runs each at 1 and 4
     threads, on a busy host (s3-overhead.md, "Follow-up (vc4)");
  4. *volume* — M1: ~326 B/event NDJSON, zstd ×18. Budget:
     ≤ 30 B/event compressed (≈ 18 MB per minute at 10 k
     events/s, ≈ 4.3 GB per 4 h session), measured as zstd -3
     on the NDJSON until the M4 parquet writer exists.

  In-kernel aggregation (ior's model): repeated read/write on
  one fd instance by one thread are summed per flush into one
  event with a count; every event that changes fd, socket or
  process state stays individual, so goldens and attribution
  are unaffected. Implemented by task vc4
  ([docs/implementation.md](../../implementation.md) M2 step 11,
  [docs/schema.md](../../schema.md) "Folded reads and writes"):
  a call folds only once its key (thread, fd instance,
  direction) has sent four hot calls individually — hot meaning
  within 1 ms of the previous one and itself returning data
  within 1 ms — so declared single calls stay exact; the folded
  event carries `args.count` (≥ 2) and summed `bytes`; every
  other traced call of the thread flushes first; `iormesh run
  -aggregate=false` turns it off for debugging. Enforcement: the
  budget is checked by a documented `spikes/s3/measure.sh` run
  per milestone by the paired CPU-time method above, load
  average recorded, not gated (CI machines are too noisy for a
  perf gate); the zero-loss criterion is part of the integration
  suite.

- **#66 The held queue is bounded** — task lt4, 2026-12-06. Decided
  before the code; closes the memory item #25 reported (task uq4,
  [s3-overhead/following.md](../../spikes/s3-overhead/following.md),
  "The correlator's hold-back").
  - *The problem.* A socket event waits up to the fuse window (5 s)
    for its connection's other end, and every event behind it waits
    too, so the sink sees seq order. A target whose connection goes to
    an untraced peer made the queue hold what it did in 5 s: a 0.5 s
    burst of ~400 000 events peaked at 0.8 GB, ~100 000 events/s
    sustained would reach the 1 GiB cap.
  - *The bound.* The queue holds at most `Config.MaxHeld` events
    (`correlate.DefaultMaxHeld`, 65 536; measured at 0.07–0.15 GB of
    the tracer's `memory.peak`, about 2 KB an event, by task hu4,
    and at 0.00–0.03 GB since the queue stopped copying itself,
    see *Storage* and *Cost*).
    While it holds more, the head's socket event leaves
    early: it takes its own conn id as after the fuse window
    (unresolved), and so does every event of that socket behind it,
    also when the socket is established only afterwards: it then
    neither fuses nor waits, so one socket never has two conn ids
    (task hu4).
    Seq order and the rest of the fuse semantics are unchanged: below
    the cap a socket event waits its full window, so a peer that
    shows up in time fuses as before.
  - *Storage* (task 2v4, 2026-12-08; no change to what a trace
    holds). The queue keeps its events in blocks of 256, filled at
    the tail and emptied at the head, and never moves a held event
    (`internal/correlate/heldqueue.go`); an emptied queue keeps two
    blocks, 0.3 MB. It was one slice grown by `append`, which past
    256 entries grows by a quarter and copies all it holds: filling
    it to the cap allocated and copied about five times its final
    size, 190 MB for 35 MB of events (an entry is 544 bytes), into
    memory the kernel had to fault in, while the target's burst
    ran, and the 35 MB array then stayed for the session. That, not
    a standing full queue, was the per-event cost and the loss task
    hu4 measured and could not explain (see *Cost*). Rejected: a
    smaller cap, which shortens the fill and cuts a fuse window
    sooner, a change of what a trace holds for a cost that was a
    defect; reserving the cap's 35 MB at start, which every session
    would pay for; a queue of pointers, which costs the common case,
    an event that leaves at once, an allocation each.
  - *Nothing is lost silently.* Releasing early drops no event: the
    choice is to release, not to drop (rejected: dropping events,
    which would lose records and need a loss count; spilling to disk,
    which adds an I/O path for a case that is a bound, not a goal).
    What can change is the conn id: a peer that would have fused
    after the early release gets its own id, as one that came after
    the window. The count is `Correlator.FuseCutShort`, and the
    session's summary line says `; fuse windows cut short N (events
    left unresolved to bound memory)` when it is not zero
    (troubleshooting.md). N counts sockets, one per window cut
    short, not their events.
  - *Cost.* One length compare per release, none per event while
    under the cap. Measured on the real tracer with uq4's method
    (laptop, Linux 7.3, not measured on el9; the burst of ~400 000
    unfolded events behind a connection to an untraced peer,
    following off, under the one-core and 1 GiB caps;
    [s3-overhead/following.md](../../spikes/s3-overhead/following.md),
    "The hold-back after the cap" and "Where the hold-back's time
    went"). Task hu4 (2026-12-06, a busy host), the cap alone:
    `memory.peak` **0.32–0.38 GB** (before the cap 0.59–0.88 GB;
    without the connection 0.23–0.26 GB), so memory is bounded;
    but 1.36–3.61 µs of tracer CPU per event at 1 thread, 1.2–2.1×
    the run without the connection in the same round, and
    127 543 – 273 210 records lost where that run lost none. Task
    2v4 (2026-12-08, load 4–5, 4 rounds) found the cause: while
    the queue filled, the tracer read the ring at 0.54 M records/s
    against 1.8 M/s without the connection, a quarter to a third
    of the trace loop's CPU in `growslice`, and the 16 MiB ring was
    full after 215–254 ms; after the one cut it read at the control's
    rate, so nothing per event is left behind. With the queue in
    blocks (*Storage*): **1.16–2.08 µs** per event at 1 thread,
    **1.11–1.24×** the control of the same round (the build
    before, interleaved: 1.94–3.08 µs, 1.6–2.9×), records lost
    **0, 0, 26 424, 0** by round (before: 168 891 – 283 268),
    `memory.peak` 0.27 GB (control 0.24–0.27; before 0.32–0.36).
    *What stays:* holding 65 536 events still writes 35 MB once
    per cut window, 51–161 ms of CPU in these rounds, and an
    unfolded 1-thread burst leaves the control only 4–6 MB of
    the ring, so a round can still lose records (one of four
    did); at 4 threads the control itself loses 155 643 – 220 961
    and the connection adds to it (246 632 – 283 382; before
    338 655 – 349 409). Aggregation, the default, is what #25's
    loss item is gated with. `BenchmarkHeldBurst` (the correlator
    alone, smaller events, 3 runs): uncapped 1.0–1.2 µs per event
    (2.0–2.7 before the blocks), 400 003 held; capped 2.1–2.2 µs
    as before, its socket writes' own cost, and 2.3 MB of heap at
    the end where the slice left 43 MB.

- **#72 A run can leave the file family out** — task gv4,
  2026-12-09, the owner's request ("can iormesh be started to only
  trace network I/O?") and choices: the default stays, the switch
  opts out, and what is not wanted is dropped in the kernel.
  Recorded before the code.
  - *The switch.* `iormesh run -no-trace-families file` (ior's flag
    name, next to `-trace-families`). Only `file` can be left out: a
    run without `socket` could join nothing, and the opt-in families
    are left out by not naming them. Any other name is a usage
    error, and so is `file` on both flags. It composes with
    `-trace-families` (`ipc`, or `all`, which then is every family
    but file). Without the flag a command line selects what it
    always did: #7's default, file and socket on, is unchanged.
  - *What such a run attaches.* The socket family, which now holds,
    besides its own calls and the shared `read`, `write` and
    `close`, the calls a socket's descriptor goes through as a
    file's does (`internal/tracepoints`,
    `socketDescriptorSyscalls`): `readv` and `writev`, which move a
    stream's bytes (without them the byte sums and #26's clock proof
    would have holes), and `dup`, `dup2`, `dup3` and `fcntl`, by
    which the correlator follows a connection through its copies and
    learns which descriptors an exec closes. They were in the file
    family only; the default set is the same set of syscalls. Not
    attached: the opens, the stat family, the positional calls and
    the rest of the file surface, so such a trace holds no file's
    path. The lifecycle is always on: `exec` and `attach` events
    still name the executable, and a unix socket's `bind` and
    `connect` its path.
  - *Dropped in the kernel.* Nine of those calls take any
    descriptor. Their enter handlers judge it, right behind the
    scope gate, and send nothing for one that is surely no socket
    (`internal/c/fdfilter.c`); the exit of such a call sends nothing
    either. With the `ipc` family on, a FIFO passes too, since a
    pipe's read, write and close are how that family sees its data.
    `dup2` and `dup3` pass when either descriptor does: the new
    number may be a socket the call closes. Rejected: filtering in
    the correlator, which the owner ruled out and which pays #25's
    per-record cost for every file call first; attaching only
    socket-specific calls, which loses every stream that uses
    `read` and `write` (a JVM's).
  - *Fail open, and no exit without its enter.* A call is dropped
    only if its enter could judge the descriptor and could leave its
    verdict for the exit; otherwise both records are sent. A number
    with no file behind it (EBADF) counts as no socket. Nothing is
    counted as lost for a dropped call: the run asked not to see it.
  - *The verdict's way to the exit.* An exit sees only the return
    value, so the enter writes the verdict under the thread's id into
    the enter-state map every exit hook already looks up
    (`emit_event` 2). A socket's call therefore pays the walk at its
    enter and nothing more; a dropped call pays one hash write and
    its delete in place of two ring records and their user-space
    handling. Rejected: a map of its own (one more lookup on every
    passing exit), the fold's per-thread state (read and write only,
    and only with aggregation on), judging again at the exit (the
    descriptor is not there, and after `close` neither is the file).
    Amended 2026-12-10 (task xv4): the exit handlers of the nine
    calls do that lookup themselves, ahead of their clock read, and
    return on the verdict, so a dropped call reads no clock at
    either end; a call that passes goes on with the state the
    lookup found and still pays one lookup. Its exit time is read
    after the lookup, where it was read before it: still the
    handler's one reading, taken before anything is sent. No record
    of a trace changes. Before, a dropped call's exit read the
    clock and then found the verdict, which is cheap where the
    clocksource is `tsc` and was most of a dropped call's cost
    where it is `hpet` (below).
    The three were weighed by what they add to a passing call, not
    each built and timed.
  - *Cost, measured* (2026-12-09, a busy laptop on 7.3 and a Rocky
    9.9 guest on it;
    [laptop](../../testing/sockets/data-calls.md#the-descriptor-filter-of-a-network-only-run-task-gv4-2026-12-09),
    [el9](../../testing/el9/network-only.md)). Of a child's 300,000
    file writes and 300,000 socket writes, unfolded, the default run
    sends 1,280,027 records to user space and the network-only run
    600,019, on both kernels, none lost. In the traced process a
    dropped file write was 276 to 455 ns cheaper than a traced
    unfolded one on the laptop (typed walk) and about equal on el9
    (probe-read walk; the rounds spread by more than the modes
    differ), and no cheaper than a folded one on either. A socket
    write showed no difference outside the spread. So the gain is
    the tracer's: records it no longer reads, correlates and writes.
    Its CPU time per record was not measured then. Task qv4
    (2026-12-10) measured it by #25's method on an el9 guest doing
    nothing else, for `syscall-burst`, a JVM's 1,000,000 file reads
    and writes, medians of 7 runs
    ([record](../../testing/el9/network-only-tracer-cpu.md)): by
    default and unfolded the tracer spent 1.80 µs of CPU per event at
    1 thread and 1.44 µs at 4 (1.80 s and 1.44 s from ready to exit,
    none lost); the network-only run's trace held 3 events and its
    tracer spent 0.09 s and 0.07 s. Folded, the default: 0.20 s and
    0.40 s against 0.09 s and 0.09 s. That guest's clocksource is
    `hpet` (4.4 µs a read), so the absolute figures are its own and
    compare with no earlier run; there a dropped call also cost the
    JVM about 4 µs less than a traced one (7.4 against 11.4 µs added
    per call), which by the code is the enter handler's clock read
    (inferred). Task xv4 (2026-12-10) then took the exit's clock
    read off a dropped call and measured both builds in that guest,
    medians of 7 runs
    ([record](../../testing/el9/dropped-exit-clock.md)): a dropped
    call added 0.66 µs to the JVM where it had added 7.51 µs (1
    thread; 0.66 against 6.55 µs at 4), the burst's wall time under
    a network-only tracer was 1.6 times the untraced one where it
    had been 7.5 times, and a traced call (11.5 µs), the tracer's
    CPU and the events did not change. On a laptop with `tsc`
    (kernel 7.3) the two builds did not differ outside the spread.
    In an el9 guest on KVM with `kvm-clock` they differed by at
    most 0.1 µs a call (task xw4, 2026-12-11, same record): 0.31 to
    0.40 µs a dropped call after the change and 0.34 to 0.50 µs
    before, a traced call 0.31 to 0.36 µs. The same guest switched to `hpet` (3.3 µs a read) gave
    0.33 to 0.39 µs where it had been 3.81 to 4.23 µs, one read
    less; why the first guest's saving was more than one of its
    reads is not explained. A workload mixing file and socket I/O
    was not measured.
  - *Markers.* The scenario markers are opens, so such a trace has
    none. `iormesh normalize -bracket` on it fails saying that the
    session traced no files; the suite's network-only test
    normalizes the whole trace instead, which with files off holds
    only the scenario's network I/O.
  - *The trace says so.* The session header gains `families`, set
    when the run's families are not the default pair (so a default
    trace is what older readers accept). `iormeshctl show health`
    prints them on the session's line with `file I/O not traced`,
    and the run says it when it starts: no reader should take
    missing file events for a process that touched no file.
  - *Controller.* `-no-trace-families=file` is a per-project tracer
    flag like any other (`iormeshctl add … HOST
    -no-trace-families=file`), passed to every start and to a pod's
    run. A host that `expand` enrolls inherits it from the project
    that revealed it (#74, 2026-12-10; until then it got no
    pass-through flags at all and traced files until the operator
    registered it otherwise).
  - *Limits, documented rather than engineered away.* A descriptor
    passed over a unix socket or inherited is judged like any other,
    by what it is at the call. The opt-in `poll` and `zerocopy`
    families are not filtered: `epoll_ctl` on a file descriptor and
    `sendfile` from a file are reported as before; but `read`,
    `close` and `dup` of an epoll descriptor are dropped with the
    file descriptors (an anonymous inode is no socket). A verdict
    whose exit the kernel skipped (#64) can cost the thread's next
    call of that syscall its exit record. The verdict is taken at
    the enter: a program that races on its own descriptors (another
    thread puts a socket at the number between the walk and the
    call) loses that call's records, and a `close` judged a file's
    that then closes a socket leaves the correlator the old binding
    until the number is bound again. A dropped call is no flush
    point for folded writes (as an untraced call is not,
    `rwagg.c`), so a thread that blocks in a dropped read holds its
    socket sums until its next traced call. Reasoned from the code
    (task gv4 review), not measured.

- **#74 A host that expand enrolls inherits its revealing project's
  family flags** — task ov4, 2026-12-10, the owner's decision
  ("a host enrolled by expand inherits the revealing project's
  family flags"). It amends #72's controller rule, under which an
  enrolled host got no pass-through flags and so traced files even
  when the project that revealed it was network only: the mesh grew
  out of the scope the operator had chosen, on hosts nobody had
  looked at yet. Recorded before the code.
  - *Which flags.* `-trace-families` and `-no-trace-families`, and
    nothing else. Every other flag of the revealing entry
    (`-duration`, `-spool`, `-agent`, the disk bounds) is about that
    host and stays there: the new session still runs for the default
    4h. The entry is written in one spelling whatever the revealing
    one's (`-no-trace-families=file`; names lower-cased and sorted),
    and the names are not checked: the revealing session already
    runs with them.
  - *Whose flags.* A peer is enrolled under one project, the first
    by name of those whose connections revealed it (M6). That
    project's flags count, as the registered hosts that revealed the
    peer under it register it. A second revealing project gets no
    session on the new host, so its families neither count nor
    conflict. A revealing host that no longer registers the project
    says nothing; when none says anything, the defaults apply, as
    before.
  - *Disagreement is not resolved.* When two hosts register that
    project with different families and both revealed the peer, it
    is not a candidate: `expand` lists it as `family_conflict` with
    each host's flags, `-apply` leaves it alone, and it costs the
    mesh no node. The operator adds it by hand with the flags it
    should have. Rejected: the narrower selection (a whole project's
    host would lose its file I/O unasked), the wider one (files
    traced on a host of a network-only project, which is what this
    decision ends), and the first host by name (an answer nobody
    chose).
  - *Only new entries.* Expansion never edits an entry: a registered
    host is `enrolled`, not a candidate, so neither a host the
    operator wrote nor one an earlier round enrolled changes — a
    host enrolled before this decision keeps tracing files until its
    entry is edited. Pods are not involved: a pod's traces reveal
    nothing (`via_unregistered`, only the registry's servers grow
    the mesh), and expansion never enrolls a pod.
  - *Shown before it happens.* The plan names the inherited flags
    under the candidate (`flags … (project …)`; `flags` in the
    JSON), and `-apply` repeats them on its `enrolled` line. A
    candidate that inherits none prints as before. `Enroll` refuses
    a proposal whose candidate carries anything but family flags.
  - *Override.* Before the round: `iormeshctl add` the host with the
    flags wanted; expansion then finds it enrolled. After it: edit
    the flags of its entry in `servers.yaml` and deploy again.
    Rejected: an `expand` flag to turn inheritance off — one more
    switch for what the registry already says.
