# Decided — the class of a process

Part of [Following local peers](../following.md), in
[Decisions](../../../decisions.md). It builds
[#45](local-peers.md)'s classes and their budget.

- **#48 The kernel gives each process its class** — task jq4,
  2026-11-30. It builds #45's "Room for explicit targets", and the
  class that #46 asks for. The session used to work out a child's
  class from its parent, which fails if the parent's records are
  lost or its pid is reused.

  - **Two maps are the class.** `target_map` holds the targets and
    the execs that wait for a verdict, with its 16384 entries, as
    before (*since task wt4* also the dismissed execs of processes
    that still live: [#51](../activation.md), "the budget").
    `follow_map` holds the followed processes, and its 8192
    entries are their budget. `target_map` wins if a pid is in both,
    so nothing can lower a target to followed. Explicit targets and
    pattern matches go into `target_map`, followed peers into
    `follow_map`. An insert into one map never uses room of the
    other. If the session does not follow, a load-time constant
    removes the `follow_map` code, and the map has one entry.
    *After the review:* the one match that does not is that of an
    exec of a followed process (below).
  - **What the records say.** Bits 8 to 15 of the fork record's
    `scope_flags` and the exit record's `exit_flags`: 0 unknown, 1
    none, 2 target, 3 followed. Any other value, and an older
    record, means unknown. No record grows. An exit record has the
    class of the process's entry, or unknown if it has none by then.
    A fork record has the class of this table. One that only says
    that the creator's fd table is shared has unknown, as its child
    has no class.

    | the creator's entry | what it proves | what the hook does | class |
    | --- | --- | --- | --- |
    | target | the child is a target's, unless the entry is stale | puts the child into `target_map` | target |
    | only in `follow_map` | it is a followed one's, with the same limit | puts the child into `follow_map`, but keeps one that is a target | followed, or the target class kept |
    | a pending verdict | nothing, it may become a target | raises a followed child to a target, adds no other | unknown |
    | none, hint bit set | it may have been removed, refused, or not fitted | the same | unknown |
    | none, no hint bit, pid above 1, exact start after the session's epoch or 0 (since [#51](../activation.md)) | it had no entry since the bit was last cleared, but it can still descend from a target (below) | the same | unknown |
    | none, no hint bit, pid above 1, exact start before the session's epoch (since #51) | it was forked before any entry existed, so no target's descendant ([#51](../activation.md)'s proof) | leaves the child as it is | none |
    | none, no hint bit, pid 1 | the namespace's first process has no parent in it, and it had no entry itself | leaves the child as it is | none |

    A creator outside the tracer's PID namespace makes no record, as
    before. `none` says nothing about the child, which keeps the
    class the session gave it. Unknown counts as a target, as today,
    in the session and, if the child has an entry, in the kernel.
  - **Why only pid 1 gave `none`** (*since #51*, also a creator
    older than the session's epoch; task os4 corrected this heading
    and the table). The kernel can skip the fork
    hook, for example if a task was preempted in a `bpf()` map call
    on that CPU ([dispatch.c](../../../../internal/c/dispatch.c)). A
    target's child then has neither an entry nor a bit. If it forks
    a peer that the session has just taken on, `none` would leave
    that peer followed, and the session could end while it runs. No
    skip is needed if the budget refuses R and R forks S: S has no
    bit either. The kernel also has no count of skipped runs that
    is there on every version. Telling the rest apart needs a start
    bound (kq4). *Since #51* a creator older than the session's
    epoch gives `none` too.
  - **A child that already has an entry.** Before its fork hook, only
    the session can have added one for the new child, as it has not
    run yet. Anything else is the pid's earlier process's.
    - *Target creator:* the child is in `target_map` afterwards, and
      any followed entry goes. If `target_map` is full, the followed
      entry goes as well, also one that an unknown creator raises. The
      child is lost, counted like today, and has no fork record. A
      wrong class would last.
    - *Followed creator, pending child:* a child that has not run
      cannot have exec'd, so the pending entry is the earlier
      process's. The child becomes followed and is traced. The
      pending entry stays until its verdict. *Corrected before the
      code:* the hook was to remove it. That could remove an explicit
      target that replaced it after the hook looked, as BPF has no
      conditional delete. A match is still applied to the new
      process, as before (#46, kq4). *Corrected after the code:* it
      also got the earlier process's gap. A followed process has none.
    - *Followed creator, target child:* the entry can be new
      (explicit) or stale. The kernel cannot tell, so it stays, and
      the record says target. A stale entry decides the class here.
      So does one if the creator has no entry. **Open until kq4's
      start bounds.**
  - **Races.** Each map operation is atomic, and each order below has
    no moment without an entry.
    - *Explicit target or verdict against followed:* `target_map`
      first, then remove from `follow_map`. A reader looks in
      `target_map`, `follow_map`, and `target_map` again. On a
      weakly ordered CPU, those loads have no barrier between them,
      so this is shown only for x86.
    - *Session adds a peer:* it looks in `target_map`, inserts into
      `follow_map` only if there is no entry, and looks in
      `target_map` again. If a target entry appeared, its own insert
      is undone, and the peer waits for its records. If it appears
      later, it wins. *Added before the code:* the fork hook does the
      same for a followed creator's child. Without the second look,
      an explicit insert in between would find nothing to remove. The
      followed entry would stay, and use up the budget for a target.
    - *Exec watch:* a pending entry does not stop a followed process
      from being traced. A match makes it a target, a dismissal
      leaves it followed.
    - *Exit:* both entries go. The hint bit is cleared by the thread
      that removed the `target_map` entry, or the `follow_map` one if
      there was no other. Two threads that both see the process dead
      clear it once. A session insert between their checks can still
      make both clear it. Today's code has that gap, too.
  - **Order.** The fork hook reserves its record, reads the creator's
    class, inserts the child, and then submits. Trial fq4 proved this
    with a promotion that changes the class before it reserves its
    own record, as long as neither record is lost. oq4 keeps that
    order ([#52](promotion.md), "The order"). *After the review:* the
    record's time is read after the inserts, so it can be slightly
    later than it was before. Its
    place in the ring does not depend on that. A first look skips the
    reserve if neither creator nor child has an entry, as that would
    cost each fork on the host space in the ring. So a process that
    gets its first entry after that look does not pass it on for this
    fork, as today. If the ring is full, the child still gets its
    entry, and a record that was due is counted as lost.
  - **Why a second map.** v5.14's `hashtab.c` gives a preallocated
    hash exactly `max_entries` elements, and an insert takes one
    under its bucket's lock or fails with `E2BIG`. Replacing an
    element takes none, and a delete gives one back at once, only
    once. So there is no count that could drift. Followed entries
    that a lost exit run leaves behind use up the budget until
    their pid is used again, but never a target's room.
    *Rejected:* one map and a counter. A delete does not return the
    value it removed, so a read first can free the wrong class if the
    session promotes the process in between. The check and the add
    need one atomic step, which has no form in the object's oldest
    feature set (a fetching add needs 5.12). Userspace cannot change
    the map and the counter together. A spin lock would do all that,
    but is not allowed in these programs (fq4). A followed entry with
    a second entry as its token has the same gap.
  - **The limit** is 8192. It was the number of traced processes at
    which a session stopped following. Now only followed processes
    count, so many targets no longer stop it. The map needs 8192 x 64
    bytes for elements and 8192 x 16 for buckets, 640 KiB, plus one
    spare element per CPU (from v5.14's structures). A session that
    does not follow has one entry.
  - **Cost (#25).** The hint is still first, so a syscall of a process
    without a bit needs no lookup. A new thread of an untraced one
    costs one more hint check, also without following. With following,
    a target costs one lookup per syscall record, a followed process
    two, and one with a bit but no entry three. Timed by task uq4: a
    followed event about 23 ns more in the kernel than a target's,
    the bystander unchanged (1.11× on, 1.13× off;
    [s3-overhead/following.md](../../../spikes/s3-overhead/following.md)).
    Static counts, and all that differs without following, are
    in [sockets.md](../../../testing/sockets/process-classes.md#classes-of-processes-task-jq4-2026-12-01).
  - **A refused child** is a `follow_limit` drop, with a counter of
    its own: a line on stderr and a count in the summary. Only
    `E2BIG` from `follow_map` counts, once per direct child, as its
    own children are unknown to the kernel. It never was a traced
    process, so it is not a lost record. It is *not in the trace*:
    an older strict reader rejects an unknown `drop_reason`
    (`validateDropReason`), and a plain drop, which the accepted
    design wanted, would say that records were lost. If the session
    itself finds no room for a peer, it names that on stderr, and
    nothing else changes. *After the review:* the line comes with
    the session's regular look at the losses. A first refusal after
    the last look is only in the summary. No test fills 8192 entries,
    so no test has reached the limit in a real session.
  - **What the session does.** The class comes from the record, and
    the parent only gives the hop and the link used for lookups. A
    followed child has its parent's hop, as before. If that is
    unknown, its hop is too. It counts as past every hop limit, so
    with a limit its peers are not followed until a shorter path is
    found. Which of a pid's processes made a fork record within one
    clock tick is decided among those of the record's class only.
    *Added before the code:* if the session has put a running process
    into `target_map`, records of its children can have either class,
    as those it forked before may still be queued. Both kinds make
    the child a target, as it is the session, not the record, that
    made the parent one.
  - **A followed process that becomes a target** (*replaced after
    the review*). The code first left its class in the kernel as it
    was, in both cases below, until oq4, and this entry said that its
    children stay targets. That was wrong. The kernel gave its new
    children the followed class, so a full budget could refuse them,
    although `target_map` had room. If a child's fork record was
    lost, its own children counted as followed ones of unknown hop.
    For a port's new owner, the session could then end while they
    ran. *Corrected after the second review:* a pattern session could
    not, neither then nor before jq4. At 7606bfe, followed processes
    had no budget of their own, and a child of an unknown parent
    counted as a target. So the refusals and the unknown hops are new
    in both cases, and the early end only for a port's owner.
    *Settled by [#52](promotion.md) (task oq4):* the process and its
    descendants move to `target_map`, each with an exact bound, and
    the activation record names a followed process's creator, so a
    lost fork record no longer hides one. #52 is built (task oq4),
    and the limits this entry had "until oq4" are gone; #52 says
    which limits remain.
    - *A port's new owner* now moves to `target_map` at once. The
      session checks that the process runs, inserts it and checks
      again, as for an owner it did not follow, but repeats nothing
      that following it has done: no seeding, attach event or agent
      load. If it is gone before the insert, no entry is touched. If
      it is gone after that, its entry is taken back. Neither is
      reported as a new owner. If the insert fails, also with a full
      `target_map`, its followed entry is still there, but only until
      the session ends. That is at once, with an error that says so
      and names the process. An owner that was not followed ends the
      session in that case, too. If only the removal of the followed
      entry fails, the session ends with the same error. The kernel
      then has it as a target until that end. Children it forked
      before that move with it since #52, and so do their own
      children, also after a lost fork record: the session no longer
      ends while one of them runs (`TestPortOwnerOldChildKeepsSession`
      reverses the known-limit test this entry named).
    - *The race that this adds.* The first check sees the owner
      running. Then the owner exits, the kernel removes its entry, and
      its pid gets a new process, which can be a traced one's child
      with an entry of its own. `AddTarget` acts on that process. The
      second check sees that the owner is gone, and `RemoveTarget`
      takes that process's entries away, so it is no longer traced, and
      nothing reports that. The race is new on this path, as the code
      first changed no entry there, and it is **not zero**. An owner
      that was not followed has had the same race. The first check only
      makes the time for it shorter. It is accepted for now, as a
      stale entry left behind could trace a stranger. kq4 has to close
      it on both paths, which takes an exact start.
    - *A followed process whose exec matches the pattern* became a
      target only in the session, as its exec record can be old. Its
      descendants could get the followed class, be refused by the
      followed budget, or count as followed ones of unknown hop: a
      regression against the state before jq4. *Settled by #52:* it
      moves with its descendants, with the exec's `leader_start` as
      the bound, so the pid's next process never passes
      (`TestPatternMatchPromotes` reverses the known-limit test).
    - *A verdict's match* (`AdoptExec`) moves the process to
      `target_map`. If the session does not know yet that it was
      followed, it expects only target records of its children. That
      needs a stale pending entry that is matched before the
      process's own fork record is handled. The children it forked
      earlier, whose records say followed, then have an unknown hop.
      *Rejected:* expecting records of both classes after each
      match. A process that has its own pending entry was never
      followed, so a followed record that names its pid is of
      another process. If that one's fork record and the pid's exit
      record were lost, its child would become a target, so lost
      records would change a class. The session cannot tell the two
      cases apart (kq4).
  - **Two more differences from 7606bfe** (*after the review*), both
    for kq4:
    - the kernel raises a followed peer to a target if its creator is
      unknown. If that fork record is lost, the session still has the
      peer as followed, while its children are targets and can keep
      the session going;
    - pid 1 forks a process whose pid has a stale followed entry that
      the session does not know. The kernel keeps it followed, while
      the session counts it as a target.
  - **Open, for kq4** (*settled by [#51](../activation.md), except
    the last point,* the drain's, nq4. #51 gives `none` also to a
    creator older than the session's epoch, which settles the first
    point; a creator younger than the epoch stays unknown, #51's
    known limit):
    - `none` for creators other than pid 1, so #46's
      `TestAdoptedBeforeItsForkRecord` unless pid 1 made the child;
    - a stale followed entry, which makes the pid's next process a
      target if its creator is unknown; a stale target entry, which
      wins over followed; a match of a stale pending entry;
    - both socket conflicts of #46;
    - the race in taking back a port owner's entry (above), on both
      paths;
    - if the session removes the creator's entry and adds the child as
      followed, both while its fork hook runs, the record says unknown
      but the child's entry followed. Its children's hops are unknown.
      *Settled by [#53](drain-switch.md) (task nq4):* the session no
      longer removes any entry; the drain's switch flipping during a
      fork hook never submits such a record.
  - **Left to others.** oq4: promotion with descendants and its
    record (decided and built in [#52](promotion.md)). nq4: the drain
    removed followed processes one by one; one kernel switch replaces
    that ([#53](drain-switch.md)). **Run on el9 since task vq4:**
    the `TestForkClass*` and `TestFollowBudget*` tests pass on an
    el9 guest ([el9](../../../testing/el9.md)). The v5.14 source
    above is upstream's, not el9's.
