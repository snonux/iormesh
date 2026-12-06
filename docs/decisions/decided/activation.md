# Decided — taking on a running process exactly

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).
It settles what [#46](process-order.md) left open, uses
[#47](process-order.md)'s stamps and closes the open points of
[#48](following/process-class.md).

- **#51 The kernel activates a process it is given, behind a record**
  — task kq4, 2026-12-02. Design from trial kr4 (scratchpad
  `kr4-trial`, Fedora 7.3.4 only), accepted by the orchestrator,
  with the orchestrator's answers to the review of this draft.
  Needs [#50](layout-release.md)'s floor. Kernel lines cited are
  upstream v5.14's.

  **What it settles.** A session that takes on a running process
  (#46: a port's new owner, a socket-activated service, a followed
  peer, a pattern's match, and now a start target) no longer
  switches the pid at once. The kernel checks that the process it
  traces is the one taken on, and puts an *activation record* into
  the ring before that process's first traced record. The session
  and the correlator switch the pid there. A reused pid is never
  traced, nor given a class, for a process that was taken on, and
  nothing is undone after a failed take-on.

  - **One word per entry.** `target_map`'s value stays 16 bytes,
    `{u64 word, u32 gap, u32 pad}`; `follow_map`'s becomes the
    `u64` word (its element was 8 bytes already). A word is a
    state in bits 62 and 63 and a time in bits 0 to 61, on the boot
    clock in nanoseconds:
    - `NONE` (0): withdrawn; nothing may activate it.
    - `UNANN` (1), not announced yet: the time is a *bound*. Only a
      process whose thread-group leader started at or before it
      may activate the entry.
    - `TRACED` (2): the time is the process's exact start, as #47
      reads it, or 0 if unknown (below).
    - `PENDING` (3, `target_map` only): an exec that waits for the
      pattern's verdict; the time is that exec's (below).

    The class is still the map (#48), so each class of a pid has
    its own bound: one word holds only one, and an adopted child
    needs its adoption's and its fork hook's (trial kr4). *Every
    write of a word in place* (the fork hook's for the child,
    re-arms, raises, verdicts, withdrawals, activations) is a
    compare-and-exchange from the word just read; on a loss the
    key is looked up again. No write goes blindly through a
    looked-up pointer: a delete in between would make it land in
    another pid's reused element (the trial's insert helpers did
    that).
  - **Bounds.** Each is a time at which the process that may use
    it was alive at that pid; a later process of the pid started
    after it.
    - *Adoption:* userspace opens a pidfd on the process, checks
      its `/proc` identity, has the kernel take the bound (a test
      run of a program that reads the boot clock), checks the
      pidfd again, and only then has the kernel write the word.
      Writing before the second check could trace a stranger: the
      process exits and is reaped after the first check, another
      one gets the pid, the bound is taken, the word written, the
      check fails, and the word, which the newcomer passes, stays.
    - *Fork:* the hook's time. `copy_process` sets the child's
      start (`fork.c:2232`) before the hook runs (`:2337`). The
      fork record's time is that bound.
    - *Raise:* an unknown creator raises a followed child to a
      target with the followed entry's own bound, so an earlier
      process's entry stays harmless (kr4: 200 of 200 refused,
      the raise without it traced 200).
    - *Exec:* the exec watch's time, which is also the exec
      record's.

    *Unique words.* Every bound is taken from one global *last
    bound*: the clock is read until it is past it, and the value is
    claimed by compare-and-exchange, so no two `UNANN` words written
    are equal and none is ahead of the clock. Without that, an
    exchange that lost its element to the map's reuse could succeed
    on another pid's entry (kr4: 100 of 100). After 16 failed tries
    there is no bound: nothing is written, and that is counted — a
    child is then lost as a drop, like a full map, and a take-on
    fails and is tried again. A re-arm writes `UNANN(s)`, an exact
    start, not a bound from that source: it is unique unless a bound
    or another start has the same nanosecond, and is accepted as
    that.
    *The clock.* The bound is `bpf_ktime_get_boot_ns`
    (`ktime_get_boot_fast_ns`), a start `ktime_get_boottime_ns`.
    They can differ by nanoseconds while the timekeeper is updated.
    No slack is added: an inherited child's bound is read after its
    start, so a difference can only refuse a real child, never pass
    a stranger, and an adoption's bound has whole system calls of
    margin either way. Every refusal is counted and reported
    (below). A clocksource with the resolution of a tick (`jiffies`,
    `refined-jiffies`) breaks both the unique words and the check of
    a stranger, who can start within the bound's tick. The tracer
    reads `/sys/devices/system/clocksource/clocksource0/current_clocksource`
    at load and refuses to run on one: `iormesh needs a
    high-resolution clocksource (decision #51); this host's is
    <name>`. An unreadable file is not refused.
    A switch to one during a session is not watched: its bounds then
    fail, and each is counted.
  - **Activation.** On the `UNANN` path only, a non-inlined
    subprogram reads the process's exact start and compares it
    with the bound. If it passes, it reserves the activation
    record (pid, exact start, the bound it used, the class), does
    one compare-and-exchange `UNANN(bound)` to `TRACED(start)`,
    and submits the record, or discards it if the exchange lost,
    and looks the key up again; the old pointer is never used
    (kr4: reused, it activated a foreign entry 100 of 100). If the
    ring has no room for the record, the entry stays `UNANN` and
    the event is lost and counted as a drop: nothing of the
    process is traced before its activation record. The fast path
    gains one compare of the state bits; inlined, activation cost
    about 345 static slots per gate (kr4).
    - *Refusal:* a process that started after the bound is a
      stranger. The entry goes to `NONE` by compare-and-exchange,
      the refusal is counted, and a refusal record (pid, start,
      bound, class; 40 bytes, 56 since #52, only on this rare path,
      counted as a drop if the ring is full) lets the session print one line
      with the margin and count it in the summary. A refused real
      child (the clock difference above) is a target's descendant
      that goes untraced; the kernel cannot tell it from a stranger,
      so the count is what shows it.
    - *A start of 0* is a failed read on a kernel with the fields:
      the entry stays `UNANN`, and the event is lost and counted as
      a drop. It is never withdrawn for that.
    - *Who activates:* any traced hook of the process itself
      (`filter()`), also its fork, exec and exit hooks, the exit
      before it removes the entries and again for its record's
      class; the seeding iterator, before it reserves a seed record
      for the process; and an activation pass, a task iterator that
      userspace runs with every seeding, for a process that makes no
      event of its own (one blocked in accept). *After the review:*
      also the signal hook, for the sender (the current process)
      and the recipient (as the iterators do: the kernel holds its
      siglock), and the rename hook. A test that only read `TRACED`
      words lost the signal and rename records of a process
      userspace had just taken on again (its word `UNANN` until its
      next event) without a count; activating there is the smaller
      change, as the gate is already in every other hook, and keeps
      the records, where a count would only name their loss. Not
      all of them (*os4*): a recipient or renamed task whose last
      thread has passed `signal->live` cannot be activated there
      (`iormesh_task_live`). A rename's record is then lost; of a
      signal, only the recipient's side (a traced sender still gets
      its record, without the target scope). With an `UNANN` entry
      that is counted as a drop (`iormesh_gate_event_task`), where
      it went uncounted. Its exit hook activates it afterwards. The
      iterators count nothing there: they make no record of their
      own that the process would have had. Shown only in the word
      reuse harness (`recipient dying`), not in a kernel: no test
      can stop a task between `signal->live` and its exit hook.
    - *The fork hook's class* is read again after its reserve
      (#48's order). A creator the gate found traced keeps the
      gate's class if its word is `UNANN` by then: only userspace
      can have written that, for this process (an adoption's re-arm
      of its `TRACED` word; not a verdict, which acts only on a
      `PENDING` word, and the watch never makes a `TRACED` word
      `PENDING`: *os4* corrected the list), and the creator passes
      it at its next event.
      Before the review its child got no class, no entry and no
      record, untraced without a drop.
    - *An iterator activates a task that is not current.* Its check
      that the process lives is not atomic with the exchange: the
      process can pass its exit hook in between. Its own exit hook
      activates it first, so the iterator's exchange then loses, or
      finds a deleted element whose word, unique, no longer matches.
      What stays: its record can be placed after the process's exit
      record, which userspace takes as late and applies to no
      state, and while the record is reserved the reader waits for
      it, for as long as the iterator's run.
    - *Order:* the record is reserved before the exchange, so it
      comes before every record of the process that sees
      `TRACED`. Shown on x86_64 only (kr4: 0 of 200 rounds wrong,
      the exchange first 150 of 200 wrong with a widened window).
  - **Re-arming.** Adopting a `TRACED(s)` entry with `s` at or
    before the new bound makes it `UNANN(bound)` again: one more
    activation record, with the same identity. A fork hook makes
    a child's `TRACED(s)` entry `UNANN(s)`: the child has not run,
    so the entry is an earlier process's left by a skipped exit,
    or the child's own if userspace took it on before the hook;
    only that process can pass `s`. The re-arm comes before the
    hook's return for a creator outside the tracer's PID namespace.
    It stays undone only if the fork hook itself is skipped, which
    v5.14 does not count (`bpf_trace.c:95-110`; newer kernels do):
    then a stale `TRACED` entry traces the pid's next process. That
    needs a skipped exit and a skipped fork run of the same pid.
  - **No undo.** `RemoveTarget` is no longer used after a failed
    take-on (`addRunning`, `takePeer`, `moveHolder`). It removed
    the pid's next process's entry, which then went untraced
    without a report (kr4: 200 of 200), or entries of a process
    whose leader had exited while its threads ran on.
  - **Words that never activate.** A word written after the process's exit hook
    (`exit.c:816`) and before `exit_notify` (`:845`), which the pidfd shows
    (`:1795`), passes the second check but is never removed. Only the
    activation record confirms a take-on. So userspace sweeps both maps every
    10 s: an `UNANN` entry whose bound is older than 10 s, whose pid has no
    activation record since, and whose pid has no process, is withdrawn by
    compare-and-exchange; one whose pid has a process is left to the activation
    pass, which refuses a stranger exactly, unless its `/proc` start is after
    the bound: a start that `/proc` rounds down is after it only if the exact
    one is, so that process is a stranger, and the word is withdrawn too.
    Withdrawn entries are counted. A `NONE` entry is never deleted from
    userspace (a delete by key could take a newer entry); it goes with the
    group-dead exit of the pid's next process, which finds it as no entry is
    without its hint bit (below), or is replaced by its fork hook. So entries
    that never activate use at most one element per pid, and only until that
    pid's next process ends; the count says how many there are.
  - **Start targets** take the adoption's path too — pidfd, bound,
    check, write — before the probes attach, so they activate on
    their first event, and a target that died during the load
    leaves no trusted bare-pid entry. Their attach event and the
    Java join are not delayed.
  - **Start 0 on a kernel without the fields.** On a kernel or BTF
    without the fields #47 reads, every start is 0. That is a
    load-time fact; then the kernel activates without the check,
    as before this decision, start targets go in as `TRACED(0)`
    as before, and userspace never takes on a running peer or
    port owner (one stderr line), as gr4 never guesses an owner.
  - **Target hints (review item M6).** Every write of `target_hint_kern` is an
    atomic or or and (#50), so a second clear changes nothing and borrows no
    bit from a neighbour. Userspace sets its bits through the same kind of test
    run as the bound, and `target_hint_user`, whose bits were never cleared, is
    gone. A bit is cleared only by the group-dead exit of a process of its pid,
    after its entries are removed. No other process can have that pid before
    this one is released, and every later entry sets the bit before it is
    inserted, so no live process's bit is ever cleared. A bit left set costs
    one lookup until the pid's next process exits. *No entry without its bit*
    (task qu4, ut4's review): that exit removes the entries again after its
    clear, and userspace's writers (the adoption, `AddTarget`) set the bit
    again after their write. Before, an adoption between the exit's removal and
    its clear found the bit set, and the clear left its entry behind a clear
    bit, where no exit looks: the sweep made it `NONE`, and its element stayed
    out of its map's room (`follow_map`'s is the budget, #48) until a later
    process of the pid set the bit again, perhaps never. Now an entry written
    before the exit's last removal goes with it, and one written after it gets
    its bit after the clear. The second removal takes nothing of another
    process, as the pid is not given out before this one is released; it costs
    two failed deletes per exit of a process with a set bit. Shown for every
    order of the two's steps in the hint harness, and raced in a kernel
    (`TestAdoptExitRace`, 7.3; el9 not run).
  - **Pending entries.** The exec watch inserts `PENDING(t)` only if the pid
    has no entry, or replaces a `PENDING` or `NONE` one by
    compare-and-exchange; it never replaces `UNANN` or `TRACED`, except an
    `UNANN` word whose bound is older than the exec'ing process's start: an
    earlier process's, which would hide this exec (task ut4). That is no
    refusal: no record, no count. The gate refuses such a word first wherever
    its hint bit is set, so the watch meets one only behind a clear bit, which
    nothing leaves since qu4 (target hints, above): a guard. So an explicit
    target's entry is never overwritten or dismissed with an exec's. A match
    acts only on `PENDING(t)` with exactly the matched exec's time `t`, which
    it makes `UNANN(t)`; words are unique, so the equality is exact. A later
    `PENDING(x)` is left to its own record's verdict. Otherwise a stale verdict
    for P would make Q's `PENDING(x)` `UNANN(t)`, Q would be refused and
    withdrawn, and Q's own match would find nothing: Q lost without a word. An
    exec the watch cannot report (a full ring) withdraws only its own word, by
    an exchange from `PENDING(t)` to `NONE` (*after the review*: a delete by
    key also removed an adoption's `UNANN` word written in between, which then
    went untraced without a report). The `NONE` word it leaves holds a
    `target_map` element, uncounted (the drop counts the lost exec, not the
    element), until the process's own group-dead exit removes it, or a later
    exec's watch replaces it (*os4*). So a wrapper that execs the app before
    its verdict is judged by the app's exec, no longer by its own (#23
    amended). A dismissal is the same kind of exchange (`IORMESH_OP_DISMISS`,
    task wt4): exactly the dismissed exec's `PENDING(t)` becomes `NONE(t)` in
    the kernel, and any other word stays. The earlier lookup-and-delete with a
    put-back lost the records made while the entry was out, uncounted, and its
    last step could delete a newcomer's entry. The `NONE` word stays as after a
    withdrawal. *posix_spawn and jspawnhelper* (`maps.h`): the JVM's child
    execs jspawnhelper (`PENDING(t1)`), which execs the app; the watch replaces
    `PENDING(t1)` with `PENDING(t2)` by exchange. The verdict on t1 finds
    `PENDING(t2)` and does nothing, match or not; the verdict on t2 is the
    app's own. If the verdict on t1 comes before the second exec and matches,
    the process is traced, and the app's exec is a traced one (its argv
    record), as before.
  - **`none` for a creator older than the session.** The fork
    record says `none` if the creator has no entry, no hint bit,
    and an exact start before the session's *epoch*, a bound taken
    before its first entry. Proof that such a creator is no
    target's descendant whose fork hook was skipped: a process
    gets a class only from a fork hook that ran after an entry
    existed, or from a take-on; one that started before the epoch
    was forked before any entry existed, or while the first ones
    were written. *Corrected after the review:* a fork can span the
    epoch: a start target T forks C, whose start is set before the
    epoch and whose hook runs after T's word. C then has T's class
    from that hook, so it gives none only if the hook ran before
    T's word, when T's children were not traced yet, as before the
    session. The effect is limited to the class of C's children's
    fork records: nothing goes untraced. And no entry can have
    vanished without a trace: hash maps evict nothing (not LRU); a
    full map refuses a new entry, so the process never had one and
    is not traced; an entry removed by userspace (drain, a verdict's
    dismissal) or by an exit leaves the hint bit set until the
    pid's group-dead exit, so "no bit" excludes it; a creator
    outside the tracer's namespace makes no record; an exec keeps
    the pid and the start, also a non-leader's (#47); a start of 0
    is not exact and gives unknown; a pid beyond the hint bitmap
    has no bit to ask and gives unknown. *Known limit:* a creator
    that started after the epoch stays unknown, so its followed
    child is raised to a target, as before; the session says so in
    one stderr line.
  - **What userspace does.**
    - *A claim* on a pid is an adoption with its bound, or a fork
      record with its time. The first activation record of that
      pid made at or after that time settles it: the claim's
      process is that record's if its exact start is at or before
      the bound, and otherwise it never activated (it ended, or
      was refused). An activation record made before the bound is
      an earlier process's.
    - *The switch:* at an activation record, a pid whose state
      has the same exact start keeps it. Else a new state starts:
      from the fork record settled to it (its parent's fds), or
      empty; its incarnation and name from the adoption settled
      to it, else from the fork record's `/proc` read, else as
      before. Records of the pid before that record stay the
      earlier process's.
    - *One answer to "whose record is this".* The session and the
      correlator ask one table. A record with a stamp (an exit's
      leader start, a fork's creator start, an activation record's
      start) goes by the stamp; clock ticks are used only when the
      stamp is 0. So the session's check of an earlier process's
      exit never disagrees with the correlator's switch.
      *Corrected after the review:* as built, the one table answers
      the exit records only. The session's choice of a fork record's
      creator, for its hop (`followpast.go`, `whoseOf`), still goes
      by the clock ticks of its live and past processes, and the
      correlator's by the creator's stamp; within one tick of a
      pid's reuse the two can name different processes, which
      changes a followed child's hop, not its class or its trace.
    - *A fork record is held back* only if the pid already has a
      state whose start is at or before the fork's time, or
      unknown (0): an unknown start may be an earlier process's,
      which the fork's reset must not take without the activation
      record's check; the
      session then runs the activation pass for that pid, which
      bounds the hold. The same exact start keeps the state and adds
      the parent; another resets it; none (session end) resets it,
      as before. The hold never delays liveness: the child counts as
      live at once, so a port session does not end while a target's
      descendant runs.
    - *The Java join does not wait:* the attach event is written
      when the process is taken on, as before.
    - *The class:* an activation record of a followed peer with
      the target class (a raise) makes it a target in the session
      too. A fork record with class `none` for a child the session
      has not taken on means an untraced child: its entry, if any,
      is an earlier process's, which its bound refuses.
    - *As built* (`internal/correlate/activate.go`,
      `internal/cli/activation.go`):
      - The adoption still writes its `attach` event and seeds the
        state at once, under the claim; the activation record that
        settles the claim keeps that state. An activation record of
        another exact start switches the pid: the next state is made
        at the pid's first record after it (so a process that makes
        none adds no graph node the rebuild lacks), with the settled
        adoption's identity, else the `/proc` tick of the exact
        start and the name `/proc` shows for it. The claim keeps the
        `attach` event's incarnation. The reason given first, that a
        time namespace's offset would set it apart from the exact
        start's tick, does not hold on its own: `StampOf` and
        `exitState` compare the exact start's tick with the
        incarnation too, so neither is consistent across a time
        namespace either. The name is the one read at the take-on;
        a process that renamed itself since gets its new name from
        its rename record, not from the switch.
      - A kept fork record (same exact start) gives the process its
        parent's fds under the numbers it used itself, as 33a5548
        did. Before its fork record it had not run, so its own
        entries are the seeding's sockets, and the rebuild's copy of
        the parent's table at the `fork` event holds the same paths.
      - The rebuild starts a pid's fd table afresh at an event of
        another incarnation than the table's: the switch at an
        activation record has no event of its own. A switch between
        two processes of one clock tick without a `fork` or `attach`
        between them is the one case it cannot see.
      - A held fork record keeps a copy of the parent's fd table as
        the record found it, which the child gets when the hold is
        settled (*after the review*: it got the parent's table of
        that later moment, and so an fd the parent opened in the
        meantime at a number it had closed). If the pid's state and
        `/proc` name the same incarnation, the fork event is queued
        at once, at the record's place, where the rebuild copies the
        parent's table too; otherwise at the settling, where the
        rebuild's copy can differ from the correlator's in that rare
        case.
      - A held fork record is also settled, as a reset, by any
        other record of its pid that carries no stamp (no activation
        record came: lost, or an older object), by a socket record
        stamped with another start than the state's, by the exit
        record's stamp, by a new fork record of the pid, by a
        take-on and by the session's end.
      - The one table is the correlator's (`StampOf`). The session
        takes an exit for its live process's only where the
        correlator's `exitState` ends that process: the stamp is
        the current state's exact start, with the same incarnation.
        A stamp of the pid's earlier state, or another exact start
        than the current state's, is another process's, also within
        one tick (*after the review*: an earlier state's stamp of
        the same tick dropped the live process, which the
        correlator kept). The clock ticks decide only when the
        table cannot place the stamp, and the record then reaches
        the correlator only as the live process's.
      - The state a switch replaces waits, one per pid, for its
        process's stamped records. Its own stamped exit marks it
        dead, as the live process's does, and it is reaped a fuse
        window later unless it owns a socket (#25's bound; *task
        tt4*: its exit, also one handled before the switch, left
        it, fd tables and all, until the pid's next switch).
      - A refused process leaves the session's live set (the live
        process of its pid with the refused one's `/proc` start), so
        a stranger counted as a target does not keep a PID or port
        session going. A refused followed entry drops it at once,
        and so does a refused target entry of a process the session
        does not follow: it has no followed entry, makes no record,
        and stayed until it exited (*task os4*). One the session
        follows is dropped at the pid's next record, unless that is
        the same process's activation of its followed entry; a
        record stamped with an earlier start (a late socket or
        activation record of the pid's earlier process) does not
        settle that (*os4*). A refusal of a process that started at
        or before the bound of the session's last take-on of its pid
        changes nothing: the take-on was of that process, which
        passes the take-on's own word, so the refused word was an
        earlier one, its record still queued when the session took
        the process on (*os4*: it dropped a process the kernel
        traced).
      - stderr: one line per refusal record (the first ten, then one
        line that more follow), one line for the first followed
        process raised for an unknown creator, one line for the
        first failed activation pass and one for the first failed
        sweep. The summary line adds `activations refused` (the
        kernel's count, which has those whose record a full ring
        lost), `bounds not taken`, `words withdrawn` and, when not
        zero, the raised processes and the running processes not
        taken on without exact starts. The first two count every
        word with a bound, a fork's child's and an exec's too, not
        only take-ons, which the labels said before the review.
        None of it is in the trace
        ([troubleshooting](../../troubleshooting.md)).
    - *Found while building, kept and why:*
      - The exec watch makes no exec record when it finds an
        `UNANN` or `TRACED` word: the process is traced, or is
        activated by that same exec hook, and its exec comes as a
        traced one's; a pending record would have it judged twice.
      - A `PENDING` word the watch replaces keeps its gap counter:
        the records since the first exec (jspawnhelper's) were lost
        too, so the `attach_gap` drop counts them.
      - A followed take-on waits (busy) only for a `TRACED` or
        `PENDING` target word. An `UNANN` one is another take-on
        with its own bound, which activates as a target (the target
        map is read first) or is refused; the followed word beside
        it has its own bound, so neither loosens the other.
      - Without exact starts a pattern's start scan still takes its
        running matches on, as start targets go in as `TRACED(0)`:
        the user named them at the start, and that is as before. A
        peer or port owner found later is not.
      - A followed process whose exec matches the pattern kept its
        followed word, and its slot of `-follow-local-max`, until it
        exited. *Settled by [#52](following/promotion.md) (task
        oq4):* it moves with its descendants, and its own activation
        of the target word frees the slot. What stays: a process
        that the activation pass or the seeding activates keeps the
        slot until it exits, and the pass does not activate the
        moved word of a process whose followed word is `TRACED`, its
        own next event does.
      - The sweep's withdrawn words are in the summary (above).
        `TestFollowRoundCutShort` is gone: its premise, an entry
        that could not be taken back, no longer exists.

  **Every #46 sequence and kq4 note, and the fact that decides it.**
  The tests are in `internal/cli/adoptorder_test.go` and
  `actorder_test.go`, with the records the kernel makes; the
  kernel's own facts in root tests in a private PID namespace.

  The `TestAct…` names in brackets are the tests with the kernel's
  records in `actorder_test.go`; the #46 tests without them stay in
  `adoptorder_test.go`, unchanged but for #51's no undo. A sequence
  only on #46's branches is tested by its bracketed name. Root tests
  in a private PID namespace: `internal/activation_root_test.go`,
  `internal/adoption_root_test.go`.

  | sequence or note | deciding fact |
  | --- | --- |
  | `TestForkRecordClearsEarlierFile`, `…EarlierSocket`, `…TakenSocket`, `…WithinTick` [`TestActForkRecordResets`] | the activation record after the fork record has another exact start than the process the state holds |
  | `TestAdoptedBeforeItsForkRecord`: socket and incarnation [`TestActAdoptedBeforeItsForkRecord`] | the activation record after the fork record has the same exact start |
  | `TestAdoptedBeforeItsForkRecord`: hop of an untraced creator [same] | the fork record's class `none`: pid 1, or a creator older than the session's epoch. A younger one stays unknown and the peer a target (known limit, one stderr line) |
  | `TestLostParentForkKeepsTarget` | the fork record's class, target |
  | `TestEarlierForkRecord`, `TestLateForkLostExit`, `TestLateForkTrace` [`TestActLateFork`, `TestActHeldForkKeepsLive`] | the fork record's time (the child's bound) and the adoption's bound, against the activation records' times and starts |
  | `TestReplacedForkTrace` [`TestActReplacedForkTrace`] | the creator's start in the fork record (#47) |
  | `TestSocketKeepsItsProcess` [`TestActSocketKeepsItsProcess`] | the socket's owner start (#47) against the pid's states |
  | an exit record within the next process's tick [`TestActExitStampDecides`] | the exit's leader start (#47), one table for the session and the correlator |
  | `TestFailedAdoption`, `TestFailedAdoptionKeepsFollowedChild` [`TestActFailedTakeOnKeepsEntry`] | no undo, and the activation record of the child after its fork record |
  | `TestPortOwnerWithEntry` | the session takes the owner on although it has an entry; the re-arm the owner passes with its own bound is the kernel's (root `TestActivationBySignal`) |
  | `TestOwnerWithQueuedRecords` | the owner's activation record after its queued open, with the same exact start (fed since the review) |
  | `TestExecOfLaterProcess` [`TestActExactVerdict`, root `TestAdoptExactVerdict`] | the verdict acts only on `PENDING` of the matched exec's time |
  | race in `addRunning` on both paths; the leader exiting between two checks | the pidfd, the bound taken before the second check, no undo |
  | a word written while the process exits | the sweep and the activation pass |
  | #48 difference 1b (a raise whose fork record is lost) | the activation record's class |
  | #48 difference 1d (pid 1 forks over a stale followed entry) | re-arming refuses the stale entry; class `none` |
  | stale entries and stale verdicts | the bound of each word; the exact verdict |
  | `watch_exec` against an explicit target | the watch never replaces `UNANN` or `TRACED` |
  | a start target that died during the load | the start target's own bound and pidfd check |
  | *review:* a traced creator taken on again between the fork hook's gate and its class read (fork harness) | the gate's class, kept for the creator's `UNANN` word |
  | *review:* an unreported exec whose pid is taken on meanwhile (fork harness, `watch: …`) | the exchange from the exec's own `PENDING` word |
  | *review:* a signal or a rename of a process taken on again (root `TestActivationBySignal`) | the activation in the signal and rename hooks |
  | *review:* the exit record's class of a process taken on again between `filter()` and the class read (**untested**: no test can put userspace's write in that window of the exit hook; the harness does not include the exit hook) | the exit hook's second gate, before its reserve |
  | *review:* an element reused between a lookup and an exchange (fork harness, `reused element`; every other writer since *os4*: the exec watch's two, the followed child's, the fork hook's re-arm (added in os4's review round 1), the activation and refusal, the adoption, verdict and withdrawal, `TestWordReuseScenarios`, each with a blind-write mutation) | unique words, and a fresh lookup after a lost exchange |
  | *os4:* a signal or rename of a process past `signal->live` with an `UNANN` entry (`TestWordReuseScenarios`, `recipient dying`; the harness only, not a kernel) | the drop counted by `iormesh_gate_event_task` |
  | *review:* the parent's fds change while its child's fork record is held [`TestActHeldForkCopiesParentAtRecord`; the rebuild's parity since *os4*: `TestRebuiltGraphIsTheCorrelators`, `a held fork record copies…`] | the copy of the parent's table at the fork record, and the fork event queued at the record |
  | *review:* an earlier process's exit within the live one's tick [`TestActStampWithinTick`] | the exit's leader start: the earlier state's, not the live one's |
  | *review:* a refused process the session counted [`TestActRefusalLeavesLive`] | the refusal record, and the pid's next record |
  | *os4:* a refusal queued past a take-on, a target refusal of a process not followed, a late record of the earlier process [`TestActRefusalLeavesLive`] | the take-on's bound against the refused start, the session's follow graph, the record's stamp |

  - **Cost.** One activation record per traced process, in every
    session: its children are activated, too, and port and
    pattern sessions take on running processes also without
    following. Making them depend on following would leave #46's
    bug in those. The record is 40 bytes (56 since #52, which adds
    the creator), beside a fork record's
    64, an exit's 40 and an exec's 56 plus 1320 for its argv. The
    fast path gains one compare. The static slots per program and
    the ring's added records are measured in the commits that
    build this ([sockets](../../testing/sockets/activation.md)). Task
    uq4 timed the whole branch: with following off, 1.05–1.20 µs of
    tracer CPU per event (#25: passes), and the verifier's work
    1.9 times main's, load 3.5 s of CPU against 2.1 s
    ([s3-overhead/following.md](../../spikes/s3-overhead/following.md)).
  - **el9 before the merge.** This code runs in every session,
    with following off too, so el9 x86_64 must load it and pass
    the root and integration suites before the cq4 branch is merged
    (task vq4, which comes before wq4). Not tried here: the BTF
    fields, `BPF_CMPXCHG`, `BPF_XCHG` and the fetching atomics, a
    non-inlined subprogram in a tail-called handler, and the
    preallocated elements' reuse on 5.14. *Done in vq4*: el9
    loads it and passes the root BPF and integration gates
    ([el9](../../testing/el9.md#following-on-el9-task-vq4-2026-12-04)).
  - **arm64.** Open and untested. A reader that sees `TRACED`
    takes the ring's lock after a plain load; whether a record can
    be placed before the activation record there is not shown. A
    review reasons that it cannot (a control dependency, and the
    JIT's `CASAL`, or `STLXR` and `DMB`), but nothing ran there.
  - **Left to others.** oq4: a followed process that becomes a
    target, with its descendants (built on the order kept here; done,
    [#52](following/promotion.md));
    nq4: the drain's switch, and a removal while a fork hook runs
    (#48's last open point; done,
    [#53](following/drain-switch.md)); qq4: claims between sessions; sq4:
    UDP; xr4: a row missing from one read; pq4: a target the session
    never learned of, its fork record lost (done,
    [#57](lost-records.md)).

  Rejected: undoing a failed take-on (above); writing the word
  before the second pidfd check (above); one bound per pid for
  both classes — an adoption would loosen the other class's bound
  (kr4: one shared bound traced the stranger 200 of 200); plain
  clock reads as bounds, re-using the pointer after a lost
  exchange, and blind writes in place (above); slack in the
  bound — it passes strangers to save real children that the
  count shows; exchanging first and reserving the record after —
  records came before it (above); a verdict on any later pending
  exec (above); a mark asked for by userspace (#46); no activation
  record without following — #46's bug is in port and pattern
  sessions too; start targets as `TRACED(0)` on kernels with the
  fields — a target that died during the load would leave a
  trusted entry for its pid.

- **#68 A tracer in a time namespace reads the boot clock as the kernel
  does** — task xt4, 2026-12-06. Part of #51's sweep, and of every
  place where a `/proc` start time meets a stamp the kernel wrote.

  **The problem.** The programs stamp words, bounds and events with
  `bpf_ktime_get_boot_ns`, the boot clock of the init time namespace.
  `clock_gettime(CLOCK_BOOTTIME)` and field 22 of `/proc/<pid>/stat`
  are the reader's: the kernel adds the boottime offset of the reader's
  time namespace to both (`unshare -T --boottime=N`, Linux 5.6 and
  later, so el9's 5.14 has them). In such a namespace a live process
  looked like a stranger to the sweep (its start was after the bound),
  and its UNANN word was withdrawn: the process was never traced and
  its records were lost, silently. Measured on the laptop (7.3.4) with
  `TestAdoptSweepTimeNS`, offset 3600 s: all three words withdrawn,
  entries `N- -N N- N-`, want `N- -N U- T-`.

  **What is decided.** `internal/boottime` reads the offset once from
  `/proc/self/timens_offsets` (0 where the file is absent) and converts
  to the raw clock: `ProcFS.Stat` returns `StartNS` raw, `boottime.Now`
  is what the sweep's limit, `correlate.BootNow`, the late attacher's
  clock and `correlate.BootToWallOffset` read. Outside a time namespace
  the offset is 0 and nothing changes. A namespace's offsets are fixed
  once a process is in it, so the one read holds.

  **Rejected: document it as a limit.** The conversion is one small
  package, and a silent loss of a live process's records is the
  fail-closed outcome the sweep exists to avoid for the exited ones.

  **Not covered.** The monotonic offset of a time namespace is not
  converted: `correlate.MonoOffset` and `MonoNow` relate the agent's
  `System.nanoTime` to the boot clock, so a JVM or a tracer in a time
  namespace with a monotonic offset that differs from the other's would
  join agent records at a wrong time. Nothing in iormesh's targets
  (k8s included) uses time namespaces; this is a limit, not tested.
  Untested on el9 (5.14).
