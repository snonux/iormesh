# `TestSockSeqStress` on el9, with a control (task pv4, 2026-12-10)

Part of [el9 runbook and record layout](../el9.md), in [Testing
strategy](../../testing.md).

`TestSockSeqStress` failed once on el9, in the whole-binary run of
[task gv4](network-only.md): in round 78 of 300 the accept snapshot
was taken after the client's 5 bytes had arrived and was not marked
torn. No build without gv4's change ran in that guest. This is the
control: **the failure did not come back, in 246 runs of the test
(73,800 rounds), 123 with the build before gv4 and 123 with 1ddbed0.
Whether the race is older than gv4 is therefore not shown by a run,
and its cause stays unknown. Nothing was fixed.**

**The guest**: a long-running Rocky 9.9 VM (bhyve) the owner named
for this task (not a guest of this task's: nothing installed, started
or reconfigured in it): 4 vCPUs (Intel N100), 11 GiB by `free -g`,
kernel 5.14.0-741.29.1.el9_9.x86_64, preemption mode `voluntary`,
SELinux enforcing, OpenJDK 27.0.1 on the PATH. Those facts were taken
again after the runs, the guest not rebooted in between, and are kept
in `spikes/s3/results-qv4/guest-facts.txt`. The guest was idle before
the first run by a look at its load average, which was not logged;
the logged ones are in `pv4-log.txt` beside that file, from the group
series on. gv4's guest was a 4-CPU QEMU guest on a laptop at load 7
to 8, kernel 741.22.1: a busy hypervisor is the one condition of the
failing run that was not reproduced.

**The binaries**: the `./internal` test binary, built statically on
the 7.3 laptop as in [review-fixes.md](review-fixes.md) (`mage
bpfBuild`, then mage's cgo environment plus `-tags netgo,osusergo
-ldflags '-w -extldflags "-static"'`), in two clean detached
worktrees:

| Build | Commit | SHA-256, as the build printed it | Tests in the binary |
|---|---|---|---|
| head | 1ddbed0 (gv4 and its review are e06c974 and aa6c08f) | `1e41ff80...5ff28` | 116 |
| control | b168dc9, the commit before gv4 | `a394788b...5964f` | 112 |

The checksums are the laptop's `sha256sum` at the end of each build
(the lines are in `guest-facts.txt`); the binaries are gone, and the
comparison in the guest was read off the terminal and not kept. Each
binary was staged with its `internal/testdata/btf/` under
`/opt/iormesh-pq4/<build>/internal` and ran as root from there, every
run a process of its own, one at a time.

## The runs

| Series | Command line | head | control |
|---|---|---|---|
| Alone | `-test.v -test.count=50 -test.run '^TestSockSeqStress$'` | 50 of 50 | 50 of 50 |
| With the tests before it | `-test.v -test.count=20 -test.run '^TestSock'` | 20 of 20 (280 of 280 tests) | 20 of 20 (280 of 280) |
| The whole binary, three runs | `-test.v -test.count=1` | 3 of 3 | 3 of 3 |
| Alone, eight busy loops beside it | as the first | 50 of 50 | 50 of 50 |
| Sum | | 123 runs, 36,900 rounds | 123 runs, 36,900 rounds |

- **Alone**: the 50 passes' own times sum to 114 s per build (2.3 s
  a pass). The load averages before these two runs were not logged.
- **With the tests before it**: in the whole binary
  `TestSockSeqStress` is the twelfth test, after eleven other
  `TestSock` tests, each of which loads and closes a tracer in the
  same process. The pattern runs those eleven, the stress test and
  the two `TestSock` tests after it, 20 times over in one process.
- **The whole binary**, the builds in turn (head, then control and
  head twice, then control): the run gv4's failure came from. The
  stress test passed in all six. The runs themselves were not all
  clean: see below.
- **Busy loops**: eight `bash -c 'while :; do :; done'` on the four
  CPUs for both runs (load average 1.67 rising to 8.91 during head's,
  8.91 to 9.06 during the control's). By reasoning, not by a
  measurement: processes in the guest cannot hold up a softirq the
  way a hypervisor that takes a vCPU away can, so this is not gv4's
  condition either.

The test logs how many snapshots it found marked torn, the visible
part of the race it is about. In 246 runs that was 2 of 73,800, both
with the control (one alone, one in a whole-binary run) and both
handled as the test expects; head had none. On this guest the
client's first segment hardly ever meets the snapshot's reads.

## What is and is not known

- By the source, gv4 did not touch the path: `git diff b168dc9
  1ddbed0` is empty for `internal/c/sock.c`, which holds the accept
  snapshot and its re-read, and for `internal/sockseq_root_test.go`
  and `internal/sock_root_test.go`; the test runs the default
  families, with gv4's descriptor filter off. That is a reading, not
  a run that failed without the change.
- A snapshot that is wrong and not marked torn is a case the code
  names: two reads that agree can both fall inside one update of a
  slow writer (`iormesh_read_tcp_seq_stable` in `sock.c`; the merge
  prefers the locked state-change records for that reason,
  `internal/federate/half.go`). The test's "never a wrong key" is
  stricter than that. Whether gv4's failure was this case was not
  shown: the failing run's values were not kept, and nothing here
  reproduced it.
- Not run: a guest on a busy hypervisor, kernel 741.22.1 (gv4's),
  aarch64.

## Another test failed: `TestDrainMarkAfterEnd` (task wv4)

Three of the six whole-binary runs failed, each on
`TestDrainMarkAfterEnd` alone, with both builds (head's second and
third run, the control's third); the other three runs passed every
test (116 and 112):

- head 3 and control 3, attempt 1: `98 of 99 closes seen, and the
  kernel counted no skipped run of handle_inet_sock_set_state`, two
  sockets left in FIN_WAIT2 where the test wants the one that
  lingers, and all losses zero;
- head 2: attempt 1 inconclusive (91 of 99 closes, 16 skipped runs);
  attempt 2 saw 69 of 99 with 58 skipped runs and also logged two
  sockets left in FIN_WAIT2, and the test stopped there as failed, at
  attempt 2 of 3.

It passed in the other three runs, twice at its first attempt and
once at its second (85 of 99 closes and 28 skipped runs in the
first). It is older than gv4 (the control has it) and is not this
task's: filed as task wv4, not diagnosed here. Task wv4's diagnosis
and fix are in [drain-fin-wait2.md](drain-fin-wait2.md).

## Removal

The staging directory `/opt/iormesh-pq4` also served task qv4's
measurement, which followed in the same guest, and was removed after
it; [that task's record](network-only-tracer-cpu.md#removal) has the
checks of what was left behind.
