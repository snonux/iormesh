// Adapted from ior internal/c/maps.h @ b21afc50328c.
// Changes: target_map added (replaces ior's rodata PID_FILTER), with
// struct iormesh_target values for tree following and pattern sessions (M2);
// rw_agg_map, rw_agg_stop and struct iormesh_rw_state added (rwagg.c, M2
// step 11); stack_map added (stack.c, M2 step 9); java_mark_map and struct
// iormesh_java_mark added (javamark.c, task td4); restart_pending_map
// removed with restart.c (task pf4); event_map's and the sampling map's
// comments say what iormesh's userspace does with them (task gj4);
// iormesh_index_mask added (verifier-safe slot index, task il4);
// iormesh_index_clamp added (non-power-of-two bounds, task ll4);
// follow_map and follow_refused_map added (task jq4); both maps' values carry
// one word of state and time, and clock_map and activation_stat_map are
// added (task kq4); follow_map's value carries a link to the creator
// (struct iormesh_followed, task oq4); clock_map holds the drain switch,
// and drain_sync_map is its barrier (task nq4); IORMESH_EMIT_FILTERED, the
// descriptor filter's verdict in emit_event (fdfilter.c, task gv4);
// IORMESH_EMIT_HELD, the sampling's (sample.c, decision #86), and the
// sampling's maps.

//+build ignore

// An entry's word (decision #51): a state in bits 62 and 63 and a time in
// bits 0 to 61, on the boot clock in nanoseconds. One word, so a state and
// its time change together in one atomic write.
//   NONE     withdrawn; nothing may activate it
//   UNANN    not announced yet; the time is a bound (decision #51)
//   TRACED   a traced process; the time is its exact start, or 0 if unknown
//   PENDING  target_map only: an exec waiting for the pattern's verdict; the
//            time is that exec's
#define IORMESH_STATE_NONE 0ULL
#define IORMESH_STATE_UNANN 1ULL
#define IORMESH_STATE_TRACED 2ULL
#define IORMESH_STATE_PENDING 3ULL
#define IORMESH_TIME_MASK ((1ULL << 62) - 1)
#define IORMESH_WORD(state, time) (((__u64)(state) << 62) | ((__u64)(time) & IORMESH_TIME_MASK))
#define IORMESH_WORD_STATE(word) ((__u64)(word) >> 62)
#define IORMESH_WORD_TIME(word) ((__u64)(word) & IORMESH_TIME_MASK)

// struct iormesh_target is one target_map value. A TRACED entry is a process
// whose syscalls are traced: a process that activated its UNANN entry
// (filter.c): one userspace took on (userop.c), or a child the
// task_newtask handler gave one because its creator was traced (M2
// process-tree following, exec.c). A PENDING entry exists only in pattern
// sessions (IORMESH_EXEC_WATCH): the sched_process_exec handler inserts it for
// every exec of an untraced process, before it emits the exec_argv_event
// userspace matches the target pattern against. Until userspace decides,
// filter() counts every record the process would have produced in gap - the
// attach gap (docs/implementation.md M2 step 2) - and userspace either turns
// the entry UNANN with the exec's time as its bound, which the process then
// activates (decision #51), and reports gap as an attach_gap drop, or
// dismisses it: the kernel makes the word NONE (IORMESH_OP_DISMISS, userop.c),
// which counts no gap, and the element stays until the process exits
// (target_map below has what that costs). A PENDING word's time is the
// exec's, a bound (unique, iormesh_take_bound)
// that is also the record's time, so userspace's verdict acts only on the
// pending entry of the exec it judged and never on a newer one (a posix_spawn
// child exec's jspawnhelper and then the app, two execs of one pid in quick
// succession: the verdict on the app's exec decides). The watch never
// replaces an UNANN or TRACED word (exec.c, iormesh_put_pending). The value is
// 16 bytes with no implicit padding; internal/bpf writes it with the same
// layout.
struct iormesh_target {
    __u64 word;
    __u32 gap;
    __u32 pad;
};

// target_map is the set of TGIDs being traced as targets or, in a pattern
// session, waiting for userspace's verdict (struct iormesh_target above).
// The followed processes are in follow_map below. The
// sched_process_exit handler removes a process's entry once its whole thread
// group is dead, so a reused PID never inherits it. No other kernel path and
// no session path deletes one (Tracer.RemoveTarget deletes by key from
// userspace; only tests call it): a BPF hash map has no
// compare-and-delete, and a delete by key after a
// look at the word can take a word written meanwhile, a later exec's, an
// adoption's or, the pid reused, another process's (decision #51, tasks wt4
// and tu4). So a dismissed exec keeps its element, with a NONE word, as long
// as its process lives; a later exec of that process reuses it in place
// (exec.c, iormesh_put_pending).
//
// The budget (task tu4): max_entries is the most live processes the map can
// hold: every target, and in a pattern session every process that exec'd
// since the session began and has not exited, whatever the verdict on it. A
// session without a pattern holds only what it took on. Until task wt4 a
// dismissed exec's entry was deleted at once, and the map held the targets
// and the execs not judged yet. The kernel preallocates: 72 bytes an element
// and 16 a bucket by the kernel's struct sizes on 7.3 (derived, not
// measured; el9 may differ), 1.4 MiB for 16384. That number is not derived
// from a
// host's size: a host can have more live processes (pid_max, threads-max),
// and a pattern session there that outlasts their turnover fills the map.
// The size stays 16384 all the same (the owner's decision, 2026-12-08, task
// tu4): a documented limit of pattern sessions (docs/troubleshooting.md).
//
// A full map is never silent, but it loses targets. A userspace insert fails
// loudly. A kernel-side insert counts a drop (exec.c; the summary's "lost
// records", kernel): an exec without room has no pending entry, it is still
// reported, and a match then finds no word to adopt, so that process is not
// traced; a target's child without room is not traced either. Measured on
// 7.3 (TestDismissedExecsHold with IORMESH_DISMISS_HELD=16500): 16500
// processes exec once each, are dismissed and live on; the map holds 16384
// NONE elements (task tu4 noted 1443328 bytes of memlock for the map on
// that 8-CPU host; the test neither reads nor asserts it), 116 execs and a
// matching one after
// them count 117 drops, the matching one is not adopted, and the exits of
// all free every element. el9 (5.14) not measured.
struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 16384);
    __type(key, __u32);
    __type(value, struct iormesh_target);
} target_map SEC(".maps");

// struct iormesh_followed is one follow_map value (decision #52): the
// entry's word (above; never PENDING) and a link to the process's creator,
// its pid and exact start, with link_bound the bound of the word the link
// belongs to. Only the fork hook's insert of a new element writes a link,
// whole, with link_bound its own word's bound (exec.c,
// iormesh_make_followed); every other write changes the word alone, by
// compare-and-exchange. So a link is a word's own only while that word's
// bound equals link_bound, which the activation checks before it names the
// creator in its record (activate.c). Bounds are unique, so a link left
// behind in an element that got another word never matches it. 32 bytes,
// no implicit padding; internal/bpf writes it with the same layout.
struct iormesh_followed {
    __u64 word;
    __u64 link_bound;
    __u64 creator_start;
    __u32 creator_pid;
    __u32 pad;
};

// follow_map is the set of TGIDs that are traced because a target's local
// peers are followed: those peers and their children (decision #48).
// Which map a process is in is its class. target_map wins if it is in both
// (iormesh_entry_class, filter.c). max_entries is the budget of the
// followed processes: the kernel gives a preallocated hash exactly that
// many elements, so nothing counts them, and they never take target_map's
// room. The value is struct iormesh_followed above. Userspace shrinks the
// map to one entry if the session does not follow (internal/bpf,
// Config.Followed).
struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 8192);
    __type(key, __u32);
    __type(value, struct iormesh_followed);
} follow_map SEC(".maps");

// follow_refused_map counts the children of followed processes that
// follow_map had no room for (follow_limit, decision #48). They were never
// traced, so this is not part of ringbuf_drop_map's count. Per CPU, as
// that one is.
struct {
    __uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, __u64);
} follow_refused_map SEC(".maps");

// clock_map holds the activation's shared times (decision #51, filter.c):
//   IORMESH_CLOCK_LAST   the last bound taken (iormesh_take_bound): every
//                        bound is above it, so no two UNANN words are equal
//   IORMESH_CLOCK_EPOCH  the session's epoch, a bound userspace takes before
//                        its first entry (userop.c): a creator that started
//                        before it was forked before any entry existed
//   IORMESH_CLOCK_OUT    the bound userspace's last IORMESH_OP_BOUND took,
//                        which it reads back (a test run returns 32 bits)
//   IORMESH_CLOCK_DRAIN  the drain switch (decision #53): 0 while the
//                        session follows, then the bound at which its drain
//                        stopped the followed processes, set once
//                        (IORMESH_OP_DRAIN, userop.c; iormesh_following,
//                        filter.c)
// An ARRAY, so each access is an inlined lookup.
#define IORMESH_CLOCK_LAST 0
#define IORMESH_CLOCK_EPOCH 1
#define IORMESH_CLOCK_OUT 2
#define IORMESH_CLOCK_DRAIN 3
struct {
    __uint(type, BPF_MAP_TYPE_ARRAY);
    __uint(max_entries, 4);
    __type(key, __u32);
    __type(value, __u64);
} clock_map SEC(".maps");

// drain_sync_map is the drain's barrier (decision #53), never read by a
// program: userspace updates its one element after it set the drain
// switch, and the kernel answers an update of a map-in-map only after a
// grace period (maybe_wait_bpf_programs, upstream since 4.20, checked in
// v5.14), so every program that may have read the switch open has ended
// by then, and its record has its place in the ring before the mark that
// follows (internal/bpf, StopFollowed). The element is drain_sync_inner,
// put there at load and again by each update.
struct iormesh_sync_inner {
    __uint(type, BPF_MAP_TYPE_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, __u32);
} drain_sync_inner SEC(".maps");

struct {
    __uint(type, BPF_MAP_TYPE_ARRAY_OF_MAPS);
    __uint(max_entries, 1);
    __uint(key_size, sizeof(__u32));
    __uint(value_size, sizeof(__u32));
    __array(values, struct iormesh_sync_inner);
} drain_sync_map SEC(".maps") = {
    .values = {[0] = &drain_sync_inner},
};

// activation_stat_map counts what the activation refused or could not do
// (decision #51), per CPU as ringbuf_drop_map:
//   IORMESH_ACT_REFUSED  processes refused: started after their entry's
//                        bound (strangers, or a real child the clock
//                        difference refused; the kernel cannot tell)
//   IORMESH_ACT_NOBOUND  bounds not taken: 16 tries found no unique one,
//                        so a child was lost (also counted as a drop)
//   IORMESH_ACT_WITHDRAWN UNANN words userspace's sweep withdrew: never
//                        activated, and no process at their pid could
//                        (userop.c, IORMESH_OP_WITHDRAW)
#define IORMESH_ACT_REFUSED 0
#define IORMESH_ACT_NOBOUND 1
#define IORMESH_ACT_WITHDRAWN 2
struct {
    __uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
    __uint(max_entries, 3);
    __type(key, __u32);
    __type(value, __u64);
} activation_stat_map SEC(".maps");

// event_map is the ring buffer carrying every event to userspace. max_entries
// is its size in BYTES, and iormesh loads it as written here: its loader
// (internal/bpf/loader.go) does not resize the map and has no flag for it,
// so this line is the one place the size is set. (ior overrides it at load
// time from -mapSize and pins its default to this line with a test; neither
// was lifted.) It is 16 MiB because a smaller buffer drops events whenever
// the consumer pauses for more than a fraction of a millisecond under load;
// such drops are counted (ringbuf_drop_map below).
struct {
    __uint(type, BPF_MAP_TYPE_RINGBUF);
    __uint(max_entries, 1 << 24);
} event_map SEC(".maps");

// pending_filename carries a user-space string pointer from sys_enter to
// sys_exit: the path argument of a syscall whose sys_enter
// bpf_probe_read_user_str faulted (open, stat, access, unlink, rename, ...), so
// the sys_exit handler can read the string once the kernel has faulted the page
// in, and the output buffer of getcwd (outputPathSyscalls in
// internal/generate/classify.go), whose path the kernel only writes during the
// call. pending_filename2 is the same for the second path of the rename/link
// family (newname) and of move_mount (to_pathname); either of the two reads
// can fault, both or neither. For name_to_handle_at, a single-path kind, the
// second slot instead carries the output struct file_handle pointer its exit
// handler reads the returned handle through (ior_stash_pending_handle in
// handle.c). io_uring_register, which captures no path, uses both slots for
// its two ring-fds opcodes: the pointer to the io_uring_rsrc_update array in
// the first and the opcode in the second (ior_stash_ring_fds in iouring.c).
// 0 means "nothing to read" and is the state
// ior_on_syscall_enter leaves behind for every other syscall (the struct is
// zero-initialised there).
//
// emit_event is the enter's verdict for its exit: 1, both records are sent;
// 0, sampling suppressed them and the exit counts the call in the kernel
// aggregate; IORMESH_EMIT_FILTERED, the descriptor filter of a run without
// the file family dropped the call (fdfilter.c, decision #72), and the exit
// neither sends nor counts it; IORMESH_EMIT_HELD, the sampling held the
// call back (sample.c, decision #86): start_ns is its enter, pending_filename
// its descriptor, and iormesh_sample_settles takes the entry at the exit,
// before any other exit hook looks here.
#define IORMESH_EMIT_FILTERED 2
#define IORMESH_EMIT_HELD 3
struct syscall_enter_state {
    __u64 start_ns;
    __u64 pending_filename;
    __u64 pending_filename2;
    __u32 enter_trace_id;
    __u8 emit_event;
};

// count must stay the first field: userspace may read a slot while the
// kernel updates it, the copy runs in ascending address order, and
// ior_update_syscall_aggregate (filter.c) stores count last so that a torn
// read sees count no newer than any other field. Moving count down would let
// a torn read see it ahead of the histogram and book a timed invocation as
// untimed. internal/generate/enterstate_fallback_test.go pins this.
struct syscall_aggregate {
    __u64 count;
    __u64 errors;
    __u64 total_duration_ns;
    __u64 min_duration_ns;
    __u64 max_duration_ns;
    __u64 duration_histogram[8];
};

struct socketpair_ctx {
    __u64 usockvec;
    __s32 family;
    __s32 type;
    __s32 protocol;
};

struct pipe_ctx {
    __u64 upipefd;
    __s32 flags;
};

struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 8192);
    __type(key, __u32);
    __type(value, struct socketpair_ctx);
} socketpair_ctx_map SEC(".maps");

struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 8192);
    __type(key, __u32);
    __type(value, struct pipe_ctx);
} pipe_ctx_map SEC(".maps");

struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 8192);
    __type(key, __u32);
    __type(value, __s32);
} eventfd_flags_map SEC(".maps");

// syscall_enter_state_map carries each tid's in-flight syscall from sys_enter
// to sys_exit. It is bounded, so a write can fail on a host with more threads
// parked in traced syscalls than entries; ior_on_syscall_enter and
// ior_on_syscall_exit (internal/c/filter.c, "Enter state and its two
// fallbacks") keep the aggregate/ring-buffer partition exact when it does.
struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 32768);
    __type(key, __u32);
    __type(value, struct syscall_enter_state);
} syscall_enter_state_map SEC(".maps");

struct {
    __uint(type, BPF_MAP_TYPE_PERCPU_HASH);
    __uint(max_entries, 4096);
    __type(key, __u32);
    __type(value, struct syscall_aggregate);
} syscall_aggregate_map SEC(".maps");

// syscall_sampling_rate_map holds the sampling rate of each enter trace ID
// (task 2s2). It is an ARRAY indexed by the trace ID, not a HASH: every
// traced syscall reads it at sys_enter and again at sys_exit, and an array
// lookup is inlined by the verifier where a hash lookup is a helper call
// (~280 ns per traced syscall in total was measured, a good part of it these
// helper calls). Trace IDs top out near 1900, far below max_entries; an ID
// beyond it looks up NULL and gets the default rate, like an unconfigured one.
//
// An array has no "absent" state - an untouched slot reads 0, which as a
// rate would mean aggregate-only - so a slot stores rate + 1 and 0 means
// "not configured, use the default rate 1" (ior_sampling_rate decodes it;
// ior encodes it in applySyscallSamplingRates,
// ior internal/syscall_aggregate_consumer.go). iormesh's userspace never
// writes this map, so every slot reads 0 and every traced syscall runs at
// the default rate 1.
struct {
    __uint(type, BPF_MAP_TYPE_ARRAY);
    __uint(max_entries, 4096);
    __type(key, __u32);
    __type(value, __u32);
} syscall_sampling_rate_map SEC(".maps");

// ringbuf_drop_map counts events lost because bpf_ringbuf_reserve() found
// event_map full. A full ring buffer is the kernel-side symptom of userspace
// backpressure (the libbpfgo ring-buffer callback blocks on a full Go channel),
// and without this counter those losses are completely silent.
//
// PERCPU_ARRAY with a single slot: the increment sits on the hot drop path, so
// each CPU bumps its own private u64 without contention; userspace sums the
// per-CPU values when reporting. The add is atomic all the same, because a
// raw tracepoint program's run can interrupt another program's on the same
// CPU (ior_count_ringbuf_drop, filter.c; decision #71).
struct {
    __uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, __u64);
} ringbuf_drop_map SEC(".maps");

// struct iormesh_rw_slot is one aggregation key of a thread: the read or
// write calls (trace_id, the enter id; 0 marks a free slot) on one fd
// instance (fd plus its file identity). streak counts the key's consecutive
// hot calls sent individually so far; count, bytes, latency_ns and first_ns
// describe the folded calls not flushed yet (count 0: nothing pending).
// last_ns is the exit time of the key's latest call, folded or not, which
// tells whether the next call continues a hot loop (rwagg.c).
struct iormesh_rw_slot {
    __u64 first_ns;
    __u64 last_ns;
    __u64 bytes;
    __u64 latency_ns;
    __s32 fd;
    __u32 file_ident;
    __u32 trace_id;
    __u32 streak;
    __u32 count;
    __u32 reserved;
};

// iormesh_index_mask(idx, n) is idx & (n - 1) for an n that is a power of two,
// computed so that the verifier sees the bound on the very register that
// indexes the array. A plain `if (idx >= n) return; a[idx]` is not enough:
// clang may test a zero-extended copy of idx and index with the unchecked
// original, which the verifier rejects as an unbounded access (Debian clang
// 19.1.7 does this in iormesh_rw_on_exit; the el9 5.14 and the 7.x verifiers
// both refuse it; task il4). A mask after the check alone does not fix that
// either, since clang drops a mask it can prove redundant. barrier_var hides
// idx's range from clang, so the mask stays and is applied to the indexing
// register itself. Callers keep their range check where an out-of-range idx
// means "no slot"; the mask never changes an in-range value.
#define iormesh_index_mask(idx, n)                                                                                   \
    ({                                                                                                                 \
        _Static_assert(((n) & ((n) - 1)) == 0, "iormesh_index_mask needs a power of two");                           \
        __u32 __iormesh_idx = (idx);                                                                                   \
        barrier_var(__iormesh_idx);                                                                                    \
        __iormesh_idx & ((n) - 1);                                                                                     \
    })

// iormesh_index_clamp(idx, max) is min(idx, max) for a bound that is not one
// less than a power of two, where iormesh_index_mask cannot keep the value:
// fdname.c's name length, at most IOR_FD_NAME_LENGTH - 1 = 67 (task ll4). The
// compare and the move are inline asm, so the jump the verifier learns the
// bound from tests the very register the macro returns, and clang can
// neither move the test to a copy nor drop it as redundant. Copies made after
// it carry the bound with them. max must be a compile-time constant (an
// immediate); idx is widened to 64 bits first, so the upper half the 64-bit
// compare sees is zero.
#define iormesh_index_clamp(idx, max)                                                                                \
    ({                                                                                                                 \
        __u64 __iormesh_val = (idx);                                                                                   \
        asm volatile("if %[v] <= %[m] goto +1; %[v] = %[m]" : [v] "+r"(__iormesh_val) : [m] "i"(max));                \
        __iormesh_val;                                                                                                 \
    })

// IORMESH_RW_SLOTS is how many keys one thread aggregates at once: a copy
// loop needs two (read one fd, write another), the syscall burst too (a
// write fd and a read fd), a two-way proxy four. A fifth key evicts the
// least recently used one, flushing it first.
#define IORMESH_RW_SLOTS 4

// struct iormesh_rw_state is one thread's rw_agg_map value. cur_* describe
// the read or write in flight: its slot + 1 (0 = none), its enter time, fd
// and file identity, and whether its enter record was held back
// (cur_held), in which case its exit either folds it or sends the enter it
// owes. pid is the thread's tgid, which every record flushed from here
// carries. internal/bpf parses this layout at session end (aggregate.go);
// 256 bytes, no implicit padding.
struct iormesh_rw_state {
    struct iormesh_rw_slot slot[IORMESH_RW_SLOTS];
    __u64 cur_enter_ns;
    __u32 cur_slot;
    __u32 cur_held;
    __s32 cur_fd;
    __u32 cur_ident;
    __u32 pid;
    __u32 reserved;
};

// rw_agg_map holds the aggregation state of every traced thread that made a
// read or write (rwagg.c, decision #25). Modelled on ior's
// syscall_aggregate_map above, which sums a syscall's calls in the kernel so
// userspace need not see each one; here the sums are per thread and fd and
// are flushed into event_map as rw_aggregate_event records instead of being
// polled, so every folded call still reaches the trace, in its thread's
// order. Entries are removed when their thread exits or execs. A full map
// (8192 threads with live entries) only stops aggregating for the threads
// that found no entry: their calls are sent one by one, as without
// aggregation.
struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 8192);
    __type(key, __u32);
    __type(value, struct iormesh_rw_state);
} rw_agg_map SEC(".maps");

// rw_agg_stop is the session end's switch for rw_agg_map (rwagg.c): userspace
// writes 1 into its one slot before it handles the last records in flight
// and reads the map, and from then on no hook folds or flushes, so the sums
// it reads can no longer also reach the ring buffer (or change under the
// read). An ARRAY, so the per-call check is an inlined lookup.
struct {
    __uint(type, BPF_MAP_TYPE_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, __u32);
} rw_agg_stop SEC(".maps");

// stack_map holds the distinct user stacks of syscall enters (stack.c, M2
// step 9; iormesh run -native-stacks). bpf_get_stackid hashes a stack into
// one of max_entries buckets and returns the bucket as its id; a stack
// already there gets the same id (so the map deduplicates and userspace
// reads each stack once), another stack hashing to an occupied bucket gets
// -EEXIST. No BPF_F_REUSE_STACKID: overwriting a bucket would change what
// an id already in the trace stands for, so an id stays valid for the whole
// session; a colliding stack is sent inline instead (struct
// stack_inline_event, stack.c). IORMESH_STACK_DEPTH is in types.h.
// Preallocated: about 4.3 MB here, which is why userspace shrinks it to one
// entry when native stacks are off (internal/bpf, Config.NativeStacks).
struct {
    __uint(type, BPF_MAP_TYPE_STACK_TRACE);
    __uint(max_entries, 8192);
    __uint(key_size, sizeof(__u32));
    __uint(value_size, IORMESH_STACK_DEPTH * sizeof(__u64));
} stack_map SEC(".maps");

// iormesh_exe_key names an executable. Its size tells an upgraded program
// from the old one whose inode number it was given.
struct iormesh_exe_key {
    __u64 ino;
    __u64 dev;
    __u64 size;
};

// code_stack_pending is one CPU's note from an enter handler that sent an
// enter to the program that sends the code behind it (codestack.c, decision
// #91). Both run for the same syscall with preemption off, so one slot per
// CPU is enough.
struct iormesh_code_pending {
    __u64 pid_tgid;
    __u64 time;
    __u32 pid;
    __u32 tid;
    __u32 armed;
    __u32 reserved;
    struct iormesh_exe_key exe; // set by handle_code_stack
};

struct {
    __uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, struct iormesh_code_pending);
} code_pending_map SEC(".maps");

// struct iormesh_lang says how to read the code stack of the processes that
// run one executable. Userspace finds it out from the ELF files (internal/
// langs) and writes it as this array of words; the indexes are IORMESH_L_*
// (codestack.c) and internal/langs' field order, held together by a test.
#define IORMESH_LANG_WORDS 48
struct iormesh_lang {
    __u64 w[IORMESH_LANG_WORDS];
};

// lang_exe_map holds an executable's struct iormesh_lang by its inode. A
// zero entry is one userspace was asked about (lang_exe_event) and has not
// answered yet: its stacks are copied, which works for any native code.
struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 4096);
    __uint(map_flags, BPF_F_NO_PREALLOC);
    __type(key, struct iormesh_exe_key);
    __type(value, struct iormesh_lang);
} lang_exe_map SEC(".maps");

// lang_zero_map is the zero entry's source: too big for the BPF stack.
struct {
    __uint(type, BPF_MAP_TYPE_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, struct iormesh_lang);
} lang_zero_map SEC(".maps");

struct iormesh_image_key {
    __u32 pid;
    __u32 reserved;
    __u64 image;
};

// lang_base_map caches where a process image loaded the interpreter's
// shared library.
struct {
    __uint(type, BPF_MAP_TYPE_LRU_HASH);
    __uint(max_entries, 4096);
    __type(key, struct iormesh_image_key);
    __type(value, __u64);
} lang_base_map SEC(".maps");

struct iormesh_code_key {
    __u32 pid;
    __u32 reserved;
    __u64 image;
    __u64 id;
};

// lang_seen_map holds the code objects already described to userspace. An
// evicted one is only described again.
struct {
    __uint(type, BPF_MAP_TYPE_LRU_HASH);
    __uint(max_entries, 65536);
    __type(key, struct iormesh_code_key);
    __type(value, __u32);
} lang_seen_map SEC(".maps");

// code_walk_map is one CPU's interpreter stack while it is read.
struct iormesh_code_walk {
    __u64 frame; // the next frame's address
    __u64 end;   // Ruby: where the frames end
    struct lang_stack_event ev;
};

struct {
    __uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, struct iormesh_code_walk);
} code_walk_map SEC(".maps");

// code_stack_progs are codestack.c's walkers by IORMESH_KIND_*.
struct {
    __uint(type, BPF_MAP_TYPE_PROG_ARRAY);
    __uint(max_entries, 8);
    __type(key, __u32);
    __type(value, __u32);
} code_stack_progs SEC(".maps");

// code_stack_skip counts the enters that got no stack copy because the ring
// buffer was filling up (codestack.c).
struct {
    __uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, __u64);
} code_stack_skip SEC(".maps");

// IORMESH_JAVA_MARK_DEPTH is how many nested hooked natives one thread's mark
// keeps (javamark.c). Hooked natives are leaves (S1 rule 1): they nest only
// when a native's JVM work runs Java code that calls another (an exception
// class loaded from a JAR), so 4 is room to spare; deeper, the mark says
// "unknown" until the thread is out of every native again.
#define IORMESH_JAVA_MARK_DEPTH 4

// struct iormesh_java_frame is one hooked native a thread is inside: the
// attach cookie of its uprobe (the native's id, set by userspace), its entry
// time on CLOCK_MONOTONIC and the user stack pointer at the entry, which
// tells the return probe which frames it ends (javamark.c).
struct iormesh_java_frame {
    __u64 cookie;
    __u64 entry;
    __u64 sp;
};

// struct iormesh_java_mark is one thread's stack of hooked natives, innermost
// at depth - 1. lost is set when a native was entered with the stack full:
// its frame is not kept, so the innermost native is unknown until the stack
// empties again.
struct iormesh_java_mark {
    __u32 depth;
    __u32 lost;
    struct iormesh_java_frame frames[IORMESH_JAVA_MARK_DEPTH];
};

// java_mark_map holds the Java mark per thread id (javamark.c, M3, task td4).
// An entry is made by a thread's first hooked native and kept, empty, after
// the native returns - an update in place is cheaper than an insert and a
// delete per call - until the thread exits (exec.c). LRU: should the threads
// that ever called a native outgrow it, the least recently used entry goes;
// a thread that loses its entry inside a native loses its mark, and its
// syscalls stay unattributed (never misattributed). 104 bytes a value, about
// 1.7 MB preallocated, which is why userspace shrinks it to one entry when
// the mark is off (internal/bpf, Config.JavaMarks).
struct {
    __uint(type, BPF_MAP_TYPE_LRU_HASH);
    __uint(max_entries, 16384);
    __type(key, __u32);
    __type(value, struct iormesh_java_mark);
} java_mark_map SEC(".maps");

// The sampling's maps (sample.c, decision #86).
//
// struct iormesh_sample_ctl says how much of the traffic is sent call by
// call. Userspace writes the one slot of sample_ctl_map
// (internal/bpf/sampling.go, the same layout), the kernel only reads it. A
// threshold is compared with 32 bits of a hash or a random number:
// IORMESH_SAMPLE_ALL sends every call, 0 none.
#define IORMESH_SAMPLE_ALL 0xffffffffU
struct iormesh_sample_ctl {
    __u32 net_threshold;  // stream sockets
    __u32 file_threshold; // every other descriptor
    __u32 flags;          // IORMESH_SAMPLE_F_*
    __u32 reserved;
    __u64 slow_ns;     // a held call that took this long is sent; 0: never
    __u64 wall_off_ns; // CLOCK_REALTIME minus the boot clock
    __u64 brake_bytes; // unread ring bytes above which every call is held
};

struct {
    __uint(type, BPF_MAP_TYPE_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, struct iormesh_sample_ctl);
} sample_ctl_map SEC(".maps");

// sample_port_map: port (host order) -> IORMESH_SAMPLE_PORT_*, what
// userspace asked for a connection with that port at either end.
struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 256);
    __type(key, __u16);
    __type(value, __u32);
} sample_port_map SEC(".maps");

// sample_armed_map: 1 once any call was held. Until then no exit looks for
// a held call and no close for sums, so a session that never samples pays
// one array lookup per data call and nothing else.
struct {
    __uint(type, BPF_MAP_TYPE_ARRAY);
    __uint(max_entries, 1);
    __type(key, __u32);
    __type(value, __u32);
} sample_armed_map SEC(".maps");

// struct iormesh_sample_slot sums the held calls of one syscall on one
// descriptor. Several CPUs add to it at once, so every field moves by an
// atomic. IORMESH_SAMPLE_SLOTS syscalls per descriptor: a connection sees
// two or three; a call of a fifth kind is sent, not summed.
#define IORMESH_SAMPLE_SLOTS 4
struct iormesh_sample_slot {
    __u64 count;
    __u64 bytes;
    __u64 latency_ns;
    __u64 first_ns; // the first call's enter, 0 with no calls
    __u64 last_ns;  // the last call's exit
    __u64 trace_id; // the syscall's enter trace id, 0: free (64 bits wide
                    // since the kernel's compare-and-exchange here is)
};

struct iormesh_sample_key {
    __u32 pid;
    __s32 fd;
};

struct iormesh_sample_sums {
    struct iormesh_sample_slot slot[IORMESH_SAMPLE_SLOTS];
};

// sample_sum_map holds the sums until they are sent. An entry lives as long
// as its process (sample.c says why it is not deleted sooner), so the map
// bounds the descriptors in use by all traced processes together. A call
// that finds no room is sent like an unsampled one.
struct {
    __uint(type, BPF_MAP_TYPE_HASH);
    __uint(max_entries, 65536);
    __type(key, struct iormesh_sample_key);
    __type(value, struct iormesh_sample_sums);
} sample_sum_map SEC(".maps");

// sample_pid_map: pid -> the highest descriptor it has sums for, which is
// how far its exit and exec have to look. LRU: a lost entry only leaves the
// sums to userspace's sweep.
struct {
    __uint(type, BPF_MAP_TYPE_LRU_HASH);
    __uint(max_entries, 16384);
    __type(key, __u32);
    __type(value, __u32);
} sample_pid_map SEC(".maps");

// sample_stat_map counts what the sampling did, per CPU, read by userspace.
#define IORMESH_SAMPLE_STAT_SUMMED 0 // held calls that went into a sum
#define IORMESH_SAMPLE_STAT_BRAKED 1 // calls held because the ring was filling
#define IORMESH_SAMPLE_STAT_ERRORS 2 // held calls sent since they failed
#define IORMESH_SAMPLE_STAT_SLOW 3   // held calls sent since they were slow
struct {
    __uint(type, BPF_MAP_TYPE_PERCPU_ARRAY);
    __uint(max_entries, 4);
    __type(key, __u32);
    __type(value, __u64);
} sample_stat_map SEC(".maps");
