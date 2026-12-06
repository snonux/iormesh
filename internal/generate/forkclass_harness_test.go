package generate

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The class of a new process (decision #48) and its word (decision #51)
// come from the fork hook, iormesh_on_newtask, and its helpers in exec.c,
// which read the maps with filter.c's tests. As in
// targethint_harness_test.go, the real functions are compiled with the host
// C compiler against simulated maps, and each regression below must fail a
// scenario. That also covers what a root test cannot force: userspace
// acting between two of the hook's map calls, and the map reusing an
// element between a lookup and an exchange. The bound is activate.c's own
// iormesh_take_bound on a simulated clock whose value repeats eight reads
// long, so plain clock reads would repeat; the activation itself is
// simulated: a word activates if the process started at or before its
// time, and is withdrawn otherwise. The exec watch's words (exec.c) are
// here too, as they are written with the same map calls.

// forkClassHarnessTemplate simulates target_map and follow_map, which have
// room for two entries each, and one bit per pid for both hint bitmaps.
// target_map's elements are a pool, and each pid's is a slot of it, so that
// one element can pass to another pid. It reads one line per scenario,
//
//	<creator> <creator's entry> <child's entry> <others> <at> <mode>
//
// runs the hook for a new process, and prints the class in its record (x:
// none), the child's entries after it, the class the child's first event
// activates, how many children the budget refused, the drops, the refused
// activations, and the records submitted and discarded. An entry is n
// (none), t (target), f (followed), p (pending) or b (target and
// followed), all bare TRACED words with no start as userspace's AddTarget
// writes them, u (a target taken on, UNANN with a bound), and a capital N
// is none with the hint bit set. others is how many other entries there
// are in each map, as two digits. mode is 0, or 1 for a full ring buffer,
// or 2 for no bound to be had: then before the hook's map call number at
// (0: never), userspace takes the child on as a target, with a bound after
// its start. In mode 3, before that map call, userspace takes the creator
// on again: its TRACED words become UNANN with a bound after its start (an
// adoption's re-arm). In mode 5, before that map call, userspace promotes
// the creator (decision #52): its target_map word becomes UNANN(60), a
// bound after its start; in mode 6 UNANN(40), a word an earlier process of
// its pid was given, before this one's start. Mode 9 is mode 5, and two
// map calls later another thread of the creator activates that word: it
// becomes TRACED(45), and that thread deletes the creator's followed
// element (review K1 of task oq4). Mode 13 is mode 9 for a creator whose
// followed element has a link of its own, one step to a target (task
// ps4): a walk that found the element would place the child by that link,
// so only one that finds it gone looks at the creator's own word for it.
// In modes 7, 8, 10, 11 and 12, at is the length of a chain of links from
// the creator to a target (sim_chain); userspace does nothing, and in mode
// 12 the last ancestor activates its own word during the walk (sim_top).
// In mode 4, at the at-th exchange on the child's
// target_map element, the map has reused that element: it was deleted and
// given to pid 201 with a new bound, and the child's key was inserted
// again, in another element, with another; the line then ends with = if
// pid 201's word is untouched, or ! if the hook wrote it. The child is pid
// 200 and started at 50; a creator at 45, after the session's epoch (40),
// but pid 99 at 10. Bounds are 101 and later.
//
// With the arguments "filter" or "class" and a number, it runs sim_read
// instead, with "watch", sim_watch, and with "link", sim_link, which
// activates the child's word with activate.c's own iormesh_act_word, for
// the creator its record names (decision #52).
const forkClassHarnessTemplate = `#include <stdio.h>
#include <string.h>

typedef unsigned int __u32;
typedef unsigned long long __u64;
#ifndef __always_inline
#define __always_inline inline __attribute__((always_inline))
#endif
#define __noinline __attribute__((noinline))
#define BPF_ANY 0
#define BPF_NOEXIST 1
#define IOR_E2BIG 7
#define CHILD 200
#define OTHER 201
#define MOVED 300
#define ROOM 2
#define EXEC_ARGV_EVENT 1

struct iormesh_target {
    __u64 word;
    __u32 gap;
    __u32 pad;
};

struct iormesh_followed {
    __u64 word;
    __u64 link_bound;
    __u64 creator_start;
    __u32 creator_pid;
    __u32 pad;
};

#define ACTIVATION_EVENT 1
#define REFUSAL_EVENT 2
struct activation_event {
    __u32 event_type;
    __u32 trace_id;
    __u64 time;
    __u32 pid;
    __u32 class;
    __u64 start;
    __u64 bound;
    __u32 creator_pid;
    __u32 reserved;
    __u64 creator_start;
};

%s

// A word of 0 (NONE at time 0) is no entry here. SIM_T is pid's element.
#define SIM_T(pid) sim_tpool[sim_tslot[pid]]
#define SIM_STATE(pid) IORMESH_WORD_STATE(SIM_T(pid).word)
#define SIM_TRACED IORMESH_WORD(IORMESH_STATE_TRACED, 0)
// SIM_RACE says mode m promotes the creator and then activates its word
// from another thread (modes 9 and 13).
#define SIM_RACE(m) ((m) == 9 || (m) == 13)
// SIM_DRAIN is mode 14: before map call at, userspace sets the drain switch
// (decision #53).
#define SIM_DRAIN 14

static int IORMESH_FOLLOWED = 1, IORMESH_EXEC_WATCH = 1;
static int target_map, follow_map, follow_refused_map;
static struct iormesh_target sim_tpool[512];
static int sim_tslot[256];
static struct iormesh_followed sim_followed[256];
static __u32 sim_hint[256];
static __u64 sim_refused, sim_last = 100, sim_epoch = 40, sim_reads, sim_other;
static int sim_drops, sim_at, sim_calls, sim_mode, sim_act_refused, sim_writes, sim_reused, sim_foreign;
static char sim_user;

// sim_reuse is mode 4's reuse of the child's element (below the functions,
// as it takes bounds).
static void sim_reuse(void);

// sim_moment is before each write of a word through a pointer: the at-th
// one on the child's element in mode 4 finds it reused.
static void sim_moment(__u64 *p) {
    if (sim_mode != 4 || sim_reused || p != &SIM_T(CHILD).word || ++sim_writes != sim_at)
        return;
    sim_reuse();
}

// sim_cas is the compare-and-exchange; one that succeeds on the element
// the child's key had before the reuse wrote another pid's word.
static __u64 sim_cas(__u64 *p, __u64 old, __u64 new) {
    __u64 cur;

    sim_moment(p);
    cur = *p;
    if (cur != old)
        return cur;
    *p = new;
    if (sim_reused && p == &SIM_T(OTHER).word)
        sim_foreign = 1;
    return cur;
}
#define __sync_val_compare_and_swap(p, old, new) sim_cas((p), (old), (new))

// The boot clock: each value lasts eight reads, or forever in mode 2.
static __u64 bpf_ktime_get_boot_ns(void) {
    return sim_mode == 2 ? 100 : 100 + sim_reads++ / 8;
}

static void iormesh_act_count(__u32 i) {
    (void)i;
}

// What iormesh_on_newtask and activate.c need besides the maps. The ring
// buffer gives one record, or none if it is full.
struct task_newtask_event {
    __u32 pid;
};
static const __u32 IOR_PID_FILTER = -1, TID_FILTER = -1;
static union {
    struct task_newtask_event fork;
    struct activation_event act;
} sim_event;
static int event_map, sim_emitted, sim_discarded, sim_submitted, sim_cls = -1;

static void bpf_ringbuf_submit(void *ev, __u64 flags) {
    (void)ev, (void)flags;
    sim_submitted++;
}

static int iormesh_start_known(void) {
    return 1;
}

static void iormesh_widen(void) {
}
static __u32 sim_creator;

static __u64 iormesh_current_pid_tgid(void) {
    return (__u64)sim_creator << 32 | sim_creator;
}

static __u64 iormesh_current_start(void) {
    return sim_creator == 99 ? 10 : sim_creator == 1 ? 1 : 45;
}

static __u64 bpf_get_current_task(void) {
    return 0;
}

static void iormesh_rw_flush(__u32 tid) {
    (void)tid;
}

// sim_drain is the drain switch (decision #53), 0 until mode 14 sets it.
static __u64 sim_drain;

static __u64 *iormesh_clock(__u32 i) {
    if (i == IORMESH_CLOCK_DRAIN)
        return &sim_drain;
    return i == IORMESH_CLOCK_EPOCH ? &sim_epoch : i == IORMESH_CLOCK_LAST ? &sim_last : NULL;
}

static void *bpf_ringbuf_reserve(void *map, __u64 size, __u64 flags) {
    (void)map, (void)size, (void)flags;
    return sim_mode == 1 ? NULL : &sim_event;
}

static void bpf_ringbuf_discard(void *ev, __u64 flags) {
    (void)ev, (void)flags;
    sim_discarded++;
}

static void ior_emit_task_newtask(__u32 child_pid, __u32 child_tid, __u64 clone_flags, __u32 creator_pid,
                                  __u32 scope_flags, __u64 bound, struct task_newtask_event *ev) {
    (void)child_pid, (void)child_tid, (void)clone_flags, (void)creator_pid, (void)bound, (void)ev;
    sim_cls = scope_flags >> IORMESH_CLASS_SHIFT;
    sim_emitted++;
}

static int sim_count(int followed) {
    int n = 0;

    for (int i = 0; i < 256; i++)
        n += followed ? sim_followed[i].word != 0 : SIM_T(i).word != 0;
    return n;
}

static const struct iormesh_followed sim_no_followed;

// sim_rearm is an adoption's re-arm of a TRACED word, with a bound after
// the creator's start.
static void sim_rearm(__u64 *w) {
    if (IORMESH_WORD_STATE(*w) == IORMESH_STATE_TRACED)
        *w = IORMESH_WORD(IORMESH_STATE_UNANN, 70);
}

// sim_step is before each map call of the hook. Userspace takes the child
// on (a, a bound after its start), or moves it from followed to target (r,
// for the readers), or takes the creator on again (c, mode 3), or promotes
// the creator (p, modes 5, 6, 9 and 13: its target_map word becomes UNANN
// with a bound at or after its start, or, in mode 6, one an earlier
// process of its pid had, before its start). In modes 9 and 13, two calls
// later, another thread of the creator activates the word and frees its
// followed slot.
static void sim_step(void) {
    ++sim_calls;
    if (SIM_RACE(sim_mode) && sim_at && sim_calls == sim_at + 2) {
        SIM_T(sim_creator).word = IORMESH_WORD(IORMESH_STATE_TRACED, 45);
        sim_followed[sim_creator] = sim_no_followed;
        return;
    }
    if (sim_calls != sim_at || !sim_user)
        return;
    if (sim_user == 'd') {
        sim_drain = 101;
        return;
    }
    if (sim_user == 'p') {
        SIM_T(sim_creator).word = IORMESH_WORD(IORMESH_STATE_UNANN, sim_mode == 6 ? 40 : 60);
        return;
    }
    if (sim_user == 'c') {
        sim_rearm(&SIM_T(sim_creator).word);
        sim_rearm(&sim_followed[sim_creator].word);
        return;
    }
    sim_hint[CHILD] = 1;
    if (sim_user == 'r') {
        SIM_T(CHILD).word = SIM_TRACED;
        sim_followed[CHILD] = sim_no_followed;
        return;
    }
    SIM_T(CHILD).word = IORMESH_WORD(IORMESH_STATE_UNANN, 60);
}

// sim_top is the last ancestor of sim_chain's links, and sim_top_start its
// start. In mode 12 it activates its own target word, which deletes its
// followed element, just before the first lookup of that element: after
// the walk read its UNANN target word, before it looks at its followed
// one (task ps4).
static __u32 sim_top;
static __u64 sim_top_start;

static void *bpf_map_lookup_elem(void *map, const void *key) {
    __u32 pid = *(const __u32 *)key;

    if (map == &follow_refused_map)
        return &sim_refused;
    if (sim_mode == 12 && map == &follow_map && pid == sim_top && sim_followed[pid].word) {
        SIM_T(pid).word = IORMESH_WORD(IORMESH_STATE_TRACED, sim_top_start);
        sim_followed[pid] = sim_no_followed;
    }
    sim_step();
    if (map == &target_map)
        return SIM_T(pid).word ? &SIM_T(pid) : NULL;
    return sim_followed[pid].word ? &sim_followed[pid] : NULL;
}

static long bpf_map_update_elem(void *map, const void *key, const void *value, __u64 flags) {
    __u32 pid = *(const __u32 *)key;
    int followed = map == &follow_map, there;

    sim_step();
    there = followed ? sim_followed[pid].word != 0 : SIM_T(pid).word != 0;
    if (there && flags == BPF_NOEXIST)
        return -IOR_EEXIST;
    // Mode 13's target_map has room for one more: the link's target.
    if (!there && sim_count(followed) >= ROOM + (!followed && sim_mode == 13))
        return -IOR_E2BIG;
    if (followed)
        sim_followed[pid] = *(const struct iormesh_followed *)value;
    else
        SIM_T(pid) = *(const struct iormesh_target *)value;
    return 0;
}

static long bpf_map_delete_elem(void *map, const void *key) {
    __u32 pid = *(const __u32 *)key;

    sim_step();
    if (map == &follow_map)
        sim_followed[pid] = sim_no_followed;
    else
        SIM_T(pid).word = 0;
    return 0;
}

static int iormesh_target_hint(__u32 pid) {
    return sim_hint[pid];
}

static void iormesh_hint_set(__u32 pid) {
    sim_hint[pid] = 1;
}

static void ior_count_ringbuf_drop(void) {
    sim_drops++;
}

// iormesh_emit_argv is the exec watch's record: it fails, counted as a
// drop, if the ring is full.
static int iormesh_emit_argv(void *ctx, __u32 fname_off, __u32 pid, __u32 tid, __u32 type, __u64 now) {
    (void)ctx, (void)fname_off, (void)pid, (void)tid, (void)type, (void)now;
    if (sim_mode != 1)
        return 0;
    ior_count_ringbuf_drop();
    return -1;
}

// sim_act_word is activate.c's check of one word for a process that
// started at 50: TRACED(50), or withdrawn.
static int sim_act_word(__u64 *wp) {
    __u64 bound = IORMESH_WORD_TIME(*wp);

    if (IORMESH_WORD_STATE(*wp) != IORMESH_STATE_UNANN)
        return 0;
    if (50 <= bound) {
        *wp = IORMESH_WORD(IORMESH_STATE_TRACED, 50);
        return 1;
    }
    *wp = IORMESH_WORD(IORMESH_STATE_NONE, bound);
    sim_act_refused++;
    return 0;
}

// iormesh_activate is activate.c's, simulated.
static __u32 iormesh_activate(__u32 pid, __u64 task, __u32 own) {
    (void)task, (void)own;
    if (sim_act_word(&SIM_T(pid).word))
        return IORMESH_CLASS_TARGET;
    if (sim_act_word(&sim_followed[pid].word))
        return IORMESH_CLASS_FOLLOWED;
    return SIM_STATE(pid) == IORMESH_STATE_TRACED ? IORMESH_CLASS_TARGET : 0;
}

%s

// sim_reuse: the map gives the child's element to pid 201, with a new
// bound, and inserts the child's key again in another element, with
// another.
static void sim_reuse(void) {
    sim_reused = 1;
    sim_tslot[OTHER] = sim_tslot[CHILD];
    sim_hint[OTHER] = 1;
    SIM_T(OTHER).word = IORMESH_WORD(IORMESH_STATE_UNANN, iormesh_take_bound());
    sim_other = SIM_T(OTHER).word;
    sim_tslot[CHILD] = MOVED;
    SIM_T(CHILD).word = IORMESH_WORD(IORMESH_STATE_UNANN, iormesh_take_bound());
}

static void sim_put(__u32 pid, char entry) {
    sim_hint[pid] = entry != 'n';
    if (entry == 't' || entry == 'b')
        SIM_T(pid).word = SIM_TRACED;
    if (entry == 'p')
        SIM_T(pid).word = IORMESH_WORD(IORMESH_STATE_PENDING, 1);
    if (entry == 'u')
        SIM_T(pid).word = IORMESH_WORD(IORMESH_STATE_UNANN, iormesh_take_bound());
    if (entry == 'f' || entry == 'b')
        sim_followed[pid].word = SIM_TRACED;
    if (entry == 'l') {
        sim_followed[pid].word = SIM_TRACED;
        sim_followed[pid].link_bound = 7;
        sim_followed[pid].creator_start = 7;
        sim_followed[pid].creator_pid = 77;
    }
}

// sim_chain gives the creator (100, started at 45) a followed word with a
// link to an ancestor, which has one to the next, depth links long
// (decision #52's walk): the last ancestor has a target word, TRACED with
// its own start (mode 7), or with another process's (mode 8), or UNANN
// with a bound after its start: in mode 10 it has exited, and its pid is
// another process's, a target with no followed element; in modes 11 and
// 12 it runs, promoted, and its followed element still holds TRACED with
// its start (in mode 12 until it activates its target word, sim_top).
// Each link's bound is its own process's start plus one, as a fork bound
// comes after the start.
static void sim_chain(int depth, int mode) {
    __u32 pid = 100;
    __u64 start = 45;

    for (int i = 0; i < depth; i++) {
        __u32 up = 150 + i;
        __u64 up_start = 30 - i;

        sim_followed[pid].word = IORMESH_WORD(IORMESH_STATE_TRACED, start);
        sim_followed[pid].link_bound = start + 1;
        sim_followed[pid].creator_pid = up;
        sim_followed[pid].creator_start = up_start;
        pid = up;
        start = up_start;
    }
    SIM_T(pid).word = IORMESH_WORD(IORMESH_STATE_TRACED, mode == 8 ? start + 1 : start);
    if (mode >= 10)
        SIM_T(pid).word = IORMESH_WORD(IORMESH_STATE_UNANN, start + 5);
    if (mode >= 11)
        sim_followed[pid].word = IORMESH_WORD(IORMESH_STATE_TRACED, start);
    sim_top = pid;
    sim_top_start = start;
}

// sim_letter shows a word: T or F traced, U not announced, P pending, N
// withdrawn, or - (none).
static char sim_letter(__u64 w, char traced) {
    static const char letters[] = "NUTP";

    if (!w)
        return '-';
    if (IORMESH_WORD_STATE(w) == IORMESH_STATE_TRACED)
        return traced;
    return letters[IORMESH_WORD_STATE(w)];
}

// sim_read reads a followed process that userspace makes a target before
// the reader's map call number at, and prints the result and the gap.
static int sim_read(int filter, int at) {
    __u32 got;

    sim_put(CHILD, 'f');
    sim_at = at;
    sim_user = 'r';
    got = filter ? iormesh_filter_tgid(CHILD) : iormesh_entry_class(CHILD);
    if (sim_at > sim_calls)
        printf("userspace did not act in the reader's %%d map calls: ", sim_calls);
    printf("%%u %%u\n", got, SIM_T(CHILD).gap);
    return 0;
}

// sim_watch runs the exec watch for the child, which has the entry given,
// and in which userspace takes the child on before map call number at. It
// prints the child's target_map word and the drops.
static int sim_watch(void) {
    char entry;

    if (scanf(" %%c %%d %%d", &entry, &sim_at, &sim_mode) != 3)
        return 1;
    sim_put(CHILD, entry);
    sim_user = 'a';
    iormesh_watch_exec(NULL, 0, CHILD, CHILD);
    if (sim_at > sim_calls)
        printf("userspace did not act in the watch's %%d map calls: ", sim_calls);
    printf("%%c %%d\n", sim_letter(SIM_T(CHILD).word, 'T'), sim_drops);
    return 0;
}

// sim_link runs the hook for the followed creator 100, whose child has the
// entry given, then activates the child's followed word with activate.c's
// iormesh_act_word, and prints the creator its record names, pid and
// start, or x if it submitted none.
static int sim_link(void) {
    struct iormesh_followed *f = &sim_followed[CHILD];
    char entry;

    if (scanf(" %%c", &entry) != 1)
        return 1;
    sim_put(100, 'f');
    sim_put(CHILD, entry);
    sim_creator = 100;
    iormesh_on_newtask(0, CHILD);
    if (!f->word || !iormesh_act_word(&f->word, f->word, CHILD, IORMESH_CLASS_FOLLOWED, 50, f) || !sim_submitted) {
        printf("x\n");
        return 0;
    }
    printf("%%u %%llu\n", sim_event.act.creator_pid, sim_event.act.creator_start);
    return 0;
}

int main(int argc, char **argv) {
    char creator_entry, child_entry, targets, followed;
    __u32 creator, child;

    for (int i = 0; i < 256; i++)
        sim_tslot[i] = i;
    if (argc == 3)
        return sim_read(argv[1][0] == 'f', argv[2][0] - '0');
    if (argc == 2)
        return argv[1][0] == 'l' ? sim_link() : sim_watch();
    if (scanf("%%u %%c %%c %%c%%c %%d %%d", &creator, &creator_entry, &child_entry, &targets, &followed, &sim_at,
              &sim_mode) != 7)
        return 1;
    sim_put(creator, creator_entry);
    sim_put(CHILD, child_entry);
    for (int i = 0; i < targets - '0'; i++)
        sim_put(220 + i, 't');
    for (int i = 0; i < followed - '0'; i++)
        sim_put(240 + i, 'f');
    sim_creator = creator;
    sim_user = sim_mode == SIM_DRAIN ? 'd'
               : sim_mode == 3 ? 'c'
               : sim_mode == 4 || (sim_mode >= 7 && !SIM_RACE(sim_mode)) ? 0
               : sim_mode >= 5 ? 'p'
                               : 'a';
    if (sim_mode >= 7 && !SIM_RACE(sim_mode) && sim_mode != SIM_DRAIN) {
        sim_chain(sim_at, sim_mode);
        sim_at = 0;
    }
    if (sim_mode == 13)
        sim_chain(1, 7);
    iormesh_on_newtask(0, CHILD);
    if (sim_user && sim_at + (SIM_RACE(sim_mode) ? 2 : 0) > sim_calls)
        printf("userspace did not act in the hook's %%d map calls: ", sim_calls);
    if (sim_mode == 4 && !sim_reused)
        printf("the element was not reused in the hook's %%d exchanges on it: ", sim_writes);
    sim_at = 0;
    if (sim_cls < 0)
        printf("x ");
    else
        printf("%%d ", sim_cls);
    printf("%%c%%c ", sim_letter(SIM_T(CHILD).word, 'T'), sim_letter(sim_followed[CHILD].word, 'F'));
    child = iormesh_gate(CHILD);
    printf("%%u %%llu %%d %%d %%d %%d", child, sim_refused, sim_drops, sim_act_refused, sim_emitted, sim_discarded);
    if (sim_mode == 4)
        printf(" %%c", !sim_foreign && SIM_T(OTHER).word == sim_other ? '=' : '!');
    printf("\n");
    return 0;
}
`

// forkClassScenario: in is the harness's line and want its output.
type forkClassScenario struct{ name, in, want string }

// forkClassScenarios are decision #48's table and its cases of a child that
// has an entry, with room (others 00) unless the name says it is full, and
// decision #51's words: a child's word is UNANN with the hook's bound, and
// a bare word a child has before its hook is an earlier process's,
// re-armed and refused. The fifth number of in is the map call before
// which userspace takes the child on (in mode 4, the exchange at which
// the child's element is reused).
var forkClassScenarios = []forkClassScenario{
	{"target creator", "100 t n 00 0 0", "2 U- 2 0 0 0 1 0"},
	{"target creator, followed child", "100 t f 00 0 0", "2 U- 2 0 0 0 1 0"},
	{"target creator, pending child", "100 t p 00 0 0", "2 U- 2 0 0 0 1 0"},
	{"target creator, stale target child", "100 t t 00 0 0", "2 U- 2 0 0 0 1 0"},
	{"target creator, full target_map", "100 t n 10 0 0", "x -- 0 0 1 0 0 1"},
	{"target creator, followed child, full target_map", "100 t f 10 0 0", "x -- 0 0 1 0 0 1"},
	{"target creator, full follow_map", "100 t n 02 0 0", "2 U- 2 0 0 0 1 0"},
	{"target creator in both maps", "100 b n 00 0 0", "2 U- 2 0 0 0 1 0"},
	{"target creator, no bound", "100 t n 00 0 2", "x -- 0 0 1 0 0 1"},
	{"followed creator", "100 f n 00 0 0", "3 -U 3 0 0 0 1 0"},
	{"followed creator, followed child", "100 f f 00 0 0", "3 -U 3 0 0 0 1 0"},
	{"followed creator, target child", "100 f t 00 0 0", "3 UU 3 0 0 1 1 0"},
	{"followed creator, target child, full", "100 f t 01 0 0", "3 U- 0 1 0 1 1 0"},
	{"followed creator, pending child", "100 f p 00 0 0", "3 PU 3 0 0 0 1 0"},
	{"followed creator, full follow_map", "100 f n 01 0 0", "x -- 0 1 0 0 0 1"},
	{"followed creator, full target_map", "100 f n 20 0 0", "3 -U 3 0 0 0 1 0"},
	{"pending creator", "100 p n 00 0 0", "x -- 0 0 0 0 0 0"},
	{"pending creator, followed child", "100 p f 00 0 0", "0 U- 0 0 0 1 1 0"},
	{"no entry, hint bit", "100 N f 00 0 0", "0 U- 0 0 0 1 1 0"},
	{"no entry, no hint bit", "100 n f 00 0 0", "0 U- 0 0 0 1 1 0"},
	{"no entry, target child", "100 n t 00 0 0", "0 U- 0 0 0 1 1 0"},
	{"old creator, followed child", "99 n f 00 0 0", "1 -U 0 0 0 1 1 0"},
	{"pid 1, followed child", "1 n f 00 0 0", "1 -U 0 0 0 1 1 0"},
	{"pid 1, target child", "1 n t 00 0 0", "1 U- 0 0 0 1 1 0"},
	{"pid 1, hint bit", "1 N f 00 0 0", "0 U- 0 0 0 1 1 0"},
	{"pid 1, pending", "1 p f 00 0 0", "0 U- 0 0 0 1 1 0"},
	{"pid 1, a target", "1 t f 00 0 0", "2 U- 2 0 0 0 1 0"},
	{"outside the namespace", "0 n t 00 0 0", "x U- 0 0 0 1 0 0"},
	// The ring buffer is full: the child still gets its entry. There is
	// one drop if a record was due, and none if not. With a full
	// target_map no record is due, and the one drop is the failed insert's.
	{"reserve fails, target creator", "100 t n 00 0 1", "x U- 2 0 1 0 0 0"},
	{"reserve fails, followed creator", "100 f n 00 0 1", "x -U 3 0 1 0 0 0"},
	{"reserve fails, unknown creator, followed child", "100 N f 00 0 1", "x U- 0 0 1 1 0 0"},
	{"reserve fails, pid 1, followed child", "1 n f 00 0 1", "x -U 0 0 1 1 0 0"},
	{"reserve fails, refused child", "100 f n 01 0 1", "x -- 0 1 0 0 0 0"},
	{"reserve fails, full target_map", "100 t n 10 0 1", "x -- 0 0 1 0 0 0"},
	{"full ring, no entries", "100 n n 00 0 1", "x -- 0 0 0 0 0 0"},
	// Review K-NB4 of task kq4: the child's element is reused at the
	// hook's first exchange on it. The exchange loses (words are unique),
	// the key is looked up again, and pid 201's word stays.
	{"reused element", "100 t u 00 1 4", "2 U- 2 0 0 0 1 0 ="},
	// Decision #52's walk: follow_map is full, and the followed creator's
	// links lead, in the fifth number of steps, to a target (mode 7): the
	// child goes into target_map. At most 8 steps; past them, and for an
	// ancestor whose target word is another process's (mode 8), the child
	// is refused, counted.
	{"walk: 1 step", "100 f n 01 1 7", "2 U- 2 0 0 0 1 0"},
	{"walk: 8 steps", "100 f n 01 8 7", "2 U- 2 0 0 0 1 0"},
	{"walk: 9 steps", "100 f n 01 9 7", "x -- 0 1 0 0 0 1"},
	{"walk: another process's target word", "100 f n 01 1 8", "x -- 0 1 0 0 0 1"},
	// Review of task oq4: an ancestor's UNANN target word counts only while
	// that ancestor runs, its followed element still TRACED with its start
	// (mode 11); one of a later process at its pid, after it exited, does
	// not (mode 10), though its bound is after the ancestor's start.
	{"walk: an exited ancestor's pid, a later target's word", "100 f n 01 1 10", "x -- 0 1 0 0 0 1"},
	{"walk: a promoted ancestor not activated yet", "100 f n 01 1 11", "2 U- 2 0 0 0 1 0"},
	// Task ps4: that ancestor activates its own target word, TRACED with
	// its start, and so deletes its followed element, after the walk read
	// the word UNANN and before it looks at the followed element (mode
	// 12). The ancestor still runs, and the child must still be placed.
	{"walk: a promoted ancestor activated between its two looks", "100 f n 01 1 12", "2 U- 2 0 0 0 1 0"},
	// Review K1 of task oq4: userspace promotes the followed creator before
	// map call 3, after the gate, so the class read finds its target word
	// UNANN and the followed word TRACED, and before the promoted look
	// (call 5) another thread of it activates the word, TRACED(45), and
	// deletes its followed element. That activation record comes after
	// this fork's reserve, but this record must still say target, with
	// room in follow_map or without. Promoted before call 6, activated
	// before call 8, the walk's first look: with follow_map full, the walk
	// must find the creator's own target word, its followed element gone.
	// That element has a link of its own to a target (mode 13, task ps4):
	// a walk that still found it would place the child by the link, so
	// only a walk without the own word, on an element really gone, refuses.
	{"promoted creator activated by another thread", "100 f n 00 3 9", "2 U- 2 0 0 0 1 0"},
	{"promoted creator activated by another thread, full", "100 f n 02 3 9", "2 U- 2 0 0 0 1 0"},
	{"promoted creator activated before the walk", "100 f n 02 6 13", "2 U- 2 0 0 0 1 0"},
	// Decision #53: userspace sets the drain switch before map call at
	// (mode 14) of a followed creator's fork: the gate's two looks (1, 2),
	// the class read (3, 4), the promoted look (5), the child's insert (6)
	// or the scope's look at it (9). Once a read saw the switch set, no
	// record says followed, none says unknown with a followed entry, and
	// the child never activates (its gate, the fifth field, is 0); a run
	// that already saw it at the gate reserves nothing. A target creator's
	// child is the same as without the switch.
	{"drain: switch before the gate", "100 f n 00 1 14", "x -- 0 0 0 0 0 0"},
	{"drain: switch before the gate's followed look", "100 f n 00 2 14", "x -- 0 0 0 0 0 0"},
	{"drain: switch before the class", "100 f n 00 3 14", "x -- 0 0 0 0 0 1"},
	{"drain: switch before the class's followed look", "100 f n 00 4 14", "x -- 0 0 0 0 0 1"},
	{"drain: switch before the promoted look", "100 f n 00 5 14", "x -- 0 0 0 0 0 1"},
	{"drain: switch before the insert", "100 f n 00 6 14", "x -U 0 0 0 0 0 1"},
	{"drain: switch before the scope", "100 f n 00 9 14", "x -U 0 0 0 0 0 1"},
	{"drain: stale followed child", "100 f f 00 1 14", "x -U 0 0 0 0 0 0"},
	// The child's pid has a stale target word, which the hook re-arms, so
	// a record is due although the gate saw the switch: the class read
	// must not find the followed creator either. The record says unknown,
	// the child refuses the word (review round 1 of task nq4).
	{"drain: stale target child", "100 f t 00 1 14", "0 U- 0 0 0 1 1 0"},
	{"drain: target creator", "100 t n 00 1 14", "2 U- 2 0 0 0 1 0"},
}

// forkCreatorRace is review K1 of task kq4: userspace takes a traced
// creator on again (its word UNANN) before each map call of the hook, so
// also between the gate and the class read after the reserve. The child
// still gets the creator's class, its word and its record.
var forkCreatorRace = map[string]struct {
	in, want string
	calls    int
}{
	"creator taken on again, target":   {"100 t n 00 %d 3", "2 U- 2 0 0 0 1 0", 6},
	"creator taken on again, followed": {"100 f n 00 %d 3", "3 -U 3 0 0 0 1 0", 8},
	// Decision #52: userspace promotes a followed creator before each map
	// call up to the hook's look at its target_map word after the reserve,
	// the fifth: its child is a target. Later, the fork record says
	// followed, and comes before the promotion's activation record.
	"followed creator promoted": {"100 f n 00 %d 5", "2 U- 2 0 0 0 1 0", 5},
	// A word written for an earlier process of the creator's pid, before
	// this one's start, raises nothing (the start compare): this one
	// refuses it at its next event.
	"followed creator, an earlier process's word": {"100 f n 00 %d 6", "3 -U 3 0 0 0 1 0", 0},
}

// forkPromoteAt are the map calls at which forkCreatorRace's entries with
// no calls of their own are run: after the gate, before the class read.
var forkPromoteAt = []int{3, 4, 5}

// forkWatchScenarios are the exec watch's words (sim_watch): its line is
// <child's entry> <at> <mode>, its output the child's target_map word and
// the drops. An unreported exec (mode 1, a full ring) withdraws only its
// own PENDING word, so a take-on userspace wrote before that stays (review
// K-NB1 of task kq4).
var forkWatchScenarios = []forkClassScenario{
	{"watch: reported", "n 0 0", "P 0"},
	{"watch: live entry", "t 0 0", "T 0"},
	{"watch: unreported", "n 0 1", "N 1"},
	{"watch: taken on before the withdrawal", "n 3 1", "U 1"},
}

// forkLinkScenarios are the link of a followed child (sim_link, decision
// #52): its line is the child's entry before the hook, its output the
// creator its activation record names. A new element has the hook's link:
// creator 100, which started at 45. An element there before, an earlier
// process's left behind with another creator's link (l), gets only the
// word, and its link, whose bound is another, names none.
var forkLinkScenarios = []forkClassScenario{
	{"link: new element", "n", "100 45"},
	{"link: element there before", "l", "0 0"},
}

// forkClassRace is a followed creator's child that userspace takes on as a
// target at each map call of the hook, so also between two of its looks.
// The hook writes only the followed word, so the child activates as a
// target in the end (its followed word stays, trial kr4).
var forkClassRace = struct {
	in, want string
	calls    int
}{"100 f n 00 %d 0", "3 UU 2 0 0 0 1 0", 8}

// forkReadRace is a followed process that userspace makes a target before
// the first or the second map call of a reader, so also between its first
// two lookups, which then both find nothing. iormesh_entry_class still
// finds a target (2), and iormesh_filter_tgid a traced process (1) without
// a gap. A followed process found at once ends the reader after two calls.
var forkReadRace = map[string]string{"class": "2 0", "filter": "1 0"}

// forkPutAnchor is iormesh_put_target's exchange, which two mutations
// replace.
const forkPutAnchor = "            if (__sync_val_compare_and_swap(&t->word, w, nw) == w)\n" +
	"                return 0;\n            continue;"

// forkClassMutations are regressions of exec.c, filter.c or activate.c,
// each with what must catch it.
var forkClassMutations = map[string]struct{ from, to, catch string }{
	"the creator's class forgets the gate": {"    creator_cls = iormesh_creator_class(creator_pid, creator_cls);",
		"    creator_cls = iormesh_entry_class(creator_pid);", "creator taken on again, target"},
	"a target creator taken on again has no class": {
		"        if (t && IORMESH_WORD_STATE(*(volatile __u64 *)&t->word) == IORMESH_STATE_UNANN)\n" +
			"            return IORMESH_CLASS_TARGET;\n", "", "creator taken on again, target"},
	"a followed creator taken on again has no class": {
		"    if (f && IORMESH_WORD_STATE(*(volatile __u64 *)&f->word) == IORMESH_STATE_UNANN)\n" +
			"        return IORMESH_CLASS_FOLLOWED;\n", "", "creator taken on again, followed"},
	"the watch deletes by key": {"        iormesh_unput_pending(pid, now);",
		"        bpf_map_delete_elem(&target_map, &pid);", "watch: taken on before the withdrawal"},
	// sim_moment marks where the exchange was, so the reuse comes there.
	"a blind write of the child's word": {forkPutAnchor,
		"            sim_moment(&t->word);\n            t->word = nw;\n            return 0;", "reused element"},
	"the old pointer after a lost exchange": {forkPutAnchor,
		"            if (__sync_val_compare_and_swap(&t->word, w, nw) == w)\n                return 0;\n" +
			"            w = *(volatile __u64 *)&t->word;\n            __sync_val_compare_and_swap(&t->word, w, nw);\n" +
			"            return 0;", "reused element"},
	"bounds from plain clock reads": {
		"        __u64 old = *(volatile __u64 *)last, now = bpf_ktime_get_boot_ns();\n\n        if (now <= old)\n" +
			"            continue;\n        if (__sync_val_compare_and_swap(last, old, now) == old)\n            return now;",
		"        return bpf_ktime_get_boot_ns();", "reused element"},
	// Decision #52: a link is reported only for its own word, and written
	// only by an insert.
	"a link without its bound": {"    if (!f || *(volatile __u64 *)&f->link_bound != IORMESH_WORD_TIME(w))",
		"    if (!f)", "link: element there before"},
	"a link written in place": {"            if (__sync_val_compare_and_swap(&f->word, w, v->word) == w)\n                return 0;",
		"            if (__sync_val_compare_and_swap(&f->word, w, v->word) == w) {\n                *f = *v;\n" +
			"                return 0;\n            }", "link: element there before"},
	"no link": {"                                 .creator_pid = creator};", "                                 .creator_pid = 0};",
		"link: new element"},
	"no walk": {"    if (err == -IOR_E2BIG && iormesh_walk(creator, v.creator_start)) {",
		"    if (0) {", "walk: 1 step"},
	"a longer walk": {"#define IORMESH_WALK_STEPS 8", "#define IORMESH_WALK_STEPS 9", "walk: 9 steps"},
	"a walk without the start compare": {"    if (!iormesh_word_of(w, start))\n        return 0;\n    if (current ||",
		"    if (current ||", "walk: another process's target word"},
	// Review of task oq4: an ancestor's UNANN word without the check that
	// the ancestor still runs; a walk that does not look at the creator's
	// own target word first; a promoted creator only while its word is
	// UNANN, as before the review (K1).
	"a walk without the ancestor's followed word": {
		"    if (current || IORMESH_WORD_STATE(w) == IORMESH_STATE_TRACED)\n        return 1;",
		"    return 1;", "walk: an exited ancestor's pid, a later target's word"},
	"a walk without the creator's own word": {"    if (iormesh_target_word_of(pid, start, 1))\n        return 1;\n",
		"", "promoted creator activated before the walk"},
	// Task ps4: no second read of an ancestor's target word once its
	// followed element does not answer, as before the task.
	"a walk without the ancestor's second read": {
		"    return *(volatile __u64 *)&t->word == IORMESH_WORD(IORMESH_STATE_TRACED, start);",
		"    return 0;", "walk: a promoted ancestor activated between its two looks"},
	"a promoted creator only while UNANN": {
		"    if (IORMESH_WORD_STATE(w) != IORMESH_STATE_UNANN && IORMESH_WORD_STATE(w) != IORMESH_STATE_TRACED)",
		"    if (IORMESH_WORD_STATE(w) != IORMESH_STATE_UNANN)", "promoted creator activated by another thread"},
	"a promoted creator without the start compare": {"    return iormesh_word_of(w, iormesh_current_start());",
		"    return 1;", "followed creator, an earlier process's word"},
	"a promoted creator stays followed": {"        iormesh_promoted(tgid))\n        return IORMESH_CLASS_TARGET;",
		"        0)\n        return IORMESH_CLASS_TARGET;", "followed creator promoted"},
	"nothing is inherited": {"        iormesh_make_target(child, *bound);\n        return cls;", "        return cls;",
		"target creator"},
	"target is always inherited": {"        return iormesh_make_followed(creator, child, *bound);",
		"        return iormesh_make_target(child, *bound), IORMESH_CLASS_TARGET;", "followed creator"},
	"a child traced at once": {"    if (iormesh_put_target(child, IORMESH_WORD(IORMESH_STATE_UNANN, bound)))",
		"    if (iormesh_put_target(child, IORMESH_WORD(IORMESH_STATE_TRACED, 0)))", "target creator"},
	"none instead of unknown": {"(creator == 1 || iormesh_older_than_session(iormesh_current_start()))", "1",
		"no entry, no hint bit"},
	"none also with a hint bit": {"!iormesh_target_hint(creator) && (creator == 1", "(creator == 1",
		"pid 1, hint bit"},
	"no none for an old creator": {"creator == 1 || iormesh_older_than_session(iormesh_current_start())",
		"creator == 1", "old creator, followed child"},
	"unknown leaves a child followed": {"    iormesh_raise(child);\n    return IORMESH_CLASS_UNKNOWN;",
		"    return IORMESH_CLASS_UNKNOWN;", "no entry, hint bit"},
	"a raise without the followed bound": {"iormesh_make_target(child, IORMESH_WORD_TIME(w));",
		"iormesh_make_target(child, IORMESH_TIME_MASK);", "no entry, hint bit"},
	"no re-arm": {"    if (!thread && child_pid)\n        iormesh_rearm(child_pid);", "", "no entry, target child"},
	"a re-arm after the namespace return": {"    if (!thread && child_pid)\n        iormesh_rearm(child_pid);",
		"    if (!thread && child_pid && creator_pid)\n        iormesh_rearm(child_pid);", "outside the namespace"},
	"budget not checked": {"if (err == -IOR_E2BIG) {", "if (err == -IOR_E2BIG) {\n        iormesh_make_target(child, bound);",
		"followed creator, full follow_map"},
	"refused child not counted": {"            *refused += 1;", "            ;",
		"followed creator, full follow_map"},
	"refused child counted as a drop": {"            *refused += 1;", "            ior_count_ringbuf_drop();",
		"followed creator, full follow_map"},
	"a followed entry stays with a target": {"    if (IORMESH_FOLLOWED)\n        bpf_map_delete_elem(&follow_map, &child);",
		"", "target creator, followed child"},
	"a lost bound is no drop": {"        if (!*bound) {\n            ior_count_ringbuf_drop();", "        if (!*bound) {",
		"target creator, no bound"},
	"no second target_map read in the class": {"    t = bpf_map_lookup_elem(&target_map, &tgid);\n" +
		"    return t && IORMESH_WORD_STATE(t->word) == IORMESH_STATE_TRACED ? IORMESH_CLASS_TARGET : IORMESH_CLASS_UNKNOWN;",
		"    return IORMESH_CLASS_UNKNOWN;", "class"},
	"a failed reserve returns before the class and the insert": {
		"    // The class for good is read after the reserve (fq4's order, above),\n",
		"    if (!ev) {\n        ior_count_ringbuf_drop();\n        return;\n    }\n",
		"reserve fails, followed creator"},
	"a failed reserve is no drop": {"        if (scope_flags != IORMESH_NEWTASK_SILENT)\n            ior_count_ringbuf_drop();",
		"", "reserve fails, target creator"},
	"a failed reserve is a drop also without a record due": {
		"        if (scope_flags != IORMESH_NEWTASK_SILENT)\n            ior_count_ringbuf_drop();",
		"        ior_count_ringbuf_drop();", "reserve fails, refused child"},
	// Decision #53: a reader that ignores the drain switch.
	"the gate ignores the drain switch": {"        if (f && iormesh_following()) {\n            w = f->word;",
		"        if (f) {\n            w = f->word;", "drain: switch before the gate"},
	"the inheritance ignores the drain switch": {"    if (!iormesh_following())\n        return cls;",
		"    if (!IORMESH_FOLLOWED)\n        return cls;", "drain: switch before the promoted look"},
	"entry_class ignores the drain switch": {
		"    if (f && IORMESH_WORD_STATE(f->word) == IORMESH_STATE_TRACED && iormesh_following())",
		"    if (f && IORMESH_WORD_STATE(f->word) == IORMESH_STATE_TRACED)", "drain: stale target child"},
	"a followed word stays live after the drain switch": {
		"    return f && iormesh_word_live(f->word) && iormesh_following();",
		"    return f && iormesh_word_live(f->word);", "drain: stale followed child"},
	"no second target_map read in the filter": {"        t = bpf_map_lookup_elem(&target_map, &tgid);\n" +
		"        if (t && IORMESH_WORD_STATE(t->word) == IORMESH_STATE_TRACED)\n            return IORMESH_CLASS_TARGET;\n    }",
		"    }", "filter"},
}

var (
	// forkClassHead is the start of a function whose name is on the next
	// line, which extractCFunction does not find.
	forkClassHead    = regexp.MustCompile(`(?m)^(static __always_inline [^\n(]+)\n`)
	forkClassDefines = regexp.MustCompile(`(?m)^#define ((IORMESH_(CLASS|STATE)_[A-Z]+|IOR_CLONE_(THREAD|FILES)|` +
		`IOR_NEWTASK_CHILD_OUT_OF_SCOPE|IORMESH_NEWTASK_SILENT|IORMESH_CLOCK_[A-Z]+|IORMESH_ACT_(LOST|RETRY|REFUSED)|` +
		`IOR_EEXIST|IORMESH_PUT_TRIES|IORMESH_ACT_NOBOUND|IORMESH_BOUND_TRIES|IORMESH_PENDING_[A-Z]+|` +
		`IORMESH_WALK_STEPS) \w+|` +
		`IORMESH_(TIME_MASK|WORD|WORD_STATE|WORD_TIME)\b.*)$`)
)

// forkClassFileOrder is the order in which the harness's functions are cut
// out: a function comes after those it calls.
var forkClassFileOrder = []string{"activate.c", "filter.c", "exec.c"}

// forkClassFunctions are the functions the harness cuts out, by file.
var forkClassFunctions = map[string][]string{
	"activate.c": {"iormesh_take_bound", "iormesh_reserve_act", "iormesh_refuse", "iormesh_act_link",
		"iormesh_act_word"},
	"filter.c": {"iormesh_following", "iormesh_entry_class", "iormesh_pid_targeted", "iormesh_word_live",
		"iormesh_target_live", "iormesh_entry_live", "iormesh_gate", "iormesh_filter_tgid"},
	"exec.c": {"iormesh_word_stale", "iormesh_put_pending", "iormesh_unput_pending", "iormesh_watch_exec",
		"iormesh_put_target",
		"iormesh_put_followed", "iormesh_rearm_word", "iormesh_rearm", "iormesh_make_target",
		"iormesh_word_of", "iormesh_target_word_of", "iormesh_walk", "iormesh_make_followed", "iormesh_raise",
		"iormesh_older_than_session", "iormesh_inherit",
		"iormesh_tid_in_scope", "iormesh_newtask_scope", "iormesh_promoted", "iormesh_creator_class",
		"iormesh_on_newtask"},
}

// forkClassSource cuts the functions out of the sources (by file name),
// and the defines they need out of these and maps.h.
func forkClassSource(mapsH string, sources map[string]string) (string, error) {
	var functions []string
	defines := mapsH
	for _, file := range forkClassFileOrder {
		code := sources[file]
		defines += "\n" + code
		for _, name := range forkClassFunctions[file] {
			fn := extractCFunction(forkClassHead.ReplaceAllString(stripCComments(code), "$1 "), name)
			if fn == "" {
				return "", fmt.Errorf("function %s not found in %s", name, file)
			}
			functions = append(functions, fn)
		}
	}
	found := forkClassDefines.FindAllString(defines, -1)
	return fmt.Sprintf(forkClassHarnessTemplate, strings.Join(found, "\n"), strings.Join(functions, "\n\n")), nil
}

// forkClassFiles returns the sources the harness cuts from, by file name.
func forkClassFiles(t *testing.T) map[string]string {
	t.Helper()
	sources := map[string]string{}
	for _, file := range forkClassFileOrder {
		code, err := readCSource(file)
		if err != nil {
			t.Fatal(err)
		}
		sources[file] = code
	}
	return sources
}

// compileForkClass compiles the harness on the sources, by file name.
func compileForkClass(t *testing.T, sources map[string]string) string {
	t.Helper()
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no host C compiler (cc) available")
	}
	mapsH, err := readCSource("maps.h")
	if err != nil {
		t.Fatal(err)
	}
	src, err := forkClassSource(mapsH, sources)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	srcPath, binary := filepath.Join(dir, "forkclass.c"), filepath.Join(dir, "forkclass")
	if err := os.WriteFile(srcPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-O2", "-Wall", "-Werror", "-Wno-unused", "-o", binary, srcPath).CombinedOutput(); err != nil {
		t.Fatalf("compile harness: %v\n%s", err, out)
	}
	return binary
}

// runForkClass returns the harness's output for in and args.
func runForkClass(binary, in string, args ...string) string {
	cmd := exec.Command(binary, args...)
	cmd.Stdin = strings.NewReader(in + "\n")
	out, err := cmd.Output()
	if err != nil {
		return "harness failed: " + err.Error()
	}
	return strings.TrimSpace(string(out))
}

// forkClassProblems runs every scenario and race, and returns what failed,
// by name ("race" for forkClassRace, the reader for forkReadRace).
func forkClassProblems(binary string) map[string]string {
	problems := map[string]string{}
	for _, sc := range forkClassScenarios {
		if got := runForkClass(binary, sc.in); got != sc.want {
			problems[sc.name] = fmt.Sprintf("%q printed %q, want %q", sc.in, got, sc.want)
		}
	}
	for _, sc := range forkWatchScenarios {
		if got := runForkClass(binary, sc.in, "watch"); got != sc.want {
			problems[sc.name] = fmt.Sprintf("%q printed %q, want %q", sc.in, got, sc.want)
		}
	}
	for _, sc := range forkLinkScenarios {
		if got := runForkClass(binary, sc.in, "link"); got != sc.want {
			problems[sc.name] = fmt.Sprintf("%q printed %q, want %q", sc.in, got, sc.want)
		}
	}
	forkRaceProblems(binary, problems)
	return problems
}

// forkRaceProblems adds the races' problems to problems: forkClassRace,
// forkCreatorRace and forkReadRace.
func forkRaceProblems(binary string, problems map[string]string) {
	for at := 1; at <= forkClassRace.calls; at++ {
		in := fmt.Sprintf(forkClassRace.in, at)
		if got := runForkClass(binary, in); got != forkClassRace.want {
			problems["race"] += fmt.Sprintf("%q printed %q, want %q; ", in, got, forkClassRace.want)
		}
	}
	for name, race := range forkCreatorRace {
		ats := forkPromoteAt
		if race.calls > 0 {
			ats = nil
			for at := 1; at <= race.calls; at++ {
				ats = append(ats, at)
			}
		}
		for _, at := range ats {
			in := fmt.Sprintf(race.in, at)
			if got := runForkClass(binary, in); got != race.want {
				problems[name] += fmt.Sprintf("%q printed %q, want %q; ", in, got, race.want)
			}
		}
	}
	for reader, want := range forkReadRace {
		for _, at := range []string{"1", "2"} {
			if got := runForkClass(binary, "", reader, at); got != want {
				problems[reader] += fmt.Sprintf("before map call %s it printed %q, want %q; ", at, got, want)
			}
		}
	}
}

func TestForkClassScenarios(t *testing.T) {
	for name, problem := range forkClassProblems(compileForkClass(t, forkClassFiles(t))) {
		t.Errorf("%s: %s", name, problem)
	}
}

// TestForkClassScenariosCatchRegressions compiles each mutation and
// requires the scenario it names to fail.
func TestForkClassScenariosCatchRegressions(t *testing.T) {
	sources := forkClassFiles(t)
	for name, m := range forkClassMutations {
		t.Run(name, func(t *testing.T) {
			mutated, n := map[string]string{}, 0
			for file, code := range sources {
				n += strings.Count(code, m.from)
				mutated[file] = strings.Replace(code, m.from, m.to, 1)
			}
			if n != 1 {
				t.Fatalf("mutation anchor occurs %d times in %v, want once: %q", n, forkClassFileOrder, m.from)
			}
			problems := forkClassProblems(compileForkClass(t, mutated))
			if problems[m.catch] == "" {
				t.Fatalf("%q did not catch it; what did: %v", m.catch, problems)
			}
		})
	}
}

// TestForkClassOrder: the fork hook reserves its record before it reads the
// creator's class for good (iormesh_creator_class; its gate before only
// activates the creator and spares untraced forks the reserve), and submits
// it after the child has its entry. A promotion that changes the class and
// then reserves its own record relies on that (trial fq4, decision #48).
// TestForkOrderObject (internal) checks the compiled handlers, but not a
// thread's class.
func TestForkClassOrder(t *testing.T) {
	execC, err := readCSource("exec.c")
	if err != nil {
		t.Fatal(err)
	}
	body := extractCFunction(stripCComments(execC), "iormesh_on_newtask")
	pos := 0
	for _, call := range []string{"iormesh_rearm(", "iormesh_gate(", "bpf_ringbuf_reserve(", "iormesh_creator_class(",
		"iormesh_inherit(", "iormesh_newtask_scope(", "ior_emit_task_newtask("} {
		at := strings.Index(body[pos:], call)
		if at < 0 || strings.Count(body, call) != 1 {
			t.Fatalf("iormesh_on_newtask does not call %s once and in order:\n%s", call, body)
		}
		pos += at
	}
}
