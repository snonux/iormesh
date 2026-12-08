package internal_test

// Root tests of taking a running process on (decision #51, task kq4): the
// pidfd, the bound, the check, then the word; a stranger that gets the pid
// of a process whose word was left behind is refused; each class has its
// own bound. Each check runs in a private PID namespace of its own, where it
// forces pid reuse with clone3's set_tid (classFork checks the namespace),
// and traces only the processes it starts there. Listed in
// gatecmd.RootBPFTests; `mage bpfRootTest` runs them.

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
	"unsafe"

	"git.buetow.org/iormesh/internal/boottime"
	ibpf "git.buetow.org/iormesh/internal/bpf"
	tspec "git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// adoptCheckEnv names the check runClassAdopt runs.
const adoptCheckEnv = "IORMESH_ADOPT_CHECK"

// adoptPid is the pid the checks force; adoptOther a second one.
const (
	adoptPid   = 31000
	adoptOther = 31001
)

// adoptNSLimit is how long one check may take in its namespace.
const adoptNSLimit = time.Minute

// adoptChecks are runClassAdopt's checks, by name. Each gets pid 1 of the
// namespace as a worker and opens its own tracer.
var adoptChecks = map[string]func(first *classWorker) error{
	"stranger":     checkStranger,
	"zombie":       checkZombie,
	"skipped-exit": checkSkippedExit,
	"shared-bound": checkSharedBound,
	"raise":        checkRaise,
	"start-gone":   checkStartGone,
	"verdict":      checkVerdict,
	"sweep":        checkSweep,
	"link":         checkLink,
	"promote":      checkPromote,
	"stale-exec":   checkStaleExec,
	"exit-race":    checkExitRace,
	"dismiss":      checkDismiss,
	"dismiss-held": checkDismissHeld,
}

// runAdoptCheck runs the check name in a private PID namespace.
func runAdoptCheck(t *testing.T, name string) { runAdoptCheckIn(t, name, nil) }

// runAdoptCheckFor is runAdoptCheck with its own time limit.
func runAdoptCheckFor(t *testing.T, name string, limit time.Duration) {
	runAdoptCheckLimit(t, name, nil, limit)
}

// runAdoptCheckIn is runAdoptCheck with more unshare flags (runInNS).
func runAdoptCheckIn(t *testing.T, name string, flags []string) {
	runAdoptCheckLimit(t, name, flags, adoptNSLimit)
}

// runAdoptCheckLimit is runAdoptCheckIn with the check's time limit.
func runAdoptCheckLimit(t *testing.T, name string, flags []string, limit time.Duration) {
	requireRoot(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	env := []string{classRoleEnv + "=" + classInit, nsTracerEnv + "=" + classAdopt, adoptCheckEnv + "=" + name}
	out, err := runInNS(t, limit, flags, env, self, "-test.run=^$")
	if err != nil || !bytes.Contains(out, []byte("ok: "+name)) {
		t.Fatalf("namespace tracer: %v\n%s", err, out)
	}
	// A check's measurement is its result (TestDismissedExecsHold).
	for line := range strings.Lines(string(out)) {
		if strings.HasPrefix(line, "measured: ") {
			t.Log(strings.TrimSpace(line))
		}
	}
}

// runClassAdopt is the role classAdopt. Fds 3 and 4 are for pid 1's
// commands and answers (runClassInit).
func runClassAdopt() error {
	if err := inPrivatePidNS(); err != nil {
		return err
	}
	name := os.Getenv(adoptCheckEnv)
	check, ok := adoptChecks[name]
	if !ok {
		return fmt.Errorf("no check %q", name)
	}
	first := &classWorker{in: os.NewFile(3, "commands"), out: bufio.NewScanner(os.NewFile(4, "answers")), pid: 1}
	if err := first.ready(); err != nil {
		return err
	}
	if err := check(first); err != nil {
		return err
	}
	fmt.Println("ok: " + name)
	return nil
}

// openAdoptTracer opens a tracer that follows, in the namespace.
func openAdoptTracer(cfg ibpf.Config) (*ibpf.Tracer, error) {
	cfg.Followed = 8
	tr, err := ibpf.Open(cfg)
	if err == nil && tr.PidNS() == 0 {
		err = errors.Join(errors.New("the tracer reports the initial PID namespace"), tr.Close())
	}
	return tr, err
}

// settled runs the activation pass, so a process taken on that makes no
// event has its entries settled, and returns them (rawEntries).
func settled(tr *ibpf.Tracer, pid uint32) (string, error) {
	if err := tr.ActivationPass(); err != nil {
		return "", err
	}
	return rawEntries(tr, pid)
}

// TestAdoptStranger (flaw A of decision #51): the process taken on exits
// and is reaped after its identity was checked, and a stranger gets its
// pid before the bound. The pidfd check after the bound sees the first one
// gone, so nothing is written, and the stranger, which started before the
// bound, is not traced. Writing the word before that check traces it.
func TestAdoptStranger(t *testing.T) { runAdoptCheck(t, "stranger") }

func checkStranger(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	if _, err := first.do("hold %d", adoptPid); err != nil {
		return err
	}
	var reused error
	_, a, err := tr.TakeOn(adoptPid, types.ClassTarget, func() bool {
		_, err1 := first.do("kill %d", adoptPid)
		_, err2 := first.do("hold %d", adoptPid)
		reused = errors.Join(err1, err2)
		return true
	})
	if err := errors.Join(err, reused); err != nil {
		return err
	}
	entries, err := settled(tr, adoptPid)
	if err != nil {
		return err
	}
	if a.Taken() || entries != "--" {
		return fmt.Errorf("taken %v (%d), entries %s; want not taken and none", a.Taken(), a, entries)
	}
	_, err = first.do("kill %d", adoptPid)
	return err
}

// TestAdoptZombie: a process that has exited but is not reaped yet still
// has its pid and its /proc identity, but its exit hook ran, so nothing
// would remove a word written for it. Its pidfd says it ended, so nothing
// is written (decision #51's pidfd check).
func TestAdoptZombie(t *testing.T) { runAdoptCheck(t, "zombie") }

func checkZombie(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	if err := zombieAt(first, adoptPid); err != nil {
		return err
	}
	_, a, err := tr.TakeOn(adoptPid, types.ClassTarget, func() bool { return true })
	if err != nil {
		return err
	}
	entries, err := settled(tr, adoptPid)
	if err != nil {
		return err
	}
	if a != ibpf.AdoptGone || entries != "--" {
		return fmt.Errorf("adoption %d, entries %s; want gone and none", a, entries)
	}
	_, err = first.do("reap %d", adoptPid)
	return err
}

// zombieAt has first fork a child at pid and kill it without reaping it,
// and waits until it is a zombie. It polls /proc every 10ms, for at most
// 5 s: the exit runs on its own after the signal.
func zombieAt(first *classWorker, pid uint32) error {
	if _, err := first.do("hold %d", pid); err != nil {
		return err
	}
	if _, err := first.do("zap %d", pid); err != nil {
		return err
	}
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		stat, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
		if err != nil {
			return err
		}
		if _, rest, ok := strings.Cut(string(stat), ") "); ok && strings.HasPrefix(rest, "Z") {
			return nil
		}
	}
	return fmt.Errorf("pid %d is no zombie after 5 s", pid)
}

// TestAdoptSkippedExit: a process was taken on, as a target or followed,
// and its word stayed behind (its exit hook was skipped; here the word is
// written after the exit). A stranger that gets its pid started after the
// word's bound and is refused, counted and withdrawn (NONE).
func TestAdoptSkippedExit(t *testing.T) { runAdoptCheck(t, "skipped-exit") }

func checkSkippedExit(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	for _, c := range []struct {
		class types.Class
		want  string
	}{{types.ClassTarget, "N-"}, {types.ClassFollowed, "-N"}} {
		if err := staleWord(tr, first, adoptPid, c.class); err != nil {
			return err
		}
		if err := strangerRefused(tr, first, c.want); err != nil {
			return fmt.Errorf("class %d: %w", c.class, err)
		}
	}
	return nil
}

// staleWord leaves pid a word of class whose bound an earlier process of
// pid passed: it is taken while that process lives and written after it
// has exited and been reaped.
func staleWord(tr *ibpf.Tracer, first *classWorker, pid uint32, class types.Class) error {
	if _, err := first.do("hold %d", pid); err != nil {
		return err
	}
	bound, ok, err := tr.TakeBound()
	if err != nil || !ok {
		return fmt.Errorf("take a bound: %v, %w", ok, err)
	}
	if _, err := first.do("kill %d", pid); err != nil {
		return err
	}
	return adoptWith(tr, pid, class, bound)
}

// strangerRefused forks a stranger at adoptPid, and checks that its
// entries are want once the activation pass has refused it, which is
// counted once; then it kills it.
func strangerRefused(tr *ibpf.Tracer, first *classWorker, want string) error {
	before, _, err := tr.Activations()
	if err != nil {
		return err
	}
	if _, err := first.do("hold %d", adoptPid); err != nil {
		return err
	}
	entries, err1 := settled(tr, adoptPid)
	refused, _, err2 := tr.Activations()
	_, err3 := first.do("kill %d", adoptPid)
	if err := errors.Join(err1, err2, err3); err != nil {
		return err
	}
	if entries != want || refused-before != 1 {
		return fmt.Errorf("entries %s, refused %d; want %s and 1", entries, refused-before, want)
	}
	return nil
}

// TestAdoptSharedBound: a stranger has the pid of a target whose word was
// left behind, and is then taken on as a followed peer. Each class has its
// own bound (decision #51): the target word refuses it, and it is traced
// as followed only, with its followed activation record. One bound for
// both would have made it a target (kr4: 200 of 200).
func TestAdoptSharedBound(t *testing.T) { runAdoptCheck(t, "shared-bound") }

func checkSharedBound(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	if err := staleWord(tr, first, adoptPid, types.ClassTarget); err != nil {
		return err
	}
	if _, err := first.do("hold %d", adoptPid); err != nil {
		return err
	}
	_, a, err := tr.TakeOn(adoptPid, types.ClassFollowed, func() bool { return true })
	if err != nil || !a.Taken() {
		return fmt.Errorf("take the stranger on as followed: %d, %w", a, err)
	}
	entries, err := settled(tr, adoptPid)
	if err != nil {
		return err
	}
	var act *types.ActivationEvent
	_, err = recordsUntil(tr, 5*time.Second, func(rec any) bool {
		if r, ok := rec.(*types.ActivationEvent); ok && r.Pid == adoptPid && r.EventType == types.ACTIVATION_EVENT {
			act = r
		}
		return act != nil
	})
	if err != nil || entries != "NF" || types.Class(act.Class) != types.ClassFollowed {
		return fmt.Errorf("entries %s, activation %+v (%v); want NF and a followed activation", entries, act, err)
	}
	_, err = first.do("kill %d", adoptPid)
	return err
}

// TestAdoptRaise: a followed word was left behind at a pid, and a creator
// the kernel knows nothing of, younger than the session, forks a stranger
// there. The fork hook raises the followed word to a target (decision
// #48), with that word's own bound (#51), which the stranger does not pass:
// it is not traced. The raise with the fork's bound traced it (kr4: 200).
func TestAdoptRaise(t *testing.T) { runAdoptCheck(t, "raise") }

func checkRaise(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	if err := staleWord(tr, first, adoptPid, types.ClassFollowed); err != nil {
		return err
	}
	young, err := startClassWorker()
	if err != nil {
		return err
	}
	defer young.stop()
	if _, err := young.do("hold %d", adoptPid); err != nil {
		return err
	}
	entries, err1 := settled(tr, adoptPid)
	refused, _, err2 := tr.Activations()
	_, err3 := young.do("kill %d", adoptPid)
	if err := errors.Join(err1, err2, err3); err != nil {
		return err
	}
	if strings.ContainsAny(entries, "TFU") || refused == 0 {
		return fmt.Errorf("entries %s, refused %d; want none traced or waiting, and a refusal", entries, refused)
	}
	return nil
}

// TestAdoptStartGone: a start target that has exited when the tracer
// loads (a zombie: its pid and identity are still there) is not taken on,
// and leaves no entry, so the process that gets its pid next is not
// traced. A live one is taken on and activated. A bare TRACED word for a
// start target, as before decision #51, stays behind (N-, as the next
// process's fork hook re-arms and refuses it; a skipped fork hook would
// leave it traced).
func TestAdoptStartGone(t *testing.T) { runAdoptCheck(t, "start-gone") }

func checkStartGone(first *classWorker) error {
	if err := zombieAt(first, adoptPid); err != nil {
		return err
	}
	if _, err := first.do("hold %d", adoptOther); err != nil {
		return err
	}
	tr, err := openAdoptTracer(ibpf.Config{Pids: []uint32{adoptPid, adoptOther}})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	if tr.StartTarget(adoptPid) || !tr.StartTarget(adoptOther) {
		return fmt.Errorf("start targets taken on: gone %v, live %v; want false, true",
			tr.StartTarget(adoptPid), tr.StartTarget(adoptOther))
	}
	if _, err := first.do("reap %d", adoptPid); err != nil {
		return err
	}
	if _, err := first.do("hold %d", adoptPid); err != nil {
		return err
	}
	gone, err1 := settled(tr, adoptPid)
	live, err2 := rawEntries(tr, adoptOther)
	_, err3 := first.do("kill %d", adoptPid)
	_, err4 := first.do("kill %d", adoptOther)
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		return err
	}
	if gone != "--" || live != "T-" {
		return fmt.Errorf("entries of the next process %s, of the live target %s; want -- and T-", gone, live)
	}
	return nil
}

// TestAdoptExactVerdict (flaw B of decision #51): P execs at a pid and is
// killed before its verdict; Q gets the pid and execs. The verdict on P's
// exec, a match, finds Q's pending word, which has another time, and
// leaves it alone; Q's own verdict adopts Q, which is then activated. A
// verdict that acted on any pending word would make Q's word UNANN with
// P's exec time, which Q, started after it, fails: Q refused, and its own
// match finds nothing.
func TestAdoptExactVerdict(t *testing.T) { runAdoptCheck(t, "verdict") }

func checkVerdict(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{ExecWatch: true})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	p, err := execAt(tr, first, adoptPid)
	if err != nil {
		return err
	}
	if _, err := first.do("kill %d", adoptPid); err != nil {
		return err
	}
	q, err := execAt(tr, first, adoptPid)
	if err != nil {
		return err
	}
	_, stale, err1 := tr.AdoptExec(adoptPid, p.Time)
	waiting, err2 := rawEntries(tr, adoptPid)
	_, own, err3 := tr.AdoptExec(adoptPid, q.Time)
	traced, err4 := settled(tr, adoptPid)
	_, err5 := first.do("kill %d", adoptPid)
	if err := errors.Join(err1, err2, err3, err4, err5); err != nil {
		return err
	}
	if stale || waiting != "P-" || !own || traced != "T-" {
		return fmt.Errorf("stale verdict adopted %v, then entries %s; own verdict adopted %v, then %s; "+
			"want false, P-, true, T-", stale, waiting, own, traced)
	}
	return nil
}

// TestAdoptStaleExec (task ut4): the word of a process that is gone, with
// no hint bit. An adoption that raced its process's exit hook left that
// (the exit dropped the entries, the adoption, the hint bit still set,
// inserted UNANN(bound), and the exit then cleared the bit) until task qu4,
// whose TestAdoptExitRace races the two; no known order leaves it now, so
// the state is built, and the test keeps the exec watch's guard. A new
// process at the pid that execs, as a pattern session's candidate does,
// must have its exec judged: the watch reports it and its entry is PENDING.
// Before ut4 the word counted as live, so the exec was neither reported nor
// judged. The watch has set the pid's hint bit, so the process's exit
// finds the entry: it removes it and clears the bit (review of ut4).
func TestAdoptStaleExec(t *testing.T) { runAdoptCheck(t, "stale-exec") }

func checkStaleExec(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{ExecWatch: true})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	if err := staleWord(tr, first, adoptPid, types.ClassTarget); err != nil {
		return err
	}
	if err := clearHintBit(tr, adoptPid); err != nil {
		return err
	}
	if _, err := execAt(tr, first, adoptPid); err != nil {
		return fmt.Errorf("the exec of a new process at pid %d, whose entry is an earlier process's "+
			"stale UNANN word, was not reported: %w", adoptPid, err)
	}
	entries, err1 := rawEntries(tr, adoptPid)
	bit, err2 := hintBit(tr, adoptPid)
	_, err3 := first.do("kill %d", adoptPid)
	after, err4 := rawEntries(tr, adoptPid)
	left, err5 := hintBit(tr, adoptPid)
	if err := errors.Join(err1, err2, err3, err4, err5); err != nil {
		return err
	}
	if entries != "P-" || !bit || after != "--" || left {
		return fmt.Errorf("entries %s with the hint bit %v after the exec, %s with %v after the exit; "+
			"want P- with true, -- with false", entries, bit, after, left)
	}
	return nil
}

// TestAdoptDismiss (task wt4): a dismissal makes exactly the dismissed
// exec's PENDING word NONE, in the kernel, in one step. Taking the entry out
// from userspace and putting it back lost the records made meanwhile, and
// its put-back could remove a newcomer's entry. So the dismissed word is
// NONE, not an absent entry; a later exec's pending word and a traced word
// stay as they were.
func TestAdoptDismiss(t *testing.T) { runAdoptCheck(t, "dismiss") }

func checkDismiss(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{ExecWatch: true})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	p, err := execAt(tr, first, adoptPid)
	if err != nil {
		return err
	}
	if _, err := first.do("kill %d", adoptPid); err != nil {
		return err
	}
	q, err := execAt(tr, first, adoptPid)
	if err != nil {
		return err
	}
	err1 := tr.IgnoreExec(adoptPid, p.Time)
	later, err2 := rawEntries(tr, adoptPid)
	err3 := tr.IgnoreExec(adoptPid, q.Time)
	own, err4 := rawEntries(tr, adoptPid)
	_, err5 := first.do("kill %d", adoptPid)
	if err := errors.Join(err1, err2, err3, err4, err5); err != nil {
		return err
	}
	if later != "P-" || own != "N-" {
		return fmt.Errorf("entries %s after a stale dismissal, %s after the exec's own; want P-, N-", later, own)
	}
	return nil
}

// dismissHeldEnv sets how many processes TestDismissedExecsHold starts, in
// place of dismissHeldProcs: more than targetMapEntries for the measurement
// of the full map (task tu4), which is too heavy for the gate.
const dismissHeldEnv = "IORMESH_DISMISS_HELD"

const (
	// dismissHeldProcs is the gate's number of processes.
	dismissHeldProcs = 24
	// dismissHeldBase is the first pid they get.
	dismissHeldBase = 1000
	// targetMapEntries is target_map's max_entries (maps.h).
	targetMapEntries = 16384
)

// TestDismissedExecsHold (task tu4, wt4's review): what a dismissal costs.
// The dismissed exec's word is NONE, and its element stays until the
// process's group-dead exit: only that deletes, as a BPF hash map has no
// compare-and-delete and a delete by key could take a later word (decision
// #51). So a pattern session's target_map holds one element per live
// process that exec'd since it began and was dismissed. N such processes
// hold N elements, all NONE, without a drop, and their exits free them all.
//
// With IORMESH_DISMISS_HELD above target_map's 16384 entries the same check
// measures the full map: every exec past the room is still reported, each
// counts one drop and has no entry, so a verdict cannot adopt it.
func TestDismissedExecsHold(t *testing.T) {
	limit := adoptNSLimit
	if n := dismissHeldCount(); n > dismissHeldProcs {
		limit += time.Duration(n) * 20 * time.Millisecond
	}
	runAdoptCheckFor(t, "dismiss-held", limit)
}

// dismissHeldCount is dismissHeldEnv's number, or dismissHeldProcs.
func dismissHeldCount() int {
	if n, err := strconv.Atoi(os.Getenv(dismissHeldEnv)); err == nil && n > 0 {
		return n
	}
	return dismissHeldProcs
}

func checkDismissHeld(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{ExecWatch: true})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	n := dismissHeldCount()
	held, err := dismissExecs(tr, first, n)
	if err != nil {
		return err
	}
	if n > targetMapEntries {
		// Report only: the measurement's numbers are its result.
		fmt.Printf("measured: %d execs dismissed, %d NONE elements, %d other, %d drops, %d not adopted\n",
			n, held.none, held.other, held.drops, held.lost)
	}
	// The matching exec after them is one more that needs room: with none
	// it is a drop too, and lost.
	want := dismissHeld{none: min(n, targetMapEntries), drops: uint64(max(n+1-targetMapEntries, 0))}
	if n >= targetMapEntries {
		want.lost = 1
	}
	if held != want {
		return fmt.Errorf("%d dismissed execs of live processes: %+v, want %+v", n, held, want)
	}
	for i := range n {
		if _, err := first.do("kill %d", dismissHeldBase+i); err != nil {
			return err
		}
	}
	if left, err := targetWords(tr); err != nil || left != (dismissHeld{}) {
		return fmt.Errorf("after the exits of all %d: %+v (%v), want no element", n, left, err)
	}
	return nil
}

// dismissHeld is what target_map holds: elements with a NONE word and with
// any other, the kernel's drops, and whether one more exec, a matching one,
// was not adopted (0 or 1).
type dismissHeld struct {
	none, other int
	drops       uint64
	lost        int
}

// dismissExecs has n processes exec once each, at dismissHeldBase and up,
// dismisses each exec as a pattern session does one that does not match,
// and leaves them running. Then one more process execs, whose exec matches:
// it is adopted if its pending entry had room. That one is killed again.
func dismissExecs(tr *ibpf.Tracer, first *classWorker, n int) (dismissHeld, error) {
	for i := range n {
		pid := uint32(dismissHeldBase + i)
		ev, err := execAt(tr, first, pid)
		if err != nil {
			return dismissHeld{}, fmt.Errorf("exec %d of %d: %w", i+1, n, err)
		}
		if err := tr.IgnoreExec(pid, ev.Time); err != nil {
			return dismissHeld{}, err
		}
	}
	held, err1 := targetWords(tr)
	match := uint32(dismissHeldBase + n)
	ev, err2 := execAt(tr, first, match)
	if err := errors.Join(err1, err2); err != nil {
		return dismissHeld{}, err
	}
	_, adopted, err3 := tr.AdoptExec(match, ev.Time)
	_, err4 := first.do("kill %d", match)
	losses, err5 := tr.Losses()
	if !adopted {
		held.lost = 1
	}
	held.drops = losses.Kernel
	return held, errors.Join(err3, err4, err5)
}

// targetWords counts target_map's elements: those with a NONE word and the
// others.
func targetWords(tr *ibpf.Tracer) (dismissHeld, error) {
	var held dismissHeld
	m, err := tracerMap(tr, "target_map")
	if err != nil {
		return held, err
	}
	it := m.Iterator()
	for it.Next() {
		pid := *(*uint32)(unsafe.Pointer(&it.Key()[0]))
		v, ok, err := getTarget(tr, pid)
		switch {
		case err != nil:
			return held, err
		case ok && v.Word>>62 == rawNone:
			held.none++
		case ok:
			held.other++
		}
	}
	return held, it.Err()
}

// clearHintBit clears pid's bit of the kernel's hint bitmap, as the exit
// hook does after the adoption that raced it (TestAdoptStaleExec).
func clearHintBit(tr *ibpf.Tracer, pid uint32) error {
	m, err := tracerMap(tr, "target_hint_kern")
	if err != nil {
		return err
	}
	idx := pid >> 6
	v, err := hintWord(tr, "target_hint_kern", idx)
	if err != nil {
		return err
	}
	v &^= 1 << (pid & 63)
	return m.Update(unsafe.Pointer(&idx), unsafe.Pointer(&v))
}

// hintBit says whether pid's bit of the kernel's hint bitmap is set.
func hintBit(tr *ibpf.Tracer, pid uint32) (bool, error) {
	v, err := hintWord(tr, "target_hint_kern", pid>>6)
	return v&(1<<(pid&63)) != 0, err
}

// exitRaceRounds is how many exits TestAdoptExitRace races. Before the fix
// the laptop (7.3) left an element in every one of ten runs, first at
// round 1, 1, 1, 2, 4, 9, 11, 17, 24 and 75: about one round in 15, so 400
// rounds miss a regression about once in 10^12 runs.
const exitRaceRounds = 400

// TestAdoptExitRace (task qu4): an adoption races the exit hook of its
// process, for real. The hook dropped the pid's entries and then cleared
// its hint bit; an adoption between the two found the bit set, inserted
// its word, and the clear then left an element without its bit. No exit
// looks behind a clear bit (iormesh_forget_target), so the sweep made the
// word NONE, and the element stayed out of follow_map's budget until some
// later process of the pid set the bit again, which may never happen. Each
// round a followed process exits while adoptions of its pid run in a loop
// that stops at the first one that inserts (the exit's drop came just
// before it). Then the sweep runs and the pid's next process, which
// nothing takes on, lives and exits: the pid must have no element left.
func TestAdoptExitRace(t *testing.T) { runAdoptCheck(t, "exit-race") }

func checkExitRace(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	for round := 1; round <= exitRaceRounds; round++ {
		if err := exitRaceRound(tr, first); err != nil {
			return fmt.Errorf("round %d of %d: %w", round, exitRaceRounds, err)
		}
	}
	return nil
}

// exitRaceRound is one round of TestAdoptExitRace at adoptPid.
func exitRaceRound(tr *ibpf.Tracer, first *classWorker) error {
	if _, err := first.do("hold %d", adoptPid); err != nil {
		return err
	}
	bound, err := adopt(tr, adoptPid, types.ClassFollowed)
	if err != nil {
		return err
	}
	stop, raced := make(chan struct{}), make(chan error, 1)
	go func() { raced <- adoptUntilInsert(tr, adoptPid, bound, stop) }()
	_, err1 := first.do("kill %d", adoptPid)
	close(stop)
	err2 := <-raced
	left, err3 := rawEntries(tr, adoptPid)
	bit, err4 := hintBit(tr, adoptPid)
	_, err5 := tr.Sweep(0, procStart)
	_, err6 := first.do("hold %d", adoptPid)
	_, err7 := first.do("kill %d", adoptPid)
	entries, err8 := rawEntries(tr, adoptPid)
	if err := errors.Join(err1, err2, err3, err4, err5, err6, err7, err8); err != nil {
		return err
	}
	if entries != "--" {
		return fmt.Errorf("pid %d keeps an element (entries %s) after the sweep and the exit of its next "+
			"process; the raced exit left entries %s with the hint bit %v; want --",
			adoptPid, entries, left, bit)
	}
	return nil
}

// adoptUntilInsert adopts pid as followed with bound again and again, until
// one adoption inserts the word (the exit hook dropped the entry just
// before) or stop is closed. It does not go on after the insert: a later
// adoption would set the hint bit again and hide a bit the exit cleared.
func adoptUntilInsert(tr *ibpf.Tracer, pid uint32, bound uint64, stop <-chan struct{}) error {
	for {
		select {
		case <-stop:
			return nil
		default:
		}
		a, err := tr.Adopt(pid, types.ClassFollowed, bound)
		if err != nil || a == ibpf.AdoptWritten {
			return err
		}
	}
}

// TestAdoptSweep (flaw C of decision #51): three words that never
// activated. One whose pid has no process and one whose pid's process
// started after the bound are withdrawn, by exchange (NONE, not deleted)
// and counted; one whose pid's process started before the bound and makes
// no event is left, and the activation pass then activates it. Words
// younger than the sweep's age are left alone.
func TestAdoptSweep(t *testing.T) { runAdoptCheck(t, "sweep") }

// TestAdoptSweepTimeNS (task xt4): the sweep of TestAdoptSweep in a time
// namespace whose boot clock is an hour ahead of the init namespace's. The
// start times /proc shows and clock_gettime are shifted by that offset, the
// words' bounds the kernel wrote are not; the live process that waits for
// its activation must not look like a stranger and lose its word.
func TestAdoptSweepTimeNS(t *testing.T) {
	if _, err := os.Stat("/proc/self/timens_offsets"); err != nil {
		t.Skip("no time namespaces: ", err)
	}
	runAdoptCheckIn(t, "sweep", []string{"--time", "--boottime=3600"})
}

func checkSweep(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	gone, stranger, waiting := uint32(adoptPid), uint32(adoptOther), uint32(adoptOther+1)
	err = errors.Join(staleWord(tr, first, gone, types.ClassTarget),
		staleWord(tr, first, stranger, types.ClassFollowed), nextTick(tr))
	if err != nil {
		return err
	}
	if _, err := first.do("hold %d", stranger); err != nil {
		return err
	}
	if _, err := first.do("hold %d", waiting); err != nil {
		return err
	}
	if _, _, err := tr.TakeOn(waiting, types.ClassTarget, func() bool { return true }); err != nil {
		return err
	}
	young, err1 := tr.Sweep(time.Hour, procStart)
	swept, err2 := tr.Sweep(0, procStart)
	counted, err3 := tr.Withdrawn()
	entries, err4 := sweptEntries(tr, gone, stranger, waiting)
	_, err5 := first.do("kill %d", stranger)
	_, err6 := first.do("kill %d", waiting)
	if err := errors.Join(err1, err2, err3, err4, err5, err6); err != nil {
		return err
	}
	if young != 0 || swept != 2 || counted != 2 || entries != "N- -N U- T-" {
		return fmt.Errorf("withdrawn %d young, %d old, %d counted; entries %s; want 0, 2, 2, N- -N U- T-",
			young, swept, counted, entries)
	}
	return nil
}

// TestAdoptLink (decision #52): the fork hook of a followed process writes
// its child's follow_map entry with a link, the creator's pid and exact
// start and the bound of the child's word, and the child's activation
// record names that creator, as its fork record does. Once an adoption has
// re-armed the child's word, the link is another word's, and the next
// activation record names no creator. Pid 1 of the namespace, the worker,
// is the followed creator.
func TestAdoptLink(t *testing.T) { runAdoptCheck(t, "link") }

func checkLink(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	if _, a, err := tr.TakeOn(1, types.ClassFollowed, func() bool { return true }); err != nil || !a.Taken() {
		return fmt.Errorf("take pid 1 on as followed: %d, %w", a, err)
	}
	if _, err := first.do("hold %d", adoptPid); err != nil {
		return err
	}
	fork, linked, err := linkRecords(tr, adoptPid, true)
	if err != nil {
		return err
	}
	if _, a, err := tr.TakeOn(adoptPid, types.ClassFollowed, func() bool { return true }); err != nil ||
		a != ibpf.AdoptRearmed {
		return fmt.Errorf("take %d on again: %d, %w; want re-armed", adoptPid, a, err)
	}
	_, rearmed, err1 := linkRecords(tr, adoptPid, false)
	_, err2 := first.do("kill %d", adoptPid)
	if err := errors.Join(err1, err2); err != nil {
		return err
	}
	if fork.CreatorStart == 0 || linked.CreatorPid != 1 || linked.CreatorStart != fork.CreatorStart ||
		rearmed.CreatorPid != 0 || rearmed.CreatorStart != 0 {
		return fmt.Errorf("fork record's creator 1 at %d; activations name %d at %d, then %d at %d; "+
			"want 1 at the fork's start, then none", fork.CreatorStart, linked.CreatorPid, linked.CreatorStart,
			rearmed.CreatorPid, rearmed.CreatorStart)
	}
	return nil
}

// TestAdoptPromote (decision #52): the session moves a followed process to
// the targets with its own identity as the bound, here its fork bound, the
// time of its fork record. p, a followed child of pid 1, exits, and q gets
// its pid, also followed. Promote with p's bound finds q, which passes the
// pidfd check and the identity (same says yes, as for a process within
// one clock tick of p's start), but started after the bound: q refuses the
// word, counted, and stays followed. Promote with q's own fork bound moves
// q: its exit record says target. A new bound, as an adoption takes, would
// have moved q the first time.
func TestAdoptPromote(t *testing.T) { runAdoptCheck(t, "promote") }

func checkPromote(first *classWorker) error {
	tr, err := openAdoptTracer(ibpf.Config{})
	if err != nil {
		return err
	}
	defer func() { _ = tr.Close() }()
	if _, a, err := tr.TakeOn(1, types.ClassFollowed, func() bool { return true }); err != nil || !a.Taken() {
		return fmt.Errorf("take pid 1 on as followed: %d, %w", a, err)
	}
	p, err := heldFork(tr, first, adoptPid)
	if err != nil {
		return err
	}
	if _, err := first.do("kill %d", adoptPid); err != nil {
		return err
	}
	q, err := heldFork(tr, first, adoptPid)
	if err != nil {
		return err
	}
	stale, err1 := tr.Promote(adoptPid, p.Time, func() bool { return true })
	entries, err2 := settled(tr, adoptPid)
	refused, _, err3 := tr.Activations()
	own, err4 := tr.Promote(adoptPid, q.Time, func() bool { return true })
	moved, err5 := exitClass(tr, first, adoptPid)
	if err := errors.Join(err1, err2, err3, err4, err5); err != nil {
		return err
	}
	if !stale.Taken() || entries != "NF" || refused != 1 || !own.Taken() || moved != types.ClassTarget {
		return fmt.Errorf("p's bound: %d, then entries %s, %d refused; q's bound: %d, then q exits as class %d; "+
			"want written, NF, 1, written, a target", stale, entries, refused, own, moved)
	}
	return nil
}

// exitClass has first kill its child pid, whose exit hook activates a word
// written for it (its own event: the activation pass does not look at the
// target word of a process whose followed word is traced), and returns the
// class of its group-dead exit record.
func exitClass(tr *ibpf.Tracer, first *classWorker, pid uint32) (types.Class, error) {
	if _, err := first.do("kill %d", pid); err != nil {
		return types.ClassUnknown, err
	}
	var exit *types.ProcessExitEvent
	_, err := recordsUntil(tr, 5*time.Second, func(rec any) bool {
		if groupExitOf(rec, pid) {
			exit = rec.(*types.ProcessExitEvent)
		}
		return exit != nil
	})
	if err != nil {
		return types.ClassUnknown, err
	}
	return exit.Class(), nil
}

// heldFork has first fork a child at pid that waits, and returns its fork
// record.
func heldFork(tr *ibpf.Tracer, first *classWorker, pid uint32) (*types.TaskNewtaskEvent, error) {
	if _, err := first.do("hold %d", pid); err != nil {
		return nil, err
	}
	var f *types.TaskNewtaskEvent
	_, err := recordsUntil(tr, 5*time.Second, func(rec any) bool {
		if r, ok := rec.(*types.TaskNewtaskEvent); ok && r.Pid == pid && r.Tid == pid {
			f = r
		}
		return f != nil
	})
	if err == nil && f.Class() != types.ClassFollowed {
		err = fmt.Errorf("fork record of %d has class %d, want followed", pid, f.Class())
	}
	return f, err
}

// linkRecords runs the activation pass and returns pid's followed
// activation record, and with fork also its fork record, which comes
// first.
func linkRecords(tr *ibpf.Tracer, pid uint32, fork bool) (*types.TaskNewtaskEvent, *types.ActivationEvent, error) {
	if err := tr.ActivationPass(); err != nil {
		return nil, nil, err
	}
	var f *types.TaskNewtaskEvent
	var act *types.ActivationEvent
	_, err := recordsUntil(tr, 5*time.Second, func(rec any) bool {
		switch r := rec.(type) {
		case *types.TaskNewtaskEvent:
			if r.Pid == pid && f == nil {
				f = r
			}
		case *types.ActivationEvent:
			if r.Pid == pid && r.EventType == types.ACTIVATION_EVENT &&
				types.Class(r.Class) == types.ClassFollowed && act == nil {
				act = r
			}
		}
		return act != nil && (f != nil || !fork)
	})
	if err != nil {
		return nil, nil, fmt.Errorf("records of %d: fork %v, activation %v: %w", pid, f != nil, act != nil, err)
	}
	return f, act, nil
}

// procStart is the sweep's view of a pid in this namespace: /proc's start.
func procStart(pid uint32) (uint64, bool) {
	st, err := tspec.HostProcFS().Stat(pid)
	return st.StartNS, err == nil
}

// nextTick waits until the boot clock has passed the next tick of /proc's
// start times after a bound taken now, so a process forked afterwards has a
// /proc start after that bound. It polls every millisecond for at most a
// second, the condition being the clock itself.
func nextTick(tr *ibpf.Tracer) error {
	bound, ok, err := tr.TakeBound()
	if err != nil || !ok {
		return fmt.Errorf("take a bound: %v, %w", ok, err)
	}
	const tick = uint64(10 * time.Millisecond)
	next := (bound/tick + 1) * tick
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		now, err := boottime.Now() // raw, as the bound is (task xt4)
		if err != nil {
			return err
		}
		if now > next {
			return nil
		}
	}
	return errors.New("the boot clock did not pass the next tick within a second")
}

// sweptEntries are the entries of the sweep's three pids, and the waiting
// one's again after the activation pass.
func sweptEntries(tr *ibpf.Tracer, gone, stranger, waiting uint32) (string, error) {
	var all []string
	for _, pid := range []uint32{gone, stranger, waiting} {
		e, err := rawEntries(tr, pid)
		if err != nil {
			return "", err
		}
		all = append(all, e)
	}
	e, err := settled(tr, waiting)
	return strings.Join(append(all, e), " "), err
}

// execAt has first fork a child at pid that execs, and returns that exec's
// record, which the watch reports.
func execAt(tr *ibpf.Tracer, first *classWorker, pid uint32) (*types.ExecArgvEvent, error) {
	if _, err := first.do("exechold %d", pid); err != nil {
		return nil, err
	}
	var ev *types.ExecArgvEvent
	_, err := recordsUntil(tr, 5*time.Second, func(rec any) bool {
		if e, ok := rec.(*types.ExecArgvEvent); ok && e.Pid == pid && e.EventType == types.EXEC_ARGV_EVENT {
			ev = e
		}
		return ev != nil
	})
	return ev, err
}

// TestWatchKeepsTakenOn (decision #51): a process taken on execs while the
// ring is full, so its activation is lost at the exec, and its word is
// still UNANN when the exec watch runs. The watch leaves it: no pending
// word replaces it, and the process activates once there is room. Before,
// the watch wrote PENDING over it and, as the exec's record had no room
// either, removed the entry: the process taken on was never traced. The
// ring is filled as in TestActivationFullRing; a 56-byte activation record
// does not fit where a close's 32-byte records no longer do.
func TestWatchKeepsTakenOn(t *testing.T) {
	requireRoot(t)
	w := newClassWorker(t)
	tr := openTracerWith(t, ibpf.Config{Buffer: 1, ExecWatch: true})
	flood, stopFlood, err := spinProcess()
	if err != nil {
		t.Fatal(err)
	}
	_, err = adopt(tr, flood, types.ClassTarget)
	if err == nil {
		_, err = kernelDropsReach(tr, 1)
	}
	stopFlood()
	if err != nil {
		t.Fatal(err)
	}
	bound, err := adopt(tr, w.pid, types.ClassTarget)
	if err != nil {
		t.Fatal(err)
	}
	w.must(t, "exec")
	v, ok, err := getTarget(tr, w.pid)
	if err != nil || !ok || v.Word != rawWord(rawUnann, bound) {
		t.Fatalf("pid %d after its exec: word %#x, entry %v (%v); want UNANN(%d)", w.pid, v.Word, ok, err, bound)
	}
}
