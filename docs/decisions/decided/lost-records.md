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
  while its recursion guard is raised on that CPU (who raises it is in
  #67: a kprobe or another classic tracepoint program, a perf overflow
  program, or a task inside a `bpf()` map element call, preempted or
  interrupted there; not every BPF program), and counts it only as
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
  task qt4, 2026-12-06; its kernel reasons were corrected from the
  sources the same day (task mu4, qt4's review). Decided with the
  measurement; nothing in the code changes.

  **What was read.** Three trees, named below wherever they differ:
  - *upstream v5.14* and *upstream v7.3*, git.kernel.org's tags. The
    laptop runs Fedora's 7.3.4; Fedora's patches were not read.
  - *el9's base*: CentOS Stream 9's tag `kernel-5.14.0-741.el9`
    (its `Makefile.rhelver` says RHEL 9.9). Rocky 9.9 runs
    5.14.0-741.22.1.el9_9; of that kernel only the x86_64 `config` was
    read (from the kernel-core RPM that
    [testing/el9.md](../../testing/el9.md) names, same sha256), not
    the 22.1 patches. el9's BPF code is not upstream v5.14's, so no
    sentence about el9 here rests on upstream v5.14.

  **What it settles.** Several sessions at once (a supported setup,
  #55) do not each get a guard of their own: `bpf_prog_active` is one
  counter per CPU for the whole host (`DEFINE_PER_CPU`,
  `kernel/bpf/syscall.c`) in all three trees.
  - *Who is skipped.* `trace_call_bpf` (`kernel/trace/bpf_trace.c`)
    does `__this_cpu_inc_return(bpf_prog_active) != 1` and, when the
    counter was already raised on that CPU, returns without running
    any program of the event ("same or different"). In all three trees
    it runs the programs of classic tracepoints
    (`perf_trace_run_bpf_submit`, `kernel/events/core.c`) and of perf
    kprobes (`trace_kprobe.c`); in upstream v5.14 and el9's base also
    those of the per-syscall tracepoints (`perf_call_bpf_enter` and
    `_exit`, `trace_syscalls.c`), in upstream v5.14 also those of
    uprobes (`__uprobe_perf_func`). iormesh's classic tracepoint
    programs are the two dispatchers (`handle_raw_sys_enter`,
    `handle_raw_sys_exit`, with the handlers they tail-call),
    `handle_inet_sock_set_state`, `handle_sched_process_exec`,
    `handle_sched_process_exit` and host mode's `handle_task_newtask`.
  - *Who holds the counter.* Only these: a run of `trace_call_bpf`
    itself, so a classic tracepoint or perf kprobe program of any
    tool, another session's or the session's own; a program on a perf
    event's overflow (`bpf_overflow_handler`, `kernel/events/core.c`);
    in el9's base and 7.3 a kprobe-multi program
    (`kprobe_multi_link_prog_run`); and a task between
    `bpf_disable_instrumentation()` and `bpf_enable_instrumentation()`
    (`include/linux/bpf.h`), which is what the element calls of the
    `bpf()` syscall are: update, lookup, delete, lookup-and-delete and
    their batch forms (`bpf_map_update_value`, `bpf_map_copy_value`,
    `map_delete_elem`, `generic_map_delete_batch` and
    `map_lookup_and_delete_elem` in `kernel/bpf/syscall.c`,
    `__htab_map_lookup_and_delete_batch` in `hashtab.c`; 7.3 also in
    `rhtab_delete_elem` and `rhtab_map_update_elem` there), from a
    session's own poll, another session's or `bpftool`. A search of
    every `.c` and `.h` file of the v5.14 and v7.3 tarballs (without
    `tools/`, `samples/` and `Documentation/`) finds no other user.
    So there raw tracepoint (`raw_tp`, `tp_btf`), trampoline
    (`fentry`), XDP and tc programs never raise the counter and are
    never skipped by it ("raw tracepoints run despite
    `bpf_prog_active`", bpf_trace.c). Of el9's base only the files
    named in this decision were read: its `__bpf_trace_run` and its
    `trampoline.c` do not touch the counter either, its XDP and tc
    paths were not read. iormesh's own `raw_tracepoint` programs
    (`handle_signal_generate`, `handle_task_rename`, namespace mode's
    `handle_task_newtask_ns`) neither hold it nor are stopped by it.
  - *How long it is held.* `trace_call_bpf` asserts `cant_sleep()` in
    all three trees and holds the counter for the length of the
    event's programs. A map call is different:
    `bpf_disable_instrumentation()` is `migrate_disable()` and the
    increment, and `migrate_disable()` (`kernel/sched/core.c`; 7.3:
    `__migrate_disable`, `include/linux/sched.h`) disables preemption
    only around its own bookkeeping and returns with preemption as it
    was, in all three trees. (The comment above
    `bpf_disable_instrumentation` in upstream v5.14's `bpf.h`, that
    `migrate_disable()` "maps to `preempt_disable()`" without
    PREEMPT_RT, is stale: v5.14's `preempt.h` declares `extern void
    migrate_disable(void)` for every `CONFIG_SMP` kernel.) So no tree's
    code keeps a task from being preempted while it holds the counter;
    whether it is preempted is the kernel's preemption model:
    - The laptop's kernel is built with `CONFIG_PREEMPT_LAZY`
      (`CONFIG_PREEMPTION`), and a holder is preempted there: that is
      how `TestSkippedProgramNamed` forced a skip (#64) until task
      5v4.
    - Rocky 9.9's config has `CONFIG_PREEMPT_DYNAMIC=y` and
      `CONFIG_PREEMPT_VOLUNTARY=y`. With these el9's base starts in
      the mode "voluntary" (`preempt_dynamic_init`,
      `kernel/sched/core.c`), in which `__sched_dynamic_update`
      disables the static calls `preempt_schedule` and
      `irqentry_exit_cond_resched` (taken by their names to be what
      preempts kernel code; their bodies were not read), unless
      `preempt=` on the command line chose another mode. Not checked:
      whether a rescheduling point lies inside the guarded part of a
      map call. On el9 `TestSkippedProgramNamed`, while it waited for
      a preemption, got a skip in 8 runs of 11, after 3.5 to 28.7 s
      (task 4v4), and in 2 of 10 in another boot (task 5v4); which
      way was not read.
    - In every model the counter is per CPU, not per task: a
      tracepoint that fires from an interrupt on that CPU while the
      interrupted program or map call holds it is skipped. A
      connection's last TCP transitions fire in softirq, as
      `internal/c/sock.c` records, so this is the likely way
      `handle_inet_sock_set_state` loses runs; which holder it met
      was not measured. The test is built to force its skip this way since
      task 5v4: its loopback's receive side is steered to the CPU of
      a thread that holds the counter in a batch call
      ([testing/focused-checks.md](../../testing/focused-checks.md),
      "Skipped programs").
  - *The per-program guard* (`prog->active`, counted as the program's
    `recursion_misses`) is a different counter, one per loaded program
    and CPU: sessions do not share it, their programs are separate
    loads. Who has it differs. In upstream v5.14 only trampoline
    programs (`__bpf_prog_enter`, `kernel/bpf/trampoline.c`: a run of
    a program inside a run of the same program on that CPU is skipped
    and counted), and `__bpf_trace_run` (`raw_tp`, `tp_btf`) has no
    guard at all. In el9's base and in 7.3 `__bpf_trace_run` has it
    too.
  - *Counting.* Upstream v5.14 counts a skip of `trace_call_bpf`
    nowhere. el9's base and 7.3 call
    `bpf_prog_inc_misses_counters(call->prog_array)`, every program of
    the event; the programs attached to one tracepoint are in that
    event's one array (`perf_event_attach_bpf_prog`), so one skip is
    counted by both sessions and they report the same figure, as seen.
    Task vq4 found `trace_call_bpf` calling
    `bpf_prog_inc_misses_counter` in the running Rocky 9.9 kernel
    ([testing/el9.md](../../testing/el9.md)). On a kernel that does
    not count it, `skipped runs` stays 0 beside real skips.

  **Measured** (the laptop, Linux 7.3, 8 CPUs, bounded 8 s runs, four
  workers writing a file and opening and closing loopback TCP
  connections, no other load; skipped runs of
  `handle_inet_sock_set_state` per run). One session: 74, 56, 94, 129,
  0, 0. Two sessions on the same workers: 0, 0, 34, 6, 118, 196, the
  same figure in both. One session alone: 69 and 72 in 2 of 8 runs;
  beside a second session that traces an idle process: 6, 16, 24 and
  32 in 4 of 8, the idle session reporting the same figure because it
  shares the tracepoint. Two things follow: a lone session skips too,
  in bursts and not at a rate, and both sessions report one skip. The
  sample is too small to show whether a second session changes how
  often: a lone session skipped in 6 of 14 runs, one beside a second
  in 8 of 14, which neither shows a difference nor excludes a
  doubling. Only the TCP state program skipped; the dispatchers never
  did.

  **Ways to take a session out of the shared guard.**
  - *The dispatchers as `raw_tp` or `tp_btf` programs, or the
    handlers back on the per-syscall tracepoints.* Rejected, on task
    8e4's measurement (`internal/c/dispatch.c`): on Linux 7.2 those
    run behind the per-program guard with only migration disabled, a
    preempted run kept it raised, and each kind skipped about 83,000
    runs under a load where the classic dispatchers skipped none.
    7.3's `__bpf_trace_run` still takes `rcu_read_lock_dont_migrate()`
    and the per-program counter. It would trade a rare loss for a
    large one. A trampoline program (`fentry`) takes the same kind of
    guard in 7.3 (`__bpf_prog_enter_recur`) and was not measured.
  - *The other classic programs (`handle_inet_sock_set_state`, the
    exec, exit and host-mode newtask programs) as raw tracepoint
    programs.* **Open, task nu4**: not shown safe, not shown unsafe.
    The host-wide counter would no longer skip them, namespace mode
    already runs `handle_task_newtask_ns` this way, and el9's base and
    7.3 count such a program's skipped runs. What is not known:
    - what a run would interleave with. Today no classic program runs
      inside another on a CPU; a raw one would run inside the
      session's syscall handlers, as the three raw programs already
      do. Shared with them are the socket maps and the per-CPU
      counters that are updated by load, add and store
      (`ringbuf_drop_map`, `follow_refused_map`,
      `activation_stat_map`), and `ns_ids_cache` says it relies on
      classic programs never nesting (`internal/c/pidns.c`). The
      handlers' sequences were not reviewed for this;
    - a run nested inside a run of the same program: on upstream v5.14
      nothing stops it, on el9's base and 7.3 it is skipped and
      counted;
    - on 7.3 a preempted run would hold its per-program guard, the
      loss 8e4 measured for syscalls; whether that loses more
      transitions than the host-wide guard does was not measured;
    - nothing was measured on el9.
  - *Keep a session off another's CPUs, or serialise their polls.*
    Rejected: the holders are also any tool's kprobe and classic
    tracepoint programs, any process's map calls, and the session's
    own programs (a softirq transition inside its own dispatcher's run
    is skipped whatever other sessions do), so this removes some of
    the cause at most.
  - *Retry in the reader.* Rejected: a skipped run leaves no record to
    retry.

  **What is done.** The summary and the docs say it: `skipped runs`
  from two sessions is one event counted twice, not two losses; the
  two-project tests keep their retry on a loss (`untilNoLoss`).

