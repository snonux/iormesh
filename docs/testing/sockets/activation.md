# The activation and taking a process on

Part of [Socket edge cases](../sockets.md).

## Activation (task kq4, 2026-12-02)

Decision #51's kernel side, step 5 of its plan. Since then a child of a
traced process gets an `UNANN` word with the fork hook's bound, and the
fork harness and table above check that word, not `TRACED`:

- **The fork hook's C code** (`forkclass_harness_test.go`) now runs
  the whole hook for every case, then the child's first event, with
  the activation simulated (a child that started at 50, bounds from
  101). A word a child has before its hook is bare, as an earlier
  process's left by a skipped exit is: it is re-armed and refused,
  also for a creator outside the namespace (flaw D). A creator older
  than the session's epoch gives `none`, a younger one stays unknown.
  Userspace takes the child on before each of the hook's eight map
  calls in turn; it activates as a target every time. 20 regressions
  must each fail the case named for them, among them a child traced
  at once, no re-arm, a re-arm after the namespace's return, a raise
  without the followed entry's bound and a lost bound that is no
  drop.
- **The decision's table on the real object**
  (`forkrows_root_test.go`): the activation pass settles each child
  before its entries are read. A child whose pid had a bare word is
  refused (`N`), counted, and makes no exit record; a followed
  creator's child with such a target word is refused as a target and
  traced as followed (`NF`).
- **`TestActivationFirst`** (`internal/activation_root_test.go`): the
  children and grandchildren of a target and of a followed process
  each have an activation record before any record of their own, with
  the fork record's class, the fork record's time as its bound, and
  the exit record's start, at or before the bound. Writing `TRACED(0)`
  for the child, the code before #51, fails it: exit records come
  first.
- **`TestActivationRefused`**: a process started after a bound the
  test took is taken on with it; the activation pass finds it blocked
  in `ppoll`, refuses it, counts one refusal and reports it with the
  bound and its start, and its word is `NONE`. The test's worker,
  taken on with a later bound and blocked reading its commands, is
  activated by the same pass. Without the check of the start the
  refusal never comes.
- **`TestActivationOrderRace`**: 20 processes whose two threads close
  fd -1 in a loop are taken on, with the window between the record's
  reserve and the exchange widened (`Config.TestWiden`). No record of
  a process comes before its activation record in any round.
  Exchanging first and reserving after, the order trial kr4 refused,
  fails 20 of 20 rounds.
- **`TestActivationFullRing`**: the reader is held while a spinning
  target fills the ring; it is killed, and a second spinner is taken
  on. A thousand more records are lost and counted while its word
  stays `UNANN` (the leftover room may hold its 40-byte record, which
  the test logs). Once the ring is read, its activation record, with
  its bound and a start at or before it, comes before every record of
  its own, and every loss is a kernel drop. Activating without the
  record when the ring is full (the exchange done anyway) fails it:
  its records come with no activation record.
- **`TestActivationSeedsBlocked`**: a process that accepted one
  connection blocks in `accept4` and is taken on; the seeding's record
  of that connection comes after its activation record, with the same
  start. Without the activation pass it still passes, as the seeding
  iterator activates the process itself; without both, it fails (the
  seed record then comes first).
- **`TestActivationOutsideCreator`** (flaw D): in a private PID
  namespace with the tracer as pid 1, a thread of the test outside it
  enters the namespace for its children and forks a child at a pid
  with a bare `TRACED` word (clone3's `set_tid`, only there). The fork
  hook makes no record for that creator but re-arms the word first,
  so the activation pass refuses the child: entries `N-`, one
  refusal. Re-arming after the creator's return gives `T-` and no
  refusal: the stranger traced.
- **`TestActivationBySignal`** (review K-NB3): a traced worker, blocked
  reading its commands with only the signal family attached, is taken
  on again (its word `UNANN`). A signal to a pinned thread activates it,
  its activation record before the signal record; that thread's rename
  does the same. Another thread's record between the two makes an
  attempt inconclusive (up to 5 tries), the pinned one's fails (os4).
  The hooks that read only `TRACED` words lost both records.
  The fork harness (`internal/generate`) covers the kernel's other
  review items: a creator taken on again between the fork hook's gate
  and its class read, an unreported exec's withdrawal, and an element
  reused between a lookup and an exchange, with mutations for a blind
  write, the old pointer after a lost exchange and bounds from plain
  clock reads; `wordreuse_harness_test.go` (os4) every other writer's.
- `TestForkOrderObject` lets subprograms, the activation, look up the
  maps of the classes and reserve their own records, but no
  subprogram may insert or delete. *Superseded by oq4:* one delete on
  `follow_map` is allowed now (see
  [Promotion](#promotion-task-oq4-2026-12-03)).

## Taking a running process on (task kq4, step 6)

`internal/adoption_root_test.go`: each test runs in a private PID
namespace of its own (pid 1 a worker, the tracer its child), which it
checks is not the host's before it forces a pid with clone3's
`set_tid`; it traces only the processes it starts there.

- **`TestAdoptStranger`** (flaw A): `TakeOn`'s identity check is where
  the test kills and reaps the process and forks a stranger at its pid,
  before the bound. The pidfd check after the bound sees the first one
  gone: nothing is written (`--`). Writing the word before that check
  traces the stranger (`T-`).
- **`TestAdoptZombie`**: a zombie keeps its pid and `/proc` identity,
  but its exit hook ran; its pidfd says it ended, so nothing is
  written. The same mutation leaves `U-`, a word nothing removes.
- **`TestAdoptSkippedExit`**: a word whose bound an earlier process of
  the pid passed, written after that one's exit (as a skipped exit
  hook leaves it), as a target and as followed: the stranger at the pid
  is refused once and withdrawn (`N-`, `-N`).
- **`TestAdoptSharedBound`**: a stale target word, then the stranger
  taken on as followed: the target word refuses it and it is traced as
  followed (`NF`, a followed activation record). Raising the target
  word with the followed adoption's bound (one bound for both) makes it
  a target (`TU`).
- **`TestAdoptRaise`**: a stale followed word, and a creator younger
  than the session forks a stranger there: the raise keeps the word's
  own bound and the stranger is refused. Raising with a fresh bound
  traces it (`T-`).
- **`TestAdoptStartGone`**: a start target that is a zombie at load is
  not taken on (`StartTarget` false) and leaves no entry; a live one is
  activated (`T-`). The bare `TRACED(0)` word of before #51 stays
  behind (`N-`: the next process's fork hook re-arms and refuses it).
- **`TestAdoptExactVerdict`** (flaw B): P execs and is killed before
  its verdict; Q gets the pid and execs. The verdict on P's exec leaves
  Q's pending word (`P-`); Q's own adopts Q (`T-`). A verdict on any
  pending word (both the Go check and the kernel's exchange loosened)
  makes Q's word `UNANN` with P's time: Q is refused and its own
  verdict finds nothing (`U-`, then `N-`). `TestVerdictExact`
  (`internal/bpf`) and `TestActExactVerdict` (`internal/cli`) check the
  same in the store and the session.
- **`TestWatchKeepsTakenOn`**: a process taken on execs while the ring
  is full, so its activation is lost at the exec. The watch keeps its
  `UNANN` word. The old watch (`BPF_ANY`) wrote `PENDING` over it and,
  as the exec record had no room either, removed it: the process was
  never traced. `TestPendingOnFollowed` now matches with a real bound
  as the exec's time, and the followed entry stays (`UF`, then `TF`).
- **`TestAdoptStaleExec`** (task ut4): the end state of an adoption
  that raced the exit hook, built by hand as the race cannot be
  timed: an `UNANN` word of a gone process and no hint bit. A new
  process at the pid that execs must be reported and its entry
  `PENDING` (`P-`); the exec watch used to take the word for live
  and hide the exec. The watch sets the pid's hint bit, and the new
  process's exit removes the entry and clears the bit again. Since
  task qu4 no race leaves that state; the test keeps the watch's
  guard. el9 (5.14): passed ([el9.md](../el9.md), the 2026-12-06
  table), and with qu4's two checks on 2026-12-08
  ([review-fixes.md](../el9/review-fixes.md)).
- **`TestAdoptExitRace`** (task qu4, ut4's review): the race itself.
  The exit hook dropped a pid's entries and then cleared its hint
  bit; an adoption between the two left an element without its bit,
  which no exit looks for: the sweep made it `NONE`, and it stayed
  out of `follow_map`'s budget. 400 rounds: a followed process exits
  while adoptions of its pid run in a loop that stops at the first
  one that inserts; then the sweep runs, and the pid's next process,
  which nothing takes on, lives and exits. No element may be left
  (`--`). Before the fix (the hook drops again after its clear, the
  adoption sets the bit again after its write) the laptop (7.3)
  failed 10 runs of 10, first at round 1 to 75 (median 6): `-N`
  left, the raced exit's `-U` behind a clear bit. The orders a
  kernel cannot be made to take are in the hint harness
  (`TestTargetHintScenarios`: every order of the two's steps, and
  each half of the fix removed must fail). el9 (5.14), with the fix:
  11 runs of 11 pass ([review-fixes.md](../el9/review-fixes.md)).
- **`TestAdoptDismiss`** (task wt4): a dismissal of an older exec
  leaves a later exec's `PENDING` word (`P-`); the dismissal of the
  exec's own makes it `NONE` (`N-`) in the kernel. It used to take
  the entry out and put it back, losing the records made meanwhile
  and risking a newcomer's entry; the entry was deleted (`--`).
  el9 (5.14): passed ([el9.md](../el9.md), the 2026-12-06 table).
  The other words a dismissal must leave (the exec's own once
  adopted or traced, no entry) are in the word harness
  (`TestWordReuseScenarios`, "dismiss, …"; task tu4).
- **`TestDismissedExecsHold`** (task tu4, wt4's review): what the
  `NONE` word costs. 24 processes exec once each, are dismissed and
  live on: `target_map` holds 24 elements, all `NONE`, no drop, and
  a matching exec after them is adopted; their exits free all 24.
  With `IORMESH_DISMISS_HELD=16500` (not in the gate; about 30 s
  and 16500 `sleep` processes) it measures the full map: 16384
  `NONE` elements (`target_map`'s `max_entries`; task tu4 noted
  1443328 bytes of memlock, which the test does not read), 117
  drops (116 execs without room and the matching one),
  the matching exec not adopted, and no element left after the
  exits. Laptop (7.3), 2026-12-07; the same numbers on el9 (5.14)
  and again on the laptop, 2026-12-08, the test's line read on both
  ([review-fixes.md](../el9/review-fixes.md)).
- **`TestAdoptSweep`** (flaw C): three words that never activated. The
  one whose pid has no process and the one whose process started after
  the bound (forked after the boot clock passed the next `/proc` tick)
  are withdrawn by exchange (`N-`, `-N`) and counted (2); the one whose
  process started before the bound and blocks is left (`U-`) and the
  activation pass activates it (`T-`); with an age of an hour nothing
  is withdrawn. A delete instead of the exchange leaves `--` and no
  count; a sweep that does not ask `/proc` withdraws the waiting one
  too. `TestSessionSweeps` (`internal/cli`): one sweep per
  `bpf.SweepAge` (10 s), from the loop's poll.
- **`TestAdoptSweepTimeNS`** (#68, task xt4): the same sweep in
  `unshare -T --boottime=3600`. Without the conversion of
  `internal/boottime` all three words are withdrawn (`N- -N N- N-`,
  3 young), the live waiting process's too. Passed on el9 (5.14,
  [el9 checks](../el9.md)).
- **`TestTimeNSOwnOffset`** (#68, task su4; no BPF object): the
  offset `internal/boottime` learns is the one of the namespace the
  tracer's clocks are in. Three sides, this test binary again: forked
  into a namespace an hour ahead (`unshare -T --boottime=3600
  --fork`); in the init namespace after its own `unshare(2)`, its
  children's namespace an hour ahead (what an exec without a fork
  leaves before Linux 6.2; offset 0, though its `timens_offsets`
  shows the hour); and in the first namespace with the children's two
  hours ahead (the hour, read from another process's file). Each side
  also checks that its own start from `ProcFS.Stat` is before
  `boottime.Now`, that `agentspool.FindMapped` gets past its "is it
  that process" check for that start (`ErrNoMappedRing`, not
  `ErrGone`) and that `correlate.MonoOffset` is the test's own of the
  init namespace. Before the fix the laptop (7.3) failed all three:
  offset 3600 s instead of 0, 7200 s instead of 3600 s, the lookup
  `not the process traced`, boot − mono an hour more. The fake-tree
  cases are `TestLearn` (`internal/boottime`),
  `TestFindMappedTimeNS` (`internal/agentspool`) and
  `TestMonoOffsetRaw` (`internal/correlate`). On el9 (5.14) the test
  passes, 11 runs of 11; but that an exec leaves the two namespaces
  apart is upstream 5.14's source; on Rocky 9.9's kernel an exec
  joins them ([review-fixes.md](../el9/review-fixes.md), the probe).
- **The session** (`internal/cli`): the fake tracer's `TakeOn` keeps
  the real order (identity, bound, pidfd check, word). A failed take-on
  removes nothing (`TestFailedAdoptionKeepsFollowedChild`,
  `TestStartScanDropsVanished`, `TestPortOwnerGone`,
  `TestPortOwnerNotMoved`; an undo put back fails all four). A start
  target the tracer did not take on is not counted
  (`TestActStartTargetAdopted`). Without exact starts no peer and no
  port owner is taken on, with one line each (`TestNoStartsNoPeer`,
  `TestNoStartsNoOwner`; each fails without its check).
- **The switch** (step 7, `internal/cli/actorder_test.go`): #46's
  sequences with the kernel's records, each test naming its deciding
  fact (#51's table); a kept fork, a stamp table that cannot place
  exits, sockets placed without their stamp, no raise, no hold, no
  settle at other records and no switch each fail one of them.
  `TestRebuiltGraphIsTheCorrelators` (`internal/correlate`) covers a
  kept fork record, a switch and a replaced creator's late fork.

**Costs** (step 8, against af0fa4d's object, `llvm-objdump -t`, slots =
bytes / 8; Fedora clang, x86_64): every syscall handler grows by 41 to
59 slots (the gate's `UNANN` compare and the call into the
non-inlined `iormesh_activate`, 318 slots, once in `.text`); the fork
hooks by 355 and 375, the exec hook by 351, the exit hook by 42, the
seeding iterator by 64; new are `iormesh_user_op` (894) and the
activation pass (169). The object's programs hold 354,169 slots, 12.0%
over 316,179. In the ring, a traced process adds one 40-byte
activation record (a fork record is 64), one more per take-on that
re-arms it, and a refusal record per refusal; `TestActivationFirst`
counts one per child. Nothing is timed (task uq4).

el9 x86_64 is tested since task vq4: the full root BPF and
integration gates pass there, so the load (BTF fields, `BPF_CMPXCHG`,
`BPF_XCHG`, the fetching atomics, a non-inlined subprogram in a
tail-called handler), the preallocated elements' reuse under the root
tests' pid reuse and the clocksource check (`kvm-clock`) work on
5.14 ([el9](../el9.md#following-on-el9-task-vq4-2026-12-04)). arm64
is not tested yet, and no arm64 machine was available to vq4: after
its BTF fixture (task ks4), the compare-and-exchange probe, and
whether a record can come before its process's activation record
(`TestActivationOrderRace`).

## Promotion (task oq4, 2026-12-03)

Decision #52: a followed process that becomes a target takes its
descendants along. The tests were written red first, step by step, as
task oq4's notes record; the fork harness's mutations are part of its
test and run every time.

- **The fork hook's C code** (`forkclass_harness_test.go`): a followed
  child's link names its creator in the activation record (`link: new
  element`, 100 at 45) and names none for an element there before,
  whose link is another word's (`link: element there before`, 0 0);
  caught are a link reported without its bound check, a link written
  in place, and no link. Userspace promotes a followed creator before
  each of the hook's map calls up to its look at the creator's target
  word after the reserve (mode 5): the child is a target. A word an
  earlier process of the creator's pid was given, before this one's
  start (mode 6), raises nothing. Caught: a promoted creator that stays
  followed, and one without the start compare. With `follow_map` full,
  a chain of links of 1 or 8 steps to a target places the child in
  `target_map` (mode 7); 9 steps, or an ancestor whose target word is
  another process's (mode 8), refuse it, counted. Caught: no walk, a
  walk of 9, a walk without the start compare. Review round 1 (K1):
  after the promotion before map call 3, another thread of the creator
  activates its word and deletes its followed element before the
  promoted look (mode 9): the child is a target, with room and with
  `follow_map` full (it was followed, or refused); promoted before
  call 6 and activated before call 8, the walk finds the creator's own
  word; since task ps4 that creator's followed element has a link of its
  own to a target (mode 13), so the case passes without the own word
  only if the element is still there (checked by keeping it: the
  mutation then went uncaught). An exited ancestor's pid with a later
  target's `UNANN` word (mode 10) refuses the child; a running
  promoted ancestor whose followed word is still `TRACED` (mode 11)
  places it. Caught: a
  promoted creator only while `UNANN`, a walk without the creator's own
  word, a walk without the ancestor's followed word. Task ps4: that
  running ancestor activates its own word, and deletes its followed
  element, after the walk read the word `UNANN` and before it looks at
  the followed element (mode 12): the child is placed (it was refused,
  counted). Caught: a walk without the second read of that word.
- **`TestAdoptLink`** (`internal/adoption_root_test.go`, private PID
  namespace, pid 1 the followed creator): the child's activation record
  names pid 1 with the fork record's creator start; taken on again
  (re-armed), its next activation record names none.
- **`TestAdoptPromote`** (same file): p, a followed child of pid 1,
  exits and q gets its pid. `Promote` with p's fork bound is written,
  but q started after it: q refuses the word (`NF`, one refusal) and
  stays followed. `Promote` with q's own fork bound moves q: its exit
  record says target. A new bound, as a take-on takes, moved q the
  first time (the mutation).
- **`TestPromotedFreesSlot`** (`internal/forkclass_root_test.go`, room
  for two followed): a, taken on as followed and then as a target, is
  activated by the activation pass, an iterator, and keeps its followed
  room (`TU`, the known limit); b's own fork activates its target word
  and frees its room (`T-`), which a third process gets; a fourth finds
  none. Deleting also on the iterator path fails it (a `T-`).
  `TestPendingOnFollowed` now expects `T-` after the match (`TF` under
  #51).
- **`TestFollowWalk`** (same file, room for two followed, as the
  creator and its child must both be followed when the child forks): p
  is taken on as a target, its followed child d is not moved, and d's
  child e goes into `target_map` by the walk: its fork and exit records
  say target, and nothing is refused.
- `TestForkOrderObject` (`internal/forkorder_test.go`) now allows one
  delete in the subprograms, on `follow_map` only (a process's own
  entry once it activated a target word), and still no insert.
- **The session** (`internal/cli/promotion_test.go`, with fakes):
  `TestPatternMatchPromotes` reverses jq4's
  `TestPatternLostChildKeepsSession`: the matched 20 moves with the
  exec's `leader_start`, 21 (fork record lost) moves once its
  activation record names 20, and 22 with its fork bound; none has an
  unknown hop, there is no new take-on, and one exec event carries
  `args.pattern`, no attach. Ignoring the activation record's link
  left 21 and 22 untraced (the mutation).
  `TestPortOwnerOldChildKeepsSession` reverses
  `TestKnownLimitPortOwnerOldChild`: the session goes on while 23, a
  descendant of a child the owner forked before its move, runs, and
  its grace starts at the activation pass after the last target.
  `TestPromotionGoneDescendant`: a descendant that exited is not
  moved; one that finds `target_map` full is named once and counted
  (`descendants not moved to the targets 1`), and the session goes on.
  `TestPortPassBeforeEnd`: one activation pass before a port session
  ends. `TestUnknownTargetJoinsLive`: a target-class activation record
  of an unknown process adds it to the live set. `lostfork_test.go` is
  gone. `TestFollowLimitPattern` no longer expects the message to say
  that refused children can be a matched process's.
  `TestFollowGraphForgetKeepsLineage`: a forgotten process's children
  are linked to its parent. Review round 1: `TestStaleExecMovesNothing`
  (U1): a matching exec record of an exited process at pid 20 neither
  moves 20's next process nor its child, nor links it to the app (it
  moved both); `TestRefusedTargetWordOfFollowedTarget`: a target in
  the session that the kernel still follows stays live after a refused
  target word until its followed activation (it left at once);
  `TestUnknownTargetJoinsLiveNoFollow`: the same as
  `TestUnknownTargetJoinsLive` without following (an activation
  without `setLive` fails both). The `follow_limit` texts say
  "refused" (`TestFollowLimitNamed`). Task ps4:
  `TestStaleExecNoStartMovesNothing`: the same record without a start,
  made before the live process's start, moves nothing (it moved 21;
  caught: such a record taken as the live process's);
  `TestStaleExecSameTickMovesNothing`: an exec record within the live
  process's tick whose exact start the correlator knows to be an
  earlier process's moves nothing (it moved 20; caught: the tick alone).
- **`args.pattern` on the matched exec**: `TestPatternOnMatchedExec`
  (`internal/schema`), `TestExecPatternLinksApp` (`internal/correlate`)
  and `TestRebuildMatchedExec` (`internal/federate`), which also
  rebuilds a trace without it.

**Static cost** against 3f56793's object: in
[#52](../../decisions/decided/following/promotion.md)'s cost entry
(fork hooks +341 and +352 slots, `iormesh_activate` +46, the syscall
handlers +1 each, the object 0.46 % larger, after review round 1).
The activation record
grows from 40 to 56 bytes. Nothing is timed (task uq4).

Not tested: a promotion on el9 or arm64; a real session, with the real
tracer, that moves descendants forked before the promotion (the
session's tests use fakes; the root tests call `Promote` and `TakeOn`
themselves).

## Lost fork records (task pq4, 2026-12-03)

Decision #57: before a PID or port session ends it runs the activation
pass, a mark and a look at the kernel's maps. Logs `bin/pq4-01` to
`pq4-06` of the task's worktree; Fedora 7.3.4, x86_64.

- **The kernel** (`internal/lostfork_root_test.go`,
  `TestLostForkFound`): the reader held (`Config.Buffer` 1) and a
  flooding target fill the ring; the worker, activated first, forks a
  child that waits in ppoll. Nothing of the child comes before a mark
  once the flood ends, the lost records grew, and `Tracer.Words` shows
  its `UNANN` target word; the activation pass then puts its activation
  record (target class, its exact start at or before the word's bound)
  before a mark asked after the pass, and the word is `TRACED` with that
  start. Red: it did not compile without `Words`. Caught: `Words` without
  `UNANN` words; a pass that does nothing (the worker itself then stays
  `UNANN` and its child gets no entry, so it fails at the first check).
  Three runs with `TestActivationFullRing` and `TestAdoptSweep` (the
  sweep reads the same walk now): 9 of 9.
- **The session** (`internal/cli/endcheck_test.go`, fakes): a lost
  fork's child found by the pass keeps a PID session going (red: it
  ended at once, with no pass); the verdict waits for the mark; an
  unknown `UNANN` word begins up to three rounds, then is named once
  and counted; a stale `TRACED` word, a stranger's `UNANN` word and a
  word without a process end the session after one round, unnamed; a
  mark that never comes is a cut-off; a process waiting after a
  refusal with no word it passes leaves the live set (red: no check
  ran while it was live), one with a word stays; a port session that
  does not follow runs the check; a target that joins and exits
  between two looks begins the check again, a followed process's
  forks do not (`TestEndCheckIgnoresFollowedForks`, found by
  `TestFollowLocalDrainSwitch` timing out in the final checks); a
  round takes the first mark asked after its pass, by anyone, and the
  bound holds without one (`TestEndCheckSharesMark`,
  `TestEndCheckBoundWithoutMark`: the same test timed out again in the
  full `TestFollowLocal*` run, as the following's own marks starved the
  check's);
  `finish` names and counts
  what the maps still hold (`TestFinishNamesUnknown`). Eight mutations,
  one at a time, each caught; the last (no new check after a new live
  process) only once `TestEndCheckAgainAfterNewTarget` was added. The
  helpers that call `ended` hand the check's marks in at once
  (`mustEnded`), and `TestDrainRevealsTarget` counts the drain's marks
  apart from the check's: a child that ends lets its own mark
  (`checkPast`) go before the drain's, one more.
- **End to end** (`integrationtests/lostfork_test.go`, root): the
  test-only `IORMESH_TEST_LOSE_FORKS` drops every fork record of a new
  process in the reader and counts it as lost. `TestLostForkKeepsSession`:
  edgepeer's `lost-fork` forks a child that waits in ppoll and exits;
  the session goes on while the child runs, says so, counts it, and
  ends as `targets_exited` once the test kills it, with a `drop` in the
  trace. Red with the check's verdict ignored for PID sessions: the
  tracer ended while the child ran. `TestLostForkBriefEnds`: a child
  that exits at once lets the session end within seconds. 3 runs of
  each: 6 of 6.

Not tested: el9 and arm64; a real full ring at the moment of a real
session's end (the root test holds the reader itself; the session's
test forces the loss in the reader).
