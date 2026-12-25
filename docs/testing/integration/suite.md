# The suite today

Part of [Integration tests follow ior](../integration.md), in [Testing
strategy](../../testing.md).

## The suite today

`integrationtests/` drives the real tracer binary (`bin/iormesh
run`) against the real workload (`java -jar bin/workload.jar`) and
reads the trace directory it writes. Each lifted file names its
ior source and what changed:

- `harness.go` + `process.go` — start workloads behind their
  startup gate (PID first on stdout), start `iormesh run -pid
  … -ready FILE`, wait for the ready file, release the
  workloads in order (the tcp-loopback client only once the
  server printed `listening`), wait for all of them and for the
  tracer's drain, and read the trace. Every wait is bounded.
  With `Harness.Pattern` set the tracer runs `-pattern GLOB`
  instead (M2); such a session never ends by itself, so the
  harness stops it with SIGINT once the workloads exited
  (`TestRestartPattern`: the `restart` scenario's two
  incarnations under one app node, the launcher never traced).
  `StartHelper` gates a Go helper the same way: `edgepeer`
  (`workload/edgepeer`, cgo-free, built by `mage workloadBuild`)
  forces the edge cases a JVM cannot force deterministically —
  PID reuse, socket races and a listener restarted on its
  port (`port-owner`, task mh4) — and prints a facts line per
  case (its fds and ports) for the test to match the trace
  against.
  Its `mesh-node` role listens, connects and writes as the test
  tells it over stdin. The `TestFollowLocal*` tests run such
  nodes only in the mesh rig's private network namespaces, so
  no process of the machine can be followed, while the tracer
  stays in the machine's own namespace. Every other test traces
  with `-follow-local=false` (the harness adds it unless a test
  names `-follow-local`), since following is on by default and
  their workloads run in the machine's namespaces, where a DNS
  lookup alone would reach a real process. The rig's links are
  `veth` pairs. The four direction tests (TCP and UDP, outbound
  and inbound) also run on a bond (IPv4 and IPv6), a VLAN and a
  bridge, built in the client namespace
  (`integrationtests/followlinks_test.go`, task vq4), but only
  where the module is loaded already: creating such a link
  would load it, and loading bonding also creates bond0 on the
  machine. Otherwise the case is logged as not run, not
  skipped. On the laptop only `bridge` is loaded; the el9 guest
  of task vq4 loaded all three and ran every case, and also
  followed over its real `eth0` and a VIP on it
  ([el9](../el9.md#following-on-el9-task-vq4-2026-12-04)).
  Every session of the test binary uses one lock file of its
  own (decision #55, set in `TestMain`), so the
  `TestFollowLocal*` tests need no other following tracer on
  the host with a different lock file: one would make each
  session follow nothing.
  A followed JVM with the agent has its tests, on JDK 25 and
  Corretto 21 (the `TestFollowLocalJava*` tests, task tq4). A
  following session's final drain waits for a mark behind its
  targets' own records. On a real ring
  (`mage bpfRootTest`), `TestDrainMarkAfterRecords` checks that
  the mark comes after 50 opens' records, twice, and
  `TestDrainMarkAfterEnd` that a mark asked for once a target
  has ended comes after everything it did while exiting with
  300 files and 100 connections open, and after its exit
  record. Both its processes are in a private network
  namespace, whose `tcp_fin_timeout` is 3 s, so that a socket the
  kernel keeps in FIN_WAIT2 for that time closes within the
  test's wait, and whose loopback's receive side is steered to
  one CPU while the target runs on the others, so that the
  connections' softirqs do not land on top of the target's own
  closes and get skipped (task wv4,
  [el9](../el9/drain-fin-wait2.md)). The target's connections
  close on their own after
  the mark as well, and one stays in FIN_WAIT2 and is only in
  the final snapshot. The test waits up to 15 s for the other
  99 closes (task gq4), names each socket without one with its
  state in the final snapshot (or that it is not there), and
  reads the runs the kernel skipped, per program
  (`Tracer.ProgramMisses`, the program's `recursion_misses`),
  before the target connects and after the wait. Missing closes
  fail plainly, whatever other programs were skipped, unless
  `handle_inet_sock_set_state`, the program that makes the close
  records, was skipped in that window at least once per missing
  close. Each skipped run loses at most one record, and the
  count includes other sockets' runs, so fewer skips cannot
  explain the loss. Then the attempt is INCONCLUSIVE, and only
  then does the test run its whole scenario again, with a new
  tracer, target and holder, up to 3 attempts in all, each
  logged in full. It passes only when its last attempt sees all
  99 closes and passes every other check; after 3 inconclusive
  attempts it fails as INCONCLUSIVE with the counts of each.
  This is not a retry until it passes: it measures again only
  when the kernel itself reports that it did not run the
  program, which no test can control, and any other failure
  ends the test after its attempt. An inconclusive attempt's
  subtest reports PASS; the test's own log names each attempt's
  verdict. The checks before the mark fail plainly; none of the
  runs so far missed a record there without a forced skip. On
  this laptop 3 of 60 runs (2, 1 and 0 of 20) had such skips. In the failing
  runs they were 2 per missing close, and 2 per missing close
  plus 1 in one attempt that saw no close at all, which
  matches each socket's FIN_WAIT2 and CLOSE runs and the
  lingering socket's FIN_WAIT2; that they come from the softirq
  that handles the holder's ACK is inferred, not shown. Skips
  forced by sharing a CPU with a thread preempted inside a
  `bpf()` map lookup left all closes missing and a matching
  count. Only a kernel with commit dd8657894c11, presumably
  Linux 6.7 by the patch's date (no release tag was checked),
  counts skips of a tracepoint program; without it every missing
  close fails plainly. Whether el9's 5.14 carries it is not
  tested. A real
  session reports such skips only as its host-wide skipped
  runs; task hs4 covers naming the program and what may be
  missing. The test asks `target.ProcFS.Ended` and
  `MarkDrain` directly; the session's use of them is tested
  with fakes in `internal/cli`.
- `parse.go` — `events.ndjson` + `graph.json`, read strictly.
- `kernelloss.go` — parses the tracer's exit summary line; a run
  whose kernel lost records, or that had skipped program runs
  (possible loss: the count is host-wide, so it cannot say
  whether a target's call was skipped), is re-run (three
  attempts), and a test whose every run lost or skipped records in
  the kernel skips with the
  unexercised marker (`unexercised.go`) instead of passing.
  Skips used to hit every run on a loaded host: Linux 7.2 let a
  task preempted inside a per-syscall tracepoint program skip
  that syscall for every other task on its CPU. Task 8e4 moved
  the syscall handlers behind classic `raw_syscalls`
  dispatchers, which run with preemption disabled; a skip left
  is a task preempted inside a `bpf()` map syscall, and still
  counts (output-contract.md, "Syscall handlers run behind `raw_syscalls`
  dispatchers").
  Undecodable records fail at once: they are a decoder bug.
- Every run also writes parquet segments (`-trace-dir` beside
  `-out`, the disk watchdog off), and every judged run checks
  M4's acceptance for single-host scenarios (task ze4): the graph
  the controller rebuilds from the segments
  (`federate.RebuildGraph`, the build's rules) is exactly the
  run's `graph.json`, node for node and edge for edge
  (`assertRebuiltGraph`; a multi-host run checks each emulated
  host's tracer run on its own), so a fork, an inherited fd, a pattern's
  app and an `F_SETFD` the rebuild could not see fail the suite.
- `kernel_support_test.go` — the tests skip unless tracefs shows
  every tracepoint M1 attaches to; a probe that cannot find them
  as root fails, so a blind probe never turns the suite green.

The tests:

| Test | Asserts |
|---|---|
| `TestWalkingSkeleton` | tcp-loopback golden; exactly one fused connection (two `connected` edges, both fused, to one socket node, one from each PID); mutated goldens fail |
| `TestSampling` | one load traced with `-sample off`, the default, everything held and a share of half: calls and bytes equal the workload's own count each time, the graph is the same, and only the last two have `args.unsampled` events (decision #86) |
| `TestFileBasic` | file-basic golden; mutated goldens fail |
| `TestFileLifecycle` | file-lifecycle golden, incl. `ftruncate` on the renamed path (rename-aware fd paths); mutated goldens fail |
| `TestFileLinks` | file-links golden (symlink text unresolved, no-follow `statx`, hard link); mutated goldens fail |
| `TestFileAttrs` | file-attrs golden (chmod/chown by path and fd, dirfd-resolved `fchmodat` — or, on Corretto 21, `fchmod` on the opened file, `expect-fchmod.json` (task bq4) —, `dup`, f*xattr); mutated goldens fail |
| `TestFdLifecycle` | fd-lifecycle golden: fd reuse, the `dup`'s copy as its own instance, the child JVM kept through its `forked` edge with its `dup2`s and stdio read/write; only the target and its forked children appear; mutated goldens fail |
| `TestArgvSecretRedacted` | argv-secret golden: the child JVM's `exec` event and `forked` edge, the planted secret in `must_not_appear`; the raw `events.ndjson` and `graph.json` never contain it, and every planted shape is in the exec's argv, masked; a golden forbidding the masked form fails |
| `TestForkedChildrenKept` | pipe-ipc's and signals' marker-less child JVMs survive the bracket cut on the default families |
| `TestPipeIPC` | pipe-ipc golden with `-trace-families ipc`: each `pipe2` binds both ends, three fused pipe connections, two shared with the child JVM's stdio; mutated goldens fail |
| `TestSignals` | signals golden with `-trace-families signal`: `kill` with signal 15 then 9, each child's `signal` event, `signaled` edges parent → children and none back; mutated goldens fail |
| `TestUnixSocket` | unix-socket golden: the socket path on `bind` and `connect`, one fused connection of server and client; mutated goldens fail |
| `TestUDPLoopback` | udp-loopback golden: per-datagram addresses (the wildcard client by port only), one fused flow; mutated goldens fail |
| `TestTCPFamilies` | tcp-ipv4 and tcp-ipv6 goldens: full 4-tuples per family; both ends' `tcp_state` records carry the `tcp_sock` fields, and with the trace split into two pretend hosts `internal/federate` fuses the ends by ISN pair alone (M4, decision #26), and the sends and receives carry `tcp_seq`, from which `federate.ClockBounds` bounds the two pretend hosts' clock offset from both sides, around 0 (task xe4); tcp-ipv6 skips on a host without an IPv6 loopback (the workload's exit 3) |
| `TestNetworkOnly` | tcp-ipv4 with `-no-trace-families file` (decision #72, task gv4): the whole trace, normalized without a bracket, passes the scenario's golden; the connection's sent and received bytes equal a default run's; both ends' ISN keys match and the clock bound holds; no event with a path but the lifecycle's `exec` and `attach`, no marker, no open; the session header's `families` is `["socket"]` and a default run's is absent; `-bracket` fails saying the trace has no file events |
| `TestNonJavaPeer` | non-java-peer golden: the JVM's connect/echo/log read, the Go peer's `accept4`, echo, EOF read and log write, one fused connection; the peer is followed as the JVM's child (its `exec` of `echopeer`); every event of the raw trace is `attribution: none` with no `java` or `http`; a default run has no `stack_id` and no `stacks.ndjson`; mutated goldens fail |
| `TestNativeStacks` | non-java-peer with `-native-stacks`: the golden still passes, every `stack_id` names a `stacks.ndjson` entry of its own process, and the peer's `accept4` and log `openat` stacks reach a `main.*` frame in the echopeer binary; an attempt is INCONCLUSIVE and runs again, up to 3 attempts, only when a peer stack without a `main.*` frame is wholly unsymbolized (no frame has a module) and the tracer's summary names the peer's pid among the processes whose stacks it read after their exit (`exited before read N (pid P: n)`, tasks it4, ku4); a stack with some module but no `main.*`, a summary that does not name the peer, and any other failure end it at once |
| `TestCodeStacks` | `-native-stacks` on one small program per language (`testdata/codestacks`: C, C++, Rust, Go, Python, Ruby, Bash; decision #91): the stack of its open names its own functions with file and line, in order, and its language; a language whose compiler or interpreter the host lacks is logged and left out (Rocky: `dnf install gcc gcc-c++ rust golang ruby rubygems python3`) |
| `TestParquetSegments` | non-java-peer with `-native-stacks` and `-trace-dir` beside `-out` (M4, task 8b4): no active file is left, every file in `ready/` is 0644, the events segments in name order hold exactly the NDJSON events and the union of the stacks tables exactly `stacks.ndjson` |
| `TestSystemdOtherHome` | another home than `/opt/iormesh` (task m45, decision #79) on the real systemd: the tracer copied to `/opt/iormesh-itest-*/bin` beside a key, run by its path without `IORMESH_HOME`, starts a unit that writes its segments and its spool, on a tmpfs of its own, in that home; `status` and `stop` find the session there; `uninstall` unmounts the spool, removes what is the tracer's and leaves a foreign file; `/opt/iormesh` is neither made nor removed. Skipped while any iormesh unit is active, as `uninstall` stops them all |
| `TestSystemdUnit` | the M4 lifecycle on the real systemd (task 9b4, decision #19): `iormesh start` traces a sleeping process as `iormesh-<unique project>.service` with `CPUQuota` one core, `MemoryMax` 1 GiB, `RuntimeMaxSec` `-duration` + 5 min, SIGTERM and a 30 s stop timeout; `status -json` shows it running, a second start is refused, `stop` reports the end (`stop`) and `status` then the ended state, the unit gone and a published segment, no active file. A start with another `-trace-dir` is refused first (confinement); the trace goes to the pinned `/opt/iormesh/traces/<project>`, removed again with the directories above it the test created. The unit is stopped and reset in `t.Cleanup` on every path; nothing is enabled, reloaded or written to `/etc` |
| `TestConfinedFollowSetting` | root's setting for confined sessions (decision #59, task yq4): the real tracer run as the unit's run of a start (`IORMESH_CONFINED_UNIT=1`), tracing a `sleep` it starts, with `IORMESH_TEST_CONFINED_FOLLOW` naming a setting file in a root-owned 0700 directory under `/tmp` and a test claims lock: root's 0644 file saying `on` follows and the start line names the file; group-writable, owned by uid 65534, reached through a symlink, saying `off` or missing does not, and the line names the failed check. Each run prints the `TEST ONLY` line. Nothing is written to `/etc`; the trace goes to the pinned `/opt/iormesh/traces/<project>` and is removed |
| `TestPIDReuse` | a traced `edgepeer pid-target` brackets a file write and exits; at once (no settle pause: the session seeded the target's incarnation at start) an untraced launcher lands a new process on exactly its PID (`clone3` with `set_tid`, root) which does file work of its own while a traced keeper holds the session open; the keeper exits and the session ends `targets_exited` while the PID is still in use. The target's work is all under its own `pid_incarnation`; nothing of the newcomer (no event of its incarnation, no marker, no file) is traced; one process node on the PID |
| `TestLostForkKeepsSession` | with the test-only `IORMESH_TEST_LOSE_FORKS` (the reader drops every fork record of a new process, counted as lost), a traced `edgepeer lost-fork` forks a child that waits in ppoll and exits: the session goes on while the child runs, names and counts it, and ends `targets_exited` once the test kills it, with a `drop` in the trace (decision #57; red without the end check's verdict) |
| `TestLostForkBriefEnds` | the same with a child that exits at once: the session ends within 15 s of its target (a lost fork record keeps no session open) |
| `TestListenPortFollowsRestart` | a `-listen-port` session (`-listen-grace 5s`) on an `edgepeer port-owner`, which brackets a file write and is killed; a second `port-owner` binds the same port. The session adopts it (stderr `following new owner pid N`, a second `attach` on a new process node), traces its bracketed write, and once it exits and nothing takes the port ends `targets_exited` with `no new owner within 5s`; nothing but the two incarnations is traced (task mh4, decision #23) |
| `TestSocketRaces` | `edgepeer sock-races`: a refused connect (ECONNREFUSED after `SYN_SENT`, one unresolved conn), an unreachable one (ENETUNREACH, no `tcp_state`, no conn), a reset in the accept queue (client `ESTABLISHED` → `CLOSE`; `accept(2)` returns the child as a `CLOSE` snapshot, its read sees the reset (an error or EOF, as the helper reports); two unresolved conns, never fused; a child on the client's freed fd number is a new generation of it), a reset mid-stream (one fused conn, the server's read after the reset ECONNRESET on it), a `shutdown` racing a blocked `accept4` (EINVAL on the other thread, no fd, no conn); one conn_id per socket instance, fused iff shared by two, no edge without events |
| `TestFollowLocalOff` | with `-follow-local=false` neither a server the target connects to nor a client of it is traced, the connection is unresolved, and the tracer says it does not follow (decision #45) |
| `TestFollowLocalDefault` | with no `-follow-local` a run follows a server the target connects to and a client of it, both fuse, and the start line says `-follow-local=false` turns it off; with `KUBERNETES_SERVICE_HOST` or `container` set it follows neither and names that variable, and with `-follow-local` as well it follows (decision #45, task xq4) |
| `TestFollowLocalOutbound` | a server that ran before the session is followed when the target connects to it, at loopback, the `veth` address on eth0, a secondary address, a /32 VIP on lo, a global IPv6 address and ::1; its file work is traced, the revealing connection fuses, unrelated processes stay untraced; nothing connects to the target (decision #45) |
| `TestFollowLocalInbound` | the same for a client that connects to the target, which connects to nothing (decision #45) |
| `TestFollowLocalPool` | connections open before the session, one each way, reveal their peers and fuse (decision #45) |
| `TestFollowLocalMesh` | a client of the target A, the chain A-B-C-D, the loop D-A and another client of B, with repeated and self connections: all are followed, with one line and one attach each (decision #45) |
| `TestFollowLocalLimits` | `-follow-local-hops=1` stops at B of A-B-C and names C once; `-follow-local-max=1` follows one process (decision #45) |
| `TestFollowLocalNotRemote` | the same port on the other host, in each direction over one link, never leads to the local listener, while a local peer of the same target is followed (decision #45) |
| `TestFollowLocalForkingServer` | a server forks a child to serve the target's connection, open before the session: the child is followed and fuses, the listening server is not (decision #45) |
| `TestFollowLocalTwoInstances` | an old instance serves the target while a new one listens on its port: the first connection leads to the old one, the next to the new one, and both fuse (decision #45) |
| `TestFollowLocalGoneChild` | the tracer is stopped (SIGSTOP) while two children of the target connect and exit. The server of one is followed. The other connected in another network namespace and leads to nobody, not to the process on the same address and port here (decision #45) |
| `TestFollowLocalShort` | a connection closed before its server is followed still reveals it and is not fused; the next one is (decision #45) |
| `TestFollowLocalAddressChanges` | an address added during the session counts as local, and one moved to the other host no longer does (decision #45) |
| `TestFollowLocalRestart` | a restarted server is followed again as a new process (decision #45) |
| `TestFollowLocalOtherUser` | a server that became another uid is followed (decision #45) |
| `TestFollowLocalSessionEnd` | the session ends `targets_exited` when its target exits, while a followed server runs on and still serves (decision #45), and so does a child it forked for a connection, which is traced; a peer of another child is at hop 2, so the child has the server's hop (decision #48) |
| `TestFollowLocalClaims` | two following sessions whose targets connect to one server at the same moment: exactly one follows it and has it in its trace, the other says that another iormesh session traces it (decision #55); run 200 times for task qq4 |
| `TestFollowLocalClaimsControl` | the same with the claims off (`IORMESH_TEST_NO_CLAIMS`): both follow the server, so the test above can fail (decision #55) |
| `TestFollowLocalClaimsKill9` | a session that follows a server is killed with SIGKILL; a second session then follows the server: nothing of the dead session's claims is left (decision #55) |
| `TestFollowLocalClaimsKill9Idle` | the same with a third session that read the killed one's maps and then stays idle: it prunes its copies on its next tick, so the second session follows the server and no session says it cannot look (decision #55, review round 2) |
| `TestFollowLocalClaimsForked` | a session follows a server that forks a child per client; another session's target connects to it 10 times and follows none of the children, each of which it names as another session's (decision #55, the parent rule) |
| `TestFollowLocalClaimsScanFails` | a session whose lock file lies in a directory anyone can write follows nothing, says so once, and traces its target as always (decision #55) |
| `TestFollowLocalUDPOutbound` | a UDP service that ran before the session is followed when the target connects a socket to it, at loopback, eth0's address, a /32 VIP on lo, a global IPv6 address and ::1; its file work is traced, an unrelated UDP service is not (decision #56) |
| `TestFollowLocalUDPInbound` | the same for a client that connects a UDP socket to the target's unconnected one (decision #56) |
| `TestFollowLocalUDPMirror` | two UDP sockets connected to each other between eth0's and a secondary address: either side, traced, leads to the other (decision #56) |
| `TestFollowLocalUDPNotProven` | an unconnected client of a service or of the target, a `SO_REUSEPORT` group of two processes, a client bound to another own address than its service's, and a remote service are not followed, while a proven UDP peer of the same target is (decision #56) |
| `TestFollowLocalUDPShared` | a UDP service's socket that a child shares leads to both (decision #56) |
| `TestFollowLocalUDPStub` | a client of 127.0.0.53:53 leads to the process with two `SO_REUSEPORT` sockets there, not to another one on 127.0.0.54:53 (decision #56) |
| `TestFollowLocalUDPOff` | with `-follow-local=false` no UDP peer is followed in either direction (decision #45) |
| `TestFollowLocalHandover` | a following session follows http-plain's server, a JVM in the rig's namespace that a traced shell's curl calls, and loads the agent into it with its own spool; a second session with `-pid` of the JVM, another spool and `-agent` gets its ring: the follower names the hand-over once, the second session reads the ring within 3 s of its ready file (the window, logged), and its `/plain/echo` is attributed java; after it stopped, the follower reads the ring again and attributes `/plain/missing` (decision #58) |
| `TestFollowLocalJavaOutbound` | per JDK (below) and over loopback and the rig's eth0 address: microservices' `inventory`, a JVM without an agent that runs before the session, is followed when a traced shell's curl reserves stock; the session (`-agent`) loads the agent into it once (one load line, one attach event, one ring mapped, one JEP 451 warning); the stock query after the load (its line, not only the join: the ring exists before the hooks are in) is attributed java to `HttpServe#handle`, the unlinks of its exit to `ServiceNode#retire` (decision #45, task tq4) |
| `TestFollowLocalJavaInbound` | per JDK: http-plain's client, a JVM that runs before the session, is followed when it calls the target, http-plain's server; it gets the agent once and waits at its gate until the load is done; its file write and unlink after the gate are attributed to `HttpScenario$Followed#write`, its `/plain/echo` and `/plain/missing` to `HttpFetch#call` (decision #45, task tq4) |
| `TestFollowLocalJavaOff` | per JDK: with `-follow-local=false` and `-agent`, the inventory JVM the target calls has no event in the trace, no load line, no ring mapped and no JEP 451 warning, and the tracer says it does not follow (decision #45, task tq4) |
| `TestFollowLocalJavaTwoProjects` | per JDK, sessions of projects `iormesh-it-a` and `-b` with spools of their own on one inventory JVM. Two followers: A follows it and loads the agent; B's target (a bash) opens an idle connection to it, and B names A's claim once, traces nothing of it, loads no agent, and spool B holds no ring of it; A has the stock query and the file work, attributed. Follower and target: B targets the JVM (`-pid`, no `-agent`), A hands the ring over, the JVM still maps one ring, and B, not A, has the stock query and the file work, attributed. A case whose sessions lost or skipped records (two tracers share the CPU guard of BPF runs) is tried again on a fresh JVM, up to three times; a loss that keeps the follow from happening skips the case at once, and the gate fails on either skip (decisions #55 and #58, task tq4) |
| `TestBuildTwoSessions` | session A traces http-plain's server and client (its correlator fuses their loopback connection), session B beside it the server alone: the build over both counts exactly what the build over A alone counts — sockets, unresolved halves, the rollup's events and stream bytes — and the two traces hold the six `http` events once (decision #58) |
| `TestBuildUDPTwoSessions` | the udp-loopback workload's server and client in a private namespace of the mesh rig, one session each, no following: the build over both counts one socket and nothing unresolved, where each trace alone holds one end under its own conn id (decision #65) |
| `TestFollowLocalDrainSwitch` | the target exits with eight connections open while a followed server forks a child without pause: the session ends `targets_exited` within 15 s and without a cut-off, the target's last write is in the trace, the server runs on, and the trace has only the target, the server and children it forked (decision #53); an acceptance test, not red evidence: it likely passes without the switch too, which the cli and root tests cover |
| `TestSyscallBurstFoldsEveryCall` | a traced 2-thread `syscall-burst` (20 000 ops) loses no record, is folded (events with `args.count`, M2 step 11), and the counts of its write and read events on its own files add up to exactly its ops, each call one byte |
| `TestSkipCodeIsSkip` | (no root) a workload exit 3 becomes `ErrWorkloadSkipped`, which the tests turn into `t.Skip`; exit 1 stays a failure |
| `TestUntracedProcessStaysOut` | a released but untraced twin leaves no event and no node |
| `TestSecondRunNormalizesIdentically` | two runs of each scenario, normalized and bracketed, are equal (tcp_state: see below) |

The repeat check is exact per process: two processes running at
once interleave in the host-wide sequence as the scheduler
decides, and seq and the clocks are that rank after
normalization, so the comparison drops those three fields and
keeps each process's events in its own order. Everything else
must match — which is why tcp-loopback's server waits for the
client's EOF before it closes: closing right after its reply
raced the client's close, and the traced TCP teardown (a
simultaneous close through `CLOSING`, or not) differed between
runs.

tcp_state events are the one exception. They are the kernel's
socket transitions (`sock:inet_sock_set_state`), mostly fired
in softirq as the peer's segments arrive, not the process's
syscalls. Where they fall between the process's syscalls, and
whether the tail lands before the end marker, depends on
scheduling. Under CPU load, about half of the tcp-loopback
runs failed: the client's `FIN_WAIT2` and `CLOSE` came before
its `close` event in one run and after it in the next, or after
the end marker. Also, Java's close runs `shutdown(2)` first,
and `close(2)` then stores the socket's state again. The kernel
reports that as `FIN_WAIT1` → `FIN_WAIT1` if the server's ACK
has not arrived yet; if it has, there is no record. So each
process's tcp_state events are compared apart from its
syscalls, in their own order, with an immediate repeat
collapsed. The shorter run's sequence only has to be a prefix
of the longer one's, and that prefix must still reach teardown
(`FIN_WAIT1`, `CLOSE_WAIT`, …) whenever the longer one does. A
process's first teardown state is set before its own close or
EOF read returns, so it is always inside the bracket. Without
that rule, an empty sequence, or one cut after `SYN_SENT`,
would match anything. Syscall events and the graph are still
compared exactly.

`mage integrationTest` builds the tracer, the workload jar and
the test binary (`bin/integrationtests.test`, decision #30; ior
uses the repo root), for a scoped sudoers rule, runs it as root
with `sudo -n -E` from `integrationtests/`, in parallel
(`INTEGRATION_PARALLEL`, default min(NumCPU, 2)) with
`-test.failfast`; `mage integrationTestSerial` runs one test at
a time. The binary runs with `-test.v`, and the target fails
unless every test in `gatecmd.IntegrationTests()` printed
`--- PASS` and no test or subtest printed `--- SKIP` — Go reports
a parent whose subtests all skipped as passed, so the gate reads
skips at every level. Skips caused by kernel loss are summarized
before the gate fails. `internal/buildgate` keeps that list
equal to the tests the package declares. Set `IORMESH_IT_KEEP=DIR`
to keep a failed test's trace directories.

## Following tests run alone (task ot4)

The following tests (`TestFollowLocal*`, every test built on the
rig's `newFollowRig`) never call `t.Parallel`: the testing package
runs each of them, and each subtest in turn, alone before the
parallel tests start. The rest of the suite runs in pairs.

The reason is the kernel's skipped program runs. Most following
tests judge their one run and skip as unexercised when that run
lost or skipped records in the kernel; the judged tests (`judge`)
and `TestFollowLocalJavaTwoProjects` (`untilNoLoss`) retry up to
three times first. A skip is a host-wide event: the guard that
stops nested BPF runs is one per CPU, shared by every tracer, so
one skip counts in each tracer attached at the time — two following
subtests running together both reported `skipped runs 8` — and its
odds grow with the tracers and JVMs beside a run (the mechanism:
`internal/bpf/progmiss.go`). Before the change, the gate failed on
a different following test's skip in sq4's and tq4's runs
(`TestFollowLocalUDPOutbound`, two subtests running together;
`TestFollowLocalSessionEnd`, beside `TestBuildTwoSessions`). In
fifteen earlier gate logs, 8 of about 1,500 tracer summaries
reported skipped runs, each with another tracer running; none of
the 18 printed by a test running alone did.

Running alone changes when a following test runs, not what it
accepts: a run that lost or skipped records is still never judged,
and still skips and fails the gate. Skipped runs still occur in the
parallel phase (two tracers beside `TestHTTPNetty` each reported
`skipped runs 2` in the first gate below); the judged tests retry
them, and a skip after three attempts still fails the gate. On the
laptop (2026-12-04, into the 5th) the
following tests alone took 845 s with 79 tracer runs and no skipped
run; in pairs 538 s, also without one, but two Java following cases
were not followed in time (no loss reported), which they never were
alone. Task st4 found the cause, a race in the lookup, not the
pairing: curl, forked by the traced shell for the call that reveals
the JVM, exits within milliseconds, and when it went while the
lookup read the namespace through it, the lookup gave up silently
instead of reading through the shell. Load only makes the timing
likelier. The lookup now reads through the traced ancestor then
(`docs/trace-scope.md`, "What is local"). The whole `mage
integrationTest` now takes 19 to 26 minutes
there, its build included, so the parallel run's limit is 45
minutes (ior's 30 before). Four consecutive full gates passed with
all 98 tests and no skip: one at 15ac174 (1,559 s) and three at
b259c6c (1,543 s, 1,146 s, 1,158 s), none across a suspend.

## The JDKs of the Java following tests

The `TestFollowLocalJava*` tests run each case once per JDK, as
the subtests `jdk25` and `corretto21`. Two variables name the
`java` binaries, as absolute paths; `sudo -n -E` keeps them,
while sudo's `secure_path` replaces the caller's `PATH`, so a
`java` put first on that `PATH` never reaches the root tests:

- `IORMESH_JDK25_JAVA`: a JDK 25 `java`. Unset, the tests use
  the `java` on the test binary's own `PATH` (root's; on the
  laptop `/usr/bin/java`, OpenJDK 25.0.5).
- `IORMESH_CORRETTO21_JAVA`: Amazon Corretto 21's `java`. Unset,
  the `corretto21` subtests skip with a message naming the
  variable, and the gate fails on that skip.

Each subtest logs the binary, where it came from (the variable
or `PATH`), its resolved path and its `java -version`, and fails
unless that says the wanted release (and `Corretto` for
Corretto). It then checks `/proc/<pid>/exe` of every JVM it
starts against the resolved path, and logs it: the proof of
which JVM ran.

Corretto 21 is a local tarball, used only by these tests; nothing
is installed on the host and nothing goes on a global `PATH`.
Task tq4 used 21.0.13.1.2 for linux x64 (2026-12-04). To provide
it:

1. Pick an exact version from the release list on GitHub
   (`corretto/corretto-21`, Releases), never a `latest` link, and
   download its `amazon-corretto-<version>-linux-x64.tar.gz` and
   the `.sig` beside it from
   `https://corretto.aws/downloads/resources/<version>/` into a
   new, empty directory, such as `bin/jdk/download/` (`bin/` is
   gitignored).
2. Compare the tarball's `sha256sum` with the SHA256 the release
   lists for it.
3. Fetch the Corretto key (`https://yum.corretto.aws/corretto.key`),
   check that its fingerprint is
   `6DC3 636D AE53 4049 C8B9 4623 A122 542A B04F 24E3` (the key id
   `A122542AB04F24E3` the Corretto download page names), import it
   into a keyring of its own (`gpg --homedir DIR --import`), and
   check the `.sig` with `gpg --homedir DIR --verify`: a good
   signature from "Amazon Services LLC (Amazon Corretto
   release)".
4. Extract it with plain `tar -xzf … -C bin/jdk/corretto-21`,
   into a new, empty directory.
5. Set `IORMESH_CORRETTO21_JAVA` to the absolute path of its
   `bin/java` (for tq4's, the checkout's
   `bin/jdk/corretto-21/amazon-corretto-21.0.13.1.2-linux-x64/bin/java`)
   and run `mage integrationTest`.

## M2 acceptance (2026-11-19)

`mage integrationTest`: 27 tests (25 at acceptance, plus the PID
reuse and socket race tests of task id4), two consecutive full
runs green on HEAD, no skips, zero lost records. milestones.md's M2
edge cases map to the suite as follows:

| Edge case | Proven by |
|-----------|-----------|
| fd reuse and aliasing | `TestFdLifecycle` (golden: reuse, dup, inherited stdio) |
| exec | `TestArgvSecretRedacted` (exec event, argv), `TestNonJavaPeer` (exec path, comm refresh), `TestFdLifecycle` (fds surviving exec) |
| pattern restarts (new PID, same app) | `TestRestartPattern` (two incarnations, one app node) |
| threaded I/O | `TestSyscallBurstFoldsEveryCall` (2 threads, folded counts exact) |
| loopback pairs | `TestWalkingSkeleton`, `TestTCPFamilies` (v4, v6), `TestUnixSocket`, `TestUDPLoopback`, `TestPipeIPC` |
| non-Java peer | `TestNonJavaPeer`, `TestNativeStacks`, `TestParquetSegments` |
| PID reuse | `TestPIDReuse`; below it, exit cleanup of `target_map` (`TestFollowForkExec`), `TestExecWatchExitedBeforeAdopt`, `internal/target` `TestAlive`, `internal/correlate` `TestNewTaskRegistersChild`, `TestSeedOutlivesPIDReuse` and `TestNewTaskChildGoneBeforeRecord` (a correlator lagging past the reuse), `internal/cli` `TestPIDTargetSeededAtStart` and `TestChildStartAfterForkIsGone` |
| socket races | `TestSocketRaces`; below it, `TestSockResetBeforeAcceptNotRegistered`, `TestSockFailedConnectUnregisters` |

The PID reuse and socket race rows were root/unit level only at
acceptance; `edgepeer` now forces both end to end. The decision
#25 budget run is recorded in docs/spikes/s3-overhead.md ("M2
acceptance measurement"); its two timing items moved to task md4
(paired CPU-time method), which gated M3's acceptance and found
both inside the budget ("Follow-up (md4)").
