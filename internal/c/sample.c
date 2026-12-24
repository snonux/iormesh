//+build ignore

// Sampling of plain data calls (iormesh, decision #86; docs/sampling.md).
// Included by iormesh.bpf.c after rwagg.c, sock.c and sockaddr.c, whose owed
// enter, walk and constants it uses, and ahead of exec.c, userop.c and the
// generated handlers, which call the hooks below
// (internal/generate/sampling.go).
//
// The tracer's cost is per ring record (decision #25), and on a busy host
// nearly every record is a plain read or write. So this file sheds those,
// and only those. Everything that says what is connected to what - open,
// close, connect, accept, exec, fork, TCP state - is always sent: the map
// is never sampled, only the traffic on it.
//
// A call that is not sent is held at its enter, by an entry in
// syscall_enter_state_map whose emit_event is IORMESH_EMIT_HELD (the
// descriptor filter's way, fdfilter.c), and settled at its exit: added to
// the sums of its (process, descriptor, syscall) in sample_sum_map, or, if
// it failed or was slow and the run keeps those, sent after all with its
// owed enter. The sums leave as rw_aggregate_event records with reserved set
// to IORMESH_SAMPLE_SUMMARY, the record rwagg.c sends for a hot loop: the
// count, bytes and latency in them are totals, not estimates.
//
// Which calls are held:
//   - the ring is filling (more than brake_bytes unread): all of them, the
//     brake. It works within microseconds, before any record is lost, and
//     needs nothing from userspace, which is behind just then;
//   - a port the user named: never held, or always;
//   - TCP and AF_UNIX stream sockets: by connection and time slot, so that a
//     connection is either seen call by call for a whole slot or summed for
//     it, and both ends of it decide alike, on two hosts as well
//     (iormesh_sample_conn_hash). The slot moves on, so a pooled connection
//     that lives for days is seen in its turn;
//   - anything that is no socket: call by call, at random;
//   - datagram and other sockets: never, as each datagram's address is a
//     record of its own (sockaddr.c).
//
// Fail open: a call whose descriptor cannot be judged, whose verdict cannot
// be written or whose sum finds no room is sent like any other. The residue
// of a skipped exit program is fdfilter.c's ("A stale verdict").
//
// Flush points. A sum must not span a change of its descriptor, or userspace
// cannot say which file or connection its calls were on (correlate,
// aggregate.go). So close, and dup2 and dup3 onto the number, send the
// descriptor's sums ahead of their own record; exec and the process's end
// send all of the process's. In between a slot is sent once it spans
// IORMESH_SAMPLE_SPAN_NS, by the call that finds it so, or by userspace's
// sweep if no call comes (IORMESH_OP_SAMPLE_SWEEP). At the session's end
// rw_agg_stop freezes these sums with rwagg.c's, and userspace reads them.
//
// Several CPUs may add to one slot at once, and a flush takes the fields one
// by one: a call that lands in between may have its bytes in one record and
// its count in the next. No call is lost or counted twice.

// What userspace's flags word means (struct iormesh_sample_ctl).
#define IORMESH_SAMPLE_F_ERRORS 1 // a held call that failed is sent
#define IORMESH_SAMPLE_F_PORTS 2  // sample_port_map has entries

#define IORMESH_SAMPLE_PORT_ALWAYS 1
#define IORMESH_SAMPLE_PORT_NEVER 2

// IORMESH_SAMPLE_SUMMARY in an rw_aggregate_event's reserved field: sums of
// this file. rwagg.c's records have 0 there.
#define IORMESH_SAMPLE_SUMMARY 1

// IORMESH_SAMPLE_SLOT_NS is the time slot of the connection verdict. Both
// hosts of a connection must use the same, so it is a constant.
#define IORMESH_SAMPLE_SLOT_NS 10000000000ULL
#define IORMESH_SAMPLE_SPAN_NS 5000000000ULL
// IORMESH_SAMPLE_PID_FDS bounds the descriptors a process's end looks at; a
// higher one's sums are left to the sweep.
#define IORMESH_SAMPLE_PID_FDS 1024

#define IORMESH_EAGAIN 11
// Receive flags under which a call does not move the stream's data: such a
// call is always sent, or its bytes would be summed as data.
#define IORMESH_SAMPLE_MSG_ODD (0x1 | 0x2 | 0x2000) // OOB, PEEK, ERRQUEUE

static __always_inline void iormesh_sample_count(__u32 what) {
    __u64 *n = bpf_map_lookup_elem(&sample_stat_map, &what);

    if (n)
        __sync_fetch_and_add(n, 1);
}

static __always_inline struct iormesh_sample_ctl *iormesh_sample_control(void) {
    __u32 key = 0;

    return bpf_map_lookup_elem(&sample_ctl_map, &key);
}

static __always_inline int iormesh_sample_is_armed(void) {
    __u32 key = 0;
    __u32 *armed = bpf_map_lookup_elem(&sample_armed_map, &key);

    return armed && *(volatile __u32 *)armed;
}

static __always_inline void iormesh_sample_arm(void) {
    __u32 key = 0;
    __u32 *armed = bpf_map_lookup_elem(&sample_armed_map, &key);

    if (armed && !*(volatile __u32 *)armed)
        *(volatile __u32 *)armed = 1;
}

static __always_inline int iormesh_sample_braked(struct iormesh_sample_ctl *ctl) {
    return bpf_ringbuf_query(&event_map, BPF_RB_AVAIL_DATA) > ctl->brake_bytes;
}

// iormesh_sample_mix is splitmix64's finalizer.
static __always_inline __u64 iormesh_sample_mix(__u64 x) {
    x ^= x >> 30;
    x *= 0xbf58476d1ce4e5b9ULL;
    x ^= x >> 27;
    x *= 0x94d049bb133111ebULL;
    return x ^ (x >> 31);
}

// iormesh_sample_conn_id names a connection the same way at both of its
// ends. TCP: the two initial sequence numbers, which each end can compute
// from its own counters and which no NAT in between is likely to change,
// unlike the addresses. Their low halves are dropped: an accepting socket
// starts counting its own one later than a connecting one, and the few
// counters read here are not one atomic snapshot. AF_UNIX: the two socks.
static __always_inline __u64 iormesh_sample_conn_id(struct sock *sk, int tcp) {
    __u64 a, b;

    if (tcp) {
        struct tcp_sock *tp = (struct tcp_sock *)sk;

        a = (__u32)(BPF_CORE_READ(tp, snd_una) - (__u32)BPF_CORE_READ(tp, bytes_acked)) >> 16;
        b = (__u32)(BPF_CORE_READ(tp, rcv_nxt) - (__u32)BPF_CORE_READ(tp, bytes_received) - 1) >> 16;
    } else {
        a = (__u64)sk;
        b = (__u64)BPF_CORE_READ((struct unix_sock *)sk, peer);
    }
    return a < b ? (a << 32) ^ b : (b << 32) ^ a;
}

static __always_inline __u32 iormesh_sample_conn_hash(struct iormesh_sample_ctl *ctl, struct sock *sk, int tcp,
                                                      __u64 now) {
    __u64 slot = (now + ctl->wall_off_ns) / IORMESH_SAMPLE_SLOT_NS;

    return (__u32)iormesh_sample_mix(iormesh_sample_mix(iormesh_sample_conn_id(sk, tcp)) + slot);
}

// iormesh_sample_port_says returns the user's wish for a TCP socket: always
// wins over never, 0 is no wish.
static __always_inline __u32 iormesh_sample_port_says(struct sock *sk) {
    __u16 port = BPF_CORE_READ(sk, __sk_common.skc_num);
    __u32 *local = bpf_map_lookup_elem(&sample_port_map, &port);
    __u32 *remote;

    if (local && *local == IORMESH_SAMPLE_PORT_ALWAYS)
        return IORMESH_SAMPLE_PORT_ALWAYS;
    port = bpf_ntohs(BPF_CORE_READ(sk, __sk_common.skc_dport));
    remote = bpf_map_lookup_elem(&sample_port_map, &port);
    if (remote && *remote == IORMESH_SAMPLE_PORT_ALWAYS)
        return IORMESH_SAMPLE_PORT_ALWAYS;
    return (local || remote) ? IORMESH_SAMPLE_PORT_NEVER : 0;
}

static __always_inline int iormesh_sample_under(__u32 value, __u32 threshold) {
    return threshold == IORMESH_SAMPLE_ALL || value < threshold;
}

// iormesh_sample_keeps judges one call by its descriptor: 1, send it.
static __always_inline int iormesh_sample_keeps(struct iormesh_sample_ctl *ctl, __s32 fd, int braked, __u64 now) {
    struct file *file = iormesh_file_of_fd(fd);
    struct sock *sk;
    __u64 ino = 0;
    __u16 family;
    __u32 port;
    int tcp;

    if (!file)
        return 1;
    if ((BPF_CORE_READ(file, f_inode, i_mode) & IORMESH_S_IFMT) != IORMESH_S_IFSOCK)
        return !braked && iormesh_sample_under(bpf_get_prandom_u32(), ctl->file_threshold);
    sk = iormesh_stream_sock_of_file(file, &ino);
    if (!sk)
        return 1;
    tcp = iormesh_sock_is_tcp(sk);
    family = BPF_CORE_READ(sk, __sk_common.skc_family);
    if (!tcp && family != IORMESH_AF_UNIX)
        return 1;
    if (braked)
        return 0;
    if (tcp && (ctl->flags & IORMESH_SAMPLE_F_PORTS)) {
        port = iormesh_sample_port_says(sk);
        if (port)
            return port == IORMESH_SAMPLE_PORT_ALWAYS;
    }
    if (ctl->net_threshold == IORMESH_SAMPLE_ALL)
        return 1;
    return iormesh_sample_under(iormesh_sample_conn_hash(ctl, sk, tcp, now), ctl->net_threshold);
}

// iormesh_sample_holds is the enter hook of the data calls, right behind the
// scope gate, the descriptor filter and the address hook: 1 when the call is
// held, and the handler then does nothing else. flags are a receive's MSG_*
// flags, 0 for a call without.
static __always_inline int iormesh_sample_holds(__u32 tid, __u32 enter_trace_id, __s32 fd, __u32 flags) {
    struct syscall_enter_state state = {};
    struct iormesh_sample_ctl *ctl;
    int braked;
    long err;

    if (!IORMESH_SAMPLING)
        return 0;
    ctl = iormesh_sample_control();
    if (!ctl)
        return 0;
    braked = iormesh_sample_braked(ctl);
    if (!braked && ctl->net_threshold == IORMESH_SAMPLE_ALL && ctl->file_threshold == IORMESH_SAMPLE_ALL &&
        !(ctl->flags & IORMESH_SAMPLE_F_PORTS))
        return 0;
    if ((flags & IORMESH_SAMPLE_MSG_ODD) || iormesh_rw_stopped())
        return 0;
    state.start_ns = bpf_ktime_get_boot_ns();
    if (iormesh_sample_keeps(ctl, fd, braked, state.start_ns))
        return 0;
    // Before the verdict, so the exit that finds it also looks for it.
    iormesh_sample_arm();
    state.pending_filename = (__u32)fd;
    state.enter_trace_id = enter_trace_id;
    state.emit_event = IORMESH_EMIT_HELD;
    err = bpf_map_update_elem(&syscall_enter_state_map, &tid, &state, BPF_ANY);
    if (!err) {
        if (braked)
            iormesh_sample_count(IORMESH_SAMPLE_STAT_BRAKED);
        return 1;
    }
    if (err != -IOR_E2BIG)
        bpf_map_delete_elem(&syscall_enter_state_map, &tid);
    return 0;
}

// iormesh_sample_send sends slot s's sums as one record and takes them out.
// The record is reserved first: without room the sums stay for the next try,
// so a full ring delays them and loses nothing.
static __always_inline void iormesh_sample_send(struct iormesh_sample_key *key, struct iormesh_sample_slot *s) {
    struct rw_aggregate_event *ev;
    __u64 count;

    if (!s->trace_id || !*(volatile __u64 *)&s->count)
        return;
    ev = bpf_ringbuf_reserve(&event_map, sizeof(*ev), 0);
    if (!ev)
        return;
    count = __sync_lock_test_and_set(&s->count, 0);
    if (!count) {
        bpf_ringbuf_discard(ev, 0);
        return;
    }
    ev->event_type = RW_AGGREGATE_EVENT;
    ev->trace_id = (__u32)s->trace_id;
    ev->end_time = *(volatile __u64 *)&s->last_ns;
    ev->time = __sync_lock_test_and_set(&s->first_ns, 0);
    if (!ev->time || ev->time > ev->end_time)
        ev->time = ev->end_time;
    ev->total_bytes = __sync_lock_test_and_set(&s->bytes, 0);
    ev->latency_ns = __sync_lock_test_and_set(&s->latency_ns, 0);
    ev->pid = key->pid;
    ev->tid = 0;
    ev->fd = key->fd;
    ev->file_ident = 0;
    ev->count = (__u32)count;
    ev->reserved = IORMESH_SAMPLE_SUMMARY;
    bpf_ringbuf_submit(ev, 0);
}

// iormesh_sample_sums_of returns key's entry, made at its first held call.
static __always_inline struct iormesh_sample_sums *iormesh_sample_sums_of(struct iormesh_sample_key *key) {
    struct iormesh_sample_sums *sums = bpf_map_lookup_elem(&sample_sum_map, key);
    struct iormesh_sample_sums fresh = {};
    __u32 pid = key->pid, fd = (__u32)key->fd;
    __u32 *top;

    if (sums)
        return sums;
    bpf_map_update_elem(&sample_sum_map, key, &fresh, BPF_NOEXIST);
    // Two threads may lose one another's higher number here; the sweep then
    // finds that entry.
    top = bpf_map_lookup_elem(&sample_pid_map, &pid);
    if (!top)
        bpf_map_update_elem(&sample_pid_map, &pid, &fd, BPF_ANY);
    else if (*top < fd)
        *top = fd;
    return bpf_map_lookup_elem(&sample_sum_map, key);
}

// iormesh_sample_fold adds a held call to its sums: 0 if there is no room.
static __always_inline int iormesh_sample_fold(__u32 pid, __s32 fd, __u32 trace_id, __s64 ret, __u64 enter_ns,
                                               __u64 now) {
    struct iormesh_sample_key key = {.pid = pid, .fd = fd};
    struct iormesh_sample_sums *sums = iormesh_sample_sums_of(&key);
    struct iormesh_sample_slot *s;
    __u64 got;

    if (!sums)
        return 0;
    for (int i = 0; i < IORMESH_SAMPLE_SLOTS; i++) {
        s = &sums->slot[i];
        got = *(volatile __u64 *)&s->trace_id;
        if (!got)
            got = __sync_val_compare_and_swap(&s->trace_id, 0, trace_id);
        if (got && got != trace_id)
            continue;
        __sync_val_compare_and_swap(&s->first_ns, 0, enter_ns);
        if (ret > 0)
            __sync_fetch_and_add(&s->bytes, (__u64)ret);
        __sync_fetch_and_add(&s->latency_ns, now > enter_ns ? now - enter_ns : 0);
        *(volatile __u64 *)&s->last_ns = now;
        // Last: a flush takes a slot by its count.
        __sync_fetch_and_add(&s->count, 1);
        if (now >= *(volatile __u64 *)&s->first_ns + IORMESH_SAMPLE_SPAN_NS)
            iormesh_sample_send(&key, s);
        return 1;
    }
    return 0;
}

// iormesh_sample_worth_sending says whether a held call is one the run keeps
// whatever its rate: it failed, or it was slow. A receive on a socket is
// never slow: it waits for the peer, and an idle connection's would all be.
// The brake wins over both. EAGAIN is how a non-blocking socket says "not
// yet", and a restart code is no result at all (filter.c).
static __always_inline int iormesh_sample_worth_sending(__s64 ret, __u64 took, int waits) {
    struct iormesh_sample_ctl *ctl = iormesh_sample_control();
    __u32 what;

    if (!ctl)
        return 0;
    if ((ctl->flags & IORMESH_SAMPLE_F_ERRORS) && ior_is_errno_ret(ret) && ret != -IORMESH_EAGAIN)
        what = IORMESH_SAMPLE_STAT_ERRORS;
    else if (ctl->slow_ns && took >= ctl->slow_ns && !waits)
        what = IORMESH_SAMPLE_STAT_SLOW;
    else
        return 0;
    if (iormesh_sample_braked(ctl))
        return 0;
    iormesh_sample_count(what);
    return 1;
}

// iormesh_sample_fd_is_socket is for a receive that took long: is it one on
// a socket, or a read of a slow disk?
static __always_inline int iormesh_sample_fd_is_socket(__s32 fd) {
    struct file *file = iormesh_file_of_fd(fd);

    return file && (BPF_CORE_READ(file, f_inode, i_mode) & IORMESH_S_IFMT) == IORMESH_S_IFSOCK;
}

// iormesh_sample_settles is the exit hook of the data calls, ahead of every
// other exit hook but the address one: 1 when the call was held and is
// summed, so the exit sends nothing. A held call that is sent after all has
// its enter sent here, stamped with its own time as rwagg.c's owed enter
// is, and its exit by the handler as usual; it has no tcp_seq, since its
// enter parked nothing. recv says the call receives.
static __always_inline int iormesh_sample_settles(void *ctx, __u32 pid, __u32 tid, __u32 enter_trace_id,
                                                  __s64 ret, int recv) {
    struct syscall_enter_state *state;
    __u64 enter_ns, now, took;
    __s32 fd;

    if (!IORMESH_SAMPLING || !iormesh_sample_is_armed())
        return 0;
    state = bpf_map_lookup_elem(&syscall_enter_state_map, &tid);
    if (!state || state->enter_trace_id != enter_trace_id || state->emit_event != IORMESH_EMIT_HELD)
        return 0;
    enter_ns = state->start_ns;
    fd = (__s32)state->pending_filename;
    bpf_map_delete_elem(&syscall_enter_state_map, &tid);
    now = bpf_ktime_get_boot_ns();
    took = now > enter_ns ? now - enter_ns : 0;
    if (!iormesh_rw_stopped() &&
        !iormesh_sample_worth_sending(ret, took, recv && iormesh_sample_fd_is_socket(fd)) &&
        iormesh_sample_fold(pid, fd, enter_trace_id, ret, enter_ns, now)) {
        iormesh_sample_count(IORMESH_SAMPLE_STAT_SUMMED);
        return 1;
    }
    iormesh_rw_flush(tid);
    iormesh_rw_send_held_enter(ctx, pid, tid, enter_trace_id, fd, 0, enter_ns);
    return 0;
}

// iormesh_sample_flush_key sends every sum of (pid, fd). frees: the
// descriptor is about to name something else, so its slots become free for
// other syscalls. The entry itself stays: a delete could take the sum
// another thread's call adds in that instant. That call returning from a
// descriptor closed under it can still meet a slot freed and claimed again
// within its few instructions, and count as the claiming syscall's; its
// bytes are not lost. drop: the process is gone and the entry goes too. A
// global function, so the verifier walks it once and not at every turn of
// iormesh_sample_flush_pid's loop. Returns 1 if there was an entry.
__attribute__((noinline)) int iormesh_sample_flush_key(__u32 pid, __s32 fd, __u32 frees, __u32 drop) {
    struct iormesh_sample_key key = {.pid = pid, .fd = fd};
    struct iormesh_sample_sums *sums = bpf_map_lookup_elem(&sample_sum_map, &key);

    if (!sums)
        return 0;
    for (int i = 0; i < IORMESH_SAMPLE_SLOTS; i++) {
        struct iormesh_sample_slot *s = &sums->slot[i];

        iormesh_sample_send(&key, s);
        if (frees && !*(volatile __u64 *)&s->count)
            *(volatile __u64 *)&s->trace_id = 0;
    }
    if (drop)
        bpf_map_delete_elem(&sample_sum_map, &key);
    return 1;
}

// iormesh_sample_flush_fd is the enter hook of the calls after which a
// number names another file or none: close, and dup2 and dup3 for the new
// number. It runs ahead of the call's own record.
static __always_inline void iormesh_sample_flush_fd(__u32 pid, __s32 fd) {
    if (!IORMESH_SAMPLING || !iormesh_sample_is_armed() || iormesh_rw_stopped())
        return;
    iormesh_sample_flush_key(pid, fd, 1, 0);
}

// iormesh_sample_flush_pid sends all of a process's sums: at its exec, which
// closes its close-on-exec descriptors, and at its end (dies), when its
// entries go too.
static __always_inline void iormesh_sample_flush_pid(__u32 pid, __u32 dies) {
    __u32 *top, last;

    if (!IORMESH_SAMPLING || !iormesh_sample_is_armed() || iormesh_rw_stopped())
        return;
    top = bpf_map_lookup_elem(&sample_pid_map, &pid);
    if (!top)
        return;
    last = *top;
    for (__u32 fd = 0; fd < IORMESH_SAMPLE_PID_FDS; fd++) {
        if (fd > last)
            break;
        iormesh_sample_flush_key(pid, fd, 1, dies);
    }
    if (dies)
        bpf_map_delete_elem(&sample_pid_map, &pid);
}

// iormesh_sample_sweep is IORMESH_OP_SAMPLE_SWEEP (userop.c).
static __always_inline int iormesh_sample_sweep(__u32 pid, __s32 fd) {
    if (!IORMESH_SAMPLING || iormesh_rw_stopped())
        return 0;
    return iormesh_sample_flush_key(pid, fd, 0, !iormesh_entry_live(pid));
}
