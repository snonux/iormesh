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
// acting between two of the hook's map calls. The activation itself
// (activate.c) is simulated: a word activates if the process started at or
// before its time, and is withdrawn otherwise.

// forkClassHarnessTemplate simulates target_map and follow_map, which have
// room for two entries each, and one bit per pid for both hint bitmaps. It
// reads one line per scenario,
//
//	<creator> <creator's entry> <child's entry> <others> <at> <mode>
//
// runs the hook for a new process, and prints the class in its record (x:
// none), the child's entries after it, the class the child's first event
// activates, how many children the budget refused, the drops, the refused
// activations, and the records submitted and discarded. An entry is n
// (none), t (target), f (followed), p (pending) or b (target and
// followed), all bare TRACED words with no start as userspace's AddTarget
// writes them, and a capital N is none with the hint bit set. others is how
// many other entries there are in each map, as two digits. Before the
// hook's map call number at (0: never), userspace takes the child on as a
// target, with a bound after its start. mode is 0, or 1 for a full ring
// buffer, or 2 for no bound to be had. The child is pid 200 and started at
// 50; a creator at 45, after the session's epoch (40), but pid 99 at 10.
// Bounds start at 101.
//
// With the arguments "filter" or "class" and a number, it runs sim_read
// instead.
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
#define ROOM 2

struct iormesh_target {
    __u64 word;
    __u32 gap;
    __u32 pad;
};

%s

// A word of 0 (NONE at time 0) is no entry here.
#define SIM_STATE(pid) IORMESH_WORD_STATE(sim_target[pid].word)
#define SIM_TRACED IORMESH_WORD(IORMESH_STATE_TRACED, 0)

static int IORMESH_FOLLOWED = 1;
static int target_map, follow_map, follow_refused_map;
static struct iormesh_target sim_target[256];
static __u64 sim_followed[256];
static __u32 sim_hint[256];
static __u64 sim_refused, sim_clock = 100, sim_epoch = 40;
static int sim_drops, sim_at, sim_calls, sim_mode, sim_act_refused;
static char sim_user;

// What iormesh_on_newtask needs besides the maps. The ring buffer gives one
// record, or none if it is full.
struct task_newtask_event {
    __u32 pid;
};
static const __u32 IOR_PID_FILTER = -1, TID_FILTER = -1;
static struct task_newtask_event sim_event;
static int event_map, sim_emitted, sim_discarded, sim_cls = -1;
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

static __u64 iormesh_take_bound(void) {
    return sim_mode == 2 ? 0 : ++sim_clock;
}

static __u64 *iormesh_clock(__u32 i) {
    return i == IORMESH_CLOCK_EPOCH ? &sim_epoch : NULL;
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
        n += followed ? sim_followed[i] != 0 : sim_target[i].word != 0;
    return n;
}

// sim_step is before each map call of the hook. Userspace either takes the
// child on (a, a bound after its start) or moves it from followed to target
// (r, for the readers).
static void sim_step(void) {
    if (++sim_calls != sim_at)
        return;
    sim_hint[CHILD] = 1;
    if (sim_user == 'r') {
        sim_target[CHILD].word = SIM_TRACED;
        sim_followed[CHILD] = 0;
        return;
    }
    sim_target[CHILD].word = IORMESH_WORD(IORMESH_STATE_UNANN, 60);
}

static void *bpf_map_lookup_elem(void *map, const void *key) {
    __u32 pid = *(const __u32 *)key;

    if (map == &follow_refused_map)
        return &sim_refused;
    sim_step();
    if (map == &target_map)
        return sim_target[pid].word ? &sim_target[pid] : NULL;
    return sim_followed[pid] ? &sim_followed[pid] : NULL;
}

static long bpf_map_update_elem(void *map, const void *key, const void *value, __u64 flags) {
    __u32 pid = *(const __u32 *)key;
    int followed = map == &follow_map, there;

    sim_step();
    there = followed ? sim_followed[pid] != 0 : sim_target[pid].word != 0;
    if (there && flags == BPF_NOEXIST)
        return -IOR_EEXIST;
    if (!there && sim_count(followed) >= ROOM)
        return -IOR_E2BIG;
    if (followed)
        sim_followed[pid] = *(const __u64 *)value;
    else
        sim_target[pid] = *(const struct iormesh_target *)value;
    return 0;
}

static long bpf_map_delete_elem(void *map, const void *key) {
    __u32 pid = *(const __u32 *)key;

    sim_step();
    if (map == &follow_map)
        sim_followed[pid] = 0;
    else
        sim_target[pid].word = 0;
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
static __u32 iormesh_activate(__u32 pid, __u64 task) {
    (void)task;
    if (sim_act_word(&sim_target[pid].word))
        return IORMESH_CLASS_TARGET;
    if (sim_act_word(&sim_followed[pid]))
        return IORMESH_CLASS_FOLLOWED;
    return SIM_STATE(pid) == IORMESH_STATE_TRACED ? IORMESH_CLASS_TARGET : 0;
}

%s

static void sim_put(__u32 pid, char entry) {
    sim_hint[pid] = entry != 'n';
    if (entry == 't' || entry == 'b')
        sim_target[pid].word = SIM_TRACED;
    if (entry == 'p')
        sim_target[pid].word = IORMESH_WORD(IORMESH_STATE_PENDING, 1);
    if (entry == 'f' || entry == 'b')
        sim_followed[pid] = SIM_TRACED;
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
    printf("%%u %%u\n", got, sim_target[CHILD].gap);
    return 0;
}

int main(int argc, char **argv) {
    char creator_entry, child_entry, targets, followed;
    __u32 creator, child;

    if (argc == 3)
        return sim_read(argv[1][0] == 'f', argv[2][0] - '0');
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
    sim_user = 'a';
    iormesh_on_newtask(0, CHILD);
    if (sim_at > sim_calls)
        printf("userspace did not act in the hook's %%d map calls: ", sim_calls);
    sim_at = 0;
    if (sim_cls < 0)
        printf("x ");
    else
        printf("%%d ", sim_cls);
    printf("%%c%%c ", sim_letter(sim_target[CHILD].word, 'T'), sim_letter(sim_followed[CHILD], 'F'));
    child = iormesh_gate(CHILD);
    printf("%%u %%llu %%d %%d %%d %%d\n", child, sim_refused, sim_drops, sim_act_refused, sim_emitted, sim_discarded);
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
// which userspace takes the child on.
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

// forkClassMutations are regressions of exec.c or filter.c, each with what
// must catch it.
var forkClassMutations = map[string]struct{ from, to, catch string }{
	"nothing is inherited": {"        iormesh_make_target(child, *bound);\n        return cls;", "        return cls;",
		"target creator"},
	"target is always inherited": {"        return iormesh_make_followed(child, *bound);",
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
		"    // The class for good is read after the reserve (fq4's order, above).\n",
		"    if (!ev) {\n        ior_count_ringbuf_drop();\n        return;\n    }\n",
		"reserve fails, followed creator"},
	"a failed reserve is no drop": {"        if (scope_flags != IORMESH_NEWTASK_SILENT)\n            ior_count_ringbuf_drop();",
		"", "reserve fails, target creator"},
	"a failed reserve is a drop also without a record due": {
		"        if (scope_flags != IORMESH_NEWTASK_SILENT)\n            ior_count_ringbuf_drop();",
		"        ior_count_ringbuf_drop();", "reserve fails, refused child"},
	"no second target_map read in the filter": {"        t = bpf_map_lookup_elem(&target_map, &tgid);\n" +
		"        if (t && IORMESH_WORD_STATE(t->word) == IORMESH_STATE_TRACED)\n            return IORMESH_CLASS_TARGET;\n    }",
		"    }", "filter"},
}

var (
	// forkClassHead is the start of a function whose name is on the next
	// line, which extractCFunction does not find.
	forkClassHead    = regexp.MustCompile(`(?m)^(static __always_inline \w+)\n`)
	forkClassDefines = regexp.MustCompile(`(?m)^#define ((IORMESH_(CLASS|STATE)_[A-Z]+|IOR_CLONE_(THREAD|FILES)|` +
		`IOR_NEWTASK_CHILD_OUT_OF_SCOPE|IORMESH_NEWTASK_SILENT|IORMESH_CLOCK_[A-Z]+|IORMESH_ACT_LOST|IOR_EEXIST|` +
		`IORMESH_PUT_TRIES) \w+|IORMESH_(TIME_MASK|WORD|WORD_STATE|WORD_TIME)\b.*)$`)
)

// forkClassFunctions are the functions the harness cuts out, by file.
var forkClassFunctions = map[string][]string{
	"filter.c": {"iormesh_entry_class", "iormesh_pid_targeted", "iormesh_word_live", "iormesh_target_live",
		"iormesh_entry_live", "iormesh_gate", "iormesh_filter_tgid"},
	"exec.c": {"iormesh_put_target", "iormesh_put_followed", "iormesh_rearm_word", "iormesh_rearm",
		"iormesh_make_target", "iormesh_make_followed", "iormesh_raise", "iormesh_older_than_session",
		"iormesh_inherit", "iormesh_tid_in_scope", "iormesh_newtask_scope", "iormesh_on_newtask"},
}

// forkClassSource cuts the functions out of filter.c and exec.c, and the
// defines they need out of these and maps.h.
func forkClassSource(mapsH, filterC, execC string) (string, error) {
	var functions []string
	for _, file := range []string{"filter.c", "exec.c"} {
		code := map[string]string{"filter.c": filterC, "exec.c": execC}[file]
		for _, name := range forkClassFunctions[file] {
			fn := extractCFunction(forkClassHead.ReplaceAllString(stripCComments(code), "$1 "), name)
			if fn == "" {
				return "", fmt.Errorf("function %s not found in %s", name, file)
			}
			functions = append(functions, fn)
		}
	}
	defines := forkClassDefines.FindAllString(mapsH+"\n"+filterC+"\n"+execC, -1)
	return fmt.Sprintf(forkClassHarnessTemplate, strings.Join(defines, "\n"), strings.Join(functions, "\n\n")), nil
}

// forkClassFiles returns exec.c and filter.c.
func forkClassFiles(t *testing.T) (execC, filterC string) {
	t.Helper()
	execC, err1 := readCSource("exec.c")
	filterC, err2 := readCSource("filter.c")
	if err1 != nil || err2 != nil {
		t.Fatal(err1, err2)
	}
	return execC, filterC
}

// compileForkClass compiles the harness on the sources, execC and filterC
// in place of exec.c and filter.c.
func compileForkClass(t *testing.T, execC, filterC string) string {
	t.Helper()
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no host C compiler (cc) available")
	}
	mapsH, err := readCSource("maps.h")
	if err != nil {
		t.Fatal(err)
	}
	src, err := forkClassSource(mapsH, filterC, execC)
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

// forkClassProblems runs every scenario and both races, and returns what
// failed, by name ("race" for forkClassRace, the reader for forkReadRace).
func forkClassProblems(binary string) map[string]string {
	problems := map[string]string{}
	for _, sc := range forkClassScenarios {
		if got := runForkClass(binary, sc.in); got != sc.want {
			problems[sc.name] = fmt.Sprintf("%q printed %q, want %q", sc.in, got, sc.want)
		}
	}
	for at := 1; at <= forkClassRace.calls; at++ {
		in := fmt.Sprintf(forkClassRace.in, at)
		if got := runForkClass(binary, in); got != forkClassRace.want {
			problems["race"] += fmt.Sprintf("%q printed %q, want %q; ", in, got, forkClassRace.want)
		}
	}
	for reader, want := range forkReadRace {
		for _, at := range []string{"1", "2"} {
			if got := runForkClass(binary, "", reader, at); got != want {
				problems[reader] += fmt.Sprintf("before map call %s it printed %q, want %q; ", at, got, want)
			}
		}
	}
	return problems
}

func TestForkClassScenarios(t *testing.T) {
	execC, filterC := forkClassFiles(t)
	for name, problem := range forkClassProblems(compileForkClass(t, execC, filterC)) {
		t.Errorf("%s: %s", name, problem)
	}
}

// TestForkClassScenariosCatchRegressions compiles each mutation and
// requires the scenario it names to fail.
func TestForkClassScenariosCatchRegressions(t *testing.T) {
	execC, filterC := forkClassFiles(t)
	for name, m := range forkClassMutations {
		t.Run(name, func(t *testing.T) {
			if n := strings.Count(execC, m.from) + strings.Count(filterC, m.from); n != 1 {
				t.Fatalf("mutation anchor occurs %d times in exec.c and filter.c, want once: %q", n, m.from)
			}
			problems := forkClassProblems(compileForkClass(t, strings.Replace(execC, m.from, m.to, 1),
				strings.Replace(filterC, m.from, m.to, 1)))
			if problems[m.catch] == "" {
				t.Fatalf("%q did not catch it; what did: %v", m.catch, problems)
			}
		})
	}
}

// TestForkClassOrder: the fork hook reserves its record before it reads the
// creator's class for good (iormesh_entry_class; its gate before only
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
	for _, call := range []string{"iormesh_rearm(", "iormesh_gate(", "bpf_ringbuf_reserve(", "iormesh_entry_class(",
		"iormesh_inherit(", "iormesh_newtask_scope(", "ior_emit_task_newtask("} {
		at := strings.Index(body[pos:], call)
		if at < 0 || strings.Count(body, call) != 1 {
			t.Fatalf("iormesh_on_newtask does not call %s once and in order:\n%s", call, body)
		}
		pos += at
	}
}
