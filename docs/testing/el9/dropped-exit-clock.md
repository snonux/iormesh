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
builds do not differ outside the runs' spread, and in an el9 guest
on KVM whose clocksource is `kvm-clock` they differ by at most
0.1 µs a dropped call (0.31 to 0.40 µs after, 0.34 to 0.50 µs
before; [task
xw4](#an-el9-guest-on-kvm-kvm-clock-and-hpet-task-xw4-2026-12-11)).**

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
  `clock_gettime` cost python in the same guest. Task xw4 looked for
  the reason in another guest and did not find the excess there
  ([below](#why-the-saving-exceeded-one-clock-read-here)); for this
  guest it stays unexplained.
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

The guest offers `hpet` and `acpi_pm` only, so it gives no figure
for a cheap clock (an el9 guest with `kvm-clock` followed, next
section). The same series, same binaries and jar, ran on the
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
- An el9 guest whose clocksource is `kvm-clock` was measured by
  task xw4 (next section); one whose clocksource is `tsc` got the
  clock benchmarks there, not the series.

## An el9 guest on KVM (`kvm-clock` and `hpet`) (task xw4, 2026-12-11)

A Rocky 9.9 guest on KVM on the laptop (removed afterwards): QEMU
11.1.3, `-cpu host`, 4 vCPUs on the laptop's CPUs 0 to 3, 6 GiB,
the image `Rocky-9-GenericCloud-Base-9.9-20261112.0.x86_64.qcow2`
downloaded again, its SHA-256 equal to Rocky's CHECKSUM file
(`guest-launch.txt`; the file's signature was not checked again),
kernel 5.14.0-741.22.1.el9_9.x86_64, SELinux enforcing, work
directories on xfs. The guest offers `kvm-clock` (its default),
`tsc`, `hpet` and `acpi_pm`. Installed in it: `bpftrace`, `perf`,
`bpftool` and `java-21-openjdk-headless` (OpenJDK 21.0.13, where
the bhyve guest ran 27) with their dependencies; the kernel was not
updated (`guest-install.txt`), and `dnf-makecache.timer` was
disabled (that step is not among the kept logs).

The series is the one above (`results-xv4/series.sh`, unchanged, 7
rounds, 56 calls, all with exit status 0, the builds alternating),
with two new static builds from clean clones on the laptop
(`mage releaseTracer`): **before** at b3ec1dd, the parent of the
change, and **after** at 5310085, the change. Their checksums are
in `builds-sha256.txt` and differ from task xv4's builds, which
were linked without `-trimpath` and from another commit. The
laptop's gate lock was held during each series (`hostrun.sh` says
so; no log shows it), which keeps this
repository's gates away but not the laptop's other work: its load
average was 3.6 before the `kvm-clock` series and 2.9 after it
(06:40 to 06:53 UTC), 2.3 and 1.9 around the `hpet` series (06:54
to 07:14 UTC; `laptop-load.txt`). Everything is in
`spikes/s3/results-xw4/`, per clocksource as above, with
`hostrun.sh` (what ran), `clockbench.c`, `kernelclock.sh` and
`benchsummary.py`.

### `kvm-clock`

A `clock_gettime` cost a C loop 27 ns through the vDSO, and one
`bpf_ktime_get_boot_ns` in a BPF program 22 ns
(`kvm-clock/bench-summary.txt`). A dropped call (network-only; 3
events in every run, none lost):

| Configuration | Threads | Added per call, before | after | Wall over untraced, before | after |
|---|--:|--:|--:|--:|--:|
| unfolded | 1 | 0.41 µs (0.33–0.54) | 0.38 µs (0.35–0.82) | 1.68× | 1.64× |
| unfolded | 4 | 0.34 µs (0.20–0.50) | 0.31 µs (0.11–0.71) | 1.54× | 1.47× |
| folded | 1 | 0.44 µs (0.40–0.69) | 0.35 µs (0.34–0.38) | 1.71× | 1.61× |
| folded | 4 | 0.50 µs (0.34–0.58) | 0.40 µs (0.34–0.52) | 1.80× | 1.66× |

A traced call (default; none lost in these rows):

| Configuration | Threads | Added per call, before | after | Tracer CPU, before | after |
|---|--:|--:|--:|--:|--:|
| unfolded | 1 | 0.34 µs (0.25–0.37) | 0.35 µs (0.34–0.40) | 0.94 s (0.93–0.95) | 0.96 s (0.93–0.99) |
| folded | 1 | 0.32 µs (0.27–0.41) | 0.31 µs (0.25–0.34) | 0.03 s (0.03–0.03) | 0.03 s (0.02–0.04) |
| folded | 4 | 0.36 µs (0.28–0.46) | 0.36 µs (0.35–0.46) | 0.03 s (0.02–0.05) | 0.03 s (0.02–0.05) |

- With `kvm-clock` the change costs nothing and pays at most
  0.1 µs a call. The medians after are lower in all four dropped
  rows, by 0.03 to 0.10 µs. Three of the four pairs of ranges
  overlap; folded with 1 thread they do not (0.40 to 0.69 µs
  before, 0.34 to 0.38 µs after), a difference of 0.09 µs between
  the medians. One read is 0.02 µs, so a read does not account for
  that row, and it is not explained.
- A dropped call costs the JVM about what a traced one does here
  (0.3 to 0.5 µs): with a cheap clock the saving of a network-only
  run is the tracer's CPU, 0.03 s where the default unfolded run
  spent 0.94 s.
- The default unfolded run at 4 threads lost records with both
  builds (4,668,147 before and 4,462,706 after, summed over the 7
  runs; decision #25's known loss), so its row is left out; its
  samples are in the directory.

### `hpet`, the same guest

The clocksource was switched to `hpet` in the running guest
(`/sys/devices/system/clocksource/clocksource0/current_clocksource`)
and the series ran again. A dropped call:

| Configuration | Threads | Added per call, before | after | Wall over untraced, before | after |
|---|--:|--:|--:|--:|--:|
| unfolded | 1 | 4.23 µs (4.14–4.68) | **0.36 µs** (0.27–0.42) | 8.25× | 1.60× |
| unfolded | 4 | 3.81 µs (3.69–4.06) | **0.39 µs** (0.26–0.56) | 6.44× | 1.67× |
| folded | 1 | 4.12 µs (4.06–5.21) | **0.37 µs** (0.33–0.39) | 8.18× | 1.60× |
| folded | 4 | 3.97 µs (3.76–4.50) | **0.33 µs** (0.26–0.37) | 6.99× | 1.47× |

A traced call added 7.3 to 8.0 µs with both builds in all four
default rows (none lost; the medians of a pair differ by 0.02 to
0.30 µs, inside the ranges), and the default unfolded tracer spent
1.2 to 1.3 s. A dropped call after the change costs what it costs
with `kvm-clock`.

### Why the saving exceeded one clock read here

In this guest it does not. With `hpet`, on the laptop's QEMU
(`hpet/bench-summary.txt`, `hpet/guest-facts.txt`):

| What | Cost |
|---|--:|
| The saving of a dropped call (before less after, four rows) | 3.42 to 3.87 µs |
| One `bpf_ktime_get_boot_ns` in a BPF program on `raw_syscalls:sys_exit` | 3.31 µs |
| A `clock_gettime` system call less a `getppid`, C loop | 3.34 µs (boot clock 3.35) |
| `clock_gettime` from python (`clockcost.py`, three runs) | 3.87, 3.99, 3.91 µs |

The in-program figure is `kernelclock.sh`'s: a `getppid` loop under
a bpftrace probe that reads the boot clock 0 to 4 times a call, the
rise per read less that of the same probes storing a constant (the
loaded program holds the helper call once per read, by bpftool's
dump). So:

- The exit handler read the clock once before the change: the
  saving is one read (1.0 to 1.2 times the in-program cost), as the
  code says.
- A read inside a BPF program costs what the kernel's part of
  `clock_gettime` costs; the helper is not the dearer path on 5.14.
- A traced call's two reads fit as well: 7.3 to 8.0 µs less the
  0.3 to 0.4 µs of a dropped call is 3.5 to 3.8 µs a read.

In the bhyve guest the same sums give more than python's 4.3 µs: a
dropped call's exit read 5.9 to 6.9 µs, a traced call's two reads
5.4 µs each (11.5 less 0.7, halved). **That excess is not
reproduced here and stays unexplained**: there, a clock read from
the JVM under the tracer cost 1.3 to 1.6 times one from an idle
python loop, and what differs between the two cases in that guest
(its hypervisor's HPET emulation, its unstable TSC, the JVM's other
threads) was not separated; that guest is not this task's to
change.

One attempt to come closer failed. The KVM guest was booted with
`tsc=unstable no-kvmclock`, which leaves it `hpet` and `acpi_pm`
like the bhyve guest, and 3 rounds ran twice. Both runs are spoilt
by other work on the laptop (load average 4.4 rising to 7.4, then
6.8 rising to 24.6), the ranges of a single cell reach from 5.1 to
14.3 µs, and nothing is concluded from them
(`hpet-unstable-tsc-loaded-1/` and `-2/`). Their clock benchmarks
read higher (4.29 and 6.25 µs in the probe against 3.31), but load
and the different boot are not separated, and `getppid` rose too.
Whether the bhyve host was busy during task xv4's series is not
known.

Not measured: the series with `tsc` in the guest (only the
benchmarks: 22 ns a read, `tsc/bench-summary.txt`), `acpi_pm`, and
`perf` on the read path.

The guest was powered off, no QEMU process was left, the forwarded
port was closed, and the overlay, the seed and the key were deleted
(`removal.txt`); the base image stays in the task's scratch
directory.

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
