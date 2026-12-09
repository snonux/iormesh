# The raw TCP state program on el9 (task nu4, decision #71)

Part of [el9 runbook and record layout](../el9.md), in [Testing
strategy](../../testing.md).

Decision [#71](../../decisions/decided/tcp-state-raw.md) made
`handle_inet_sock_set_state` a raw tracepoint program. This is its
run on el9, 2026-12-09, before the change was pushed: **the 5.14
verifier accepts the object, no `CLOSE` record is lost beside a guard
holder, Rocky's kernel has the per-program guard and the test forces
it in every run, and under plain loads the raw program lost 22
records where the classic one lost 1,535.**

**The guest**: one temporary QEMU/KVM guest on the laptop (the owner's
yes for this task; no f3, no other process named `qemu*` at the time):
4 CPUs, 6 GiB, kernel 5.14.0-741.22.1.el9_9.x86_64, preemption mode
`voluntary`, SELinux enforcing, user-mode networking. It booted a
copy-on-write overlay of bq4's image,
`Rocky-9-GenericCloud-Base-9.9-20261112.0.x86_64.qcow2`, whose SHA-256
was computed again before and after and is `4f88f420...6d50e`. Nothing
was installed, so the guest has no JDK. `ausearch -m avc -ts boot`
found no denials after the last run.

**The binaries**: the `./internal` test binary, built statically on the
7.3 laptop as in [skip-forcing.md](skip-forcing.md), in a detached
worktree at d5852d1 with this change applied. Two builds ran:

- the first (SHA-256 `3715b715...e4bb6`, its embedded object
  `4362a39b...6417d`), before the `CLOSE` ports were checked;
- the final one (`e44d3872...29e0e`, its embedded object
  `2a3e8df4...60134`), which is what the commit's tree builds in that
  worktree: a rebuild after the last comment edits gave the same
  bytes.

Each was staged with `internal/testdata/btf/` under `/opt/nu4`, its
checksum compared in the guest, and ran as root. The laptop ran its
own gates during the first build's steps 2 to 5, so those times are
not an idle host's.

## The steps

| Step | First build | Final build |
|---|---|---|
| 1. The five tests, one run | pass | pass |
| 2. `TestSockStateKeptBesideGuardHolder`, `-test.count=10` | 10 of 10 | 10 of 10 |
| 3. `TestSkippedProgramNamed`, each run a process | 30 of 30 | 10 of 10 |
| 4. The neighbours, `-test.count=3` | all pass | all pass |
| 5. The whole binary, one run | 110 of 112 | 110 of 112 |

1. **First load.** `-test.v -test.count=1 -test.run
   '^(TestSockLoopbackConnectTuple|TestSockStateKeptBesideGuardHolder|TestSkippedProgramNamed|TestNetnsFallback|TestEl9RecordLayout)$'`:
   all five pass, nothing skipped. The verifier takes the raw program
   with its plain loads of the arguments and the atomic add of the
   drop counter. `TestEl9RecordLayout` logged the record loads at 16
   and 24 with the trimmed BTF and with the guest's own.
2. **Beside the guard holder.** Every run: 200 `CLOSE` records of 100
   connections, no skipped run of the program, beside 14 to 28 batch
   calls of the holder in the first ten. With the other steps' runs
   that is 30 runs without a lost record. The classic program was
   not run against this test on el9; on the laptop it lost 178 to 194
   of the 200.
3. **The program's own guard.** 40 runs, 40 with a skip, none
   inconclusive. The first skip came after 6.4 to 519 ms (median
   58 ms; first build 6.4 to 427 ms, final 40 to 519 ms) and 1 to 58
   connections; a run ended with 3 skips in 29 runs, 1 in ten and 4
   in one, and took 1.7 to 5.3 s, once 13.8 s while the laptop ran its
   own gates. A round of the state spinner took 1.0 to 9.0 µs (median
   1.7 µs), a loss poll 6 to 27 µs. So the forcing built on the laptop
   works under voluntary preemption, where a run is not preempted:
   the skip is a run in softirq on top of the spinner's run, counted
   in the raw program's `recursion_misses`. That count is the proof
   that Rocky's kernel has the per-program guard for raw tracepoints;
   its source was not read.
4. **Neighbours in one process.** `-test.count=3 -test.run
   '^(TestSockLoopback|TestSeedPreopened|TestSkippedProgramNamed|TestSockStateKept|TestNetnsFallback|TestEl9RecordLayout)'`:
   21 passes, exit status 0, with both builds.
5. **The whole binary**, `-test.v -test.count=1`, no `-test.run`: 112
   tests, 110 pass, none skipped, 7.3 minutes. The two failures are
   `TestJavaMarkNamesTheNative` and `TestJavaMarkOnHeldRead`, each
   with `no java on PATH`: they need a JDK
   ([java-marks.md](java-marks.md) has their el9 run). Of the 108
   tests of `gatecmd.RootBPFTests`, 105 are in this binary and 103
   pass; the other three are `internal/cli`'s, whose binary was not
   staged.

After the last run the guest's `lo/queues/rx-0/rps_cpus` read `0` and
`findmnt -t sysfs` showed the one mount on `/sys`.

## The record is the classic one's

`TestSockLoopbackConnectTuple` checks the addresses and both ports of
the state records, since this task also those of each end's `CLOSE`
record. Three binaries ran it three times each on el9, and twice on
the laptop:

| Program | el9 | Laptop (7.3) |
|---|---|---|
| Classic (d5852d1, reads the tracepoint's record) | pass | pass |
| Raw (this change, reads `inet_sport`) | pass | pass |
| Raw, local port from `skc_num` (not in the repository) | fails | fails |

The third names port 0 in the `CLOSE` record of both ends, the
accepted socket's too: the kernel has cleared `skc_num` when it
reports `TCP_CLOSE`. That is true on el9 as on 7.3, and it is why the
handler reads `inet_sport`.

## Lost `CLOSE` records under plain loads

A scratch test (`TestNu4Measure`, not in the repository), built once
into d5852d1 (classic) and once into this change (raw): one traced
process, loopback connections opened and closed in a loop per worker
for 8 s, no forcing; lost = `CLOSE` records missing of two per
connection; skipped = the program's `recursion_misses`. Four runs
each, the two programs in turn:

| Load | Classic: lost of due | skipped | Raw: lost of due | skipped |
|---|---|---|---|---|
| 4 workers | 206, 195, 252, 193 of 314k–782k | 386–504 | 0, 0, 0, 0 of 361k–778k | 0 |
| 1 worker and 1 untraced, CPU 3 | 30, 28, 26, 30 of 67k–98k | 70–84 | 0, 0, 0, 0 of 91k–145k | 0 |
| 2 and 2 untraced and a busy loop, CPU 3 | 37, 30, 33, 28 of 61k–71k | 84–86 | 0, 1, 1, 0 of 68k–111k | 0, 6, 6, 10 |
| 16 and 16 untraced, 4 CPUs | 121, 102, 124, 100 of 179k–215k | 284–320 | 1, 5, 7, 7 of 331k–347k | 12–28 |

No run lost a record in the kernel's ring buffer. Decision #71 reads
the figures.

## The object's checksum follows where it was built

The earlier build of this task had two checksums for the object of
one source, `71dc99f7...` and `e45255ab...`. Both were reproduced: the
build is deterministic (the same command twice gives the same bytes,
for x86 and for arm64), and the two differ in the `-I` path alone,
`$LIBBPFGO/output` through a symlink beside the worktree in one build
and the `libbpfgo/output` beside the main checkout in the other. `mage bpfBuild`
compiles with `-g`, and the DWARF holds the compile directory, the
include paths as written and an MD5 of every source file, so a comment
edit changes the checksum as well; the source path as written is in
the BTF's strings. With the debug sections stripped
(`llvm-objcopy --strip-debug`) the two objects are the same bytes
(`f206a0bf...`), and the disassembly is the same. So an object's
checksum identifies a build in one directory, not a source state.

## The trimmed BTF files, regenerated (2026-12-09)

The program now reads `inet_sock.inet_sport` and `inet_saddr`, which
the trimmed el9 BTF files lacked: `TestNetnsFallback` failed with
poison in that program against the el9 BTF. Both files were
regenerated as [el9.md](../el9.md#el9-record-layout-task-of4)
describes, from the kernel-core RPMs and without a guest:

- **x86_64**: the trim of the vmlinux in the RPM named there (sha256
  `8a339817…`; the vmlinux at byte 21185 of `vmlinuz`, sha256
  `cb0666d0…`): 10,623 bytes, sha256 `debe7f67…`.
- **aarch64**: the trim, for the object `IORMESH_TARGET_ARCH=arm64 mage
  bpfBuild` builds (clang 22), of the BTF at byte 23,494,588 of the
  inflated `vmlinuz` of the aarch64 RPM (sha256 `387b7871…`, from
  `dl.rockylinux.org/pub/rocky/9.9/`): 5,416,316 bytes, sha256
  `1167cf6c…`, as task ks4 recorded the guest's BTF. The trim has
  10,670 bytes, sha256 `9f49ca8a…`.

As a control, the same trims of the objects before the change gave the
committed files byte for byte (`abfbda72…` and `a1420863…`). Both new
files have `struct inet_sock` with the two fields, so el9's kernel has
them. On the laptop `TestNetnsFallback` and `TestEl9RecordLayout` pass
with the x86_64 file. The arm64 test binary was not run against its
file.

That shows the object relocates against el9's types; that el9's
verifier accepts the raw program and that it reads its arguments
right there is what the run above shows.

## Removal, and what did not run

The guest was powered off (`reboot: Power down` in its serial log), no
process named `qemu*` was left, the forwarded port was closed, and the
overlay, the cloud-init seed, the key and the staged binaries were
deleted; bq4's base image stays, read-only, its checksum unchanged.

**Not run**: arm64 (the arm64 test binary was not run against its
trimmed BTF either), real hardware, the integration gate and
`internal/cli`'s three root tests on el9 at this commit, the two Java
mark tests (no JDK), a kernel with `preempt=none`, the classic program
against `TestSockStateKeptBesideGuardHolder` on el9, and more than
four runs of a load. Not read: Rocky's kernel source, and in which
context a skipped run was skipped.
