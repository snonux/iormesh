# Decided — the TCP state program outside the shared guard

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).
It closes the option [#67](lost-records.md) left open: the classic
tracepoint programs other than the dispatchers as raw tracepoint
programs.

- **#71 The TCP state program is a raw tracepoint program; exec, exit
  and fork stay classic** — task nu4, 2026-12-09. Reviewed first (what
  a run would interleave with), decided before the code.

  **What was read.** #67's three trees: upstream v5.14 and v7.3 (the
  tarballs), and el9's base (CentOS Stream 9's tag
  `kernel-5.14.0-741.el9`: `include/linux/tracepoint.h`,
  `include/trace/events/sock.h`, `sched.h` and `task.h`,
  `net/ipv4/tcp.c`, `kernel/bpf/ringbuf.c` and `bpf_lru_list.c`, and
  #67's `bpf_trace.c` and `hashtab.c`). Of Rocky 9.9's own kernel
  only its BTF was read (below); what that kernel does was measured in
  a guest before the change was pushed ("Measured on el9" below).

  **What it settles.** `handle_inet_sock_set_state` attaches as
  `raw_tracepoint/inet_sock_set_state`. A classic tracepoint program
  is run by `trace_call_bpf`, which runs none while `bpf_prog_active`
  is raised on the CPU (#67); a raw one is run by `__bpf_trace_run`,
  which does not look at that counter in any of the three trees. This
  program is the one that needs it: a TCP state change fires where the
  segment is processed, in softirq, on top of whatever that CPU was
  doing, and a softirq on top of a guard holder is skipped in every
  preemption model (#67). The other classic programs run in their own
  task's context and are skipped only when a holder lost the CPU
  inside the guard.
  - *Arguments.* A raw tracepoint program gets the tracepoint's
    arguments, not its record: `(const struct sock *sk, const int
    oldstate, const int newstate)`, the same in the three trees. It is
    a plain `raw_tracepoint` program whose socket reads are CO-RE probe
    reads, like the object's other raw programs and ior's, not
    `tp_btf`: the object needs no second attach form, and a typed
    pointer is not needed for a few reads per state change.
  - *The record is unchanged.* The tuple is read from the fields the
    tracepoint's own record is assigned from (`sock.h`, the same in
    the three trees): family `skc_family`, protocol `sk_protocol`,
    ports `inet_sport` and `skc_dport`, IPv4 addresses `inet_saddr`
    and `skc_daddr`, IPv6 `skc_v6_rcv_saddr` and `skc_v6_daddr`. Not
    the local port's other home, `skc_num`: for a port the
    application did not bind itself (a connect's, or a bind to port
    0) `tcp_set_state` calls `inet_put_port`, which clears it,
    before `inet_sk_state_store` fires the tracepoint for
    `TCP_CLOSE` (the three trees), so such a `CLOSE` record would
    name port 0. A build that read `skc_num`
    did, at both ends of a loopback connection, on el9 and on 7.3;
    `TestSockLoopbackConnectTuple` checks the ports of the `CLOSE`
    records since. Rocky 9.9's BTF has
    every field: the trimmed el9 BTF files were regenerated for the
    new relocations (`struct inet_sock`) from the kernel-core RPMs of
    both arches
    ([testing/el9/raw-tcp-state.md](../../testing/el9/raw-tcp-state.md)),
    and the object relocates against the x86_64 one without poison
    (`TestNetnsFallback`, `TestEl9RecordLayout`).
  - *The owner lookup comes first*, the protocol test after it: a miss
    is one helper call, the protocol two probe reads, and nearly every
    socket of a host is nobody's. The result is the same: a socket of
    another protocol is never registered.

  **What a run can now interleave with, on its CPU.** As a classic
  program it never ran on top of a classic program or of a `bpf()`
  map call: `trace_call_bpf` skipped it there. (On top of the object's
  raw tracepoint programs, which do not hold the counter, it already
  ran.) Now a run in softirq can also sit on top of a syscall handler
  behind a dispatcher, of the exec, exit or host-mode fork program, of
  a `bpf()` map call (the session's own poll among them), and, where
  the kernel has no guard for it, of its own run in process context
  (a `connect`, `listen` or `close` on that CPU). What it touches, and
  why each is safe:
  - *`sock_owner_map`, `connect_sock_map`* (LRU hashes; lookup and
    delete): every change is a helper call, and a helper call is atomic
    against an interrupt on its CPU: the bucket lock and the LRU's
    locks are taken with interrupts off in the three trees. The
    handlers' sequences of calls (register, park, forget) already have
    to hold against a run of this program on another CPU, which can
    come between any two calls as well; nesting adds no order that was
    not possible. One socket's own changes never nest: `tcp_set_state`
    runs with the socket locked.
    Upstream v5.14 raises a per-map, per-CPU lock counter before it
    turns interrupts off (`htab_lock_bucket`), so a run that interrupts
    another operation on the same map in those few instructions gets
    `-EBUSY` from its delete: the entry of a closed socket stays. That
    is the leak the staleness check exists for (`sock.c`,
    `iormesh_sock_owner_stale`); a skipped run left the same entry
    behind, and its record besides. el9's base turns interrupts off
    first, 7.3 has another lock.
  - *`event_map`*: reserve and submit; the ring buffer's lock is taken
    with interrupts off, and a record reserved inside another
    program's reservation is its own.
  - *`ringbuf_drop_map`*, the per-CPU drop counter: the one hazard
    found. The add was a load, an add and a store; a nested run that
    counted a drop of its own between the interrupted program's load
    and store had its count overwritten: a lost record nobody counted.
    The object's raw programs already nested this way
    (`handle_signal_generate` fires from interrupts). The add is now
    one atomic instruction (`ior_count_ringbuf_drop`).
  - *Nothing else per CPU.* It does not use `ns_ids_cache`, which
    relies on classic programs never nesting (`pidns.c`): its one
    lookup of the current thread is the uncached walk, as in the other
    raw programs. It does not touch `follow_refused_map`,
    `activation_stat_map`, `target_map` or the per-thread maps, and
    keeps nothing between two helper calls but its own stack.
  - *Helpers and context* are those the object's raw programs already
    use on el9 (map calls, the ring buffer, probe reads, the current
    task's ids); the arguments are plain loads at offsets 0, 8 and 16.

  **Its own guard, and what `skipped runs` means for it now.** A raw
  tracepoint program has a guard per program and CPU, counted as its
  `recursion_misses`, in el9's base and in 7.3; upstream v5.14 has
  none and runs a nested run (which is safe, by the list above).
  Rocky 9.9's kernel has it: the forcing below is skipped and counted
  there in every run.
  - On el9's base a tracepoint runs with preemption off (`__DO_TRACE`,
    as in upstream v5.14), so the guard is raised only for the length
    of a run: what is skipped is a state change in softirq on top of
    this program's own run in process context on that CPU. That is a
    part of what was skipped before, when the same softirq was also
    skipped on top of every dispatcher run and map call.
  - On 7.3 a tracepoint runs preemptibly (`srcu_fast`; `__bpf_trace_run`
    only keeps the task on its CPU), so a run in process context can
    lose the CPU with the guard raised, and every state change on that
    CPU is skipped until it goes on: the kind of loss task 8e4 measured
    for syscalls. Runs in softirq are not preempted. Measured below:
    skips come in bursts on an oversubscribed host, and cost less than
    the shared guard did.
  - The figure is the session's own: the guard is the program's, and
    another session's program on the tracepoint has its own. #67's
    "one skip counted by both sessions" no longer holds for this
    program; it holds for the classic ones.
  - A skipped run still loses a state record without a lost-record
    count, so #64's naming and `schema.SkipEffect`'s text stay as they
    are.

  **Exec, exit and host mode's fork program stay classic.** The option
  is closed for them:
  - `handle_sched_process_exec` and `handle_sched_process_exit` call
    `filter()`, which reads and writes `ns_ids_cache` on the strength
    of classic programs never nesting and never being preempted
    (`pidns.c`), and runs the activation (#51). On 7.3 a raw run is
    preemptible: another task's dispatcher run on that CPU can rewrite
    the cache slot between the preempted run's compare and its read,
    and the run goes on with another task's ids. Their safety as raw
    programs would have to be shown for every sequence in `filter()`,
    the activation's included; it was not.
  - All three run in their task's own context. The shared guard skips
    them only when a holder lost the CPU inside it (a task preempted
    in a `bpf()` map call); #67's runs saw no such skip. As raw
    programs on 7.3 they would be skipped whenever one of their own
    runs lost the CPU, on any contended CPU: the trade task 8e4
    measured as a loss, for programs much longer than this one. Host
    mode's `handle_task_newtask` does not call `filter()` and would be
    safe (namespace mode runs the same code raw, because it needs the
    task), but a skipped fork is an untraced child, and nothing was
    measured that says the trade is better there.
  - The sched_process_exit tracepoint has one argument in upstream
    v5.14 and el9's base and two (`group_dead`) in 7.3; a raw exit
    program would have to do without the second.

  **Measured** (the laptop, Linux 7.3.4, 8 CPUs, preemption `full
  (lazy)`; one traced process, loopback connections opened and closed
  in a loop per worker for 8 s; lost = `CLOSE` records missing of two
  per connection; skipped = the program's `recursion_misses`):

  | Load | Classic: lost of due | skipped | Raw: lost of due | skipped |
  |---|---|---|---|---|
  | 5v4's forcing, 100 connections, 3 and 5 runs | 194, 178, 186 of 200 | 672, 645, 669 | 0 of 200, five times | 0 |
  | 4 workers | 45, 65, 55, 76 of 206k–307k | 90–152 | 2, 0, 2, 4 of 20k–325k | 10, 0, 10, 20 |
  | 1 worker and 1 untraced, one CPU | 29, 7, 1, 14 of 8k–93k | 4–74 | 0, 0, 0, 0 of 93k–126k | 0 |
  | 2 and 2 untraced and a busy loop, one CPU | 13, 21, 20, 15 of 65k–78k | 34–58 | 0, 0, 0, 0 of 1k–96k | 0–2 |
  | 16 and 16 untraced, 8 CPUs, 12 runs | 623 of 971,856 in all | 0–450 a run | 375 of 1,020,002 in all | 0–872 a run |

  The forcing is `TestSkippedProgramNamed`'s old one (a thread that
  holds `bpf_prog_active` in batch calls, the connections' receive
  side steered to its CPU; task 5v4): it lost nearly every state
  record of a connection and now loses none
  (`TestSockStateKeptBesideGuardHolder`, red first). In the rows
  between, raw loses a twentieth of what classic lost or nothing. The
  last row, 32 busy workers on 8 CPUs, is where 7.3's preempted run is
  taken to show (which skip was which was not read): skips come in
  bursts of up to several hundred, a run lost up to 162 of 337,606
  due, and over the twelve runs raw lost 0.037 % of the records due
  where classic lost 0.064 %. The runs differ much in how many
  connections they made (337 to 168,803), on both sides. So on a
  kernel that preempts tracepoint runs the gain is small on an
  oversubscribed host and large elsewhere.

  **Measured on el9** (a Rocky 9.9 guest, 5.14.0-741.22.1.el9_9, 4
  CPUs, preemption `voluntary`; the same loads, four runs each;
  [testing/el9/raw-tcp-state.md](../../testing/el9/raw-tcp-state.md)
  has the run):

  | Load | Classic: lost of due | skipped | Raw: lost of due | skipped |
  |---|---|---|---|---|
  | 5v4's forcing, 100 connections | not run | | 0 of 200, 30 times | 0 |
  | 4 workers | 206, 195, 252, 193 of 314k–782k | 386–504 | 0, 0, 0, 0 of 361k–778k | 0 |
  | 1 worker and 1 untraced, one CPU | 30, 28, 26, 30 of 67k–98k | 70–84 | 0, 0, 0, 0 of 91k–145k | 0 |
  | 2 and 2 untraced and a busy loop, one CPU | 37, 30, 33, 28 of 61k–71k | 84–86 | 0, 1, 1, 0 of 68k–111k | 0, 6, 6, 10 |
  | 16 and 16 untraced, 4 CPUs | 121, 102, 124, 100 of 179k–215k | 284–320 | 1, 5, 7, 7 of 331k–347k | 12–28 |

  The classic program lost records in every run, with the session
  alone on an idle guest too (the first row of loads: about 0.04 % of
  the records due), and two skipped runs or more for each. The raw one
  lost none without contention for a CPU and 0 to 7 with it, where
  its skips are what this decision expects of el9: a state change in
  softirq on top of the program's own run in process context. No run
  shows a burst: el9's kernel does not preempt a run. In all, 1,535
  of 3.5 million records due were lost as a classic program, 22 of
  4.4 million as a raw one.

  **Tests.**
  - `TestSockStateKeptBesideGuardHolder` (root): a traced child's 100
    connections beside the guard holder; every socket's `CLOSE` record
    must arrive.
  - `TestSkippedProgramNamed` (root) keeps its proof, that a session
    names a really skipped program with its count (#64), and is aimed
    at the skip that is left, the program's own guard: a thread
    pinned to the CPU the receive side is steered to takes a socket of
    its own through `LISTEN` and `CLOSE` in a loop, and a softirq on
    top of its run is skipped. Laptop: 10 of 10 runs, the first skip
    after 16 to 456 ms; el9: 40 of 40, after 6.4 to 519 ms
    ([testing/focused-checks.md](../../testing/focused-checks.md),
    "Skipped programs"). The old forcing could not be re-aimed at a
    classic program: those are skipped only when a holder lost the CPU
    inside the guard, which el9's voluntary preemption rarely does
    (task 5v4).

  **Not done.**
  - **el9, what its run left open**
    ([testing/el9/raw-tcp-state.md](../../testing/el9/raw-tcp-state.md)):
    the run was one x86_64 guest on a laptop. Not run there: arm64,
    real hardware, the integration suite, the three root tests of
    `internal/cli` and the two Java mark tests (no JDK in the guest).
    Rocky's kernel source was not read; that it has the per-program
    guard and that `skc_num` is cleared at `CLOSE` are what the runs
    showed. Which run a skipped run was nested in was not read.
  - On 7.3 the program could turn preemption off for its run
    (`bpf_preempt_disable`, a kfunc 7.3 has in `kernel/bpf/helpers.c`,
    since about Linux 6.10 as remembered; behind an existence test as
    `fileident.c` has one), which would leave only the few
    instructions before it for a run to lose the CPU with the guard
    raised. Not built: the bursts measured cost less than the shared
    guard did, and the first verifiers with that kfunc refused a call
    of a global function while preemption is off (as remembered; no
    tree was read for it), which the program makes in namespace mode
    (`pidns.c`). Filed as a task of its own.
  - Which holder a skipped classic run met is still not measured
    (#67).
