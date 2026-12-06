# Java mark tests on el9 (task fu4, 2026-12-06)

Part of [el9 runbook and record layout](../el9.md), in [Testing
strategy](../../testing.md).

The [el9 checks of dq4 to
xt4](../el9.md#el9-checks-of-dq4-ut4-vt4-wt4-xt4-2026-12-06) ran the
whole root BPF list on Rocky 9.9 without a JDK in the guest, so
`TestJavaMarkNamesTheNative` and `TestJavaMarkOnHeldRead` did not run
there, and three tests passed only in a second run from the right
working directory. This run closes both gaps: the five tests in one
run, as root, from `<dir>/internal`, with a JDK in the guest.

**The guest**: one temporary QEMU/KVM guest on the laptop (the owner's
yes of 2026-12-06; no f3, no other VM at the time): 4 CPUs, 6 GiB,
kernel 5.14.0-741.22.1.el9_9.x86_64, SELinux enforcing, user-mode
networking. It booted a copy-on-write overlay of bq4's image,
`Rocky-9-GenericCloud-Base-9.9-20261112.0.x86_64.qcow2`, whose SHA-256
was computed again and is `4f88f420...6d50e`, equal to Rocky's CHECKSUM
file (that file's signature was checked in bq4, not again).

**The JDK**: Rocky 9.9's own `java-25-openjdk-devel-25.0.5.1.2-1.1.el9`
from AppStream, installed with `dnf` (`gpgcheck=1`; the package is
signed by Rocky's key `…350D275D`), the distribution's JDK 25 as on
`iom1`, where the rj4 and 2k4 lists had both tests and passed.
`java -version`, logged as root right before the run, said `openjdk
version "25.0.5.1" 2026-11-17 LTS` (build 25.0.5.1+2-LTS,
`Red_Hat-25.0.5.1.2-1`). `/usr/lib/jvm/java-25-openjdk/bin/java` was
the only `java` executable on the guest's root file system, and root's
`PATH` under sudo's `secure_path` finds it as `/bin/java`, so no `PATH`
was passed. Only that package and its dependencies were installed.

**The binary**: the `./internal` test binary, built statically on the
7.3 laptop with the BPF object embedded (mage's cgo environment plus
`-tags netgo,osusergo -ldflags '-w -extldflags "-static"'`), from
0ff584f's tree; another task's uncommitted edit of
`internal/skipprogram_root_test.go`, a test this run did not select,
was in the checkout. It was staged with `internal/testdata/btf/` under
`/opt/fu4/internal`, and the hashes of the binary and both BTF files
were compared in the guest. It ran with `-test.v -test.count=1
-test.run` naming the five tests, working directory
`/opt/fu4/internal`, exit status 0, nothing skipped:

| Test | el9 5.14 |
|---|---|
| `TestEl9RecordLayout` | pass (1.41 s) |
| `TestStartFallback` (4 subtests) | pass (2.01 s) |
| `TestNetnsFallback` | pass (1.26 s) |
| `TestJavaMarkNamesTheNative` | pass (9.47 s) |
| `TestJavaMarkOnHeldRead` | pass (8.50 s) |

`TestEl9RecordLayout` logged the record loads at 16 (id) and 24
(args/ret) with the trimmed el9 BTF and with the guest's own. A second
run of the two Java mark tests with `-test.count=5` passed 5 of 5
each. `ausearch` found no SELinux denials since boot (it does not show
those that a `dontaudit` rule hides).

The guest was powered off and removed afterwards, with its overlay,
seed, key and staged files; bq4's base image stays.

**Not covered**: Amazon Corretto 21 in this run (both tests are in
the root BPF list since 2026-11-22, and bq4's runs of it on Corretto 21
passed), the rest of the root BPF list with a JDK in one run of this
commit, arm64 and real hardware.
