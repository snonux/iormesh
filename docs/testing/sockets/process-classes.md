# Classes of processes

Part of [Socket edge cases](../sockets.md).

## Classes of processes (task jq4, 2026-12-01)

These kinds of tests cover decision #48:

- **The fork hook's C code**, compiled for the host with simulated
  maps (`internal/generate/forkclass_harness_test.go`): every row of
  the decision's table, full maps, and a child that has an entry.
  In one case, a followed creator's child, userspace makes the child
  a target before each of the hook's map calls in turn. In another,
  it does so before the first or second map call of the class lookup
  and of `filter()`'s test, which then need their second look in
  `target_map`. The whole hook also runs with a full ring buffer, so
  its reserve fails: the child still gets its entry, with one drop if
  a record was due and none if not. Each of 16 regressions must fail
  the case named for it. One of them is a hook that returns when the
  reserve fails, before the class and the insert. The harness of the
  hint bits does the same for two threads that exit at once: one
  thread's exit runs before each map call of the other, for an entry
  in either map or in both, and both clears come after both checks.
  Two setters of one bit (a fork hook and userspace's test-run op)
  both check before either writes. No neighbour's bit is lost, and
  the plain add of the code before decision #51 is the mutation each
  of them catches. Other interleavings are not covered.
- **The order in the fork hook**: `TestForkClassOrder` checks it in
  the source. `TestForkOrderObject` (`internal/forkorder_test.go`)
  walks every path of both compiled handlers: each insert of a child
  comes after a reserve and a later class lookup, and before the
  submit. It does not see whose class a lookup is for. Neither test
  races a promotion; since oq4 the fork harness does (decision #52,
  [Promotion](activation.md#promotion-task-oq4-2026-12-03)).
- **The real object, with ordinary forks** on the host
  (`internal/forkclass_root_test.go`): bash targets and followed
  processes fork children with `fork` that exec. The fork and exit
  records have the child's class, also after its exec. With room for
  one child, 20 followed children that run one after the other are
  all traced. A refused child is counted, and targets still have
  room. A followed process that becomes a target frees its room. If
  `target_map` is full, it stays followed, and so do its new children
  (`TestFullTargetMapKeepsFollowed`).
- **The real object, with other forks**, on the host and, with the
  other fork handler, in a private PID namespace
  (`checkForkKinds`, `internal/forkkinds_root_test.go`), for a target
  and a followed process: `clone3` from the leader and from another
  thread, each with a grandchild, `vfork` with an exec, an exec of
  the process itself and a fork after it, and its new threads. The
  record shows `vfork` by its clone flags, but not `clone3`, which
  the test process calls itself.
- **The decision's table on the real object**
  (`internal/forkrows_root_test.go`), only in that namespace, with
  the tracer, its loader and every process in it: `clone3` gives the
  child a pid (`set_tid`) that has an entry already. 32 forks cover
  the creator's and the child's entries, pid 1 as the creator, and a
  full `target_map`. Each checks both maps, the hint bit, the drop
  counter and the fork and exit records. As the loader cannot make
  `target_map` smaller, entries of pids that cannot exist fill it at
  its real size. Entries of an earlier process are put there by the
  test. No pid was reused after a skipped exit. The command in the
  namespace has a time limit and ends with the test. Afterwards the
  namespace's pid 1 must have ended, which it does only after all its
  other processes. `TestPidNSLimit` checks this for a command that is
  killed at its limit, with a child that ignores signals.
- **Others on the real object** (`internal/forkkinds_root_test.go`,
  on the host): with room for none or one of a followed process's
  child and grandchild, the first one without room is counted. The
  child of a refused child is not counted. A pending entry on a
  followed process (put there by the test), dismissed and matched.
  200 processes with 32 threads each, half of them followed, exit
  while up to seven others run: afterwards both maps have just the
  two parents, and the hint bitmap just their bits. Two threads
  that both take their process for dead cannot be forced, and cannot
  happen on a kernel with the tracepoint's `group_dead`, as on the
  host here.
- **The session**, with fake records (`internal/cli`,
  `kernelclass_test.go`). `TestFollowLimitSummary` checks the last
  line of a session (`followlimit_test.go`). `portowner_test.go` and
  `TestFollowPortRestart` have a followed process that becomes its
  port's new owner: it is added as a target, and what following it
  has done is not repeated. Its children are targets and linked to
  it, whether their records say followed or target
  (`TestPortOwnerChildren`). It also exits before and after the
  insert, the insert or the undo fails, and its pid is reused. If its
  child's fork record is lost, its grandchild is still a target and
  keeps the session going. The test gives that fork record the class
  that the owner's entry has in the fake tracer. `lostfork_test.go`
  had a lost fork record in the two cases that were open until oq4,
  with `TestKnownLimitPortOwnerOldChild` as a *known limit*. oq4
  replaced it with `promotion_test.go`, which reverses both
  ([Promotion](activation.md#promotion-task-oq4-2026-12-03)).
- **Real sessions with the real tracer** and room for one followed
  process, which a Go variable gives these tests only. `mage
  bpfRootTest` runs them in a test binary of their own, the one of
  `./internal/cli` (`gatecmd.RootCLITests`):
  - `TestFollowLimitRealCounter`: the kernel's count of three refused
    children reaches the message and the summary. The test puts the
    followed process there itself.
  - `TestPortOwnerBudget`, in a network namespace of its own: the
    session follows the client of a port's owner, which takes all the
    room. The owner exits, the client takes the port, and the session
    makes it the new owner. The child it then forks is a target, and
    none is refused.
  - `TestFollowSeededBeforeLine` (decision #45), in such a namespace
    too: the session cannot go on while it writes the line about the
    followed client. The client exits in that time, so only a seeding
    before the line can have made the snapshot of its socket that
    must be in the trace. No pause is involved. With fakes,
    `internal/cli`'s `followseed_test.go` checks the order of insert,
    agent schedule, seeding and line, also with several peers, with
    a seeding that fails, and with a peer that exits at each step.
    Its `TestPortOwner*` tests check the same for a port's new
    owners (task 4s4), and an error that ends the session at the
    take-on, also in a session that does not follow; and that a
    followed peer that becomes the owner gets its owner line after
    its peer line's seeding, whether that is queued or running
    (task 7t4).
- **End to end** (`TestFollowLocalSessionEnd`): a followed server
  forks a child per connection. One that still serves a connection
  is traced and does not keep the session going when its only target
  ends. The hop was shown only for another child, which had exited:
  the peer it had connected to is at hop 2, so the child had the
  server's hop, 1.

**Static cost** (read from the source, not time): what `filter()`
looks up for one syscall record. A hint check reads the kernel's
bitmap, and userspace's only if the kernel's bit is clear.

| process | not following | following |
| --- | --- | --- |
| no hint bit | hint only | hint only |
| target | `target_map` | `target_map` |
| followed | – | `target_map`, `follow_map` |
| hint bit without an entry, or pending | `target_map` | `target_map`, `follow_map`, `target_map` |

The compiled object has 316179 instruction slots (8 bytes each)
against 297615 at 7606bfe, 6.2 % more, in 748 functions each. Of
those, 738 differ, by 25 on average. Most gained one `target_map`
and one `follow_map` lookup and no hint check: the inlined
`filter()` test. The fork handlers grew from 391 to 980 (host) and
403 to 1013 (PID namespace), the exit handler from 434 to 556 and
the exec handler from 833 to 865. The two dispatchers show no change.

**Not following** (`IORMESH_FOLLOWED` 0): in six loaded programs
(openat's two, read's enter, and the host's fork, exit and exec
handlers), bpftool's dump of the translated code has no reference to
`follow_map`. With following it has one to 13 of them, and 18 to 532
more slots. That was a one-off test on this host, and no other
program was looked at. The object and its maps differ from 7606bfe
also without following:

- each exit record of a traced thread costs one more hint check and
  `target_map` lookup, for its class. Bits 8 to 15 of fork and exit
  records are set;
- the fork hook looks up a traced creator once more for a new process
  and twice more for a new thread. A new thread of an untraced
  process costs one more hint check. The record is reserved before it
  is known to be due, and may be discarded;
- `follow_map` with one entry and `follow_refused_map` exist, and the
  object is 557312 bytes larger, with its debug info.

Translated sizes and load times were not compared with 7606bfe, as
this loader cannot load its object. Opening a tracer took 1.8 s twice
without following, and 1.9 s and 1.5 s with it. That includes
attaching, and four values say nothing more.

stderr names refused children (`follow_limit`) at the session's
regular look at the losses. A first refusal after the last look is
only in the summary.

Not tested: the limit itself, 8192, which no test reaches in a real
session; a skipped fork or exit hook; weakly ordered CPUs; and el9. A
promotion with its descendants is tested since oq4
([Promotion](activation.md#promotion-task-oq4-2026-12-03)).

## The drain switch (task nq4, 2026-12-03)

Decision #53: at a session's end one kernel switch stops every
followed process, behind a grace period, before the mark. Run on the
Fedora laptop (7.3.4) only; logs `bin/nq4-01` to `nq4-06` of the task's
worktree.

- **Kernel source.** Upstream v5.14's `kernel/bpf/syscall.c`: an
  update of an `ARRAY_OF_MAPS` calls `maybe_wait_bpf_programs`, which
  waits with `synchronize_rcu()`. el9's source was not read.
- **Root** (`internal/drainswitch_root_test.go`):
  `TestDrainSwitchStopsFollowed` (a followed bash forks a child without
  pause; after the mark asked for once `StopFollowed` returned, only
  the target's records come, the followed process runs on and keeps
  its entry; again with the fork hook's window widened),
  `TestDrainSwitchKeepsMove` (a process moving to the targets at the
  switch activates as a target, its child a target's),
  `TestDrainSwitchNoActivation` (a followed word taken on before the
  switch neither activates nor is refused; a followed take-on after it
  is `AdoptStopped` and writes nothing). Red first, with the switch
  set but read nowhere: 165,385 and 158,835 records of followed
  processes after the mark, and a followed word activated. Two test
  bugs found while making it green: the reader can deliver records
  placed after a mark ahead of it, so the target is poked only once
  the mark has come; and a fork record left unread in a batch made its
  child look like a stranger.
- **Fork harness** (`forkclass_harness_test.go`, mode 14): the switch
  set before each of a followed creator's map calls; no record says
  followed or unknown with a followed entry once a read saw it, a run
  that saw it at the gate reserves nothing, a target creator is
  unchanged. Caught: the gate, the inheritance and the live test each
  ignoring the switch.
- **Not caught:** removing the barrier passed the widened root test 5
  of 5 times; no test forces a program between its look at the switch
  and its reserve while the switch flips.
- **Session** (`followdrain_test.go`): four tests, each caught by a
  mutation that puts the old behaviour back (log `nq4-04`):
  `TestStopDrainTakesNothingOn` (a verdict during the drain: before #53
  a stop drain adopted a matching exec), `TestStopDrainSwitch` (no
  switch in the drain after a stop), `TestDrainSwitch` (no switch in
  part 2) and `TestDrainSwitchFails` (a failed switch not reported).
  `TestDrainUnfollowed` also checks that a session that does not follow
  sets no switch; that check has no old behaviour to revert to, as
  there was no switch before #53. Review round 1:
  `TestStopDrainPromotesNothing` (a matching exec, and a followed
  child's activation record, during the drain after a stop) was red on
  38f1c72, `moved [{20 10000003}], want []`, and each of its two guards
  removed alone fails it (log `nq4-09`). Task qs4:
  `TestQuietDrainPromotesNothing` is the same for the drain after the
  targets exited: the late activation record of a raised target's
  followed child moves nothing. It passed when written, as the guard
  existed; without the guard in `promoteDue` it fails with
  `moved [{21 10000005}], want []`, as does `drainQuiet` not setting
  `draining` (which `TestStopDrainPromotesNothing` does not notice).
  No log of these two mutation runs is kept: qs4's logs (`qs4-01` to
  `qs4-07`) hold only runs without a mutation (task wq4).
- **End to end** (`TestFollowLocalDrainSwitch`): the target exits with
  eight connections while a followed server forks without pause; the
  session ends `targets_exited` within 15 s, without a cut-off. It
  is an acceptance test, not red evidence: it likely passes without
  the switch too.
- **Cost:** static slots in #53's entry. Nothing timed (uq4).

## The seeding per round (task mq4, 2026-12-03)

Decision #54: one seeding for every process a round of the trace loop
took on, on a goroutine beside the loop. The cost of one pass is in
[Socket snapshots](snapshots.md). Logs `bin/mq4-*` of the task's
worktree.

- **Red first** on 45c2db3 (`internal/cli/seedround_test.go`, log
  `mq4-02`): `TestFollowSeedsOncePerBatch` (one batch of records takes
  three peers on through connections whose ends are traced: 3
  seedings, want 1), `TestPortSeedsOncePerRound` (three new owners of
  the port in one look: seedings `[0 1 2 3]`, want `[0 3]`) and
  `TestSeedingBesideLoop` (while a seeding is held, the loop polled no
  loss counter in 2 s). The three run the real trace loop on the fake
  tracer.
- **Added with the code:** `TestSeedingWaitsAndShares` (two rounds
  that end while a pass runs share the next one; each line comes after
  a pass that began after its take-on), `TestSeedingBeforeSwitch`
  (the drain switch comes after the waiting seeding) and
  `TestSeedingBeforeClose` (the session's end waits for a running
  pass before the tracer closes).
- **Mutations, each caught** (log `mq4-03`): a seeding started at each
  take-on; the pass on the loop; no start of the waiting pass when the
  running one ends; no wait before the switch; no wait at the end; the
  lines printed at the take-on; no result read in the loop; no round's
  end in the loop. Task qs4: the round's end in
  `TestSeedingWaitsAndShares` and `TestSeedingBeforeClose` fails after
  2 s if it waits (`endRoundWithin`), so the pass on the loop fails
  them within 2 s, `the round's end waits for the seeding; it must only
  start one`, not at the go test timeout; `TestPortSeedsOncePerRound`
  flushes the seeding before it reads the passes.
- **Not caught by a test:** the lock around the iterator attach
  (`bpf.Tracer.runIter`), which only two attaches at once on a real
  tracer could show; the result read and the round's end in
  `drainQuiet`; the second form after an error that ends a round.
  `followseed_test.go` and `TestFollowSeededBeforeLine` (root) keep
  the order of insert, seeding and line.

## Claims between sessions (task qq4, 2026-12-03)

Decision #55. Every root test here uses a lock file of its own
(`IORMESH_TEST_FOLLOW_LOCK`), never `/run/iormesh`.

- **Unit, `internal/claims`** on a fake `/proc` and `bpf(2)`: the lock
  file refused when planted or writable by others, one holder at a
  time; a target and a followed process claimed, a withdrawn word
  only for the same build; the one-round wait for a claimed parent,
  by incarnation; maps without BTF ignored; holders, the scanner's own
  descriptors excluded; the lock's domain; PID namespaces at depth 1
  and nested; a tracer gone. Mutations, each caught: no BTF check, no
  namespace check, the scanner's descriptors as holders, no parent
  rule, no domain check.
- **Unit, `internal/cli`** with a fake claimer: a claimed peer named
  and not taken, the others of the round taken; a failed look takes
  nobody, says so once and once again when it works; a failed answer
  holds back the round; a busy lock and a parent's claim wait;
  nothing is written while the lock is held; a target's child takes
  no lock; the stop signals ignored. Mutations, each caught: no
  check, lines written under the lock. Task wq4: both final drains
  prune and look at the hand-over on their ticks
  (`TestDrainQuietPrunes`, `TestDrainStoppedPrunes`; red before, the
  drains pruned 0 times).
- **Root, `internal/claims_root_test.go`** (`mage bpfRootTest`), on
  tracers that are children of the test, tracing sleeps of their own:
  `TestClaimsSeen`, `TestClaimsKill9` (10 runs; the spike ran 20),
  `TestClaimsPidNS`, `TestClaimsDomain` (a tmpfs of its own in a
  mount namespace of its own) and `TestClaimsUnprivileged` (as
  nobody). The spike's figures are in #55.
- **End to end**, `TestFollowLocalClaims*`
  ([integration/suite.md](../integration/suite.md)): two sessions at
  once with a control that has both follow, `kill -9`, a forking
  server's children and a failed scan.
