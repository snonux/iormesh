# Decided — a followed process that becomes a target

Part of [Following local peers](../following.md), in
[Decisions](../../../decisions.md). It builds on
[#48](process-class.md)'s classes and [#51](../activation.md)'s
activation, and settles what both left to task oq4.

- **#52 A followed process that becomes a target takes its
  descendants along** — task oq4, 2026-12-03. Designed by reading,
  with the orchestrator's answers to its open questions.

  **What it settles.** A followed process becomes a target when its
  traced exec matches `-pattern`, or when it becomes a port's new owner
  (#23). Until now the kernel moved only the port's owner, and nothing
  of either's descendants: they kept the followed class and their room
  in `follow_map`, their children could be refused by the followed
  budget, and after a lost fork record a descendant counted as a
  followed process of unknown hop, which let a port session end while
  it ran (`TestKnownLimitPortOwnerOldChild`). The pattern case was a
  regression against 7606bfe (#48). Since #52 the process and every
  descendant of it move to `target_map`, each with an exact identity,
  without a second attach, seeding or agent load, and the session
  knows every descendant also when a fork record was lost.

  - **Who is a descendant.** The session's follow graph, which already
    makes a target's followed children targets in the session (#48),
    gets two more sources, so that it knows each traced process's
    creator although a fork record was lost:
    - *The activation record names the creator.* The fork hook writes
      a followed child's `follow_map` entry with a *link*: the
      creator's pid, its exact start (#47) and the bound of the word it
      belongs to. The activation record (#51) of a followed word
      carries the creator's pid and start if the link's bound is the
      word's, else 0. The activation record is never lost while its
      process runs: if the ring has no room the word stays `UNANN`, and
      every record of the process waits behind it (#51). So a process
      that makes any record, a fork included, has shown its creator
      first. The session adds such a process under its creator, and to
      its live set, if it did not know it.
    - *Lineage outlives an exit.* When the graph forgets an exited
      process, its children are linked to its parent, so a promotion
      reaches a grandchild whose parent has gone. Until now the link
      was dropped, and with it the way down.
  - **The link in the kernel.** `follow_map`'s value becomes
    `{u64 word, u64 link_bound, u64 creator_start, u32 creator_pid,
    u32 pad}`, 32 bytes. Only the fork hook's insert of a new element
    writes a link, whole, with `link_bound` its own word's bound, before
    the element can be seen. Every other write changes only the word,
    by compare-and-exchange (#51): an adoption, a re-arm, an exchange on
    an element of an earlier process. The link left in such an element
    is another word's, and its bound, unique, never equals the new
    word's, so the activation reports none. No write of a link goes
    through a looked-up pointer. The activation reads the link before
    its exchange: if the exchange then succeeds, the element held the
    word, and so the link, it read; an element reused in between holds
    another word, and the exchange loses.
  - **The activation record** grows from 40 to 56 bytes:
    `creator_pid` (u32), a pad and `creator_start` (u64), named as in
    the fork record, 0 for a target
    word and for a followed word without its own link (a peer taken
    on, a re-armed word, a stale element). It is not in the trace, and
    no released reader reads it (#51 is not merged yet).
  - **The move of one process: an exact bound.** The session moves a
    followed process with #51's adoption, but with the process's own
    identity as the bound, not a new one: its exact start, from its
    activation record or the exec record's `leader_start`, or, if it
    has not activated yet, its fork record's time, which is the bound
    the fork hook gave it. A pidfd pins the pid, `/proc` shows that
    process (the start's tick, not exiting), the pidfd says it still
    runs, and only then does the kernel write `UNANN(bound)` into its
    `target_map` entry (`IORMESH_OP_ADOPT`, unchanged). No process that
    started after the bound passes it, so an old record can never move
    the pid's next process, also within one clock tick of its start.
    The pidfd only keeps a word from being written for a process that
    has gone. A word written while the process passes its exit hook is
    withdrawn by #51's sweep. The process activates its target word at
    its next event, with one more activation record of the same exact
    start, at which the correlator keeps its state (#51's switch): no
    state is wiped. The session writes no attach event, seeds nothing,
    loads no agent; the late attach only moves the process to the
    targets' room. A word equal to an exact start is unique unless a
    bound or another start has the same nanosecond, as #51 accepts for
    a re-arm.
  - **Which processes move.** Every live process of the graph that is
    a target in the session (hop 0) and has the followed class in the
    kernel: the promoted process itself, its descendants at the moment
    of the promotion, and each one the session learns of later, from a
    fork record or an activation record whose creator is one of them.
    A child forked after its creator moved gets the target class from
    the kernel, and nothing more is done for it. A port's new owner
    keeps its #51 take-on (`moveHolder`); its descendants move as
    above. If `target_map` is full, the descendant stays followed in
    the kernel and a target in the session; one stderr line names the
    first, and the summary counts them. The session does not end for
    that, as it does for the owner itself (#48): the owner decides
    which process the session follows, a descendant does not.
  - **The order (#48, trial fq4).** The class changes, then the
    promotion's record is reserved. Under #51 the class is a word: the
    session's write of `UNANN(bound)` is the change, and the activation
    record is reserved after it, before the exchange to `TRACED`. The
    fork hook reads its creator's class after its own reserve; a
    followed creator whose `target_map` word is `UNANN(b)` by then, with
    its exact start at or before `b`, counts as a target, as the
    creator re-armed by an adoption does since #51's review. So a fork
    record that comes after the promotion's activation record always
    says target, and one before it may say followed, which the session
    takes as a target's child, as its creator is at hop 0 (#48). The
    compare of the start keeps a word written for an earlier process
    of the pid (after its pidfd check, before this one's fork) from
    raising this one's child: that process refuses it at its next
    event.
  - **The followed slot is freed** when the moved process activates
    its target word itself: a gate of the current process
    (`iormesh_gate`: `filter()`, the fork, exec and exit hooks, a
    signal's sender) deletes its `follow_map` entry after the exchange.
    That entry is its own or an earlier process's of its pid, as the
    process holds the pid, so the delete by key takes nothing of
    another process. A gate of another task (`iormesh_gate_task`: the
    activation pass, the seeding, a signal's recipient, a rename) does
    not: the pid can be freed and given to another process while it
    runs, and a delete would take that one's entry. A process activated
    there keeps its slot until it exits (known limit, counted
    nowhere). *As built:* `iormesh_gate_task` answers a `TRACED`
    followed word before it looks at an `UNANN` target word, so the
    activation pass does not activate the moved word of a process
    whose followed word is active; its own next event does, and frees
    the slot. Only a process whose followed word was still `UNANN`
    too can be activated as a target by an iterator and keep its
    slot.
  - **The budget.** A child that a moved process's descendant forks
    before the session has moved that descendant gets the followed
    class, and needs room. If `follow_map` is full, the fork hook
    walks the links before it refuses the child: the creator's link,
    then that ancestor's, at most 8 steps, and if one ancestor's
    `target_map` word is `TRACED(s)` with `s` its link's start, or
    `UNANN(b)` with that start at or before `b`, the child goes into
    `target_map` with its bound, and its record says target. Only this
    rare path walks; the fast paths and every other fork are unchanged.
    A chain broken by an exit, or longer than 8, refuses the child as
    before (`follow_limit`).
  - **The app link.** The exec event of a followed process whose exec
    matches the pattern carries `args.pattern`, the session's pattern
    (an appended optional field, task ze4), and the correlator adds the
    app node and the `incarnation` edge there, as for an attach with a
    pattern. Unlike an attach, the exec keeps the process's fd table
    but for its close-on-exec fds. The rebuild does the same (#3). Only
    the match that makes a followed process a target links it: the
    matching exec of a process that is a target already (a target's
    child) stays unlinked, as before. `schema.Validate` accepts
    `args.pattern` on an exec, so a trace that has one needs a reader
    of this version; older traces have none and rebuild as before.
  - **A target without an exec.** A port's new owner gets no app link:
    a port session names no app (#23), and an owner it did not follow
    gets an `attach` without a pattern too. Its move is not in the
    trace; stderr says it (`following new owner pid N`). Its
    descendants get no link of their own: the `forked` edges tie them
    to it, as for any target's child.
  - **Races, and what decides each.**

    | race | result |
    | --- | --- |
    | the process forks while the session moves it | the record comes before the move's activation record and says followed, so the child moves too; or it says target |
    | a descendant forks before the session moves it | the child is followed until the session moves it (its fork or activation record names the creator); a full `follow_map` walks the links |
    | a descendant's fork record is lost | its activation record names its creator before any record of its own |
    | a descendant whose fork record is lost makes no record at all | the activation pass of a seeding, or the one before a port session ends, activates it |
    | a descendant exits before its move | the pidfd check writes nothing |
    | it exits after the write | the word never activates; the sweep withdraws it |
    | an intermediate process exited before the promotion | the graph linked its children to its parent |
    | a descendant's pid is reused | the bound (its exact start or its fork bound) refuses the stranger, counted |
    | the exec record of the match is old | the bound is the exec's `leader_start`: only that process passes |
    | a word written for an earlier process meets the creator's fork | the fork hook compares the creator's start with it |
    | `target_map` is full | the descendant stays followed in the kernel, named once |
    | an iterator activates the moved word | the slot stays until the exit (known limit) |
    | two promotions reach one descendant | the second finds `UNANN` or `TRACED` with the same start: kept, or one more activation record |

    As in #48 and #51, the orders are shown on x86_64 only.
  - **Cost.** 16 bytes more per activation record, one per traced
    process (#51). `follow_map` grows from 8 to 32 bytes a value,
    8192 x 24 = 192 KiB more, preallocated, only when following. One
    more `target_map` lookup per fork of a followed process (its class
    for good finds `FOLLOWED`, and the hook asks for a moved word), one
    start read only if it finds `UNANN`, one delete per moved process,
    and the walk only when `follow_map` is full. Per moved
    process userspace makes one test run and opens one pidfd.
    *Static slots, not time* (`llvm-objdump -t`, slots = bytes / 8;
    Fedora clang, x86_64): b0a0418's object, built with `mage
    bpfBuild` on 2026-12-03 at 03:16, against the one built at
    01:01 in the worktree of 3f56793, whose C sources b0a0418's
    first parent 0a71516 has unchanged; the orchestrator confirmed
    that worktree clean at 3f56793 and its object built after the
    last C commit. The fork hooks grow from
    1394 to 1687 slots (`tracepoint`, +293) and 1404 to 1711 (PID
    namespace, +307): the promoted creator's lookup and start
    compare, the link and the walk; `iormesh_activate` (`.text`)
    from 318 to 364 (+46): the link in the record and the
    delete of its own followed entry; 729 syscall handlers by 1
    each (the call's third argument, `own`), `execveat`'s enter by
    5 and
    `recvmmsg`'s enter by -3; the exit hook and the signal hook
    by 2; the exec hook, the rename hook, the activation pass and
    the seeding iterator by 1; `iormesh_user_op` by 4. Of 751
    functions, 741 differ. The object's programs hold 355,840
    slots, 1,389 or 0.39 % over 354,451. Nothing was loaded or
    timed for this (task uq4).
  - **Constructions compared** (task oq4's notes):
    - *A kernel walk of the descendants at the move*, from the
      process's children list: forbidden by the identity design, and
      needs `tasklist_lock`. Rejected.
    - *A userspace walk of `/proc`* (`task/*/children`, or every
      process's parent) at the move, with a pidfd and the bound per
      descendant: a child whose parent exited is the reaper's by then,
      so it is missed; forks during the walk need another walk; each
      move reads every process. Rejected: not sound after an exit.
    - *Lazy, in the kernel, at fork:* the child gets its creator's
      current class, and a creator asks its ancestors through the
      links. That costs a walk on every fork of a followed process,
      breaks where an ancestor exited, and moves no process that does
      not fork, whose slot stays taken. Kept only for a full
      `follow_map` (above).
    - *Lazy, in userspace, at each descendant's next record:* a process
      that makes no record keeps its class and slot. It is the part of
      the chosen one that handles later records.
    - *A subtree id per followed root* (the take-on), marked as
      promoted: a promotion's process can be anywhere in the tree,
      not only its root. Rejected.
    - *Chosen:* userspace moves each live descendant it knows, from
      fork records and the activation records' links, at once and as
      later records come, with an exact bound; the kernel gives the
      target class to a promoted creator's new children and frees the
      slot. It needs no walk of the kernel's lists, its knowledge
      survives lost fork records and exits, and its cost is one
      take-on per descendant.
  - **Rejected besides:** a new bound for a move (#51's take-on): a
    process that started within the same clock tick at that pid would
    pass it; deleting the followed entry from userspace (no
    conditional delete, #48) or from an iterator (above); ending the
    session when a descendant cannot move; linking every matching
    exec of a traced process to the app (it changes the graph of
    sessions without following); a link written in place of an
    existing element (a blind write; the bound in the link makes a
    missing link harmless instead).
  - **What changes elsewhere.** #48: its section "A followed process
    that becomes a target" and its known limits for oq4 are settled
    here; `TestKnownLimitPortOwnerOldChild` and
    `TestPatternLostChildKeepsSession` are reversed (the session keeps
    going while 23 runs; the descendants move and have hop 0). #51:
    its kept difference that a matched followed process keeps its
    followed slot is settled here. #23: an exec event can carry
    `args.pattern`.
  - **The orchestrator's answers.** A process an iterator activated
    keeps its followed slot until it exits; no fork pays a lookup to
    free it sooner. A port session runs an activation pass before it
    ends, so a descendant whose fork record was lost and that has made
    no record yet shows itself (its activation record) first. An
    activation record of the target class of a process the session
    does not know (its fork record lost) adds it to the live set, as a
    target: a gap older than oq4, closed here. The walk stops after 8
    steps, and a child it does not place is a counted refusal. The 16
    bytes per activation record are accepted; task uq4 measures.
  - **Tests** (as planned, built in task oq4; listed in
    [testing/sockets/activation.md](../../../testing/sockets/activation.md#promotion-task-oq4-2026-12-03)):
    the reversed two; the graph's lineage after
    an exit; the activation record's link on the real object, in a
    private PID namespace, also for a reused element (fork harness);
    the fork hook's class of a creator moved between its gate and its
    class read (fork harness, with the start compare as the mutation);
    the slot freed by the process's own activation and not by an
    iterator; the move's bound refusing a later process of the pid
    (root, private PID namespace); the walk for a full `follow_map`
    (harness and root; the root test has room for two, not one, as
    the creator and its child must both be followed when the child
    forks); no new take-on and no attach event with a pattern
    (seeding and agent load are not checked apart); `args.pattern`
    on a matched exec in the schema, the
    correlator and the rebuild, and an old trace without it.
