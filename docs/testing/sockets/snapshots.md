# Socket snapshots

Part of [Socket edge cases](../sockets.md).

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

What one seeding costs (task mq4, 2026-12-03): `TestSeedPassCost`
(`internal/seedcost_root_test.go`, in `mage bpfRootTest`) gives a
`sleep` of the test's own n loopback connections, both ends, traces
it and times `SeedSockets` once and five times more. It checks that
the first pass seeded 2n sockets and logs the times. On the 7.3
laptop, about 1540 tasks: 2.3 to 3.6 ms for n = 0, 2.8 to 5.0 ms
for n = 500, 7.6 to 13.5 ms for n = 2000 (log `bin/mq4-01` of the
task's worktree). The times depend on the host's whole file table,
so the test checks none; decision #54 uses them.

A seeding whose owner update fails (task 3s4, 2026-12-05) used to
drop the socket's initial snapshot without a count, so "lost
records 0" did not rule it out. `iormesh_seed_sock` now counts it
like a full ring's drop (`ringbuf_drop_map`); a socket a connect
or accept registered first, also one that wins the race to the
update (`-EEXIST`), is still no loss.
`TestSeedFailedRegistrationCounted` (`internal/preopen_root_test.go`,
in `mage bpfRootTest`) loads `sock_owner_map` as a plain hash of
one entry, already taken (`bpf.Config.TestFullOwnerMap`, test
only: an LRU map evicts rather than fills), seeds a preopen child,
and requires two lost records and no initial event. It failed
first (red) on the 7.3 laptop with `lost records (kernel) 0 after
a seeding that could register neither end, want 2`.
`TestSeedPreopenedConnection` now also requires no lost record
after its two seedings, so a kept registration is never counted.
