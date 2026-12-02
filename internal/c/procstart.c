//+build ignore

// The exact start of a process (iormesh, decision #47, task iq4), stamped on
// the exec, exit, fork and TCP state records (types.h). It says which
// process a record belongs to, also if a later process has its pid. It does
// not say where in the ring the pid switches, and userspace does not use it
// yet. Included before its users, sock.c and exec.c.

// iormesh_leader_start is the start_boottime of task's thread-group leader
// in nanoseconds, which all threads of the process share. An exec by
// another thread keeps it: de_thread copies it to that thread, which
// becomes the leader. It is not iormesh_current_start_time (pidns.c), which
// is a thread's own start_time, on another clock.
//
// 0 means unknown: a field is missing in the kernel or its BTF, or a read
// failed (BPF_CORE_READ then gives 0). Each read is behind its own check,
// and barrier_var keeps its offset there, as in iormesh_sock_netns (sock.c,
// which says why). TestStartFallback checks the compiled programs
// (internal/btf_root_test.go). real_start_time, the field's name before
// Linux 5.5, is not read: iormesh's floor is 5.12 (decision #50).
//
// The leader must not have been freed. That is certain for the current
// task, which is still in its thread group. iormesh_seed_start (sock.c)
// makes sure of it for another task.
static __always_inline __u64 iormesh_leader_start(struct task_struct *task) {
    struct task_struct *leader;

    if (!bpf_core_field_exists(task->group_leader))
        return 0;
    barrier_var(task);
    leader = BPF_CORE_READ(task, group_leader);
    if (!bpf_core_field_exists(leader->start_boottime))
        return 0;
    barrier_var(leader);
    return BPF_CORE_READ(leader, start_boottime);
}

// iormesh_current_start is iormesh_leader_start of the current process. Only
// for hooks that run in the process they report: its own exec, exit, connect
// or accept, and its fork as the creator. In softirq, the current task is
// any process.
static __always_inline __u64 iormesh_current_start(void) {
    return iormesh_leader_start((struct task_struct *)bpf_get_current_task());
}
