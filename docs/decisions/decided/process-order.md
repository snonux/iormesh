# Decided — which process a queued record belongs to

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).

- **#46 No userspace fix for records queued at an adoption** — task
  eq4, 2026-11-30. A session can *take on* a process that already
  runs: a port's new owner, a socket-activated service or a followed
  peer (#45). Older records of the same pid may still be queued in
  the ring then. A record names its process only by the pid. The
  session and the correlator switch to the new process at once, so
  they handle those older records after the switch. Below, P2 is the
  process taken on, and P1 is an earlier process of its pid.

  **Status.** The bug is **open** in every session that takes on
  processes like that: a port session, also if it does not follow,
  and every session that follows. A start target is read and set up
  after its insert, so a similar gap may exist there. That comes
  from reading the code only. How often any of this happens was not
  measured. Nothing is
  built for it: the code stays as it was before this decision, until
  task kq4 finds the order in the kernel. Every userspace fix that was
  tried turned out worse than that code in some sequence. This entry
  keeps the reasons, and `internal/cli/adoptorder_test.go` keeps the
  sequences, so that nobody tries the same ideas again.
  *Settled by [#51](activation.md) (task kq4):* the kernel puts an
  activation record before the first traced record of a process
  taken on, and the switch is made there. What follows is the
  history.

  - **What goes wrong.**
    - *With pid reuse.* The queued records are P1's. Some are
      credited to P2. A late fork record of P1 also makes the
      correlator forget P2, so P2's own records lose their
      incarnation (0).
    - *Without pid reuse.* `/proc` shows P2 before its parent makes
      P2's fork record, so P2 can be taken on before that record. The
      record then resets P2's state. The sockets seeded for P2 in
      between are lost.
  - **What stays.** A successful adoption applies at once. If the
    check after the insert fails, the entry is removed, and no
    process's state changes. A port's owner is taken on also if it
    has an entry. A fork record always starts its process's state
    afresh in the correlator. The session keeps its own rules, in
    clock ticks, for the live set and the hops (#45).

  **Rejected approaches.** Each was measured against the code before
  this decision: it must not be worse in any sequence. Today's code
  passes each test named with an approach. All of them but the first
  approach's are in `adoptorder_test.go`. Each of those failed under a
  temporary edit that models the rule, which is not an
  implementation. They use a fake tracer and a fake `/proc`, and the
  kernel's steps behind them were found by reading the code, not run.

  - **Marks at the session's start.** A mark is a place in the ring,
    behind all records that had a place when userspace asked for it.
    Every start target waited for its mark, so its attach event was
    written later.
    - At first, the Java join read a start JVM's ring only after
      the ready file, so calls before that were not attributed. In
      one series on real tracers, the join, or a failed try to probe
      a JVM that had gone, came 54 to 203 ms after the ready file,
      and `TestJavaMethodFlow` failed 14 of 15 times. In all three
      series on that commit (7297261), it failed 43 of 45 times.
    - PID and port targets went into `target_map` only after all
      probes were attached, so their calls and new children in
      between were missed. Later versions joined before the ready
      file again, and inserted before the probes. But with 50
      targets, calls could perhaps still start about 1 ms late. That
      was undecided when the approach was dropped, and two failures
      in the integration suite were unexplained.
    - No unit test here guards this. The ones for it (`startready_test.go`
      and `startgap_test.go` in `internal/cli` at 66784f8) need the
      start code of that commit.
  - **Ending the pid's process at a mark after a failed check.** This
    was to keep P2's last records from being credited to P1. But if
    the kernel had followed P2, its queued fork record announces it,
    and the mark ends P2 itself. P2 loses its incarnation and the
    fds it has from its parent. No record has to be lost
    (`TestFailedAdoptionKeepsFollowedChild`). Two additions failed,
    too:
    - *T0.* A time T0 is taken while P2 is known to run, before the
      insert. The mark spares a process announced by a record made at
      or after T0. P2's fork record can be older than T0. Then T0
      cannot tell P2 from a P1 whose exit record was lost.
    - *A lookup in `target_map`.* If P2 has an entry already, nothing
      is taken on, because its fork record is to announce it. But
      that record may be lost, or handled long ago. The session then
      ends while the port's owner runs (`TestPortOwnerWithEntry`).
      Having no entry proves nothing either: the removal after an
      earlier failed check may have taken out P2's entry. Its records
      then come in the same order as in
      `TestFailedAdoptionKeepsFollowedChild`, but the steps in the
      map have no test.
  - **Switching to P2 at a userspace mark.** P2's own records can come
    before the mark, with no fork record in front of them: if that one
    was lost, or without any loss, if an earlier try to take on P2
    failed its check. If P1's state is still kept, they go to P1.
    In any case, the switch loses the files P2 opened before the mark
    (`TestOwnerWithQueuedRecords`). A mark says where userspace asked
    for it, not whose the records before it are.
  - **Keeping P2's state at a late fork record.** If the record's
    start, read from `/proc`, is P2's, P2 keeps its state and gains
    only its parent. But a queued open or socket of P1 has landed in
    P2's state by then, and today's reset clears it. Keeping it makes
    P2 read P1's file or connection. P1's exit record does not help:
    it counts as an earlier process's and clears nothing. So no
    record has to be lost for this
    (`TestForkRecordClearsEarlierFile`,
    `TestForkRecordClearsEarlierSocket`). Keeping only the sockets
    recorded at or after P2's start fails as well: `/proc` shows only
    the clock tick of that start, and P1's socket can be recorded in
    the same tick. P1 can also be the process taken on, and the fork
    record that of P2, when both start in one clock tick
    (`TestForkRecordWithinTick`). Then even keeping only the sockets
    recorded since the process was taken on gives P2 one of P1's
    (`TestForkRecordClearsTakenSocket`). If a fork record from an
    unknown parent also leaves the hop as it is, a session can end
    while a target's descendant runs
    (`TestLostParentForkKeepsTarget`). The matching change to the
    rebuild (#3), at 33a5548, was dropped with this rule.

  Rejected from the start: comparing a record's time with a process's
  start. `/proc` counts in whole clock ticks, and what it shows
  depends on how far the session is behind.

  **What the kernel has to provide (kq4; an idea, not proven).**
  1. *An exact identity*: the exact start of the thread group's
     leader, so two processes of one pid differ also within one clock
     tick. The kernel also checks it before it traces a process that
     is being taken on.
  2. *An activation record* with that identity. The kernel reserves it
     at one exact place in the ring, before the process's first traced
     record. The session and the correlator switch there, not when
     userspace asks.

  Nobody has shown that the kernel can guarantee this. That includes
  a full ring (with no activation record, nothing may be credited to
  a wrong process, and the loss must be reported), several CPUs,
  folded reads and writes, socket records, failed and repeated
  adoptions, and an exec by a thread other than the leader. The start
  must not get later: targets stay in the map before the probes that
  see them, and the Java join before the ready file.

  **What kq4 must make pass.** It must keep every test in
  `internal/cli/adoptorder_test.go` green, and get the sequences below
  right. They are not tests here, because today's code fails them.
  Their code is `internal/cli/adopt_test.go` at the commit given. Both
  commits are only on local branches, so each sequence is also
  described here. All of them were run on today's code, adapted to
  it: the adoption applies at once, and marks are left out. "Fails"
  says what was wrong. The tests expect what the rejected designs
  wrote, so only *whose* each record is has to hold, not the place or
  the number of attach events.

  - *Without pid reuse:*
    - `TestAdoptedBeforeItsForkRecord` (2ad331c): a peer is taken on,
      a socket is seeded for it, and then its fork record comes. It
      must keep its incarnation, the socket and, if its parent is
      untraced, its hop. **Fails** in all four cases. If it still
      runs, its read has lost the socket; with an untraced parent,
      its hop is 0 instead of 1. If it has gone by then, its start
      is 0 in the live set and the trace, and the socket is lost.
    - *Its hop conflicts with a test that must stay green.* The
      kernel makes a fork record if the child is in `target_map`,
      also if its parent is untraced. So for the hop, the session
      sees the same thing in both tests: a peer at hop 1, then its
      fork record from a parent it does not know. With an untraced
      parent, the peer must stay at hop 1. In
      `TestLostParentForkKeepsTarget`, it must become a target. Both
      can hold only if the kernel also says which of the two it is,
      for example with the class in the fork record (#45; planned,
      not proven). kq4 has to add that fact to both tests. Without
      it, the child must count as a target, as today.
    - *So does its socket.* If P1's exit record is lost,
      `TestForkRecordClearsTakenSocket` gives the session what it
      gets here, too, but there the socket is P1's and must go.
      Only the exact start of each process tells them apart. kq4 has
      to add it to both tests. Without it, the socket must go, as
      today.
  - *With pid reuse*, all taken on as a port's owner, and all with
    and without following unless it says otherwise:
    - `TestEarlierForkRecord` (2ad331c) and `TestLateForkLostExit`
      (66784f8): P1's fork record is handled after the switch, and
      its exit record is lost. `TestLateForkTrace` (66784f8) also
      has P1's open and exit record. **Fails:** P2's later open has
      incarnation 0. The live set is right. `TestEarlierForkRecord`
      also expects no fork event. That was an interim rule of
      2ad331c: P1's fork event belongs in the trace.
    - `TestReplacedForkTrace` (66784f8): P1 forked a child before it
      exited. **Fails:** in the trace, the child's parent is P2. A
      session that follows has the right parents itself.
    - `TestSocketKeepsItsProcess` (66784f8): P1's socket closes after
      P2 is taken on. **Fails:** its last two states are credited to
      P2.
    - `TestFailedAdoption` (66784f8, run only without following): the
      check after the insert fails, so P2 is not taken on. Then the
      pid has a record that belongs to P2 or to a later process.
      **Fails:** it is credited to P1, also after P1's exit record.
      With kq4, there may be no such record.
    - `TestExecOfLaterProcess` (66784f8, a pattern session): a pid is
      another process's by the time its matching exec report is
      handled. **Fails:** that process is adopted for it.
  - A root test that forces pid reuse in a private PID namespace, with
    P1's records still queued, is to be written too.

  If kq4 keeps any state at a fork record, the live graph and the
  rebuild must do so alike (33a5548 is a reference).

- **#47 The kernel stamps internal records with an exact process
  start** — task iq4, 2026-11-30. It is the first thing #46 asks for:
  an exact identity. The stamp is the `start_boottime` of the
  thread-group leader, in nanoseconds. All threads of a process share
  it, and an exec by another thread than the leader keeps it.

  **Nothing uses it yet.** Identities, adoptions, hops and the trace
  are as before. A stamp says only *whose* a record is. It does not
  say where in the ring a pid switches from one process to the next:
  that needs kq4's activation record. *Amended by [#51](activation.md):*
  the activation record carries the exact start, and userspace uses
  the stamps to settle whose a record is.

  - **Which records, and whose start.** The exec record and both
    argv records carry the exec'ing process's start, the exit record
    the exiting one's. The fork record carries the *creator's*, not
    the child's: the classic hook has no certain way to the child's
    task, and nothing walks the kernel's children list. Each is read
    from the current task, which is that process. A TCP state record
    carries the start of the process that registered the socket, or
    0, within the limits below. An accept or initial snapshot has the
    start just read for that. A state change and the final snapshot
    have the one saved then, never the start of the task that a state
    change happens to interrupt. Syscall records do not carry a
    stamp, as they are the hot path (#25).
  - **0 means unknown**, never "equal" and never "different": whoever
    uses the stamps later has to treat 0 as it treats a missing start
    today. A record has 0 if the kernel or its BTF lacks a field the
    read needs, if a read failed, or if the tracer cannot be sure of
    the process. Each field has its own existence check, so such a
    kernel still loads the programs. `real_start_time`, the name
    before Linux 5.5, is not read: iormesh needs 5.12
    ([#50](layout-release.md)).
  - **A saved start must pass a check.** An owner's pid, start and
    check are written in one map update. The map is an LRU hash: the
    kernel can reuse a replaced element at once, with no grace period
    and for any socket, while a program still reads it (v5.14
    `hashtab.c`). That read can give another socket's whole owner, or
    a mix of two. So the check also covers the socket's address, the
    map's key: address + pid × `0x9E3779B97F4A7C15` + start ×
    `0xC2B2AE3D27D4EB4F`, modulo 2^64. Connect, accept and the
    seeding write it, and the state handler and the final snapshot
    compare it, with the address they looked up. If it does not hold,
    the start is 0. The rest stays as before this task: pid, fd and
    inode as they were read, and the same records. So **the pid of
    such a record can still be another owner's**, with start 0.
    - *Why not a plain XOR:* two owners whose pids and addresses
      differ in the same bits would cancel out, and so would starts
      and addresses, or pids and starts. Here, the factors are odd,
      so a change of only one value always fails the check. A change
      of pid and address also fails, for pids up to 2^22 (the
      kernel's limit) and addresses less than 2 TiB apart. For the
      second, all pid differences up to 2^22 were tried out: the
      addresses would have to be at least 2.12 TiB apart.
    - *It is a check, not a proof.* Any other change of two values,
      a mix of all three, or a torn word can match by chance. Then
      the start can be another process's.
    - *It does not tell one life of an address from the next.* If
      `iormesh_sock_owner_stale` (`sock.c`) misses an earlier life's
      entry, which is its accepted residual risk, or the final
      snapshot does, the record has that owner's pid and start. They
      belong together, but not to this socket.
  - **Seeding reads another task's leader.** The walk holds its task,
    but not that task's leader. It uses the start only if the task
    still has its `sighand` after the read. Releasing a task clears
    `sighand` before its leader can be freed. No test can force that
    race.
    *Open limit (arm64):* if a thread that is not the leader execs,
    v5.14's `de_thread` (`exec.c`) copies the leader's
    `start_boottime` to it, and later sets its `group_leader` to
    itself. In between come `exchange_tids` (with
    `rcu_assign_pointer` and `WRITE_ONCE`), `transfer_pid` (with
    `hlist_replace_rcu`), both in `pid.c`, and list updates. No
    explicit barrier is written there, and the headers that define
    these calls were not read. Even if some are release stores, that
    does not put the two writes in order for a reader that holds no
    lock: a release store does not hold back later writes.
    `de_thread` holds `tasklist_lock`, but the BPF read does not
    take it. So on a weakly ordered CPU, a socket seeded during that
    exec might get the thread's own start. That is not shown to
    happen. x86 keeps writes in order. No arm64 machine was
    available to check it (task vq4), so it stays a limit.
  - **The owner is whoever registered the socket last:** the process
    that called connect or accept, or the one the seeding walk found
    holding it. Passing the descriptor on, dup, fork and exec do not
    register it again. So a child or a receiver that uses the socket
    does not change the stamp, also if the owner has exited.
  - **`pid_incarnation` keeps its `/proc` value.** In a time
    namespace, `/proc` shows a shifted start, but the kernel's value
    is not shifted. Neither is ever converted into the other.
  - **Cost (#25).** Sessions that do not follow pay it, too. Each of
    these records is 8 bytes larger: exec 56 bytes, exit 40, fork 64,
    argv 1320, TCP state 128. A socket owner is 32 bytes instead of
    16, which is 1 MiB more for the map's 65536 entries. Each read of
    a start makes up to three helper calls. The seeding makes one
    more, for `sighand`. A state change makes no extra helper call.
    The object grew by 13,568 bytes of 11.8 MB, debug info included.
    Nothing was timed. A helper call takes tens of nanoseconds, so we
    *estimate* about 0.1 µs for *one read of a start*. An exit, fork,
    connect or accept makes one read. A traced exec makes two, one
    for its exec record and one for its argv record, so about 0.2 µs.
    An untraced exec in a pattern session makes one, for its argv
    record, if it is reported. Syscall records cost nothing more.
    *Static instruction slots* (8 bytes each, from `llvm-objdump`).
    They are the added size of each program, not its cost, which
    depends on the path a run takes. `verified_insns` was not
    compared. Added since 3da630b, the commit before this task:

    | program | at b08cb9c, before the check had the address | now |
    | --- | --- | --- |
    | state handler | 8 | 15 |
    | final snapshot | 21 | 31 |
    | exit | 22 | 22 |
    | fork, classic | 24 | 24 |
    | fork, namespace | 19 | 19 |
    | connect | 25 | 31 |
    | accept and accept4, each | 26 | 33 |
    | seeding | 45 | 51 |
    | exec, its three copies together | 74 | 74 |

    *Compared:* stamping only in sessions that follow would save the
    helper calls, but not the bytes, as a record has one layout. But
    #46's open bug is also in port sessions that do not follow, so
    kq4 needs the stamps there. A direct load through the BTF-typed
    current task would save two of the three calls, but would need a
    second read path, with guards of its own, for kernels without
    that helper. Neither was built or timed.
  - **Run on el9 since task vq4.** Task kq4 checked the full x86_64
    el9 BTF, which has all three fields, and regenerated the trimmed
    one from it (the old trimmed BTF lacked `group_leader` and
    `sighand`, so it only tested that fallback). Task vq4 then loaded
    and ran these programs on an el9 guest (5.14.0-741.22.1): the start
    stamp tests pass there ([el9](../../testing/el9.md)).
