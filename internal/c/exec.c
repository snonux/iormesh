// Adapted from ior internal/c/exec.c @ b21afc50328c.
// Changes: the PID_FILTER tests are iormesh_pid_targeted (target_map); M2
// adds process-tree following (iormesh_inherit), the removal of exited
// processes from target_map (iormesh_forget_target) and the pattern
// session's exec watch (iormesh_watch_exec, exec_argv_event), the argv of
// traced execs (iormesh_emit_argv, PROCESS_ARGV_EVENT) and the read/write
// aggregation's flush points (iormesh_rw_flush/_forget, rwagg.c, M2 step 11);
// the Java mark's reset on thread exit (iormesh_java_mark_forget, javamark.c,
// task td4); pids and tids in the tracer's PID namespace (pidns.c, M7);
// target_map's kernel inserts and removals keep the target hint
// (targethint.c, task 9f4); ior_exit_group_dead's verification note names
// the root test that runs both of its paths (task nf4); the restart fold's
// ior_restart_forget is gone with restart.c (task pf4); task_rename's comments
// say how iormesh attaches and consumes it (task 0g4); comments that cited
// ior's Go files and tests name them as ior's or iormesh's own (task gj4);
// exec, exit, fork and argv records carry an exact process start
// (procstart.c, task iq4); a new process gets its creator's class, target or
// followed, and the fork and exit records carry the process's (task jq4); the
// exit clears the hint bit with an atomic and after both entries go; the fork,
// exec and exit hooks activate their process first, a child gets an UNANN
// word with the fork's bound, written by compare-and-exchange, a stale
// TRACED word is re-armed, and the fork record's time is the bound (decision
// #51, task kq4); after kq4's review, the fork hook keeps the gate's class of
// a creator taken on again, the rename and the exit record's class activate
// their process, and an unreported exec withdraws only its own word; the
// rename of a process past signal->live with an UNANN entry is a counted
// drop (task os4); a followed child's entry carries a link to its creator,
// a promoted creator's children are targets, also once another thread
// activated its word, and a full follow_map walks the links to a running
// target (decision #52, task oq4 and its review); after the drain switch a
// followed creator passes on no class, and the fork hook's window for the
// switch's root test (decision #53, task nq4); the exit drops its entries
// again after it cleared the hint bit (task qu4); the thread exit forgets
// the descriptor filter's verdict (iormesh_fd_filter_forget, fdfilter.c,
// task gv4); exec and the process's exit send its sampled sums
// (iormesh_sample_flush_pid, sample.c, decision #86).

//+build ignore

/**
 * exec.c holds the hand-written tracepoint handlers that are not syscall
 * tracepoints: sched_process_exec, sched_process_exit, task_newtask and
 * task_rename.
 *
 * Why sched_process_exec exists (ior's reasoning, kept with the handler): the
 * comm ior showed for a syscall used to come from an asynchronous
 * /proc/<tid>/comm read (ior internal/eventloop_comm.go). A task that
 * forks and then execve()s keeps its tid across the exec, so a lookup that
 * landed in the post-fork/pre-exec window cached the *old* program name for
 * that tid and nothing ever invalidated it. The earliest post-exec syscalls -
 * notably the dynamic loader's access("/etc/ld.so.preload") - were therefore
 * labelled with the pre-exec comm, which made the comm column contradict the
 * kernel-side -comm filter that had (correctly) matched the post-exec name.
 *
 * sched_process_exec fires from bprm_execve() after begin_new_exec() has
 * already installed the new program's name in task->comm, and strictly before
 * the new program issues its first syscall. Emitting the exact kernel comm
 * here, into the same ring buffer as the syscall events, gives userspace an
 * ordered "this tid is now called X" record: the BPF ring buffer hands records
 * to the consumer in reservation order and the event loop processes them in a
 * single goroutine, so the update is always applied before any post-exec
 * syscall event of that task is turned into a row.
 *
 * Cost: one small (56-byte) record per successful execve, versus the
 * alternative of stamping bpf_get_current_comm() onto every single syscall
 * event, which would add 16 bytes to every ring-buffer record on a path where
 * ring-buffer pressure is already a tracked concern (ringbuf_drop_map).
 *
 * A non-leader exec also changes the task's tid (de_thread() hands it the
 * leader's), and the execve it is still inside entered under the old one.
 * The handler therefore moves the in-flight enter state to the new tid
 * (ior_on_exec_tid_change in filter.c) and reports the old tid in the record,
 * so userspace can re-key its parked execve enter the same way. The move runs
 * for out-of-scope tasks too (except ior itself): under -tid the traced
 * thread's exec lands on the filtered leader tid, and its entry must still be
 * reclaimed. For every exec that keeps its tid the move returns after one
 * compare.
 *
 * -tid <non-leader> is the one case where the exec'ing task is in scope before
 * the exec but not after it: filter() accepted the caller's tid, while the
 * record's tid is the leader's, which TID_FILTER rejects. The record is still
 * emitted for it (ior_exec_record_scope below), flagged exit_untraced, because
 * it is userspace's only notice that the process's FD_CLOEXEC descriptors are
 * gone and that the execve it parked under the caller's tid has succeeded.
 * The execve's own exit returns under the filtered leader tid and never
 * arrives, so userspace completes the parked enter from this record instead.
 * If this record is lost to ring-buffer backpressure, nothing completes it:
 * unlike the in-scope case there is no exit for userspace to adopt the enter
 * from, so that execve row (and, at a sampling rate N, its count) is lost,
 * visible only as a ringbuf_drop_map drop.
 *
 * -tid tracing of that thread ends at such an exec. TID_FILTER is a
 * load-time constant, and following the task onto the leader tid would need
 * a map lookup in filter() on every event of every task the tid filter
 * rejects; the renumbered thread is therefore not traced any further (see
 * the -tid notes in AGENTS.md).
 *
 * An exec into a 32-bit program loses its exit the same way, for another
 * reason (ior_exec_into_compat below): the record is flagged exit_untraced
 * there too, and the in-flight enter state is settled here
 * (ior_on_exec_exit_unseen in filter.c).
 */

// IOR_TS_COMPAT is x86's thread_info.status bit of a task inside a 32-bit
// syscall (arch/x86/include/asm/thread_info.h, what in_ia32_syscall tests).
#define IOR_TS_COMPAT 0x0002

// ior_exec_into_compat reports whether the current task, which just exec'd,
// will leave its execve as a 32-bit (compat) syscall.
//
// execve enters as whatever the calling program is, so a 64-bit caller's
// sys_enter_execve fires. Loading an i386 ELF then switches the task over
// (set_personality_ia32: orig_ax becomes the 32-bit execve number and
// thread_info.status gets TS_COMPAT) before sched_process_exec fires, which
// exec_binprm does after load_binary. From there the task is "in a 32-bit
// syscall", and x86's classic syscall tracepoints ignore those
// (ARCH_TRACE_IGNORE_COMPAT_SYSCALLS): sys_exit_execve never fires. The
// execve row was lost - its enter stayed parked in userspace until the LRU
// trimmed it - and its syscall_enter_state_map entry lingered until the tid
// was handed out again, with a sampled-out invocation counted nowhere.
//
// The read is a probe read through bpf_get_current_task(), not the BTF-typed
// task rawsyscall.c uses, so it also loads on kernels before 5.11 (el8). A
// kernel without thread_info.status (not x86) has no such switch: the
// field-exists relocation resolves to 0 and the verifier prunes the read.
//
// The mirror case, a 32-bit caller exec'ing a 64-bit program, leaves an exit
// without an enter; that is the stateless exit of filter.c and needs nothing
// here.
//
// Verification status: this compiles to valid CO-RE relocations and follows
// the read pattern of ior_exit_group_dead, but it has not been run against an
// i386 exec (the integration tests need root and a 32-bit binary).
static __always_inline int ior_exec_into_compat(void) {
    struct task_struct *task;

    if (!bpf_core_field_exists(struct thread_info, status))
        return 0;
    task = (struct task_struct *)bpf_get_current_task();
    return (BPF_CORE_READ(task, thread_info.status) & IOR_TS_COMPAT) != 0;
}

// Emission scope of a sched_process_exec record.
enum ior_exec_scope {
    IOR_EXEC_OUT_OF_SCOPE = 0,
    // filter() accepts the post-exec task: the execve's exit is traced too.
    IOR_EXEC_IN_SCOPE,
    // Only the pre-exec caller was traced (-tid <non-leader>): emit, but flag
    // the record exit_untraced.
    IOR_EXEC_CALLER_TRACED,
};

// ior_exec_record_scope classifies an exec for emission. in_scope is
// filter()'s verdict on the post-exec task, pid its tgid and old_tid the
// caller's pre-exec tid. ior itself was already excluded by the caller.
//
// The caller-traced case mirrors ior_process_exit_in_scope's bypass for the
// sched_process_exit record, with a narrower key: it is not "some thread of
// the traced process" but the traced thread itself, identified exactly by
// old_tid == TID_FILTER (tid reuse aside, the same ambiguity filter() has).
// The target set still applies, so -pid P -tid T never emits for a T
// outside P.
static __always_inline enum ior_exec_scope
ior_exec_record_scope(int in_scope, __u32 pid, __u32 old_tid) {
    if (in_scope)
        return IOR_EXEC_IN_SCOPE;
    if (-1 == TID_FILTER || old_tid != TID_FILTER)
        return IOR_EXEC_OUT_OF_SCOPE;
    if (!iormesh_pid_targeted(pid))
        return IOR_EXEC_OUT_OF_SCOPE;
    return IOR_EXEC_CALLER_TRACED;
}

// Why exec_argv_event exists (iormesh, M2): a pattern session (decision #23)
// binds to processes by their command line, matched on exec, and
// userspace can only match what it is told. The process_exec_event below
// reports traced processes only and carries the 15-character comm, which
// cannot tell two JVMs apart. So with IORMESH_EXEC_WATCH set, every exec of a
// process that is not traced yet is reported with its executable path and
// argv, and the process is marked PENDING in target_map first: from then on
// filter() counts what it loses until userspace adopts it (the attach gap,
// maps.h) or dismisses it. The tracer itself never gets here (the caller
// returns for IOR_PID_FILTER first).
//
// Cost: one ~1.3 KiB record and one map update per exec on the host, only in
// pattern sessions, plus one such record (no map update) per exec of a
// traced process in every session, which carries the argv the trace records
// (PROCESS_ARGV_EVENT). Execs are rare next to syscalls (S3).

// iormesh_read_argv copies the head of the current task's argument block -
// argv as NUL-separated strings, where the new program's mm keeps it - into
// ev and records how much it copied and how long the block is. At
// sched_process_exec the new mm is installed and the block was just written by
// the kernel, so the pages are present; a failed read still reports the total,
// and userspace falls back to /proc/<pid>/cmdline.
static __always_inline void iormesh_read_argv(struct exec_argv_event *ev) {
    struct task_struct *task = (struct task_struct *)bpf_get_current_task();
    unsigned long start = BPF_CORE_READ(task, mm, arg_start);
    unsigned long end = BPF_CORE_READ(task, mm, arg_end);
    __u64 total = end > start ? end - start : 0;
    // At most MAX_ARGV_LENGTH - 1 bytes, so the mask below bounds the size
    // for the verifier without ever turning a full buffer into 0.
    __u32 len = total < MAX_ARGV_LENGTH - 1 ? (__u32)total : MAX_ARGV_LENGTH - 1;

    ev->argv_total = total > 0xFFFFFFFFULL ? 0xFFFFFFFFU : (__u32)total;
    ev->argv_len = 0;
    len &= MAX_ARGV_LENGTH - 1;
    if (len && bpf_probe_read_user(ev->argv, len, (void *)start) == 0)
        ev->argv_len = len;
}

// iormesh_emit_argv reports the current exec with its exe and argv as one
// exec_argv_event of the given type: EXEC_ARGV_EVENT for the pattern's
// verdict (iormesh_watch_exec), PROCESS_ARGV_EVENT for a traced exec, whose
// argv the trace records redacted (decision #9). It returns -1 when the
// ring buffer is full; that is counted as a drop here, so the trace shows
// the loss either way.
static __always_inline int
iormesh_emit_argv(void *ctx, __u32 fname_off, __u32 pid, __u32 tid, __u32 type, __u64 now) {
    struct exec_argv_event *ev;

    ev = bpf_ringbuf_reserve(&event_map, sizeof(struct exec_argv_event), 0);
    if (!ev) {
        ior_count_ringbuf_drop();
        return -1;
    }
    ev->event_type = type;
    // Not a syscall tracepoint: there is no enter/exit trace id to report.
    ev->trace_id = 0;
    ev->time = now;
    ev->pid = pid;
    ev->tid = tid;
    // The filename is the path execve was asked for (a relative one stays
    // relative). An unreadable one is sent empty: argv may still match.
    if (bpf_probe_read_kernel_str(ev->exe, sizeof(ev->exe),
                                  (void *)((unsigned long)ctx + fname_off)) < 0)
        ev->exe[0] = 0;
    iormesh_read_argv(ev);
    // The exec'ing process is the current one, traced or not.
    ev->leader_start = iormesh_current_start();
    bpf_ringbuf_submit(ev, 0);
    return 0;
}

// IORMESH_PUT_TRIES bounds the lookups of one write of a word: an exec's
// (below), a child's (iormesh_put_target), an adoption's (userop.c).
#define IORMESH_PUT_TRIES 3

// iormesh_put_pending's answers: the word is PENDING(now), or the pid's
// entry is live (UNANN or TRACED) and stays, or the map had no room.
#define IORMESH_PENDING_PUT 0
#define IORMESH_PENDING_LIVE 1
#define IORMESH_PENDING_FULL 2

// iormesh_word_stale says whether word w is an UNANN word that the process
// that started at start cannot pass: its bound is before that start, so it
// was written for an earlier process of the pid. A start at the bound
// passes, as in the activation (activate.c, iormesh_act_word).
static __always_inline int iormesh_word_stale(__u64 w, __u64 start) {
    return IORMESH_WORD_STATE(w) == IORMESH_STATE_UNANN && start > IORMESH_WORD_TIME(w);
}

// iormesh_put_pending gives pid the word PENDING(now) (decision #51): an
// insert if it has no entry, else a compare-and-exchange of a PENDING or
// NONE word. It never replaces UNANN or TRACED: that is a process taken on
// (an explicit target among them) whose activation was lost here, and an
// exec must not overwrite or dismiss it. A replaced PENDING word is an
// earlier exec's of the same process (jspawnhelper's): its gap counts on,
// as those are this process's lost records too.
//
// An UNANN word is stale, and replaced like a NONE one, if the exec'ing
// process started after its bound (iormesh_word_stale): the word is an
// earlier process's of this pid, a stranger's to this one. Left live, it
// would hide this exec from every pattern session until the sweep withdrew
// it (task ut4). Only the exec'ing process's own start is compared, and a
// start that is not known (0) leaves the word live, as before.
//
// This is not the activation's refusal (activate.c, iormesh_refuse), which
// makes the word NONE, counts it (IORMESH_ACT_REFUSED) and reports it
// (REFUSAL_EVENT): here the word is replaced without a count or a record.
// The refusal comes first wherever it can: the exec hook's filter() runs
// the gate before the watch, and the gate refuses a stale UNANN word behind
// a set hint bit. So the watch meets one only if the bit was clear at the
// gate (the watch sets it), a word without its bit. An adoption that raced
// the exit hook left that until task qu4 (iormesh_forget_target); no known
// order of the hooks leaves it now, and the replacement stays as a guard,
// since an exec hidden by such a word is lost without any sign. A record
// here would report the refusal of a word that no claim of userspace can
// still wait for: its process is gone, and its claim settled as never
// activated (decision #51).
static __always_inline int iormesh_put_pending(__u32 pid, __u64 now) {
    struct iormesh_target v = {.word = IORMESH_WORD(IORMESH_STATE_PENDING, now)};
    __u64 start = iormesh_current_start();

    for (int i = 0; i < IORMESH_PUT_TRIES; i++) {
        struct iormesh_target *t = bpf_map_lookup_elem(&target_map, &pid);
        __u64 w;
        long err;

        if (!t) {
            err = bpf_map_update_elem(&target_map, &pid, &v, BPF_NOEXIST);
            if (!err)
                return IORMESH_PENDING_PUT;
            if (err == -IOR_E2BIG)
                return IORMESH_PENDING_FULL;
            continue;
        }
        w = *(volatile __u64 *)&t->word;
        if (iormesh_word_live(w) && !iormesh_word_stale(w, start))
            return IORMESH_PENDING_LIVE;
        if (__sync_val_compare_and_swap(&t->word, w, v.word) == w)
            return IORMESH_PENDING_PUT;
    }
    return IORMESH_PENDING_FULL;
}

// iormesh_unput_pending withdraws the word PENDING(now) the exec watch has
// just written for pid, by a compare-and-exchange to NONE. A delete by key,
// as before review K-NB1 of task kq4, also removed a word userspace wrote
// after iormesh_put_pending, an adoption's UNANN(bound), and the process
// taken on went untraced without a report. Words are unique (the exec's
// time is a bound), so the exchange cannot match another exec's word, nor
// another pid's element the map reused; a word that changed stays. A NONE
// entry goes as any other (decision #51: with the pid's next group-dead
// exit, or a fork hook or an exec watch replaces it); its gap stays with
// it, and a PENDING word that replaces it counts on from there.
static __always_inline void iormesh_unput_pending(__u32 pid, __u64 now) {
    struct iormesh_target *t = bpf_map_lookup_elem(&target_map, &pid);

    if (t)
        __sync_val_compare_and_swap(&t->word, IORMESH_WORD(IORMESH_STATE_PENDING, now),
                                    IORMESH_WORD(IORMESH_STATE_NONE, now));
}

// iormesh_watch_exec marks the exec'ing, untraced process PENDING and reports
// the exec with its exe and argv (see above). The entry goes in before the
// record is submitted, because userspace may judge the record at once and its
// verdict acts on the entry. The exec's time is a bound (activate.c), so no
// two pending words are equal, and a verdict, which acts only on the word
// of the exec it judged, is exact (decision #51). A process whose entry is
// live keeps it and is not reported: it is taken on already. No bound, a
// full map or a failed reserve is counted as a ring-buffer drop: the
// process cannot be adopted with a counted gap, and the trace must show
// that something was lost. The word of an unreported exec is withdrawn
// again (iormesh_unput_pending), so nothing waits for a verdict that cannot
// come.
static __always_inline void
iormesh_watch_exec(void *ctx, __u32 fname_off, __u32 pid, __u32 tid) {
    __u64 now;

    if (!IORMESH_EXEC_WATCH)
        return;
    now = iormesh_take_bound();
    if (!now) {
        ior_count_ringbuf_drop();
        return;
    }
    // The hint first: an entry filter() could not see would lose the gap.
    iormesh_hint_set(pid);
    switch (iormesh_put_pending(pid, now)) {
    case IORMESH_PENDING_LIVE:
        return;
    case IORMESH_PENDING_FULL:
        ior_count_ringbuf_drop();
        break;
    }
    if (iormesh_emit_argv(ctx, fname_off, pid, tid, EXEC_ARGV_EVENT, now))
        iormesh_unput_pending(pid, now);
}

// ior_emit_process_exec submits the process_exec_event of an exec in scope
// (split out of the handler to keep it short; iormesh).
static __always_inline void
ior_emit_process_exec(__u32 pid, __u32 tid, __u32 old_tid, __u32 exit_untraced) {
    struct process_exec_event *ev;

    ev = bpf_ringbuf_reserve(&event_map, sizeof(struct process_exec_event), 0);
    if (!ev) {
        ior_count_ringbuf_drop();
        return;
    }

    ev->event_type = PROCESS_EXEC_EVENT;
    // Not a syscall tracepoint: there is no enter/exit trace id to report.
    ev->trace_id = 0;
    ev->pid = pid;
    ev->tid = tid;
    ev->time = bpf_ktime_get_boot_ns();
    // bpf_get_current_comm writes all sizeof(ev->comm) bytes (NUL-padded), so
    // the field needs no memset first; see "String fields in ring-buffer
    // records" in filter.c.
    bpf_get_current_comm(&ev->comm, sizeof(ev->comm));
    ev->old_tid = old_tid;
    ev->exit_untraced = exit_untraced;
    // After de_thread, so a thread that exec'd is the leader by now, with
    // the old leader's start.
    ev->leader_start = iormesh_current_start();

    bpf_ringbuf_submit(ev, 0);
}

SEC("tracepoint/sched/sched_process_exec")
int handle_sched_process_exec(struct trace_event_raw_sched_process_exec *ctx) {
    // Zero-initialised: filter() leaves tid unwritten on its early ior-self
    // return.
    __u32 pid = 0, tid = 0;
    int in_scope = !filter(&pid, &tid);
    enum ior_exec_scope scope;
    int exit_unseen;

    // pid 0: a task outside the tracer's PID namespace (pidns.c, M7) - no
    // state of ours, and no exec a pattern session could adopt.
    if (pid == IOR_PID_FILTER || !pid)
        return 0;
    // Keep the CO-RE load as a scalar across the map helpers below. Older
    // LLVM versions otherwise reuse a relocated ctx + offset pointer for
    // later loads, which tracepoint verifiers reject as a modified ctx.
    __u32 old_tid = (__u32)ctx->old_pid;
    barrier_var(old_tid);
    // old_pid is a host tid; the per-tid state is keyed by the tracer's
    // namespace numbers (pidns.c, M7).
    old_tid = iormesh_exec_old_tid(old_tid, tid);
    // The low 16 bits of a __data_loc word are the string's offset from
    // the start of the record (the high 16 its length).
    __u32 fname_off = ctx->__data_loc_filename & 0xFFFF;
    barrier_var(fname_off);
    // The exec'ing thread's folded reads and writes precede the exec, which
    // closes its close-on-exec fds; its entry goes with the old program
    // (and maybe the old tid, de_thread). An untraced thread has none.
    iormesh_rw_forget(old_tid);
    // And the process's sampled sums (sample.c), for the same reason.
    iormesh_sample_flush_pid(pid, 0);
    ior_on_exec_tid_change(old_tid, tid, in_scope);
    if (!in_scope)
        iormesh_watch_exec(ctx, fname_off, pid, tid);
    scope = ior_exec_record_scope(in_scope, pid, old_tid);
    if (scope == IOR_EXEC_OUT_OF_SCOPE)
        return 0;
    // An in-scope exec into a 32-bit program: its sys_exit never fires
    // (ior_exec_into_compat), so the enter state is settled now and the
    // record below tells userspace to complete the execve from it. After
    // the tid move above, the state is under the post-exec tid.
    exit_unseen = scope == IOR_EXEC_IN_SCOPE && ior_exec_into_compat();
    if (exit_unseen)
        ior_on_exec_exit_unseen(tid);

    ior_emit_process_exec(pid, tid, old_tid,
                          (scope == IOR_EXEC_CALLER_TRACED || exit_unseen) ? 1 : 0);
    // After the exec record, so userspace has applied the exec to the
    // process before it records the new program's argv (iormesh, M2).
    iormesh_emit_argv(ctx, fname_off, pid, tid, PROCESS_ARGV_EVENT, bpf_ktime_get_boot_ns());
    return 0;
}

// Why sched_process_exit exists: the userspace fdTracker keys its fd table by
// (tgid, fd), because a descriptor number is only meaningful inside the
// process that owns it. Close and close_range evict a process's own entries,
// but nothing in the syscall stream reports that a *process* went away, so
// every descriptor a dead process left behind would sit in the table until LRU
// eviction got around to it - pure garbage for any fd number that process ever
// held, and memory that only grows with process churn.
//
// sched:sched_process_exit fires per exiting *task* (thread) and carries the
// task in context, so this handler emits a small control record with the tgid,
// the tid and a group_dead flag (iormesh's correlator consumes it in exitTask,
// internal/correlate/lifecycle.go; ior's event loop in
// ior internal/eventloop_processexit.go). Per-task firing is exactly right
// for the tid-keyed userspace state (comm cache, parked enters, pending
// handles), but the fd table belongs to the
// whole thread group: a thread dying while its siblings live must not evict
// the process's descriptors. Doing so used to push every later syscall on
// them through the /proc/<pid>/fd fallback, which renames the same descriptor
// (pipe:0:3:4 becomes pipe:[73538387]), returns nothing for an fd closed in
// the meantime, and can even attribute a reused fd number to the wrong file
// when userspace lags. group_dead tells userspace when the last thread of the
// group is gone, so it evicts the fd table only then. The flag is also the
// process-lifetime signal later consumers (e.g. the stats engine's PID-reuse
// handling) can forward.
//
// Cost: one 40-byte record per task exit, comparable to the per-exec record
// above, on the same ring buffer.

// trace_event_raw_sched_process_exit___ior is a CO-RE "flavor" of the kernel's
// struct trace_event_raw_sched_process_exit, reduced to the one field this
// program reads. libbpf matches it to the kernel type by name (everything from
// "___" on is dropped); preserve_access_index turns the field access into a
// relocation instead of a fixed offset, so group_dead's real offset comes from
// the running kernel's BTF and the leading members need not be repeated here.
struct trace_event_raw_sched_process_exit___ior {
    bool group_dead;
} __attribute__((preserve_access_index));

// ior_exit_group_dead reports whether the exiting task was the last live
// member of its thread group, i.e. whether the process as a whole is dead.
//
// Newer kernels expose exactly this as the tracepoint's own group_dead field,
// which do_exit() computed with atomic_dec_and_test(&tsk->signal->live). The
// field access below is a CO-RE relocation against the running kernel's
// trace_event_raw_sched_process_exit: on a kernel without the field,
// bpf_core_field_exists() resolves to the constant 0, the verifier prunes the
// branch as dead code, and libbpf's poisoned relocation for ctx->group_dead is
// never executed.
//
// The relocation goes through the local flavor type declared above rather
// than through vmlinux.h's struct trace_event_raw_sched_process_exit. That
// vmlinux.h is dumped from the BUILD host's kernel (Magefile.go), and kernels
// predating the group_dead change (RHEL/Rocky 8 and 9) define
// sched_process_exit from the shared sched_process_template, so their
// vmlinux.h has no such struct at all and naming it here made the object fail
// to compile there. libbpf matches the flavor to the target kernel's type by
// name (the ___ior suffix is ignored) at load time, so the runtime behaviour
// is unchanged. On a kernel whose BTF lacks the type entirely, libbpf resolves
// the field-exists relocation to 0 rather than failing the load.
//
// Older kernels fall back to reading task->signal->live directly. do_exit()
// decrements live before it fires the tracepoint and nothing can increment it
// again once the group is exiting, so live == 0 here means every thread has
// passed that point: the process is dead. The last thread to decrement always
// reads its own decrement, so at least one exit record of a group carries
// group_dead = 1. Two threads exiting concurrently can both observe 0 and
// both report it (the earlier thread fires its tracepoint after the later
// one's decrement). Both userspaces take the duplicate: in iormesh the second
// record finds the process already marked dead and changes nothing (markDead,
// internal/correlate/reap.go); ior's group-dead counter drops it
// (isDuplicateGroupDead). A failed read (NULL signal) reports 0 rather than
// guessing: the process then stays live until its pid's next owner or the
// session's end, the same outcome as a record lost to ring-buffer
// backpressure.
//
// Verification status: TestProcessExitGroupDead (internal/exit_root_test.go,
// `mage bpfRootTest`) runs both paths: the field on the 7.2 development
// host, and the signal->live fallback on Rocky 9.9's 5.14.0-741.22.1.el9_9,
// whose sched_process_exit has no group_dead (task nf4). A thread exiting
// alone reports 0 and leaves the process traced; the process's exit_group
// reports 1 on its last thread (one record in each of ten runs there).
// Each exit handler must read it once: two reads in one handler can
// differ, which on el9 cost processes their group-dead record (task vq4,
// iormesh_forget_target).
static __always_inline __u32
ior_exit_group_dead(void *raw_ctx) {
    struct trace_event_raw_sched_process_exit___ior *ctx = raw_ctx;
    struct task_struct *task;
    struct signal_struct *signal;

    if (bpf_core_field_exists(ctx->group_dead))
        return ctx->group_dead ? 1 : 0;

    task = (struct task_struct *)bpf_get_current_task();
    signal = BPF_CORE_READ(task, signal);
    if (!signal)
        return 0;
    return BPF_CORE_READ(signal, live.counter) == 0 ? 1 : 0;
}

// ior_process_exit_in_scope decides whether an exit record is emitted and
// fills *group_dead for the records that are. It is filter() with one
// exception: a group-dead exit of the traced process bypasses the TID_FILTER
// dimension, while ior itself stays excluded.
//
// Why the exception: under -tid, filter() only admits the traced thread, but
// the thread that ends the group - the only record userspace evicts the
// process's fd entries on - is usually another one. Without the bypass a
// -tid run would never evict its process's descriptors at all, a regression
// against the old evict-on-every-exit behaviour that did fire for the traced
// thread.
//
// The bypass is scoped to TID_FILTER_TGID, the traced thread's process, which
// ior's userspace resolves at setup (the target when -pid is also given, else
// /proc/<tid>/status; tidFilterTgid in ior internal/bpfsetup.go). iormesh has
// no -tid and never writes TID_FILTER or TID_FILTER_TGID
// (internal/bpf/loader.go), so both stay -1 and the bypass never
// applies. An unscoped bypass would emit a record for every process
// death on the system under
// -tid without -pid. When the tgid is unresolved (-1) no pid matches, so
// there is no bypass at all. group_dead is only read once the pid matched,
// so exits of unrelated processes cost no extra reads.
static __always_inline int
ior_process_exit_in_scope(void *ctx,
                          __u32 *pid, __u32 *tid, __u32 *group_dead) {
    if (!filter(pid, tid)) {
        *group_dead = ior_exit_group_dead(ctx);
        return 1;
    }
    // No tid filter means the rejection was a pid one (or ior itself): no
    // bypass. Otherwise only the traced thread's own process qualifies; that
    // also excludes ior, whose tgid is never the traced one.
    if (-1 == TID_FILTER || *pid != TID_FILTER_TGID)
        return 0;
    *group_dead = ior_exit_group_dead(ctx);
    return *group_dead;
}

// IOR_EXIT_TID_INHERITED is the exit_flags bit of a process_exit_event whose
// task is a thread-group leader killed by another thread's execve (see
// ior_exit_tid_inherited); every other record carries 0 there, exactly like
// the always-zero reserved word it replaced, so an older object or a consumer
// that ignores the field reads "the tid is gone".
#define IOR_EXIT_TID_INHERITED 0x1U

// signal_struct___ior_exec and signal_struct___ior_exit are CO-RE flavors of
// struct signal_struct naming the one member ior_exit_tid_inherited reads,
// under its two kernel spellings: group_exec_task (Linux 5.17+) and
// group_exit_task (5.16 and older, RHEL/Rocky 8 and 9 included). Both are set
// to the thread running de_thread() for an execve while it kills its
// siblings. Through 5.16 the older name had a second user, though: the core
// dump code (zap_threads() in fs/coredump.c) set it to the dumping thread
// until coredump_finish() cleared it; 5.17 moved the dump off the field and
// renamed it for its one remaining user, exec (checked against the upstream
// v4.18, v5.15, v5.16 and v5.17 sources; the RHEL kernels themselves were not
// checked). On such a kernel a leader that exits on its own and reaches the
// sched_process_exit tracepoint while a sibling dumps core is flagged too,
// see ior_exit_tid_inherited. Flavors, not vmlinux.h's struct, because
// vmlinux.h is dumped from the build host's kernel and carries only one of
// the two names.
struct signal_struct___ior_exec {
    struct task_struct *group_exec_task;
} __attribute__((preserve_access_index));

struct signal_struct___ior_exit {
    struct task_struct *group_exit_task;
} __attribute__((preserve_access_index));

// ior_exit_tid_inherited returns IOR_EXIT_TID_INHERITED when the exiting
// current task is its thread-group leader (pid == tid) and another thread of
// the group is exec'ing (signal->group_exec_task set and not the current
// task), else 0.
//
// Why: when a non-leader thread calls execve, de_thread() kills every other
// thread, the leader included. The leader runs do_exit() and fires
// sched_process_exit (tid == tgid, group_dead 0, since the exec'ing thread is
// still live), but then the exec'ing thread takes over the leader's tid and
// start time (exchange_tids) and continues as the new program. Under
// `-tid <leader>` the BPF tid filter keeps tracing that program, a
// PIDFD_THREAD pidfd and /proc/<tid> follow it too (observed on 7.2 with
// bpftrace: the old leader's record shows group_exec_task = the exec'ing
// thread, and the pidfd stays unreadable across the exec), so userspace must
// not treat this record as the traced tid's end (endTraceOnTargetThreadExit).
//
// A non-leader killed by the same de_thread() is really gone (its tid is not
// inherited), so it gets no flag. The leader exiting on its own just as
// another thread starts an exec is still flagged, and rightly: de_thread()
// waits for the leader to become a zombie and takes its tid all the same. If
// the exec'ing thread is killed instead (a fatal signal during de_thread()),
// the whole group dies; userspace then ends on the group-dead record.
//
// Known false positive on 5.16 and older (the group_exit_task flavor): that
// field also names a thread dumping core (see signal_struct___ior_exit). The
// threads the dump kills park in exit_mm() until coredump_finish() has
// cleared the field and so fire the tracepoint unflagged, but a -tid <leader>
// whose own pthread_exit() is already past exit_mm() when a sibling starts the
// dump fires it with the dumper set, and the record is flagged. The run is
// then only delayed, not stuck: the dump kills the whole group, so it ends on
// the dumping thread's group-dead record, or on the liveness watcher about a
// second later (two polls). Follow-up task gz2 tracks it.
//
// Verification status: in ior, the group_exec_task path is exercised by
// ior's TestHeadlessTidLeaderRunSurvivesANonLeaderExec integration test on
// the 7.2 development host; iormesh has no -tid run, so nothing here runs
// it. The group_exit_task path compiles to a valid CO-RE relocation but has
// not been run on an old kernel.
static __always_inline __u32
ior_exit_tid_inherited(__u32 pid, __u32 tid) {
    struct task_struct *task;
    struct task_struct *exec_task = NULL;
    struct signal_struct___ior_exec *sig_exec;
    struct signal_struct___ior_exit *sig_exit;

    if (pid != tid)
        return 0;
    task = (struct task_struct *)bpf_get_current_task();
    sig_exec = (struct signal_struct___ior_exec *)BPF_CORE_READ(task, signal);
    if (!sig_exec)
        return 0;
    if (bpf_core_field_exists(sig_exec->group_exec_task)) {
        exec_task = BPF_CORE_READ(sig_exec, group_exec_task);
    } else {
        sig_exit = (struct signal_struct___ior_exit *)sig_exec;
        if (bpf_core_field_exists(sig_exit->group_exit_task))
            exec_task = BPF_CORE_READ(sig_exit, group_exit_task);
    }
    if (!exec_task || exec_task == task)
        return 0;
    return IOR_EXIT_TID_INHERITED;
}

// ior_emit_process_exit submits the process_exit_event of an in-scope exit.
// The class is the gate's (iormesh_gate), read before the reserve: the exit
// hook runs in the exiting process, and if userspace took it on again after
// filter() (its word UNANN, decision #51), the gate activates it once more,
// so that activation record comes first. iormesh_entry_class, which counts
// only TRACED words, gave such an exit the class unknown (review K-NB3 of
// task kq4). It is read before iormesh_forget_target removes the entry;
// unknown if another thread already has.
static __always_inline void
ior_emit_process_exit(__u32 pid, __u32 tid, __u32 group_dead) {
    __u32 cls = iormesh_gate(pid);
    struct process_exit_event *ev;

    ev = bpf_ringbuf_reserve(&event_map, sizeof(struct process_exit_event), 0);
    if (!ev) {
        ior_count_ringbuf_drop();
        return;
    }

    ev->event_type = PROCESS_EXIT_EVENT;
    // Not a syscall tracepoint: there is no enter/exit trace id to report.
    ev->trace_id = 0;
    ev->pid = pid;
    ev->tid = tid;
    ev->time = bpf_ktime_get_boot_ns();
    ev->group_dead = group_dead;
    // Always written, so no stale ring-buffer bytes reach userspace through
    // the former tail pad. The class is the gate's, read above.
    ev->exit_flags = ior_exit_tid_inherited(pid, tid) | cls << IORMESH_CLASS_SHIFT;
    // The leader may have exited, but it cannot be released before this
    // thread, which has not been yet.
    ev->leader_start = iormesh_current_start();

    bpf_ringbuf_submit(ev, 0);
}

// iormesh_drop_entries removes tgid's entries from both maps. Two threads
// may both do it (ior_exit_group_dead): the second finds nothing.
static __always_inline void iormesh_drop_entries(__u32 tgid) {
    if (IORMESH_FOLLOWED)
        bpf_map_delete_elem(&follow_map, &tgid);
    bpf_map_delete_elem(&target_map, &tgid);
}

// iormesh_forget_target removes an exited process from target_map once its
// whole thread group is dead (iormesh, M2). Without it a traced or pending
// tgid would outlive its process, and whatever process the kernel later gave
// that PID would be traced (or counted as a gap) without ever matching
// anything. Only a group-dead exit qualifies: a thread exiting leaves its
// siblings traced. The target hint (targethint.c) comes first, so the exits
// of the host's untraced processes cost one array access and no group_dead
// read. The process's hint bit goes after its entries, in both maps. On
// kernels without the tracepoint's group_dead field (ior_exit_group_dead's
// signal->live fallback, ~5.8-6.15, RHEL 8/9) two threads exiting at once
// can both see the group dead and both clear: the clear is an atomic and
// (targethint.c, decision #51), so the second changes nothing, where the
// plain subtraction before it borrowed from another process's bit. A
// dismissed exec's entry, a NONE word since task wt4, goes with the others:
// this is the only place in a session that frees its element (maps.h,
// target_map). A bit
// without an entry (a pid userspace removed, an adoption that wrote
// nothing) goes too: nothing of this pid can be inserted before the process
// is released but its own late words, which never activate (decision #51).
//
// The entries are dropped once more after the clear (task qu4). Userspace
// can write an entry for this process while the hook runs: its pidfd says
// the process lives until exit_notify, which comes later. One inserted
// between the drop and the clear, behind the bit that was still set, was
// left without its bit: no exit looks behind a clear bit (the first line
// below), so the element stayed out of its map's room, follow_map's budget
// (maps.h), until some later process of the pid set the bit again, which
// may never happen. Now the second drop takes what came before the clear,
// and userspace sets the bit again after its insert (userop.c,
// iormesh_adopt), which covers an insert after the second drop: an element
// without its bit would need an insert after this hook's last drop, so
// after its clear, and a clear after the writer's last set, which comes
// after its insert. So an entry that outlives this hook has its bit, and
// the group-dead exit of the pid's next process removes it. The second
// drop takes nothing of another process: the pid is not given out again
// before this one is released. It costs two failed deletes per group-dead
// exit of a process whose bit is set, none for any other.
//
// read says whether group_dead already holds this thread's verdict: the
// handler's record took it, and it must be the same one here (task vq4).
// On the signal->live fallback a second read can differ from the first,
// since a sibling may decrement live in between: a thread that recorded
// group_dead 0 would then drop the entries, the last thread, out of scope
// without them, would emit nothing, and the process would have no
// group-dead exit record at all. el9 showed exactly that (every thread's
// record 0, no loss). Only an exit not in scope reads it here.
static __always_inline void iormesh_forget_target(void *ctx, __u32 tgid,
                                                  int read, __u32 group_dead) {
    if (!tgid || !iormesh_target_hint(tgid))
        return;
    if (!read)
        group_dead = ior_exit_group_dead(ctx);
    if (!group_dead)
        return;
    iormesh_drop_entries(tgid);
    iormesh_hint_clear(tgid);
    iormesh_drop_entries(tgid);
}

SEC("tracepoint/sched/sched_process_exit")
// ctx is void *: the tracepoint's context struct has a different name (and
// layout) per kernel generation and the handler only needs its address.
int handle_sched_process_exit(void *ctx) {
    // Zero-initialised: filter() leaves tid unwritten on its early ior-self
    // return, and the verifier cannot prove the bypass never reaches the
    // ev->tid store on that path.
    __u32 pid = 0, tid = 0, group_dead = 0;
    // The thread's numbers in the tracer's PID namespace, which key every
    // per-tid map (pidns.c, M7); 0 for a task outside it, which has no state.
    __u64 ids = iormesh_current_pid_tgid();
    // First: its filter() activates an entry taken on (decision #51), so
    // the activation record comes before the folded calls and the exit
    // record, and before iormesh_forget_target removes the entry.
    int in_scope = ior_process_exit_in_scope(ctx, &pid, &tid, &group_dead);

    // The thread's folded reads and writes, ahead of its exit record; the
    // entry dies with the thread. One lookup for an untraced thread.
    iormesh_rw_forget((__u32)ids);
    // The process's sampled sums (sample.c), with its last thread.
    if (in_scope && group_dead)
        iormesh_sample_flush_pid(pid, 1);
    // The thread's Java mark (javamark.c): a recycled tid must not inherit
    // the natives this thread was inside.
    iormesh_java_mark_forget((__u32)ids);
    // The verdict of a filtered call the thread died in (fdfilter.c): a
    // recycled tid must not inherit it. Pruned unless the run filters or
    // samples.
    iormesh_fd_filter_forget((__u32)ids);
    if (in_scope)
        ior_emit_process_exit(pid, tid, group_dead);
    // After the scope check, which needs the entry to judge the exit, and
    // with its group_dead, read once (iormesh_forget_target).
    iormesh_forget_target(ctx, (__u32)(ids >> 32), in_scope, group_dead);
    return 0;
}

// Why task_newtask exists: a task that has never issued a traced syscall has no
// name in userspace's tid->comm cache, and the only way to learn it there was
// an asynchronous /proc/<tid>/comm read. That read loses the race against every
// short-lived task: a thread that has already exited by the time a lookup
// worker gets to it has no /proc entry any more, so every row it produced
// carried an empty comm, and the first rows of a thread that lives a few
// milliseconds were empty too, until the lookup landed. Under -comm it was
// worse than cosmetic: an empty comm matches no ordinary -comm pattern at the
// exit-side comm check, so such rows were dropped, silently (and before task
// dr2 the enter of a non-open/exec syscall was dropped outright).
//
// task:task_newtask fires from copy_process() once the child has its pid and
// its inherited comm, and before the child is first woken (wake_up_new_task),
// so it precedes every syscall the child can make. Emitting the child's comm
// into the same ring buffer as the syscall events gives userspace an ordered
// "this new tid is called X" record, exactly like sched_process_exec does for
// a rename: the ring buffer delivers records in reservation order and the event
// loop has a single consumer goroutine, so the cache is seeded before the
// child's first syscall becomes a row (handleTaskNewtaskEvent).
//
// The name is the creator's, inherited by the child at fork time, so it can
// be out of date by the child's first syscall: a fork()ed process that then
// execve()s is renamed by the sched_process_exec record, and a thread that
// renames itself (prctl(PR_SET_NAME)/pthread_setname_np: tokio, Java, Chrome
// and Bun worker pools do so as their first act) is reported by the task_rename
// record below. A rename record lost to backpressure, or one handle_task_rename
// discards because it cannot read the new name, is counted as a ring-buffer
// drop, so the loss is visible in the trace. (ior's provisional-seed /proc
// re-read is not part of iormesh: its correlator names a process from one /proc
// read when it takes the process on and from the exec and rename records after.)
//
// The record also carries the raw clone_flags and the creator's tgid, the inputs
// userspace needs to tell a thread from a process and to model the fd table the
// child inherits: a fork()ed child starts with a copy of the creator's
// descriptor table (handleTaskNewtaskEvent copies the tracked entries), while
// CLONE_FILES shares it (one table, two tgids: the child's table operations
// show up under the child's tgid but change the creator's table too).
//
// One record is emitted for a child that is OUT of scope: the CLONE_FILES
// process child of an in-scope creator (IOR_NEWTASK_CHILD_OUT_OF_SCOPE in
// scope_flags). Under -pid/-tid such a child's syscalls are filtered out, yet
// whatever it closes or opens changes the descriptor table its in-scope creator
// keeps using, so the creator's tracked names would go stale without anyone
// noticing; the record lets userspace stop trusting that table. It is the only
// record an out-of-scope task produces.
//
// Cost: one 64-byte record per created task, the same order as the per-exec and
// per-exit records, on the same ring buffer.

// IOR_CLONE_THREAD is CLONE_THREAD from include/uapi/linux/sched.h: the new
// task joins the creator's thread group instead of founding its own.
#define IOR_CLONE_THREAD 0x00010000ULL

// IOR_CLONE_FILES is CLONE_FILES: the new task shares the creator's descriptor
// table instead of receiving a copy of it.
#define IOR_CLONE_FILES 0x00000400ULL

// IOR_NEWTASK_CHILD_OUT_OF_SCOPE is the scope_flags bit of a record whose child
// is not in scope (see above); every other record carries 0 there, exactly like
// the always-zero reserved word it replaced, so an older object or a consumer
// that ignores the field reads "child in scope".
#define IOR_NEWTASK_CHILD_OUT_OF_SCOPE 0x1U

// ior_task_in_scope is filter() applied to an explicitly named task rather than
// to the current one: the task_rename handler judges the renamed task, which
// can be a sibling of the current thread (in ior, the task_newtask handler
// used it for the child too; iormesh_newtask_scope does that now). ior itself
// stays excluded - by the task's tgid, so its own threads produce no records,
// while a subprocess it spawns (a new tgid) is judged like any other process.
// Like filter(), it activates a process taken on and not announced yet
// (iormesh_gate_event_task, decision #51), so the activation record comes
// before the rename's: a test of TRACED words only lost the rename of a
// process userspace had just taken on again, without a count (review K-NB3
// of task kq4). One whose last thread has passed signal->live cannot be
// activated, and its rename is counted as a drop (task os4).
static __always_inline int
ior_task_in_scope(__u32 child_pid, __u32 child_tid, struct task_struct *task) {
    if (child_pid == IOR_PID_FILTER)
        return 0;
    if (!iormesh_gate_event_task(child_pid, task))
        return 0;
    if (-1 != TID_FILTER && child_tid != TID_FILTER)
        return 0;
    return 1;
}

// EEXIST as a BPF hash map's BPF_NOEXIST insert returns it.
#define IOR_EEXIST 17

// iormesh_put_target gives pid's target_map entry the word nw: in place by
// a compare-and-exchange from the word just read (decision #51: a blind
// write through a looked-up pointer can land in another pid's reused
// element, and a lost exchange looks the key up again), or by an insert.
// It returns the insert's error; a full map is -E2BIG.
static __always_inline long iormesh_put_target(__u32 pid, __u64 nw) {
    struct iormesh_target v = {.word = nw};

    for (int i = 0; i < IORMESH_PUT_TRIES; i++) {
        struct iormesh_target *t = bpf_map_lookup_elem(&target_map, &pid);
        __u64 w;
        long err;

        if (t) {
            w = *(volatile __u64 *)&t->word;
            if (__sync_val_compare_and_swap(&t->word, w, nw) == w)
                return 0;
            continue;
        }
        err = bpf_map_update_elem(&target_map, &pid, &v, BPF_NOEXIST);
        if (err != -IOR_EEXIST)
            return err;
    }
    return -IOR_EEXIST;
}

// iormesh_put_followed is iormesh_put_target for follow_map, with v's word.
// Only an insert writes v whole, its link included, before the element can
// be seen; an element there already gets the word alone, by exchange, and
// keeps a link that is another word's (decision #52, maps.h).
static __always_inline long iormesh_put_followed(__u32 pid, const struct iormesh_followed *v) {
    for (int i = 0; i < IORMESH_PUT_TRIES; i++) {
        struct iormesh_followed *f = bpf_map_lookup_elem(&follow_map, &pid);
        __u64 w;
        long err;

        if (f) {
            w = *(volatile __u64 *)&f->word;
            if (__sync_val_compare_and_swap(&f->word, w, v->word) == w)
                return 0;
            continue;
        }
        err = bpf_map_update_elem(&follow_map, &pid, v, BPF_NOEXIST);
        if (err != -IOR_EEXIST)
            return err;
    }
    return -IOR_EEXIST;
}

// iormesh_rearm_word makes *wp, if TRACED(s), UNANN(s); 1 if it is done or
// there is nothing to do, 0 if the exchange lost.
static __always_inline int iormesh_rearm_word(__u64 *wp) {
    __u64 w = *(volatile __u64 *)wp;

    if (IORMESH_WORD_STATE(w) != IORMESH_STATE_TRACED)
        return 1;
    return __sync_val_compare_and_swap(wp, w, IORMESH_WORD(IORMESH_STATE_UNANN, IORMESH_WORD_TIME(w))) == w;
}

// iormesh_rearm makes the TRACED(s) words of child, which has not run yet,
// UNANN(s) (decision #51). Such a word is an earlier process's, left by a
// skipped exit, or child's own if an iterator activated it before this
// hook; only that process passes s, so a stale entry traces nothing of
// child. It runs before any return of the hook, also for a creator outside
// the tracer's PID namespace (flaw D). A TRACED(0) word, which has no
// exact start, refuses child, unless the kernel has no start fields at all.
static __always_inline void iormesh_rearm(__u32 child) {
    struct iormesh_target *t;
    struct iormesh_followed *f;

    if (!iormesh_target_hint(child))
        return;
    for (int i = 0; i < IORMESH_PUT_TRIES; i++) {
        t = bpf_map_lookup_elem(&target_map, &child);
        if (!t || iormesh_rearm_word(&t->word))
            break;
    }
    if (!IORMESH_FOLLOWED)
        return;
    for (int i = 0; i < IORMESH_PUT_TRIES; i++) {
        f = bpf_map_lookup_elem(&follow_map, &child);
        if (!f || iormesh_rearm_word(&f->word))
            break;
    }
}

// iormesh_make_target makes child, which has not run yet, a target: its
// word becomes UNANN(bound), which only child passes, as it started before
// the hook took bound (decision #51). Any earlier word of the pid is
// replaced. A full target_map loses it, counted as a drop, and a followed
// entry goes also then: it would give child's own children the wrong
// class.
static __always_inline void iormesh_make_target(__u32 child, __u64 bound) {
    // The hint first, so the child's first syscall finds both.
    iormesh_hint_set(child);
    if (iormesh_put_target(child, IORMESH_WORD(IORMESH_STATE_UNANN, bound)))
        ior_count_ringbuf_drop();
    if (IORMESH_FOLLOWED)
        bpf_map_delete_elem(&follow_map, &child);
}

// IORMESH_WALK_STEPS bounds the walk of the links (decision #52).
#define IORMESH_WALK_STEPS 8

// iormesh_word_of says whether word w is that of the process that started
// at start: TRACED(start), or UNANN(b) with start at or before b, which it
// passes (#51's identity, as the activation checks it).
static __always_inline int iormesh_word_of(__u64 w, __u64 start) {
    if (IORMESH_WORD_STATE(w) == IORMESH_STATE_TRACED)
        return IORMESH_WORD_TIME(w) == start;
    return IORMESH_WORD_STATE(w) == IORMESH_STATE_UNANN && start <= IORMESH_WORD_TIME(w);
}

// iormesh_target_word_of says whether pid's target_map word is that of the
// process that started at start (iormesh_word_of): a target, or one being
// moved to target_map (decision #52). current says that process is the
// current one, which runs. A TRACED word names its process exactly. An
// UNANN(b) word passes any process of the pid that started at or before b,
// so for an ancestor, which may have exited, a later process of its pid
// with its own UNANN word would pass too (review of task oq4). The
// ancestor must then still run: its followed element still holds
// TRACED(start), as it did when it forked (its gate activated it). A later
// process of the pid has no such element: the exit removed the ancestor's,
// and a stale TRACED word is re-armed by the fork hook of the pid's next
// process. The ancestor can activate its UNANN target word itself between
// the two reads: its word becomes TRACED(start), and that activation
// deletes its followed element (decision #52). So when the followed
// element does not answer, the target word is read again, and TRACED(start)
// names the ancestor exactly (task ps4: the walk refused the child there).
// Both checks rely on the loads in program order, which arm64 does not
// keep without a barrier (iormesh_walk): there the second read can still
// find UNANN, a miss (the child refused, counted), and an exited
// ancestor's followed word, loaded before its exit and ahead of the
// target word, with a later process's UNANN word could pass that process
// (open, as #51's arm64 entry). A promoted ancestor whose followed word is
// not TRACED (one re-armed by a take-on, not activated since) is missed:
// its descendant's child is refused, counted (follow_limit). Only the walk
// asks.
static __always_inline int iormesh_target_word_of(__u32 pid, __u64 start, int current) {
    struct iormesh_target *t = bpf_map_lookup_elem(&target_map, &pid);
    struct iormesh_followed *f;
    __u64 w;

    if (!t || !start)
        return 0;
    w = *(volatile __u64 *)&t->word;
    if (!iormesh_word_of(w, start))
        return 0;
    if (current || IORMESH_WORD_STATE(w) == IORMESH_STATE_TRACED)
        return 1;
    f = bpf_map_lookup_elem(&follow_map, &pid);
    if (f && *(volatile __u64 *)&f->word == IORMESH_WORD(IORMESH_STATE_TRACED, start))
        return 1;
    return *(volatile __u64 *)&t->word == IORMESH_WORD(IORMESH_STATE_TRACED, start);
}

// iormesh_walk says whether pid's process, the current one, which started
// at start, is a target or being moved to one, or descends from one by the
// links of the followed processes between them (decision #52): at most
// IORMESH_WALK_STEPS. The current process's own target word comes first:
// another of its threads can activate its moved word, and so delete its
// followed element, after iormesh_creator_class read it (review K1 of task
// oq4). A link counts only in an element of its own process: its word is
// that process's, and the link's bound is at or after its start, as the
// fork hook took it after the process was created; a link an earlier
// process of the pid left has an earlier bound. The word and the bound are
// read again after the link: an element the map gave to another process in
// between holds another, unique word, and the walk stops there, so it does
// not mix two links. That needs the insert's copy of the new value to make
// its word visible no later than its link, which the kernel's memcpy does
// not promise (a known limit of decision #52: the element of a process
// that exits, reused by an insert while a walk reads it; no test forces
// it). It also needs this walk's loads done in program order: the word,
// the link, the word again. volatile keeps that order only in the
// compiler's output. x86_64 keeps loads in order; arm64 may reorder them
// without a barrier, and none is here, so on arm64 the re-read does not
// prove the link is the word's (task ps4; decision #51's arm64 entry:
// open and untested). An exit breaks the chain, and so does a longer one.
// Only a fork that finds follow_map full walks.
static __always_inline int iormesh_walk(__u32 pid, __u64 start) {
    if (iormesh_target_word_of(pid, start, 1))
        return 1;
    for (int i = 0; i < IORMESH_WALK_STEPS; i++) {
        struct iormesh_followed *f = bpf_map_lookup_elem(&follow_map, &pid);
        __u64 w, link_bound, up_start;
        __u32 up;

        if (!f || !start)
            return 0;
        w = *(volatile __u64 *)&f->word;
        if (!iormesh_word_of(w, start))
            return 0;
        link_bound = *(volatile __u64 *)&f->link_bound;
        if (!link_bound || link_bound < start)
            return 0;
        up = *(volatile __u32 *)&f->creator_pid;
        up_start = *(volatile __u64 *)&f->creator_start;
        if (*(volatile __u64 *)&f->word != w || *(volatile __u64 *)&f->link_bound != link_bound)
            return 0;
        pid = up;
        start = up_start;
        if (!pid)
            return 0;
        if (iormesh_target_word_of(pid, start, 0))
            return 1;
    }
    return 0;
}

// iormesh_make_followed makes child, which has not run yet, a followed
// process with the word UNANN(bound) and, in a new element, the link to
// creator (decision #52), and returns its class. A full
// follow_map refuses child: its budget is used up. That is counted apart
// from the drops, as child was never traced. But a creator that descends
// from a target by its links (iormesh_walk) is one the session moves, and
// child becomes a target instead, its record says so. Any other failure is
// a drop.
// A pending entry of the pid's earlier process stays, as removing it could
// remove an explicit target that has just replaced it. So does a live
// target entry (one userspace wrote, or an earlier process's, re-armed):
// its own bound decides at the activation, whose record then says TARGET,
// and the followed entry is there if it refuses child (trial kr4). The
// fork record says what the creator gave: FOLLOWED.
static __always_inline __u32 iormesh_make_followed(__u32 creator, __u32 child, __u64 bound) {
    // The link (decision #52): the creator, the current process, and the
    // bound of the word it belongs to. Only an insert writes it.
    struct iormesh_followed v = {.word = IORMESH_WORD(IORMESH_STATE_UNANN, bound),
                                 .link_bound = bound,
                                 .creator_start = iormesh_current_start(),
                                 .creator_pid = creator};
    __u64 *refused;
    __u32 zero = 0;
    long err;

    iormesh_hint_set(child);
    err = iormesh_put_followed(child, &v);
    if (err == -IOR_E2BIG && iormesh_walk(creator, v.creator_start)) {
        // A target's descendant the session has not moved yet: its child
        // takes a target's room instead (decision #52).
        iormesh_make_target(child, bound);
        return IORMESH_CLASS_TARGET;
    }
    if (err == -IOR_E2BIG) {
        refused = bpf_map_lookup_elem(&follow_refused_map, &zero);
        if (refused)
            *refused += 1;
    } else if (err) {
        ior_count_ringbuf_drop();
    }
    return IORMESH_CLASS_FOLLOWED;
}

// iormesh_raise makes child, whose creator is unknown, a target if it has a
// followed entry (decision #48), with that entry's own bound (#51), so an
// earlier process's entry, re-armed to its own start, stays harmless (kr4:
// 200 of 200 refused, where the raise without it traced 200).
static __always_inline void iormesh_raise(__u32 child) {
    struct iormesh_followed *f = bpf_map_lookup_elem(&follow_map, &child);
    __u64 w;

    if (!f)
        return;
    w = *(volatile __u64 *)&f->word;
    if (IORMESH_WORD_STATE(w) == IORMESH_STATE_UNANN)
        iormesh_make_target(child, IORMESH_WORD_TIME(w));
}

// iormesh_older_than_session reports whether start, a creator's exact
// start, is before the session's epoch (clock_map): such a creator was
// forked before any entry existed (decision #51's proof). 0 for an unknown
// start or epoch.
static __always_inline int iormesh_older_than_session(__u64 start) {
    __u64 *epoch = iormesh_clock(IORMESH_CLOCK_EPOCH);

    return start && epoch && *epoch && start < *epoch;
}

// iormesh_inherit is M2's process-tree following (iormesh): a new process -
// not a new thread, which shares its creator's tgid and is covered already -
// gets its creator's class cls (decision #48, which has the table of all the
// cases). The handler runs in the creator's context inside copy_process(),
// before the child is first woken, so the entry is there before the child's
// first syscall and no record of it is lost. ior's filter dropped such a
// child, since its tgid is new. A PENDING creator's children are not added:
// until userspace adopts the creator, nothing says its tree belongs to the
// session (part of the attach gap). The child's bound is taken here (*bound,
// also the fork record's time); without one nothing is written, and the
// child is lost, counted as a drop.
//
// It returns the class for the fork record. A creator without a traced
// entry can still descend from a target, for example if the kernel skipped
// its own fork hook. So it gives UNKNOWN, and a child that is only
// followed becomes a target. NONE needs a creator with no entry and no hint
// bit that is pid 1, which has no parent in the namespace, or that started
// before the session's epoch (decision #51).
static __always_inline __u32 iormesh_inherit(__u32 creator, __u32 cls, __u32 child, __u64 *bound) {
    if (cls == IORMESH_CLASS_TARGET || cls == IORMESH_CLASS_FOLLOWED) {
        *bound = iormesh_take_bound();
        if (!*bound) {
            ior_count_ringbuf_drop();
            return cls;
        }
    }
    if (cls == IORMESH_CLASS_TARGET) {
        iormesh_make_target(child, *bound);
        return cls;
    }
    // After the drain switch, as without following: no followed child, no
    // raise, no none (decision #53). A switch set since the class read
    // leaves the child without an entry; its record, not in scope then, is
    // discarded.
    if (!iormesh_following())
        return cls;
    if (cls == IORMESH_CLASS_FOLLOWED)
        return iormesh_make_followed(creator, child, *bound);
    if (!iormesh_target_hint(creator) && (creator == 1 || iormesh_older_than_session(iormesh_current_start())))
        return IORMESH_CLASS_NONE;
    iormesh_raise(child);
    return IORMESH_CLASS_UNKNOWN;
}

// trace_event_raw_task_newtask___ior is a CO-RE "flavor" of the kernel's
// struct trace_event_raw_task_newtask, reduced to the two scalars this program
// reads; libbpf matches it to the kernel type by name (the ___ior suffix is
// ignored) and relocates the field offsets from the running kernel's BTF. Same
// reasoning as trace_event_raw_sched_process_exit___ior above: naming the
// vmlinux.h struct directly ties the build to the build host's kernel headers,
// and a host whose vmlinux.h lacks the struct could not compile the object.
// The context arrives as void * and is cast here, so the handler's signature
// does not depend on the vmlinux.h type either.
struct trace_event_raw_task_newtask___ior {
    int pid;
    unsigned long clone_flags;
} __attribute__((preserve_access_index));

// ior_emit_task_newtask fills and submits ev, the task_newtask_event of a
// created task (split out of the handler to keep it short; iormesh).
static __always_inline void
ior_emit_task_newtask(__u32 child_pid, __u32 child_tid, __u64 clone_flags,
                      __u32 creator_pid, __u32 scope_flags, __u64 bound,
                      struct task_newtask_event *ev) {
    ev->event_type = TASK_NEWTASK_EVENT;
    // Not a syscall tracepoint: there is no enter/exit trace id to report.
    ev->trace_id = 0;
    ev->pid = child_pid;
    ev->tid = child_tid;
    // The child's bound, if it got one: userspace settles the child's
    // claim with it (decision #51).
    ev->time = bound ? bound : bpf_ktime_get_boot_ns();
    // The child's name at creation is the creator's, and this handler runs in
    // the creator's context, so bpf_get_current_comm() reports it - the same
    // helper the exec handler uses, and it writes all sizeof(ev->comm) bytes
    // (NUL-padded), so the field needs no memset first; see "String fields in
    // ring-buffer records" in filter.c.
    //
    // The tracepoint's own comm field is deliberately not used. Copying the
    // char[16] out of the context compiles to context pointer arithmetic
    // followed by a dereference (r2 = ctx; r2 += <CO-RE offset>; *(u32 *)(r2 +
    // 4)), which the verifiers of the 4.18 and 5.14 kernels (RHEL/Rocky 8 and 9)
    // reject as "dereference of modified ctx ptr" - and one rejected program
    // fails the load of the whole object, so ior would not start at all. The
    // scalar fields above are plain fixed-offset loads and pass. Nor would a
    // raw copy be guaranteed clean: the tracepoint memcpy()s task->comm, which
    // older kernels write with strlcpy(), leaving whatever bytes followed the
    // terminator. bpf_get_current_comm() pads with NULs. Userspace cuts at the
    // first NUL (types.StringValue) either way.
    bpf_get_current_comm(&ev->comm, sizeof(ev->comm));
    ev->clone_flags = clone_flags;
    // The process whose descriptor table a non-thread, non-CLONE_FILES child
    // starts as a copy of (handleTaskNewtaskEvent), or shares for CLONE_FILES.
    // Ring-buffer memory is not zeroed, so scope_flags must always be written.
    ev->creator_pid = creator_pid;
    ev->scope_flags = scope_flags;
    // The creator's, which is the current process for both hooks. Not the
    // child's: the classic hook has no certain way to its task.
    ev->creator_start = iormesh_current_start();

    bpf_ringbuf_submit(ev, 0);
}

// IORMESH_NEWTASK_SILENT is iormesh_newtask_scope's verdict that the new
// task gets no record. It is no scope_flags value.
#define IORMESH_NEWTASK_SILENT 0xFFFFFFFFU

// iormesh_tid_in_scope is ior_task_in_scope's tid test (TID_FILTER, which
// iormesh never sets).
static __always_inline int iormesh_tid_in_scope(__u32 tid) {
    return -1 == TID_FILTER || tid == TID_FILTER;
}

// iormesh_newtask_scope returns the scope_flags of the new task's record,
// without its class, or IORMESH_NEWTASK_SILENT. Asked after the child got
// its entry. creator_cls is the creator's class, which a new thread
// shares; a new process is in scope if it has a live entry, one it will
// activate at its first event (decision #51), so a followed child is too.
static __always_inline __u32
iormesh_newtask_scope(__u64 clone_flags, __u32 child_pid, __u32 child_tid,
                      __u32 creator_cls, __u32 creator_tid) {
    int child_in = (clone_flags & IOR_CLONE_THREAD) ? creator_cls != 0 : iormesh_entry_live(child_pid);

    if (child_pid != IOR_PID_FILTER && child_in && iormesh_tid_in_scope(child_tid))
        return 0;
    // Out of scope: silent, except for a CLONE_FILES process child of an
    // in-scope creator, whose hidden table writes hit the creator's table.
    // A new thread (CLONE_THREAD) is excluded: it is not a separate
    // process, and a hidden sibling thread is the -tid limitation
    // documented in AGENTS.md, not something this record can fix.
    if (!(clone_flags & IOR_CLONE_FILES) || (clone_flags & IOR_CLONE_THREAD))
        return IORMESH_NEWTASK_SILENT;
    if (!creator_cls || !iormesh_tid_in_scope(creator_tid))
        return IORMESH_NEWTASK_SILENT;
    return IOR_NEWTASK_CHILD_OUT_OF_SCOPE;
}

// iormesh_promoted says whether tgid, a followed creator and the current
// process, is being promoted to a target (decision #52): its target_map
// word is UNANN(b), which userspace writes with the process's own identity
// as b (its exact start, or its fork bound), and it started at or before b;
// or that word is TRACED with its own start already (iormesh_word_of).
// The promotion changes the class first and reserves its record after (the
// order of trial fq4), so a fork record after that activation record must
// say target. The activation comes at the process's next event, mostly
// after this fork, but another of its threads can reserve its activation
// record before this fork's reserve and make its exchange after
// iormesh_entry_class saw UNANN and before this look: the word is TRACED
// then, and this fork's record comes after that activation record (review
// K1 of task oq4: it said followed, and with follow_map full the child was
// refused). A TRACED word names its process exactly, so no other process
// of the pid passes. A word written for an earlier process of the pid,
// after that one's pidfd check and before this one's fork, has a b this
// process started after: it raises nothing, and this process refuses the
// word at its next event. One target_map lookup per fork of a followed
// creator, and the start read only if it finds UNANN or TRACED.
static __always_inline int iormesh_promoted(__u32 tgid) {
    struct iormesh_target *t = bpf_map_lookup_elem(&target_map, &tgid);
    __u64 w;

    if (!t)
        return 0;
    w = *(volatile __u64 *)&t->word;
    if (IORMESH_WORD_STATE(w) != IORMESH_STATE_UNANN && IORMESH_WORD_STATE(w) != IORMESH_STATE_TRACED)
        return 0;
    return iormesh_word_of(w, iormesh_current_start());
}

// iormesh_creator_class is the creator's class for good, read after the
// fork hook's reserve: iormesh_entry_class, except that a word of the class
// the gate gave (gated) that is UNANN now still counts as that class.
// Between the gate and this read, userspace can take the creator on again
// (an adoption's re-arm, decision #51: a port's owner, say), which makes its
// TRACED word UNANN(bound). iormesh_entry_class counts only TRACED words, so
// the child would get no class, no entry and no record: a target's
// descendant untraced without a drop (review K1 of task kq4). The creator
// is the current process, and the gate found it traced, so an UNANN word
// on its pid now was written for it by userspace after the gate (an
// adoption checks its pidfd; no verdict wrote it, as a verdict acts only on
// a PENDING word, and the exec watch never makes a TRACED word one, task
// os4; no fork hook re-arms a pid that runs), and it passes that bound at
// its next event. A creator the gate did not trace gets nothing from this:
// its activation record must come first. The extra lookup costs only a fork
// whose class changed since the gate, and a followed creator's
// (iormesh_promoted).
static __always_inline __u32 iormesh_creator_class(__u32 tgid, __u32 gated) {
    struct iormesh_target *t;
    __u32 cls = iormesh_entry_class(tgid);
    struct iormesh_followed *f;

    if (!gated)
        return cls;
    if ((cls == IORMESH_CLASS_FOLLOWED || (cls == IORMESH_CLASS_UNKNOWN && gated == IORMESH_CLASS_FOLLOWED)) &&
        iormesh_promoted(tgid))
        return IORMESH_CLASS_TARGET;
    if (cls == gated)
        return cls;
    if (gated == IORMESH_CLASS_TARGET) {
        t = bpf_map_lookup_elem(&target_map, &tgid);
        if (t && IORMESH_WORD_STATE(*(volatile __u64 *)&t->word) == IORMESH_STATE_UNANN)
            return IORMESH_CLASS_TARGET;
        return cls;
    }
    // A followed creator: a TARGET now is a move to target_map, which wins.
    // After the drain switch it has no class (decision #53).
    if (cls != IORMESH_CLASS_UNKNOWN || !iormesh_following())
        return cls;
    f = bpf_map_lookup_elem(&follow_map, &tgid);
    if (f && IORMESH_WORD_STATE(*(volatile __u64 *)&f->word) == IORMESH_STATE_UNANN)
        return IORMESH_CLASS_FOLLOWED;
    return cls;
}

// iormesh_on_newtask is the body both task_newtask handlers share: child_tid
// is the new task's tid as the tracer names it (pidns.c, M7).
//
// It re-arms the child's stale words first, then activates the creator if
// it was taken on (decision #51), so the creator's activation record comes
// before its folded calls and this record. Then it reserves the record,
// reads the creator's class, gives the child its entry and submits. A
// promotion changes the class (the creator's UNANN target word,
// iormesh_promoted) and then reserves its own record, the creator's
// activation record (decision #52). So if that record comes first, this
// fork sees the new class, and if it comes second, userspace knows the
// child already (trial fq4, decision #48). The record is reserved before it
// is known to be due, so it may be discarded. A failed reserve changes
// nothing for the child, and is a drop only if the record was due.
static __always_inline void iormesh_on_newtask(__u64 clone_flags, __u32 child_tid) {
    // The creator's tgid: this handler runs in the context of the task that
    // called clone, so the current task is the creator.
    __u64 creator_id = iormesh_current_pid_tgid();
    __u32 creator_pid = (__u32)(creator_id >> 32);
    __u32 creator_tid = (__u32)creator_id;
    // The child's tgid: the creator's for a new thread, its own tid for a new
    // process. Derived rather than read from the child's task_struct so the
    // handler does not depend on when copy_process() assigns p->tgid relative
    // to the tracepoint.
    int thread = (clone_flags & IOR_CLONE_THREAD) != 0;
    __u32 child_pid = thread ? creator_pid : child_tid;
    struct task_newtask_event *ev;
    __u32 scope_flags, cls, creator_cls;
    __u64 bound = 0;

    // Before any return (flaw D of decision #51): a creator outside the
    // namespace can place a child at a pid with a stale TRACED word.
    if (!thread && child_pid)
        iormesh_rearm(child_pid);
    // pid 0: a creator outside the tracer's namespace, never traced, so none
    // of its children is followed or in scope (one it places inside, a
    // runtime's CLONE_NEWPID, is judged at its exec by the pattern session's
    // exec watch); or a child with no number in the namespace.
    if (!creator_pid || !child_pid)
        return;
    creator_cls = iormesh_gate(creator_pid);
    // TestDrainSwitchStopsFollowed's window (decision #53): a followed
    // creator's look at the drain switch kept apart from its reserve; pruned
    // at load unless IORMESH_TEST_WIDEN is set.
    if (creator_cls == IORMESH_CLASS_FOLLOWED)
        iormesh_widen();
    // The creator's folded reads and writes precede the child, which
    // inherits its fd table (rwagg.c); a no-op for an untraced creator.
    iormesh_rw_flush(creator_tid);
    // Nothing to pass on and nothing to report, as for most forks on the
    // host: they must not cost room in the ring.
    if (!creator_cls && !iormesh_entry_live(child_pid))
        return;
    ev = bpf_ringbuf_reserve(&event_map, sizeof(struct task_newtask_event), 0);
    // The class for good is read after the reserve (fq4's order, above),
    // keeping the gate's class if userspace re-armed the creator since.
    creator_cls = iormesh_creator_class(creator_pid, creator_cls);
    if (thread)
        cls = creator_cls;
    else
        cls = iormesh_inherit(creator_pid, creator_cls, child_pid, &bound);
    scope_flags = iormesh_newtask_scope(clone_flags, child_pid, child_tid, creator_cls, creator_tid);
    if (!ev) {
        if (scope_flags != IORMESH_NEWTASK_SILENT)
            ior_count_ringbuf_drop();
        return;
    }
    if (scope_flags == IORMESH_NEWTASK_SILENT) {
        bpf_ringbuf_discard(ev, 0);
        return;
    }
    // A child out of scope has no class.
    if (!scope_flags)
        scope_flags = cls << IORMESH_CLASS_SHIFT;
    ior_emit_task_newtask(child_pid, child_tid, clone_flags, creator_pid, scope_flags, bound, ev);
}

// The host-mode handler: the classic tracepoint (attached unless the tracer
// runs in a PID namespace, internal/bpf pidns.go), whose context names the
// child by its host tid. It returns at once in namespace mode, where that
// number is not the tracer's.
SEC("tracepoint/task/task_newtask")
int handle_task_newtask(void *raw_ctx) {
    struct trace_event_raw_task_newtask___ior *ctx = raw_ctx;
    __u64 clone_flags = ctx->clone_flags;
    __u32 child_tid = (__u32)ctx->pid;

    if (IORMESH_PIDNS_INUM)
        return 0;
    iormesh_on_newtask(clone_flags, child_tid);
    return 0;
}

// iormesh_newtask_args are the raw tracepoint's arguments,
// TP_PROTO(struct task_struct *task, u64 clone_flags).
struct iormesh_newtask_args {
    struct task_struct *task;
    __u64 clone_flags;
};

// The namespace-mode handler (M7, task 4f4): a raw tracepoint, attached
// instead of the classic one when the tracer runs in a PID namespace,
// because its arguments hand over the child's task_struct - whose number in
// the namespace lives only in its struct pid (a nested child's included) -
// where the classic context carries just the host tid. A run the raw
// tracepoint's per-program guard skips is counted with the other skipped
// runs (internal/bpf progmiss.go), never silent. Host mode keeps the classic
// hook, which no such guard skips (dispatch.c).
SEC("raw_tracepoint/task_newtask")
int handle_task_newtask_ns(void *ctx) {
    struct iormesh_newtask_args *args = ctx;
    struct task_struct *task = args->task;
    __u64 clone_flags = args->clone_flags;

    if (!IORMESH_PIDNS_INUM)
        return 0;
    iormesh_on_newtask(clone_flags, iormesh_task_tid(task));
    return 0;
}

// Why task_rename exists: nothing else reports a task renaming itself. A thread
// calls prctl(PR_SET_NAME) or pthread_setname_np() (which writes
// /proc/self/task/<tid>/comm), and the kernel changes task->comm without any
// syscall record or exec record telling userspace. In ior the tid->comm cache
// then served the old name for the rest of the thread's life. In iormesh the
// program was compiled but not attached until task 0g4, so a process that
// renamed its main thread kept its old comm on every later event and on its
// graph node (the Processes view).
//
// task:task_rename fires from __set_task_comm() for every change of task->comm:
// prctl, a /proc/<tid>/comm write (also by a sibling thread) and the exec's own
// rename in begin_new_exec (which merely repeats the sched_process_exec record's
// name). Emitting it as a control record into the syscall ring buffer gives
// userspace an ordered "this tid is now called X" notice, like the exec record:
// the buffer hands records out in reservation order to the single consumer, so
// the rename is applied after the renaming task's earlier events and before its
// later ones. The correlator (renameTask, internal/correlate/lifecycle.go)
// renames the process for the main thread's record only: an event's comm is
// the process's name, the leader's comm that ps shows; a worker thread's own
// name does not rename its process. bpf.ControlProbes attaches it with every
// family.
//
// It is attached as a RAW tracepoint (SEC raw_tracepoint, args = the
// TP_PROTO of the tracepoint: the task and the new name). The classic
// tracepoint's context carries the same name in a char[16] member, but, exactly
// as for task_newtask above, copying a context array compiles to ctx pointer
// arithmetic that the 4.18/5.14 verifiers reject - and one rejected program
// fails the load of the whole object. A raw tracepoint's args are plain u64
// loads at constant offsets. The name cannot be taken from the current task
// instead (bpf_get_current_comm): the tracepoint fires before the kernel stores
// the new name, and the renamed task need not be the current one.
//
// The renamed task is scoped like filter() but is named explicitly
// (ior_task_in_scope), because a /proc/<tid>/comm write renames a *sibling*
// thread: only the thread-group check in the kernel (same_thread_group) ties it
// to the writer, so the record's tgid is read from the renamed task itself.
//
// Known race (not fixable here): __set_task_comm() fires this tracepoint
// *before* it copies the new name into task->comm. When thread A renames a
// sibling T (/proc/<T>/comm write, pthread_setname_np) while T enters openat on
// another CPU, T's open record can be reserved after this one and still carry
// the old name (bpf_get_current_comm read it before the copy). In ring order
// the stale payload then follows the rename. The window is nanoseconds wide,
// and a self-rename (prctl) cannot hit it, since T is busy renaming itself.
// The race does not reach iormesh's events: the correlator names a process
// from /proc and from exec and rename records, and takes an open payload's
// comm only for a process it has no name for yet.
//
// Cost: one 40-byte record per rename. Renames are rare (worker pools rename each
// thread once at start; exec renames once per exec), so this is far below the
// per-exec and per-newtask records in volume.

// ior_task_rename_args are the arguments of the task_rename raw tracepoint,
// TP_PROTO(struct task_struct *task, const char *comm). Declared as a struct
// rather than indexed ad hoc so each handler line names what it reads.
struct ior_task_rename_args {
    struct task_struct *task;
    const char *comm;
};

SEC("raw_tracepoint/task_rename")
// ctx is void *, cast straight to the argument struct: reaching the arguments
// through vmlinux.h's struct bpf_raw_tracepoint_args::args would add a CO-RE
// relocation (vmlinux.h types carry preserve_access_index) and so ctx pointer
// arithmetic, exactly what the plain loads at offsets 0 and 8 avoid.
int handle_task_rename(void *ctx) {
    struct ior_task_rename_args *args = ctx;
    struct task_struct *task = args->task;
    struct task_rename_event *ev;
    // In the tracer's PID namespace (pidns.c, M7); 0 outside it.
    __u32 pid = iormesh_task_tgid(task);
    __u32 tid = iormesh_task_tid(task);

    if (!pid || !ior_task_in_scope(pid, tid, task))
        return 0;

    ev = bpf_ringbuf_reserve(&event_map, sizeof(struct task_rename_event), 0);
    if (!ev) {
        ior_count_ringbuf_drop();
        return 0;
    }

    // The name is read from the kernel buffer the tracepoint was handed
    // (a stack array of the caller for prctl and /proc writes, the basename of
    // the executable for exec); it is NUL-terminated by the helper on success.
    // A failed read leaves no usable name, so the record is dropped rather than
    // sent with an unterminated one; see "String fields in ring-buffer records"
    // in filter.c. The lost rename is counted as a ring-buffer drop (task mz2):
    // userspace's drop-triggered comm sweep (markAllStale) is the only thing
    // that can learn of a rename it never received, and the newtask seed may
    // have skipped its corrective /proc read because rename records are trusted
    // (task xr2), so without the count this rename would go unhealed until the
    // task's next open, exec or rename.
    if (bpf_probe_read_kernel_str(ev->comm, sizeof(ev->comm), args->comm) < 0) {
        bpf_ringbuf_discard(ev, 0);
        ior_count_ringbuf_drop();
        return 0;
    }

    ev->event_type = TASK_RENAME_EVENT;
    // Not a syscall tracepoint: there is no enter/exit trace id to report.
    ev->trace_id = 0;
    ev->pid = pid;
    ev->tid = tid;
    ev->time = bpf_ktime_get_boot_ns();

    bpf_ringbuf_submit(ev, 0);
    return 0;
}
