# Decided — a session's end looks for the targets it did not see

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).
It closes what [#51](activation.md) and [#52](following/promotion.md)
left of lost records: a target's descendant the kernel traces but the
session never learned of.

- **#57 A session's end looks for the targets it did not see** — task
  pq4, 2026-12-03. Designed by reading, with the orchestrator's
  answers to its open questions; decided before the code. (#56 is
  held for task sq4.)

  **What it settles.** A record the ring has no room for is dropped
  and counted (`lost records`), and the trace has a `drop` event for
  it. Most such records only leave a gap. One kind changes who the
  session thinks it traces: the fork record of a target's child. The
  fork hook gives the child its entry whether or not the record's
  reserve succeeded: a failed reserve changes nothing for the child
  (`iormesh_on_newtask`), so the child is traced, but the session does
  not know it. Since #52
  its activation record adds it to the live set (the orchestrator's
  answer there), and a port session that follows runs an activation
  pass before it ends. Three holes stay:
  - *A PID session, and a port session that does not follow,* run no
    pass. A child that makes no record before its creator exits (one
    blocked in a call no family traces, or one whose first records
    the full ring lost too) is not in the live set when `over()` says
    every target has gone. The session ends while the kernel traces
    the child, and only a plain drop says that something was lost:
    an explicit target's child lost without a word.
  - *A record that comes after the end has begun is too late.* A
    session that does not follow drains until it is quiet
    (`drainQuiet`) and never asks `over()` again: an activation record
    of a child handled there adds it to the live set, and the session
    still ends as `targets_exited` while the child runs.
  - *A refused target word of a followed process* waits for the pid's
    next record (`unsure`, #51, os4). If the process makes none, a PID
    or port session keeps it live until `/proc` says it has gone
    (task ps4): open for a process the kernel no longer traces as a
    target.

  **What can be lost, and what it does today** (upstream v5.14's
  order, as built on 5df913b plus fbf0b7c):

  | record lost | the kernel | the session today |
  | --- | --- | --- |
  | a target's child's fork record | the child's word is `UNANN(bound)` | learns of the child at its activation record (#52), never if it makes none before the end |
  | a followed child's fork record | the same, in `follow_map`, with its link | learns of it at its activation record, which names the creator (#52), but for #52's rare misses |
  | an activation record | never lost while the process is traced: the word stays `UNANN`, the event is a counted drop, and the next event tries again (#51) | nothing to learn: nothing of the process is traced |
  | an exit record | the entries go | `over()` asks `/proc` (ps4) |
  | a refusal record | the word is `NONE`, the kernel counts the refusal | the stranger was never live, unless `unsure` (above) |
  | a pattern's exec record | the exec's `PENDING` word is withdrawn (#51) | nothing: the process is not traced |

  So the only target the kernel can trace without the session knowing
  is a descendant whose fork record was lost, until its activation
  record is handled. A skipped fork hook (not counted on v5.14) gives
  the child no entry at all: it is untraced, not unknown (#51's known
  limit).

  **The end check.** When `over()` first says that a PID or port
  session has nothing left to trace (in `ended()`, before the port's
  grace and before #45's first drain part), the session does not end
  yet. In every PID or port session, following or not:
  1. *The activation pass* (#51), on the loop: every live process with
     an `UNANN` target word activates it, with its activation record,
     or is refused, with its refusal record. A process whose word is
     `TRACED` already put its activation record into the ring before
     its exchange (#51), so before the pass read it.
  2. *A mark* (`bpf.Tracer.MarkDrain`), asked when the pass has
     returned: it comes after every record the pass made and after
     every activation record of a word the pass found `TRACED`.
  3. *When the mark has come,* every target the kernel traces at the
     pass has shown itself: an unknown one joined the live set at its
     activation record (#52), and `over()` is asked again. If it says
     a target runs, the session goes on, as after any record that
     reveals one, and the check is asked for again at the next end.
  4. *The map check,* only if `over()` still says the end: userspace
     reads `target_map`'s and `follow_map`'s words
     (`bpf.Tracer.Words`, the sweep's walk for every state). A
     `TRACED(s)` or `UNANN(b)` word of a pid that has a running
     process, as `/proc` shows (`processAlive`, not exiting), that the
     session does not have (live set, follow graph), with `/proc`'s
     start the tick of `s`, or at or before `b`, is *unknown*. An
     unknown target word sends the check back to step 1, at most
     three rounds in all: the ring may have been full at the pass
     (its activation a counted drop), or the word activated after the
     pass and its record is still queued. After the third round each
     unknown target is named on stderr (the first ten, then one line
     that more follow), counted in the summary, and the session ends:
     the trace has the drop events of its records.
  5. *An unsure process* (a refused target word, waiting for its
     pid's next record) whose pid has no word it passes in
     `target_map` (none, `NONE`, `PENDING`, or `UNANN`/`TRACED` of
     another start) leaves the live set at the map check: the kernel
     no longer traces it as a target, whatever it is followed as.

  The check waits at most `followedDrainMax` (30 s) for its marks; past
  that the session gives up as #45's first part does: a cut-off line
  and drop event, and the end goes on.

  **Only exact sources keep a session open.** A process joins the live
  set only at a record the kernel made for it at its place in the ring
  (a fork record, an activation record), as before. The map check
  never adds one: its evidence is `/proc`'s rounded start and a read
  out of the ring's order, which can take a stranger of the same tick,
  or a stale `TRACED` word left by a skipped exit hook, for a target.
  It only asks for another round, names and counts, and drops an
  unsure process. So a lost record never keeps a session open, and the
  check itself can delay an end by three rounds at most.

  **The report at the end of every session.** `finish` runs the map
  check once more before the tracer closes, after any drain, also of
  a pattern session and after a stop or the duration: what it finds
  unknown is counted in the summary (targets and followed processes
  apart) and, for targets, named as in step 4. A followed process the
  session never knew (#52's rare misses) is stopped by the drain switch
  (#53) and does not keep a session open; it is counted, not named.

  **Unknown processes in the session and the trace.** A target's
  child whose fork record was lost is in the session from its
  activation record on, live and, with following, at hop 0. In the
  correlator its state starts at its first record after that, with the
  activation record's exact start and the name `/proc` shows for that
  start (#51's switch): its events have the right `pid_incarnation`.
  It has no `fork` event, so the graph has no `forked` edge to it: a
  process node without a parent, beside a plain `drop`. That stays as
  it is (the owner's choice, below); the summary counts these
  processes (`targets found without their fork record`), one stderr
  line names the first. The activation record of a target word names
  no creator (only a followed word has a link, #52), so the session
  cannot add the edge either.

  **The output.** Nothing new in the trace: the lost records have their
  `drop` events already, and an unknown target's records, if any, are
  in it under their own identity. stderr and the summary, as #51's
  figures (troubleshooting), gain, each shown only when not zero:
  `targets found without their fork record N`, `targets not known at
  the end N`, `followed processes not known at the end N`. The exit
  code does not change: loss is data, as everywhere in the contract.

  **Order with #53, #54 and the drain's marks.**
  - *#45's first part and #53's switch.* The check runs in `ended()`,
    on the main loop, before `readyToDrain`: its pass and mark come
    before the first part's mark, so the switch has not been set, and
    the pass still activates followed words (a peer taken on that made
    no event). A followed activation record whose link names a target
    makes a target's descendant (#52) and keeps the session going, as
    any. After the switch no pass runs: the drain takes nothing on,
    and a followed word no longer activates.
  - *#54's seeding beside the loop* may run its own activation pass at
    the same time (the tracer attaches iterators under its lock). Both
    passes exchange the same words: whichever wins reserved its record
    before its exchange, so before the other pass read `TRACED`, so
    before the mark. A pass that runs after the mark is a take-on's,
    and in a PID session nothing is taken on at its end.
  - *The marks.* `MarkDrain` keeps one mark on its way; a later call
    moves it. The session's mark counters move from the following's
    drain state to the session, so the check's mark and #45's marks
    share them and never move each other's.
  - *The drain after a stop* (signal, duration) has no check: the user
    ended the session. Its report is `finish`'s.
  - *A port session* replaces #52's pass before its end
    (`passBeforeEnd`, following only) with the check, following or
    not; its grace starts at the check, as it did at the pass.

  **Races, and what decides each.**

  | race | result |
  | --- | --- |
  | the unknown child activates by its own event during the pass | either exchange wins; the record was reserved before it, so before the mark |
  | its activation record is still queued at the pass | it is before the mark: the session handles it first |
  | the ring is full during the pass | the activation is a counted drop, the word stays `UNANN`; the map check finds it, and the next round tries again; after three, named and counted |
  | the child exits between the pass and the mark | its exit record or `over()`'s `/proc` check ends it, as for any target |
  | the child forks during the check | its creator is live after the mark, so `over()` says no end; the new child's record or activation comes later |
  | a stranger has the child's pid (child gone before it activated) | the pass refuses it exactly (#51): no live process, no unknown word |
  | a stale `TRACED` word (skipped exit hook) of a pid without a process, or with one of another start | not unknown: `/proc` shows no such process |
  | a stranger within the stale word's start tick | the map check may call it unknown; it only retries and names, never keeps the session open (known limit) |
  | the word activates after the pass, its record after the mark | unknown at the map check, the next round's mark is after it |
  | a seeding's pass at the same time | the winner's record is before the mark (above) |
  | a refused target word, and the process makes no more records | step 5: no word it passes, so it leaves the live set |
  | the mark does not come within 30 s | cut-off line and drop; the end goes on |
  | the pass fails | named once (`activation pass: …`, as today); the map check still runs, and finds what the pass would have activated |
  | a kernel without exact starts (#51: every word `TRACED(0)` or `UNANN`) | a `TRACED(0)` word cannot be placed: not unknown, not counted (known limit) |

  As in #51 to #53, the orders are shown on x86_64 only.

  **Cost and bounds.**
  - *The pass* is one task iterator over every task of the tracer's
    PID namespace, the first of #54's three (2.3 to 3.6 ms for all
    three on this laptop with about 1540 tasks; one is less). It runs
    once per check round, at most three per end, and a port session
    has an end each time its last target goes.
  - *The mark* costs one wait for the reader to pass the ring's
    position: within `pollTimeoutMs` (50 ms) on an idle ring, longer
    behind a backlog.
  - *The map check* reads every key of `target_map` (at most 16,384)
    and `follow_map` (at most 8,192 when following), two syscalls each:
    tens of milliseconds at worst, as the sweep's walk every 10 s
    already is. It skips `NONE` and `PENDING` words first, so a pattern
    session's burst of pending execs costs one lookup each, and places a
    `TRACED` word whose exact start's tick is its live process of the
    pid without `/proc` (review round 1 of task pq4: it read `/proc` for
    every word first). It reads `/proc` (one stat, and one more for a
    process that fits the word) for every other word: an `UNANN` word, a
    followed process's, one of a pid the session has no live process of.
    An `UNANN` word always gets the look: its bound is after the start of
    any process of the pid that may activate it, also a later one, so a
    stale live entry (its exit record lost) would place a later process's
    word and hide a lost fork's child (review round 2).
  - *Per session end* at most three passes, three marks and four map
    walks (three rounds and `finish`); nothing per record, nothing in
    the kernel. A busy host pays the pass's walk, which grows with its
    tasks, not with its traffic.

  **Constructions compared.**
  - *The map check alone, adding what it finds to the live set:* out
    of the ring's order, and inexact (`/proc`'s tick, stale words):
    a stranger or a stale word would keep a session open. Rejected as
    a source of liveness; kept as the check behind the pass.
  - *The pass and the mark alone:* exact, but a full ring during the
    pass loses the activation and nothing says which target it was,
    so the child is lost with only a plain drop. Kept, with the map
    check after it.
  - *A census iterator:* a new task iterator that puts one record per
    traced process into the ring, which the session reads in order.
    Exact too, but a new record type, program and decoder, one record
    per traced process at every check, and its records are lost to a
    full ring as the pass's are. The activation records the pass
    already makes say the same for every process the session can miss.
    Rejected.
  - *A kernel count of live target entries,* the session ending only
    at 0: a stale entry (a skipped exit hook) never goes, so the count
    keeps a session open for good. Rejected.
  - *Re-checking `over()` in `drainQuiet`* and going back to tracing:
    the check before the drain makes that unneeded for an unknown
    target, and the drain's structure stays. Not done.
  - *Chosen:* pass, mark, then the map check, at most three rounds,
    before any drain; the map check also at `finish`, to report.

  **Tests** (as planned, built in task pq4). Red first.
  - *Userspace (fake tracer):* a PID session without following whose
    target exits after a child whose fork record is lost: the check's
    pass reveals the child, the session goes on until it exits (red:
    it ends at the first tick, with no pass); the same with following
    (the check's mark before #45's first mark and the switch); the
    end waits for the mark; a full ring at the pass (an unknown
    `UNANN` word after the mark): a second round finds it, three
    rounds without it end with one named and counted; no keep-open:
    a stale `TRACED` word and a stranger's `UNANN` word end the
    session at once, unnamed; an unsure process with no word leaves
    the live set (red: it stays until `/proc` says it has gone); the
    mark that never comes is a cut-off; a port session without
    following runs the check too; the summary's three figures.
  - *Kernel (root, real full ring):* the reader held (`Config.Buffer`
    1, as `TestActivationFullRing`) and a flooding target fill the
    ring; a target forks a child that makes no traced call; the
    child's fork record is lost and counted, `Words` shows its `UNANN`
    target word; the pass then puts its activation record, with its
    exact start, before a mark asked after it.
  - *End to end (root):* a PID session with a test-only forced loss,
    `IORMESH_TEST_LOSE_FORKS` (the reader drops every decoded fork
    record of a new process and counts it as lost; refused under sudo
    and announced loudly, as `IORMESH_TEST_CLOCK_SKEW`): its target
    forks a quiet child and exits; the session keeps tracing until the
    child is killed, then ends as `targets_exited`, with the drop in
    the trace and the summary's figure (red: it ends while the child
    runs); and a child that exits at once ends the session within the
    check's bound (never kept open).

  **What changes elsewhere.** #52: the pass before a port session's
  end becomes this check, for every port session. #51: the summary's
  figures (troubleshooting) gain three. #45's first part comes after
  the check. The trace, its schema and the exit code do not change.

  **As built** (task pq4; `internal/cli/endcheck.go`):
  - A session whose only targets left are unsure processes (step 5)
    runs the check too: otherwise they would keep `over()` from ever
    saying the end, and the check from ever running. A check that let
    such a process stay (it passes a word) is not run again until
    something changes.
  - A target that joins the session (its activation or fork record) or
    a port's new owner begins the check afresh: one that joined and
    exited between two looks may have left lost children of its own
    (`TestEndCheckAgainAfterNewTarget`; without it no test failed). A
    followed process does not: a followed server that forks without
    pause began the check again at every child, and
    `TestFollowLocalDrainSwitch`'s session never ended
    (`TestEndCheckIgnoresFollowedForks`), when any new live process
    began it.
  - A round's mark is the first one asked after its pass, by the check
    or anyone else: a mark asked earlier and still on its way does not
    count, and the check asks one as soon as none is on its way. Had the
    round asked its own and begun again with a new pass whenever one was
    on its way, a session that follows would never get its turn: its
    `checkPast` asks a mark every tick while a busy followed server's
    children end (`TestEndCheckSharesMark`; `TestFollowLocalDrainSwitch`
    timed out). The 30 s bound holds also while no mark could be asked.
  - In a session that follows, the check's look can let the mark of an
    ended past process (#45) be asked before the first drain part's
    own, which then comes one mark later.
  - Nothing in the kernel changed: the BPF object is the one of the
    commit before (no static cost). The forced loss of the end-to-end
    test is in the reader (`bpf.Config.TestLoseForks`), counted as
    `Losses.Forced` within the lost records.

  **The orchestrator's answers** (the compatible choice each time):
  - *No mark in the trace for a process whose fork record was lost:*
    the trace has the plain `drop` and a process node without a
    parent. Rejected: an optional field (say `args.parent_lost` on the
    process's first event), which would need a reader of this version,
    as #52's `args.pattern` on an exec does.
  - *An unknown target after three rounds is named, counted, and the
    session ends.* Rejected: keeping a PID or port session open while
    `/proc` shows that process, on inexact evidence (above).
  - *The exit code is unchanged,* 0 for `targets_exited` with loss.
    Rejected: a non-zero code when a target was not traced to its end.

- **#64 A session names the programs the kernel skipped** — task hs4,
  2026-12-06. Decided before the code.

  **What it settles.** The kernel skips a classic tracepoint program
  while another BPF program (or a task preempted inside a `bpf()` map
  syscall) holds its recursion guard on that CPU, and counts it only as
  the program's `recursion_misses` (Linux 5.12+; classic tracepoints from
  about 6.7, in el9's backport too). Until now a session summed the
  counters of all attached programs: "skipped runs N", and one unnamed
  `skipped_runs` drop. A skipped run of `handle_inet_sock_set_state`
  loses a connection's FIN_WAIT2 or CLOSE record without a lost-record
  count, and nothing said so.
  - *Counted per program, over the session's own lifetime.* The
    programs are loaded for the session and die with it, so each
    program's `recursion_misses` is the session's count; no baseline is
    taken. A program attached to several events is read once
    (`Tracer.noteProg`). `bpf.Losses.Skipped` holds the programs with at
    least one skip, sorted, each with its cumulative count; their sum is
    `Losses.Missed`.
  - *In the trace:* the poll writes one `skipped_runs` drop per program
    whose count grew, with the new optional `args.program` naming it
    (host level, pid 0, as before). Any growth of `Missed` the named
    programs do not explain stays an unnamed drop, so the drops still
    sum to `Missed`. `args.program` is valid on a `skipped_runs` drop
    only, and not empty.
  - *Within the schema's rules:* the field is appended and optional
    (`docs/schema.md`). An older strict reader rejects the unknown key,
    as it does any appended field, so a trace of a session that saw a
    skip needs a reader of this version; a trace without skips has none
    and reads as before. Rejected: putting the name in an existing field
    (`args.path`), which would pass old readers by meaning something else
    in a column of file paths, and a new drop reason, which an old reader
    rejects the same way and which would split the one reason `iormeshctl`
    and the clock proof (`federate.dropTaints`) already know.
  - *What can be missing* is derived from the program's name, not
    stored: `schema.SkipEffect`. For `handle_inet_sock_set_state`: state
    records of connections it traced, closes (`CLOSE`) and `FIN_WAIT2`
    among them. For the dispatchers: the enter or exit record of any
    syscall. The wording is "may": the skip comes before the target
    filter, so the count still bounds the loss from above (task vd4, in
    output-contract.md) and stays out of the lost records.
  - *Where it is said:* the session's one-line summary appends
    `; skipped program <name>: N runs, <effect>` per program (the
    `skipped runs N` figure is unchanged); `iormeshctl show` and
    `show health` list a `skipped` line per program with its runs summed
    over sessions, and the model's `health.skipped_programs`
    (absent when no drop names one).
  - *Cost:* the poll reads the same descriptors as before; naming adds
    about 0.5 microseconds and 4 small allocations per poll, against 10
    microseconds a poll in all (`docs/testing/focused-checks.md`,
    "Skipped programs"). A
    trace has up to one drop per skipped program per 200 ms poll instead
    of one; the dispatchers and the exec and exit programs skip together
    on a busy host, so a few more drop events.

- **#67 Sessions share the kernel's recursion guard, and it stays** —
  task qt4, 2026-12-06. Decided with the measurement; nothing in the
  code changes.

  **What it settles.** Several sessions at once (a supported setup,
  #55) do not each get a guard of their own: the guard that skips
  their classic tracepoint programs is one counter per CPU for the
  whole host. Read on Linux v5.14's sources (el9's base) and Linux
  7.3:
  - `trace_call_bpf` (`kernel/trace/bpf_trace.c`), which runs the
    programs of a classic tracepoint, does `__this_cpu_inc_return(
    bpf_prog_active) != 1` and, when another BPF program already holds
    the counter on that CPU, returns without running any program of the
    event ("same or different"). `bpf_disable_instrumentation()`, taken
    by `bpf()` map syscalls (`kernel/bpf/syscall.c`), raises the same
    counter. Of iormesh's programs the dispatchers
    (`raw_syscalls/sys_enter` and `sys_exit`) and
    `handle_inet_sock_set_state` take this path; the `raw_tp` ones do
    not ("raw tracepoints run despite `bpf_prog_active`").
  - So a run of one session's program is skipped when any other BPF
    program of the host, another session's, a kprobe of another tool or
    the session's own, runs on that CPU, or when its task is inside a
    `bpf()` map syscall: its own poll, another session's, `bpftool`.
    On v5.14 `migrate_disable()` is `preempt_disable()` on a kernel
    without PREEMPT_RT, so that holder cannot be preempted and the
    guard is held for the length of the call or of the program; on 7.3
    it can be, and a task preempted inside the syscall holds the guard
    for a time slice (the mechanism `TestSkippedProgramNamed` forces,
    #64).
  - The per-program guard (`prog->active`, `recursion_misses` of
    trampoline programs, `kernel/bpf/trampoline.c`) is a different
    counter, one per loaded program: it is not shared between sessions,
    whose programs are separate loads.
  - Counting differs. Upstream v5.14 counts a skip of `trace_call_bpf`
    nowhere (the `misses` of `trampoline.c` serve trampolines only); 7.3
    calls `bpf_prog_inc_misses_counters` on every program of the event.
    Two sessions on the same tracepoint share its program array, so one
    skip is counted by both: two sessions report the same figure, as
    seen. #64 records the counting as backported in el9's kernel; on a
    kernel that does not count it, `skipped runs` stays 0 beside
    real skips.

  **Measured** (the laptop, Linux 7.3, 8 CPUs, bounded 8 s runs, four
  workers writing a file and opening and closing loopback TCP
  connections, no other load; task qt4's figures in
  [trace-scope.md](../../trace-scope.md#several-sessions-and-the-recursion-guard)):
  skips come in bursts, not at a rate, and a lone session has them.
  One session: 4 of 6 runs skipped (56 to 129 runs of
  `handle_inet_sock_set_state`), 2 skipped nothing. Two sessions on the
  same workers: 4 of 6 runs (6 to 196, the same figure in both). One
  session beside a second that traces an idle process: alone, 2 of 8
  runs skipped (69, 72); with it, 4 of 8 (6, 16, 24, 32), the idle
  session reporting the same figure as the busy one because it shares
  the tracepoint. So the second session did not raise the odds
  measurably; what it adds is the same count in its own summary. Only
  the TCP state program skipped in the last series; the dispatchers
  never did.

  **Rejected: a way to give each session its own guard.**
  - *Attach the programs as `raw_tp` or tracing programs (`fentry`,
    `tp_btf`).* They skip no run for another program's sake, but also do
    not stop a run from nesting inside another, on the same CPU, of the
    same program. The programs keep per-CPU state that they update
    without atomics (`syscall_aggregate_map`, the per-CPU drop and stat
    maps, `syscall_enter_state`'s scratch) and that the guard keeps
    from interleaving; an interrupt's nested run could corrupt it, and
    per-program guards exist only from later kernels (el9's 5.14 has
    none on raw tracepoints at all). A redesign with a recursion count
    of its own in every program, tested on 5.14, is not a safe change
    for losses that are already counted, and the loss it would remove is
    one the target records tolerate: a skipped inet_sock_set_state run
    is a missing state record, named by #64.
  - *Keep a session off another's CPUs, or serialise their polls.*
    The guard is held by every BPF program of the host, not only by
    iormesh's, so this cannot remove the cause, only some of it.
  - *Retry in the reader.* A skipped run leaves no record to retry.

  **What is done.** The summary and the docs say it: `skipped runs`
  from two sessions is one event counted twice, not two losses; the
  two-project tests keep their retry on a loss (`untilNoLoss`).

