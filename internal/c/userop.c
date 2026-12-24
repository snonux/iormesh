//+build ignore

// Userspace's writes of the kernel's shared state (decision #51, task kq4).
//
// iormesh_user_op is never attached: userspace runs it through
// BPF_PROG_TEST_RUN (internal/bpf/userop.go), as it runs iormesh_sock_final
// (sock.c), with the operation and its arguments as the raw tracepoint's
// arguments. Why not a map update from userspace: a word the kernel writes
// with atomics cannot be written by a read-modify-write from userspace
// without losing the kernel's writes in between; here userspace's write is
// one of the same atomics. Linux 5.10 added test runs of raw tracepoint
// programs; el9's 5.14 has them.
//
// The context is always IORMESH_OP_ARGS u64s: a raw tracepoint's test run
// copies exactly what it is given, and the program reads all of them.

#define IORMESH_OP_ARGS 4

// IORMESH_OP_HINT sets pid's target hint bit (targethint.c), before its
// entry is written by a map update from userspace, and once more after it
// (internal/bpf, AddTarget; the reason is iormesh_adopt's). It returns 1.
#define IORMESH_OP_HINT 1
// IORMESH_OP_BOUND takes a bound (activate.c, iormesh_take_bound) for an
// adoption and leaves it in clock_map's IORMESH_CLOCK_OUT slot, where
// userspace reads it, as a test run returns 32 bits. It returns 1, or 0 if
// no unique bound could be taken (counted).
#define IORMESH_OP_BOUND 2
// IORMESH_OP_ADOPT writes an adoption: pid's entry of class (args[2],
// IORMESH_CLASS_TARGET or _FOLLOWED) gets the word UNANN(bound) (args[3]),
// so the process activates it at its next event. Userspace has checked,
// with a pidfd taken before the bound, that the process still lives
// (decision #51). It returns one of IORMESH_ADOPT_*.
#define IORMESH_OP_ADOPT 3
// IORMESH_OP_EPOCH takes the session's epoch, a bound, once, before the
// first entry (exec.c, iormesh_older_than_session). It returns 1, or 0 if
// no bound could be taken.
#define IORMESH_OP_EPOCH 4
// IORMESH_OP_STARTS returns 1 if this kernel's BTF has the fields of an
// exact start (activate.c, iormesh_start_known), else 0: then every start
// is 0, the activation checks no bound, and userspace takes no running
// peer or port owner on (decision #51).
#define IORMESH_OP_STARTS 5
// IORMESH_OP_VERDICT adopts the exec the pattern matched: pid's word must
// be exactly PENDING(t), t (args[3]) the exec's time, and becomes UNANN(t),
// which the process activates at its next event (it started before its
// exec). It returns 1, or 0 if the word is any other: a later exec's, which
// its own verdict judges, or none, as the process has exited (decision
// #51). Pending words are unique (exec.c), so a stale verdict can never
// match another exec's word, even in an element the map gave another pid.
#define IORMESH_OP_VERDICT 6
// IORMESH_OP_WITHDRAW is the sweep's (internal/bpf, Sweep): pid's word of
// class (args[2]) must be exactly the UNANN word w (args[3]) userspace read,
// and becomes NONE, by a compare-and-exchange, never a delete (a delete by
// key could take a newer entry). It returns 1 and counts the withdrawal
// (IORMESH_ACT_WITHDRAWN), or 0 if the word changed: activated, re-armed,
// or the element went to another pid, whose word, unique, is another.
#define IORMESH_OP_WITHDRAW 7
// IORMESH_OP_DRAIN sets the drain switch (decision #53): clock_map's
// IORMESH_CLOCK_DRAIN slot gets a bound, once, by compare-and-exchange from
// 0, and is never cleared. From then on the kernel treats every followed
// word as absent (iormesh_following, filter.c). It returns 1 once the
// switch is set, now or before, or 0 if no bound could be taken (counted).
// Userspace then waits for a grace period (drain_sync_map, maps.h).
#define IORMESH_OP_DRAIN 8
// IORMESH_OP_DISMISS dismisses the exec a pattern session judged not to be
// its own (task wt4): pid's word must be exactly PENDING(t), t (args[3]) the
// exec's time, and becomes NONE(t), by a compare-and-exchange, as the exec
// watch withdraws its own word (iormesh_unput_pending). It returns 1, or 0
// if the word is any other: a later exec's, which its own verdict judges, a
// traced or adopted one, or none, as the process has exited. Nothing is
// taken out of the map and put back, as userspace once did: the records the
// kernel made while the entry was out were lost, uncounted, and the put-back
// could delete a newcomer's entry. The gap stays in the NONE entry, which a
// later exec's PENDING word replaces (iormesh_put_pending) and the
// process's group-dead exit removes. Until then it holds its element of
// target_map: there is no delete here, as none can be made conditional on
// the word (maps.h, target_map, has the budget that follows; task tu4).
#define IORMESH_OP_DISMISS 9
// IORMESH_OP_SAMPLE_SWEEP sends the sums sample_sum_map holds for pid's
// descriptor (args[2]), and removes the entry if the process is no longer
// traced (sample.c): the sums of a connection that went quiet leave this
// way. It returns 1.
#define IORMESH_OP_SAMPLE_SWEEP 10

// IORMESH_OP_ADOPT's answers, by the word it found:
//   WRITTEN  none, NONE or PENDING: the word is UNANN(bound) now
//   KEPT     UNANN(x): x is raised to bound if it is older, else kept (a
//            newer adoption's, or a newer process's)
//   REARMED  TRACED(s), s at or before bound: this process or an earlier
//            one whose exit was skipped; UNANN(bound) now, so its next event
//            activates it again, with one more record of the same identity
//   STALE    TRACED(s), s after bound: a newer process has the pid
//   FULL     no write: the map has no room (a followed one's is the budget)
//   BUSY     no write, a followed adoption only: pid's target entry is
//            traced or pending, so the process is a target or is judged
//            soon; userspace asks again later. An UNANN target entry is no
//            reason: it may be an earlier process's, which its own bound
//            refuses (one bound per class, kr4)
//   FAILED   no write: the exchange lost every try
//   STOPPED  no write, a followed adoption only: the drain switch is set
//            (decision #53), so the word would never activate
#define IORMESH_ADOPT_FAILED 0
#define IORMESH_ADOPT_WRITTEN 1
#define IORMESH_ADOPT_KEPT 2
#define IORMESH_ADOPT_REARMED 3
#define IORMESH_ADOPT_STALE 4
#define IORMESH_ADOPT_FULL 5
#define IORMESH_ADOPT_BUSY 6
#define IORMESH_ADOPT_STOPPED 7
// IORMESH_ADOPT_LOST is an exchange that lost: look the key up again.
#define IORMESH_ADOPT_LOST 0xff

// iormesh_adopt_word applies an adoption with bound to the word at wp.
static __always_inline int iormesh_adopt_word(__u64 *wp, __u64 bound) {
    __u64 w = *(volatile __u64 *)wp, nw = IORMESH_WORD(IORMESH_STATE_UNANN, bound);
    __u64 state = IORMESH_WORD_STATE(w);

    if (state == IORMESH_STATE_TRACED && IORMESH_WORD_TIME(w) > bound)
        return IORMESH_ADOPT_STALE;
    if (state == IORMESH_STATE_UNANN && IORMESH_WORD_TIME(w) >= bound)
        return IORMESH_ADOPT_KEPT;
    if (__sync_val_compare_and_swap(wp, w, nw) != w)
        return IORMESH_ADOPT_LOST;
    if (state == IORMESH_STATE_TRACED)
        return IORMESH_ADOPT_REARMED;
    return state == IORMESH_STATE_UNANN ? IORMESH_ADOPT_KEPT : IORMESH_ADOPT_WRITTEN;
}

// iormesh_adopt_insert is an insert's answer: WRITTEN, FULL, or LOST if
// another write came first (look the key up again).
static __always_inline int iormesh_adopt_insert(long err) {
    if (!err)
        return IORMESH_ADOPT_WRITTEN;
    return err == -IOR_E2BIG ? IORMESH_ADOPT_FULL : IORMESH_ADOPT_LOST;
}

// iormesh_adopt_target is IORMESH_OP_ADOPT for target_map: in place, or an
// insert if pid has no entry.
static __always_inline int iormesh_adopt_target(__u32 pid, __u64 bound) {
    struct iormesh_target v = {.word = IORMESH_WORD(IORMESH_STATE_UNANN, bound)};

    for (int i = 0; i < IORMESH_PUT_TRIES; i++) {
        struct iormesh_target *t = bpf_map_lookup_elem(&target_map, &pid);
        int r;

        if (!t) {
            r = iormesh_adopt_insert(bpf_map_update_elem(&target_map, &pid, &v, BPF_NOEXIST));
            if (r != IORMESH_ADOPT_LOST)
                return r;
            continue;
        }
        r = iormesh_adopt_word(&t->word, bound);
        if (r != IORMESH_ADOPT_LOST)
            return r;
    }
    return IORMESH_ADOPT_FAILED;
}

// iormesh_target_busy says whether pid's target entry makes a followed
// adoption wait (IORMESH_ADOPT_BUSY).
static __always_inline int iormesh_target_busy(__u32 pid) {
    struct iormesh_target *t = bpf_map_lookup_elem(&target_map, &pid);
    __u64 state;

    if (!t)
        return 0;
    state = IORMESH_WORD_STATE(*(volatile __u64 *)&t->word);
    return state == IORMESH_STATE_TRACED || state == IORMESH_STATE_PENDING;
}

// iormesh_adopt_followed is iormesh_adopt_target for follow_map. A target
// entry that is traced or pending comes first (BUSY).
static __always_inline int iormesh_adopt_followed(__u32 pid, __u64 bound) {
    // No link: a process taken on shows no creator (decision #52).
    struct iormesh_followed v = {.word = IORMESH_WORD(IORMESH_STATE_UNANN, bound)};

    if (iormesh_target_busy(pid))
        return IORMESH_ADOPT_BUSY;
    for (int i = 0; i < IORMESH_PUT_TRIES; i++) {
        struct iormesh_followed *f = bpf_map_lookup_elem(&follow_map, &pid);
        int r;

        if (!f) {
            r = iormesh_adopt_insert(bpf_map_update_elem(&follow_map, &pid, &v, BPF_NOEXIST));
            if (r != IORMESH_ADOPT_LOST)
                return r;
            continue;
        }
        r = iormesh_adopt_word(&f->word, bound);
        if (r != IORMESH_ADOPT_LOST)
            return r;
    }
    return IORMESH_ADOPT_FAILED;
}

// iormesh_adopt is IORMESH_OP_ADOPT. The hint bit is set before the write:
// an entry filter() could not see would never activate. And it is set again
// after it (task qu4), as the process can pass its exit hook meanwhile,
// which drops the entries, clears the bit and drops the entries again
// (exec.c, iormesh_forget_target). The first set finds the bit still set
// and writes nothing; an insert after the hook's last drop would then be an
// element without its bit, which no exit removes. The second set comes
// after the insert, so after that clear. An insert before the hook's last
// drop is removed by it. The bit is set again whatever the answer: one
// without an entry costs a lookup until the pid's next group-dead exit.
static __always_inline int iormesh_adopt(__u32 pid, __u64 class, __u64 bound) {
    int r = IORMESH_ADOPT_FAILED;

    iormesh_hint_set(pid);
    if (class == IORMESH_CLASS_TARGET)
        r = iormesh_adopt_target(pid, bound);
    // After the drain switch a followed word would never activate
    // (decision #53).
    else if (class == IORMESH_CLASS_FOLLOWED && IORMESH_FOLLOWED)
        r = iormesh_following() ? iormesh_adopt_followed(pid, bound) : IORMESH_ADOPT_STOPPED;
    iormesh_hint_set(pid);
    return r;
}

// iormesh_verdict is IORMESH_OP_VERDICT.
static __always_inline int iormesh_verdict(__u32 pid, __u64 t) {
    struct iormesh_target *e = bpf_map_lookup_elem(&target_map, &pid);
    __u64 w = IORMESH_WORD(IORMESH_STATE_PENDING, t);

    if (!e)
        return 0;
    return __sync_val_compare_and_swap(&e->word, w, IORMESH_WORD(IORMESH_STATE_UNANN, t)) == w;
}

// iormesh_dismiss is IORMESH_OP_DISMISS.
static __always_inline int iormesh_dismiss(__u32 pid, __u64 t) {
    struct iormesh_target *e = bpf_map_lookup_elem(&target_map, &pid);
    __u64 w = IORMESH_WORD(IORMESH_STATE_PENDING, t);

    if (!e)
        return 0;
    return __sync_val_compare_and_swap(&e->word, w, IORMESH_WORD(IORMESH_STATE_NONE, t)) == w;
}

// iormesh_withdraw is IORMESH_OP_WITHDRAW.
static __always_inline int iormesh_withdraw(__u32 pid, __u64 class, __u64 w) {
    __u64 *wp = NULL;

    if (IORMESH_WORD_STATE(w) != IORMESH_STATE_UNANN)
        return 0;
    if (class == IORMESH_CLASS_TARGET) {
        struct iormesh_target *t = bpf_map_lookup_elem(&target_map, &pid);

        if (t)
            wp = &t->word;
    } else if (class == IORMESH_CLASS_FOLLOWED && IORMESH_FOLLOWED) {
        struct iormesh_followed *f = bpf_map_lookup_elem(&follow_map, &pid);

        if (f)
            wp = &f->word;
    }
    if (!wp || __sync_val_compare_and_swap(wp, w, IORMESH_WORD(IORMESH_STATE_NONE, IORMESH_WORD_TIME(w))) != w)
        return 0;
    iormesh_act_count(IORMESH_ACT_WITHDRAWN);
    return 1;
}

// iormesh_op_clock takes a bound into clock_map's slot i: always for the
// output slot, only once for the epoch and the drain switch.
static __always_inline int iormesh_op_clock(__u32 i) {
    __u64 *slot = iormesh_clock(i), bound;
    int once = i == IORMESH_CLOCK_EPOCH || i == IORMESH_CLOCK_DRAIN;

    if (!slot)
        return 0;
    if (once && *slot)
        return 1;
    bound = iormesh_take_bound();
    if (!bound)
        return 0;
    if (once)
        __sync_val_compare_and_swap(slot, 0, bound);
    else
        *slot = bound;
    return 1;
}

SEC("raw_tp")
int iormesh_user_op(struct bpf_raw_tracepoint_args *ctx) {
    __u64 op = ctx->args[0];
    __u32 pid = (__u32)ctx->args[1];
    __u64 class = ctx->args[2], bound = ctx->args[3];

    switch (op) {
    case IORMESH_OP_HINT:
        iormesh_hint_set(pid);
        return 1;
    case IORMESH_OP_BOUND:
        return iormesh_op_clock(IORMESH_CLOCK_OUT);
    case IORMESH_OP_EPOCH:
        return iormesh_op_clock(IORMESH_CLOCK_EPOCH);
    case IORMESH_OP_DRAIN:
        return iormesh_op_clock(IORMESH_CLOCK_DRAIN);
    case IORMESH_OP_STARTS:
        return iormesh_start_known();
    case IORMESH_OP_VERDICT:
        return iormesh_verdict(pid, bound);
    case IORMESH_OP_DISMISS:
        return iormesh_dismiss(pid, bound);
    case IORMESH_OP_WITHDRAW:
        return iormesh_withdraw(pid, class, bound);
    case IORMESH_OP_ADOPT:
        return iormesh_adopt(pid, class, bound);
    case IORMESH_OP_SAMPLE_SWEEP:
        return iormesh_sample_sweep(pid, (__s32)class);
    }
    return 0;
}
