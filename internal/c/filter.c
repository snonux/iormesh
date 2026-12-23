// Adapted from ior internal/c/filter.c @ b21afc50328c.
// Changes: filter() gates on target_map (iormesh_filter_tgid, which also
// counts a pattern session's attach gap) instead of
// the single-TGID rodata PID_FILTER; the enter hooks flush the thread's
// folded reads and writes first (iormesh_rw_flush, rwagg.c, M2 step 11);
// filter() takes the pid and tid in the tracer's PID namespace (pidns.c, M7);
// the target-set tests ask the target hint first (targethint.c, task 9f4);
// the restart fold's hooks are gone with restart.c (task pf4); comments that
// cited ior's userspace name it as ior's (task gj4); the histogram bucket
// index goes through iormesh_index_mask (task ll4); the target-set tests
// also accept followed processes, and iormesh_entry_class gives a process's
// class (task jq4); filter() activates an entry taken on (iormesh_gate,
// activate.c), and counts the gap of a pending entry only (task kq4); a
// followed word counts as none once the drain switch is set
// (iormesh_following, task nq4); ior_count_ringbuf_drop adds atomically
// (task nu4); the exit hook drops, unsent and uncounted, a call the
// descriptor filter dropped at its enter (fdfilter.c, task gv4); the exit
// hook is split into its lookup (ior_exit_enter_state) and its work on the
// state (ior_on_syscall_exit_state), so that the filtered calls' exits can
// ask ior_exit_was_filtered before they read the clock (task xv4); a path
// that does not fit its enter record is read whole at the exit
// (ior_emit_long_name_fixup).

//+build ignore

#define ACCEPT 0
#define FILTER 1
#define IOR_HISTOGRAM_BUCKETS 8
#define IOR_MAX_PID_NS_LEVEL 32
#define IOR_MAX_ERRNO 4095
// E2BIG as returned by a BPF hash map update when the map is full; vmlinux.h
// carries no errno macros.
#define IOR_E2BIG 7

// Kernel-internal restart codes (include/linux/errno.h: ERESTARTSYS,
// ERESTARTNOINTR, ERESTARTNOHAND, ERESTART_RESTARTBLOCK). A signal that
// interrupts a blocked syscall makes it exit with one of these; the signal
// path then continues the call - by re-executing it (a new sys_enter of the
// same syscall follows) or, after -516, through restart_syscall (a sys_enter
// of that syscall follows) - or turns the value into -EINTR, so user space
// never sees them. vmlinux.h carries no errno macros. -515 (ENOIOCTLCMD) is
// not a restart marker and is not listed.
#define IOR_ERESTARTSYS 512
#define IOR_ERESTARTNOINTR 513
#define IOR_ERESTARTNOHAND 514
#define IOR_ERESTART_RESTARTBLOCK 516

static __always_inline int ior_is_restart_ret(__s64 ret) {
    return ret == -IOR_ERESTARTSYS || ret == -IOR_ERESTARTNOINTR ||
           ret == -IOR_ERESTARTNOHAND || ret == -IOR_ERESTART_RESTARTBLOCK;
}

// True for a failure the program can observe: an errno in the kernel window,
// minus the restart codes above (an interruption, not an error). The
// aggregate's errors field must agree with ior's userspace
// is_error/error-count rule (event.IsErrorRet in
// ior internal/event/return.go). iormesh does not read
// syscall_aggregate_map; the rule is kept so the map means what it means
// in ior.
static __always_inline int ior_is_errno_ret(__s64 ret) {
    return ret >= -IOR_MAX_ERRNO && ret < 0 && !ior_is_restart_ret(ret);
}

// Return the current thread group's PID as seen in its active PID namespace.
// bpf_get_current_pid_tgid() reports the kernel's host TGID, while syscall PID
// arguments are interpreted in the caller's namespace. Follow the signal
// struct's TGID pid (the backing object used by the kernel's task_tgid()) to
// its innermost namespace number so kcmp can prove a self comparison while the
// caller is still alive at sys_enter.
static __always_inline __u32 ior_current_namespace_tgid(void) {
    struct task_struct *task = (struct task_struct *)bpf_get_current_task();
    struct signal_struct *signal;
    struct pid *tgid_pid;
    __u32 level;
    __s32 tgid;

    signal = BPF_CORE_READ(task, signal);
    if (!signal)
        return 0;
    tgid_pid = BPF_CORE_READ(signal, pids[PIDTYPE_TGID]);
    if (!tgid_pid)
        return 0;
    level = BPF_CORE_READ(tgid_pid, level);
    if (level > IOR_MAX_PID_NS_LEVEL)
        return 0;
    if (bpf_core_read(&tgid, sizeof(tgid), &tgid_pid->numbers[level].nr))
        return 0;
    return tgid > 0 ? (__u32)tgid : 0;
}

static __always_inline int ior_kcmp_pid_is_current(__s32 pid1) {
    if (pid1 <= 0)
        return 0;
    return (__u32)pid1 == ior_current_namespace_tgid();
}

// ior_count_ringbuf_drop records one event lost to a full event_map ring
// buffer. Every generated tracepoint handler calls it on the
// bpf_ringbuf_reserve() NULL path, which is the only place ior loses events
// kernel-side; userspace reports the summed value in the run statistics and
// as a live TUI warning, so backpressure is no longer invisible.
//
// ringbuf_drop_map is a single-slot PERCPU_ARRAY, so the lookup yields this
// CPU's private counter. The add is still one atomic instruction, not a
// load, an add and a store: the raw tracepoint programs (signal.c, sock.c,
// exec.c) run on top of an interrupted program of this object on the same
// CPU, and a run that counted its own drop between the interrupted one's
// load and its store had its count overwritten - a lost record nobody
// counted (decision #71). The map is pre-allocated by the kernel: the
// lookup can only fail if the map is missing, in which case dropping the
// count is the correct, verifier-safe fallback.
static __always_inline void ior_count_ringbuf_drop(void) {
    __u32 key = 0;
    __u64 *drops = bpf_map_lookup_elem(&ringbuf_drop_map, &key);

    if (drops)
        __sync_fetch_and_add(drops, 1);
}

static __always_inline __u32 ior_histogram_bucket_index(__u64 duration_ns) {
    if (duration_ns < 1000)
        return 0;
    if (duration_ns < 10000)
        return 1;
    if (duration_ns < 100000)
        return 2;
    if (duration_ns < 1000000)
        return 3;
    if (duration_ns < 10000000)
        return 4;
    if (duration_ns < 100000000)
        return 5;
    if (duration_ns < 1000000000)
        return 6;
    return 7;
}

// ior_aggregate_has_timed_samples reports whether agg already holds at least
// one invocation with a measured duration. A row can carry untimed counts
// (ior_count_untimed_syscall below), whose invocations have no duration and so
// must never seed min_duration_ns; and on a PERCPU_HASH the slots of the other
// CPUs start zeroed. Either way "count == 1" no longer identifies the first
// timed sample, the histogram does: every timed update bumps exactly one
// bucket. max_duration_ns is non-zero for every settled timed row, because
// ior_on_syscall_exit clamps durations to at least 1ns, so the hot path costs
// one compare; the bucket scan only runs for fresh or untimed-only rows (and
// guards a row whose max store has not landed yet).
static __always_inline int ior_aggregate_has_timed_samples(const struct syscall_aggregate *agg) {
    if (agg->max_duration_ns)
        return 1;
    for (int i = 0; i < IOR_HISTOGRAM_BUCKETS; i++) {
        if (agg->duration_histogram[i])
            return 1;
    }
    return 0;
}

static __always_inline void ior_update_syscall_aggregate(__u32 enter_trace_id, __u64 duration_ns, __s64 ret) {
    __u32 bucket_idx;
    struct syscall_aggregate *existing;
    struct syscall_aggregate fresh = {};

    existing = bpf_map_lookup_elem(&syscall_aggregate_map, &enter_trace_id);
    bucket_idx = ior_histogram_bucket_index(duration_ns);
    if (bucket_idx >= IOR_HISTOGRAM_BUCKETS)
        bucket_idx = IOR_HISTOGRAM_BUCKETS - 1;
    // The clamp keeps the last bucket for an out-of-range index; the mask
    // (maps.h, decision #31) puts the bound on the register that indexes
    // duration_histogram below, in the map value and in fresh on the stack,
    // instead of leaving it to clang's codegen (task ll4).
    bucket_idx = iormesh_index_mask(bucket_idx, IOR_HISTOGRAM_BUCKETS);

    if (existing) {
        // Store order matters. ior's userspace reads this CPU's slot while it
        // may be half-updated, and derives the untimed part of count as count
        // minus the histogram total
        // (ior internal/syscall_aggregate_consumer.go; iormesh has no
        // reader of this map).
        // The kernel copies a slot to userspace in ascending address order,
        // and count is the first field of struct syscall_aggregate (maps.h),
        // so count is read first; storing it last means a torn read can only
        // show the other fields ahead of count, never count ahead of them.
        // Userspace handles "histogram ahead" exactly (a timed invocation in
        // flight). "Count ahead" would look like an untimed invocation and
        // be booked as one for good (its latency still arrives with a later
        // row); it cannot happen on x86, whose stores are not reordered. The
        // empty asm is a compiler barrier that keeps clang from sinking the
        // other stores below the count store; weakly ordered CPUs would need
        // a real barrier. The min seeding decision must come first, before
        // this very sample bumps the histogram that
        // ior_aggregate_has_timed_samples inspects.
        if (!ior_aggregate_has_timed_samples(existing) || duration_ns < existing->min_duration_ns)
            existing->min_duration_ns = duration_ns;
        existing->total_duration_ns += duration_ns;
        existing->duration_histogram[bucket_idx] += 1;
        if (duration_ns > existing->max_duration_ns)
            existing->max_duration_ns = duration_ns;
        if (ior_is_errno_ret(ret))
            existing->errors += 1;
        asm volatile("" ::: "memory");
        existing->count += 1;
        return;
    }

    fresh.count = 1;
    fresh.total_duration_ns = duration_ns;
    fresh.min_duration_ns = duration_ns;
    fresh.max_duration_ns = duration_ns;
    if (ior_is_errno_ret(ret))
        fresh.errors = 1;
    fresh.duration_histogram[bucket_idx] = 1;
    bpf_map_update_elem(&syscall_aggregate_map, &enter_trace_id, &fresh, BPF_ANY);
}

// ior_count_untimed_syscall counts one invocation of enter_trace_id into
// syscall_aggregate_map without a duration or a return value: only count
// moves. It is the fallback for an enter whose syscall_enter_state_map write
// failed (see ior_on_syscall_enter), where neither the start time nor the
// sampling decision survives until sys_exit, and it counts the sampled-out
// enters of noreturn syscalls, which have no duration at all
// (ior_on_noreturn_syscall_enter). The row's latency fields and
// histogram keep describing the timed invocations only, so a reader sees
// count > sum(histogram) and must not take min/max from a row without
// histogram samples (rawSyscallAggregate.add in
// ior internal/syscall_aggregate_consumer.go). Errors of untimed invocations
// are unknown and not counted.
static __always_inline void ior_count_untimed_syscall(__u32 enter_trace_id) {
    struct syscall_aggregate *existing;
    struct syscall_aggregate fresh = {};

    existing = bpf_map_lookup_elem(&syscall_aggregate_map, &enter_trace_id);
    if (existing) {
        existing->count += 1;
        return;
    }

    fresh.count = 1;
    bpf_map_update_elem(&syscall_aggregate_map, &enter_trace_id, &fresh, BPF_ANY);
}

// ior_sampling_rate returns the configured sampling rate of enter_trace_id:
// 0 = aggregate-only, 1 = emit every event (also the default for a syscall
// userspace did not configure), N = emit 1-in-N. The map stores rate + 1
// with 0 meaning "not configured" (see syscall_sampling_rate_map), so a
// missing slot, an untouched slot and an ID past the array's end all give
// the default 1.
static __always_inline __u32 ior_sampling_rate(__u32 enter_trace_id) {
    __u32 *configured = bpf_map_lookup_elem(&syscall_sampling_rate_map, &enter_trace_id);

    return (configured && *configured) ? *configured - 1 : 1;
}

static __always_inline int ior_sample_rate_emits(__u32 rate) {
    // A zero rate means aggregate-only mode for this syscall.
    if (rate == 0)
        return 0;
    if (rate == 1)
        return 1;
    return (bpf_get_prandom_u32() % rate) == 0;
}

static __always_inline int ior_should_emit_trace(__u32 enter_trace_id) {
    return ior_sample_rate_emits(ior_sampling_rate(enter_trace_id));
}

// Enter state and its two fallbacks.
//
// The aggregate map and the ring-buffer stream must partition the invocations
// exactly (see ior_on_syscall_exit), and the per-tid syscall_enter_state_map
// entry is what carries the sampling decision from sys_enter to sys_exit. Two
// situations leave a sys_exit without a matching entry, and both are handled
// so that every invocation whose sys_enter ior saw is counted exactly once:
//
//   1. The enter-state write fails. syscall_enter_state_map is a bounded
//      (32768) HASH, and a host-wide trace with more threads parked inside
//      traced syscalls (futex, epoll_wait, ...) fills it. A full map only
//      rejects tids without an entry yet (replacing an entry in place uses
//      the map's spare per-CPU element); rarer failures such as -EBUSY
//      bucket-lock contention or -ENOMEM take the same path, and those can
//      hit a tid that still holds an older entry, so ior_on_syscall_enter
//      tries to delete this tid's entry before falling back (best effort, see
//      there). Whatever the cause,
//      ior_on_enter_state_lost then decides by rate alone, without the
//      per-invocation sample: at rate 1 the enter is emitted and the
//      stateless exit below emits too, so userspace pairs them as usual; at
//      any other rate an emitted enter could never be paired (its exit is
//      suppressed), so the enter is suppressed and the invocation is counted
//      right here with ior_count_untimed_syscall. Its duration and errno are
//      lost, its count is not.
//
//   2. The exit has no entry of its own: the child side of clone/clone3/
//      fork/vfork (its first return runs in a task that never entered the
//      syscall), a syscall already in flight when the tracepoints were
//      attached, or case 1 above. A stale entry left by a different syscall
//      (enter_trace_id mismatch) is the same situation. An execve by a
//      non-leader thread returns under the leader's tid (de_thread), but
//      ior_on_exec_tid_change moves its entry there before the exit runs,
//      so it normally pairs; its exit stays stateless only when there was
//      nothing to move - -tid <leader> filtered the caller's enter - or
//      when the move's insert failed.
//      ior_stateless_exit_emits emits such an exit only when the syscall's
//      rate is 1, i.e. exactly when a rate-1 enter would have been emitted,
//      and never counts it: its enter was either never seen (nothing to
//      count, as at rate 1, where userspace drops the unpaired exit) or was
//      already counted by case 1. Emitting it at rate 0/N would ship an
//      orphan exit for an aggregate-only syscall - every clone child did so
//      before - and counting it would count a clone twice.
//
// The rate is read again at sys_exit. Userspace writes the sampling map once
// before the tracepoints are attached, so it cannot change between the two.

// The read/write aggregation's flush (rwagg.c, included after this file
// because it uses ior_count_ringbuf_drop). Every enter hook below calls it before anything else,
// except ior_on_rw_syscall_enter, the hook of the folded kinds themselves:
// a syscall that is not a folded read or write is a flush point, so the
// thread's folded calls reach the stream ahead of its record.
static __always_inline void iormesh_rw_flush(__u32 tid);

static __always_inline int ior_on_enter_state_lost(__u32 enter_trace_id, __u32 rate) {
    if (rate == 1)
        return 1;
    ior_count_untimed_syscall(enter_trace_id);
    return 0;
}

static __always_inline int ior_stateless_exit_emits(__u32 enter_trace_id) {
    return ior_sampling_rate(enter_trace_id) == 1;
}

// The per-syscall hooks below take the handler's timestamp instead of reading
// the clock themselves. Each generated handler calls bpf_ktime_get_boot_ns()
// exactly once and uses that one value both here and for ev->time, so a traced
// syscall costs two clock helper calls (one per side) instead of four, and the
// kernel-side duration (syscall_aggregate_map) and the userspace duration
// (exit ev->time - enter ev->time) are derived from the same two instants.
// Enter state is elided for most syscalls at rate 1 (task 2s2). The hash
// update here and the lookup + delete in ior_on_syscall_exit were the bulk of
// the ~280 ns a traced syscall cost (a bs=1 dd ran 2.6x slower): taking the
// state out of the rate-1 path made a traced 6M-syscall dd about 25% faster.
// At rate 1 the state carries nothing the exit needs: the sampling decision is
// "emit" (the exit reads the rate again, and ior_stateless_exit_emits says
// emit), the start time only feeds the kernel aggregate, which a rate-1
// syscall never writes, and a failed state write already degrades to the same
// stateless exit (ior_on_enter_state_lost). The exit therefore finds no entry
// and takes the stateless path, which is exactly what a missing entry did
// before for a map that was full.
//
// What does need the entry at rate 1 is the pending-filename recovery: its
// stash writes the user pointer onto the state (ior_stash_pending_filename)
// and the exit hook reads it back (ior_on_syscall_exit_take_filename). The
// output handle pointer of name_to_handle_at travels the same way, in the
// second slot (ior_stash_pending_handle, ior_on_syscall_exit_take_handle). The
// generator emits ior_on_syscall_enter_stateful for those enter handlers
// (handlerSpec.keepsEnterState in internal/generate/bpfhandler.go), which
// always writes the entry. io_uring_register needs it for two of its opcodes
// only and keeps the plain hook: ior_stash_ring_fds (iouring.c) writes the
// entry itself for those two, so that every other opcode stays off the map.
// Other rates need it everywhere: they carry the
// per-invocation sampling decision and the start time to the exit.
static __always_inline int ior_on_syscall_enter_impl(__u32 tid, __u32 enter_trace_id, __u64 now, int keep_state) {
    struct syscall_enter_state state = {};
    __u32 rate = ior_sampling_rate(enter_trace_id);
    long err;

    if (rate == 1 && !keep_state)
        return 1;
    state.start_ns = now;
    state.enter_trace_id = enter_trace_id;
    state.emit_event = ior_sample_rate_emits(rate) ? 1 : 0;
    err = bpf_map_update_elem(&syscall_enter_state_map, &tid, &state, BPF_ANY);
    if (err) {
        // A failed replacement (-EBUSY, -ENOMEM) can leave this tid's previous
        // entry behind; its exit would then pair with the wrong start time
        // and sampling decision. Dropping it is best effort: the delete can
        // hit the same -EBUSY bucket lock, and a leftover entry then still
        // falls to the mismatch check in ior_on_syscall_exit unless it is
        // for the same syscall. -E2BIG (full map) only rejects tids without
        // an entry, so there is nothing to delete.
        if (err != -IOR_E2BIG)
            bpf_map_delete_elem(&syscall_enter_state_map, &tid);
        return ior_on_enter_state_lost(enter_trace_id, rate);
    }
    return state.emit_event != 0;
}

// ior_on_syscall_enter is the enter hook of every syscall whose handler never
// stashes a pending filename; at rate 1 it writes no enter state.
//
// ior's enter hooks also fed its restart fold here (ior_restart_on_enter,
// ior internal/c/restart.c); iormesh does not lift the fold (task pf4,
// docs/implementation.md, M1 step 6): a call a signal interrupted and the
// kernel re-executed stays two rows, the first with its restart code.
static __always_inline int ior_on_syscall_enter(__u32 tid, __u32 enter_trace_id, __u64 now) {
    iormesh_rw_flush(tid);
    return ior_on_syscall_enter_impl(tid, enter_trace_id, now, 0);
}

// ior_on_rw_syscall_enter is ior_on_syscall_enter for the folded kinds (read,
// write; rwagg.c): no flush, since the call may continue the thread's hot
// loop; iormesh_rw_on_enter, which the generated handler calls next, decides.
static __always_inline int ior_on_rw_syscall_enter(__u32 tid, __u32 enter_trace_id, __u64 now) {
    return ior_on_syscall_enter_impl(tid, enter_trace_id, now, 0);
}

// ior_on_syscall_enter_stateful is the enter hook of the handlers that stash
// a pointer for their exit handler: a pending filename (path-capturing kinds
// and the output-path syscalls) and, for name_to_handle_at, the output
// struct file_handle pointer as well (ior_stash_pending_handle in handle.c,
// which uses the second filename slot). It writes the enter state at every
// rate, since a stash needs the entry.
static __always_inline int ior_on_syscall_enter_stateful(__u32 tid, __u32 enter_trace_id, __u64 now) {
    iormesh_rw_flush(tid);
    return ior_on_syscall_enter_impl(tid, enter_trace_id, now, 1);
}

// ior_on_noreturn_syscall_enter is the enter hook for noreturn syscalls
// (exit, exit_group, rt_sigreturn). A noreturn syscall never returns to the
// syscall site (exit/exit_group terminate; rt_sigreturn restores the
// pre-signal context, and restore_sigcontext sets orig_ax to -1, so
// ftrace_syscall_exit skips it), so its sys_exit tracepoint never fires and
// the matching exit handler is suppressed by the generator (see
// internal/generate/codegen.go isNoreturnSyscall). That decides the two
// differences from ior_on_syscall_enter:
//
//   - It does NOT write a per-tid entry into syscall_enter_state_map. With no
//     exit handler nothing would ever look up or bpf_map_delete_elem that
//     entry, so recording it would only leave stale per-tid entries crowding
//     the bounded (32768) map on hosts churning many distinct tids.
//   - The invocation is complete at enter, so the aggregate-vs-emit partition
//     that ior_on_syscall_exit applies at sys_exit happens here: an emitted
//     enter becomes a row in userspace (eventLoop.completeNoReturnEnter, which
//     counts it on the stats side), and an enter the sampling rate suppresses
//     (rate 0, or the N-1 of 1-in-N) is counted untimed in
//     syscall_aggregate_map. Before task pr2 a suppressed enter was counted
//     nowhere, so an aggregate-only exit_group never reached the Syscalls tab.
//     Untimed is the truthful shape: a noreturn syscall has no duration and no
//     return value, so it must neither add a histogram sample nor an error.
static __always_inline int ior_on_noreturn_syscall_enter(__u32 enter_trace_id) {
    // exit and exit_group: the thread's exit handler flushes too, but only
    // after this enter record.
    iormesh_rw_flush((__u32)iormesh_current_pid_tgid());
    if (ior_should_emit_trace(enter_trace_id))
        return 1;
    ior_count_untimed_syscall(enter_trace_id);
    return 0;
}

// ior_exit_enter_state is the exit side's one lookup of the per-tid enter
// state, for the exit handlers that must know the enter's verdict before
// they read the clock (the nine calls of the descriptor filter, below).
// Every other exit handler calls a hook that does the lookup itself
// (ior_on_syscall_exit_impl).
static __always_inline struct syscall_enter_state *ior_exit_enter_state(__u32 tid) {
    return bpf_map_lookup_elem(&syscall_enter_state_map, &tid);
}

// ior_exit_was_filtered reports whether state, which ior_exit_enter_state
// found for tid, is the verdict of a call the descriptor filter dropped at
// its enter (fdfilter.c, a run without the file family; decision #72), and
// takes the verdict with it. The exit handlers of the nine filtered calls
// ask it before they read the clock (internal/generate/fdfilter.go, task
// xv4): a dropped call sends nothing, so it needs no time, and where a
// clock read is dear (an hpet clocksource: microseconds) that read was
// most of what a dropped call cost the traced process. The exit is not
// counted in the aggregate either, which is for calls sampling suppressed.
//
// Only an entry of this syscall counts. A verdict another syscall left is a
// foreign entry like any other and stays for ior_on_syscall_exit_judged,
// which drops it and treats the exit as stateless. Such an entry is written
// only with the filter on, so in every other run this is a NULL test (rate
// 1 writes no state for these calls) or two compares.
static __always_inline int ior_exit_was_filtered(__u32 tid, __u32 enter_trace_id,
                                                 struct syscall_enter_state *state) {
    if (!state || state->enter_trace_id != enter_trace_id || state->emit_event != IORMESH_EMIT_FILTERED)
        return 0;
    bpf_map_delete_elem(&syscall_enter_state_map, &tid);
    return 1;
}

// ior_on_syscall_exit_state is the exit hook's work on the enter state its
// caller looked up (NULL: none). When the caller passes pending_filename /
// pending_filename2 (the path-capturing handlers), it hands the stashed user
// pointers back from that same lookup, so a path-capturing exit costs one
// syscall_enter_state_map lookup instead of one for the hook plus one per
// stash slot (task 0t2).
//
// The pointers are copied into the caller's locals BEFORE the entry is
// deleted at the bottom: the delete is why the old separate
// ior_take_pending_filename calls (now removed) had to precede the hook. They
// are copied only when the entry belongs to this syscall (enter_trace_id
// match); a missing or foreign entry is the stateless path and both outputs
// stay 0, exactly what the standalone take returned for it, so a stale entry
// can never graft a foreign path onto this pair. A NULL output pointer means
// the handler has no such slot; the callers pass compile-time constants, so
// the dead stores and branches vanish after inlining and the non-path handlers
// cost what they did.
//
// enter_ns, when asked for, is the entry's start_ns from the same lookup: the
// clock read the enter handler also stamped its enter record with. Only
// name_to_handle_at's exit asks (ior_on_syscall_exit_take_handle); it is 0 on
// the stateless path, like the pointers.
static __always_inline int ior_on_syscall_exit_state(__u32 tid, __u32 enter_trace_id, __s64 ret, __u64 now,
                                                     struct syscall_enter_state *state,
                                                     __u64 *pending_filename, __u64 *pending_filename2,
                                                     __u64 *enter_ns) {
    __u64 duration;
    __u8 emit_event = 1;

    if (pending_filename)
        *pending_filename = 0;
    if (pending_filename2)
        *pending_filename2 = 0;
    if (enter_ns)
        *enter_ns = 0;

    if (!state)
        return ior_stateless_exit_emits(enter_trace_id);
    // A different syscall's leftover entry says nothing about this one: drop
    // it (the tid is back at the syscall boundary, so it is dead anyway) and
    // treat the exit as stateless. See "Enter state and its two fallbacks".
    if (state->enter_trace_id != enter_trace_id) {
        bpf_map_delete_elem(&syscall_enter_state_map, &tid);
        return ior_stateless_exit_emits(enter_trace_id);
    }

    // A call the descriptor filter dropped at its enter (fdfilter.c, a run
    // without the file family): its exit is not sent, and not counted in
    // the aggregate either, which is for calls sampling suppressed. Such an
    // entry is written only with the filter on, so every other run takes
    // the branch never. The generated exit handlers of the filtered calls
    // have returned on it before they came here (ior_exit_was_filtered);
    // the branch stays for any caller that did not ask first.
    if (state->emit_event == IORMESH_EMIT_FILTERED) {
        bpf_map_delete_elem(&syscall_enter_state_map, &tid);
        return 0;
    }

    // The entry is ours: read the stashed pointers now, before the delete at
    // the end of this function.
    if (pending_filename)
        *pending_filename = state->pending_filename;
    if (pending_filename2)
        *pending_filename2 = state->pending_filename2;
    if (enter_ns)
        *enter_ns = state->start_ns;

    // A completed invocation always has a duration of at least 1ns in the
    // aggregate. A coarse clocksource can return the same reading at enter
    // and exit, but a 0 duration would leave min_duration_ns/max_duration_ns
    // at 0, which ior's reader reserves for "first timed sample still being
    // written" (normalizeTornSlot, ior internal/syscall_aggregate_consumer.go)
    // and would then drop the slot's latency for the rest of the session.
    // The clamp also covers a start timestamp ahead of now.
    duration = now > state->start_ns ? now - state->start_ns : 1;

    emit_event = state->emit_event;

    // Aggregate-vs-emit partitioning: this map counts exactly the syscalls
    // that userspace will NOT see as ring-buffer events, so the kernel
    // aggregate and the per-event stream are disjoint and their sum is the
    // true invocation count:
    //   rate 0 (aggregate-only): nothing is emitted, everything lands here.
    //   rate 1 (trace all):      everything is emitted, nothing lands here
    //                            (the aggregate map stays empty for it).
    //   rate N (1-in-N):         the ~1/N emitted pairs are counted user-side
    //                            by the stats engine, the other (N-1)/N land
    //                            here and are merged in by the aggregate
    //                            drainer — no double counting, no scaling
    //                            estimate.
    // Counting emitted events here as well would double-count every traced
    // syscall once the drainer ingests rows for sampled trace IDs.
    //
    // Pairing uses the explicit enter_trace_id passed by the generated exit
    // handler, avoiding any numeric adjacency assumption between
    // kernel-assigned enter and exit tracepoint IDs. A mismatching entry has
    // already been diverted to the stateless path above; the ID check below
    // restates that invariant right at the only aggregate write.
    if (!emit_event && state->enter_trace_id == enter_trace_id)
        ior_update_syscall_aggregate(state->enter_trace_id, duration, ret);

    bpf_map_delete_elem(&syscall_enter_state_map, &tid);
    return emit_event != 0;
}

// ior_on_syscall_exit_impl is the one exit hook of the handlers that read
// the clock first: it looks the per-tid enter state up exactly once and
// hands it to ior_on_syscall_exit_state, which see for the out pointers.
static __always_inline int ior_on_syscall_exit_impl(__u32 tid, __u32 enter_trace_id, __s64 ret, __u64 now,
                                                    __u64 *pending_filename, __u64 *pending_filename2,
                                                    __u64 *enter_ns) {
    return ior_on_syscall_exit_state(tid, enter_trace_id, ret, now, ior_exit_enter_state(tid),
                                     pending_filename, pending_filename2, enter_ns);
}

// ior_on_syscall_exit is the exit hook of every handler that recovers no
// pending filename.
static __always_inline int ior_on_syscall_exit(__u32 tid, __u32 enter_trace_id, __s64 ret, __u64 now) {
    return ior_on_syscall_exit_impl(tid, enter_trace_id, ret, now, 0, 0, 0);
}

// ior_on_syscall_exit_judged is ior_on_syscall_exit for the exit handlers of
// the descriptor filter's nine calls, which looked the enter state up
// themselves (ior_exit_enter_state) and returned for a dropped call
// (ior_exit_was_filtered) before they read the clock: it goes on with that
// state, so such an exit still costs one lookup. now is read after the
// lookup there, not before it as in every other exit handler; it is still
// the handler's one clock read, taken before anything is sent, and both the
// duration here and ev->time use it.
static __always_inline int ior_on_syscall_exit_judged(__u32 tid, __u32 enter_trace_id, __s64 ret, __u64 now,
                                                      struct syscall_enter_state *state) {
    return ior_on_syscall_exit_state(tid, enter_trace_id, ret, now, state, 0, 0, 0);
}

// ior_on_syscall_exit_take_filename is the exit hook of the path-capturing
// kinds and the output-path syscalls: besides the hook's own work it returns
// the pointer the matching enter handler stashed (see
// ior_stash_pending_filename), or 0 when there is none to use.
static __always_inline int ior_on_syscall_exit_take_filename(__u32 tid, __u32 enter_trace_id, __s64 ret, __u64 now,
                                                             __u64 *pending_filename) {
    return ior_on_syscall_exit_impl(tid, enter_trace_id, ret, now, pending_filename, 0, 0);
}

// ior_on_syscall_exit_take_filenames is the same for the two-path kinds
// (rename/link, move_mount): it also returns the second slot. The exit of
// io_uring_register takes its array pointer and opcode through it as well
// (iouring.c), and is the one handler that acts on what it took before it
// looks at the verdict.
static __always_inline int ior_on_syscall_exit_take_filenames(__u32 tid, __u32 enter_trace_id, __s64 ret, __u64 now,
                                                              __u64 *pending_filename, __u64 *pending_filename2) {
    return ior_on_syscall_exit_impl(tid, enter_trace_id, ret, now, pending_filename, pending_filename2, 0);
}

// ior_on_syscall_exit_take_handle is the exit hook of name_to_handle_at
// (outputHandleSyscalls in internal/generate/classify.go). Its second slot
// holds the output struct file_handle pointer (ior_stash_pending_handle in
// handle.c) rather than a second path, and it also returns the time of the
// enter that wrote the entry: the handle record carries it so that userspace
// can tell whether the enter it has pending is this call's
// (struct file_handle_event in types.h). Still one lookup.
static __always_inline int ior_on_syscall_exit_take_handle(__u32 tid, __u32 enter_trace_id, __s64 ret, __u64 now,
                                                           __u64 *pending_filename, __u64 *pending_handle,
                                                           __u64 *enter_ns) {
    return ior_on_syscall_exit_impl(tid, enter_trace_id, ret, now, pending_filename, pending_handle, enter_ns);
}

// ior_on_exec_tid_change carries an in-flight execve's enter state across the
// tid change a non-leader exec makes. It is called from sched_process_exec
// (exec.c) with the tracepoint's old_pid (the caller's pre-exec tid) and the
// current tid.
//
// When a thread other than the group leader calls execve, de_thread() kills
// every other thread, waits for the leader to become a zombie and then
// swaps pids with it: the exec'ing task continues under the leader's tid
// (== tgid), and sys_exit_execve fires under that tid. The entry
// ior_on_syscall_enter wrote under the old tid would never be looked up
// again - it lingered until tid reuse, crowding the bounded map - and the
// exit ran down the stateless path, so the invocation lost its duration and,
// at a rate other than 1, was never counted at all.
//
// Moving the entry to the new tid lets ior_on_syscall_exit pair it as usual.
// Whatever the new tid still holds belongs to the dead leader: a zombie
// already passed its own sys_exit (which deleted its entry), and anything left
// is stale, so BPF_ANY overwrites it. The old entry is deleted before the
// insert, which frees its slot for the insert on a full map.
//
// Two cases cannot pair and fall back to counting (see "Enter state and its
// two fallbacks"):
//   - The insert fails. The exit then finds no entry and is stateless, which
//     is exactly the lost-state case 1: ior_on_enter_state_lost counts the
//     invocation untimed unless the rate is 1 (where the stateless exit is
//     emitted and pairs in userspace).
//   - The new tid is out of scope (in_scope 0, e.g. -tid traced the
//     exec'ing thread and the leader's tid is filtered): the exit handler
//     never runs. An invocation whose enter was not emitted would have been
//     counted there, so it is counted here, untimed. An emitted enter is
//     userspace's: the exec record, still emitted for the traced caller and
//     flagged exit_untraced (ior_exec_record_scope in exec.c), makes
//     userspace complete it, so it is counted exactly once - unless that
//     record's ring-buffer reserve fails: the entry is already gone here, no
//     exit arrives and there is no exit for adoptLostExecCaller to adopt
//     from, so the invocation is lost (the drop is counted in
//     ringbuf_drop_map; the parked enter ages out of userspace's LRU).
static __always_inline void ior_on_exec_tid_change(__u32 old_tid, __u32 new_tid, int in_scope) {
    struct syscall_enter_state moved;
    struct syscall_enter_state *state;

    if (old_tid == new_tid)
        return;
    state = bpf_map_lookup_elem(&syscall_enter_state_map, &old_tid);
    if (!state)
        return;
    moved = *state;
    bpf_map_delete_elem(&syscall_enter_state_map, &old_tid);

    if (!in_scope) {
        if (!moved.emit_event)
            ior_count_untimed_syscall(moved.enter_trace_id);
        return;
    }
    if (bpf_map_update_elem(&syscall_enter_state_map, &new_tid, &moved, BPF_ANY))
        ior_on_enter_state_lost(moved.enter_trace_id, ior_sampling_rate(moved.enter_trace_id));
}

// ior_on_exec_exit_unseen settles the in-flight enter state of an execve
// whose sys_exit will never fire although the task stays in scope: the exec
// loaded a 32-bit program, and the classic syscall tracepoints ignore the
// 32-bit syscall the task is now in (ior_exec_into_compat in exec.c, which
// calls this from sched_process_exec with the post-exec tid).
//
// It is the out-of-scope branch of ior_on_exec_tid_change for a task that did
// not change scope: the entry is deleted, since no exit handler will - it
// used to linger until the tid was reused, crowding the bounded map - and an
// invocation whose enter was not emitted is counted here, untimed, because
// the exit handler that would have counted it never runs. An emitted enter
// is userspace's: the exec record is flagged exit_untraced and completes it
// (eventLoop.completeUntracedExec), so it is counted exactly once, unless
// that record's ring-buffer reserve fails (the same residual as there).
//
// Whatever entry the tid holds at this point is the exec's own: the task is
// inside execve, and a traced enter of it wrote the entry. Without one
// (execve not traced, or filtered) there is nothing to settle. The two
// fields are copied out before the delete frees the element.
static __always_inline void ior_on_exec_exit_unseen(__u32 tid) {
    struct syscall_enter_state *state = bpf_map_lookup_elem(&syscall_enter_state_map, &tid);
    __u32 enter_trace_id, emitted;

    if (!state)
        return;
    enter_trace_id = state->enter_trace_id;
    emitted = state->emit_event;
    bpf_map_delete_elem(&syscall_enter_state_map, &tid);
    if (!emitted)
        ior_count_untimed_syscall(enter_trace_id);
}

// Recovering a path whose sys_enter read faulted.
//
// bpf_probe_read_user_str() is a *nofault* read: it runs with page faults
// disabled, so it cannot bring in a user page that is not resident and returns
// -EFAULT instead, leaving no name in the destination buffer. For path-taking
// syscalls that is not a rare corner case. The path string usually lives in
// freshly mapped, never-touched memory - the classic case is the very first
// openat a program makes through a library it has only just mmap'ed, where the
// string sits in the library's .rodata and nothing has faulted that page in
// yet. Measured on this tree, ~2% of system-wide openat events and ~15% of the
// openats of short-lived fork/exec workloads lost their filename that way. The
// row then printed "E:name", the descriptor was registered under the empty
// string so every later read/write/close on it lost its path too, and -path
// could not match a name that was never captured.
//
// Retrying at sys_enter cannot help (the page is still not resident and the
// read still cannot fault), but by sys_exit the kernel itself has copied the
// path in through getname(), so the page is resident and the identical read
// succeeds. The helpers below implement exactly that: the enter handler
// stashes the user pointer on failure, the exit handler takes it back and
// re-reads the string into a control record that userspace splices into the
// still-pending enter event before the pair is completed.
//
// Every kind that captures a path does this: the open kinds and named
// descriptor creators (memfd_create/fsopen), where a lost name also propagates
// past the row into the fd table, and the pathname, fd-pathname, name
// (rename/link) and two-fd-names (move_mount) kinds - stat, access, unlink,
// inotify_add_watch, rename, move_mount, ... - where a lost name leaves the
// row with an empty file so -path cannot match it and the Files tab attributes
// it to ''. exec alone does not recover: a successful exec replaces the
// address space the stashed pointer belonged to. The exit-side kernel read
// only fails again when the kernel never copied the path in (the syscall
// bailed out before getname(), e.g. on a bad flags word or descriptor); that
// read is then discarded and the row keeps its empty name, exactly as before.
// The control event keeps its original open-oriented name for wire/runtime
// compatibility, but the recovery mechanism itself is intentionally shared.
//
// The rename/link family and move_mount capture two paths (oldname/newname,
// from_pathname/to_pathname). Each has its own stash slot (pending_filename /
// pending_filename2 in syscall_enter_state) and its fixup record says which
// it belongs to (open_name_fixup_event.slot), because
// either, both or neither read can fault and the two recoveries are
// independent: the first being recovered must never be spliced over the second.
//
// getcwd reuses the same helpers for a different reason: its path is an
// OUTPUT buffer the kernel only fills during the call, so there is nothing to
// read at sys_enter (outputPathSyscalls in internal/generate/classify.go). Its
// enter handler stashes args[0] unconditionally once ior_on_syscall_enter has
// decided to emit the event; its exit handler takes the pointer the same way
// (ior_on_syscall_exit_take_filename) but emits the fixup only when
// ctx->ret > 0, because a failed getcwd wrote nothing into the buffer.
// ior's userspace attaches that string to the pending pair instead of
// splicing it into the (header-only) enter event (applyCapturedOutputPath /
// finishGetcwdPath, ior internal/eventloop_getcwd.go); iormesh's getcwd is
// outside its traced families (internal/tracepoints).

// ior_stash_pending_filename records filename_ptr on this tid's in-flight
// syscall state so the matching exit handler can read the string there. The
// path kinds call it only on the read-failure path, so the extra map lookup
// stays off their hot path; getcwd calls it on every emitted enter, since its
// output buffer can only be read at sys_exit (see above).
static __always_inline void ior_stash_pending_filename(__u32 tid, __u64 filename_ptr) {
    struct syscall_enter_state *state = bpf_map_lookup_elem(&syscall_enter_state_map, &tid);

    if (state)
        state->pending_filename = filename_ptr;
}

// ior_stash_pending_filename2 is the second-path slot of the two-path kinds
// (rename/link newname, move_mount to_pathname), with the same contract as
// ior_stash_pending_filename above. The exit side reads both slots through
// ior_on_syscall_exit_take_filename(s); there is no separate take helper any
// more, because it cost an extra map lookup per slot (task 0t2).
//
// name_to_handle_at, which has one path, puts a different pointer in this
// slot: its output struct file_handle (ior_stash_pending_handle in handle.c).
static __always_inline void ior_stash_pending_filename2(__u32 tid, __u64 filename_ptr) {
    struct syscall_enter_state *state = bpf_map_lookup_elem(&syscall_enter_state_map, &tid);

    if (state)
        state->pending_filename2 = filename_ptr;
}

// Paths longer than the enter record's field (iormesh).
//
// A path field holds MAX_FILENAME_LENGTH bytes, and bpf_probe_read_user_str
// cuts a longer path to that and calls it a success. ior showed the head as if
// it were the path; in iormesh a file's path is its identity in the trace and
// the graph, so two files in one deep directory became one, under a path that
// does not exist. So the enter handlers mark a path that fills its field
// PATH_READ_CUT and stash its pointer as for a faulted read, and the exit
// handler sends the whole path (ior_emit_long_name_fixup). Without that record
// (a full ring, a page gone by the exit) the path is unknown.
//
// How a full field is told: iormesh_path_begin clears the byte before the
// terminator's last possible place, the capture runs, and iormesh_path_end
// looks at that byte again. Only a string of MAX_FILENAME_LENGTH - 1 bytes,
// uncut, or a longer one, cut, writes it: behind a shorter string's NUL the
// helper writes nothing or zeros (Linux 5.10, commit 6fa6d28051e9), and a
// failed read zeroes the field. The two full cases look alike, so both take
// the long record. The helper's result would say the same; the byte leaves
// the capture between the two hooks as ior generates it.

// IORMESH_PATH_LAST is the index of a full path field's last character.
#define IORMESH_PATH_LAST (MAX_FILENAME_LENGTH - 2)

// iormesh_path_begin prepares a path field for iormesh_path_end's test and
// returns the path's user pointer for it. The pointer is read here, once: with
// a second read of ctx->args behind the capture's branches clang computed its
// offset once for all of them, and the verifier refuses a ctx pointer with a
// variable added.
static __always_inline __u64 iormesh_path_begin(char *path, __u64 ptr) {
    path[IORMESH_PATH_LAST] = 0;
    return ptr;
}

// iormesh_path_end marks a path that fills its field and stashes its user
// pointer, for the first (or only) path of an enter record. A path that fits
// costs one load and a compare.
static __always_inline void iormesh_path_end(__u32 tid, const char *path, __u32 *status, __u64 ptr) {
    if (!path[IORMESH_PATH_LAST])
        return;
    *status = PATH_READ_CUT;
    ior_stash_pending_filename(tid, ptr);
}

// iormesh_path_end2 is iormesh_path_end for the second path.
static __always_inline void iormesh_path_end2(__u32 tid, const char *path, __u32 *status, __u64 ptr) {
    if (!path[IORMESH_PATH_LAST])
        return;
    *status = PATH_READ_CUT;
    ior_stash_pending_filename2(tid, ptr);
}

// String fields in ring-buffer records.
//
// bpf_ringbuf_reserve() hands out memory that is not zeroed: until a handler
// writes them, the bytes of a record are whatever an earlier record of the same
// ring buffer left there. (That is not a verifier concern - ring-buffer memory
// is not stack memory, so the verifier does not track whether it has been
// initialized.) The generated handlers used to clear every string field with a
// full-buffer __builtin_memset before reading it - 256 bytes per path, 512 for
// the two names of a rename, i.e. 32 or 64 stores on every event - so that a
// record carried nothing but the captured string and zeros.
//
// Userspace never reads past a string's first NUL: every consumer goes through
// types.StringValue, and the *_status field, not the bytes, says whether the
// read succeeded. So a string field only has to be terminated. A successful
// bpf_probe_read_user_str() writes the NUL itself (it also truncates an
// over-long string to size - 1 bytes plus NUL); on every other path - a NULL
// pointer, a failed read, or a kind that does not capture that string - the
// generated code writes the first byte (writeStringTerminator in
// internal/generate/bpfhandler.go). It does so even after a failed read, where
// the helper zero-fills the destination as well, so the empty result does not
// depend on that helper detail. bpf_get_current_comm() always writes all of
// comm (NUL-padded), so comm needs no initialization at all.
//
// Decision: the bytes after the terminator stay stale. They can only come from
// earlier records of this same ring buffer, whose whole data area ior - its
// only reader - already has mapped read-only, so they expose nothing ior could
// not read anyway. They must still never reach output: the decoders copy
// them into pooled Go structs, and everything that turns a string field into
// text has to stop at the NUL. That includes the generated String() methods -
// fmt's %v of an event - which a log line or TUI row may render; they
// rendered whole arrays until the task 79 review and now go through
// types.StringValue as well
// (writeStringMethod in internal/generate/typesgo.go). Only the test-only
// Equals() still compares whole arrays. The generator tests pin the BPF shape
// (internal/generate/stringterminator_test.go) and userspace tests pin that
// garbage after the NUL cannot change a decoded string
// (internal/types/stringtail_test.go; ior also pins its rows in
// ior internal/eventloop_stringtail_test.go). In iormesh the reader is the
// tracer (internal/bpf), which maps the ring the same way.

// ior_emit_long_name_fixup is ior_emit_name_fixup for a path that fills the
// compact record's field: it sends the path, up to PATH_MAX, in a
// LONG_NAME_FIXUP_EVENT.
static __always_inline void ior_emit_long_name_fixup(__u32 tid, __u32 enter_trace_id,
                                                     __u64 filename_ptr, __u32 slot) {
    struct long_name_fixup_event *ev;

    ev = bpf_ringbuf_reserve(&event_map, sizeof(struct long_name_fixup_event), 0);
    if (!ev) {
        ior_count_ringbuf_drop();
        return;
    }

    ev->event_type = LONG_NAME_FIXUP_EVENT;
    ev->trace_id = enter_trace_id;
    ev->tid = tid;
    ev->slot = slot;
    if (bpf_probe_read_user_str(ev->filename, sizeof(ev->filename), (void *)filename_ptr) < 0) {
        bpf_ringbuf_discard(ev, 0);
        return;
    }

    bpf_ringbuf_submit(ev, 0);
}

// ior_emit_name_fixup reads the identifying string at sys_exit - a second
// read of a faulted path, or the first read of getcwd's output buffer, which
// the generated caller guards with ctx->ret > 0 - and publishes it as a
// compact OPEN_NAME_FIXUP_EVENT control record tagged with the path slot it
// belongs to. It is reserved and submitted before the exit event of the same
// syscall, and the ring buffer preserves that order, so the single userspace
// consumer always applies the fix while the enter event is still pending and
// unpaired.
//
// A still-failing read is discarded rather than submitted. A successful read
// of an empty C string returns 1 and is deliberately submitted: that control
// record proves the original non-NULL pathname was a valid empty string. A
// string that fills the field may be cut, and goes out whole in the long
// record instead.
static __always_inline void ior_emit_name_fixup(__u32 tid, __u32 enter_trace_id,
                                                __u64 filename_ptr, __u32 slot) {
    struct open_name_fixup_event *ev;
    long len;

    if (!filename_ptr)
        return;

    ev = bpf_ringbuf_reserve(&event_map, sizeof(struct open_name_fixup_event), 0);
    if (!ev) {
        ior_count_ringbuf_drop();
        return;
    }

    ev->event_type = OPEN_NAME_FIXUP_EVENT;
    ev->trace_id = enter_trace_id;
    ev->tid = tid;
    ev->slot = slot;
    // No memset: a submitted record always holds a successful read, which is
    // NUL-terminated (see "String fields in ring-buffer records" above).
    len = bpf_probe_read_user_str(ev->filename, sizeof(ev->filename), (void *)filename_ptr);
    if (len < 0) {
        bpf_ringbuf_discard(ev, 0);
        return;
    }
    if (len == sizeof(ev->filename)) {
        bpf_ringbuf_discard(ev, 0);
        ior_emit_long_name_fixup(tid, enter_trace_id, filename_ptr, slot);
        return;
    }

    bpf_ringbuf_submit(ev, 0);
}

// ior_emit_open_name_fixup publishes the fixup of the first (or only) path of
// an enter event: filename, pathname or oldname (move_mount's from_pathname
// is its oldname). Despite the name it serves every recovering kind, not just
// open.
static __always_inline void ior_emit_open_name_fixup(__u32 tid, __u32 enter_trace_id,
                                                     __u64 filename_ptr) {
    ior_emit_name_fixup(tid, enter_trace_id, filename_ptr, OPEN_NAME_FIXUP_SLOT_FIRST);
}

// ior_emit_second_name_fixup publishes the fixup of the second path of the
// two-path kinds - the rename/link newname, move_mount's to_pathname (see
// "Recovering a path whose sys_enter read faulted").
static __always_inline void ior_emit_second_name_fixup(__u32 tid, __u32 enter_trace_id,
                                                       __u64 filename_ptr) {
    ior_emit_name_fixup(tid, enter_trace_id, filename_ptr, OPEN_NAME_FIXUP_SLOT_SECOND);
}

// The class of a process (decision #48), in bits 8 to 15 of the fork
// record's scope_flags and the exit record's exit_flags. UNKNOWN counts as
// a target. NONE, "its creator was certainly not traced", is only for fork
// records (iormesh_inherit, exec.c). internal/types has copies of these.
#define IORMESH_CLASS_UNKNOWN 0
#define IORMESH_CLASS_NONE 1
#define IORMESH_CLASS_TARGET 2
#define IORMESH_CLASS_FOLLOWED 3
#define IORMESH_CLASS_SHIFT 8

// iormesh_clock (activate.c) is slot i of clock_map, declared here for
// iormesh_following.
static __always_inline __u64 *iormesh_clock(__u32 i);

// iormesh_following says whether the kernel still traces followed
// processes: the session follows (IORMESH_FOLLOWED) and its drain has not
// set the switch (decision #53, clock_map's IORMESH_CLOCK_DRAIN). Every
// reader of a follow_map word asks it only after it has found one, so a
// target's record and an untraced process pay nothing for it, a followed
// one an inlined array lookup and a load. Once set, the switch stays, and
// one CPU's reads of one word never go back in time, so within one
// program run every read after one that saw it set sees it set too.
static __always_inline int iormesh_following(void) {
    __u64 *drain;

    if (!IORMESH_FOLLOWED)
        return 0;
    drain = iormesh_clock(IORMESH_CLOCK_DRAIN);
    return drain && !*(volatile __u64 *)drain;
}

// iormesh_entry_class is the class of tgid's entry, TARGET or FOLLOWED, or
// UNKNOWN if it has none that is traced. It activates nothing (an UNANN
// entry is not traced yet): the hooks that may activate their own process
// use iormesh_gate below first. The target hint (targethint.c)
// rules most tgids out before the lookups. A process moves from follow_map
// to target_map without a moment in neither, so target_map is read again:
// a move between the first two lookups would otherwise look like no entry.
// (Not shown for weakly ordered CPUs, which may reorder these reads.)
// After the drain switch a followed word counts as none (iormesh_following,
// decision #53); target_map is read as before.
static __always_inline __u32 iormesh_entry_class(__u32 tgid) {
    struct iormesh_target *t;
    struct iormesh_followed *f;

    if (!iormesh_target_hint(tgid))
        return IORMESH_CLASS_UNKNOWN;
    t = bpf_map_lookup_elem(&target_map, &tgid);
    if (t && IORMESH_WORD_STATE(t->word) == IORMESH_STATE_TRACED)
        return IORMESH_CLASS_TARGET;
    if (!IORMESH_FOLLOWED)
        return IORMESH_CLASS_UNKNOWN;
    f = bpf_map_lookup_elem(&follow_map, &tgid);
    if (f && IORMESH_WORD_STATE(f->word) == IORMESH_STATE_TRACED && iormesh_following())
        return IORMESH_CLASS_FOLLOWED;
    t = bpf_map_lookup_elem(&target_map, &tgid);
    return t && IORMESH_WORD_STATE(t->word) == IORMESH_STATE_TRACED ? IORMESH_CLASS_TARGET : IORMESH_CLASS_UNKNOWN;
}

// iormesh_pid_targeted reports whether tgid is one of the traced processes.
// ior gated on a single TGID baked into rodata (PID_FILTER, -1 meaning
// trace-all); iormesh traces several processes per session and their
// children, which a load-time constant cannot express. So the set is a hash
// map (target_map, maps.h) that userspace fills and the task_newtask handler
// extends (exec.c). There is no trace-all value any more: an empty map traces
// nothing, which is also what a pattern session does until its first match. A
// PENDING entry (pattern sessions, waiting for userspace's verdict) is not
// traced yet.
//
// A followed process is traced, too, by its entry in follow_map.
static __always_inline int iormesh_pid_targeted(__u32 tgid) {
    return iormesh_entry_class(tgid) != IORMESH_CLASS_UNKNOWN;
}

// iormesh_word_live reports whether word w is traced or may become so
// (UNANN).
static __always_inline int iormesh_word_live(__u64 w) {
    return IORMESH_WORD_STATE(w) == IORMESH_STATE_TRACED || IORMESH_WORD_STATE(w) == IORMESH_STATE_UNANN;
}

// iormesh_target_live reports whether tgid's target_map entry is live
// (iormesh_word_live).
static __always_inline int iormesh_target_live(__u32 tgid) {
    struct iormesh_target *t = bpf_map_lookup_elem(&target_map, &tgid);

    return t && iormesh_word_live(t->word);
}

// iormesh_entry_live reports whether tgid has a live entry in either map:
// the fork hook's test of a child that has not run, which activates
// nothing. After the drain switch a followed word is not live: it can no
// longer activate (decision #53).
static __always_inline int iormesh_entry_live(__u32 tgid) {
    struct iormesh_followed *f;

    if (!iormesh_target_hint(tgid))
        return 0;
    if (iormesh_target_live(tgid))
        return 1;
    if (!IORMESH_FOLLOWED)
        return 0;
    f = bpf_map_lookup_elem(&follow_map, &tgid);
    return f && iormesh_word_live(f->word) && iormesh_following();
}

// IORMESH_ACT_LOST is iormesh_activate's answer for an event that is lost
// (activate.c), which is no class.
#define IORMESH_ACT_LOST 0xffU

// iormesh_activate (activate.c) is the slow path below, for a pid with an
// UNANN entry (decision #51): not inlined, so declared here, as is the read
// of the current process's start it gets (procstart.c).
static __noinline __u32 iormesh_activate(__u32 pid, __u64 start, __u32 own);
static __always_inline __u64 iormesh_current_start(void);

// iormesh_gate is the current process tgid's target-set test: the class it
// is traced as, or 0. An UNANN entry, one taken on and not announced yet, is
// activated first (activate.c), which puts its activation record into the
// ring before any record this answer lets through; that costs the fast
// path one compare of the state bits. A lost activation is 0: its drop is
// counted there. A tgid the target hint (targethint.c) rules out costs one
// array access instead of the hash lookup: that is nearly every call
// filter() sees. target_map is read first, as targets make most records,
// and again for the reason iormesh_entry_class gives. The process is the
// current one, so its activation of a target word frees its followed room
// (decision #52, iormesh_activate). After the drain switch (decision #53)
// a followed word is neither traced nor activated: the process makes no
// record unless target_map has it, which is read first, so a promotion in
// flight activates as a target. The switch is read only once a followed
// word was found.
static __always_inline __u32 iormesh_gate(__u32 tgid) {
    struct iormesh_target *t;
    struct iormesh_followed *f;
    __u64 w;
    __u32 class;

    if (!iormesh_target_hint(tgid))
        return 0;
    t = bpf_map_lookup_elem(&target_map, &tgid);
    if (t) {
        w = t->word;
        if (IORMESH_WORD_STATE(w) == IORMESH_STATE_TRACED)
            return IORMESH_CLASS_TARGET;
        if (IORMESH_WORD_STATE(w) == IORMESH_STATE_UNANN)
            goto activate;
    }
    if (IORMESH_FOLLOWED) {
        f = bpf_map_lookup_elem(&follow_map, &tgid);
        if (f && iormesh_following()) {
            w = f->word;
            if (IORMESH_WORD_STATE(w) == IORMESH_STATE_TRACED)
                return IORMESH_CLASS_FOLLOWED;
            if (IORMESH_WORD_STATE(w) == IORMESH_STATE_UNANN)
                goto activate;
        }
        t = bpf_map_lookup_elem(&target_map, &tgid);
        if (t && IORMESH_WORD_STATE(t->word) == IORMESH_STATE_TRACED)
            return IORMESH_CLASS_TARGET;
    }
    return 0;
activate:
    class = iormesh_activate(tgid, iormesh_current_start(), 1);
    return class == IORMESH_ACT_LOST ? 0 : class;
}

// iormesh_filter_tgid is filter()'s target-set test, iormesh_gate. Unlike
// iormesh_pid_targeted it counts every record a PENDING process loses while
// userspace decides whether it matches the pattern: that count is the
// attach_gap drop userspace reports once it adopts the process (maps.h), so
// the gap is never silent. Only filter() counts, so each record is counted
// once; it runs once per enter or exit handler, which emits one record each.
// A followed process is traced also while it has a pending entry, so it
// loses nothing to a verdict. The entry is looked up afresh for the count:
// the gate's pointer may be another pid's element by now.
static __always_inline int iormesh_filter_tgid(__u32 tgid) {
    struct iormesh_target *t;

    if (iormesh_gate(tgid))
        return 1;
    if (!iormesh_target_hint(tgid))
        return 0;
    t = bpf_map_lookup_elem(&target_map, &tgid);
    if (t && IORMESH_WORD_STATE(t->word) == IORMESH_STATE_PENDING)
        __sync_fetch_and_add(&t->gap, 1);
    return 0;
}

// filter() decides whether the current task's syscall is in scope: its TGID
// must be a TRACED entry of target_map (iormesh_filter_tgid) and, as in ior, an
// optional TID_FILTER narrows that to one thread. The tracer's own TGID is
// excluded first (IOR_PID_FILTER), so a target set that ever named the tracer
// could not make it trace itself. Children of traced processes are in the map
// because the task_newtask handler inserted them before their first syscall
// (exec.c, M2 process-tree following).
//
// The pid and tid are the tracer's namespace numbers (iormesh_filter_pid_tgid,
// pidns.c, M7): the host's in host mode. A task outside the tracer's
// namespace gets pid 0, which is never a target, so the lookup is skipped.
static __always_inline int filter(__u32 *pid, __u32 *tid) {
    u64 pid_tgid = iormesh_filter_pid_tgid();
    *pid = pid_tgid >> 32;

    // Ignore the tracer's own userland process.
    if (*pid == IOR_PID_FILTER) {
        return FILTER;
    }

    *tid = pid_tgid & 0xFFFFFFFF;
    if (!*pid)
        return FILTER;
    if (!iormesh_filter_tgid(*pid))
        return FILTER;
    if (-1 == TID_FILTER || *tid == TID_FILTER)
        return ACCEPT;
    return FILTER;
}
