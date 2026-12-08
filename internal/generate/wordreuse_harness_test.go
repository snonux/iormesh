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

// Every write of a word in place is a compare-and-exchange from the word
// just read, never a blind write through a looked-up pointer (decision
// #51): a delete in between can give the element to another pid. The fork
// harness (forkclass_harness_test.go) shows that for the fork hook's
// iormesh_put_target; this one for every other writer of a word (review
// item 12 of task os4): the exec watch's iormesh_put_pending and
// iormesh_unput_pending, the fork hook's iormesh_put_followed and its
// re-arm, iormesh_rearm_word (added in os4's review round 1, which found
// it missing), the activation's exchange and its refusal (activate.c),
// and userspace's
// adoption, verdict, dismissal and withdrawal (userop.c). The real functions are
// compiled with the host C compiler against simulated maps whose elements
// are pools, so that one element can pass to another pid. Each writer has
// a blind-write mutation that a scenario must catch.
//
// Since decision #52 (task oq4) a follow_map value is struct
// iormesh_followed, a word and its creator link, and the activation record
// names the creator from that link: one scenario reuses a followed element
// between the link's read and the exchange.
//
// It also runs iormesh_gate_event_task (activate.c), the signal and rename
// hooks' test of a process that is not current, for one whose last thread
// has passed signal->live (review item 11 of task os4): a rename's record,
// or the recipient's side of a signal (a traced sender keeps its record),
// is lost, and must be counted as a drop. This harness is the only place
// that is shown: no kernel test can hold a task in that window.

// wordReuseTemplate reads one line, <scenario> <at>, and runs the scenario
// on pid 200, the child, which started at 50. If at is not 0, the at-th
// exchange on the child's element of the scenario's map finds the element
// reused: the map deleted the child's key, gave the element to pid 201 with
// a new bound, and inserted the child's key again, in another element, with
// another. It prints the writer's answer, the child's words in target_map
// and follow_map (T or F traced, U not announced, P pending, N withdrawn, -
// none), the drops, the records submitted and discarded, and, if the
// element was reused, = if pid 201's word is untouched or ! if the writer
// wrote it.
const wordReuseTemplate = `#include <stdio.h>
#include <string.h>

typedef unsigned int __u32;
typedef unsigned long long __u64;
#ifndef __always_inline
#define __always_inline inline __attribute__((always_inline))
#endif
#define BPF_ANY 0
#define BPF_NOEXIST 1
#define CHILD 200
#define OTHER 201
#define MOVED 300
#define bpf_core_field_exists(...) 1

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
struct activation_event {
    __u32 event_type, trace_id;
    __u64 time;
    __u32 pid, class;
    __u64 start, bound;
    __u32 creator_pid, reserved;
    __u64 creator_start;
};
struct task_struct {
    int unused;
};

%s

#define SIM_T(pid) sim_tpool[sim_tslot[pid]]
#define SIM_F(pid) sim_fpool[sim_fslot[pid]]

static int IORMESH_FOLLOWED = 1, IORMESH_TEST_WIDEN = 0;
static int target_map, follow_map, event_map;
static struct iormesh_target sim_tpool[512];
static struct iormesh_followed sim_fpool[512];
static const struct iormesh_followed sim_no_followed;
static int sim_tslot[512], sim_fslot[512];
static __u32 sim_hint[512];
static __u64 sim_last = 100, sim_reads, sim_other, *sim_other_word;
static int sim_drops, sim_at, sim_atomics, sim_reused, sim_foreign, sim_live = 1, sim_follow;
static int sim_submitted, sim_discarded;
static struct activation_event sim_ev;

static __u64 bpf_ktime_get_boot_ns(void) {
    return 100 + ++sim_reads;
}

static __u64 bpf_ktime_get_ns(void) {
    return 0;
}

// sim_child_word is the child's word in the scenario's map.
static __u64 *sim_child_word(void) {
    return sim_follow ? &SIM_F(CHILD).word : &SIM_T(CHILD).word;
}

static void sim_reuse(void);

// sim_moment is before each write of a word: the at-th one on the child's
// element finds it reused.
static void sim_moment(__u64 *p) {
    if (!sim_at || sim_reused || p != sim_child_word() || ++sim_atomics != sim_at)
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
    if (sim_reused && p == sim_other_word)
        sim_foreign = 1;
    return cur;
}
#define __sync_val_compare_and_swap(p, old, new) sim_cas((p), (old), (new))

static void iormesh_act_count(__u32 i) {
    (void)i;
}

// sim_drain is the drain switch (decision #53), never set here.
static __u64 sim_drain;

static __u64 *iormesh_clock(__u32 i) {
    if (i == IORMESH_CLOCK_DRAIN)
        return &sim_drain;
    return i == IORMESH_CLOCK_LAST ? &sim_last : NULL;
}

static void *bpf_map_lookup_elem(void *map, const void *key) {
    __u32 k = *(const __u32 *)key;

    if (map == &target_map)
        return SIM_T(k).word ? &SIM_T(k) : NULL;
    return SIM_F(k).word ? &SIM_F(k) : NULL;
}

// bpf_map_delete_elem frees key's element (iormesh_activate's delete of
// its own followed entry, decision #52).
static long bpf_map_delete_elem(void *map, const void *key) {
    __u32 k = *(const __u32 *)key;

    if (map == &target_map)
        SIM_T(k).word = 0;
    else
        SIM_F(k) = sim_no_followed;
    return 0;
}

static long bpf_map_update_elem(void *map, const void *key, const void *value, __u64 flags) {
    __u32 k = *(const __u32 *)key;

    if (map == &target_map) {
        if (SIM_T(k).word && flags == BPF_NOEXIST)
            return -IOR_EEXIST;
        SIM_T(k) = *(const struct iormesh_target *)value;
        return 0;
    }
    if (SIM_F(k).word && flags == BPF_NOEXIST)
        return -IOR_EEXIST;
    SIM_F(k) = *(const struct iormesh_followed *)value;
    return 0;
}

static void *bpf_ringbuf_reserve(void *map, __u64 size, __u64 flags) {
    (void)map, (void)size, (void)flags;
    return &sim_ev;
}

static void bpf_ringbuf_submit(void *ev, __u64 flags) {
    (void)ev, (void)flags;
    sim_submitted++;
}

static void bpf_ringbuf_discard(void *ev, __u64 flags) {
    (void)ev, (void)flags;
    sim_discarded++;
}

static void ior_count_ringbuf_drop(void) {
    sim_drops++;
}

static int iormesh_target_hint(__u32 pid) {
    return sim_hint[pid];
}

static void iormesh_hint_set(__u32 pid) {
    sim_hint[pid] = 1;
}

static int iormesh_task_live(struct task_struct *task) {
    (void)task;
    return sim_live;
}

static __u64 iormesh_seed_start(struct task_struct *task) {
    (void)task;
    return 50;
}

// sim_start is the exec'ing process's start, which iormesh_put_pending reads
// (task ut4): 0, unknown, except in the scenario that has it.
static __u64 sim_start;

static __u64 iormesh_current_start(void) {
    return sim_start;
}

static void sim_word(__u64 state, __u64 time);

%s

// sim_linked is a follow_map value as a fork hook's insert writes it
// (decision #52): the word UNANN(bound) and its own link, to creator, which
// started at cstart.
static struct iormesh_followed sim_linked(__u64 bound, __u32 creator, __u64 cstart) {
    struct iormesh_followed v = {.word = IORMESH_WORD(IORMESH_STATE_UNANN, bound),
                                 .link_bound = bound,
                                 .creator_start = cstart,
                                 .creator_pid = creator};
    return v;
}

// sim_reuse: the map gives the child's element to pid 201, with a new
// bound, and inserts the child's key again in another element, with
// another. In follow_map each insert writes the whole value: pid 201's
// links to creator 88 (started at 8), the child's new one to creator 120
// (started at 12).
static void sim_reuse(void) {
    sim_reused = 1;
    sim_hint[OTHER] = 1;
    if (sim_follow) {
        sim_fslot[OTHER] = sim_fslot[CHILD];
        SIM_F(OTHER) = sim_linked(iormesh_take_bound(), 88, 8);
        sim_other = SIM_F(OTHER).word;
        sim_other_word = &SIM_F(OTHER).word;
        sim_fslot[CHILD] = MOVED;
        SIM_F(CHILD) = sim_linked(iormesh_take_bound(), 120, 12);
        return;
    }
    sim_tslot[OTHER] = sim_tslot[CHILD];
    SIM_T(OTHER).word = IORMESH_WORD(IORMESH_STATE_UNANN, iormesh_take_bound());
    sim_other = SIM_T(OTHER).word;
    sim_other_word = &SIM_T(OTHER).word;
    sim_tslot[CHILD] = MOVED;
    SIM_T(CHILD).word = IORMESH_WORD(IORMESH_STATE_UNANN, iormesh_take_bound());
}

static char sim_letter(__u64 w, char traced) {
    static const char letters[] = "NUTP";

    if (!w)
        return '-';
    if (IORMESH_WORD_STATE(w) == IORMESH_STATE_TRACED)
        return traced;
    return letters[IORMESH_WORD_STATE(w)];
}

// sim_word gives the child the word state(time) in the scenario's map.
static void sim_word(__u64 state, __u64 time) {
    sim_hint[CHILD] = 1;
    *sim_child_word() = IORMESH_WORD(state, time);
}

// sim_run runs scenario name and returns the writer's answer, or -1 for an
// unknown name.
static long sim_run(const char *name) {
    __u64 b;

    sim_follow = strstr(name, "followed") != NULL;
    if (!strcmp(name, "put_pending")) {
        sim_word(IORMESH_STATE_NONE, iormesh_take_bound());
        return iormesh_put_pending(CHILD, iormesh_take_bound());
    }
    if (!strncmp(name, "put_pending_", 12)) {
        // An UNANN word with the bound 40 under an exec'ing process that
        // started after it (stale: an earlier process's word, task ut4), at
        // it (bound) or before it (own): only the first is replaced.
        sim_start = !strcmp(name, "put_pending_stale") ? 50 : !strcmp(name, "put_pending_bound") ? 40 : 30;
        sim_word(IORMESH_STATE_UNANN, 40);
        return iormesh_put_pending(CHILD, iormesh_take_bound());
    }
    if (!strcmp(name, "unput_pending")) {
        sim_word(IORMESH_STATE_PENDING, b = iormesh_take_bound());
        iormesh_unput_pending(CHILD, b);
        return 0;
    }
    if (!strcmp(name, "rearm")) {
        sim_word(IORMESH_STATE_TRACED, 30); // an earlier process's, or the child's
        return iormesh_rearm_word(sim_child_word());
    }
    if (!strcmp(name, "put_followed")) {
        struct iormesh_followed v = {.word = IORMESH_WORD(IORMESH_STATE_UNANN, 0)};

        sim_word(IORMESH_STATE_UNANN, iormesh_take_bound());
        v.word = IORMESH_WORD(IORMESH_STATE_UNANN, iormesh_take_bound());
        return iormesh_put_followed(CHILD, &v);
    }
    if (!strcmp(name, "activate_link")) {
        // The child's own link, to creator 100 (started at 45), read before
        // the exchange that the reuse makes lose. The submitted record must
        // name the link of the element the key has then: 120.
        sim_follow = 1;
        sim_hint[CHILD] = 1;
        SIM_F(CHILD) = sim_linked(iormesh_take_bound(), 100, 45);
        iormesh_activate(CHILD, 50, 1);
        return sim_submitted ? sim_ev.creator_pid : 0;
    }
    if (!strncmp(name, "activate", 8)) {
        sim_word(IORMESH_STATE_UNANN, iormesh_take_bound());
        return iormesh_activate(CHILD, 50, 1);
    }
    if (!strncmp(name, "refuse", 6)) {
        sim_word(IORMESH_STATE_UNANN, 40); // an earlier process's bound
        return iormesh_activate(CHILD, 50, 1);
    }
    if (!strncmp(name, "adopt", 5)) {
        sim_word(IORMESH_STATE_TRACED, 30); // a re-arm
        b = iormesh_take_bound();
        return sim_follow ? iormesh_adopt_followed(CHILD, b) : iormesh_adopt_target(CHILD, b);
    }
    if (!strcmp(name, "verdict")) {
        sim_word(IORMESH_STATE_PENDING, b = iormesh_take_bound());
        return iormesh_verdict(CHILD, b);
    }
    if (!strncmp(name, "dismiss", 7)) {
        // The dismissed exec's own pending word, or what a dismissal must
        // leave as it is (review of task wt4): the word of that exec's
        // time once a verdict adopted it (UNANN) or as a traced one, a
        // later exec's pending word, and no entry at all.
        b = iormesh_take_bound();
        if (!strcmp(name, "dismiss"))
            sim_word(IORMESH_STATE_PENDING, b);
        else if (!strcmp(name, "dismiss_unann"))
            sim_word(IORMESH_STATE_UNANN, b);
        else if (!strcmp(name, "dismiss_traced"))
            sim_word(IORMESH_STATE_TRACED, b);
        else if (!strcmp(name, "dismiss_later"))
            sim_word(IORMESH_STATE_PENDING, iormesh_take_bound());
        else if (strcmp(name, "dismiss_absent"))
            return -1;
        return iormesh_dismiss(CHILD, b);
    }
    if (!strncmp(name, "withdraw", 8)) {
        sim_word(IORMESH_STATE_UNANN, b = iormesh_take_bound());
        return iormesh_withdraw(CHILD, sim_follow ? IORMESH_CLASS_FOLLOWED : IORMESH_CLASS_TARGET,
                                IORMESH_WORD(IORMESH_STATE_UNANN, b));
    }
    return sim_event(name);
}

int main(void) {
    char name[64];
    long r;

    for (int i = 0; i < 512; i++)
        sim_tslot[i] = sim_fslot[i] = i;
    if (scanf("%%63s %%d", name, &sim_at) != 2)
        return 1;
    r = sim_run(name);
    if (r == -1)
        return 1;
    if (sim_at && !sim_reused)
        printf("the element was not reused in the writer's %%d exchanges on it: ", sim_atomics);
    printf("%%ld %%c%%c %%d %%d %%d", r, sim_letter(SIM_T(CHILD).word, 'T'), sim_letter(SIM_F(CHILD).word, 'F'),
           sim_drops, sim_submitted, sim_discarded);
    if (sim_at)
        printf(" %%c", !sim_foreign && *sim_other_word == sim_other ? '=' : '!');
    printf("\n");
    return 0;
}
`

// wordReuseEvents is the harness's part for iormesh_gate_event_task: the
// signal hook's look at its recipient, which is not current, with an UNANN
// target word, live or past signal->live, and one with no entry.
const wordReuseEvents = `
static long sim_event(const char *name) {
    if (!strcmp(name, "recipient_live")) {
        sim_word(IORMESH_STATE_UNANN, iormesh_take_bound());
        return iormesh_gate_event_task(CHILD, NULL);
    }
    if (!strcmp(name, "recipient_dying")) {
        sim_word(IORMESH_STATE_UNANN, iormesh_take_bound());
        sim_live = 0;
        return iormesh_gate_event_task(CHILD, NULL);
    }
    if (!strcmp(name, "recipient_dying_untraced")) {
        sim_live = 0;
        return iormesh_gate_event_task(CHILD, NULL);
    }
    return -1;
}
`

// wordReuseScenarios: in is the harness's line, want its output. at 1 is
// the writer's first exchange on the child's element. A writer whose
// exchange lost to the reuse looks the key up again and acts on the
// child's new element as its word allows, or gives up; pid 201's word
// stays.
var wordReuseScenarios = []forkClassScenario{
	{"put_pending", "put_pending 0", "0 P- 0 0 0"},
	{"put_pending, reused", "put_pending 1", "1 U- 0 0 0 ="},
	{"put_pending, stale word", "put_pending_stale 0", "0 P- 0 0 0"},
	// The word of a process that started at its bound, or before it, is
	// that process's own and stays live (review of task ut4).
	{"put_pending, start at the bound", "put_pending_bound 0", "1 U- 0 0 0"},
	{"put_pending, start before the bound", "put_pending_own 0", "1 U- 0 0 0"},
	{"unput_pending", "unput_pending 0", "0 N- 0 0 0"},
	{"unput_pending, reused", "unput_pending 1", "0 U- 0 0 0 ="},
	{"rearm", "rearm 0", "1 U- 0 0 0"},
	{"rearm, reused", "rearm 1", "0 U- 0 0 0 ="},
	{"put_followed", "put_followed 0", "0 -U 0 0 0"},
	{"put_followed, reused", "put_followed 1", "0 -U 0 0 0 ="},
	{"activate", "activate 0", "2 T- 0 1 0"},
	{"activate, reused", "activate 1", "2 T- 0 1 1 ="},
	{"activate followed, reused", "activate_followed 1", "3 -F 0 1 1 ="},
	// Decision #52 (task oq4): the creator link is read before the
	// exchange; the reuse there gives the element, link and all, to pid
	// 201 (creator 88), and the child's key a new element (creator 120).
	// The record of the lost exchange, which names the child's first link
	// (100), is discarded; the one submitted names 120, never 88.
	{"activate link, reused", "activate_link 1", "120 -F 0 1 1 ="},
	{"refuse", "refuse 0", "0 N- 0 1 0"},
	{"refuse, reused", "refuse 1", "2 T- 0 1 0 ="},
	{"adopt target", "adopt 0", "3 U- 0 0 0"},
	{"adopt target, reused", "adopt 1", "2 U- 0 0 0 ="},
	{"adopt followed, reused", "adopt_followed 1", "2 -U 0 0 0 ="},
	{"verdict", "verdict 0", "1 U- 0 0 0"},
	{"verdict, reused", "verdict 1", "0 U- 0 0 0 ="},
	{"dismiss", "dismiss 0", "1 N- 0 0 0"},
	{"dismiss, reused", "dismiss 1", "0 U- 0 0 0 ="},
	// A dismissal acts on exactly PENDING(t) (review of task wt4): a word
	// of the same time in another state, a later exec's, and no entry stay.
	{"dismiss, adopted word", "dismiss_unann 0", "0 U- 0 0 0"},
	{"dismiss, traced word", "dismiss_traced 0", "0 T- 0 0 0"},
	{"dismiss, later exec", "dismiss_later 0", "0 P- 0 0 0"},
	{"dismiss, no entry", "dismiss_absent 0", "0 -- 0 0 0"},
	{"withdraw target", "withdraw 0", "1 N- 0 0 0"},
	{"withdraw target, reused", "withdraw 1", "0 U- 0 0 0 ="},
	{"withdraw followed, reused", "withdraw_followed 1", "0 -U 0 0 0 ="},
	{"recipient live", "recipient_live 0", "2 T- 0 1 0"},
	{"recipient dying", "recipient_dying 0", "0 U- 1 0 0"},
	{"recipient dying, untraced", "recipient_dying_untraced 0", "0 -- 0 0 0"},
}

// blindWrite is a writer's exchange as a blind write through the pointer:
// sim_moment marks where the exchange was, so the reuse comes there.
func blindWrite(ptr, word, result string) string {
	return fmt.Sprintf("(sim_moment(%s), *(%s) = %s, %s)", ptr, ptr, word, result)
}

// wordReuseMutations are the writers' blind writes, and the drop of
// iormesh_gate_event_task, each with the scenario that must catch it.
var wordReuseMutations = map[string]struct{ from, to, catch string }{
	"put_pending writes blindly": {"__sync_val_compare_and_swap(&t->word, w, v.word) == w",
		blindWrite("&t->word", "v.word", "1"), "put_pending, reused"},
	"unput_pending writes blindly": {"__sync_val_compare_and_swap(&t->word, IORMESH_WORD(IORMESH_STATE_PENDING, now),\n" +
		"                                    IORMESH_WORD(IORMESH_STATE_NONE, now));",
		blindWrite("&t->word", "IORMESH_WORD(IORMESH_STATE_NONE, now)", "0") + ";", "unput_pending, reused"},
	"the re-arm writes blindly": {
		"return __sync_val_compare_and_swap(wp, w, IORMESH_WORD(IORMESH_STATE_UNANN, IORMESH_WORD_TIME(w))) == w;",
		"return " + blindWrite("wp", "IORMESH_WORD(IORMESH_STATE_UNANN, IORMESH_WORD_TIME(w))", "1") + ";",
		"rearm, reused"},
	// The followed value is a struct since decision #52 (task oq4): the
	// exchange is on its word, with v's word.
	"put_followed writes blindly": {"__sync_val_compare_and_swap(&f->word, w, v->word) == w",
		blindWrite("&f->word", "v->word", "1"), "put_followed, reused"},
	"the activation writes blindly": {"__sync_val_compare_and_swap(wp, w, IORMESH_WORD(IORMESH_STATE_TRACED, start)) == w",
		blindWrite("wp", "IORMESH_WORD(IORMESH_STATE_TRACED, start)", "1"), "activate, reused"},
	"the refusal writes blindly": {
		"    if (__sync_val_compare_and_swap(wp, w, IORMESH_WORD(IORMESH_STATE_NONE, IORMESH_WORD_TIME(w))) != w)",
		"    if (" + blindWrite("wp", "IORMESH_WORD(IORMESH_STATE_NONE, IORMESH_WORD_TIME(w))", "0") + ")",
		"refuse, reused"},
	"the adoption writes blindly": {"__sync_val_compare_and_swap(wp, w, nw) != w",
		blindWrite("wp", "nw", "0"), "adopt target, reused"},
	"the verdict writes blindly": {
		"__sync_val_compare_and_swap(&e->word, w, IORMESH_WORD(IORMESH_STATE_UNANN, t)) == w",
		blindWrite("&e->word", "IORMESH_WORD(IORMESH_STATE_UNANN, t)", "1"), "verdict, reused"},
	"the dismissal writes blindly": {
		"__sync_val_compare_and_swap(&e->word, w, IORMESH_WORD(IORMESH_STATE_NONE, t)) == w",
		blindWrite("&e->word", "IORMESH_WORD(IORMESH_STATE_NONE, t)", "1"), "dismiss, reused"},
	// Review of task wt4: the state is part of what a dismissal compares.
	"the dismissal takes any word of the exec's time": {
		"__sync_val_compare_and_swap(&e->word, w, IORMESH_WORD(IORMESH_STATE_NONE, t)) == w",
		"(w = *(volatile __u64 *)&e->word, IORMESH_WORD_TIME(w) == t &&\n" +
			"            __sync_val_compare_and_swap(&e->word, w, IORMESH_WORD(IORMESH_STATE_NONE, t)) == w)",
		"dismiss, adopted word"},
	"the withdrawal writes blindly": {
		"!wp || __sync_val_compare_and_swap(wp, w, IORMESH_WORD(IORMESH_STATE_NONE, IORMESH_WORD_TIME(w))) != w",
		"!wp || " + blindWrite("wp", "IORMESH_WORD(IORMESH_STATE_NONE, IORMESH_WORD_TIME(w))", "0"),
		"withdraw target, reused"},
	// Review of task ut4: a process that started at its word's bound
	// passes it, as in the activation; >= would replace its own word.
	"the exec watch takes a word at its start for stale": {
		"IORMESH_WORD_STATE(w) == IORMESH_STATE_UNANN && start > IORMESH_WORD_TIME(w);",
		"IORMESH_WORD_STATE(w) == IORMESH_STATE_UNANN && start >= IORMESH_WORD_TIME(w);",
		"put_pending, start at the bound"},
	"a dying recipient's record is lost without a count": {
		"    if (!class && !iormesh_task_live(task) && iormesh_entry_live(pid))\n        ior_count_ringbuf_drop();\n",
		"", "recipient dying"},
}

var (
	// wordReuseHead joins a function's head that ends its line to the
	// name on the next, which extractCFunction does not find.
	wordReuseHead    = regexp.MustCompile(`(?m)^(static __always_inline [^\n(]*)\n(\w+\()`)
	wordReuseDefines = regexp.MustCompile(`(?m)^#define ((IORMESH_(CLASS|STATE|CLOCK|ADOPT|PENDING)_[A-Z]+|` +
		`IORMESH_ACT_[A-Z]+|IOR_EEXIST|IOR_E2BIG|IORMESH_PUT_TRIES|IORMESH_BOUND_TRIES|ACTIVATION_EVENT|` +
		`REFUSAL_EVENT) \w+|IORMESH_(TIME_MASK|WORD|WORD_STATE|WORD_TIME)\b.*)$`)
)

// wordReuseFileOrder is the order in which the functions are cut out: a
// function comes after those it calls.
var wordReuseFileOrder = []string{"filter.c", "activate.c", "exec.c", "userop.c"}

// wordReuseFunctions are the functions the harness cuts out, by file.
var wordReuseFunctions = map[string][]string{
	"filter.c": {"iormesh_following", "iormesh_entry_class", "iormesh_word_live", "iormesh_target_live",
		"iormesh_entry_live"},
	"activate.c": {"iormesh_take_bound", "iormesh_start_known", "iormesh_widen", "iormesh_reserve_act",
		"iormesh_refuse", "iormesh_act_link", "iormesh_act_word", "iormesh_act_once", "iormesh_activate", "iormesh_gate_task",
		"iormesh_gate_event_task"},
	"exec.c": {"iormesh_word_stale", "iormesh_put_pending", "iormesh_unput_pending", "iormesh_put_target", "iormesh_put_followed",
		"iormesh_rearm_word"},
	"userop.c": {"iormesh_adopt_word", "iormesh_adopt_insert", "iormesh_adopt_target", "iormesh_target_busy",
		"iormesh_adopt_followed", "iormesh_verdict", "iormesh_dismiss", "iormesh_withdraw"},
}

// wordReuseSource cuts the functions out of the sources (by file name),
// and the defines they need out of these, types.h and maps.h.
func wordReuseSource(headers string, sources map[string]string) (string, error) {
	var functions []string
	defines := headers
	for _, file := range wordReuseFileOrder {
		code := sources[file]
		defines += "\n" + code
		// iormesh_activate is not inlined in the object; here it may be.
		code = strings.ReplaceAll(stripCComments(code), "static __noinline ", "static __always_inline ")
		code = wordReuseHead.ReplaceAllString(code, "$1 $2")
		for _, name := range wordReuseFunctions[file] {
			fn := extractCFunction(code, name)
			if fn == "" {
				return "", fmt.Errorf("function %s not found in %s", name, file)
			}
			functions = append(functions, fn)
		}
	}
	found := wordReuseDefines.FindAllString(defines, -1)
	return fmt.Sprintf(wordReuseTemplate, strings.Join(found, "\n"), strings.Join(functions, "\n\n")+wordReuseEvents), nil
}

// wordReuseFiles returns the sources the harness cuts from, by file name.
func wordReuseFiles(t *testing.T) map[string]string {
	t.Helper()
	sources := map[string]string{}
	for _, file := range append([]string{"maps.h", "types.h"}, wordReuseFileOrder...) {
		code, err := readCSource(file)
		if err != nil {
			t.Fatal(err)
		}
		sources[file] = code
	}
	return sources
}

// compileWordReuse compiles the harness on the sources, by file name.
func compileWordReuse(t *testing.T, sources map[string]string) string {
	t.Helper()
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no host C compiler (cc) available")
	}
	src, err := wordReuseSource(sources["types.h"]+"\n"+sources["maps.h"], sources)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	srcPath, binary := filepath.Join(dir, "wordreuse.c"), filepath.Join(dir, "wordreuse")
	if err := os.WriteFile(srcPath, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(cc, "-O2", "-Wall", "-Werror", "-Wno-unused", "-o", binary, srcPath).CombinedOutput(); err != nil {
		t.Fatalf("compile harness: %v\n%s", err, out)
	}
	return binary
}

// wordReuseProblems runs every scenario and returns what failed, by name.
func wordReuseProblems(binary string) map[string]string {
	problems := map[string]string{}
	for _, sc := range wordReuseScenarios {
		if got := runForkClass(binary, sc.in); got != sc.want {
			problems[sc.name] = fmt.Sprintf("%q printed %q, want %q", sc.in, got, sc.want)
		}
	}
	return problems
}

func TestWordReuseScenarios(t *testing.T) {
	for name, problem := range wordReuseProblems(compileWordReuse(t, wordReuseFiles(t))) {
		t.Errorf("%s: %s", name, problem)
	}
}

// TestWordReuseScenariosCatchRegressions compiles each mutation and
// requires the scenario it names to fail.
func TestWordReuseScenariosCatchRegressions(t *testing.T) {
	sources := wordReuseFiles(t)
	for name, m := range wordReuseMutations {
		t.Run(name, func(t *testing.T) {
			mutated, n := map[string]string{}, 0
			for file, code := range sources {
				if strings.HasSuffix(file, ".c") {
					n += strings.Count(code, m.from)
					code = strings.Replace(code, m.from, m.to, 1)
				}
				mutated[file] = code
			}
			if n != 1 {
				t.Fatalf("mutation anchor occurs %d times in %v, want once: %q", n, wordReuseFileOrder, m.from)
			}
			problems := wordReuseProblems(compileWordReuse(t, mutated))
			if problems[m.catch] == "" {
				t.Fatalf("%q did not catch it; what did: %v", m.catch, problems)
			}
			t.Logf("%s: %s", m.catch, problems[m.catch])
		})
	}
}
