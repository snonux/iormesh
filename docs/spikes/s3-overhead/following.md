# The cost of following local peers

Part of [S3 — overhead and volume budget](../s3-overhead.md).

## Follow-up (uq4, 2026-12-04): following off and on

Task uq4 measured what `iormesh run -follow-local` (decision #45)
costs against decision #25 and the deployed caps (`CPUQuota=100%`,
`MemoryMax=1G`, `internal/cli/start.go`), what it costs with
following off, how short a client may live and still be followed,
and what a flood of clients does. Samples: `spikes/s3/results-uq4/`
(one JSON object per run); the tracers' stderr and systemd summaries
of each run stayed in the worktree's `bin/uq4-*`.

**Conditions.** This laptop: Fedora, Linux 7.3.4-300.fc45, i7-1185G7
(8 CPUs, SMT), JDK 25, load 2–7 from the rest of the host. Builds:
**head** = `bf485f5` (the cq4 branch with kq4 to sq4, pq4, rq4,
4s4, 7t4), **kq4** = `a7d9332`, **main** = `5df913b` (before cq4:
no following, no exact starts, no classes), each built with `mage
build` in a worktree of its own. el9's load figures (task vq4) end
the load section below.

**Method.** Every workload ran as the user in a private network
namespace with only `lo` (`nsenter --net`), so following could find
no process of the host. The tracer ran in the host's namespaces as a
transient service with the deployed caps (`systemd-run -p
CPUQuota=100% -p MemoryMax=1G -p AllowedCPUs=3`), the burst on CPUs
0–2 and 4–6. The tracer's CPU per event is its cgroup's CPU from its
ready file to its exit over the events written (`-aggregate=false`,
NDJSON), as #25 item 1 counts it; memory is the cgroup's
`memory.peak` (which the 1 GiB cap sees: heap, BPF maps, page cache
of the trace) and the tracer's `VmHWM`. Workloads: `edgepeer
mesh-node` and the `syscall-burst` JVM (200 000 ops, 400 000 traced
syscalls, held at its gate until the tracer was ready; and with
following, until the line `following pid N`). Cases, interleaved,
5 rounds each:

- **U**: the burst untraced;
- **T-off**: the burst is the `-pid` target, `-follow-local=false`;
- **T-on**: the same with `-follow-local` (nothing to follow);
- **F-on**: a mesh-node is the target; the burst JVM holds a live
  connection to it and is followed (hop 1), so every burst event is
  a followed process's.

### Against decision #25 (medians of 5)

| | T-off | T-on | F-on | Budget |
|---|--:|--:|--:|---|
| tracer CPU per event, 1 thread | 1.05 µs | 1.03 µs | **1.26 µs** | ≤ 2 µs: passes |
| tracer CPU per event, 4 threads | 1.20 µs | 1.13 µs | **1.34 µs** | ≤ 2 µs: passes |
| burst CPU over U, 1 / 4 threads | 1.39× / 1.42× | 1.39× / 1.36× | 1.40× / 1.40× | recorded |
| lost records, 1 thread | 0 | 0 | 0 | — |
| lost records, 4 threads (median, max) | 0, 22 196 | 0, 0 | 27 052, 54 195 | unfolded: recorded |
| cgroup `memory.peak` | 235 MB | 238 MB | 239 MB | ≤ 1 GiB: passes |
| tracer `VmHWM` | 98 MB | 98 MB | 99 MB | — |
| load: wall / CPU to ready | 3.6 / 3.5 s | 5.2 / 5.2 s | 5.3 / 5.3 s | not budgeted |

A followed process's event costs the tracer about 0.2 µs more than a
target's, within budget. In the kernel, with BPF run-time stats on
(`BPF_ENABLE_STATS`, 5 more rounds at 1 thread), the tracer's
programs ran 112 ms for T-off, 115 ms for T-on and 122 ms for F-on
over the burst's ~1 M program runs (the host's other runs
included): about 23 ns more per burst event for a followed process
(a second map lookup and the drain switch), 5 ns more with following
on and nothing followed. The unfolded 4-thread burst loses records
now and then in every case (the ring is shared; the tracer is capped
at one core); #25's loss item is gated with aggregation on, which
these runs leave off.

**Bystander** (#25 item 2; `measure.sh` `bystander` mode, 4 threads,
10 ABAB pairs each, tracer of an idle `sleep`): **1.13×** with
following off and **1.11×** with it on (wall 1.14× / 1.13×), load
2.3–3.4. Passes ≤ 1.25×; following changes nothing for a process the
session does not trace, which pays the target hint alone.

### Load time and instruction slots

Summed over the 744 loaded programs (742 for main), read from the
kernel (`bpf_prog_info.verified_insns`, `xlated_prog_len`), and the
object's static slots (`llvm-objdump -t`, bytes / 8 of the function
symbols, as kq4 counted them); load is wall and CPU from the start to
the ready file, medians of 5:

| build | static slots | verified insns | xlated MB | load wall / CPU |
|---|--:|--:|--:|--:|
| main | 297 210 | 999 848 | 2.06 | 2.1 / 2.1 s |
| kq4, following off | 354 169 | 1 809 918 | 3.58 | 3.7 / 3.7 s |
| kq4, following on | (same) | 2 863 116 | 4.77 | 5.4 / 5.1 s |
| head, following off | 365 287 | 1 914 858 | 3.73 | 3.6–3.8 / 3.5–3.7 s |
| head, following on | (same) | 3 080 911 | 5.29 | 4.8–5.5 / 4.7–5.5 s |

The verifier prunes every use of `follow_map` when following is off
(`IORMESH_FOLLOWED`), so following on costs **+61 %** verified
instructions and **+1.2–1.8 s** of CPU at load, once per session.
With following off, head verifies 92 % more than main and loads in
1.8× its time: the exact starts, classes, activation, promotion and
drain switch of iq4 to nq4, which every session carries (#47, #48,
#51 to #53). No budget covers load time (#25 excludes it).

**el9** (task vq4, 2026-12-04; a 4-CPU KVM guest on this laptop,
5.14.0-741.22.1.el9_9, idle; the same method and caps, medians
of 5): main 1 112 476 verified instructions, 0.96 s CPU (1.4 s
wall) to ready; head with following off 2 002 719, 1.64 s (2.75 s);
with it on 3 171 115, 2.50 s (3.63 s). Following on: +58 %
instructions, +0.9 s CPU. The 5.14 verifier was not slower than
7.3's here; the laptop's figures above came on a host with load
2–7. Details in
[el9](../../testing/el9.md#following-on-el9-task-vq4-2026-12-04).

### Cheaper alternatives

- **The start read moved into `iormesh_activate`** (kq4's review):
  built (`iormesh_gate` passes no start, `iormesh_activate` reads
  the current process's when `own` is set) and loaded. The object
  shrinks by 16 601 static slots (4.5 %), as kq4 estimated, but the
  loaded programs do not: xlated bytes are unchanged (+392 B), as
  each program carries its own copy of the subprogram, and the
  verifier processes more: **+0.5 %** with following off
  (1 923 587 against 1 914 858) and **+1.5 %** on (3 126 535
  against 3 080 911), and
  jits 1.5–2 % more, as it now walks the read on both paths. Load
  time is within the noise. Not worth it: **not implemented**.
- **Stamp only when following** (iq4): the stamps are 8 bytes on
  exec, exit, fork and TCP state records and up to three helper
  calls on those, none on syscall records; the owner map's 1 MiB
  is in the `memory.peak` above. They serve every session (#46's
  pid reuse is not following's alone), so dropping them without
  following needs a decision; at these figures it is not worth one.
- **A shared, non-inlined gate**: only if load time or the cost per
  event were over budget; neither is, so not built.

### The correlator's hold-back: memory near the cap (not following)

A first set of runs gave the burst JVM its connection to the
mesh-node in every case (`results-uq4/cost-conn.jsonl`). Rounds 4
and 5 of that set ran while the main build's runs
(`cost-main.jsonl`) had started beside them, on the same CPUs, so
only rounds 1–3 are quoted below; rounds 4–5 are in the file. Units:
`memory.peak` is bytes, given in GB (10⁹) and GiB (2³⁰); `VmHWM` is
KiB, given in GiB. With following **off** the connection's other end
is untraced, so its first socket event waits for a conn id for the
5 s fuse window, and **every** event behind it waits in the
correlator's queue (`internal/correlate/queue.go`). The 0.5 s burst
makes ~400 000 events. T-off, rounds 1–3:

- 1 thread: `memory.peak` 793 546 752 – 877 076 480 B
  (**0.79–0.88 GB, 0.74–0.82 GiB**), VmHWM 732 692 – 812 976 KiB
  (0.70–0.78 GiB), the tracer 2.73–3.53 µs per event (over budget),
  104 121 – 122 310 records lost to the ring;
- 4 threads: 589 089 996 – 755 289 292 B (0.59–0.76 GB,
  0.55–0.70 GiB), 184 724 – 266 680 lost.

The highest seen was round 5 at 1 thread: 1 000 767 488 B
(**0.93 GiB** of the 1 GiB cap). main does the same (`cost-main.jsonl`,
T-none, 1 thread, 3 rounds, all beside rounds 4–5 above):
691 339 264 – 884 490 240 B (0.69–0.88 GB, 0.64–0.82 GiB),
179 538 – 264 176 lost, so it is not new.

With following **on** (T-on) the peer was followed and the
connection fused, which shortens the hold, but does not remove it:
rounds 1–3 peaked at 239 214 592 – 389 525 504 B (0.24–0.39 GB) at 1
thread with no loss, and at 243 798 016 – 258 846 720 B at 4 threads
with 109 747, 85 376 and 4 659 records lost. F-on (the burst itself
followed) lost 35 281 in round 1 at 4 threads, none in rounds 2–3.
The queue holds what a target makes in 5 s, so a target that sustains
~100 000 events/s while one of its connections waits for its fuse
can reach the cap. Reported to the owner; fixed by task lt4 (decision
#66): the queue holds at most 65 536 events and releases the head's
socket events early, unresolved and counted. `BenchmarkHeldBurst`
(400 000 write events behind an untraced connection, laptop, 3 runs):
capped 2.1–2.2 µs per event, 43 MB heap at the end, nothing held;
uncapped 2.7–2.9 µs, 247 MB, all 400 003 held (the benchmark's events
are smaller than the tracer's, which uq4 measured at 0.8 GB for the
same count).

### The shortest client still followed

A mesh-node client in the namespace connected to a target over
loopback, held the connection X ms, closed it and exited, one client
at a time (`short.jsonl`, `short-fine.jsonl`):

| connection held | 0–20 ms | 25 ms | 30 ms | 35 ms | ≥ 40 ms |
|---|--:|--:|--:|--:|--:|
| followed | 0 of 30 | 2 of 5 | 3 of 5 | 4 of 5 | 25 of 25 |

So on this laptop a client is followed if it keeps its connection
open for about 40 ms; for 20 ms or less never (25 ms: 2 of 5). A
client gone before the lookup is never guessed. The lookup waits for
two reads of the socket table (#49) and the worker's rest; on a host
with more processes or sockets it takes longer. A followed peer was named
20–41 ms after its connection in the F-on runs.

### A flood of clients

300 mesh-node clients, each its own process, connected to one target
within 0.3–0.4 s and stayed (`flood.jsonl`, `flood-after.jsonl`):
all 300 were followed; the tracer spent 0.75–0.82 s of CPU in the
10 s after (2.5–2.7 ms per followed process: its lookup, its
take-on and the seeding of its sockets) and peaked at 120 MB. Before
this task stderr had 300 `following pid` lines; now it names the
first 256 and then says `further followed processes are not named;
the summary counts them`, and the summary ends with `local peers
followed 300`.
