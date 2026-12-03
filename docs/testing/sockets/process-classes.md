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
  races a promotion, which does not exist yet (oq4).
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
  has a lost fork record in the two cases that are open until oq4.
  In a pattern session, a descendant of a followed process whose exec
  matched has an unknown hop, but the session goes on.
  `TestKnownLimitPortOwnerOldChild` records a *known limit*, not
  wanted behaviour: a child that the owner forked before its move has
  a descendant that still runs when the session ends. oq4 has to
  reverse it.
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
session; a promotion with its descendants (oq4); a skipped fork or exit hook; weakly
ordered CPUs; and el9.
