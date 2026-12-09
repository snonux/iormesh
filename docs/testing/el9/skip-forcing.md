# `TestSkippedProgramNamed`'s forcing on el9 (task 5v4, 2026-12-08)

Part of [el9 runbook and record layout](../el9.md), in [Testing
strategy](../../testing.md).

**Since decision #71 (task nu4)** the program this run skipped,
`handle_inet_sock_set_state`, is a raw tracepoint program, which a
guard holder no longer stops: the forcing recorded here is now
`TestSockStateKeptBesideGuardHolder`'s, which wants every record kept
beside the holder, and `TestSkippedProgramNamed` forces the program's
own guard instead
([focused-checks.md](../focused-checks.md#skipped-programs-task-hs4)).
Both ran on el9 in task nu4
([raw-tcp-state.md](raw-tcp-state.md)). What follows is the record of
the run as it was.

`TestSkippedProgramNamed` failed about one run in three on el9
([review-fixes.md](review-fixes.md#repeats), task 4v4): it waited for
the kernel to preempt a thread inside a map call, which voluntary
preemption rarely does. Task 5v4 changed how the skip is forced
([focused-checks.md](../focused-checks.md#skipped-programs-task-hs4)
has the how and why). This run has the old form as a control and the
new one in one guest session: **the new form saw its skip in 30 of 30
runs, on the first connection, within 24 ms.**

**The guest**: as in task 4v4, one temporary QEMU/KVM guest on the
laptop (the owner's yes for this task; no f3, no other process named
`qemu*` at the time): 4 CPUs, 6 GiB, kernel
5.14.0-741.22.1.el9_9.x86_64, preemption mode `voluntary`, SELinux
enforcing, user-mode networking. It booted a copy-on-write overlay of
bq4's image, `Rocky-9-GenericCloud-Base-9.9-20261112.0.x86_64.qcow2`,
whose SHA-256 was computed again before and after and is
`4f88f420...6d50e`. Nothing was installed. `ausearch -m avc -ts boot`
found no denials after the first build's runs below (the test mounts
a sysfs in a mount namespace of its own); it was not asked again
after the last series.

**The binaries**: the `./internal` test binary, built statically on
the 7.3 laptop as in task 4v4, in a clean detached worktree at
b00fb98: once unchanged (the control, SHA-256 `52c3c2de...60b51`) and
once with the working tree's diff of the test file applied
(`761b4a4a...77599`); the commit differs from that diff in comments
and in the test function's checks being moved into `checkSkipNamed`.
The checksums and those of both BTF files were compared in the
guest. They ran as root from `/opt/5v4/internal`, each run a process
of its own, `-test.v -test.count=1 -test.run
'^TestSkippedProgramNamed$'`.

## Control and new form

| Form | Runs | With a skip | First skip, min | median | max | Connections |
|---|---|---|---|---|---|---|
| Old (b00fb98) | 10 | 2 | 0.63 s | | 7.5 s | 59 and 1032 |
| New | 30 | 30 | 2.7 ms | 20 ms | 24 ms | 1 in every run |
| New, `taskset -c 0,1` | 5 | 5 | 3.4 ms | 6.1 ms | 18 ms | 1 |
| New, `taskset -c 2,3` | 5 | 5 | 4.8 ms | 6.6 ms | 19 ms | 1 to 6 |
| New, `taskset -c 1` | 5 | skipped | | | | |

The control's eight failures each said `INCONCLUSIVE: the kernel
skipped no run of handle_inet_sock_set_state in 30.0NNs over N
connections beside the guard holder, so nothing was checked; skips
seen: []`, over 2694 to 3423 connections. So the problem reproduced,
more often than in task 4v4's boot (3 of 10).

The new form's time runs from before its namespace is made, so it
includes that and the `ip` call. Its runs ended with 7 skips of the
program in 26 of the 30, 4 in three and 3 in one, took 1.8 to 2.8 s in
all, and logged 0.28 to 0.87 ms for one batch call of the guard
holder (median 0.44 ms) and 6 to 13 µs for a loss poll. With two CPUs
the holder has the higher and the connecting thread the other; with
one the test skips ("needs two CPUs: …"), which the root gate counts
as a failure.

A first build of the new form, which did not yet keep its threads off
the main thread (below), had the same figures: 30 of 30, 2.4 to 22 ms
(median 19 ms), the first connection in 29 runs and the second in one
(SHA-256 `9961d9e8...7633c`).

## Which part does the work

A third binary (`caabe2b0...b8d69`) read an environment variable that
switched one part off; that code is not in the repository. 10 runs
each:

| Variant | With a skip | First skip, min | median | max | Connections |
|---|---|---|---|---|---|
| Steering, single-element updates | 10 | 2.7 ms | 15 ms | 46 ms | 1 to 4 |
| Batch walk, no steering | 8 | 0.34 s | 6.7 s | 24 s | 178 to 11566 |
| Both (the new form, this binary) | 5 of 5 | 5.2 ms | 20 ms | 21 ms | 1 |

The two runs without steering that saw no skip made 14909 and 17114
connections beside 64538 and 96663 batch calls in 30 s. So with the
connecting thread's segments processed on its own CPUs, a holder that
has the guard raised nearly all the time is not enough; steered to the
holder's CPU, even the short guard of an element update is.

## Neighbours in one process

`-test.count=N -test.run
'^(TestSockLoopback|TestSeedPreopened|TestSkippedProgramNamed)'`, so
that the loopback tests of a later round run after the skip test:

| Binary | Rounds | Result |
|---|---|---|
| Old | 2 | round 2: `TestSockLoopbackConnectTuple` fails |
| New, first build | 2 | the same failure in one of two runs |
| New | 3 | all pass, exit status 0 |

The failure: `client: network namespace 4026531840, want 4026532347`
(and the same for the server). The test compares a record's namespace
with `/proc/self/ns/net`, which is the main thread's; the old form's
connecting goroutine could be given the main thread, moved it into
its private namespace and left it there, since the Go runtime cannot
end that thread. The record was right and the test's own reading
wrong. With each test run once the loopback test comes before this
one, so one round does not show it. The new form keeps both of its
threads off the main thread (`onThrowawayThread`).

After all runs the guest's own `/sys/class/net/lo/queues/rx-0/rps_cpus`
read `0` and `findmnt -t sysfs` showed the one mount on `/sys`.

## Removal, and what did not run

The guest was powered off (`reboot: Power down` in its serial log), no
process named `qemu*` was left, the forwarded port was closed, and the
overlay, the cloud-init seed, the key and the staged binaries were
deleted; bq4's base image stays, read-only, its checksum unchanged.

**Not run**: the root BPF list and the integration gate as a whole on
el9 at this commit, the test under load on el9, a kernel with
`preempt=none`, a host with isolated CPUs (the kernel drops those from
a steering mask; the test then fails with what the file reads), arm64
and real hardware. Not read: in which context a skipped run was
skipped.
