//+build ignore

// The descriptor filter of a run without the file family (iormesh,
// docs/decisions.md #72; iormesh run -no-trace-families file). Included by
// iormesh.bpf.c after fileident.c and sock.c, whose walk and constants it
// uses, and ahead of exec.c and the generated handlers, which call the two
// hooks below (internal/generate/fdfilter.go).
//
// Such a run attaches the socket family only, but nine of its syscalls take
// any descriptor: read, write, readv, writev, close, dup, dup2, dup3 and
// fcntl (tracepoints.FdFilteredSyscalls). A process's file I/O through them
// would reach the trace as events without a path, and at a JVM's or a
// database's rate it is most of what the tracer would spend its time on
// (decision #25: the cost is per ring record). So their enter handlers
// judge the descriptor first, right behind the scope gate, and for one that
// is surely no socket send nothing and do nothing else: no clock read, no
// fold (rwagg.c), no sequence park (tcpseq.c), no stack or Java mark.
//
// The exit of such a call must stay silent too, and an exit handler sees
// only the return value. The verdict therefore travels by tid in
// syscall_enter_state_map, as an entry whose emit_event is
// IORMESH_EMIT_FILTERED (maps.h): every exit handler already looks that map
// up once (filter.c), so a call that passes the filter - a socket's - pays
// the walk at its enter and nothing at its exit, and a dropped one pays one
// hash write, and the lookup and delete at its exit, in place of two ring
// records. A map of its own would have added a lookup to every passing
// exit. The exit neither sends nor counts a filtered call (the kernel
// aggregate is for calls sampling suppressed), and nothing is counted as
// lost: the run asked not to see it.
//
// The exit of a dropped call reads no clock either (task xv4). The nine
// exit handlers do that lookup themselves, ahead of their clock read, and
// return on the verdict (ior_exit_enter_state and ior_exit_was_filtered,
// filter.c); a call that passes goes on with the state the lookup found
// (ior_on_syscall_exit_judged), so it still pays one lookup. A dropped read
// or write returns before iormesh_rw_on_exit as well: its enter returned
// before iormesh_rw_on_enter, so the fold has nothing of this call to
// settle or clear.
//
// Fail open. A call is dropped only when both sides hold: the enter could
// judge the descriptor, and its verdict was written. A walk that cannot say
// (no table, a failed read) and a failed map write both send the enter, and
// its exit then finds no entry of its own and is sent as well (the
// stateless exit of rate 1), so the trace never holds an exit without its
// enter. The typed walk's loads cannot report a fault; a faulted one reads
// 0, which here is an empty slot - the table is the current task's own, so
// that is as far from a real case as the walk's other users assume.
//
// What "surely no socket" means: the number is outside the table or its
// slot is empty (the call fails with EBADF, and there is no socket it could
// belong to: a JVM child closing every number up to its limit is thousands
// of those), or the file's inode is neither a socket nor - when the ipc
// family is on - a FIFO, since a pipe's read, write and close are how that
// family sees a pipe's data. The test is the inode's type alone, wider than
// sock.c's: an O_PATH descriptor of a bound AF_UNIX path passes as well,
// which costs a record and misleads nobody. dup2 and dup3 pass when either
// descriptor does: the new number may hold a socket the call closes.
//
// A stale verdict would swallow the exit of the thread's next call of the
// same syscall on a socket (whose enter, at rate 1, writes no state that
// would replace it). An entry outlives its call only when the exit never
// runs: the thread died inside the call - iormesh_fd_filter_forget, called
// from the thread-exit handler (exec.c), deletes it so a reused tid does
// not inherit it - or the kernel skipped the exit program's run, which the
// session reports as possible loss (decision #64) and which costs at most
// that one exit record. Any other syscall's exit drops the entry by its
// trace id (filter.c).

// The bits of IORMESH_FD_FILTER (flags.h).
#define IORMESH_FD_FILTER_ON 1
#define IORMESH_FD_FILTER_PIPES 2
#define IORMESH_FD_FILTER_PROBE 4

// S_IFIFO, a macro in the kernel like sock.c's two.
#define IORMESH_S_IFIFO 0010000

// What a walk can say about a descriptor.
#define IORMESH_FD_UNKNOWN 0 // could not be judged: the call is sent
#define IORMESH_FD_NONE 1    // no file at this number
#define IORMESH_FD_FILE 2    // a file, its inode's mode read

// iormesh_fd_mode_typed reads the mode of the current task's file at fd by
// fileident.c's typed walk. The bounds are tested here first, so that a
// NULL from ior_file_of_table can only mean an empty slot (or a table that
// vanished in between, which the next call sees).
static __always_inline int iormesh_fd_mode_typed(__s32 fd, __u32 *mode) {
    struct task_struct *task = bpf_get_current_task_btf();
    struct files_struct *files = task->files;
    struct fdtable *fdt;
    struct file *file;
    struct inode *inode;

    if (!files)
        return IORMESH_FD_UNKNOWN;
    fdt = files->fdt;
    if (!fdt)
        return IORMESH_FD_UNKNOWN;
    if (fd < 0 || (__u32)fd >= fdt->max_fds)
        return IORMESH_FD_NONE;
    file = ior_file_of_table(files, fd);
    if (!file)
        return IORMESH_FD_NONE;
    inode = file->f_inode;
    if (!inode)
        return IORMESH_FD_UNKNOWN;
    *mode = inode->i_mode;
    return IORMESH_FD_FILE;
}

// iormesh_fd_mode_probed is the same answer by probe reads, for a kernel
// without the bpf_rdonly_cast kfunc (before 6.2; sock.c's walk). Every read
// is checked, since here a failed one can be told from an empty slot.
static __always_inline int iormesh_fd_mode_probed(__s32 fd, __u32 *mode) {
    struct task_struct *task = (struct task_struct *)bpf_get_current_task();
    struct fdtable *fdt = BPF_CORE_READ(task, files, fdt);
    struct file **fds = 0;
    struct file *file = 0;
    struct inode *inode = 0;
    __u32 max_fds = 0;
    umode_t m = 0;

    if (!fdt || bpf_core_read(&max_fds, sizeof(max_fds), &fdt->max_fds))
        return IORMESH_FD_UNKNOWN;
    if (fd < 0 || (__u32)fd >= max_fds)
        return IORMESH_FD_NONE;
    if (bpf_core_read(&fds, sizeof(fds), &fdt->fd) || !fds)
        return IORMESH_FD_UNKNOWN;
    if (bpf_probe_read_kernel(&file, sizeof(file), &fds[fd]))
        return IORMESH_FD_UNKNOWN;
    if (!file)
        return IORMESH_FD_NONE;
    if (bpf_core_read(&inode, sizeof(inode), &file->f_inode) || !inode)
        return IORMESH_FD_UNKNOWN;
    if (bpf_core_read(&m, sizeof(m), &inode->i_mode))
        return IORMESH_FD_UNKNOWN;
    *mode = m;
    return IORMESH_FD_FILE;
}

// iormesh_fd_surely_other reports whether the current task's descriptor fd
// is surely nothing the run traces: no file, or a file that is neither a
// socket nor, with the pipes bit, a FIFO. 0 for a descriptor to keep and
// for one the walk could not judge. IORMESH_FD_FILTER_PROBE takes the probe
// walk where the typed one would do, so a root test can run it on a kernel
// that has the kfunc (fdfilter_root_test.go).
static __always_inline int iormesh_fd_surely_other(__s32 fd) {
    __u32 mode = 0;
    int got;

    if (ior_file_ident_supported() && !(IORMESH_FD_FILTER & IORMESH_FD_FILTER_PROBE))
        got = iormesh_fd_mode_typed(fd, &mode);
    else
        got = iormesh_fd_mode_probed(fd, &mode);
    if (got == IORMESH_FD_UNKNOWN)
        return 0;
    if (got == IORMESH_FD_NONE)
        return 1;
    mode &= IORMESH_S_IFMT;
    if (mode == IORMESH_S_IFSOCK)
        return 0;
    return !((IORMESH_FD_FILTER & IORMESH_FD_FILTER_PIPES) && mode == IORMESH_S_IFIFO);
}

// iormesh_fd_filter_drops is the enter hook of the nine calls: 1 when the
// call is dropped, its verdict left for the exit; 0 when the handler goes
// on as in any run. two says the call has a second descriptor (dup2, dup3:
// the new number), and it is dropped only when neither is kept. With the
// filter off, the load-time constant makes the verifier prune all of it.
//
// A failed write of the verdict sends the call (see above). As in
// ior_on_syscall_enter_impl, a failure other than a full map may have left
// this tid's previous entry behind, so that one is deleted, best effort.
static __always_inline int iormesh_fd_filter_drops(__u32 tid, __u32 enter_trace_id, __s32 fd, __s32 fd2,
                                                   int two) {
    struct syscall_enter_state state = {};
    long err;

    if (!IORMESH_FD_FILTER)
        return 0;
    if (!iormesh_fd_surely_other(fd))
        return 0;
    if (two && !iormesh_fd_surely_other(fd2))
        return 0;
    state.enter_trace_id = enter_trace_id;
    state.emit_event = IORMESH_EMIT_FILTERED;
    err = bpf_map_update_elem(&syscall_enter_state_map, &tid, &state, BPF_ANY);
    if (!err)
        return 1;
    if (err != -IOR_E2BIG)
        bpf_map_delete_elem(&syscall_enter_state_map, &tid);
    return 0;
}

// iormesh_fd_filter_forget drops an exiting thread's enter state, which may
// be the verdict of a call the thread died in (see above), or a call the
// sampling held there (sample.c). Only with one of them on: no other run
// leaves an entry a later call would not replace.
static __always_inline void iormesh_fd_filter_forget(__u32 tid) {
    if (!IORMESH_FD_FILTER && !IORMESH_SAMPLING)
        return;
    bpf_map_delete_elem(&syscall_enter_state_map, &tid);
}
