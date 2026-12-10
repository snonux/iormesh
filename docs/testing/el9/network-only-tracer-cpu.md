# The tracer's CPU with and without the file family (task qv4, 2026-12-10)

Part of [el9 runbook and record layout](../el9.md), in [Testing
strategy](../../testing.md).

Decision [#72](../../decisions/decided/workload-overhead.md) left
one figure open: what the tracer itself saves when a file-heavy JVM
runs under `-no-trace-families file`. [Task gv4](network-only.md)
counted the records on busy hosts and did not measure the tracer.
This is that measurement on an el9 guest that did nothing else, by
decision #25's method. **On `syscall-burst` (1,000,000 file reads and
writes) the default run's tracer spent 1.80 µs of CPU per event
unfolded (1.44 µs at 4 threads); the network-only run's tracer got 3
events and spent 0.09 s where the default spent 1.80 s. The guest's
clock is `hpet`, at 4.4 µs a read, so the absolute figures are this
guest's and compare with no earlier run; the two modes compare with
each other.**

**The guest**: the long-running Rocky 9.9 VM the owner named for
tasks pv4 and qv4 (bhyve, Intel N100, 4 vCPUs, 11 GiB by `free -g`,
kernel 5.14.0-741.29.1.el9_9.x86_64, preemption `voluntary`, SELinux
enforcing, OpenJDK 27.0.1, work directory on xfs). Nothing was
installed or changed in it. These facts and the clock's below are
the output kept in `spikes/s3/results-qv4/guest-facts.txt`, taken
again at 16:06 UTC the same day, three hours after the series, the
guest not rebooted in between (up since 2026-12-08). Its load
average was 0.12 when the series began (pv4's runs had ended four
minutes before) and 0.37 to 1.97 during it, all of that the series'
own burst and tracer (`log.txt` and the samples; pv4's end is in
`pv4-log.txt`).

**The clock.** The guest runs on the `hpet` clocksource: its kernel
marked the TSC unstable seven seconds into the boot (`tsc: Marking
TSC unstable due to clocksource watchdog`, then `clocksource:
Switched to clocksource hpet`), and `available_clocksource` lists
`hpet acpi_pm` only. A `clock_gettime(CLOCK_MONOTONIC)` from python
cost 4.34, 4.37 and 4.41 µs in three runs and a `getppid` 0.43 to
0.44 µs (`clockcost.py` beside the samples: 200,000 calls each, the
empty loop's time taken off; load average 0.13). That is the
measurement of 16:06; the one taken right after the series read
4.3 µs and was not kept. Every traced syscall's two handlers read
the clock, so the traced process pays for it twice a call. The
clocksource was not
changed: the guest is not this task's.

**Method**: `spikes/s3/measure.sh`, mode `traced`, as task
[ak4](../../spikes/s3-overhead/el9.md) ran it on el9: `S3_OPS=500000`
(two syscalls an op), `S3_THREADS="1 4"`, `S3_RUNS=1` per call of the
script, `S3_TIME` a static build of `spikes/s3/cputime.c`, the tracer
pinned to CPU 3 and the burst JVM to CPUs 0 to 2 (`S3_TRACER_CPU=3
S3_LOAD_CPUS=0-2`). The tracer's figure is its own user and system
CPU time from its ready file to its exit, load and attach left out
(3.0 to 3.8 s of CPU here). The reading at the ready file is
`/proc`'s, in 10 ms ticks; the total is `cputime`'s `getrusage`,
which is finer (one sample reads 1859 ms). Four configurations in turn
per round, 7 rounds, so each figure below is the median of 7 runs
with the range behind it:

| Configuration | `S3_TRACER_FLAGS` |
|---|---|
| default, unfolded | `-aggregate=false` |
| network-only, unfolded | `-aggregate=false -no-trace-families file` |
| default, folded | (none: what a plain `iormesh run` does) |
| network-only, folded | `-no-trace-families file` |

The tracer is the static build of 1ddbed0 (SHA-256
`64395d07...0a41d` as the build printed it, the line kept in
`guest-facts.txt`), the workload jar `mage workloadBuild`'s of the
same commit, both built on the 7.3 laptop and staged under
`/opt/iormesh-pq4/repo`. Both files are gone; their comparison in
the guest was read off the terminal and not kept. The samples are in
`spikes/s3/results-qv4/` (one
`samples.txt` per configuration, the rounds' files concatenated;
`log.txt` has the load average before each call).

## The tracer

| Configuration | Threads | Events | Tracer CPU, ready to exit | Per event | Lost |
|---|--:|--:|--:|--:|--:|
| default, unfolded | 1 | 1,000,055 | 1.80 s (1.76–1.86) | **1.80 µs** | 0 |
| default, unfolded | 4 | 1,000,076 | 1.44 s (1.41–1.53) | **1.44 µs** | 0 |
| network-only, unfolded | 1 | 3 | 0.09 s (0.08–0.12) | | 0 |
| network-only, unfolded | 4 | 3 | 0.07 s (0.06–0.10) | | 0 |
| default, folded | 1 | 547 (355–974) | 0.20 s (0.18–0.27) | | 0 |
| default, folded | 4 | 4,123 (3,898–4,840) | 0.40 s (0.39–0.45) | | 0 |
| network-only, folded | 1 | 3 | 0.09 s (0.08–0.12) | | 0 |
| network-only, folded | 4 | 3 | 0.09 s (0.08–0.10) | | 0 |

- The burst touches no socket, so the filter drops every one of its
  1,000,000 calls and the network-only trace holds 3 events in every
  run. A per-event figure means nothing there; the tracer's 0.06 to
  0.12 s is what it spends from ready to exit with nothing to read,
  over a burst of 2.6 to 9.7 s. What that time is made of was not
  measured.
- Unfolded, the tracer's whole per-event cost goes with the file
  family: 1.80 s against 0.09 s at 1 thread, 1.44 s against 0.07 s
  at 4. Folded, which is the default, the default run's tracer had
  little to do already (0.20 and 0.40 s for 547 and 4,123 events);
  the network-only run halves that at 1 thread and takes three
  quarters off at 4.
- Per record: an event of the unfolded burst is two ring records, an
  enter and an exit (gv4 counted 1,280,027 records for 640,000
  calls). The records themselves were not counted in these runs, so
  0.90 µs (1 thread) and 0.72 µs (4 threads) per record is
  *inferred* from the events, not measured.
- Against earlier figures: ak4 measured 1.06 and 1.05 µs per event
  for the same burst on a 2-vCPU el9 guest. That the difference is
  the clock (the tracer reads it too) is *inferred*; no run here
  separates it from the other differences (commit, kernel 741.29.1
  against 741.22.1, JDK 27 against 25, 4 vCPUs against 2).

## The traced process

Recorded by the same runs, not what the task asked for, and shaped by
the guest's clock. The burst's own user and system CPU time from its
startup gate to its result line, and the loops' wall time:

| Configuration | Threads | Untraced CPU | Traced CPU | Added per call | Wall, traced over untraced |
|---|--:|--:|--:|--:|--:|
| default, unfolded | 1 | 1.24 s | 12.68 s (12.56–12.96) | 11.4 µs | 10.9× |
| default, unfolded | 4 | 1.31 s | 12.83 s (12.78–13.10) | 11.5 µs | 9.9× |
| network-only, unfolded | 1 | 1.26 s | 8.70 s (8.45–9.23) | 7.4 µs | 7.4× |
| network-only, unfolded | 4 | 1.33 s | 7.86 s (7.78–8.03) | 6.5 µs | 6.3× |
| default, folded | 1 | 1.27 s | 12.86 s (12.35–13.66) | 11.6 µs | 10.9× |
| default, folded | 4 | 1.36 s | 12.43 s (12.37–12.54) | 11.1 µs | 9.5× |
| network-only, folded | 1 | 1.27 s | 8.65 s (8.43–9.86) | 7.4 µs | 7.4× |
| network-only, folded | 4 | 1.34 s | 7.92 s (7.84–8.07) | 6.6 µs | 5.8× |

"Added per call" is the difference of the two CPU medians over the
1,000,000 calls; the wall ratio is the ratio of the two medians.

- A traced call cost the JVM 11.1 to 11.6 µs more than an untraced
  one, where ak4 measured a wall slowdown of 1.64× for the same
  burst: this guest's figure is its clock's. *Inferred* from the
  code and the 4.4 µs a read: the enter and the exit handler each
  read the clock once (`bpf_ktime_get_boot_ns`, the generated
  handlers).
- A dropped call still cost 6.5 to 7.4 µs, 4 to 5 µs less than a
  traced one. *Inferred*: the enter handler drops the call before
  its clock read, the exit handler reads the clock before it finds
  the enter's verdict, so a dropped call keeps one of the two reads.
  Task xv4 looked the verdict up first and measured it in this
  guest: a dropped call then added 0.7 µs
  ([dropped-exit-clock.md](dropped-exit-clock.md)).
- So on this guest the network-only run was cheaper for the traced
  process too, by a third. gv4 found the two about equal on el9 on a
  guest with its own clock and busy host; the two guests' results do
  not contradict each other if the clock read is the difference,
  which no run here shows.

## Not measured

- The records the kernel sent (events were counted), instructions
  and cycles (`S3_PERF`: the guest has no `perf`), and what the idle
  tracer's 0.06 to 0.12 s consists of.
- A guest whose clocksource is `tsc` or `kvm-clock`: the figure
  earlier el9 runs compare with. This guest offers neither.
- A workload that mixes file and socket I/O (gv4's scratch test did;
  the JVM scenarios have no such burst), the parquet segment writer
  (`S3_SEGMENT`), the Java join (`S3_AGENT`), aarch64.

## Removal

After the last run `/opt/iormesh-pq4` was removed (binaries, logs,
work directories), and with it two things the runs had made outside
it: `/run/iormesh/follow.lock`, the tracer's lock file, with its
directory, and the JVMs' empty `/tmp/hsperfdata_root`. The checks
made then, and the notes taken before task pv4's first run, were
read off the terminal and not kept. What is kept is the state of the
same checks at 16:06 UTC, after the review's clock measurement had
staged `clockcost.py` under `/opt/iormesh-pq4` and removed it again
(`guest-facts.txt`, "State after removal"):

| Check | At 16:06 UTC |
|---|---|
| `ls /opt` | `rh` |
| Entries under `/sys/fs/bpf` | 0 |
| `bpftool prog show` | twelve programs, ids 47 to 58, `cgroup_device` and `cgroup_skb` |
| `pgrep -c 'iormesh\|java\|internal.test\|cputime'` | 0 |
| `lo/queues/rx-0/rps_cpus` | `0` |
| `findmnt -t sysfs,bpf` | `/sys` and `/sys/fs/bpf` |
| Top-level cgroups | systemd's mounts, `init.scope`, `system.slice`, `user.slice` |
| `/run/iormesh`, `/tmp/hsperfdata_root` | neither exists |
| Entries in `/tmp` | 9 |
| `getenforce`; AVC denials today (`ausearch -m avc -ts today`) | `Enforcing`; none |
| `kernel.bpf_stats_enabled` | 0 |
| Load average | 0.10 0.09 0.02 |

The program ids are those systemd loaded: the guest booted on
2026-12-08 and nothing of the runs' is among them. That they are the
same twelve as before the first run is the worker's note, not a kept
log. No sysctl, SELinux setting, package or service was touched. The
whole-binary runs of pv4 mount a sysfs in a mount namespace of their
own and one test sets `rps_cpus` on the loopback; the table shows
`rps_cpus` at `0` and one sysfs mount.
