# Review fixes' root tests on el9 (task 4v4, 2026-12-08)

Part of [el9 runbook and record layout](../el9.md), in [Testing
strategy](../../testing.md).

The review fixes of tasks qu4, tu4, su4 and gu4 added or changed root
tests that had run only on the laptop's 7.3 kernel. This run has them
on Rocky 9.9, with the full-map measurement of `TestDismissedExecsHold`
and a probe, without iormesh code, of which time namespace the threads
of a process are in (for task 3v4). One test is not reliable on el9:
`TestSkippedProgramNamed` (task 5v4, below; its forcing was changed
after this run, [skip-forcing.md](skip-forcing.md)). The rest pass.

**The guest**: one temporary QEMU/KVM guest on the laptop (the owner's
yes for these tasks; no f3, no other qemu process at the time): 4 CPUs,
6 GiB, kernel 5.14.0-741.22.1.el9_9.x86_64, preemption mode `voluntary`
(`/sys/kernel/debug/sched/preempt`), SELinux enforcing, user-mode
networking, util-linux 2.37.4. It booted a copy-on-write overlay of
bq4's image, `Rocky-9-GenericCloud-Base-9.9-20261112.0.x86_64.qcow2`,
whose SHA-256 was computed again before and after and is
`4f88f420...6d50e`, equal to Rocky's CHECKSUM file (that file's
signature was checked in bq4, not again). Nothing was installed.
`ausearch -m avc -ts boot`, after the last run, found no denials (it
does not show those that a `dontaudit` rule hides).

**The binary**: the `./internal` test binary, built statically on the
7.3 laptop with the BPF object embedded (`mage bpfBuild`, then mage's
cgo environment plus `-tags netgo,osusergo -ldflags '-w -extldflags
"-static"'`), in a clean detached worktree at bf80b39; SHA-256
`f56b03cc...e4dbd`, compared in the guest with both BTF files. Main
moved to e9247c7 during the task: comments and docs only. It
was staged with `internal/testdata/btf/` under `/opt/4v4/internal` and
ran as root from there.

## The twelve tests, one run

`-test.v -test.count=1 -test.run` naming the twelve, exit status 0,
nothing skipped. It is the first load of the object with qu4's changes
(the exit hook's second drop, `iormesh_adopt`, `iormesh_word_stale`) on
el9: the 5.14 verifier accepts it.

| Test | el9 5.14 |
|---|---|
| `TestAdoptStaleExec` | pass (3.16 s) |
| `TestAdoptDismiss` | pass (3.19 s) |
| `TestDismissedExecsHold` (24 processes) | pass (3.12 s) |
| `TestAdoptExitRace` | pass (3.46 s) |
| `TestAdoptSweepTimeNS` | pass (3.01 s) |
| `TestEl9RecordLayout` | pass (0.67 s) |
| `TestStartFallback` (4 subtests) | pass (0.66 s) |
| `TestNetnsFallback` | pass (0.55 s) |
| `TestSeedPreopenedMPTCPListener` | pass (2.15 s) |
| `TestSeedKeepsLinksBounded` | pass (1.88 s) |
| `TestSkippedProgramNamed` | pass (9.74 s; first skip after 7.818 s) |
| `TestTimeNSOwnOffset` (3 subtests) | pass (0.03 s) |

`TestEl9RecordLayout` logged the record loads at 16 (id) and 24
(args/ret) with the trimmed el9 BTF and with the guest's own.
`TestTimeNSOwnOffset` logged `unshared, offset 0 ns`, `forked, offset
3600000000000 ns` and `nested, offset 3600000000000 ns`.

## Repeats

| Test | Runs | el9 5.14 |
|---|---|---|
| `TestAdoptExitRace` | 10 | 10 pass (5.10 to 5.85 s each) |
| `TestTimeNSOwnOffset` | 10 | 10 pass (0.02 to 0.03 s each) |
| `TestSkippedProgramNamed` | 10 | 7 pass, 3 fail as INCONCLUSIVE |

**`TestSkippedProgramNamed` fails about one run in three on el9** (task
5v4). Runs 1 to 3 of the ten failed, each alone in its message:
`INCONCLUSIVE: the kernel skipped no run of handle_inet_sock_set_state
in 30.031s over 2722 connections beside the guard holder, so nothing
was checked; skips seen: []` (the others: 30.024 s over 3215, 30.014 s
over 3116). The seven that passed, and the single run above, needed
this long to the first skip:

| Runs with a skip | First skip, min | median | max | Connections |
|---|---|---|---|---|
| 8 of 11 | 3.518 s | 21.45 s | 28.687 s | 351 to 2713 |

In order: 7.818 s (the single run), then 27.258, 4.41, 23.647, 28.687,
21.594, 3.518 and 21.314 s. Each of the eight named the program with 2
skipped runs, and a loss poll took 8 to 14 µs. On the laptop (7.3,
`full (lazy)`) the median was 0.24 s and the slowest 1.5 s, from which
the bound of 30 s comes; under el9's voluntary preemption the forcing
is about ninety times slower and the bound is at its edge. So an el9
root gate fails on this test by chance. Which way the skips came
(preemption or interrupt) was not looked at, and nothing was changed.

## The full map (`IORMESH_DISMISS_HELD=16500`)

Once on each kernel, the same binary, `-test.v`:

| Kernel | Result |
|---|---|
| el9 5.14 | pass (26.09 s) |
| laptop 7.3.4 | pass (32.33 s) |

The test's `measured:` line was the same on both, read from each log:
`measured: 16500 execs dismissed, 16384 NONE elements, 0 other, 117
drops, 1 not adopted`. The laptop run was `sudo -n -E` from the
worktree's `internal/`. In the guest, `pid_max` was 4194304 and
`threads-max` 44640, but the ssh login's `user-1000.slice` had
`pids.max` 14731, below the 16500 processes: it was set to `max` for
this run (the test was not tried without). Memory was no limit: 5170
MiB free before, 5157 after.

## The time-namespace probe (for task 3v4)

3v4's claim, from the upstream source: before Linux 6.2 an exec after
`unshare(CLONE_NEWTIME)` leaves the task in its old time namespace, and
every thread cloned later enters the children's, so a Go process would
have threads in two namespaces. **On this el9 kernel neither happens**:
it behaves as the 7.3 laptop does. Why (a backport is the likely
reason) was not looked up; a grep of `rpm -q --changelog kernel-core`
for `timens` found nothing.

The probe is a static Go program (`CGO_ENABLED=0`, go 1.27.4, written
for this run and not kept): the main goroutine locked to the leader in
`init`, three goroutines locked to their own threads. Each prints its
tid, `readlink /proc/thread-self/ns/time`, and `CLOCK_BOOTTIME` and
`CLOCK_MONOTONIC` read with the raw `clock_gettime` syscall
(`syscall.Syscall6`, no vDSO) beside the Go runtime's `nanotime`, which
reads `CLOCK_MONOTONIC` through the vDSO. Then it lists
`/proc/self/task/*/ns/time` and the two `/proc/self/ns` links. Run as
root, with util-linux 2.37.4 (el9) and 2.42.4 (laptop). "init" is
`time:[4026531834]`, the namespace of pid 1; "new" is the one
`unshare` made; the clock column is `CLOCK_BOOTTIME` against a plain
run at the same moment.

| Launch | Leader | Other threads | For children |
|---|---|---|---|
| A: plain | init, +0 | init, +0 | init |
| B: `unshare -T`, exec, no fork | new, +3600 s | new, +3600 s | new |
| C: `unshare -T --fork` | new, +3600 s | new, +3600 s | new |
| D: `unshare(2)` by itself, no exec | init, +0 | init, +0 | new |
| E: D, started as C | C's, +3600 s | C's, +3600 s | a third |

B and C are `unshare -T --boottime=3600 [--fork] -- probe`. In D the
probe's leader calls `unshare(CLONE_NEWTIME)` in `init` and writes
`boottime 3600 0` to its `timens_offsets`, as `TestTimeNSOwnOffset`'s
"unshared" side does. "For children" is `ns/time_for_children`.

The table is the same on el9 5.14.0-741.22.1 and on the laptop's
7.3.4, row by row. More of what was read:

- A `sleep 300` started with `unshare -T --boottime=3600 --` (no fork)
  had `ns/time` equal to `ns/time_for_children` and different from pid
  1's, on both kernels, and its `timens_offsets` said `boottime 3600`.
  `cat /proc/uptime` exec'd that way read 3641.39 where a plain one
  read 41.39 (laptop: 253972.75 and 250372.74), with and without
  `--fork`.
- In row D the probe's process had six threads before the
  `unshare` and got three more after it (tids 5027 to 5029 on el9):
  all nine links said init. The three threads that printed a clock
  there were older than the `unshare`; the newer ones' clocks were not
  read, only their links.
- With `--monotonic=7200` added, the raw and the vDSO `CLOCK_MONOTONIC`
  were equal on every thread and 7200 s ahead (el9: 7241.42 against
  41.41), so the vDSO page is the namespace's and agrees with the
  syscall. The boot clock was read raw only.

For 3v4: on Rocky 9.9's kernel a process is in one time namespace
after an exec, and threads share their leader's, so `boottime`'s read
of `/proc/self/ns/time` is every thread's there. The state
`TestTimeNSOwnOffset`'s "unshared" side makes (own namespace init,
children's another) exists on both kernels only between an `unshare`
and an exec, and the test passes in it. That an exec without a fork
keeps the init clock "on 5.14" ([decision
#68](../../decisions/decided/time-namespace.md)) holds for the
upstream source it was read from, not for this kernel.
Not probed: an upstream 5.14 or any kernel before 6.2 without the
change.

## Removal, and what did not run

The guest was powered off (`reboot: Power down` in its serial log), no
process named `qemu*` was left, the forwarded port was closed, and the
overlay, the cloud-init seed, the key and the staged files were
deleted; bq4's base image stays, read-only, its checksum unchanged.

**Not run**: the rest of the root BPF list and the integration gate at
this commit, a tracer session in a time namespace, any test on main's
e9247c7 itself (comments only since bf80b39), `TestSkippedProgramNamed`
with another bound or forcing, the full map more than once per kernel,
arm64 and real hardware.
