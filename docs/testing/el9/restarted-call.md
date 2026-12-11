# A second `connect` in the fd-filter tests (task tw4, 2026-12-11)

Part of [Testing strategy](../../testing.md).

`TestFdFilterSocketsOnly` and `TestFdFilterKeepsPipesWithIPC` each
failed once in 20 whole-binary runs of the `./internal` root tests on
el9 ([task wv4](drain-fin-wait2.md#green)): `events on the socket:
[close connect connect fcntl ...]`, a second `connect` event where
the child makes one call. This is its diagnosis and fix. **The cause
is in what the test assumed of its child, not in the tracer: the
kernel ran the child's `connect` twice, after a signal of the Go
runtime's, and the trace says so, as decided
([decisions.md #7](../../decisions/open.md)). No record is
duplicated, and no product code changes.** The descriptor filter has
no part in it, nor has task xv4's change of its exit handlers
(5310085, in every build here: `connect` is not one of the nine
calls whose handlers it changed, and bpftrace's own probe sees the
first run end with -512), nor task wv4's test change: the same
happens on Linux 7.3, and in a run of these two tests alone.

**The guest**: a long-running Rocky 9.9 VM (bhyve), not a guest of
this task's (nothing installed, started or reconfigured in it):
kernel 5.14.0-741.29.1.el9_9.x86_64, 4 CPUs, clocksource `hpet`
(`guest-before.txt`). One run at a time; `series.log` has each
series' exit status and the load averages around it, and
`series-commands.txt` their command lines. Its owner restarted it
near the end, into another kernel: see "Removal" for which series
that touches.

**The binaries**: the `./internal` test binary, built statically on
the 7.3 laptop as in [review-fixes.md](review-fixes.md), staged with
`internal/testdata/btf/` under `/opt/iormesh-tw4/<build>/internal`
and run as root from there. The same files ran on the laptop, from
the checkout's `internal/`.

| Build | Source | SHA-256 |
|---|---|---|
| diag | 5310085 and `diag.patch` (not committed as code) | `f3fba739...14e73` |
| tol | 5310085 and the test's new reading of a restarted call alone | `5fbe52be...e7613` |
| fix | this task's commit and task uw4's | `890a806b...049e3` |

The logs named below are in `spikes/s3/results-tw4/`, the largest
gzipped; `builds-sha256.txt` has the checksums, `run.sh` ran each
series in the guest, `restart.bt` is the bpftrace script.

## Red: the two tests alone

The diag build prints every event on the child's socket when the
kinds are not the expected ones. The two tests alone, 100 times in
one process (`-test.v -test.count=100 -test.run
'^(TestFdFilterSocketsOnly|TestFdFilterKeepsPipesWithIPC)$'`), which
is 400 subtests, each with a child of its own:

| Where | Failed subtests | Which call was there twice |
|---|---|---|
| el9 (`diag-fdfilter-1.log`) | 7 of 400 | `connect`, 7 times |
| 7.3 laptop (`laptop-diag-fdfilter-1.log`) | 2 of 400 | `connect` once, `read` once |

On el9 the seven are five `probe walk` and two `typed walk`
subtests, of both tests: wv4's two, both `probe walk`, were no
pattern. In each of the nine the first of the two events has the
return value -512, the kernel's `ERESTARTSYS`, and the second the
call's real result:

| | First event | Second event |
|---|---|---|
| el9, `connect` (7) | ret -512 after 157 to 242 µs | ret 0 after 3.5 to 10 µs |
| 7.3, `connect` | ret -512 after 90 µs | ret 0 after 0.7 µs |
| 7.3, `read` | ret -512 after 8.6 µs | ret 7 after 17 µs |

Both events are on the child's one thread, the second call's start
6 to 25 µs after the first one's end; one connection (one `conn_id`), its bytes
exact, no exit without its enter. -512 never reaches a program: the
kernel returns it inside, to itself, when a signal interrupts a call
that may be run again, runs the signal's handler and then the call
once more. The syscall tracepoints fire for both runs.

## Cause: the Go runtime's preemption signal

Which signal, with bpftrace beside 60 more runs of the two tests
(`restart.bt`: every syscall exit of a thread of the test binary
with a restart code, and every signal delivered to one, with the
handler's flags; `diag-bt.txt`, `diag-traced-1.log`). 2 of the 240
subtests failed, both on a restarted `connect`, and both exits are
followed by one delivery to that thread, 16 and 18 µs later:

```
227752244610072 exit pid=1114828 tid=1114828 syscall=42 ret=-512
227752244627774 deliver pid=1114828 tid=1114828 sig=23 code=-6 sa_flags=0x1c000004
```

Signal 23 is SIGURG, code -6 is `SI_TKILL` (sent to one thread with
`tgkill`), and the handler's flags have `SA_RESTART` (0x10000000):
that is how the Go runtime asks a thread to yield (asynchronous
preemption), and why the kernel runs the call again and the program
sees nothing. The script saw 8,625 such deliveries to the test
binary's processes in those ten minutes; two met a blocking
`connect` (syscall 42). The other 1,390 restart exits it printed are
futex and nanosleep calls of the Go runtime's own (syscalls 202 and
35), which the tests' attach sets do not trace.

The child waits for its go line in a blocking read, then connects
with a blocking `connect` on a locked thread
(`streamseq_child_test.go`); the signal that met the connect came in
that moment. Why the runtime sends one just then was not traced
further. On el9 the first `connect` had slept 157 µs and more when
the signal came; that the handshake takes that long there (the
tracer's own clock reads, 4.4 µs each on `hpet`, are in it) is why
the call is hit more often than on the laptop, by reasoning and not
by a measurement.

**What the tracer does with such a call** is what was decided: "a
restarted call stays two rows, the first with its restart code"
(decision #7's note on ior's restart fold, which is not lifted).
The test's "every call once" was the assumption that failed.

## Fix

1. `startSeqChild` starts every child of the seq scenarios with
   `GODEBUG=asyncpreemptoff=1`, as `startClassWorker` has done since
   task os4 for the same signal. The runtime then sends the child's
   threads no signal of its own, and each call the scenario makes is
   one row. This covers all scenarios of that child (stream
   sequences, msghdr calls, `MSG_PEEK`, the fd filter), which all
   count on it.
2. `fdFilterRun.kindsOn` no longer counts a restarted call's first
   row (ret -512 to -514, -516) as a call of the child's, and
   `requireSocketEvents` logs each such row. That is what a row with
   a restart code means whatever signal caused it;
   `TestKindsOnRestartedCall` pins it without root, and that a second
   row with any other result (-EINTR, a second success) still counts
   as a second call.

## Green

The two tests alone, 100 times in one process (400 subtests), as in
the red series:

| Where, build | Passed | Restarted calls logged |
|---|---|---|
| el9, tol (`tol-fdfilter-1.log`) | 400 of 400 | 2: a `connect` after 210 µs, a `readv` after 8.8 µs |
| el9, fix (`fix-fdfilter-1.log`) | 400 of 400 | 0 |
| 7.3 laptop, fix (`laptop-fix-fdfilter-1.log`) | 400 of 400 | 0 |

The tol build shows the new reading on real records: two restarted
calls came, were counted once, and their runs passed. The fix build
shows the cause gone: no restarted call in 400 children, where the
diag build had 7 in 400 and the tol build 2.

The whole binary, 20 runs each (`-test.v -test.count=1`):

| Build | Runs with every test passed | The others |
|---|---|---|
| diag (`diag-whole-1.log` to `-20.log`) | 17 of 20 (116 tests) | run 1: `TestFdFilterSocketsOnly/typed_walk`, a restarted `connect` (ret -512 after 208 µs); run 13: `TestFdFilterOffByDefault`, the same (204 µs); run 20: `TestStreamSeqConcurrentSenders`, below |
| fix (`fix-whole-1.log` to `-20.log`) | 20 of 20 (118 tests, the two new ones among them) | none; no restarted call logged |

So the second `connect` came in 2 of 20 runs before, as in wv4's 20,
and in none of 20 after.

`TestStreamSeqConcurrentSenders` runs the same child and wants some
of its two senders' writes to interleave, so it was run alone, 50
times, with and without the change (`-test.count=50`):

| Where | Build | Passed | Writes of 200 with `tcp_seq`: least, median, most |
|---|---|---|---|
| el9, after its restart (below) | diag (`diag-senders-1.log`) | 49 of 50 | 65, 150, 200 |
| | fix (`fix-senders-1.log`) | 50 of 50 | 98, 160, 199 |
| 7.3 laptop | diag (`laptop-diag-senders-1.log`) | 50 of 50 | 32, 59, 164 |
| | fix (`laptop-fix-senders-1.log`) | 50 of 50 | 18, 60, 140 |

The test fails when all 200 carry it, which is what run 20 of the
diag build's whole-binary series did, and one of its 50 runs here.
In the whole-binary runs the counts were 127 to 200 with the diag
build and 91 to 199 with the fix build. On el9 the test is close to
that bound with or without the change, which does not move it;
[task zw4](forced-overlap.md) made the test force the overlap.

## What is not shown

- Why the Go runtime signals the child's thread in that moment, and
  how often on other hosts: the runtime's side was not traced. The
  setting turns the signal off whatever its reason.
- Other signals. A signal from outside the child (none is sent by
  the tests) restarts a blocking call the same way; the fd-filter
  tests then count the call once, the other seq tests have no such
  reading.
- The other seq scenarios' tests under a restarted call: none of
  them failed on one in the 20 whole-binary runs before the change;
  whether each would have was not tried.
- aarch64.

## Removal

`/opt/iormesh-tw4` was removed after the last run, and the empty
`/tmp/hsperfdata_root` the Java tests had left. **The guest was
restarted by its owner at the end**, not by this task: after the
last whole-binary run of the fix build (`series.log`: 08:31:15 by
the guest's clock) and before the two
`TestStreamSeqConcurrentSenders` series, which therefore ran on
its new kernel, 5.14.0-741.33.1.el9_9, with the clocksource `tsc`.
Every other series here ran on 741.29.1 with `hpet`. (The run
that was starting when the guest went down was started again
afterwards; no kept log shows that.) `guest-after.txt`, taken
after the
removal, differs from `guest-before.txt` in what a restart changes
(kernel, clocksource, the ids of the guest's own 12 cgroup
programs, the namespaces' numbers) and in two more entries in
`/tmp` (14 for 12). The root tests make their `t.TempDir()`
directories in `/tmp` and remove them, and the Java tests leave
`hsperfdata_root` there, which was removed. Which two entries are
new since the first check, and so whether they are this task's,
was not established: the state check counts the entries and does
not name them, and the connection was closed by then. No
process of the runs, nothing pinned in `/sys/fs/bpf`, no program
but the guest's own, the loopback unsteered, `tcp_fin_timeout` 60.

One fix series was started and stopped before this one (`series.log`:
"aborted fix series"): its binary had the two new tests that need no
root in the root tests' files, which a gate refuses; they moved to a
file of their own, the binary was built again, and every fix series
here is of that build.
