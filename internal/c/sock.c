//+build ignore

// TCP connections of the traced processes, read from the socket rather than
// the syscalls (iormesh; docs/milestones.md M1 "TCP lifecycle from the socket,
// not the syscall"). Included by iormesh.bpf.c after filter.c and ahead of the
// generated handlers, which call the two hooks below.
//
// Why not the syscalls: a non-blocking connect (every Java NIO connect)
// returns EINPROGRESS, the kernel picks the local port inside it and the
// handshake completes later in softirq, so no syscall argument or return ever
// carries the 4-tuple. sock:inet_sock_set_state does, on every state change.
// But it fires wherever the change happens - in softirq, "current" is
// whichever task was interrupted - so it can neither be filtered nor
// attributed by the current task. The handler is a raw tracepoint program
// for the same reason (decision #71; handle_inet_sock_set_state below): a
// change in softirq lands on top of whatever its CPU was doing, and a
// classic tracepoint program is not run there while that is a BPF program
// or a bpf() map call. Instead of the current task:
//   - connect-enter and accept-exit, which do run in the owner's context and
//     pass filter(), register the socket's struct sock address with its
//     owner (pid, fd) in sock_owner_map (iormesh_sock_on_connect/_accept);
//   - the tracepoint handler reports only sockets found there, attributed to
//     the registered owner, and forgets a socket at TCP_CLOSE; a socket that
//     is TCP_CLOSE without a transition (a connect failing early, an accept
//     of a reset connection) is forgotten by the connect exit, or never
//     registered by the accept exit (see sock_owner_map);
//   - because a forgetting run can be lost, every record first checks that
//     the entry still belongs to the socket's current life
//     (iormesh_sock_owner_stale) and drops a stale entry instead.
// The struct sock address is the join key userspace uses to tie the state
// records to the fd's syscalls: an fd number is reused after close, a socket
// is the connection itself.
//
// Accept needs a second piece: the accepted socket went SYN_RECV ->
// ESTABLISHED in softirq before accept() returned, when no owner was known,
// so that transition was dropped. The accept exit therefore reads the tuple
// straight from the socket and emits it as a snapshot record (oldstate
// TCP_STATE_SNAPSHOT; types.h, struct tcp_state_event).
//
// The end of the session needs a third: a final snapshot of every socket
// still registered (oldstate TCP_STATE_FINAL), whose byte counters complete
// the merge's counter proof. Userspace runs iormesh_sock_final once per
// sock_owner_map entry; nothing attaches it (task sf4).
//
// The start of the session needs a fourth: a socket a target opened before
// the session saw no connect or accept, so nothing registered it and its
// reads and writes named no connection (task cm4). Userspace runs two
// task-file iterators once each (iormesh_seed_listen, iormesh_seed_sock;
// decision #35): they register every such socket of a target and emit an
// initial snapshot of it (oldstate TCP_STATE_INITIAL_CLIENT/_SERVER).
//
// Every kind of record also carries four struct tcp_sock fields (snd_una,
// rcv_nxt, bytes_acked, bytes_received; M4, decision #26), from which the
// controller's merge rebuilds the TCP initial-sequence-number pair - the
// key that joins the two ends of one connection traced on two hosts.
//
// The fd -> struct sock walk uses BPF_CORE_READ probe reads, not the typed
// walk of fileident.c: connect and accept are rare next to read/write, so the
// helper calls cost nothing measurable, and the probe reads work on kernels
// without the bpf_rdonly_cast kfunc (before 6.2), which TCP tracing must not
// depend on. Every read is fault-safe; a socket closed by another thread
// mid-walk costs at worst that one registration.

// Constants vmlinux.h does not carry (they are macros in the kernel).
#define IORMESH_AF_INET 2
#define IORMESH_AF_INET6 10
#define IORMESH_SOCK_STREAM 1
#define IORMESH_S_IFMT 00170000
#define IORMESH_S_IFSOCK 0140000

// sock_owner is the traced process and descriptor a socket belongs to, and
// the inode number of the socket file the registration found behind that
// descriptor - the generation that tells this life of the struct sock from
// a later one at the same address (iormesh_sock_owner_stale). Socket inode
// numbers come from get_next_ino(), one per socket file, so a new socket
// reusing the struct sock has a new one even when the slab also hands it
// the old struct socket.
//
// start (decision #47) is the exact start of the process pid names
// (procstart.c), 0 if unknown. The owner is whoever registered the socket
// last, and both are its own when the entry is written:
//   - connect and accept: the calling process. They replace any entry, so
//     another process that connects the same socket again is its new owner;
//   - seeding: the process whose descriptor the walk visits
//     (iormesh_seed_start), unless the socket is registered already with
//     the same inode. That entry stays as it is, also if a connect or
//     accept on another CPU comes first. If the connect or accept comes
//     after the seeding, it replaces the seeded entry;
//   - passing the descriptor on (SCM_RIGHTS, pidfd_getfd), dup, fork and
//     exec do not register the socket, nor does its use by another process.
//     The entry stays, also after its owner has exited;
//   - an evicted entry gives no more records. Only a new connect, accept or
//     seeding registers the socket again, with its own process;
//   - an earlier life's entry at a reused address is dropped, with its
//     start, if it is found to be one (iormesh_sock_owner_stale). If not,
//     it gives its own pid and start: check says nothing about that.
//
// check covers pid, start and the socket's address, the map's key
// (iormesh_owner_check). sock_owner_map is an LRU hash: an update puts a new
// element in the place of the old one, and the kernel may reuse the old one
// at once, with any key, while a program still reads it. That read can give
// another socket's owner or a mix of two. iormesh_owner_read takes start as
// unknown if the check does not hold, but a mix can match it by chance.
struct sock_owner {
    __u32 pid;
    __s32 fd;
    __u64 ino;
    __u64 start;
    __u64 check;
};

// The two odd factors of iormesh_owner_check: 2^64 divided by the golden
// ratio, and a prime of xxHash.
#define IORMESH_OWNER_PID_MUL 0x9E3779B97F4A7C15ULL
#define IORMESH_OWNER_START_MUL 0xC2B2AE3D27D4EB4FULL

// iormesh_owner_check is the check of the owner of the socket at sk. A plain
// XOR would not do: two owners whose pids and addresses differ in the same
// bits would cancel out. Here, a change of one value always shows, as the
// factors are odd. A change of pid and sk does too, for pids up to 2^22
// (the kernel's limit) and addresses less than 2 TiB apart. It is a check
// and no proof: any other mix, or a torn word, can match by chance.
static __always_inline __u64 iormesh_owner_check(__u64 sk, __u32 pid, __u64 start) {
    return sk + pid * IORMESH_OWNER_PID_MUL + start * IORMESH_OWNER_START_MUL;
}

// iormesh_owner_read copies the owner of the socket at sk from
// sock_owner_map, each field read exactly once (volatile). If the check does
// not hold, start may be of another process than the one that registered
// sk, so it becomes 0, unknown. pid, fd and ino stay as they were read, as
// before there was a start, so they can still be another owner's.
static __always_inline void
iormesh_owner_read(struct sock_owner *to, const struct sock_owner *from, __u64 sk) {
    const volatile struct sock_owner *src = from;

    to->pid = src->pid;
    to->fd = src->fd;
    to->ino = src->ino;
    to->start = src->start;
    to->check = src->check;
    if (to->check != iormesh_owner_check(sk, to->pid, to->start))
        to->start = 0;
}

// sock_owner_map: struct sock address -> owner. An entry must not outlive
// its socket: once the struct sock is freed, the slab can hand its address
// to a new socket - possibly a non-target's - whose transitions would then be
// attributed to the old owner. Two removals keep it exact: the TCP_CLOSE
// transition (handle_inet_sock_set_state), and, for a socket that is
// already TCP_CLOSE and so never transitions again, its registering call's
// own exit (iormesh_sock_on_connect_exit, iormesh_sock_on_accept).
//
// Removal alone is not enough: a lost tracepoint run leaks the entry. Until
// decision #71 the handler was a classic tracepoint program, which the
// kernel skips whenever bpf_prog_active is raised on that CPU
// (trace_call_bpf, counted as a recursion miss - our skipped_runs drop),
// and the final LAST_ACK -> CLOSE or FIN_WAIT2 -> CLOSE fires in softirq,
// which readily interrupts a syscall handler of this or another tracer. On
// a busy host (Rocky 9.9, two vCPUs, eight tracers; task if4, M4-9 in lb4)
// inventory's CLOSE was lost, the freed struct sock came back as another
// process's socket, and its whole life was recorded under inventory's pid,
// fd and conn id. As a raw tracepoint program it is skipped less (decision
// #71's figures, from Linux 7.3 and el9), but still: by its own
// per-program guard where the kernel has one (a change in softirq on top
// of a run of this program on that CPU, or while a preempted run holds
// the guard;
// handle_inet_sock_set_state below), and a delete can fail (-EBUSY on
// upstream 5.14 when the run interrupted another operation on this map
// between its lock counter and its lock). So every record also checks
// the entry against the socket's current life (iormesh_sock_owner_stale)
// and drops it when it belongs to an earlier one. What is left is a
// socket still open when the trace ends, or a stale entry whose address
// is never reused; LRU bounds those: the least recently used entries, the
// long-idle ones, go first.
struct {
    __uint(type, BPF_MAP_TYPE_LRU_HASH);
    __uint(max_entries, 65536);
    __type(key, __u64);
    __type(value, struct sock_owner);
} sock_owner_map SEC(".maps");

// connect_sock_map carries a connect's struct sock from its enter to its
// exit, by tid, so the exit can check the socket's state without walking a
// descriptor another thread may have closed or reused meanwhile (the
// connect itself holds the file, so the socket is alive until the exit).
// LRU, because an exit that never runs (the tracer detaches mid-call)
// strands its entry.
struct {
    __uint(type, BPF_MAP_TYPE_LRU_HASH);
    __uint(max_entries, 8192);
    __type(key, __u32);
    __type(value, __u64);
} connect_sock_map SEC(".maps");

// iormesh_file_of_fd returns the current task's file at descriptor fd, or
// NULL: current->files->fdt->fd[fd], bounds-checked against max_fds before
// the slot is read (past the table is some other object's memory).
static __always_inline struct file *iormesh_file_of_fd(__s32 fd) {
    struct task_struct *task = (struct task_struct *)bpf_get_current_task();
    struct fdtable *fdt = BPF_CORE_READ(task, files, fdt);
    struct file **fds;
    struct file *file = 0;

    if (!fdt || fd < 0 || (__u32)fd >= BPF_CORE_READ(fdt, max_fds))
        return 0;
    fds = BPF_CORE_READ(fdt, fd);
    if (!fds)
        return 0;
    if (bpf_probe_read_kernel(&file, sizeof(file), &fds[fd]))
        return 0;
    return file;
}

// iormesh_sock_has_proto reports whether sk is an IPv4/IPv6 socket of
// protocol proto. sk_protocol was a bitfield before Linux 5.6; the probed
// bitfield read is relocated for either layout.
static __always_inline int iormesh_sock_has_proto(struct sock *sk, int proto) {
    __u16 family = BPF_CORE_READ(sk, __sk_common.skc_family);

    if (family != IORMESH_AF_INET && family != IORMESH_AF_INET6)
        return 0;
    return BPF_CORE_READ_BITFIELD_PROBED(sk, sk_protocol) == proto;
}

// iormesh_sock_is_tcp reports whether sk is an IPv4/IPv6 TCP socket.
static __always_inline int iormesh_sock_is_tcp(struct sock *sk) {
    return iormesh_sock_has_proto(sk, IPPROTO_TCP);
}

// iormesh_stream_sock_of_file returns the struct sock behind file when it
// is a stream socket of any protocol, else NULL, and stores the socket
// file's inode number in *ino (the owner's generation, struct sock_owner).
// A socket inode alone is not proof: an O_PATH descriptor of a bound
// AF_UNIX path has one too, with no struct socket behind private_data -
// hence the NULL and type checks before the sock.
static __always_inline struct sock *iormesh_stream_sock_of_file(struct file *file, __u64 *ino) {
    struct socket *sock;

    if (!file)
        return 0;
    if ((BPF_CORE_READ(file, f_inode, i_mode) & IORMESH_S_IFMT) != IORMESH_S_IFSOCK)
        return 0;
    *ino = BPF_CORE_READ(file, f_inode, i_ino);
    sock = BPF_CORE_READ(file, private_data);
    if (!sock || BPF_CORE_READ(sock, type) != IORMESH_SOCK_STREAM)
        return 0;
    return BPF_CORE_READ(sock, sk);
}

// iormesh_tcp_sock_of_file returns the struct sock behind file when it is a
// TCP socket, else NULL, and stores the socket file's inode number in *ino.
// Shared by the descriptor walk below and the session-start iterators
// (iormesh_seed_sock), which are handed the file itself.
static __always_inline struct sock *iormesh_tcp_sock_of_file(struct file *file, __u64 *ino) {
    struct sock *sk = iormesh_stream_sock_of_file(file, ino);

    if (!sk || !iormesh_sock_is_tcp(sk))
        return 0;
    return sk;
}

// iormesh_tcp_sock_of_fd is iormesh_tcp_sock_of_file for the current
// task's descriptor fd.
static __always_inline struct sock *iormesh_tcp_sock_of_fd(__s32 fd, __u64 *ino) {
    return iormesh_tcp_sock_of_file(iormesh_file_of_fd(fd), ino);
}

// iormesh_sock_register records pid/fd, with the socket file's inode
// number ino and the process's start, as the owner of sk, in one update. A
// failed update (an LRU map evicts rather than fills, so practically never)
// loses only this socket's state records, or leaves its earlier owner with
// that owner's own start.
static __always_inline void
iormesh_sock_register(struct sock *sk, __u32 pid, __s32 fd, __u64 ino, __u64 start) {
    __u64 key = (__u64)sk;
    struct sock_owner owner = {.pid = pid, .fd = fd, .ino = ino, .start = start,
                               .check = iormesh_owner_check(key, pid, start)};

    bpf_map_update_elem(&sock_owner_map, &key, &owner, BPF_ANY);
}

// iormesh_sock_netns is the inode of sk's network namespace (types.h,
// tcp_state_event.netns). 0 means unknown, and userspace then does not
// guess: a kernel or BTF without one of the fields (a kernel without
// network namespaces has no skc_net.net), or a read that failed, which
// leaves a NULL net and so 0.
//
// These programs are always attached, so a missing field must not cost
// more than that. libbpf poisons the instruction of a field it cannot
// find, and the verifier refuses a program that can reach one. Each field
// read below is therefore behind its own existence check, which libbpf
// turns into a constant 0 or 1; the verifier does not look behind the
// branch not taken. But a field's offset is plain arithmetic on the
// pointer, which clang may move in front of the branch. barrier_var makes
// it depend on a value that only exists behind the branch, so it stays.
// TestNetnsFallback checks the compiled programs (internal/btf_root_test.go).
//
// Only the state changes and the accept snapshot carry the namespace. The
// initial and final snapshots leave it 0: a seeded socket is live, so
// userspace can prove its namespace from the descriptor that holds it.
static __always_inline __u32 iormesh_sock_netns(struct sock *sk) {
    struct net *net;

    if (!bpf_core_field_exists(sk->__sk_common.skc_net.net))
        return 0;
    barrier_var(sk);
    net = BPF_CORE_READ(sk, __sk_common.skc_net.net);
    if (!bpf_core_field_exists(net->ns.inum))
        return 0;
    barrier_var(net);
    return BPF_CORE_READ(net, ns.inum);
}

// iormesh_reserve_tcp_state reserves a zeroed tcp_state_event with its
// header filled, or returns NULL (counted as a drop) when event_map is full.
// Zeroed, because ring-buffer memory holds earlier records' bytes and an
// IPv4 record leaves 12 address bytes unwritten.
static __always_inline struct tcp_state_event *
iormesh_reserve_tcp_state(__u64 sk, __u32 pid, __s32 fd, __u64 start) {
    struct tcp_state_event *ev = bpf_ringbuf_reserve(&event_map, sizeof(*ev), 0);

    if (!ev) {
        ior_count_ringbuf_drop();
        return 0;
    }
    __builtin_memset(ev, 0, sizeof(*ev));
    ev->event_type = TCP_STATE_EVENT;
    ev->schema_version = TCP_STATE_EVENT_SCHEMA_VERSION;
    ev->time = bpf_ktime_get_boot_ns();
    ev->sk = sk;
    ev->pid = pid;
    ev->fd = fd;
    ev->owner_start = start;
    return ev;
}

// iormesh_read_sk_tuple fills ev's tuple from the socket itself (the accept
// snapshot). skc_num is the local port in host order, skc_dport the remote
// one in network order.
static __always_inline void iormesh_read_sk_tuple(struct tcp_state_event *ev, struct sock *sk) {
    ev->family = BPF_CORE_READ(sk, __sk_common.skc_family);
    ev->sport = BPF_CORE_READ(sk, __sk_common.skc_num);
    ev->dport = bpf_ntohs(BPF_CORE_READ(sk, __sk_common.skc_dport));
    if (ev->family == IORMESH_AF_INET6) {
        bpf_core_read(ev->saddr, TCP_ADDR_LEN, &sk->__sk_common.skc_v6_rcv_saddr);
        bpf_core_read(ev->daddr, TCP_ADDR_LEN, &sk->__sk_common.skc_v6_daddr);
        return;
    }
    bpf_core_read(ev->saddr, 4, &sk->__sk_common.skc_rcv_saddr);
    bpf_core_read(ev->daddr, 4, &sk->__sk_common.skc_daddr);
}

// IORMESH_SEQ_TRIES bounds the accept snapshot's reads of the four
// tcp_sock fields (iormesh_read_tcp_seq_stable).
#define IORMESH_SEQ_TRIES 3

// iormesh_tcp_seq is one read of the four tcp_sock fields the merge
// rebuilds the ISN pair from (M4, decision #26).
struct iormesh_tcp_seq {
    __u32 snd_una;
    __u32 rcv_nxt;
    __u64 bytes_acked;
    __u64 bytes_received;
};

// iormesh_read_tcp_seq_once reads the four fields of sk. sk is a TCP
// socket at every call site (the tracepoint checks the protocol, the
// accept exit iormesh_sock_is_tcp), so the cast to struct tcp_sock is
// sound. Probe reads, like the rest of this file: a plain raw tracepoint's
// argument is no trusted BTF pointer. Four reads per tcp_state record, a few
// records per connection - negligible next to the syscall handlers.
// bytes_acked and bytes_received exist since Linux 4.1/4.2, older than any
// kernel the tracer's other CO-RE reads accept.
static __always_inline void iormesh_read_tcp_seq_once(struct iormesh_tcp_seq *seq, struct sock *sk) {
    struct tcp_sock *tp = (struct tcp_sock *)sk;

    seq->snd_una = BPF_CORE_READ(tp, snd_una);
    seq->rcv_nxt = BPF_CORE_READ(tp, rcv_nxt);
    seq->bytes_acked = BPF_CORE_READ(tp, bytes_acked);
    seq->bytes_received = BPF_CORE_READ(tp, bytes_received);
}

// iormesh_put_tcp_seq copies one read into the record.
static __always_inline void iormesh_put_tcp_seq(struct tcp_state_event *ev,
                                                const struct iormesh_tcp_seq *seq) {
    ev->snd_una = seq->snd_una;
    ev->rcv_nxt = seq->rcv_nxt;
    ev->bytes_acked = seq->bytes_acked;
    ev->bytes_received = seq->bytes_received;
}

// iormesh_read_tcp_seq fills ev's four fields with one read: for the
// state-change records, whose tcp_set_state runs with the socket locked,
// so no update of the four can interleave with the read; and for the final
// snapshot, which reads unlocked but needs no consistent four
// (iormesh_sock_final).
static __always_inline void iormesh_read_tcp_seq(struct tcp_state_event *ev, struct sock *sk) {
    struct iormesh_tcp_seq seq;

    iormesh_read_tcp_seq_once(&seq, sk);
    iormesh_put_tcp_seq(ev, &seq);
}

// iormesh_read_tcp_seq_stable fills ev's four fields for the accept
// snapshot, which reads a socket nobody locks: inet_accept released the
// child, and softirq on another CPU may be processing the client's first
// segment - tcp_rcv_nxt_update adds to bytes_received, then sets rcv_nxt
// (tcp_snd_una_update likewise for bytes_acked and snd_una), so one read
// can pair an old value with a new counter and rebuild a key off by the
// segment's length. It re-reads, up to IORMESH_SEQ_TRIES times, until two
// consecutive reads agree; if none do it marks the record TCP_SEQ_TORN
// and leaves the four zero (types.h). Two agreeing reads can still both
// fall inside one slow update - the residual race the merge covers by
// preferring state-change records (internal/federate/half.go).
static __always_inline void iormesh_read_tcp_seq_stable(struct tcp_state_event *ev, struct sock *sk) {
    struct iormesh_tcp_seq prev, cur;

    iormesh_read_tcp_seq_once(&prev, sk);
#pragma unroll
    for (int i = 1; i < IORMESH_SEQ_TRIES; i++) {
        iormesh_read_tcp_seq_once(&cur, sk);
        if (cur.snd_una == prev.snd_una && cur.rcv_nxt == prev.rcv_nxt &&
            cur.bytes_acked == prev.bytes_acked && cur.bytes_received == prev.bytes_received) {
            iormesh_put_tcp_seq(ev, &cur);
            return;
        }
        prev = cur;
    }
    ev->seq_status = TCP_SEQ_TORN;
}

// iormesh_sock_state returns sk's TCP state (TCP_ESTABLISHED ... ).
static __always_inline int iormesh_sock_state(struct sock *sk) {
    return BPF_CORE_READ(sk, __sk_common.skc_state);
}

// iormesh_sock_on_connect is the connect-enter hook (generated handler,
// internal/generate/sockowner.go). Registering before the call, not after,
// is what makes the CLOSE -> SYN_SENT transition inside connect and the
// later SYN_SENT -> ESTABLISHED in softirq visible at all. The socket is
// also parked for the exit hook, by tid.
static __always_inline void iormesh_sock_on_connect(__u32 pid, __u32 tid, __s32 fd) {
    __u64 ino = 0;
    struct sock *sk = iormesh_tcp_sock_of_fd(fd, &ino);
    __u64 key = (__u64)sk;

    if (!sk)
        return;
    iormesh_sock_register(sk, pid, fd, ino, iormesh_current_start());
    bpf_map_update_elem(&connect_sock_map, &tid, &key, BPF_ANY);
}

// iormesh_sock_on_connect_exit is the connect-exit hook. A connect that
// fails before tcp_v4_connect/tcp_v6_connect set SYN_SENT (ENETUNREACH,
// EINVAL, EAFNOSUPPORT, a cgroup BPF EACCES, ...) leaves the socket in
// TCP_CLOSE with no transition at all, and its later close() is silent too
// (__tcp_close goes straight to the orphan path when the state is already
// TCP_CLOSE). Nothing would ever unregister it, so the exit does: a socket
// still in TCP_CLOSE here is dropped. Every other outcome keeps the entry -
// EINPROGRESS and EALREADY leave SYN_SENT, success ESTABLISHED, and a
// refused connect already unregistered itself through its SYN_SENT ->
// CLOSE transition (the delete here is then a harmless miss).
static __always_inline void iormesh_sock_on_connect_exit(__u32 tid) {
    __u64 *parked = bpf_map_lookup_elem(&connect_sock_map, &tid);
    __u64 key;

    if (!parked)
        return;
    key = *parked;
    bpf_map_delete_elem(&connect_sock_map, &tid);
    if (iormesh_sock_state((struct sock *)key) == TCP_CLOSE)
        bpf_map_delete_elem(&sock_owner_map, &key);
}

// iormesh_sock_on_accept is the accept/accept4-exit hook: ret is the new
// descriptor. It emits the accepted socket's snapshot and registers the
// socket - unless it is already TCP_CLOSE (the peer reset it while it sat
// in the accept queue): such a socket never transitions again, so its entry
// could only outlive it.
static __always_inline void iormesh_sock_on_accept(__u32 pid, __s64 ret) {
    struct tcp_state_event *ev;
    struct sock *sk;
    __u64 ino = 0, start;
    int state;

    if (ret < 0 || ret > 0x7fffffff)
        return;
    sk = iormesh_tcp_sock_of_fd((__s32)ret, &ino);
    if (!sk)
        return;
    state = iormesh_sock_state(sk);
    start = iormesh_current_start();
    // Reserved - and so timestamped - before the socket is registered:
    // every state-change record of it is then later than its snapshot,
    // which is how the merge tells the snapshot apart (half.go).
    ev = iormesh_reserve_tcp_state((__u64)sk, pid, (__s32)ret, start);
    if (state != TCP_CLOSE)
        iormesh_sock_register(sk, pid, (__s32)ret, ino, start);
    if (!ev)
        return;
    ev->oldstate = TCP_STATE_SNAPSHOT;
    ev->newstate = state;
    ev->netns = iormesh_sock_netns(sk);
    iormesh_read_sk_tuple(ev, sk);
    iormesh_read_tcp_seq_stable(ev, sk);
    bpf_ringbuf_submit(ev, 0);
}

// iormesh_read_inet_tuple fills ev's tuple for a state change, from the
// fields the tracepoint's own record is assigned from
// (include/trace/events/sock.h, the same in upstream 5.14, el9's base and
// 7.3), so the record says what it said while the handler read that
// record (before decision #71): the ports from inet_sport and inet_dport
// (skc_dport), in host order, the IPv4 addresses from inet_saddr and
// inet_daddr (skc_daddr), the IPv6 ones from sk_v6_rcv_saddr and
// sk_v6_daddr.
//
// Not iormesh_read_sk_tuple: that one reads the local port from skc_num,
// which tcp_set_state has cleared when the tracepoint reports TCP_CLOSE
// (inet_put_port, before inet_sk_state_store), so a CLOSE record would
// name port 0: seen at both ends, el9 and 7.3 (TestSockLoopbackConnectTuple
// checks the CLOSE records' ports). inet_sport keeps the port.
static __always_inline void iormesh_read_inet_tuple(struct tcp_state_event *ev, struct sock *sk) {
    struct inet_sock *inet = (struct inet_sock *)sk;

    ev->family = BPF_CORE_READ(sk, __sk_common.skc_family);
    ev->sport = bpf_ntohs(BPF_CORE_READ(inet, inet_sport));
    ev->dport = bpf_ntohs(BPF_CORE_READ(sk, __sk_common.skc_dport));
    if (ev->family == IORMESH_AF_INET6) {
        bpf_core_read(ev->saddr, TCP_ADDR_LEN, &sk->__sk_common.skc_v6_rcv_saddr);
        bpf_core_read(ev->daddr, TCP_ADDR_LEN, &sk->__sk_common.skc_v6_daddr);
        return;
    }
    bpf_core_read(ev->saddr, 4, &inet->inet_saddr);
    bpf_core_read(ev->daddr, 4, &sk->__sk_common.skc_daddr);
}

// iormesh_sock_owner_stale reports whether owner, sk's sock_owner_map
// entry, belongs to an earlier life of the struct sock at that address: one
// whose forgetting TCP_CLOSE run the kernel skipped (sock_owner_map), after
// which the slab handed the address to a new socket. Two proofs, each
// enough on its own:
//
//   - A transition out of TCP_LISTEN or TCP_CLOSE starts a new life. A
//     socket leaves TCP_CLOSE by connect (CLOSE -> SYN_SENT) or listen
//     (CLOSE -> LISTEN), and an accepted child is born LISTEN -> SYN_RECV
//     (inet_csk_clone_lock copies the listener's state). The only such
//     transition a live entry can see is the CLOSE -> SYN_SENT inside the
//     very connect that registered it, and that connect parked sk under
//     its tid in connect_sock_map - the transition runs in the connecting
//     task's context, so the tid is looked up as filter() stored it: in
//     the tracer's PID namespace (iormesh_current_pid_tgid; pod mode, M7),
//     not the host tid. Children are registered only after accept()
//     returns. A listener is registered only by a connect() on it, which
//     fails with EISCONN and leaves it LISTEN; its one later transition,
//     LISTEN -> CLOSE, ends it, so dropping that record and the entry
//     loses nothing. Every other such transition means the entry is
//     stale.
//   - The socket file's inode number is the generation (struct sock_owner).
//     While the socket has a file (sk_socket is set from socket() or
//     accept() until close() orphans it) its inode must be the registered
//     one; a kernel socket without a file never is. An orphaned socket
//     (sk_socket NULL: the FIN_WAIT2/LAST_ACK -> CLOSE tail after close(),
//     or a child not yet accepted) cannot be checked this way and is
//     believed - the first proof covers the next life's start.
//
// Accepted residual risk: two skipped runs in a row on one address - the
// old life's CLOSE, then the new child's LISTEN -> SYN_RECV - leave the
// stale entry in place for the child's SYN_RECV -> ESTABLISHED, which runs
// before accept() gives the child a file, so neither proof catches it and
// that one record goes out under the old owner (accept() then re-registers
// the child, or its next transition with a file drops the entry). The
// correlator's userspace backstop (internal/correlate, sockTable.observe)
// starts a new socket when a record's tuple contradicts the socket's —
// both complete: addresses specified and ports set — so that record and
// the accepted child's later ones get a conn of their own, the stale
// record naming no process; it also catches the lone lost CLOSE whose
// next child at the address the tracer registers by its accept, and, like
// the first proof above, treats a transition out of CLOSE or LISTEN as a
// new life (task qf4).
//
// The reads are probe reads: sk_socket may be cleared by close() on another
// CPU meanwhile, which at worst makes one record unverifiable.
static __always_inline int iormesh_sock_owner_stale(int oldstate, const struct sock_owner *owner,
                                                    __u64 sk) {
    struct socket *sock;

    if (oldstate == TCP_LISTEN)
        return 1;
    if (oldstate == TCP_CLOSE) {
        __u32 tid = (__u32)iormesh_current_pid_tgid();
        __u64 *parked = bpf_map_lookup_elem(&connect_sock_map, &tid);

        if (!parked || *parked != sk)
            return 1;
    }
    sock = BPF_CORE_READ((struct sock *)sk, sk_socket);
    if (!sock)
        return 0;
    return BPF_CORE_READ(sock, file, f_inode, i_ino) != owner->ino;
}

// iormesh_sock_state_args are the raw tracepoint's arguments,
// TP_PROTO(const struct sock *sk, const int oldstate, const int newstate),
// each in a 64-bit slot (the same in upstream 5.14, el9's base and 7.3).
struct iormesh_sock_state_args {
    struct sock *sk;
    __u64 oldstate;
    __u64 newstate;
};

// handle_inet_sock_set_state reports a state change of a registered socket.
// No filter() and no current task here (see the top of this file): scope and
// attribution come from sock_owner_map alone, after the entry has been
// checked to belong to this life of the socket (iormesh_sock_owner_stale) -
// a stale one is dropped, and with it the record, which is another
// process's socket or one the tracer never registered. The start is from
// the same copy of the entry, or 0 (iormesh_owner_read).
//
// A raw tracepoint program (decision #71), where it was a classic one. The
// kernel runs a classic tracepoint program through trace_call_bpf, which
// runs none while bpf_prog_active is raised on the CPU: by a classic
// tracepoint or kprobe program, or a bpf() map element call. A state
// change in softirq fires on top of whatever the CPU was doing, so those
// runs were lost: a session alone on an otherwise idle host lost some
// (decisions #67 and #71 have the figures; which holder a run met was not
// measured), and beside a thread that holds the counter in map calls
// nearly every record of a connection
// (TestSockStateKeptBesideGuardHolder). A raw tracepoint program is run
// by __bpf_trace_run, which does not look at that counter.
//
// What it gives up is that no other program of the session was ever
// running underneath a run. Now a run in softirq can sit on top of a
// syscall handler, of another raw program, or of this program's own run in
// process context (a connect or close on that CPU). That is safe for
// these reasons:
//   - the maps it shares with them (sock_owner_map, connect_sock_map,
//     event_map) are changed by helper calls only, each of which is atomic
//     against an interrupt (the bucket and LRU locks and the ring buffer's
//     are taken with interrupts off), and the handlers' sequences of
//     calls already have to hold against a run on another CPU, which can
//     come between any two of them as well;
//   - it has no per-CPU state except the drop counter, whose add is one
//     atomic instruction (ior_count_ringbuf_drop, filter.c); it does not
//     touch ns_ids_cache (iormesh_current_pid_tgid is the uncached walk)
//     and keeps nothing between two calls but its stack;
//   - one socket's changes never nest: tcp_set_state runs with the socket
//     locked.
// The arguments are read as plain loads at offsets 0, 8 and 16, like
// handle_task_rename's (exec.c), and the socket by probe reads.
//
// It can still be skipped, by the guard a raw tracepoint program has of
// its own in el9's kernel and current ones (prog->active, per program and
// CPU; upstream 5.14 has none and runs the nested run): a change in
// softirq on top of this program's own run on that CPU, and on a kernel
// that can preempt a run (7.3 runs tracepoints preemptibly, with only
// migration off) every change on that CPU until a preempted run goes on.
// Those are counted as this program's recursion_misses, as before
// (internal/bpf progmiss.go).
SEC("raw_tracepoint/inet_sock_set_state")
int handle_inet_sock_set_state(void *ctx) {
    struct iormesh_sock_state_args *args = ctx;
    struct sock *skp = args->sk;
    int oldstate = (int)args->oldstate;
    int newstate = (int)args->newstate;
    __u64 sk = (__u64)skp;
    struct sock_owner *entry, owner;
    struct tcp_state_event *ev;

    // The lookup first: nearly every socket on a host is nobody's here,
    // and a miss costs one helper call where the protocol costs two probe
    // reads. Other protocols fire this tracepoint too (SCTP, MPTCP);
    // their sockets are never registered, but one can sit at the address
    // of a stale entry.
    entry = bpf_map_lookup_elem(&sock_owner_map, &sk);
    if (!entry)
        return 0;
    if (!iormesh_sock_is_tcp(skp))
        return 0;
    iormesh_owner_read(&owner, entry, sk);
    if (iormesh_sock_owner_stale(oldstate, &owner, sk)) {
        bpf_map_delete_elem(&sock_owner_map, &sk);
        return 0;
    }
    ev = iormesh_reserve_tcp_state(sk, owner.pid, owner.fd, owner.start);
    if (ev) {
        ev->oldstate = oldstate;
        ev->newstate = newstate;
        ev->netns = iormesh_sock_netns(skp);
        iormesh_read_inet_tuple(ev, skp);
        // The tracepoint fires from tcp_set_state before the new state is
        // stored, but after the segment that caused it was processed: at
        // SYN_SENT -> ESTABLISHED the SYN-ACK already set rcv_nxt and
        // advanced snd_una/bytes_acked (S2 read them at this very point).
        // The socket is locked there, so one read is consistent.
        iormesh_read_tcp_seq(ev, skp);
        bpf_ringbuf_submit(ev, 0);
    }
    // TCP_CLOSE is final for this struct sock; its address may be reused by
    // the next socket, which must not inherit this owner.
    if (newstate == TCP_CLOSE)
        bpf_map_delete_elem(&sock_owner_map, &sk);
    return 0;
}

// sock_final_map is iormesh_sock_final's output slot: one record, read by
// userspace after each run (internal/bpf/finalsock.go). A map, not the
// ring buffer: the session is ending, nobody drains the ring any more,
// and a run whose record does not fit there would be lost.
struct {
    __uint(type, BPF_MAP_TYPE_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, struct tcp_state_event);
} sock_final_map SEC(".maps");

// iormesh_sock_final writes the final snapshot of one registered socket
// into sock_final_map and returns 1, or returns 0 when there is none to
// take (task sf4). It is never attached: at the end of a session userspace
// walks sock_owner_map and runs it once per entry through
// BPF_PROG_TEST_RUN, with the struct sock address as the raw tracepoint's
// first argument (internal/bpf/finalsock.go). Linux 5.10 added test runs
// of raw tracepoint programs; el9's 5.14 has them. Walking the owners
// instead of the kernel's socket tables (a bpf_iter over tcp, or
// INET_DIAG) is what reaches sockets in every network namespace - a
// pod's included - and only the traced ones.
//
// Why at all: the merge pairs a send and a receive by sequence offset mod
// 2^32, and its counter proof needs a counter record of each end taken
// after the message (internal/federate/clockproof.go). A socket closed
// during the session has its CLOSE record, taken after every call on it;
// one still open at the end had none after its last state change, and
// its messages fell back on the stream check, which trusts the trace to
// hold every byte. This record is that last counter reading.
//
// The entry may be stale - its TCP_CLOSE run lost and the address reused
// (sock_owner_map) - so the socket's file must still carry the registered
// inode, as iormesh_sock_owner_stale checks; an orphaned socket (closed,
// still finishing its FIN exchange) has no file and is believed, like a
// state change of it would be. A socket in TCP_CLOSE is skipped: it
// reported its last state already, or its run was lost and the address
// now holds a socket nobody owns. The socket is not locked here, but the
// four fields are read once (iormesh_read_tcp_seq), not re-read like the
// accept snapshot's: each counter is one aligned load of a value that only
// grows, so it proves what it proves torn or not, and a torn read would
// only drop the record's say - the merge uses a final snapshot's counters
// only when its fields rebuild the connection's key (internal/federate,
// counterRec), which a torn read fails. The timestamp is taken before
// the read: the counters hold at least what they held then.
SEC("raw_tp")
int iormesh_sock_final(struct bpf_raw_tracepoint_args *ctx) {
    __u64 key = ctx->args[0];
    struct sock *sk = (struct sock *)key;
    struct sock_owner *entry, owner;
    struct tcp_state_event *ev;
    struct socket *sock;
    __u32 zero = 0;
    int state;

    ev = bpf_map_lookup_elem(&sock_final_map, &zero);
    entry = bpf_map_lookup_elem(&sock_owner_map, &key);
    if (!ev || !entry || !iormesh_sock_is_tcp(sk))
        return 0;
    iormesh_owner_read(&owner, entry, key);
    state = iormesh_sock_state(sk);
    if (state == TCP_CLOSE)
        return 0;
    sock = BPF_CORE_READ(sk, sk_socket);
    if (sock && BPF_CORE_READ(sock, file, f_inode, i_ino) != owner.ino)
        return 0;
    __builtin_memset(ev, 0, sizeof(*ev));
    ev->event_type = TCP_STATE_EVENT;
    ev->schema_version = TCP_STATE_EVENT_SCHEMA_VERSION;
    ev->time = bpf_ktime_get_boot_ns();
    ev->sk = key;
    ev->pid = owner.pid;
    ev->fd = owner.fd;
    ev->owner_start = owner.start;
    ev->oldstate = TCP_STATE_FINAL;
    ev->newstate = state;
    iormesh_read_sk_tuple(ev, sk);
    iormesh_read_tcp_seq(ev, sk);
    return 1;
}

// The session-start seeding (decision #35, task cm4). A socket a target
// opened before the session gave no connect or accept to register it, so
// none of its records reached the trace and its reads and writes named no
// connection: a pooled or keep-alive client was invisible until it
// reconnected. Userspace runs the two iterators below once each, in order,
// right after the probes attached and again whenever it adopts a process
// that was already running (internal/bpf/seedsock.go): each run opens a
// new iterator instance and reads it to the end. The program's one link
// is attached at the first run and kept until the tracer closes (task
// vt4): an iterator link is no hook, it runs nothing until a reader is
// opened from it. A task-file iterator (Linux 5.8;
// el9's 5.14 has it) visits every open file of every process the tracer's
// PID namespace shows, in the kernel, with the struct file in hand - the
// struct sock address sock_owner_map is keyed by is what neither /proc nor
// sock_diag ever shows.

// struct iormesh_iter_task_file mirrors the kernel's iterator context
// struct bpf_iter__task_file: meta, task and file are 8-byte pointer slots
// (__bpf_md_ptr), fd a u32 in between. Declared here, not taken from
// vmlinux.h, whose structs carry preserve_access_index: the context is a
// fixed ABI, and a CO-RE relocation against it would need a type the
// trimmed el9 BTF of internal/btf_root_test.go does not hold. The context
// is copied with one probe read, so task and file are plain scalars:
// handed on as the verifier's BTF pointers they could not reach a global
// function such as iormesh_ns_ids (pidns.c), which takes scalars only.
struct iormesh_iter_task_file {
    __u64 meta;
    __u64 task;
    __u32 fd;
    __u64 file;
};

// struct iormesh_listen_key is a listening TCP or MPTCP socket's local
// address (IPv4 in the first 4 bytes, zeroes after; all zero for the
// wildcard of either family) and port.
struct iormesh_listen_key {
    __u8 addr[TCP_ADDR_LEN];
    __u32 port;
};

// seed_listen_map is the first iterator's output, the second's input: the
// local address and port of every listening TCP or MPTCP socket.
// Userspace empties it before each seeding, so a listener closed since
// the last one leaves nothing behind. A full map loses only listeners -
// their accepted sockets then read as client ends (iormesh_seed_role).
struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 16384);
    __type(key, struct iormesh_listen_key);
    __type(value, __u8);
} seed_listen_map SEC(".maps");

// iormesh_listen_key_of fills k with sk's local address and port.
static __always_inline void iormesh_listen_key_of(struct iormesh_listen_key *k, struct sock *sk) {
    k->port = BPF_CORE_READ(sk, __sk_common.skc_num);
    if (BPF_CORE_READ(sk, __sk_common.skc_family) == IORMESH_AF_INET6) {
        bpf_core_read(k->addr, TCP_ADDR_LEN, &sk->__sk_common.skc_v6_rcv_saddr);
        return;
    }
    bpf_core_read(k->addr, 4, &sk->__sk_common.skc_rcv_saddr);
}

// iormesh_iter_copy copies the iterator's context into *it and reports
// whether it names a task and a file (the last call of an iteration names
// neither).
static __always_inline int iormesh_iter_copy(struct iormesh_iter_task_file *it, void *ctx) {
    if (bpf_probe_read_kernel(it, sizeof(*it), ctx))
        return 0;
    return it->task && it->file;
}

// iormesh_seed_listen is the first iterator: it notes every listening TCP
// or MPTCP socket in seed_listen_map, whichever process holds it - a
// server's listener is often its supervisor's, which need not be a target.
// An MPTCP listener (Go's default) is a socket of protocol IPPROTO_MPTCP
// with its own local address and port, and a plain TCP client that falls
// back is accepted as a TCP socket - so its accepted end finds the
// listener here and reads as a server end (task dq4).
SEC("iter/task_file")
int iormesh_seed_listen(void *ctx) {
    struct iormesh_iter_task_file it;
    struct iormesh_listen_key k = {};
    struct sock *sk;
    __u64 ino = 0;
    __u8 one = 1;

    if (!iormesh_iter_copy(&it, ctx))
        return 0;
    sk = iormesh_stream_sock_of_file((struct file *)it.file, &ino);
    if (!sk || !(iormesh_sock_is_tcp(sk) || iormesh_sock_has_proto(sk, IPPROTO_MPTCP)) ||
        iormesh_sock_state(sk) != TCP_LISTEN)
        return 0;
    iormesh_listen_key_of(&k, sk);
    bpf_map_update_elem(&seed_listen_map, &k, &one, BPF_ANY);
    return 0;
}

// iormesh_seed_role is the role marker of an initial snapshot of sk, in
// state. The kernel keeps no "accepted" mark on an established socket, and
// the merge's key needs the role (internal/federate, keyFrom), so: a
// socket still in SYN_SENT is connecting, one in SYN_RECV (a fast-open
// child accepted before its handshake completed) was accepted, and any
// other is a server end when a listener holds its local port - on its own
// address or the wildcard - and a client end otherwise. That is how
// ss-based tools tell; a client whose local port a listener of another
// network namespace holds, or which bound a listening port on purpose,
// reads as a server - its key then misses by one and the merge leaves it
// unfused, never fused wrongly (decision #35).
static __always_inline __s32 iormesh_seed_role(struct sock *sk, int state) {
    struct iormesh_listen_key k = {};

    if (state == TCP_SYN_SENT)
        return TCP_STATE_INITIAL_CLIENT;
    if (state == TCP_SYN_RECV || state == TCP_NEW_SYN_RECV)
        return TCP_STATE_INITIAL_SERVER;
    iormesh_listen_key_of(&k, sk);
    if (bpf_map_lookup_elem(&seed_listen_map, &k))
        return TCP_STATE_INITIAL_SERVER;
    __builtin_memset(k.addr, 0, sizeof(k.addr));
    if (bpf_map_lookup_elem(&seed_listen_map, &k))
        return TCP_STATE_INITIAL_SERVER;
    return TCP_STATE_INITIAL_CLIENT;
}

// IORMESH_EEXIST is EEXIST, which vmlinux.h does not define: the answer of
// a BPF_NOEXIST update to a key that is there.
#define IORMESH_EEXIST 17

// What iormesh_seed_register did with a socket.
#define IORMESH_SEED_KEPT 0
#define IORMESH_SEED_NEW 1
#define IORMESH_SEED_FAILED 2

// iormesh_seed_register registers sk to pid's descriptor fd, with that
// process's start, as a connect would, and reports what it did. A socket
// registered already - by an earlier seeding, or by a connect or accept
// that ran first, also one on another CPU between the lookup and the
// update, whose BPF_NOEXIST update then answers -EEXIST - keeps its entry,
// start included, and is not seeded again (IORMESH_SEED_KEPT). The other
// order is possible too: an accept whose exit runs after the walk seeded
// its socket emits its accept snapshot all the same, a second snapshot of
// one socket, which the correlator binds to the same fd and role - harmless.
// An entry of another inode is an earlier life's whose TCP_CLOSE run was
// lost (sock_owner_map): it is dropped first. Any other failed update
// (IORMESH_SEED_FAILED: the LRU found no element to take, -ENOMEM, or the
// root test's full plain hash, -E2BIG) leaves the socket unregistered and
// with no snapshot - a lost record (task 3s4).
static __always_inline int
iormesh_seed_register(struct sock *sk, __u32 pid, __s32 fd, __u64 ino, __u64 start) {
    __u64 key = (__u64)sk;
    struct sock_owner owner = {.pid = pid, .fd = fd, .ino = ino, .start = start,
                               .check = iormesh_owner_check(key, pid, start)};
    struct sock_owner *old = bpf_map_lookup_elem(&sock_owner_map, &key);
    long err;

    if (old && old->ino == ino)
        return IORMESH_SEED_KEPT;
    if (old)
        bpf_map_delete_elem(&sock_owner_map, &key);
    err = bpf_map_update_elem(&sock_owner_map, &key, &owner, BPF_NOEXIST);
    if (!err)
        return IORMESH_SEED_NEW;
    return err == -IORMESH_EEXIST ? IORMESH_SEED_KEPT : IORMESH_SEED_FAILED;
}

// iormesh_seed_sock is the second iterator: every TCP socket of a traced
// target, other than a listener or one already closed, that nothing
// registered yet is registered to the descriptor the walk found it at and
// reported in an initial snapshot (types.h, struct tcp_state_event): its
// role marker, state, tuple and the four tcp_sock fields. The fields are
// read like the accept snapshot's - the socket is not locked, so they are
// re-read until two reads agree, else the record is TCP_SEQ_TORN - and the
// record is reserved, so timestamped, before the socket is registered:
// every state change of it is then later than its snapshot. The tracer's
// own process is never a target (filter.c, IOR_PID_FILTER), and a task
// outside the tracer's PID namespace has pid 0 (pidns.c), so a pod's
// tracer seeds its pod's processes only. A process taken on is activated
// first (activate.c, decision #51), so its activation record comes before
// the snapshot. A socket whose registration failed gives no snapshot, and
// that lost record is counted like a full ring's (ringbuf_drop_map, the
// session's "lost records"; task 3s4): its later records are lost too,
// uncounted, as nothing names its owner.
SEC("iter/task_file")
int iormesh_seed_sock(void *ctx) {
    struct iormesh_iter_task_file it;
    struct tcp_state_event *ev;
    struct sock *sk;
    __u64 ino = 0, start;
    __u32 pid;
    int state, seeded;

    if (!iormesh_iter_copy(&it, ctx))
        return 0;
    pid = iormesh_task_tgid((struct task_struct *)it.task);
    if (!pid || pid == IOR_PID_FILTER || !iormesh_gate_task(pid, (struct task_struct *)it.task))
        return 0;
    sk = iormesh_tcp_sock_of_file((struct file *)it.file, &ino);
    if (!sk)
        return 0;
    state = iormesh_sock_state(sk);
    if (state == TCP_CLOSE || state == TCP_LISTEN)
        return 0;
    // pid's own start: both are of the task the walk visits.
    start = iormesh_seed_start((struct task_struct *)it.task);
    ev = iormesh_reserve_tcp_state((__u64)sk, pid, (__s32)it.fd, start);
    seeded = iormesh_seed_register(sk, pid, (__s32)it.fd, ino, start);
    // A failed reserve counted its drop: the snapshot is the one record
    // lost, whether the socket registered or not.
    if (!ev)
        return 0;
    if (seeded != IORMESH_SEED_NEW) {
        if (seeded == IORMESH_SEED_FAILED)
            ior_count_ringbuf_drop();
        bpf_ringbuf_discard(ev, 0);
        return 0;
    }
    ev->oldstate = iormesh_seed_role(sk, state);
    ev->newstate = state;
    iormesh_read_sk_tuple(ev, sk);
    iormesh_read_tcp_seq_stable(ev, sk);
    bpf_ringbuf_submit(ev, 0);
    return 0;
}
