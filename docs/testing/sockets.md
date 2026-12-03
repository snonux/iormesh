# Socket edge cases

Part of [Testing strategy](../testing.md).

## msghdr data calls (task oh4, 2026-11-22)

`TestMsgCallsTCP` and `TestMsgCallsUDP`
(`internal/msgcalls_root_test.go`, in `mage bpfRootTest`) run
through the seq child of the tcp_seq tests. On TCP: a `sendmsg`
of two buffers and a `sendmmsg` of two messages, then a
`recvmsg` and a `recvmmsg` of two messages, each pinned to its
bytes and to `tcp_seq` from the handshake's `snd_una`/`rcv_nxt`;
the mmsg calls' `ret` stays their message count. Between two
UDP sockets (unconnected since task nk4): a `sendmmsg` of three
datagrams and the `recvmmsg` taking them carry the datagrams'
byte sum, the
single `sendmsg`/`recvmsg` their size, and no record carries
`tcp_seq`. Red first on the 7.2 laptop: before the change both
failed (`sends: calls moved [] bytes, want [7 11]`, `udp
sendmmsg moved 0 bytes, want 60`). The incomplete sums no
kernel produces — the 1024-message cap, a faulting read, a lost
park — are pinned by `TestMmsgHarness`, the real
`internal/c/mmsg.c` compiled against simulated maps, ring and
user memory with the cap lowered to 4, plus its mutations
(`TestMmsgHarnessCatchesMutations`). `TestMmsgVerifierHeadroom`
loads the four mmsg handlers on the running kernel and logs the
instructions its verifier processed (`verified_insns`): on the
7.2 laptop 821 for each enter and about 42k for each exit (the
loop), below its bound of 100k, a tenth of the 1M limit. That
is 7.2's verifier; on el9 (task rj4) the count is the same,
42,078 — see "el9 runbook and runs" below.


## MSG_PEEK receives (task ok4, 2026-11-24)

`TestPeekCountedOnce` (`internal/peek_root_test.go`, in `mage
bpfRootTest`) runs through the seq child too: the parent sends
one 12-byte chunk, the child peeks at it with `recvfrom`,
`recvmsg` and `recvmmsg` (each `MSG_PEEK`) and then reads it.
Each peek keeps its 12 bytes, is marked `args.peek` and carries
no `tcp_seq`; the read carries the chunk's range; the receives'
`StreamBytes` sum is 12. Red first on the 7.2 laptop: before the
change the peeks were unmarked and the receives counted 48
bytes. `recvmmsg`'s enter moved from `fd_event` to
`fd_size_event` to carry its flags; no CO-RE relocation was
added (`TestEl9RecordLayout` already relocates the handler).
Not yet run on el9.


## The msghdr calls' datagram peer (task nk4, 2026-11-24)

`TestMsgCallsUDP` now runs its UDP sockets unconnected: every
send names the receiving socket in `msg_name` (each `sendmmsg`
message too), every receive asks for the sender there, so the
peer is only in the msghdr. Each of the four events must name
the other socket as `remote_addr:remote_port`. Red first on the
7.2 laptop: before the change all four failed (`udp sendmmsg
names no peer, want 127.0.0.1:46226`, likewise sendmsg, recvmmsg
and recvmsg). `TestMsghdrAddrHooks` (internal/generate) pins
that the four calls park their msghdr and read it as one, and
that bind, connect, sendto and recvfrom do not. The mmsg exits'
verifier count on 7.2 grew from 41,943/41,964 (sendmmsg/recvmmsg)
to 42,554/42,579; `TestEl9RecordLayout` still relocates them
clean against the el9 BTF. Not yet run on el9.


## Final socket snapshot (task sf4, 2026-11-21)

`TestSockFinalSnapshot` (`internal/sockfinal_root_test.go`, in
`mage bpfRootTest`) opens a loopback connection in the test
process, exchanges 5 and 7 bytes and leaves it open. It walks
`sock_owner_map` and test-runs `iormesh_sock_final` for each
entry, as `bpf.Tracer.FinalSockets` does. Each end must give one
`TCP_STATE_FINAL` record with its owner, its tuple and the
counters the exchange implies: client 6 acked (its SYN too) and
7 received, server 7 and 5. Both ends' fields must rebuild one
ISN pair. Once both sockets closed, neither gives a record, nor
does an address nobody registered. It passes on the 7.2 laptop
and, with the sock root tests, on `iom1` (5.14.0-741.22.1.el9_9;
static test binary as in nf4, staged under `/root/sf4` and
removed). Mutations caught: no counter read (all zero) and the
owner's inode check inverted (no record).

The sf4 review added the two guards' own cases to the test: an
owner entry planted for the live client socket with its inode plus
one, and one for a socket a refused connect left in `TCP_CLOSE`
with its fd still open, must give no record. Deleting the inode
check, or the `TCP_CLOSE` skip, now fails the test on 7.2. The
final snapshot now reads the four fields once instead of
re-reading them until two reads agree. The merge uses its counters
only when they rebuild the connection's key, which drops a torn
read as well as another connection's record (`keyedCounts`).
`ackedCovered` takes a final snapshot only from a session whose
targets exited (`TestClockAckedPastSum`'s duration, stop and
no-end cases). The walk over `sock_owner_map` takes each key once
and is capped (`TestOwnerKeysDedupesAndStops`).

End to end, `iormesh run -pid` traced a Python process that opens
a loopback connection after the attach, exchanges 5 and 7 bytes
and keeps it open. On both kernels the trace ends with two
`tcp_state` records marked `"sock_snapshot":"final"`, on the
connection's conn id and fd instances: `bytes_acked` 6 and
`bytes_received` 7 on the client, 7 and 5 on the server.

The unit tests: `internal/federate` (`TestClockFinalSnapshot`,
`TestFinalSnapshotDatesNothing`, `TestClockAckedPastSum`),
`internal/correlate` (`TestFinalSnapshotEvent`), `internal/cli`
(`TestFinishWritesFinalSnapshots`), `internal/bpf`
(`TestFinalRecords*`, `TestDecodeFinalRejects`), `internal/schema`
(`TestSockSnapshotFinal`) and `internal/normalize`
(`TestNormalizeDropsFinalSnapshots`). Each guard was mutated out
once and a test failed every time.


## Connections open before the session (task cm4, 2026-11-26)

`TestSeedPreopenedConnection` (`internal/preopen_root_test.go`,
in `mage bpfRootTest`) starts two children of the test binary
(`internal/preopen_child_test.go`). Each listens on loopback,
connects to itself and accepts, all before the tracer loads, and
keeps the listener open. The tracer traces the first child only,
with the state tracepoint and the data calls, and runs
`bpf.Tracer.SeedSockets` twice. Then both children move 5 bytes
one way and 7 back. Run through the correlator, the target's two
ends must give exactly one initial `tcp_state` event each:
`initial_client` on the connecting fd, `initial_server` on the
accepted one (its port the listener's), `ESTABLISHED`, the
loopback tuple and the four fields. Both ends and their reads and
writes must carry one conn id. Split onto two hosts, the ends
must give a client and a server half with one key, which the
merge fuses. The bystander child gets no event. It failed first
(red) with `fd 6: 0 initial tcp_state events, want 1`. Mutations
caught: the listener lookup dropped (both ends read as clients;
the keys then differ by one and both halves stay `no_match`), the
target check dropped (bystander events), and the
already-registered check dropped (two snapshots per end after
the second seeding). `TestEl9RecordLayout` relocates the two
iterators against the trimmed el9 BTF too; their context struct
is sock.c's own, so they need no type the file lacks. Passed on
the 7.3 laptop; the pod-mode loads (`TestPidNS*`) load the
iterators too.

The unit tests: `internal/correlate`
(`TestInitialSnapshotFusion`), `internal/federate`
(`TestHalvesFromEvents`' initial cases, `TestFuse`'s open-before
cases, `TestFuseFoldsSessions`, and `TestFuseMatchesReference`,
whose reference now knows `Before`), `internal/schema`
(`TestSockSnapshotInitial`), `internal/servicedb`
(`TestInitialSnapshotLocalPair`), `internal/report`
(`TestReportInitialSnapshotRoles`), `internal/cli`
(`TestSessionSeedsOpenSockets`, `TestPortSessionFollowsRestart`)
and `internal/bpf` (`TestDrainIter`).

**On el9 (2026-11-26): 44 of 44 pass.** On `iom1`
(5.14.0-741.22.1.el9_9.x86_64), at dc76ca6, the static
`internal.test` built on the 7.3 laptop ran every test of
`gatecmd.RootBPFTests` as root (staged under `/opt/cm4` with
`internal/testdata/btf`, removed afterwards), none skipped.
`TestSeedPreopenedConnection` passes, so el9's 5.14 loads and runs
both `iter/task_file` programs; `TestEl9RecordLayout` passes
against the host's own BTF. iom1 was started for the run and
stopped again.

The cm4 review found that a host with a million open files in
view would not have been seeded at all. The kernel's
`bpf_seq_read` returns `EAGAIN` once one read() visits
`MAX_ITER_OBJECTS` (1M) objects without output, and the seed
programs write none; `drainIter` ended there. It now reads on,
and the walk resumes. `TestDrainIter`'s EAGAIN case failed first
(`resource temporarily unavailable after 1 reads`). The listener
map is emptied after the walk too.

## Exact process starts (task iq4, 2026-11-30)

These tests check only the stamps of decision #47. Nothing uses the
stamps yet. All of them are in `mage bpfRootTest`.

`TestStartStamps` and, in a PID namespace of its own,
`TestStartStampsPidNS` (`internal/startstamp_root_test.go`) trace a
child of the test binary. It runs every command on a thread that
started in a later clock tick than its process, so a thread's start
never passes for the leader's. Rounded down to a clock tick, each
start must be field 22 of `/proc/<pid>/stat`, and all of one process's
must be equal to the nanosecond:

- a socket connected before the session, a connect and an accept. For
  the first and the last, also the next state change, which has the
  start saved in the map;
- the fork record: the creator's start, where the child's is in
  another clock tick;
- the exec, argv and exit records of the child, and the exit record of
  a thread;
- an exec by a thread that is not the leader, and the exit after it;
- a child that shuts down its parent's socket: still the parent's pid
  and start. If it calls connect on the socket first, they are the
  child's;
- a state change after the owner has exited and been reaped. The peer
  had not read, so the socket could send its FIN only once the test
  process, which does not own it, read the rest.

`TestStartStampExecWatch` checks the exec record of an untraced
process. `TestSockOwnerStartPair` writes owners into its own map. The
state change and the final snapshot must have start 0, and the pid
and fd as written, if the check does not hold for the pid, the start
and this socket's address:

- another socket's whole owner, for a socket that has no file: it was
  closed while its peer did not read, so nothing compares the inode;
- the same pid with a later process's start and that process's check
  for another socket;
- mixes of two owners. In three of them, the two values that differ
  from the check's cancel out under a plain XOR: pid and address,
  start and address, or pid and start.

Two owners of this very socket, one with a file and one without, must
keep their exact start. The test writes the entries itself: it does
not make the kernel reuse an element while a program reads it.
`TestStartFallback` is described in
[the el9 runbook](el9.md#el9-runbook-and-runs). The decoder tests are
in `internal/types/startstamp_test.go`.

Each of these changes was made alone, and a test failed every time: a
thread's start, the current task's in a state change, the first
owner's after a second registration, the child's in the fork record,
the wrong offset in the exec decoder, no check at all, and each of the
three existence checks left out. Nothing forces the seeding walk onto
a released thread, so no test covers the `sighand` check itself.

The check with the address (review of iq4): on b08cb9c, whose check
was `start ^ pid`, the first two cases above and "pid and start"
failed in both readers. Then each of these failed, made alone:

- the address left out where it is read, or on both sides in C: the
  two controls. Where it is read, real sockets fail as well;
- left out for connect and accept: real sockets in `TestStartStamps`
  and `TestStartStampsPidNS`. Left out for the seeding: only the
  seeded socket's state change in these two, as its snapshot does not
  use the map;
- left out in C and in the test's copy of the check: exactly the first
  two cases above;
- a plain XOR of all three, in C and in the test's copy: exactly the
  three that cancel out;
- no check in the final snapshot, or none in the state handler: all
  eight cases that must have start 0, only in that record.

With a thread's start instead of the leader's, these fail in both
tests now that all checks run: connect, accept and its state change,
the inherited socket, the fork by a thread, a thread's exit, the
child's exec and argv against its exit, the process's exit, and the
state change after it. Not affected are the seeded socket (the walk
visits the leader there), the socket registered again (its child
calls connect on the leader), and the exec and argv records of the
exec by a thread, as that exec copies the start.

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
  on again (its word `UNANN`). A signal from the test activates it, its
  activation record with the new bound before the signal record, which
  goes to a pinned thread (none of its records between, os4); taken on
  again, that thread renames itself, and the rename hook activates it the
  same way. The hooks that read only `TRACED` words lost both records.
  The fork harness (`internal/generate`) covers the kernel's other
  review items: a creator taken on again between the fork hook's gate
  and its class read, an unreported exec's withdrawal, and an element
  reused between a lookup and an exchange, with mutations for a blind
  write, the old pointer after a lost exchange and bounds from plain
  clock reads; `wordreuse_harness_test.go` (os4) every other writer's.
- `TestForkOrderObject` lets subprograms, the activation, look up the
  maps of the classes and reserve their own records, but no
  subprogram may insert or delete.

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

Not tested yet: el9 and arm64. To try on el9 x86_64 before the merge
(task vq4): the full `mage bpfRootTest` and `mage integrationTest`, the
load (BTF fields, `BPF_CMPXCHG`, `BPF_XCHG`, the fetching atomics, a
non-inlined subprogram in a tail-called handler), the preallocated
elements' reuse under the root tests' pid reuse, and the clocksource
check. On arm64, after its BTF fixture (task ks4): the compare-and-
exchange probe, and whether a record can come before its process's
activation record (`TestActivationOrderRace`).
