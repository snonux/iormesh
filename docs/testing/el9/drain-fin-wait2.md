# `TestDrainMarkAfterEnd` on el9 (task wv4, 2026-12-10)

Part of [Testing strategy](../../testing.md).

`TestDrainMarkAfterEnd` failed in 3 of 6 whole-binary runs of the
`./internal` root tests on el9
([task pv4](sockseq-stress.md#another-test-failed-testdrainmarkafterend-task-wv4)).
This is its diagnosis and fix. **Both causes are in what the test
assumed of the kernel, not in the tracer: no record was lost
uncounted, and the drain mark and the close accounting are
unchanged.** The test now sets up its two processes so that neither
cause can decide a run:

1. The kernel keeps a closed socket in FIN_WAIT2 for
   `tcp_fin_timeout` (60 s) when the FIN's acknowledgement is
   processed while the socket's `close()` still owns it. The test
   waited 15 s for a close that the kernel had put off for 60.
2. The acknowledgements arrive in softirqs on the exiting target's
   CPU, on top of its own runs of `handle_inet_sock_set_state`, and
   the kernel skips those runs (the program's own guard, decisions.md
   #71). The test calls such an attempt INCONCLUSIVE and measures
   again, at most three times; in this guest three in a row were
   common.

**The guest**: a long-running Rocky 9.9 VM (bhyve), not a guest of
this task's (nothing installed, started or reconfigured in it):
kernel 5.14.0-741.29.1.el9_9.x86_64, 4 CPUs, SELinux enforcing
(`guest-before.txt`); its clocksource is `hpet`, as measured in
[task qv4](network-only-tracer-cpu.md) (4.4 µs a read). One run at a time;
the load averages before and after each series are in `series.log`.

**The binaries**: the `./internal` test binary, built statically on
the 7.3 laptop as in [review-fixes.md](review-fixes.md), staged with
`internal/testdata/btf/` under `/opt/iormesh-wv4/<build>/internal`
and run as root from there, every run a process of its own:

| Build | Source | SHA-256 |
|---|---|---|
| head | 8ca734a | `cd84c1db...10f02` |
| diag | 8ca734a and logging in the test (not committed) | `c235d805...dab4b` |
| fin | the commit's `tcp_fin_timeout` setting alone | `57bb1356...64313` |
| steer | both changes, before the last comment edits | `8a2a3e11...e241e` |
| fix | this task's commit | `f3601f61...09724` |

The logs named below are in `spikes/s3/results-wv4/`, the three
largest gzipped; `builds-sha256.txt` has the checksums as the builds
printed them (diag's and steer's lines were copied into it by hand),
`run.sh` and `trace.sh` are what ran each series in the guest.

## The pinned tracepoint set on el9 (task nv4's open check)

8ca734a holds task nv4's regenerated handlers (Linux 7.3's
tracepoint set, two `fchroot` handlers), which no el9 kernel had
loaded. The head build ran whole three times (`-test.v
-test.count=1`; `head-whole-1.log` to `-3.log`): **the object loads
on 5.14 in every test that loads it, and no test but
`TestDrainMarkAfterEnd` fails.**

| Run | Pass | Fail | Skip | Failed |
|---|---|---|---|---|
| 1 | 115 | 1 | 0 | `TestDrainMarkAfterEnd` |
| 2 | 115 | 1 | 0 | `TestDrainMarkAfterEnd` |
| 3 | 116 | 0 | 0 | |

Three runs before these had the BTF files staged one directory too
deep, a mistake of this task's staging: `TestEl9RecordLayout`,
`TestStartFallback/el9` and `TestNetnsFallback` failed on the
missing file, 112, 112 and 113 of 116 passed, and
`TestDrainMarkAfterEnd` failed in two of them
(`head-misstaged-1.log` to `-3.log`). They are kept for the drain
test's failures only.

## Red: the test alone, with logging

The diag build logs each unclosed socket's state records and, when
closes are missing, the kernel's own view of the holder's namespace
(`nsenter --net=... ss -tanoei`). Alone, 50 times in one process
(`-test.v -test.count=50 -test.run '^TestDrainMarkAfterEnd$'`;
`diag-alone-1.log`): **39 of 50 failed**, in 78 attempts.

| What an attempt showed | Attempts of 78 |
|---|---|
| a second socket left in FIN_WAIT2 | 35 |
| skipped runs of `handle_inet_sock_set_state` | 55 |
| neither: all 99 closes, no skip | 11 |

35 runs ended on a second FIN_WAIT2 socket, 4 on three inconclusive
attempts in a row, 11 passed.

## Cause 1: FIN_WAIT2 for `tcp_fin_timeout`

`ss` shows the second socket as what the tracer's final snapshot
said it was, an orphan in FIN-WAIT-2 that is not a time-wait socket,
on a keepalive timer:

- the socket the test makes linger (`TCP_LINGER2` 100 s, of which
  the kernel keeps 40 in this state): `timer:(keepalive,24sec,0)`
  in each of the 67 listings;
- the 43 others: `timer:(keepalive,44sec,0)`, every one. The
  listing is taken some 16 s after the close (the test's 15 s wait
  first), so the timer was armed for 60 s: the namespace's
  `tcp_fin_timeout`.

Their state records are complete up to there: FIN_WAIT1, then
FIN_WAIT2 0.14 to 3.0 ms later (the `DIAG socket` lines of the 121
sockets left in that state, the lingering ones among them), and 12
of the 35 attempts had no skipped run at all. Nothing was lost; the
socket had not closed.

Who arms that timer was read with bpftrace beside 8 more runs
(`keepalive.bt`, a kprobe on `inet_csk_reset_keepalive_timer` that
prints the length, the socket's owner bit, its dead flag and state,
and the kernel stack; `diag-bt.txt`, `diag-traced.log`). 12 calls
armed 60,000 jiffies on a dead, owned socket in FIN_WAIT2, all from
`tcp_rcv_state_process` under the exiting target's `tcp_close`:

- 8 through `release_sock`, called by `tcp_close` after
  `__tcp_close` returned, and one more whose stack is cut by another
  line. Those are the 9 sockets `ss` listed with 44 s in these runs;
- 3 through `__release_sock` in `__tcp_close`, which then looks at
  the state itself and makes the time-wait socket.

That is the kernel's own "bad case" (`tcp_input.c`, the FIN_WAIT1
branch of `tcp_rcv_state_process`: a dead socket that is owned gets
the keepalive timer for `tcp_fin_time`, not a time-wait socket). An
acknowledgement that arrives while `tcp_close` owns the socket waits
in its backlog. `__tcp_close` empties the backlog once and deals
with what it finds; one that arrives after that is processed by
`tcp_close`'s final `release_sock`, where nothing looks again. The
window is short, but in this guest the exit of a process with 100
connections hits it in nearly half the attempts: the holder
acknowledges a FIN a little later, in a softirq on the target's CPU
(the records' 0.14 to 3.0 ms), and that softirq can only run where
the close lets softirqs in again. Why it is this often was not
measured further. The 7.3 source has the same branch; how often 7.3
takes it was not measured either.

**What the tracer does with such a socket** is right: it reports
FIN_WAIT1 and FIN_WAIT2, no close, and the final snapshot names it
in state 5 with its owner. The test's "one socket lingers" was the
assumption that failed.

**Fix**: the holder sets its namespace's `tcp_fin_timeout` to 3 s
(`drainFinTimeout`). The kernel then resets and closes such a socket
after 3 s, and the test still requires its close record with the
other 98, inside the same 15 s. With this change alone (the fin
build, 50 runs, `fin-alone-1.log`): no attempt of 100 left a second
socket in FIN_WAIT2, against 35 of 78 before. 14 of the 50 runs
still failed, each on three inconclusive attempts: cause 2.

## Cause 2: softirqs on top of the target's own runs

64 of those 100 attempts, and 55 of the 78 before, had skipped runs
of `handle_inet_sock_set_state`, two for each missing close
(FIN_WAIT2 and CLOSE): 2 to 120 an attempt. This is decision #71's
own guard, as measured there: a state change in softirq on top of a
run of the same program on that CPU is skipped and counted. Here the
run underneath is the exiting target's, for the FIN_WAIT1 of the
next socket it closes, and the softirq is the timer that sends the
holder's acknowledgements and the receive path behind it, all on the
target's CPU, because loopback processes a segment where it was
sent (that reading of the path is from the upstream 5.14 source, not
traced here). Why this guest has so many, by reasoning and not by a
measurement: the program's run reads the clock, and a read of `hpet`
is an exit to the hypervisor that takes microseconds, so a run is
long against the rest of a close, and a timer interrupt that fell
due meanwhile is taken inside it.

The skips are counted and named (`skipped_runs`); the test has
always called such an attempt INCONCLUSIVE. What it could not do is
measure: at 64 of 100 attempts, three in a row are no accident.

**Fix**: the holder steers its loopback's receive side to one CPU
(`rps_cpus`, the code `TestSkippedProgramNamed` uses to force a
skip), and the target is started on the other CPUs only. Segments
between the two are then processed on a CPU where the target never
runs, so no state change a received segment causes can land on top
of its closes. A host with one CPU runs unsteered, as before, and
the test logs that.

This changes where the kernel does the work, not what the test
requires: 99 close records, one socket in FIN_WAIT2 in the final
snapshot, no record of the target's own after the mark, no loss.
The inconclusive rule stays for the skips no test can rule out.

## Green

The fix build, the same guest, one series after the other:

| Series | Command line | Result |
|---|---|---|
| Alone | `-test.v -test.count=50 -test.run '^TestDrainMarkAfterEnd$'` | 50 of 50, each at its first attempt, no skipped run (`fix-alone-1.log`) |
| The whole binary, 20 runs | `-test.v -test.count=1` | `TestDrainMarkAfterEnd` passed in 20 of 20, each at its first attempt, no skipped run (`fix-whole-1.log` to `-20.log`) |

The steer build had the same 50 of 50 alone before
(`steer-alone-1.log`). In 47 of the fix build's 50 runs alone some
closes came after the mark, where the unsteered runs had nearly all
before it: the softirqs are no longer made inside the target's exit.

**The 20 whole-binary runs were not all clean: 16 passed all 116
tests, 4 failed on another test, observed here and not diagnosed:**

| Run | Failed | Message |
|---|---|---|
| 4 | `TestFdFilterKeepsPipesWithIPC/probe_walk` | `events on the socket: [close connect connect fcntl ...]`, a second connect (`fdfilter_root_test.go:202`) |
| 14 | `TestFdFilterSocketsOnly/probe_walk` | the same (`fdfilter_root_test.go:183`) |
| 10 | `TestForkClassPidNS` | `class 3: the exit record of 38 has class 0` |
| 17 | `TestForkClassPidNS` | the same, of 39 |

Neither was seen in the whole-binary runs before this change (task
pv4's six, and the six of the head build above, three of them with
the staging mistake). Twelve runs do not show that they are older,
and both tests run after `TestDrainMarkAfterEnd` in the binary: that
its new setup (the steering, a child started from a pinned thread)
has a part in them is not excluded. Filed as tasks tw4 (the second
connect) and uw4 (the exit record's class), and diagnosed there:
[a call the kernel restarted](restarted-call.md) and
[a second group-dead exit record](late-group-dead.md), both the
tests' assumptions; this change has no part in the first, and none
was found in the second.

## What is not shown

- Whether a run with the fix ever took cause 1's path: the test
  does not log how late a close came, and steering makes the window
  smaller (the acknowledgement is processed on another CPU). The fin
  build's 100 attempts without a second FIN_WAIT2 socket, against
  35 of 78 before, are the evidence that the setting works.
- Cause 2's rate on other el9 hosts. A clock that is cheap to read
  (`tsc`, `kvm-clock`) makes the program's run short; decision #71
  has the figures of such hosts. The product is unchanged: an exit
  with many connections on a host like this guest loses FIN_WAIT2
  and CLOSE records of them as counted skips.
- 7.3: the laptop's root gate (`mage bpfRootTest`) passes with the
  fix in two runs, the test at its first attempt in both (8 closes
  before the mark and 91 after it, then 99 and 0); those runs'
  output is not among the kept logs, and no series was run there.
- `mage testRace` under the laptop's 6 GiB cap: every package up to
  `internal/redact` passes, `./internal` among them, then
  `internal/release` is killed at the cap (alone, too; task ww4). It
  builds nothing this change touches. That run's output is not among
  the kept logs.
- aarch64.

## Removal

`/opt/iormesh-wv4` was removed after the last run, and the empty
`/tmp/hsperfdata_root` the Java tests had left. The checks after it
(`guest-cleanup.txt`): no process of the runs, no file pinned in
`/sys/fs/bpf`, none of the tracer's programs or maps and no kprobe
program loaded, no cgroup or mount of the runs, the host's own
loopback unsteered (`rps_cpus` 0) and its `tcp_fin_timeout` 60, no
network namespace but the host's and `irqbalance`'s, nothing in
`/tmp` newer than the first run.
