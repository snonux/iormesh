# `TestStreamSeqConcurrentSenders` forces its overlap (task zw4, 2026-12-11)

Part of [Testing strategy](../../testing.md).

`TestStreamSeqConcurrentSenders` failed once in 20 whole-binary runs
of the `./internal` root tests on el9
([task tw4](restarted-call.md#green)): `200 of 200 writes carried
tcp_seq, want some but not all`. This is its diagnosis and fix. **The
cause is in what the test left to the scheduler, not in the tracer:
no two writes of its two senders overlapped in that run, so every
write was entitled to its `tcp_seq` and got it. No product code
changes.** The test now makes two writes overlap in every run, so
both branches of the rule are exercised each time.

**The rule** the test checks: an unfolded send on a TCP socket
carries `args.tcp_seq` when `write_seq` moved by exactly the call's
bytes between its enter and its exit, and none when anything else
went through in between, "never a guess"
([schema/envelope.md](../../schema/envelope.md), `tcp_seq`;
`internal/c/tcpseq.c`, "The race"). The test holds each write that
carries one to the received stream (at that offset are exactly the
bytes the call wrote) and wants both kinds of write to occur. The
first check failed in no run of any log here or among task tw4's:
none has a `does not name its` line.

**The guest**: a long-running Rocky 9.9 VM (bhyve), not a guest of
this task's (nothing installed, started or reconfigured in it):
kernel 5.14.0-741.33.1.el9_9.x86_64, 4 CPUs, clocksource `hpet`, of
`hpet` and `acpi_pm` (`guest-before.txt`). One run at a time;
`series.log` has each series' exit status and the load averages
around it, and `series-commands.txt` their command lines. The task
was told to expect the clocksource `tsc` there; it found `hpet`, and
`tsc` is not among those the guest offers.

**The binaries**: the `./internal` test binary, built statically on
the 7.3 laptop as in [review-fixes.md](review-fixes.md), staged with
`internal/testdata/btf/` under `/opt/iormesh-zw4/<build>/internal`
and run as root from there; on the laptop the same files, from a
directory of the same shape (`laptop-series.log`).

| Build | Source | SHA-256 |
|---|---|---|
| head | 4663cc6 | `5ec9af8e...a81d6` |
| serial | 4663cc6 and `serial.patch` (not committed as code) | `314f44fb...6dc92` |
| serial2 | 4663cc6 and `serial2.patch` (not committed as code) | `993cb65a...f5a36` |
| fix1 | the fix's first form, `fix1.patch` on 4663cc6 | `791c585d...629ff` |
| fix2 | the fix on 4663cc6 (the task's branch commit) | `efda35c3...e1e879` |
| fix2serial | the same and `serial2.patch` | `2f6ef4db...1bc73` |
| fixserial | fix1 and `serial2.patch` | `baf6febc...f84d0` |

The branch commit's test file differs from fix2's in comment text
only, on the same lines: a build of it has fix2's checksum
(`builds-sha256.txt`, "final"). On main the fix is 6428483, a
cherry-pick onto later commits that change other files of the same
binary, so its build has another checksum: main as merged was run on
the laptop (the gates), not on el9.

The logs named below are in `spikes/s3/results-zw4/`;
`builds-sha256.txt` has the checksums, `run.sh` ran each series in
the guest, and `summarize.sh` printed the counts quoted here
(`summary.txt`).

## Red

The test alone, 100 times in one process (`-test.v -test.count=100
-test.run '^TestStreamSeqConcurrentSenders$'`), head build. Each run
is a child of its own with two senders of 100 writes of 64 KiB each:

| Where | Passed | Writes of 200 with `tcp_seq`: least, median, most |
|---|---|---|
| el9 (`head-senders-1.log`) | 100 of 100 | 101, 158, 195 |
| 7.3 laptop (`laptop-head-senders-1.log`) | 100 of 100 | 27, 54, 199 |

So the failure did not come back in these 200 runs, on either
kernel; task tw4 had it once in 50 runs alone on the same guest and
once in 20 whole-binary runs (its `diag-senders-1.log` and
`diag-whole-20.log`). The laptop's 199 is one write from it. Nothing
bounds the count: how many writes overlap is up to the scheduler and
to how fast the test reads.

By construction, then. `serial2.patch` makes the child's two senders
take turns, each on a thread of its own from the start: sender 1
writes its first byte after sender 0's last. No write can overlap
another, and the tracer owes every one its `tcp_seq`. The old test,
20 times:

| Where | Failed | Message |
|---|---|---|
| el9 (`serial2-senders-1.log`) | 20 of 20 | `200 of 200 writes carried tcp_seq, want some but not all` |
| 7.3 laptop (`laptop-serial2-senders-1.log`) | 20 of 20 | the same |

That is the whole-binary run's failure, every time: the test fails
whenever no two writes overlap, and the tracer is right when it
does. (`serial.patch`, the first attempt, ran the senders one after
the other without holding their threads; in 7 of its 20 runs on el9
both got the same thread and the test stopped earlier, at `200 write
events, want 100 calls`; the other 13 failed as above.
`serial-senders-1.log`.)

## Fix

The test reads nothing from the connection until both senders sleep
inside a `write` at once (`waitSendersBlocked`). It reads each child
thread's `/proc/<pid>/task/<tid>/syscall`, which names the syscall
of a thread that sleeps in one and says `running` otherwise, and the
two context switch counts of its `status`; it goes on when two
threads sleep in a `write` and, 20 ms later, still do with the same
counts. A thread that had run in between would have been switched in
and, to sleep again, out, which counts: so each slept through those
20 ms in one call it has begun and not finished. With nobody
reading, that is both senders waiting for buffer space.

Why this makes a write without `tcp_seq` certain: of the two calls,
take the one that began later. The earlier one has bytes left to
queue, and so has the later one. Whichever queues its next bytes
first does so between the other call's enter and exit; that call
then sees `write_seq` move by more than its own bytes and gets no
`tcp_seq`.

Writes with `tcp_seq` are left to the run as before: once the test
reads, most writes find room and overlap nothing. The least in the
series below is 20 of 200.

The stream (13.1 MB) must not fit the connection's send and receive
buffers, or the senders finish instead of blocking; the test then
fails after 10 s and says so. Here they were far from fitting: both
senders slept 21 to 47 ms after the connect, the 20 ms included.

The fix's first form (fix1) compared only the `syscall` lines of the
two samples. Its negative run printed one
(`fixserial-senders-1.log`), and a sender's line is the same for
every one of its writes (the buffer is on its stack, at one
address): equal lines did not show that a thread had stayed in one
call. The counts do. fix1's series passed all the same and are kept
as they ran.

## Green

The test alone, 100 times in one process, as in the red series:

| Where, build | Passed | With `tcp_seq`: least, median, most | Both asleep after: least, median, most |
|---|---|---|---|
| el9, fix2 (`fix2-senders-1.log`) | 100 of 100 | 115, 158, 192 | 21.3, 23.7, 47.3 ms |
| 7.3 laptop, fix2 (`laptop-fix2-senders-1.log`) | 100 of 100 | 20, 138, 197 | 21.7, 23.1, 42.3 ms |
| el9, fix1 (`fix1-senders-1.log`) | 100 of 100 | 118, 157, 185 | not logged |
| 7.3 laptop, fix1 (`laptop-fix1-senders-1.log`) | 100 of 100 | 20, 162, 199 | not logged |

On el9 a run took 2.44 s before (median of the 100) and 2.49 s
after. The laptop ran other agents' and another project's tests
beside both fix series (load averages 7 to 18, `laptop-series.log`;
2 to 4 beside the head series), so its higher medians after the
change are not the change's alone, and its run times are not
compared.

The negative, the new test over the serialized senders (fix2serial,
2 runs each): `the child's 2 senders did not all block in a write
within 10s of an unread connection`, 2 of 2 on el9
(`fix2serial-senders-1.log`) and 2 of 2 on the laptop
(`laptop-fix2serial-senders-1.log`), with the one sleeping sender
named. Where the overlap cannot be had, the test says that and not
that the tracer is wrong.

The whole binary on el9, 10 runs each (`-test.v -test.count=1`):

| Build | Runs with every test passed | This test's writes with `tcp_seq` |
|---|---|---|
| fix2 (`fix2-whole-1.log` to `-10.log`) | 10 of 10 (118 tests) | 147 to 189 |
| fix1 (`fix1-whole-1.log` to `-10.log`) | 10 of 10 (118 tests) | 127 to 186 |

## The child's `GODEBUG=asyncpreemptoff=1`

Task tw4 set it on the child between its two series of 50; the head
build here has it. Writes with `tcp_seq`, least, median, most:

| Where | Without it (tw4, 50 runs) | With it (tw4, 50 runs) | With it (head, 100 runs) |
|---|---|---|---|
| el9 | 65, 150, 200 | 98, 157, 199 | 101, 158, 195 |
| 7.3 laptop | 32, 59, 164 | 18, 60, 140 | 27, 54, 199 |

The medians did not move on either kernel. Whether the setting
makes a run without any overlap rarer was not established: one such
run in 50 without it and none in 150 with it, on el9, is too few to
tell, and with the overlap forced the test no longer depends on it.

## What is not shown

- A run of the new test in which, but for the wait, no two writes
  would have overlapped: none came in the head series either. That
  such a run passes rests on the reasoning above and on the two
  constructed cases, not on one observed.
- A host whose socket buffers hold the whole stream: the test fails
  there by its own message. Not tried.
- Two senders that both sleep 20 ms in a `write` for another reason
  than buffer space. The reasoning needs only that both calls are
  begun and unfinished at one moment, which holds then too.
- aarch64.

## Removal

`/opt/iormesh-zw4` was removed after the last run, and the empty
`/tmp/hsperfdata_root` the whole-binary runs' Java tests had left
(no kept file shows it there; both checks show it absent);
`/run/iormesh` did not exist. `guest-after.txt`, taken after the
removal, differs from `guest-before.txt` in the staging directory
(the first check ran with it already made, empty but for the
script) and in the load line: `/tmp` has the same 14 entries, no
process of the runs is left, nothing is pinned in `/sys/fs/bpf`, the
programs are the guest's own 12 with the ids they had, the loopback
is unsteered, `tcp_fin_timeout` is 60, the clocksource `hpet`. The
load line counts 261 tasks for 156; `guest-tasks-after.txt` shows
kernel worker threads the kernel started during the runs and had
not yet retired, and no process of this task's.

Stripped from the kept files: the names of the five `/tmp` entries
that belong to other sessions in the guest (numbered instead, the
same in both files), the ids in the `systemd-private-*` names, and
in `guest-tasks-after.txt` each kernel worker's number and work
queue. The laptop's state is kept as its kernel, clocksource, buffer
sizes and CPU count only (`laptop-facts.txt`).
