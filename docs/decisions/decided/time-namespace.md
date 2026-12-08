# Decided — a tracer in a time namespace

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).
Part of [#51](activation.md)'s sweep, and of every place where a
`/proc` start time or a user-space clock read meets a stamp the kernel
wrote.

- **#68 A tracer in a time namespace reads the boot clock as the kernel
  does** — task xt4, 2026-12-06; corrected by task su4 the same day
  (the review of xt4: which offset is the tracer's, two readers the
  conversion had missed, and what stays unhandled).

  **The problem.** The programs stamp words, bounds and events with
  `bpf_ktime_get_boot_ns`, the boot clock of the init time namespace.
  `clock_gettime(CLOCK_BOOTTIME)` and field 22 of `/proc/<pid>/stat`
  are the reader's: the kernel adds the boottime offset of the reader's
  time namespace to both (`unshare -T --boottime=N`, Linux 5.6 and
  later, so el9's 5.14 has them). In such a namespace a live process
  looked like a stranger to the sweep (its start was after the bound),
  and its UNANN word was withdrawn: the process was never traced and
  its records were lost, silently. Measured on the laptop (7.3.4) with
  `TestAdoptSweepTimeNS`, offset 3600 s: all three words withdrawn,
  entries `N- -N N- N-`, want `N- -N U- T-`.

  **What is decided.** `internal/boottime` learns the boottime offset
  of the tracer's own time namespace once and converts to the raw
  clock. `ProcFS.Stat` returns `StartNS` raw; `boottime.Now` is what
  the sweep's limit, `correlate.BootNow`, the late attacher's clock and
  `correlate.BootToWallOffset` read. Since su4 also: the ring lookup by
  mapping (`agentspool.FindMapped`, [#58](following/handover.md))
  converts the field 22 it reads itself and takes the ring's creation
  time against the raw clock (xt4 had made the start it is given raw
  and left its own read as it was: no ring was found in such a
  namespace, a regression of one commit); and `correlate.MonoOffset`
  (boot − mono, for the Java join's release timing and the session's
  `execMono`) takes the raw boot clock, where it was ahead by the
  whole offset. In the init namespace the offset is 0 and nothing
  changes.

  **Which offset is the tracer's.** A task has two time namespaces:
  the one its clocks are in (`/proc/<pid>/ns/time`) and the one its
  children will be in (`ns/time_for_children`).
  `/proc/<pid>/timens_offsets` shows the second (v5.14
  `kernel/time/namespace.c`, `proc_timens_show_offsets`). `unshare(2)`
  changes only the second; a fork puts the child into it
  (`timens_on_fork`); an exec moves the task itself from Linux 6.2 on
  (`exec_task_namespaces`, absent in v6.1's and v5.14's `fs/exec.c`).
  So by the upstream v5.14 source a tracer that the unsharing process
  exec'd without a fork (`unshare -T --boottime=3600 iormesh …`
  without `--fork`) keeps the init clock while its own
  `timens_offsets` shows 3600 s, and xt4, which read that file, would
  shift every start by an hour. Rocky 9.9's 5.14 does not behave so:
  probed there (task 4v4), such an exec moves the whole process into
  the new namespace, as on 7.3, and a process whose threads were in
  two time namespaces could not be made on either kernel. The order
  below needs neither behaviour. On every kernel:
  1. no `/proc/self/ns/time`: no time namespaces, offset 0;
  2. its inode is the init namespace's (`PROC_TIME_INIT_INO`,
     `0xEFFFFFFA` since 5.6): offset 0, whatever the file says;
  3. `ns/time` and `ns/time_for_children` are one namespace: the
     file is that namespace's, its boottime line is the offset;
  4. else (the tracer is in a namespace that is not the init one, and
     its children's is a third): the offset is read from any process
     in `/proc` whose `ns/time_for_children` is the tracer's `ns/time`
     (the link is read again after the file); if none shows it, the
     offset is taken as 0 and the session's start says so on stderr.

  The offsets of a namespace are frozen once a task is in it, and the
  tracer neither unshares nor calls `setns`, so one read holds.

  **Rejected: measure the offset in the kernel.** A BPF program's
  `bpf_ktime_get_boot_ns` next to the tracer's `clock_gettime` gives
  the offset with no `/proc` semantics. But `internal/boottime` is
  used before any program is loaded (target resolution reads
  `ProcFS.Stat`), by the state file's liveness check and by tests that load
  nothing; and no raw source exists without BPF: `/proc/uptime` and
  the `btime` of `/proc/stat` are shifted like the rest (v5.14
  `fs/proc/uptime.c`, `fs/proc/stat.c`). The two links say whose
  offsets a file holds on every kernel, which is all that was missing.

  **Rejected: document it as a limit.** The conversion is one small
  package, and a silent loss of a live process's records is the
  fail-closed outcome the sweep exists to avoid for the exited ones.

  **Limits kept** (task uu4, 2026-12-08). Two things stay unhandled,
  by the owner's decision of 2026-12-08: iormesh traces one process
  and the ones it talks to; a limit that only an exotic setup meets is
  documented, not engineered away. Nothing in iormesh's targets (k8s
  included) uses time namespaces, and as far as known neither Docker,
  podman, Kubernetes nor a systemd unit makes one unasked; the known
  users are `unshare -T` by hand and a checkpoint's restore (CRIU).
  - *A monotonic offset*, the JVM's namespace's or the tracer's. Three
    clocks are taken for one: the agent stamps with `System.nanoTime`,
    `CLOCK_MONOTONIC` of the JVM's namespace; the kernel's Java mark
    with `bpf_ktime_get_ns`, the raw one; the tracer's own reads
    (`correlate.MonoNow` and `MonoOffset`, the loader's `TracingFrom`,
    `FindMapped`'s creation check) are its namespace's. They are one
    only if both offsets are 0. Setup and symptom, with nothing lost
    of the syscall trace itself:
    - the JVM's offset is not 0 (whatever the tracer's): a mark's
      entry is looked up that far from its own bracket. Past the
      brackets' retention (10 s behind the watermark) it lies as a
      rule in none (a call that lasted that long is still kept), so
      the JVM's events carry no `java` and the summary counts them
      `unbracketed`; within it, it can lie in a bracket the thread
      was in that long before or after, and the event is joined to
      the wrong one (a wrong stack and span) unless that bracket
      looks closed before the syscall began (`stale`);
    - the tracer's offset is the greater: the session's start lies
      that much too late on the agent's clock, so the HTTP requests
      and DNS lookups of a process traced from mid-life that ended
      up to the difference after the start are left out as `before
      the session` (a process seen born has no such cut); a ring
      looked up by its mapping ([#58](following/handover.md)) may
      be refused as `created before its process started`;
    - the JVM's is the greater: requests the JVM served before the
      session are shown as the session's.

    A boottime offset alone, the tested setup, is handled. The
    session's start warns of a monotonic offset of the tracer's
    namespace; it does not look at a JVM's.
  - *A boottime offset of the tracer's namespace that is no multiple
    of 10 ms.* The kernel rounds (raw start + offset) down to a tick;
    `Raw` takes the whole offset off, so `StartNS` is then never a
    tick multiple, and no comparison of a `/proc` start with the tick
    of an exact one by equality matches: `correlate`'s `StampOf` (a
    traced process's own exit or exec record is taken for another
    process's of the pid: it stays live in the session, a `-pattern`
    match at its exec is not promoted) and `switchTo` (the process
    gets no name from `/proc`). `claims.Targeted` compares the two
    starts' ticks instead, and misses only when the fraction moves
    the `/proc` start into the tick before the exact one's: a
    hand-over request of [#58](following/handover.md) is then not
    seen, for some processes, not all. Every start of a process
    itself is `/proc`'s, a forked child's included (the fork record
    carries only its creator's), so all are affected; the exact
    starts of the kernel's records compare right among themselves.
    The sweep's
    `start > bound` stays safe (the result is never later than the
    exact start). `unshare(1)` takes whole seconds, so the offset has
    to be written into `timens_offsets` by hand; the session's start
    warns of it.

  *Not a limit: claims across time namespaces.* su4 listed it: two
  tracers with different boottime offsets read different values of
  field 22 for one process in `internal/claims`. They do, but no such
  value passes from one tracer to another: a scanner compares its
  `startTicks` only with its own earlier read (has a tracer's pid
  been reused, has this process waited a round), and one reader's
  offset is frozen. What sessions share is the kernel's maps, keyed
  by pid, whose words hold raw starts.

  **Proof and gaps.** `TestAdoptSweepTimeNS` passed on el9 (5.14,
  [el9 checks](../../testing/el9.md)) and on the laptop (7.3).
  `TestTimeNSOwnOffset` (su4) runs the three states for real on the
  laptop: forked into a namespace an hour ahead; in the init namespace
  with the children's an hour ahead; in a namespace with the
  children's two hours ahead: with the offset, the ring lookup's
  process check and boot − mono checked in each. A state of two
  different namespaces is made by `unshare(2)` in the test process,
  which is what an exec without a fork leaves on 5.14; that 5.14
  leaves it is read from the upstream source (a vendor kernel may
  carry 6.2's change, which the comparison of the links does not
  depend on). `TestTimeNSOwnOffset` passed on el9 (task 4v4, 11 runs),
  and Rocky 9.9's kernel does carry it: a probe found an exec without a
  fork in the new namespace there, all threads with their leader
  ([el9 run](../../testing/el9/review-fixes.md)).
