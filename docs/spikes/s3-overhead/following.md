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
can reach the cap. Reported to the owner; bounded by task lt4
(decision #66): the queue holds at most 65 536 events and releases
the head's socket events early, unresolved and counted.

### The hold-back after the cap (hu4, 2026-12-06)

Task hu4 (the review of lt4) measured the real tracer again, by
uq4's method (the script, `hu4cost.py`, a repointed copy of uq4's, is
not in the repository; the raw samples are, in
`spikes/s3/results-hu4/`): the burst JVM is the `-pid` target and holds
a connection to an untraced mesh-node, `-follow-local=false`,
`-aggregate=false`, 200 000 ops, the tracer a transient service with
`CPUQuota=100%`, `MemoryMax=1G`, `AllowedCPUs=3`, the workloads in a
private network namespace, the trace written to `/tmp` (tmpfs, so the
trace file is in `memory.peak`). This laptop, Linux 7.3.4-300.fc45,
the night of 2026-12-06. Builds, each `mage build` in a worktree of
its own: **after** = main `98ff586` plus hu4's correlator change
(the cap of #66 and the one-id fix below); **before** = `ce20bbf`,
the commit before lt4's. Three interleaved rounds of after without
the connection (the control), after with it and before with it, at
1 and 4 threads, and one more after run at 1 thread; one run at a
time, but the host was busy with other work throughout (load
3.8–17.8 at the runs' starts; uq4 had 2–7), which is why the per-event
figures spread so far. Samples: `spikes/s3/results-hu4/`.

| T-off, connection to an untraced peer | uq4, before (2026-12-04) | before, same night | after (#66) | after, no connection |
|---|--:|--:|--:|--:|
| `memory.peak`, 1 thread | 0.79–0.88 GB | 0.71–0.87 GB | **0.33–0.37 GB** | 0.23–0.26 GB |
| `memory.peak`, 4 threads | 0.59–0.76 GB | 0.69–0.74 GB | **0.32–0.38 GB** | 0.24 GB |
| `VmHWM`, 1 thread | 0.70–0.78 GiB | 0.60–0.77 GiB | 0.20–0.24 GiB | 0.09 GiB |
| tracer CPU per event, 1 thread | 2.73–3.53 µs | 3.66–8.69 µs | 1.36–3.61 µs | 1.10–2.44 µs |
| tracer CPU per event, 4 threads | — | 5.65–7.88 µs | 2.47–3.64 µs | 1.39–3.36 µs |
| records lost, 1 thread | 104 121 – 122 310 | 183 878 – 251 753 | 127 543 – 273 210 | 0 |
| records lost, 4 threads | 184 724 – 266 680 | 267 020 – 296 139 | 278 986 – 302 596 | 0, 194 615, 0 (by round) |
| fuse windows cut short | — | — | 1 in every run | 0 |

Exact bytes, after: `memory.peak` 333 971 456 – 374 665 216 B at 1
thread (4 runs), 319 094 784 – 383 328 256 B at 4 (3 runs); VmHWM
214 340 – 255 264 KiB and 221 148 – 248 668 KiB. Before, same night:
707 399 680 – 865 144 832 B and 687 681 536 – 735 842 304 B.

What this shows:

- **Memory is bounded.** The peak is 0.07–0.15 GB over the same
  build's runs without the connection (0.11–0.15 GiB of VmHWM), which
  is what 65 536 held events cost in the real tracer, about 2 KB
  each, as #66 estimated; before, the same burst took 0.69–0.87 GB.
  The queue fills once: at the cap the waiting socket is cut (one
  fuse window cut short in every run) and takes its conn id, and
  the queue then drains and stays empty (`release` in
  `internal/correlate/queue.go`). That a longer burst adds nothing
  follows from this; it was not measured.
- **The per-event cost is lower than before, and still above a run
  without the connection**: 1.2–1.3×, 2.1× and 1.5× the control of
  the same round at 1 thread, and over #25's 2 µs in the rounds
  where the busy host also put the control near or over it (the
  control's best round, 1.10 µs, matches uq4's 1.05 µs). Why is not
  known: after the one cut nothing is held, so it is not a standing
  full queue (corrected after lt4's second review; the first text
  here said every event still passed through a full queue).
- **The loss is not fixed.** With the connection the unfolded burst
  loses as many records as before (the ring fills while the tracer,
  held to one core, spends more per event); without it the 1-thread
  burst loses none. #66 bounds memory; it does not make such a
  target's unfolded burst cheap. Aggregation (the default, which
  these runs turn off as uq4's did) is what #25's loss item is gated
  with. What the remaining per-event cost and the loss came from was
  open here; task 2v4 found it, the next section.

`BenchmarkHeldBurst` (the correlator alone, 400 000 write events
behind an untraced connection, laptop, 3 runs, task lt4) agrees in
direction: capped 2.1–2.2 µs per event, 43 MB heap at the end,
nothing held; uncapped 2.7–2.9 µs, 247 MB, all 400 003 held. Its
events are smaller than the tracer's. (After task 2v4: capped
2.1–2.2 µs and 2.3 MB, uncapped 1.0–1.2 µs and 220 MB.)

**One socket, one conn id.** The review's test for a socket cut
before it is established (a connect still in SYN_SENT at the queue's
head) found that establishing afterwards fused it under a second
conn id when its other end was already waiting, or left it in the
table of waiting sockets for good; a connect slower than the 5 s
window always had this path. Such a socket now keeps the id it left
with and neither fuses nor waits
(`TestSocketCutBeforeEstablishedKeepsOneConnID`).

### Where the hold-back's time went (2v4, 2026-12-08)

Task 2v4 looked for the cause of the cost and the loss the cap left.
Same method and script as hu4's (a repointed copy, not in the
repository), this laptop, Linux 7.3.4-300.fc45, the evening of
2026-12-08, load 4–5 at the runs' starts; **not measured on el9**.
Builds: **before** = main `98dbc16`; **after** = that plus the block
queue below. Four rounds of control (no connection) and connection
at 1 and 4 threads for the before build, then four rounds of after
control, after connection and before connection, interleaved.
Samples, the table script and the probe:
`spikes/s3/results-2v4/` (`python3 -I spikes/s3/results-2v4/table.py`).

**The cause.** A temporary probe in the trace loop (`probe.patch`,
never in the tree) printed every 5 ms the records handled, the
events held and the bytes waiting in the ring
(`timeline-*.txt`, read by `phases.py`); `-cpuprofile` gave the
profile. Two runs each at 1 thread, before build:

| | no connection | connection: fill | drain | after the cut |
|---|--:|--:|--:|--:|
| duration | 437–439 ms | 214 ms | 48–49 ms | 198–235 ms |
| ring read, M records/s | 1.81–1.82 | **0.53–0.54** | — | 1.80–1.97 |
| events held | 0 | up to 59 669 | → 0 | 0 |
| ring backlog, peak | 10.3–13.1 MB | **16.78 MB: full** at 215–254 ms | | |

While the queue filled, the tracer read the ring more than three
times slower than without the connection, though a held event is
not even encoded yet. The profile says where: `enqueue` →
`runtime.growslice` → `memmove`, 0.10–0.12 s of the 0.35–0.40 s
under `Correlator.Handle`, with GC marking beside it; without the
connection `growslice` does not show (the `pprof -top -cum` listings
are `pprof-top-*.txt` beside the samples: `ctl` the control, `conn`
the connection before, `fixconn` after). The queue was one slice of 544-byte
entries grown by `append`, which past 256 entries grows by a quarter
and copies everything held each time: filling it to 65 536 events
allocates and copies about five times its final size (3 244 bytes
per held event, 190 MB for 35 MB of events), into memory the kernel
has to fault in. The burst makes ~2.7 M records/s, the ring (16 MiB)
was full after 215–254 ms, and from then on the kernel dropped what
did not fit. All of the loss is the kernel's (`lost records N
(kernel N)`); none in userspace.

Ruled out, each by the same probe or profile:

- *a standing full queue* (hu4's first text): after the one cut the
  queue reads 0 at every sample;
- *work per event after the cut* (the cut socket looked at again, a
  lookup that misses, a `/proc` read, the waiting socket with pid 0
  that lt4's review noted): after the cut the tracer reads 1.80–1.97 M
  records/s, the control's rate, and the profile shows no function
  there that the control lacks;
- *the drain itself*: 60 000 events leave in 48 ms, 0.8 µs each, the
  cost of encoding them, which the control pays as it goes; the
  drain only moves that work, it adds none;
- *a smaller cap or a batched release*: the release already empties
  everything behind the head, and the cost was in the fill, per
  growth, not in the cap's size.

**The fix** (decision #66, *Storage*): the queue keeps its events
in blocks of 256 and never moves one
(`internal/correlate/heldqueue.go`; red first,
`TestHeldQueueGrowsWithoutCopying`: 3 244 bytes allocated per held
event against a bound of 1 088, now 544). After build, two probed
runs: the fill reads 1.55–1.77 M records/s (67–77 ms for 61 000–63 000
events), `growslice` is gone from the profile, `push` takes
0.05–0.06 s (the 35 MB written once).

| T-off, 4 rounds | control (after build) | connection, before | connection, after |
|---|--:|--:|--:|
| tracer CPU per event, 1 thread | 1.03–1.71 µs | 1.94–3.08 µs | **1.16–2.08 µs** |
| × the control of its round | | 2.89, 1.84, 1.79, 1.65 | **1.12, 1.24, 1.24, 1.11** |
| records lost, 1 thread, by round | 0, 0, 0, 0 | 168 891, 283 268, 283 098, 228 561 | **0, 0, 26 424, 0** |
| `memory.peak`, 1 thread | 0.24–0.27 GB | 0.32–0.36 GB | 0.27 GB |
| tracer CPU per event, 4 threads | 1.97–2.17 µs | 2.40–3.73 µs | 2.26–2.68 µs |
| records lost, 4 threads | 155 643 – 206 084 | 338 680 – 344 815 | 246 632 – 283 382 |

The before build's own first set, earlier the same evening
(`before.jsonl`): control 0.98–1.07 µs and no loss at 1 thread,
connection 1.71–2.11 µs (1.6–2.1×) and 123 910 – 283 226 lost; at 4
threads 1.18–1.31 µs against 2.04–2.25, 165 378 – 220 961 lost against
338 655 – 349 409. The two probed after runs lost 0 and 675.

What stays, and is not a defect of the queue:

- **Holding has a price once per cut window.** 65 536 events of 544
  bytes are 35 MB written to fresh memory and read again at the
  drain: the connection runs took 51–161 ms more CPU than the
  control of their round. It does not grow with the burst.
- **The unfolded burst is at the ring's edge anyway.** At 1 thread
  the control's backlog peaks at 10–13 MB of 16 MiB, so tens of
  milliseconds decide: one after round of four lost 26 424 records
  (the second probed run peaked at 16.61 MB). At 4 threads the
  control itself loses 155 643 – 220 961 and the connection adds to
  that. The per-event figure divides by the events that reached the
  trace, so a run that loses records reads higher than its work.
  Aggregation, the default, which these runs turn off, is what #25
  gates loss with.
- The sets differ by more than the builds: the 4-thread control read
  1.18–1.31 µs in the first set and 1.97–2.17 µs in the second, on
  the same build's logic (the host, not the code). Compare within a
  set.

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
