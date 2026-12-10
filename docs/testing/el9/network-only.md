# Network-only runs on el9 (task gv4, decision #72)

Part of [el9 runbook and record layout](../el9.md), in [Testing
strategy](../../testing.md).

Decision [#72](../../decisions/decided/workload-overhead.md) lets a
run leave the file family out and drops, in the kernel, the shared
descriptor calls on anything but a socket
(`internal/c/fdfilter.c`). This is its run on el9, 2026-12-09,
before the change was pushed: **the 5.14 verifier accepts the object
with the filter off and on, in the host's and in a fresh PID
namespace; the four new root tests pass 6 of 6 times; the filter
takes every file record away; in the traced process a dropped call
costs about what a traced one does.**

**The guest**: one temporary QEMU/KVM guest on the laptop (the owner's
yes for this task; no f3, no other process named `qemu*` at the time):
4 CPUs, 6 GiB, kernel 5.14.0-741.22.1.el9_9.x86_64, preemption mode
`voluntary`, SELinux enforcing, user-mode networking. It booted a
copy-on-write overlay of bq4's image,
`Rocky-9-GenericCloud-Base-9.9-20261112.0.x86_64.qcow2`, whose SHA-256
was computed again before and after and is `4f88f420...6d50e`. Nothing
was installed, so the guest has no JDK. The laptop ran other tasks'
gates the whole time (load average 7 to 8 on 8 CPUs), so no time below
is an idle host's.

**The binaries**: built statically on the 7.3 laptop as in
[skip-forcing.md](skip-forcing.md), in a detached worktree at 3c51cc1
with this change applied: the `./internal` test binary (SHA-256
`3b936d32...dbed9`; it also held the scratch measurement test below,
which is not in the repository) and the tracer `iormesh`
(`040d9c81...c9572`), both with the object `4422b1d1...adbdd7`
embedded. They were staged with `internal/testdata/btf/` under
`/opt/gv4`, their checksums compared in the guest, and ran as root.

## The steps

| Step | Result |
|---|---|
| 1. The four tests and four neighbours, one run | 8 of 8 pass |
| 2. The four tests and four neighbours, `-test.count=5` | 40 of 40 pass |
| 3. `iormesh run`, default and network-only, host and PID namespace | 4 of 4 attach and end cleanly |
| 4. Default against network-only, 9 rounds | the table below |
| 5. The whole binary, one run | 113 of 116 |
| 6. A python HTTP server and client under `iormesh run` | 212 events by default, 67 network-only |

1. **First load.** `-test.v -test.count=1 -test.run
   '^(TestFdFilterSocketsOnly|TestFdFilterKeepsPipesWithIPC|TestFdFilterOffByDefault|TestFdFilterKeepsFolds|TestEl9RecordLayout|TestLoaderAttachesEveryFamily|TestSockLoopbackConnectTuple|TestPidNSTracerConfined)$'`:
   all pass, nothing skipped. The verifier takes the object with
   `IORMESH_FD_FILTER` 0 (the default families, every family, the
   tracer in a PID namespace), 1 (socket only), 3 (with `ipc`: pipes
   kept) and with the test's probe-walk bit. 5.14 has no
   `bpf_rdonly_cast`, so both subtests of the first two tests take the
   probe-read walk here: the typed walk ran on the laptop only.
   `TestEl9RecordLayout` logged the record loads at 16 and 24 with the
   trimmed BTF and with the guest's own; the trimmed BTF files needed
   no regeneration (the filter's relocations name fields `sock.c`'s
   walk already read, and the test passes with the committed files).
2. **Repeated.** `-test.count=5 -test.run
   '^(TestFdFilter|TestPeekCountedOnce|TestSockSeqFields|TestSockLoopbackConnectTuple|TestEl9RecordLayout)'`:
   40 passes, exit status 0. With step 1 the four new tests ran 6
   times each.
3. **The tracer itself.** `iormesh run -pid P -project gv4 -out DIR
   -duration 20s` on a `sleep 4`, and the same with
   `-no-trace-families file`, each once on the host and once under
   `unshare --pid --fork --mount-proc`: all four print `attached,
   tracing pid […] (0 tracepoints missing on this kernel)` and end
   with `stopped (targets_exited); lost records 0 (kernel 0), skipped
   runs 0, unpaired exits 0`. The two network-only runs print
   `not tracing file I/O (-no-trace-families file): families socket;
   calls on anything but a socket are dropped in the kernel`, and
   their session headers hold `"families":["socket"]`; the default
   runs' headers have no such key. A `sleep` makes hardly a call, so
   these runs prove the load and the header, not the filtering: the
   default run in the namespace has the two `close` events of the
   process's exit, the network-only one none.
4. **Cost.** The scratch test of
   [the laptop's figures](../sockets/data-calls.md#the-descriptor-filter-of-a-network-only-run-task-gv4-2026-12-09):
   300,000 file writes, 300,000 socket writes and 40,000 `pwrite64`
   calls by a traced child, the modes in turn, three processes of
   three rounds:

   | Mode | Records to user space | File write, ns per call (median) | Socket write, ns per call (median) |
   |---|---|---|---|
   | untraced | 0 | 1002–2768 (1903) | 1172–2832 (2582) |
   | default, folded | 80,053–80,383 | 1475–3493 (1971) | 1604–4067 (3146) |
   | network-only, folded | 34–202 | 1652–3426 (2387) | 1666–4050 (3262) |
   | default, unfolded | 1,280,024–1,280,027 | 1992–3354 (2713) | 1887–4252 (3032) |
   | network-only, unfolded | 600,017–600,019 | 1879–3355 (2581) | 2047–4242 (3049) |

   No run lost a record. The record counts are the laptop's: the
   filter drops the file writes' 600,000 records. The times are not
   conclusive on this busy host, the rounds spread by more than the
   modes differ: by the medians a dropped file write costs the traced
   process about what an unfolded traced one does, and about 400 ns
   more than a folded one (on 5.14 the walk is five probe reads, and
   the verdict a hash write and its delete). So on el9 the saving is
   in the records the tracer no longer handles, not in the traced
   process's calls. The tracer's CPU time was not measured here
   (task qv4 did: [network-only-tracer-cpu.md](network-only-tracer-cpu.md)).
5. **The whole binary**, `-test.v -test.count=1`, no `-test.run`
   (the scratch test skipped): 116 tests, 113 pass, none skipped.
   `TestJavaMarkNamesTheNative` and `TestJavaMarkOnHeldRead` fail
   with `no java on PATH`
   ([java-marks.md](java-marks.md) has their el9 run). The third is
   `TestSockSeqStress`, once: in round 78 of 300 the accept snapshot
   was taken after 5 bytes had arrived and was not marked torn. Run
   alone afterwards it passed 20 of 20 (6,000 rounds). The test runs
   the default families with the filter off, and the change does not
   touch the accept snapshot; that the failure is older than this
   change was not shown, since no build without the change ran in
   this guest. Task pv4 ran that control in another el9 guest:
   [no failure in 246 runs](sockseq-stress.md), with either build,
   so the cause stays unknown.
6. **A real client and server.** `python3 -m http.server` and a
   python client that fetches a file three times and reads a file
   itself, both targets of one `iormesh run -pid`, once by default
   and once with `-no-trace-families file`. Both traces hold the
   same 3 connection ids and the same socket events (3 `connect`,
   3 `accept4`, 12 `recvfrom`, 9 `sendto`, 30 `tcp_state`). The
   default one has 212 events, with 16 `openat`, 77 stat calls, 32
   `read`, 4 `write` and 22 `close`; the network-only one has 67,
   with no open, stat, `read` or `write`, and 6 `close`, the
   sockets'. Its only paths are the two `attach` events'
   executable. No record lost in either.

## Not run

- `mage integrationTest`'s `TestNetworkOnly` on el9: the guest has no
  JDK and no workload was staged; it ran on the laptop only.
- A JVM or any other real workload under a network-only run on el9.
- The typed walk on el9 (5.14 has no kfunc for it) and an aarch64
  el9 guest.
- An idle-host measurement, and the tracer's CPU time per record:
  task qv4 took both later, on a JVM's file burst in another el9
  guest ([network-only-tracer-cpu.md](network-only-tracer-cpu.md)).

## Removal

After the last run `ausearch -m avc -ts boot` found no denials, the
guest's `lo/queues/rx-0/rps_cpus` read `0` and `findmnt -t sysfs`
showed the one mount. The guest was powered off and removed: its
overlay, the cloud-init seed, the key and the staged binaries were
deleted, and no process named `qemu*` remained; bq4's base image
stays, read-only, its checksum unchanged.
