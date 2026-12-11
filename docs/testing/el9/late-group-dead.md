# `TestForkClassPidNS`: an exit record of class 0 (task uw4, 2026-12-11)

Part of [Testing strategy](../../testing.md).

`TestForkClassPidNS` failed in 2 of 20 whole-binary runs of the
`./internal` root tests on el9
([task wv4](drain-fin-wait2.md#green)): `class 3: the exit record of
38 has class 0`. This is its diagnosis and fix. **The failure did not
come back as it is, in 170 runs of the test on el9. It came back at
once, with the same message, when the race it needs was given more
time; the records then show the cause, which is in what the test
read, not in the tracer: on el9 two threads of a process can both
report it dead, the second of them after the first has removed the
process's entries, and the test took the last record's class where
the first has it. No product code changes.** Task xv4's change
(5310085, in every build here) has no part in it: the exit handler
of `sched_process_exit` is not one of the handlers it changed. Task
wv4's test change has none that was found: see "What is not shown".

The guest and the staging are
[task tw4's](restarted-call.md), whose runs these shared: a
long-running Rocky 9.9 VM (bhyve), kernel
5.14.0-741.29.1.el9_9.x86_64, 4 CPUs, clocksource `hpet`, one run at
a time. The logs are in `spikes/s3/results-tw4/`. Every series
named here ran before the guest's owner restarted it
([Removal](restarted-call.md#removal)).

| Build | Source | SHA-256 |
|---|---|---|
| diag | 5310085 and `diag.patch`: the worker's exit records in the failure message | `f3fba739...14e73` |
| storm | the fix's test changes and `storm-diag.patch`: `TestExitStorm` counts the group-dead records of each process | `af4b74e3...0d507` |
| race | diag, storm's count, and `delay.patch` in the BPF object | `68d78651...b39a` |
| racefix | the fix's test changes, storm's count, and `delay.patch` in the BPF object | `742b77de...f5aee` |
| fix | this task's commit and task tw4's | `890a806b...049e3` |

None of the patches is committed as code.

## The failure, read from the code

The message is `classEvents.kinds`' (`forkkinds_root_test.go`): the
class in the worker's group-dead exit record is 0,
`types.ClassUnknown`, where the worker is a followed process (3).
The worker is a Go program with several threads; it ends when its
stdin closes, with `exit_group`, so all its threads exit at once.

- el9's `sched_process_exit` tracepoint does not say which thread is
  the last, so the handler reads `signal->live` itself
  (`ior_exit_group_dead`, `internal/c/exec.c`). The kernel decrements
  it early in `do_exit` and fires the tracepoint later, so a thread
  that was not the last can read 0 there too: two exit records of
  one process with `group_dead` 1. That is known and written down
  there; the correlator takes the second for what it is (`markDead`
  changes nothing).
- A group-dead exit puts its record into the ring and then removes
  the process's entries (`iormesh_forget_target`). The record's class
  is the entry's, read just before the record
  (`ior_emit_process_exit`), "unknown if another thread already has"
  removed it. So when the second thread passes the handler's scope
  check before the first one's removal and reads the class after it,
  its record has class 0.
- The first group-dead record in the ring always has the process's
  class: its thread read the class before it reserved the record,
  and any removal comes after the remover's own record, which is
  later in the ring.
- The test kept one class for each process and overwrote it with
  every group-dead record it read (`classEvents.add`): the last one
  won.

Nothing else removes a live process's entries in the kernel
(`iormesh_drop_entries` is the only delete by the exiting process's
pid), and the test removes none of the worker's. A lost record
would have been in the message too (`checkForkKinds` reports any
loss), and it is not.

## Red: not as it is

The diag build adds every exit record of the worker to the failure
message.

| Series | Runs of the test | Failed |
|---|---|---|
| el9, alone, `-test.count=100` (`diag-kinds-1.log`) | 100 | 0 |
| el9, after `TestExitStorm`, as in the binary's order, `-test.count=50` (`diag-storm-1.log`) | 50 | 0 |
| el9, the whole binary, 20 runs (`diag-whole-1.log` to `-20.log`) | 20 | 0 |
| 7.3 laptop, alone, `-test.count=100` (`laptop-diag-kinds-1.log`) | 100 | 0 |

Each run checks two workers, a target and a followed one. wv4's 2 of
20 did not repeat in these 170 runs on el9 before the fix; that is
more than chance allows for one rate, and what made the rate higher
in wv4's series was not found.

How often a process has two group-dead records at all, with the
storm build (`TestExitStorm`'s processes, 32 waiting threads and the
Go runtime's each, which exit at once; what the test requires is
unchanged, and it passes):

| Where | Processes | With two such records | A later record of class 0 |
|---|---|---|---|
| el9, 30 runs (`storm-storm-1.log`) | 6,060 | 2 | 0 |
| 7.3 laptop, 20 runs (`laptop-storm-1.log`) | 4,040 | 0 | 0 |

7.3's tracepoint has the `group_dead` field, so no process can have
two there. On el9 two had, both records with the process's class:
the second thread had read it before the first one's removal.

## Red: with the window widened

The race needs two things close together: a thread that reads
`signal->live` after the last thread's decrement, and its class read
after the other's removal. `delay.patch` gives each more time in a
throwaway BPF object: 24 clock reads (4.4 µs each on this guest's
`hpet`, [task qv4](network-only-tracer-cpu.md)) at the start of
the exit handler for a process that may have an entry, and 24 more
between the scope check and the record. Nothing else differs from
the diag build.

`TestForkClassPidNS` alone, 50 times (`race-kinds-1.log`): **8 of 50
failed, each with wv4's message**, five on the target worker (class
2) and three on the followed one, the pids 38 and 39 of wv4's two
runs among them. Each of the eight workers has two group-dead
records, as here:

```
DIAG exit pid=38 tid=52 group_dead=1 class=3 flags=0x300 time=238571845271894
DIAG exit pid=38 tid=38 group_dead=1 class=0 flags=0x0 time=238571845331081
```

The first has the worker's class in all eight, the second, 11 to
77 µs later, class 0 in all eight. `TestExitStorm`'s count with the
same object, 10 runs (`race-storm-1.log`): 2,020 processes, 34 with
more than one group-dead record, 37 later records, 35 of class 0
and 2 of the process's; **the first record of no process had class
0**, and no record was lost.

The delay makes the race common, it does not make it: without it
the same two records are there on el9 (2 of 6,060 processes above),
and the first thread's removal already comes a clock read after its
class read (the record's timestamp is taken in between), which is
the time the second thread has for its scope check.

## Fix

`classEvents.add` keeps the class of a process's first group-dead
exit record and counts the later ones; `checkKindsOf` prints that
count when it is not 0, so a series shows how often it happened.
`TestClassEventsFirstGroupDead` pins the reading without root. The
tracer is unchanged: a second group-dead record of class unknown is
what `types.ClassUnknown` says an exit record has "if the process
has no entry by then", and nothing in the product reads an exit
record's class (the fork and activation records' classes are what
the session uses).

`classRecords` (`forkclass_root_test.go`) overwrites in the same
way and is left as it is: its processes are bash children with one
thread, which cannot report twice.

## Green

With the window widened, the same object and the fixed test
(racefix), as in the red series:

| Series | Before (race) | After (racefix) |
|---|---|---|
| `TestForkClassPidNS` alone, 50 runs | 8 failed (`race-kinds-1.log`) | 50 of 50; later group-dead records printed in 5 runs (`racefix-kinds-1.log`) |
| `TestExitStorm`'s count, 10 runs, 2,020 processes | 34 with more than one such record, 35 later ones of class 0, no first one | 36, 35, none (`racefix-storm-1.log`) |

Without the delay, the fix build:

| Series | Result |
|---|---|
| el9, alone, `-test.count=100` (`fix-kinds-1.log`) | 100 of 100; a later group-dead record printed in 3 runs |
| 7.3 laptop, alone, `-test.count=100` (`laptop-fix-kinds-1.log`) | 100 of 100; none printed |
| el9, the whole binary, 20 runs (`fix-whole-1.log` to `-20.log`) | `TestForkClassPidNS` passed in 20 of 20, as did every other test; a later group-dead record printed in run 18 |

Those 3 runs in 100, and run 18, are the race's first half on the
plain object: a second group-dead record of a worker or of one of
its children, read before the worker's own. Its class is not
printed; the diag build's 100 runs, which would have failed on a
class 0 of the worker's, did not.

## What is not shown

- The failure itself without the delay: 0 of 170 runs on el9
  before the fix, against wv4's 2 of 20. The cause is shown by the
  widened runs and by the code; why wv4's series met it twice was
  not found. Its test change runs earlier in the binary; a reading
  of its code found no process, thread affinity or loopback setting
  that it leaves behind, and the 20 whole-binary runs of the diag
  build here, with that change in, did not fail.
- A later group-dead record of class 0 on the plain object, raw:
  the widened runs have 8 and 35, the plain ones show only that
  later records come (2 of 6,060 storm processes with the process's
  class, 3 of 100 runs with the class not printed).
- Whether a consumer outside this repository reads the exit
  record's class. In the tracer nothing does. A product change that
  gave every group-dead record its process's class (the class read
  once, at the scope check) would be a decision of its own and is
  not made here.
- 7.3 cannot show the race: its tracepoint says which thread is
  last.
- aarch64.

## Removal

See [task tw4's record](restarted-call.md#removal): one directory,
removed with the last run.
