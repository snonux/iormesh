# Decided — one switch stops the followed processes

Part of [Following local peers](../following.md), in
[Decisions](../../../decisions.md). It replaces the second part of
[#45](local-peers.md)'s final drain and settles
[#48](process-class.md)'s last open point.

- **#53 One kernel switch stops the followed processes at a session's
  end** — task nq4, 2026-12-03. Designed by reading, with the
  orchestrator's answers to its open questions; decided before the
  code.

  **What it settles.** At the end of a session that follows (#45, "The
  final drain", part 2), the session removed each followed process it
  knew from the maps (`RemoveTarget`), then asked for a mark. That left
  four holes. A child a followed process forked before its creator's
  removal stayed traced until the session handled its fork record, and
  so did that child's own children: their records came after the mark.
  A program that had found an entry before its removal could still
  reserve its record after the mark was asked for, so "behind their
  records" was not proven. A removal by pid takes whatever entry the
  pid has now: if the followed process had exited and a target's child
  had its pid, that target lost its entry, untraced without a report.
  And a removal of a creator's entry while its fork hook ran was #48's
  last open point. Since #53 one switch in the kernel stops every
  followed process at once, their children included, and the session
  removes no entry at all.

  - **The switch.** One more slot of `clock_map`,
    `IORMESH_CLOCK_DRAIN`: 0 while the session follows, then the time
    the session stopped following, a bound (#51) that
    `IORMESH_OP_DRAIN` writes once by compare-and-exchange from 0. It
    is never cleared: a session that stops following does not start
    again. A session that does not follow never sets it.
  - **What it changes in the kernel.** Wherever the kernel finds a
    process's `follow_map` word, it first looks at the switch, and if
    it is set treats that word as absent, as a session that does not
    follow would (`IORMESH_FOLLOWED` off): `iormesh_gate`,
    `iormesh_entry_class`, `iormesh_entry_live`, the followed branch
    of the activation (`iormesh_act_once`), the fork hook's class
    (`iormesh_creator_class`) and its inheritance (`iormesh_inherit`).
    So a followed process makes no record and activates no followed
    word, nor is one refused; its children get no entry and no class.
    One read is not of a `follow_map` word: the inheritance's path for
    a creator of unknown class reads the switch too, and once it is set
    returns unknown, as a session that does not follow does, without
    raising a followed child to a target or giving `none` to an older
    creator. `target_map` is read first, and as before, everywhere: a target, a
    target's child, and a followed process that has a target word (a
    promotion, #52) are traced as before. The cleanup of followed
    entries stays as it is: an exit removes them, a target child's
    insert removes its followed entry, a re-arm re-arms both.
  - **The barrier.** Setting the switch is not enough: a program that
    read it a moment before can still reserve its record after
    userspace has read the ring's position for the mark. Every program
    here (none sleepable) runs inside an RCU read-side section, its
    whole run with it. *What was read* (review round 1): v5.14
    `bpf_trace.c`'s `__bpf_trace_run` (raw tracepoints, under
    `rcu_read_lock`) and `trace_call_bpf` (classic tracepoints, under
    `BPF_PROG_RUN_ARRAY_CHECK`). Not read: `include/linux/bpf.h`, where
    that macro takes the lock, the test-run path (`net/bpf/test_run.c`)
    and the iterators' (`bpf_iter_run_prog`); for those the claim rests
    on upstream's general rule for non-sleepable programs. So after the
    switch userspace waits for a grace period: it updates the one
    element of a small `BPF_MAP_TYPE_ARRAY_OF_MAPS`, `drain_sync_map`,
    whose update waits with `synchronize_rcu()` for every program that
    may run with the old values (`maybe_wait_bpf_programs`, upstream
    since 4.20). When that returns, every run that saw the switch open
    has ended, and its record, if it made one, has its place in the
    ring; every later run sees the switch set. Only then is the mark
    asked for (`bpf.Tracer.MarkDrain`).
    *Checked before the code* in upstream v5.14's
    `kernel/bpf/syscall.c`: `bpf_map_update_value` updates an
    `ARRAY_OF_MAPS` (an fd array) and then calls
    `maybe_wait_bpf_programs`, which runs `synchronize_rcu()` for the
    two map-in-map types, also when the update failed. el9's source was
    not read; its root runs (`TestDrainSwitch*`) pass on el9 in
    task vq4.
  - **The mark.** So no record a followed process makes itself, of
    any kind, comes after that mark: syscalls, fork, exec, exit,
    signal and rename records, activations and seeded sockets. The
    records before it are all those it made before the switch, except
    those the kernel dropped or skipped (counted where it can). Its
    sockets' state changes are not its own records: they come from
    `sock_owner_map` and go on, as #45's part 3 says, and part 3
    still counts only the targets' sockets.
  - **The session's end.** Part 2 of #45's drain is now: set the
    switch and wait for the barrier (`bpf.Tracer.StopFollowed`), then
    ask for the mark and wait for it, at most 30 s as before. The
    session removes no entry and calls nothing per process, also not
    for fork records it handles later. If the switch or the barrier
    fails, the followed processes may still be traced; the drain goes
    on to its mark and its third part, and the cut-off's drop event
    and stderr line say that records of followed processes may be
    missing. Parts 1 and 3, and a session that does not follow, are
    unchanged.
  - **Every drain sets it** (*the orchestrator's answer*). The drain
    after a signal or the duration, the one a pattern session always
    has, sets the switch too, once, as it begins; it asks for no mark
    and still ends on quiet, now reachable while followed processes
    are busy. From the start of any drain no pattern verdict takes a
    process on: an exec record judged then is neither adopted nor
    dismissed, and its pending word stays until the tracer closes.
    Before #53 the drain after a stop still adopted a matching exec.
    No peer is followed from the switch on, as #45 had it from part
    2. *Corrected while building:* in part 1 a fork record of a
    target's child can still lead to a peer, as before; a pattern
    session has no part 1. A followed process's exec after the
    switch is an untraced process's for the exec watch, and so falls
    under that rule.
  - **The kernel refuses a followed adoption after the switch**
    (*the orchestrator's answer*): `IORMESH_OP_ADOPT` for the followed
    class answers `IORMESH_ADOPT_STOPPED` and writes nothing, one check
    of the switch. A word written then would never activate.
  - **Forks during the drain.** Reads of one word by one CPU never go
    back in time, and the switch only goes from 0 to set, so within
    one run of the fork hook, every read after the first that sees it
    set sees it set. A followed creator's fork:

    | the hook's reads of the switch | the child | its record |
    | --- | --- | --- |
    | all open | followed, `UNANN(bound)` | followed, before the mark |
    | open at the gate, set at the class | no entry | none: discarded, as for an untraced creator |
    | open until the class, set at the inheritance | no entry, a bound taken for nothing | none |
    | open until the insert, set at the scope | followed, `UNANN(bound)`, never activates | none |
    | all set | no entry | none, unless the child's pid has a live target word of its own (below) |

    The child runs only after the hook returns, so a child whose word
    activated before the switch made its records before the barrier
    ended; one whose word did not activate never will. A creator whose
    move to `target_map` (#52) was written before the drain began
    keeps the target class: the fork hook asks for its target word
    before the switch can matter. No move is written once a drain has
    begun (below). If the child's pid
    has a live target word (an earlier process's, left by a skipped
    exit, re-armed by the hook), the record is the child's, of class
    unknown as for any untraced creator, and the child refuses that
    word at its first event (#51). The session, past part 1, does not
    wait for it.
  - **Promotions in flight (#52).** A process whose move the session
    wrote before its drain began has an `UNANN` target word, which the
    gate reads before the switch: it activates as a target at its next
    event, and its records and its children's come after the mark as a
    target's. Part 1 has waited until every target in the session has
    ended, the moved ones too, so at the switch only #52's rare misses
    (a descendant the session never learned of) are still followed in
    the kernel. The switch stops them; the old removal left them
    traced. The activation pass may now activate a moved word of a
    process whose followed word is traced, as the switch hides that
    word (#52's note on the pass).
  - **No promotion once a drain has begun** (*review round 1*). A
    matching exec of a followed process no longer makes it a target
    (`execTraced`), and no record moves a process to `target_map`
    (`promoteDue`, the one step every record's move goes through: an
    activation record, a fork record, `setTarget`). A port's new
    owner moves through `addRunning` instead (`moveHolder`), but only
    from the main loop's end check (`finished`), which no drain
    calls. A descendant of a target that the session learns of late
    in a drain is still a target in the session (hop 0, #52), but no
    move is written: it stays followed in the kernel, and the switch
    stops it. Before, a move written during
    the drain after a stop, after the switch, let the followed process
    activate as a target, while its children forked between the switch
    and the word got no entry, no record and no count. In the final
    drain's first part the followed processes are still traced; a
    target in the session that the kernel follows keeps the drain
    waiting until it ends, as before, and the switch comes after.
    Found by both reviewers; `TestStopDrainPromotesNothing`.
  - **`UNANN` words after the switch.** A target word activates or is
    refused as before. A followed word neither activates nor is
    refused: no activation or refusal record comes, and a claim the
    session made for it is never settled (the end resets it, #51). A
    peer taken on just before the switch keeps its attach event,
    without records. The sweep may withdraw such words; that changes
    nothing.
  - **The entries and the budget afterwards.** Nothing removes
    followed entries at the drain: each goes with its process's
    group-dead exit, or with the tracer. No new one is written: the
    fork hook writes none, and the session takes nobody on (#45: at
    the drain nothing new is followed). So the budget no longer
    matters. A hint bit stays until its pid's group-dead exit, as
    after a removal before.
  - **#48's open point.** "If the session removes the creator's entry
    and adds the child as followed, both while its fork hook runs":
    the session no longer removes any entry. `RemoveTarget` leaves the
    session's tracer interface; the root tests keep it to set up
    their own processes. What is left is the switch flipping during a
    fork hook, the table above: a record that says unknown while the
    child's entry is followed cannot happen, as the record is then
    never submitted.
  - **Races, and what decides each.**

    | race | result |
    | --- | --- |
    | a program read the switch open and reserves after the switch | it ends before the barrier returns: its record is before the mark |
    | a followed process forks while the switch flips | the table above: no record after the mark; the child is traced only if it activated before the switch |
    | a followed child's fork record is still queued at the switch | it is before the mark; the child never activates; no call to remove it |
    | a followed process exits and a target's child takes its pid | no removal by pid, so the target keeps its entry |
    | a promotion's word was written before the drain began | target_map is read first: it activates as a target |
    | a record during a drain would promote a followed process | no move, and a matching exec makes no target in the session: it stays followed, and the switch stops it |
    | the session takes a peer on during the drain | it does not (`takePeers` returns at the drain); the kernel refuses a followed adoption after the switch |
    | a matching exec is judged during the drain | no verdict: nothing is taken on |
    | a signal or rename of a followed process after the switch | the gate answers 0: no record, no drop counted (`iormesh_entry_live` hides the word too) |
    | an iterator (seeding, activation pass) visits a followed process | no class, no seed record, no activation |
    | the barrier's update fails | cut off: drop event and stderr line |

    As in #48, #51 and #52, the orders are shown on x86_64 only.
  - **Cost (#25).** A target's record and an untraced process pay
    nothing: the switch is read only after a `follow_map` word was
    found. A followed process pays one inlined array lookup and one
    load per gate. At the drain: one test run, one map update and one
    grace period, instead of one syscall per followed process. The
    sync map needs one inner array of one element.
    *Static slots, not time* (`llvm-objdump -t`, bytes / 8 of the
    function symbols; x86_64, the same clang and flags for both): the
    object of 8392703's C sources holds 356,082 slots, the one built
    for this decision 365,287, +9,205 or 2.6 %. The syscall handlers
    grow by 8 to 15 slots each (the inlined gate's look at the switch),
    the fork hooks by 104 and 99 (the switch in the class, the
    inheritance and the scope, and the test's window, which the loader
    prunes), `iormesh_user_op` by 225 (the switch and the refused
    adoption), the signal, exec, exit and rename hooks by 45, 30, 29
    and 28, `iormesh_activate` by 16. Task uq4 timed it with the
    rest: about 23 ns more in the kernel per followed event
    ([s3-overhead/following.md](../../../spikes/s3-overhead/following.md)).
  - **Constructions compared.**
    - *Removing followed processes one by one* (until #53): the four
      holes above. Replaced.
    - *The switch without a barrier*: a program that read it open can
      reserve its record after the mark, if it is interrupted or its
      vCPU is preempted between the two. Nothing bounds that time, so
      the mark would prove nothing. Rejected.
    - *The switch read again after each record's reserve* (#48's fork
      order, trial fq4): the ring's lock orders it without a barrier,
      but every reserve site, the generated syscall handlers among
      them, would need a second read and a discard, and one missed
      site would break it silently. Rejected.
    - *Swapping `follow_map` out of a map-in-map*: the swap would be
      its own barrier, but every followed lookup would become two, and
      a creator whose element vanished would read as unknown, which
      raises its children to targets (#48). Rejected.
    - *Sockets under the switch too*: a state change would need a
      lookup of its owner's class, which an exited owner no longer
      has. #45's part 3 already sets them apart by pid. Not done.
    - *A runtime check of the claim* (counting followed records after
      the mark): the root tests check it; the session does not.
    - *Chosen:* the switch in `clock_map`, the barrier, then the mark.
  - **The orchestrator's answers.** Every drain sets the switch, and
    pattern verdicts after a drain begins take nothing on; the kernel
    refuses a followed adoption after the switch; `RemoveTarget`
    leaves the session's tracer interface, and the tests' checks that
    nothing is removed stay as guards; arm64 stays open, as for #51.
  - **Tests** (built in task nq4; listed in
    [testing/sockets/process-classes.md](../../../testing/sockets/process-classes.md#the-drain-switch-task-nq4-2026-12-03)):
    root, a followed process that forks without pause and the target:
    after the mark only the target's records, the followed process
    runs on and keeps its entry; the same with the fork hook's window
    between its look at the switch and its reserve widened
    (`Config.TestWiden`); a promotion in flight activates after the
    switch; a followed word taken on before the switch never
    activates, and a followed adoption after the switch is refused;
    the fork harness's switch set before each of the hook's map calls;
    userspace: one switch before the mark, no removal, the failure as
    a cut-off, the switch and no verdict in the drain after a stop;
    end to end, a session whose target exits with open connections
    while a followed process forks without pause ends as
    `targets_exited`, without a cut-off. *Not caught:* removing the
    barrier passed the widened root test 5 of 5 times, as expected;
    the barrier rests on the kernel's source and the reasoning above.
