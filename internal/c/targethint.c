//+build ignore

// Target hints: a bitmap in front of target_map (task 9f4, decision #25).
//
// Why: filter() runs at the enter and the exit of every traced kind's
// syscall of every task on the host, and nearly all of them belong to no
// target. Its target_map lookup was the largest single BPF cost such a
// bystander call paid: perf on a close(-1) loop beside a tracer attributed
// ~21 % of the call's kernel instructions to __htab_map_lookup_elem and its
// bucket walk, and the hint took 109 of the ~1000 instructions the tracer
// added per call (task 9f4, s3-overhead.md). A bit per pid answers "surely
// not a target" with one inlined array access; only a set bit goes on to the
// hash lookup, which stays the authority (state, gap counting). A bit set
// without an entry - a pid userspace removed, an adoption that wrote
// nothing - costs only that lookup, and so does the bit of a dismissed
// exec, whose entry stays with a NONE word until its process exits (maps.h,
// target_map); an entry without a bit would be a target nobody
// traces, and one no exit removes, so every insert sets the bit first, and
// userspace's, which can meet the process's exit hook, again after it
// (userop.c, iormesh_adopt, task qu4).
//
// One bitmap, written by the kernel's hooks and by userspace alike: the
// task_newtask handler sets a child's bit before the child exists, the
// exec watch its own process's, userspace's adoptions through the test-run
// op (userop.c), and sched_process_exit clears it when the group is dead.
// Every write is an atomic or or and (decision #51, Linux 5.12's floor,
// #50), so a word's other bits, other processes', are kept whoever writes
// at once, and a second clear or set changes nothing. The plain add before
// was exact only for one writer of a bit at a time: two threads taking the
// group for dead at once (exec.c, ior_exit_group_dead) subtracted twice and
// borrowed from the next set bit. A bit is cleared only by the group-dead
// exit of a process of its pid, after its entries are removed: no other
// process can have that pid before this one is released, and every later
// entry sets the bit before it is inserted, so no live process's bit is
// ever cleared. That exit removes the entries again after the clear, and
// userspace sets the bit again after its insert, so an entry written while
// the hook runs is removed or has its bit: none is left behind a clear bit
// (exec.c, iormesh_forget_target). A bit left set costs one lookup until
// the pid's next process exits.
//
// Keys are target_map's and follow_map's (decision #48): pids in the
// tracer's PID namespace (pidns.c).

// IORMESH_HINT_KERN_WORDS covers PID_MAX_LIMIT (4194304, 2^22) at 64 pids a
// word: 512 KiB. A pid beyond it is never ruled out.
#define IORMESH_HINT_KERN_WORDS (1U << 16)

struct {
    __uint(type, BPF_MAP_TYPE_ARRAY);
    __uint(max_entries, IORMESH_HINT_KERN_WORDS);
    __type(key, __u32);
    __type(value, __u64);
} target_hint_kern SEC(".maps");

// iormesh_hint_kern_word is pid's word of the bitmap, NULL for a pid beyond
// it.
static __always_inline __u64 *iormesh_hint_kern_word(__u32 pid) {
    __u32 w = pid >> 6;

    if (w >= IORMESH_HINT_KERN_WORDS)
        return NULL;
    return bpf_map_lookup_elem(&target_hint_kern, &w);
}

// iormesh_target_hint reports whether pid may be in target_map; 0 means it
// surely is not.
static __always_inline int iormesh_target_hint(__u32 pid) {
    __u64 bit = 1ULL << (pid & 63);
    __u64 *k = iormesh_hint_kern_word(pid);

    return !k || (*k & bit);
}

// iormesh_hint_set sets pid's bit, before its entry is inserted. The test
// only spares the atomic write when the bit is set already.
static __always_inline void iormesh_hint_set(__u32 pid) {
    __u64 bit = 1ULL << (pid & 63);
    __u64 *k = iormesh_hint_kern_word(pid);

    if (k && !(*k & bit))
        __sync_fetch_and_or(k, bit);
}

// iormesh_hint_clear clears pid's bit at its process's group-dead exit,
// after its entries are removed and before they are removed once more
// (iormesh_forget_target).
static __always_inline void iormesh_hint_clear(__u32 pid) {
    __u64 bit = 1ULL << (pid & 63);
    __u64 *k = iormesh_hint_kern_word(pid);

    if (k && (*k & bit))
        __sync_fetch_and_and(k, ~bit);
}
