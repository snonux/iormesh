//+build ignore

// Activation: the kernel checks that the process it traces is the one an
// entry was written for, and says so in the ring before that process's
// first traced record (decision #51, task kq4). Included after procstart.c,
// whose start it reads, and before its users other than filter.c (sock.c's
// seeding, exec.c's hooks, the activation pass below).
//
// An UNANN word's time is a bound: only a process whose thread-group leader
// started at or before it may make the entry TRACED. A later process of the
// pid is a stranger: its entry was an earlier process's, and goes to NONE.

// IORMESH_ACT_LOST (filter.c) is iormesh_activate's answer for an event
// that is lost: no room for the activation record, or a start that could
// not be read on a kernel that has the fields. The entry stays UNANN, and
// the loss is counted as a drop.
// IORMESH_ACT_RETRY: the exchange lost; look the key up again. The old
// pointer may be another pid's element by now (kr4: reused, it activated a
// foreign entry 100 of 100 times).
#define IORMESH_ACT_RETRY 0xfeU
// IORMESH_ACT_TRIES bounds the lookups of one activation, and
// IORMESH_BOUND_TRIES the clock reads of one bound (decision #51: 16).
#define IORMESH_ACT_TRIES 4
#define IORMESH_BOUND_TRIES 16

// iormesh_act_count adds one to slot i of activation_stat_map.
static __always_inline void iormesh_act_count(__u32 i) {
    __u64 *n = bpf_map_lookup_elem(&activation_stat_map, &i);

    if (n)
        *n += 1;
}

// iormesh_clock is slot i of clock_map.
static __always_inline __u64 *iormesh_clock(__u32 i) {
    return bpf_map_lookup_elem(&clock_map, &i);
}

// iormesh_take_bound returns a bound: the boot clock, above every bound
// taken before, claimed by a compare-and-exchange on the last one. So no
// two UNANN words written are equal, and an exchange that expects one
// cannot succeed on an element the map gave to another pid (kr4: plain
// clock reads, 100 of 100). None is ahead of the clock. 0 if 16 reads found
// none, which is counted: then nothing may be written.
static __always_inline __u64 iormesh_take_bound(void) {
    __u64 *last = iormesh_clock(IORMESH_CLOCK_LAST);

    if (!last)
        return 0;
    for (int i = 0; i < IORMESH_BOUND_TRIES; i++) {
        __u64 old = *(volatile __u64 *)last, now = bpf_ktime_get_boot_ns();

        if (now <= old)
            continue;
        if (__sync_val_compare_and_swap(last, old, now) == old)
            return now;
    }
    iormesh_act_count(IORMESH_ACT_NOBOUND);
    return 0;
}

// iormesh_start_known says at load time whether this kernel's BTF has the
// fields of an exact start (procstart.c). Without them every start is 0,
// and activation passes unchecked, as before decision #51.
static __always_inline int iormesh_start_known(void) {
    return bpf_core_field_exists(struct task_struct, group_leader) &&
           bpf_core_field_exists(struct task_struct, start_boottime);
}

// iormesh_widen is the window of TestActivationOrderRace and of
// TestDrainSwitchStopsFollowed (IORMESH_TEST_WIDEN): in the activation
// between reserve and exchange, and in the fork hook after a followed
// creator's gate (exec.c); pruned at load otherwise.
static __always_inline void iormesh_widen(void) {
    if (!IORMESH_TEST_WIDEN)
        return;
    for (int i = 0; i < 256; i++)
        bpf_ktime_get_ns();
}

// iormesh_reserve_act reserves an activation or refusal record of pid,
// without a creator (ring memory is not zeroed, so every field is written).
static __always_inline struct activation_event *
iormesh_reserve_act(__u32 type, __u32 pid, __u32 class, __u64 start, __u64 bound) {
    struct activation_event *a = bpf_ringbuf_reserve(&event_map, sizeof(*a), 0);

    if (!a) {
        ior_count_ringbuf_drop();
        return NULL;
    }
    a->event_type = type;
    a->trace_id = 0;
    a->time = bpf_ktime_get_boot_ns();
    a->pid = pid;
    a->class = class;
    a->start = start;
    a->bound = bound;
    a->creator_pid = 0;
    a->reserved = 0;
    a->creator_start = 0;
    return a;
}

// iormesh_refuse withdraws word w at wp, an UNANN word a stranger found,
// and reports it. Only the exchange that withdrew it counts.
static __always_inline __u32 iormesh_refuse(__u64 *wp, __u64 w, __u32 pid, __u32 class, __u64 start) {
    struct activation_event *a;

    if (__sync_val_compare_and_swap(wp, w, IORMESH_WORD(IORMESH_STATE_NONE, IORMESH_WORD_TIME(w))) != w)
        return IORMESH_ACT_RETRY;
    iormesh_act_count(IORMESH_ACT_REFUSED);
    a = iormesh_reserve_act(REFUSAL_EVENT, pid, class, start, IORMESH_WORD_TIME(w));
    if (a)
        bpf_ringbuf_submit(a, 0);
    return 0;
}

// iormesh_act_link names in a the creator from the link of f, the
// follow_map element whose word w is being activated, if the link is w's
// own: its bound is w's (decision #52). A re-armed word, a peer taken on or
// an element of an earlier process holds another word than its link's, so
// it names none. Read before the exchange: if the exchange then succeeds,
// f still held w, so the link read is w's; an element reused in between
// holds another, unique word, and the exchange loses.
static __always_inline void iormesh_act_link(struct activation_event *a, struct iormesh_followed *f, __u64 w) {
    if (!f || *(volatile __u64 *)&f->link_bound != IORMESH_WORD_TIME(w))
        return;
    a->creator_pid = f->creator_pid;
    a->creator_start = f->creator_start;
}

// iormesh_act_word activates word w at wp, UNANN, for the process of pid
// that started at start, as class; f is wp's follow_map element, whose link
// the record reports, or NULL for a target word. The record is reserved
// before the exchange, so it comes before every record of the process that
// sees TRACED (kr4: the exchange first was wrong 150 of 200 rounds with a
// widened window), and is discarded if the exchange lost.
static __always_inline __u32
iormesh_act_word(__u64 *wp, __u64 w, __u32 pid, __u32 class, __u64 start, struct iormesh_followed *f) {
    __u64 bound = IORMESH_WORD_TIME(w);
    struct activation_event *a;

    if (!start && iormesh_start_known()) {
        ior_count_ringbuf_drop();
        return IORMESH_ACT_LOST;
    }
    if (start > bound)
        return iormesh_refuse(wp, w, pid, class, start);
    a = iormesh_reserve_act(ACTIVATION_EVENT, pid, class, start, bound);
    if (!a)
        return IORMESH_ACT_LOST;
    iormesh_act_link(a, f, w);
    iormesh_widen();
    if (__sync_val_compare_and_swap(wp, w, IORMESH_WORD(IORMESH_STATE_TRACED, start)) == w) {
        bpf_ringbuf_submit(a, 0);
        return class;
    }
    bpf_ringbuf_discard(a, 0);
    return IORMESH_ACT_RETRY;
}

// iormesh_act_once is one look at pid's entries: target_map first, then
// follow_map, then target_map again, as iormesh_entry_class does. Each
// class has its own bound, so a refused target entry leaves the followed
// one to its own check.
static __always_inline __u32 iormesh_act_once(__u32 pid, __u64 start) {
    struct iormesh_target *t = bpf_map_lookup_elem(&target_map, &pid);
    struct iormesh_followed *f;
    __u64 w;
    __u32 r;

    if (t) {
        w = *(volatile __u64 *)&t->word;
        if (IORMESH_WORD_STATE(w) == IORMESH_STATE_TRACED)
            return IORMESH_CLASS_TARGET;
        if (IORMESH_WORD_STATE(w) == IORMESH_STATE_UNANN) {
            r = iormesh_act_word(&t->word, w, pid, IORMESH_CLASS_TARGET, start, NULL);
            if (r)
                return r;
        }
    }
    if (!IORMESH_FOLLOWED)
        return 0;
    f = bpf_map_lookup_elem(&follow_map, &pid);
    // After the drain switch a followed word is neither activated nor
    // refused (decision #53).
    if (f && iormesh_following()) {
        w = *(volatile __u64 *)&f->word;
        if (IORMESH_WORD_STATE(w) == IORMESH_STATE_TRACED)
            return IORMESH_CLASS_FOLLOWED;
        if (IORMESH_WORD_STATE(w) == IORMESH_STATE_UNANN) {
            r = iormesh_act_word(&f->word, w, pid, IORMESH_CLASS_FOLLOWED, start, f);
            if (r)
                return r;
        }
    }
    t = bpf_map_lookup_elem(&target_map, &pid);
    if (t && IORMESH_WORD_STATE(*(volatile __u64 *)&t->word) == IORMESH_STATE_TRACED)
        return IORMESH_CLASS_TARGET;
    return 0;
}

// iormesh_activate is the slow path of the target-set test (filter.c), for
// a pid with an UNANN entry: the class pid is traced as now, 0, or
// IORMESH_ACT_LOST. start is the exact start of pid's process, which the
// caller reads: iormesh_current_start for its own event, iormesh_seed_start
// for an iterator's task, which needs the sighand check (so the syscall
// handlers read no field they did not read before). Not inlined: inlined,
// it cost about 345 static slots per gate (kr4), and only this rare path
// needs it. After as many lost exchanges as tries, the event is lost and
// counted.
//
// own says that pid's process is the current one (iormesh_gate): then a
// target answer frees pid's followed room (decision #52), as a followed
// process that became a target needs it no more. pid's follow_map entry is
// that process's own, or an earlier process's of its pid, left behind, as
// the current process holds the pid, so the delete by key takes nothing of
// another process. An iterator's task (iormesh_gate_task) is not current:
// its pid can be freed and given to another process while the iterator
// runs, and a delete would take that one's entry. So a process an iterator
// activated keeps its followed room until it exits (a known limit).
//
// The delete's result is not checked or counted (review of task oq4).
// -ENOENT is the common answer: a target that was never followed. Another
// failure leaves the entry: -EBUSY, when a program this one interrupted on
// the CPU holds a lock of follow_map whose per-CPU busy slot this key's
// bucket shares. Upstream v5.14's hash map has 8 such slots per map, by
// the hash's low bits, so that program may hold another bucket's lock, not
// this key's (oq4's review, task ps4; el9's backports not read). That is
// the iterator's known limit again: the process keeps its followed room
// until it exits, and its TRACED target word wins over its followed one
// (iormesh_entry_class). No record is lost, so a drop count
// (ringbuf_drop_map) would report a loss that did not happen, and no
// counter of kept rooms exists.
static __noinline __u32 iormesh_activate(__u32 pid, __u64 start, __u32 own) {
    for (int i = 0; i < IORMESH_ACT_TRIES; i++) {
        __u32 r = iormesh_act_once(pid, start);

        if (r == IORMESH_ACT_RETRY)
            continue;
        if (r == IORMESH_CLASS_TARGET && own && IORMESH_FOLLOWED)
            bpf_map_delete_elem(&follow_map, &pid);
        return r;
    }
    ior_count_ringbuf_drop();
    return IORMESH_ACT_LOST;
}

// iormesh_task_live says whether task's thread group still runs: an
// iterator must not activate a process that passed its exit hook, as that
// hook removed its entries already, and nothing would remove the TRACED
// word then (a word written after the hook, decision #51).
static __always_inline int iormesh_task_live(struct task_struct *task) {
    return BPF_CORE_READ(task, signal, live.counter) > 0;
}

// iormesh_gate_task is the target-set test of pid's process task, which
// need not be the current one (the iterators): the class it is traced as,
// with an UNANN entry activated first, or 0. A lost event is 0 here; its
// drop is counted.
static __always_inline __u32 iormesh_gate_task(__u32 pid, struct task_struct *task) {
    __u32 class;

    if (!iormesh_target_hint(pid))
        return 0;
    class = iormesh_entry_class(pid);
    if (class != IORMESH_CLASS_UNKNOWN)
        return class;
    if (!iormesh_task_live(task))
        return 0;
    class = iormesh_activate(pid, iormesh_seed_start(task), 0);
    return class == IORMESH_ACT_LOST ? 0 : class;
}

// iormesh_gate_event_task is iormesh_gate_task for a hook whose record is
// about task's process, which is not current: the signal hook's recipient,
// the rename hook's renamed task. A process whose last thread has passed
// signal->live, with an UNANN entry, cannot be activated here, so the
// rename's record, or the recipient's side of a signal (a traced sender
// keeps its record), is lost: counted as a drop (review item 11 of task
// os4; it was lost without a count; shown only in the word reuse
// harness). Its exit hook activates it after that, as it does for every
// process. The iterators do not count: they make no record a dying
// process would have had (the pass), or only a snapshot of it (the
// seeding).
static __always_inline __u32 iormesh_gate_event_task(__u32 pid, struct task_struct *task) {
    __u32 class = iormesh_gate_task(pid, task);

    if (!class && !iormesh_task_live(task) && iormesh_entry_live(pid))
        ior_count_ringbuf_drop();
    return class;
}

// iormesh_iter_task_ctx is the iter/task context: its meta and the task.
struct iormesh_iter_task_ctx {
    __u64 meta;
    __u64 task;
};

// The activation pass (decision #51): userspace runs it with every seeding
// (internal/bpf, SeedSockets), so a process taken on that makes no event of
// its own - one blocked in accept - is activated, and its activation
// record put into the ring, too. It visits each thread-group leader whose
// pid may have an entry. Its check that the process lives is not atomic
// with the exchange: the process can pass its exit hook in between, but
// that hook activates it first, so the exchange here then loses, or finds
// a deleted element whose unique word no longer matches. Its record can
// then come after the process's exit record, which userspace takes as late.
SEC("iter/task")
int iormesh_activate_pass(void *ctx) {
    struct iormesh_iter_task_ctx it;
    struct task_struct *task;
    __u32 pid;

    if (bpf_probe_read_kernel(&it, sizeof(it), ctx) || !it.task)
        return 0;
    task = (struct task_struct *)it.task;
    if (BPF_CORE_READ(task, pid) != BPF_CORE_READ(task, tgid))
        return 0;
    pid = iormesh_task_tgid(task);
    if (!pid || pid == IOR_PID_FILTER)
        return 0;
    iormesh_gate_task(pid, task);
    return 0;
}
