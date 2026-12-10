# A dropped call's exit reads no clock (task xv4, 2026-12-10)

Part of [el9 runbook and record layout](../el9.md), in [Testing
strategy](../../testing.md).

In a run with `-no-trace-families file` (decision
[#72](../../decisions/decided/workload-overhead.md)) the enter
handler of a file's `read` drops the call before its clock read, but
the exit handler read the clock and only then found the enter's
verdict. [Task qv4](network-only-tracer-cpu.md) inferred that this
one read was most of what a dropped call cost a JVM on a guest whose
clocksource is `hpet`. This task moved the verdict ahead of the read
and measured both builds. **On the el9 guest (`hpet`) a dropped call
added 0.66 µs of CPU to the JVM where it added 7.51 µs (1 thread;
0.66 against 6.55 µs at 4), and the burst's wall time under a
network-only tracer fell from 7.5 to 1.6 times the untraced one. A
traced call, the tracer's CPU and the events are unchanged. On a
laptop whose clocksource is `tsc` (kernel 7.3, not el9) the two
builds do not differ outside the runs' spread.**

## The change

The exit handlers of the nine calls the descriptor filter judges
(`read`, `write`, `readv`, `writev`, `close`, `dup`, `dup2`, `dup3`,
`fcntl`) look the thread's enter state up themselves, return for a
dropped call, and only then read the clock; the exit hook goes on
with the state that lookup found (`ior_exit_enter_state`,
`ior_exit_was_filtered` and `ior_on_syscall_exit_judged` in
`internal/c/filter.c`; `renderPlainExitHook` in
`internal/generate/fdfilter.go`). Every other exit handler is
unchanged.

What uses the exit's time, and what became of it:

- A kept call's exit record and its duration in the kernel aggregate
  use the handler's one reading, as before. In the nine handlers it
  is taken after the lookup instead of before it; in a default run
  that lookup finds nothing (rate 1 writes no state for these calls).
- A folded `read` or `write` (`iormesh_rw_on_exit`) and a stream's
  sequence record (`iormesh_seq_on_exit`) get the same reading as
  before, after the same hook.
- A dropped `read` or `write` used to go through
  `iormesh_rw_on_exit` with the verdict "not sent", which cleared
  the fold's in-flight markers; it now returns before. Its enter
  returned before `iormesh_rw_on_enter`, so no marker of that call
  exists. A marker left by an earlier call whose exit program the
  kernel skipped is reset by the thread's next kept `read` or
  `write` at its enter, as it would be without any dropped call in
  between.
- The exits that take a stashed pointer, `io_uring_register`'s and
  the lifecycle programs do not belong to the nine and read the
  clock where they did.

Tests: `TestFdFilterVerdictBeforeTheExitClock` (the order in the
committed handlers; it failed before the change), the checker of
`TestGeneratedArtifactReadsTheClockOnce` and its mutations, and the
host-compiled accounting harness's scenario "judged exit drops a
filtered call before the clock" with four mutations of the new
functions (`internal/generate`). In the kernel: the four
`TestFdFilter*` root tests on the 7.3 laptop (`mage bpfRootTest`)
and on the el9 guest (below).

## Method

[Task qv4's](network-only-tracer-cpu.md): `spikes/s3/measure.sh`,
mode `traced`, `S3_OPS=500000` (1,000,000 file reads and writes),
`S3_THREADS="1 4"`, the tracer pinned to CPU 3 and the burst JVM to
CPUs 0 to 2, `S3_TIME` a static `cputime`. Two static builds of the
tracer from the 7.3 laptop: **before**, a clean worktree at 1776a2d,
and **after**, the same commit with this change; rebuilding the
committed tree gives the measured binary's checksum
(`builds-sha256.txt`). Four configurations (network-only and
default, unfolded and folded), each with both builds one after the
other, the order of the builds alternating by round, 7 rounds: 56
calls of the script, all with exit status 0. Each figure is the
median of 7 runs with the range behind it. "Added per call" is the
traced burst's CPU less that of the untraced burst the same call of
the script ran before it, over the 1,000,000 calls.

Everything is in `spikes/s3/results-xv4/`: the scripts (`series.sh`,
`collect.sh`, `summarize.py`, `facts.sh`, `state.sh`,
`clockcost.py`), and per host the samples (`BUILD-CONFIG/samples.txt`,
the rounds concatenated), `log.txt` and `summary.txt`, which is
`summarize.py`'s output and holds every figure below.

## The el9 guest (`hpet`)

A long-running Rocky 9.9 VM (bhyve), the guest of task qv4: Intel
N100, 4 vCPUs, kernel 5.14.0-741.29.1.el9_9.x86_64, SELinux
enforcing, OpenJDK 27.0.1, work directories on xfs, clocksource
`hpet` (`el9/guest-facts.txt`). A `clock_gettime(CLOCK_MONOTONIC)`
from python cost 4.28, 4.31 and 4.31 µs in three runs before the
series, a `getppid` 0.44 to 0.45 µs. Its load average was 0.00
before the series and 0.19 to 1.66 during it (`el9/log.txt`). The
series ran 22:28 to 22:52 UTC.

A dropped call (network-only; the trace holds 3 events in every
run, none lost):

| Configuration | Threads | Added per call, before | after | Wall over untraced, before | after |
|---|--:|--:|--:|--:|--:|
| unfolded | 1 | 7.51 µs (7.21–8.18) | **0.66 µs** (0.62–0.79) | 7.51× | 1.56× |
| unfolded | 4 | 6.55 µs (6.51–6.70) | **0.66 µs** (0.50–0.76) | 5.63× | 1.45× |
| folded | 1 | 7.52 µs (7.33–8.06) | **0.67 µs** (0.52–0.75) | 7.58× | 1.58× |
| folded | 4 | 6.70 µs (6.53–6.82) | **0.73 µs** (0.63–0.79) | 6.21× | 1.59× |

A traced call (default; 1,000,055 events at 1 thread and 1,000,076
at 4 unfolded, with both builds, none lost):

| Configuration | Threads | Added per call, before | after | Tracer CPU, before | after |
|---|--:|--:|--:|--:|--:|
| unfolded | 1 | 11.56 µs (11.36–11.74) | 11.52 µs (11.47–11.81) | 1.79 s (1.76–1.83) | 1.80 s (1.77–1.84) |
| unfolded | 4 | 11.56 µs (11.33–11.66) | 11.48 µs (11.34–11.59) | 1.45 s (1.41–1.50) | 1.45 s (1.41–1.46) |
| folded | 1 | 11.48 µs (11.16–12.39) | 11.93 µs (11.27–12.63) | 0.21 s (0.18–0.24) | 0.24 s (0.18–0.25) |
| folded | 4 | 11.18 µs (11.11–11.31) | 11.10 µs (11.02–11.24) | 0.43 s (0.37–0.47) | 0.43 s (0.40–0.47) |

The tracer of a network-only run, from ready to exit (the reading
at the ready file is in 10 ms ticks):

| Configuration | Threads | Before | After |
|---|--:|--:|--:|
| unfolded | 1 | 0.09 s (0.08–0.12) | 0.08 s (0.08–0.10) |
| unfolded | 4 | 0.07 s (0.07–0.10) | 0.06 s (0.05–0.08) |
| folded | 1 | 0.12 s (0.12–0.13) | 0.07 s (0.06–0.09) |
| folded | 4 | 0.08 s (0.06–0.09) | 0.06 s (0.05–0.09) |

- A dropped call cost the JVM 5.9 to 6.9 µs less than before, nine
  tenths of what it cost. That is more than the 4.3 µs one
  `clock_gettime` cost python in the same guest; why a read saved in
  the exit handler is worth more than that was not measured.
- What remains, 0.66 to 0.73 µs a call, is the two dispatchers, the
  scope gate, the enter's walk to the file's type, the hash write
  and the exit's lookup and delete. Its parts were not measured.
- A traced call and the default run's tracer show no difference
  outside the spread; the events are the same counts. So the later
  clock read of the nine exits costs a kept call nothing this
  method sees.
- The network-only tracer has nothing to read in either build. Its
  CPU is lower in three of four rows by 0.01 to 0.02 s, within the
  ranges, and by 0.05 s in the folded run at 1 thread, outside
  them. *Inferred*: the burst ends in a fifth of the time, so the
  idle tracer wakes less often; no run separates that.
- The descriptor filter's root tests and two neighbours ran in the
  guest after the series, from a static `./internal` test binary of
  the changed tree: `TestFdFilterSocketsOnly`,
  `TestFdFilterKeepsPipesWithIPC`, `TestFdFilterOffByDefault`,
  `TestFdFilterKeepsFolds`, `TestEl9RecordLayout` and
  `TestLoaderAttachesEveryFamily`, 6 of 6 pass
  (`el9/root-tests.log`). So 5.14's verifier takes the nine handlers
  that hold the state across the clock read, with the filter off and
  on.

## A laptop with `tsc` (kernel 7.3, not el9)

The guest offers `hpet` and `acpi_pm` only, so no el9 figure for
`tsc` exists. The same series, same binaries and jar, ran on the
laptop that built them: Intel i7-1185G7, 8 CPUs, kernel
7.3.4-300.fc45.x86_64, clocksource `tsc`, OpenJDK 25.0.5, work
directories on btrfs (`laptop-tsc/host-facts.txt`). A
`clock_gettime` from python cost 0.07 to 0.13 µs there. The laptop
did other work (load average 2.3 to 3.7 before each call of the
script; 22:59 to 23:15 UTC), and its ranges show it:

| Configuration | Threads | Added per call, before | after |
|---|--:|--:|--:|
| network-only, unfolded | 1 | 0.31 µs (0.00–0.60) | 0.36 µs (0.24–0.39) |
| network-only, unfolded | 4 | 0.46 µs (0.25–0.70) | 0.25 µs (−0.73–0.79) |
| network-only, folded | 1 | 0.31 µs (0.10–0.37) | 0.33 µs (0.30–0.39) |
| network-only, folded | 4 | 0.35 µs (0.18–0.67) | 0.28 µs (−0.06–0.67) |
| default, unfolded | 1 | 0.33 µs (0.05–0.53) | 0.43 µs (0.31–0.80) |
| default, folded | 1 | 0.28 µs (0.21–0.36) | 0.26 µs (0.20–0.40) |
| default, folded | 4 | 0.58 µs (0.19–0.60) | 0.55 µs (0.21–1.58) |

- With `tsc` the change neither pays nor costs anything this method
  can show: every pair of ranges overlaps. One clock read is about a
  tenth of a microsecond there, below the spread of a busy laptop.
- The default unfolded run at 4 threads lost records with both
  builds on the laptop (1,730,910 with the build before and
  1,405,054 with the one after, summed over the 7 runs; decision
  #25's known loss of an unfolded burst), so its row is left out;
  its samples are in the directory.
- An el9 guest whose clocksource is `tsc` or `kvm-clock` was not
  measured.

## Removal

After the runs `/opt/iormesh-xv4` (binaries, scripts, samples, work
directories) was removed from the guest, with the two things the
runs had made outside it: `/run/iormesh` (the tracer's lock file)
and the JVMs' empty `/tmp/hsperfdata_root` (`el9/removal.txt`; the
`ausearch` in it waited on its standard input and was stopped
without output, `el9/avc.txt` is that check taken again).
`state.sh`'s output before the staging and after the removal is in
`el9/state-before.txt` and `el9/state-after.txt`:

| Check | Before (22:25 UTC) | After (23:05 UTC) |
|---|---|---|
| `ls /opt` | `rh` | `rh` |
| `/run/iormesh`, `/tmp/hsperfdata_root` | neither exists | neither exists |
| Entries in `/tmp` | 12 | 12 |
| Entries under `/sys/fs/bpf` | 0 | 0 |
| `bpftool prog show` | twelve programs, ids 47 to 58 | twelve programs, ids 3814627 to 3814640 |
| Processes named `iormesh`, `java`, `cputime`, `measure` | 0 | 0 |
| `findmnt -t sysfs,bpf` | `/sys`, `/sys/fs/bpf` | the same |
| `getenforce` | `Enforcing` | `Enforcing` |
| `kernel.bpf_stats_enabled` | 0 | 0 |
| Clocksource | `hpet` | `hpet` |
| AVC denials of the guest's day (`ausearch -m avc -ts today`) | not asked | none (23:22 UTC, `el9/avc.txt`) |
| Load average | 0.00 0.00 0.00 | 0.12 0.28 0.57 |

The twelve programs are systemd's (`cgroup_device`, `cgroup_skb`)
in both columns; their ids changed because the guest's own
unattended upgrade ran between the two: it started at 22:55:01 UTC,
three minutes after the series and two after the root tests, and
systemd re-executed at 22:55:20 and reloaded at 22:59:07
(`el9/guest-package-event.txt`; the guest's clock is two hours ahead
of UTC). It installed 30 packages, a kernel 741.33.1 among them; the
guest was not rebooted and still ran 741.29.1 afterwards. Nothing of
this task installed, started, stopped or configured anything in the
guest. While the upgrade's aftermath lasted, a new ssh session took
minutes to open, which is why the second column is four minutes
later than the removal.
