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

// The target hint (internal/c/targethint.c, task 9f4) is a bitmap in front
// of target_map: a clear bit makes filter() skip a pid without the hash
// lookup, so a bit lost for a live target is a process nobody traces. Its
// bits are set with an atomic or and cleared with an atomic and (decision
// #51), by the kernel's hooks and by userspace's test-run op alike, so two
// writers of one bit, or of one word, never lose or borrow a bit. A
// plain add, the code before, carried into the next bit when two setters
// or two clears met: on kernels without the exit tracepoint's group_dead
// field two exiting threads can both take the group for dead (exec.c,
// ior_exit_group_dead). As in the restart and rwagg harnesses, the real
// targethint.c helpers and exec.c's iormesh_forget_target and
// iormesh_drop_entries are compiled with the host C compiler against
// simulated maps, and each scenario also runs against mutated sources.
//
// It also races that exit with userspace's adoption of the same pid
// (userop.c, iormesh_adopt), step by step in every order (task qu4): the
// exit dropped the entries and then cleared the bit, and an adoption that
// inserted between the two left an entry without its bit, which no exit
// looks for, so its element was never free again. No kernel test can place
// an insert at a chosen step of the hook; TestAdoptExitRace (package
// internal, root) races the two for real.

// targetHintHarnessTemplate simulates the hint array, target_map and
// follow_map (small sets of tgids; decision #48). ior_exit_group_dead
// always reports a dead group, as the fallback may for every exiting
// thread. Commands, one output line each:
//
//	add P     an insert of P (iormesh_hint_set, then target_map)
//	follow P  the same into follow_map, also if P is in target_map
//	set2 P    two writers setting P's bit at once (a fork hook and
//	          userspace's op): both check the bit before either writes
//	exit P    one group-dead exit of P (iormesh_forget_target)
//	exitlive P an exit of P whose record took the group for live:
//	          the handler passes that verdict, which must hold even
//	          though ior_exit_group_dead would now say dead (task vq4)
//	exit2 P   two threads of P exiting at once: every atomic write of
//	          both exits is held back until both have run their checks,
//	          which is the interleaving the fallback allows. It is done
//	          once for each map call of the first one, which the second
//	          one's exit runs just before, and once after all of them. P
//	          is put back in between, so each has the same entries, and
//	          P's hint and all maps are then those of the first one
//	drop P    userspace deleting P's target_map entry alone (RemoveTarget;
//	          a dismissed exec's was deleted so until task wt4, and is a
//	          NONE word now)
//	racef P   one group-dead exit of P against one adoption of P as a
//	          followed process (userop.c, iormesh_adopt), in every order
//	          of their steps (task qu4): each look at the hint, each
//	          atomic write, each delete and the insert is a step, and
//	          each schedule starts from the state the command found.
//	          An order is wrong if it leaves P an entry without its hint
//	          bit, which no exit would ever remove
//	racet P   the same with an adoption as a target
//	hint P    iormesh_target_hint(P): 1 may be a target, 0 surely not
//	entries   how many entries target_map and follow_map have
//
// add, follow, set2, exit, exitlive, exit2, drop, racef and racet print
// "ok", or exit2 the number of the map call whose order gave another
// result, and a race "schedule N" for the first wrong order (bit i of N
// says which side takes step i: 0 the exit, 1 the adoption) or "steps" if
// the schedules were too short to cover every order; hint prints 1 or 0.
const targetHintHarnessTemplate = `#include <stdio.h>
#include <string.h>
#include <ucontext.h>

typedef unsigned int __u32;
typedef unsigned long long __u64;
#ifndef __always_inline
#define __always_inline inline __attribute__((always_inline))
#endif

%s

#define IORMESH_FOLLOWED 1

static int target_hint_kern, target_map, follow_map;
static __u64 sim_kern[IORMESH_HINT_KERN_WORDS];
struct sim_entries {
    __u32 targets[16], followed[16];
};
static struct sim_entries sim;
static int sim_defer, sim_pending;
static struct { __u64 *word, arg; int op; } sim_held[8];

// sim_at is the map call (1 is the first) before which the other thread's
// exit of sim_pid runs, 0 for none; sim_calls counts them.
static int sim_at, sim_calls;
static __u32 sim_pid;
static void sim_other(void);

// The race of an exit with an adoption (task qu4): each side runs in a
// context of its own, and sim_step, before each of its steps, gives the
// CPU back to sim_race, which picks the side of the next step.
static ucontext_t sim_back, sim_side[2];
static char sim_stack[2][1 << 16];
static int sim_racing, sim_cur, sim_done[2];

static void sim_step(void) {
    if (sim_racing)
        swapcontext(&sim_side[sim_cur], &sim_back);
}

static __u32 *sim_set(void *map) {
    if (map == &target_map)
        return sim.targets;
    return map == &follow_map ? sim.followed : NULL;
}

static __u32 *sim_find(__u32 *set, __u32 pid) {
    for (int i = 0; i < 16; i++)
        if (set[i] == pid)
            return &set[i];
    return NULL;
}

static void *bpf_map_lookup_elem(void *map, const void *key) {
    __u32 k = *(const __u32 *)key;

    sim_step();
    if (map == &target_hint_kern)
        return k < IORMESH_HINT_KERN_WORDS ? &sim_kern[k] : NULL;
    sim_other();
    return sim_find(sim_set(map), k);
}

static long bpf_map_delete_elem(void *map, const void *key) {
    __u32 *entry;

    sim_step();
    sim_other();
    entry = sim_find(sim_set(map), *(const __u32 *)key);
    if (!entry)
        return -2;
    *entry = 0;
    return 0;
}

static void sim_insert(void *map, __u32 pid) {
    __u32 *set = sim_set(map);

    if (!sim_find(set, pid))
        *sim_find(set, 0) = pid;
}

// sim_apply is one atomic write: 0 add, 1 or, 2 and. Each is atomic by
// itself; sim_atomic holds them back while sim_defer is set, so two
// writers' checks both come before either write.
static void sim_apply(__u64 *word, int op, __u64 arg) {
    if (op == 0)
        *word += arg;
    else if (op == 1)
        *word |= arg;
    else
        *word &= arg;
}

static void sim_atomic(__u64 *word, int op, __u64 arg) {
    sim_step();
    if (sim_defer && sim_pending < 8) {
        sim_held[sim_pending].word = word;
        sim_held[sim_pending].op = op;
        sim_held[sim_pending++].arg = arg;
        return;
    }
    sim_apply(word, op, arg);
}

static void sim_release(void) {
    sim_defer = 0;
    for (int i = 0; i < sim_pending; i++)
        sim_apply(sim_held[i].word, sim_held[i].op, sim_held[i].arg);
    sim_pending = 0;
}
#define __sync_fetch_and_add(p, v) sim_atomic((p), 0, (v))
#define __sync_fetch_and_or(p, v) sim_atomic((p), 1, (v))
#define __sync_fetch_and_and(p, v) sim_atomic((p), 2, (v))

static int ior_exit_group_dead(void *ctx) {
    (void)ctx;
    return 1;
}

// The adoption's write of its word, which this harness does not model
// (wordreuse_harness_test.go does): an insert, one step. The classes and
// answers are userop.c's and filter.c's; their values do not matter here.
#define IORMESH_CLASS_TARGET 2
#define IORMESH_CLASS_FOLLOWED 3
#define IORMESH_ADOPT_FAILED 0
#define IORMESH_ADOPT_WRITTEN 1
#define IORMESH_ADOPT_STOPPED 7

static int iormesh_following(void) {
    return 1;
}

static int iormesh_adopt_target(__u32 pid, __u64 bound) {
    (void)bound;
    sim_step();
    sim_insert(&target_map, pid);
    return IORMESH_ADOPT_WRITTEN;
}

static int iormesh_adopt_followed(__u32 pid, __u64 bound) {
    (void)bound;
    sim_step();
    sim_insert(&follow_map, pid);
    return IORMESH_ADOPT_WRITTEN;
}

%s

static void sim_other(void) {
    if (++sim_calls == sim_at) {
        sim_at = 0;
        iormesh_forget_target(NULL, sim_pid, 0, 0);
    }
}

static void sim_exit2(__u32 pid, int at) {
    sim_defer = 1;
    sim_at = at;
    sim_calls = 0;
    sim_pid = pid;
    iormesh_forget_target(NULL, pid, 0, 0);
    at = sim_at; // the other one has not run yet
    sim_at = 0;
    if (at)
        iormesh_forget_target(NULL, pid, 0, 0);
    sim_release();
}

// sim_orders runs sim_exit2 in each order and returns the first one whose
// result is not the first's, 0 if they are all the same.
static int sim_orders(__u32 pid) {
    struct sim_entries before = sim, after;
    __u64 word = sim_kern[pid >> 6], done;
    int at, calls;

    sim_exit2(pid, 1000); // one after the other
    after = sim;
    done = sim_kern[pid >> 6];
    for (at = 1; at < 1000; at++) {
        sim = before;
        sim_kern[pid >> 6] = word;
        sim_exit2(pid, at);
        calls = sim_calls;
        if (done != sim_kern[pid >> 6] || memcmp(&after, &sim, sizeof(sim)))
            return at;
        if (at > calls)
            return 0;
    }
    return -1;
}

// SIM_RACE_STEPS is how many steps a schedule names; the steps after them
// are the exit's, then the adoption's.
#define SIM_RACE_STEPS 14

static __u64 sim_race_class;

static void sim_exit_side(void) {
    iormesh_forget_target(NULL, sim_pid, 0, 0);
    sim_done[0] = 1;
}

static void sim_adopt_side(void) {
    iormesh_adopt(sim_pid, sim_race_class, 0);
    sim_done[1] = 1;
}

// sim_race runs one exit of sim_pid and one adoption of it by schedule and
// returns how many steps both took.
static int sim_race(unsigned schedule) {
    void (*sides[2])(void) = {sim_exit_side, sim_adopt_side};
    int steps = 0;

    for (int i = 0; i < 2; i++) {
        sim_done[i] = 0;
        getcontext(&sim_side[i]);
        sim_side[i].uc_stack.ss_sp = sim_stack[i];
        sim_side[i].uc_stack.ss_size = sizeof(sim_stack[i]);
        sim_side[i].uc_link = &sim_back;
        makecontext(&sim_side[i], sides[i], 0);
    }
    sim_racing = 1;
    for (; !sim_done[0] || !sim_done[1]; steps++) {
        int side = steps < SIM_RACE_STEPS ? (schedule >> steps) & 1 : 0;

        if (sim_done[side])
            side = !side;
        sim_cur = side;
        swapcontext(&sim_back, &sim_side[side]);
    }
    sim_racing = 0;
    return steps;
}

// sim_orphan says whether pid has an entry and no hint bit.
static int sim_orphan(__u32 pid) {
    return (sim_find(sim.targets, pid) || sim_find(sim.followed, pid)) && !iormesh_target_hint(pid);
}

// sim_races runs sim_race for every schedule, each from the state it
// found, and prints the first one that leaves pid an orphan, or "steps" if
// a race took more steps than a schedule names. It leaves the state of the
// last schedule: the adoption first, then the exit.
static void sim_races(__u32 pid, __u64 class) {
    struct sim_entries before = sim;
    __u64 word = sim_kern[pid >> 6];

    sim_pid = pid;
    sim_race_class = class;
    for (unsigned schedule = 0; schedule < 1U << SIM_RACE_STEPS; schedule++) {
        sim = before;
        sim_kern[pid >> 6] = word;
        if (sim_race(schedule) > SIM_RACE_STEPS) {
            printf("steps\n");
            return;
        }
        if (sim_orphan(pid)) {
            printf("schedule %%u\n", schedule);
            return;
        }
    }
    printf("ok\n");
}

int main(void) {
    char cmd[16];
    __u32 pid;

    while (scanf("%%15s %%u", cmd, &pid) == 2) {
        if (!strcmp(cmd, "add")) {
            iormesh_hint_set(pid);
            sim_insert(&target_map, pid);
        } else if (!strcmp(cmd, "follow")) {
            iormesh_hint_set(pid);
            sim_insert(&follow_map, pid);
        } else if (!strcmp(cmd, "set2")) {
            sim_defer = 1;
            iormesh_hint_set(pid);
            iormesh_hint_set(pid);
            sim_release();
        } else if (!strcmp(cmd, "exit")) {
            iormesh_forget_target(NULL, pid, 0, 0);
        } else if (!strcmp(cmd, "exitlive")) {
            iormesh_forget_target(NULL, pid, 1, 0);
        } else if (!strcmp(cmd, "exit2")) {
            int bad = sim_orders(pid);

            if (bad) {
                printf("%%d\n", bad);
                continue;
            }
        } else if (!strcmp(cmd, "entries")) {
            int n = 0;

            for (int i = 0; i < 16; i++)
                n += (sim.targets[i] != 0) + (sim.followed[i] != 0);
            printf("%%d\n", n);
            continue;
        } else if (!strcmp(cmd, "racef") || !strcmp(cmd, "racet")) {
            sim_races(pid, cmd[4] == 'f' ? IORMESH_CLASS_FOLLOWED : IORMESH_CLASS_TARGET);
            continue;
        } else if (!strcmp(cmd, "drop")) {
            bpf_map_delete_elem(&target_map, &pid);
        } else if (!strcmp(cmd, "hint")) {
            printf("%%d\n", iormesh_target_hint(pid) ? 1 : 0);
            continue;
        }
        printf("ok\n");
    }
    return 0;
}
`

type targetHintStep struct{ cmd, want string }

type targetHintScenario struct {
	name  string
	steps []targetHintStep
}

// targetHintScenarios: pids 100 and 101 share a word, as a process and its
// followed child often do.
var targetHintScenarios = []targetHintScenario{
	{name: "double group-dead exit keeps the neighbour", steps: []targetHintStep{
		{"add 100", "ok"}, {"add 101", "ok"}, {"exit2 100", "ok"},
		{"hint 101", "1"}, {"hint 100", "0"},
	}},
	{name: "exit clears the bit and the pid starts clear", steps: []targetHintStep{
		{"add 100", "ok"}, {"exit 100", "ok"}, {"hint 100", "0"},
		{"add 100", "ok"}, {"hint 100", "1"}, {"exit 100", "ok"}, {"hint 100", "0"},
	}},
	{name: "an exit clears a bit without an entry", steps: []targetHintStep{
		{"add 102", "ok"}, {"add 103", "ok"}, {"drop 102", "ok"}, {"hint 102", "1"},
		{"exit 102", "ok"}, {"hint 102", "0"}, {"hint 103", "1"},
		{"add 102", "ok"}, {"hint 102", "1"},
	}},
	{name: "two setters at once keep one bit", steps: []targetHintStep{
		{"add 103", "ok"}, {"set2 100", "ok"}, {"hint 100", "1"}, {"hint 101", "0"},
		{"set2 103", "ok"}, {"hint 103", "1"}, {"hint 104", "0"},
	}},
	{name: "double exit of a followed process", steps: []targetHintStep{
		{"follow 100", "ok"}, {"follow 101", "ok"}, {"exit2 100", "ok"},
		{"hint 101", "1"}, {"hint 100", "0"}, {"entries 0", "1"},
	}},
	{name: "double exit of a process in both maps", steps: []targetHintStep{
		{"follow 100", "ok"}, {"add 100", "ok"}, {"follow 101", "ok"}, {"exit2 100", "ok"},
		{"hint 101", "1"}, {"hint 100", "0"}, {"entries 0", "1"},
	}},
	// Task qu4. A followed process taken on, one in both maps, a bit
	// without an entry (a pid userspace removed) and a pid nothing knows: no
	// order leaves an entry without its bit, and the neighbour keeps its.
	{name: "an adoption racing the exit leaves no entry without its bit", steps: []targetHintStep{
		{"follow 100", "ok"}, {"follow 101", "ok"}, {"racef 100", "ok"}, {"hint 101", "1"},
		{"add 100", "ok"}, {"follow 100", "ok"}, {"racet 100", "ok"}, {"racef 100", "ok"},
		{"add 102", "ok"}, {"drop 102", "ok"}, {"racet 102", "ok"}, {"racef 102", "ok"},
		{"racef 104", "ok"}, {"racet 105", "ok"}, {"hint 101", "1"},
	}},
	{name: "an exit recorded as live keeps the entries", steps: []targetHintStep{
		{"add 100", "ok"}, {"follow 100", "ok"}, {"exitlive 100", "ok"},
		{"hint 100", "1"}, {"entries 0", "2"}, {"exit 100", "ok"}, {"entries 0", "0"},
	}},
}

// targetHintMutations are regressions of exec.c or targethint.c, each with
// the scenario that must catch it: the clear and the set by a plain add,
// the code before decision #51 (the double exit then borrows pid 101's bit,
// two setters carry into it), a followed entry or a target entry that
// stays, so its room is never free again, a clear that waits for a
// deleted entry, which leaves a removed pid's bit set, and a second read
// of the group's death after the exit record's, which on el9 dropped the
// entries before the last thread's exit (task vq4).
var targetHintMutations = map[string]struct{ file, from, to, catch string }{
	"clear by a plain subtraction": {"targethint.c",
		"__sync_fetch_and_and(k, ~bit);",
		"__sync_fetch_and_add(k, -bit);",
		"double group-dead exit keeps the neighbour"},
	"set by a plain add": {"targethint.c",
		"__sync_fetch_and_or(k, bit);",
		"__sync_fetch_and_add(k, bit);",
		"two setters at once keep one bit"},
	"a followed entry stays": {"exec.c",
		"        bpf_map_delete_elem(&follow_map, &tgid);\n",
		"",
		"double exit of a followed process"},
	"the target entry stays": {"exec.c",
		"    bpf_map_delete_elem(&target_map, &tgid);\n}",
		"}",
		"double exit of a process in both maps"},
	"the group read again after the record": {"exec.c",
		"    if (!read)\n        group_dead = ior_exit_group_dead(ctx);",
		"    group_dead = ior_exit_group_dead(ctx);",
		"an exit recorded as live keeps the entries"},
	// Task qu4: without either half an order of the race leaves an entry
	// behind a clear bit. The exit that does not drop again loses the
	// insert between its drop and its clear; the adoption that does not
	// set again loses its insert after the exit's last drop, as its first
	// set found the bit still set.
	"the exit does not drop again after its clear": {"exec.c",
		"    iormesh_hint_clear(tgid);\n    iormesh_drop_entries(tgid);\n",
		"    iormesh_hint_clear(tgid);\n",
		"an adoption racing the exit leaves no entry without its bit"},
	"the adoption does not set the bit again": {"userop.c",
		"    iormesh_hint_set(pid);\n    return r;",
		"    return r;",
		"an adoption racing the exit leaves no entry without its bit"},
	"clear only after a delete": {"exec.c",
		"    iormesh_drop_entries(tgid);\n    iormesh_hint_clear(tgid);",
		"    if (!bpf_map_delete_elem(&target_map, &tgid))\n        iormesh_hint_clear(tgid);\n" +
			"    iormesh_drop_entries(tgid);",
		"an exit clears a bit without an entry"},
}

var targetHintDefineRE = regexp.MustCompile(`(?m)^#define IORMESH_HINT_[A-Z_]+ .*$`)

// targetHintFiles are the sources the harness cuts from, in the order of
// its functions, and targetHintFunctions the functions of each: the
// helpers of targethint.c, the removal of an exited process's entries of
// exec.c, and userspace's adoption of userop.c.
var (
	targetHintFiles     = []string{"targethint.c", "exec.c", "userop.c"}
	targetHintFunctions = map[string][]string{
		"targethint.c": {"iormesh_hint_kern_word", "iormesh_target_hint", "iormesh_hint_set", "iormesh_hint_clear"},
		"exec.c":       {"iormesh_drop_entries", "iormesh_forget_target"},
		"userop.c":     {"iormesh_adopt"},
	}
)

// targetHintHarnessSource cuts the defines out of targethint.c and the
// functions out of sources, by file name (targetHintFunctions).
func targetHintHarnessSource(sources map[string]string) (string, error) {
	var functions []string
	for _, file := range targetHintFiles {
		code := stripCComments(sources[file])
		for _, name := range targetHintFunctions[file] {
			fn := extractCFunction(code, name)
			if fn == "" {
				return "", fmt.Errorf("function %s not found in %s", name, file)
			}
			functions = append(functions, fn)
		}
	}
	defines := strings.Join(targetHintDefineRE.FindAllString(sources["targethint.c"], -1), "\n")
	return fmt.Sprintf(targetHintHarnessTemplate, defines, strings.Join(functions, "\n\n")), nil
}

func compileTargetHintHarness(t *testing.T, sources map[string]string) string {
	t.Helper()
	cc, err := exec.LookPath("cc")
	if err != nil {
		t.Skip("no host C compiler (cc) available")
	}
	src, err := targetHintHarnessSource(sources)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	srcPath := filepath.Join(dir, "targethint_harness.c")
	if err := os.WriteFile(srcPath, []byte(src), 0o600); err != nil {
		t.Fatalf("write harness: %v", err)
	}
	binary := filepath.Join(dir, "targethint_harness")
	out, err := exec.Command(cc, "-O2", "-Wall", "-Werror", "-o", binary, srcPath).CombinedOutput()
	if err != nil {
		t.Fatalf("compile harness: %v\n%s", err, out)
	}
	return binary
}

// runTargetHintScenario returns one message per step whose output differs.
func runTargetHintScenario(binary string, sc targetHintScenario) []string {
	cmds := make([]string, len(sc.steps))
	for i, step := range sc.steps {
		cmds[i] = step.cmd
	}
	cmd := exec.Command(binary)
	cmd.Stdin = strings.NewReader(strings.Join(cmds, "\n") + "\n")
	out, err := cmd.Output()
	if err != nil {
		return []string{fmt.Sprintf("%s: harness failed: %v", sc.name, err)}
	}
	lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
	if len(lines) != len(sc.steps) {
		return []string{fmt.Sprintf("%s: %d lines for %d steps", sc.name, len(lines), len(sc.steps))}
	}
	var problems []string
	for i, step := range sc.steps {
		if lines[i] != step.want {
			problems = append(problems, fmt.Sprintf("%s: step %d %q printed %q, want %q",
				sc.name, i, step.cmd, lines[i], step.want))
		}
	}
	return problems
}

// readTargetHintSources reads the harness's sources, by file name.
func readTargetHintSources(t *testing.T) map[string]string {
	t.Helper()
	sources := map[string]string{}
	for _, file := range targetHintFiles {
		code, err := readCSource(file)
		if err != nil {
			t.Fatal(err)
		}
		sources[file] = code
	}
	return sources
}

func TestTargetHintScenarios(t *testing.T) {
	binary := compileTargetHintHarness(t, readTargetHintSources(t))
	for _, sc := range targetHintScenarios {
		t.Run(sc.name, func(t *testing.T) {
			for _, problem := range runTargetHintScenario(binary, sc) {
				t.Error(problem)
			}
		})
	}
}

// TestTargetHintScenariosCatchRegressions compiles each mutation and
// requires its scenario to fail on it.
func TestTargetHintScenariosCatchRegressions(t *testing.T) {
	sources := readTargetHintSources(t)
	for name, m := range targetHintMutations {
		t.Run(name, func(t *testing.T) {
			src := map[string]string{}
			for file, code := range sources {
				src[file] = code
			}
			if strings.Count(src[m.file], m.from) != 1 {
				t.Fatalf("mutation anchor must occur exactly once in %s: %q", m.file, m.from)
			}
			src[m.file] = strings.Replace(src[m.file], m.from, m.to, 1)
			binary := compileTargetHintHarness(t, src)
			for _, sc := range targetHintScenarios {
				if sc.name == m.catch {
					if problems := runTargetHintScenario(binary, sc); len(problems) > 0 {
						t.Log(problems[0])
						return
					}
				}
			}
			t.Fatalf("scenario %q did not catch the regression", m.catch)
		})
	}
}
