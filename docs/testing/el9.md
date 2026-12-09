# el9 runbook and record layout

Part of [Testing strategy](../testing.md).

## el9 runbook and runs

Rocky 9.9 is the main target, and some evidence exists only as
far as the 7.2 laptop and the trimmed el9 BTF can give it. To
run the root suites on el9, build `mage bpfRootTest`'s test
binary (and the integration binary) statically on the laptop,
stage it on `iom1` and run it serially as root, then remove it
— the procedure of "Root suites on Rocky 9.9 (task nf4)" above.
The VMs are started by the owner only.

Stage `internal/testdata/btf/` next to the binary too
(`<dir>/internal/testdata/btf/`): `TestEl9RecordLayout` reads
the trimmed el9 BTF from there and fails without it.

**Root BPF gate on el9 (task rj4, 2026-11-23): 41 of 41
pass.** On `iom1` (5.14.0-741.22.1.el9_9), the static
`./internal` test binary built on the 7.2 laptop (as in nf4,
with the BPF object embedded) ran every test of
`gatecmd.RootBPFTests` as root, staged under `/root/rj4` and
removed afterwards; iom1 was started for the run and stopped
again. It covers oh4's mmsg loop, which until then was only
relocated against the el9 BTF:

- `TestMsgCallsTCP` and `TestMsgCallsUDP` pass: sendmsg,
  recvmsg, sendmmsg and recvmmsg move the expected bytes on el9.
- `TestMmsgVerifierHeadroom` passes: el9 reports
  `verified_insns` (backported; upstream has it from 5.16), and
  its 5.14 verifier processes 1,002 instructions for each mmsg
  enter handler and 42,078 for the sendmmsg exit, against the
  1M limit — the same as 7.2.
- `TestEl9RecordLayout` passes against the host's own BTF as
  well as the trimmed one (both give the same record offsets).

Nothing was pending on el9 for the root BPF gate until task cq4.

**On el9 since task vq4 (task cq4): the TCP records' network
namespace.** The state-change handler and the accept exit now
read `skc_net.net` and `ns.inum` (decision #45). Until task vq4 no
el9 kernel had loaded them; there both root gates and the
integration gate pass
([Following on el9](#following-on-el9-task-vq4-2026-12-04)).
Since task kq4 the trimmed x86_64 el9 BTF has the fields (below),
as el9's full BTF does, so the reads relocate against el9's types
without poison. What a kernel without them gets,
`TestNetnsFallback` tests with the host's BTF with `skc_net`
renamed: libbpf poisons the reads, and the compiled
programs cannot reach them, so the verifier prunes them and the
records carry namespace 0 (unknown). Its check follows the
relocated instructions and takes a branch as decided only if the
register is known to hold a constant; it is not the verifier.
`ns.inum` is not renamed: `pidns.c` reads it unchecked. The
seeding iterators do not read the fields.

**On el9 since task vq4 (task jq4): classes and the followed
processes' budget.** Decision #48's root tests (`TestForkClass*`,
`TestFollowBudget*`) pass on el9 in task vq4; its reasoning about
the map's room is still from upstream's v5.14 source, not el9's.

**On el9 since task vq4 (task iq4): the exact process starts.** The
exec, exit, fork, connect and accept programs and the seeding read
`group_leader` and `start_boottime` (decision #47), the seeding
`sighand` too; since decision #51 every syscall handler reads the
first two on its activation path (`filter.c`, task kq4). Task vq4
loaded and ran them on el9 (the stamp tests pass there). Until task
kq4 the trimmed x86_64 el9
BTF lacked `group_leader` and `sighand`, so it tested only what a
kernel without them gets: start 0. Its regeneration (below) has all
three, so the reads now relocate against el9's own offsets without
poison. That is relocation against el9's types only; that el9 runs
the code is task vq4's run. What vq4 tried there, and what arm64
still has to show, is listed under
[the activation's costs](sockets/activation.md#taking-a-running-process-on-task-kq4-step-6).

`TestStartFallback` therefore changes one field name at a time in a
copy of the host's BTF. The programs must then have libbpf's poison
and must not be able to reach it, and the host's verifier must load
them; `handle_sys_enter_close` stands for the syscall handlers. With
the handlers' read made unchecked, it fails for each of them.
`TestEl9RecordLayout` allows poison in `iormesh_seed_sock`, but only
at those reads and only out of reach. Those are the places that have
poison against the host's BTF without the three fields, but not
against the whole one. Any other missing type or field still fails
it. A guarded read of a field that no kernel has failed it, and passed
before the places the whole BTF has were left out.

**Both root gates on el9 (task 2k4, 2026-11-26): 43 of 43 and
54 of 54 pass.** On `iom1` (5.14.0-741.22.1.el9_9.x86_64), at
6597008, with no test or subtest skipped. The first integration
run on el9 since nf4 (2026-11-21); it adds
`TestListenPortFollowsRestart`, `TestJavaLateAttach`, the Java
attach tests after 7l4/9l4, and every correlator, agent and BPF
fix since. The binaries were built on the 7.2 laptop as in nf4
(the static tracer, `internal.test` and `integrationtests.test`
with the cgo env plus `-tags netgo,osusergo -ldflags '-w
-extldflags "-static"'`; `iormeshctl`, `edgepeer`, `echopeer`
and the four jars from `mage build agentBuild workloadBuild
workloadOtelBuild workloadLibsBuild`), staged under `/opt/2k4`
with `bin/`, `workload/{scenarios,src,libs,otel}`,
`eval/questions` and `internal/testdata/btf` (iom1 has no `tar`;
`rsync -aR` copies the tree), run serially as root with
`IORMESH_IT_KEEP` set, removed afterwards; iom1 was started for
the run and stopped again.

| Gate | Result | Wall time |
|---|---|---|
| Root BPF (`gatecmd.RootBPFTests`) | 43 of 43 pass | 81 s |
| Integration (`gatecmd.IntegrationTests`, serial) | 54 of 54 pass | 218 s |

The integration binary ran with `gatecmd.IntegrationTestArgs(0)`
minus `-test.failfast`, so a failure would not have hidden the
tests after it. Newly covered on el9: `TestMsgCallsPeers` (hl4)
and `TestPeekCountedOnce` (ok4) pass. `TestMmsgVerifierHeadroom`
reports 993 and 992 instructions for the sendmmsg and recvmmsg
enter handlers and 42,659 and 42,684 for their exits (rj4:
1,002 and 42,078), still far below the 1M limit.

## Corretto 21 on el9 (task bq4, 2026-11-30)

This is the first run, at 1c57dd3. The next section has the run of
2026-12-01, after ir4's rig fix: the whole integration list passed,
and live attach to systemd services was tried.

Amazon Corretto 21.0.13.1 (21.0.13.1+2-LTS, the x86-64 archive also
used on the laptop, checksum checked again), at 1c57dd3, in a
temporary QEMU/KVM guest on the Fedora laptop instead of iom1: 2 CPUs,
3 GiB, QEMU user-mode networking, SELinux enforcing. The image was
`Rocky-9-GenericCloud-Base-9.9-20261112.0.x86_64.qcow2`, SHA-256
`4f88f420…6d50e`. It matched Rocky's CHECKSUM file, which is signed
by the Rocky release key `21CB 256A … 350D 275D`. The kernel was the
image's own, 5.14.0-741.22.1.el9_9.x86_64, the same as iom1's. Nothing
was updated; only `nftables` (with `libnftnl`) was installed.

The binaries were built on the laptop as in 2k4, the jars with its JDK
25, and only Corretto ran in the guest: staged under `/opt/bq4` with
the files listed above plus `integrationtests/doc.go`, and
`agent/build`, `agent/core/resources` and `internal/redact/testdata`
for the agent's tests, every binary's and
jar's hash and the BTF's checked there, Corretto under
`/opt/corretto21`. Root runs used `sudo env
PATH=/opt/corretto21/bin:…`, because sudo's `secure_path` hides a
`java` put first on `PATH`. Each run logged `java -version` in the
form it used, and `/proc/<pid>/exe` of every `java` process was sampled
about once a second. All 827 samples were `/opt/corretto21/bin/java`,
239 of them from the attaches by hand and 299 from the diagnostic
below. The samples can miss JVMs that run for a second or less, so
they prove less than the logged versions and this: that was the only
`java` executable on the guest's root file system. There were no
SELinux denials. Everything ran one at a time, once, except the last row's
tests, five times each:

| What ran on Corretto 21 | Result |
|---|---|
| Agent unit tests, with `AgentTest`'s java command line | 103 of 103 pass, none skipped |
| `AgentSmoke` and file-basic under the agent, with a shell version of mage's checks | pass |
| agentspool's `TestJava*` | 5 of 5 pass |
| Root BPF (`gatecmd.RootBPFTests`) | 44 of 44 pass |
| Integration (`gatecmd.IntegrationTests`, serial, no `-test.failfast`) | **47 of 54 pass, 7 fail**, none skipped |
| `TestJavaLiveAttach`, `TestJavaLiveAttachAtStart`, `TestJavaLateAttach`, `TestJavaAttachMountNS`, `TestJavaAttachDynamicLoading` (all four subtests) | each 5 of 5 |

`TestFileAttrs` passes (its golden on Corretto 21 is
`expect-fchmod.json`), as does `TestEl9RecordLayout`. The verifier
counts are 2k4's. `AgentTest`'s reproducible-build check needs mage
and did not run, and its other compile steps ran on the laptop.

**The 7 failures** are `TestClockSkewRecovered`,
`TestClockSkewBeyondWindow`, `TestMeshExpansion`,
`TestViewsAcceptance`, `TestMicroservicesAcrossHosts`,
`TestTwoHostsTwoProjects` and `TestNATPair`. Each stopped in the mesh
rig's setup, before a tracer or JVM started: `ip link add eth0 netns A
type veth peer name eth0 netns B` gave `RTNETLINK answers: File
exists`. The image boots with `net.ifnames=0`, so the guest's own card
is `eth0`. On this kernel, the command fails when the caller's
namespace has an `eth0`. It works with another name, or from a
namespace without one; a reproduction with `ip` alone shows all three,
without iormesh or Java. In a separate diagnostic, the same seven
tests, unchanged, passed (7 of 7, Corretto only) inside `unshare
--net` with only `lo`. That shows the cause but does not turn the gate
into a pass. The rig was not changed for this run: on this kernel
(5.14.0-741.22.1.el9_9), the only one it was tried on, an `eth0` in
the caller's network namespace broke these tests. Task ir4 fixed the
rig, and they pass in the next section's run.

**By hand**, a small program (a file read and a request to its own
HTTP server every 200 ms) ran as an ordinary user, with a fresh JVM
for each case. The jar was root's, under root-owned `/opt`:

| | `run -agent` | `run`, then `iormesh attach` |
|---|---|---|
| JVM's age | 70 s at `run` | 80 s at `attach` |
| HTTP events, all `java`, server / client | 208 / 208 | 167 / 167 |
| Data file's opens, reads, closes after the first `java` event, all `java` | 207, 414, 207 | 166, 332, 166 |

In both, the JVM printed JEP 451's warning, `agent loaded` came from
the tracer or from `iormesh attach`, and the tracer reported `joined,
37 natives probed` and lost no records. The pid and its start time
stayed the same, and the program kept going until its SIGTERM after
the session; the ring was then gone. The reads went to
`LiveApp#readFile`, the requests to `LiveApp#request` and the server's
end to `LiveApp#answer`. With `iormesh attach`, all 45 opens of the
data file before the attach began were `none`, as expected. With `run
-agent`, the 6 opens between the tracer's start and the first event
with a Java method were, too.

From that first event on, 2948 of 6143 events (`run -agent`) and 2401
of 4959 (`attach`) were `none`, about 48% in both:

| Unattributed from the first `java` event on | `run -agent` | `attach` |
|---|---|---|
| One of the two `fstat`s per file read | 207 | 166 |
| `fcntl`s on the server's end of the connection (one descriptor) | 828 | 664 |
| 8-byte reads and writes on two other descriptors | 1896 | 1498 |
| Others (52 of the 73 are on `/proc/meminfo`) | 17 | 73 |

`hooks-jdk21.tsv` had no `FileInputStream.length`. Task jr4 has since
explained every group (decision #61): that `fstat` is `readAllBytes`
sizing the file, hooked since; the 8-byte calls are eventfd wakeups of
the HTTP server's and client's selectors (descriptors 7 and 11), the
`fcntl`s the server's switches of blocking mode, and the `/proc/meminfo`
reads HotSpot's, three per class the attach retransformed.
Those stay `none`.

**Not covered by this run** (the next section's run covers the whole
integration list and four unconfined test services, and lists what is
still open):

- arm64, the Alpine (musl) build, other Corretto versions, and real
  hardware;
- performance: neither the attach's pause nor the agent's overhead was
  measured, and a VM's timing says nothing about a real server;
- live attach to a JVM that runs as a systemd service or in a confined
  SELinux domain, by hand or in a test (`TestSystemdUnit` traces a
  `sleep`, not a JVM): a root script started the JVMs attached to by
  hand, through `setpriv`, and no JVM's domain was recorded. So no
  denials here do not show that a confined service works;
- the full integration gate in one passing run;
- a comparison with stock OpenJDK 21 on el9 (no failure pointed at the
  JDK, so no other JDK ran in the guest).

## Corretto 21 on el9, full gate and services (task bq4, 2026-12-01)

A run at 00aee0f, which has ir4's rig fix, in a new QEMU/KVM guest on
the laptop: 2 CPUs, 3 GiB, kernel 5.14.0-741.22.1.el9_9.x86_64, SELinux
enforcing. It used the same image as above, checked again with a new
keyring: Rocky's key signed the CHECKSUM file, and the image's SHA-256
matches it. The Corretto archive (21.0.13.1.2, 21.0.13.1+2-LTS, x86-64)
matched its saved SHA-256, but **Amazon's signature on it was not
checked**. Only `nftables` and `libnftnl` were installed. The hashes of
the staged binaries, jars and BTF were checked in the guest.

Both lists ran as root through `sudo env PATH=/opt/corretto21/bin:…`,
once each and one after the other, without mage in the guest.
`gatecmd`'s lists gave the `-test.run` values, and the integration list
was the same as the test binary's own `-test.list`. The integration
run had `IORMESH_IT_KEEP` set and the arguments of
`gatecmd.IntegrationTestArgs(0)`, except `-test.failfast`. A script
judged it by the gate's rules: every listed test had to run and pass,
with no skip at any level, and the exit status had to be 0.

| What ran on Corretto 21 | Result | Wall time |
|---|---|---|
| Integration (`gatecmd.IntegrationTests`, serial) | **55 of 55 pass**, 79 subtests pass, none failed or skipped, exit 0 | 266 s |
| Root BPF (`gatecmd.RootBPFTests`) | 44 of 44 pass, none skipped, exit 0 | 83 s |

The seven tests that failed at 1c57dd3 pass, as does `TestRigLinkNames`.
The guest booted with `net.ifnames=0` again, so its own card was still
`eth0`. The verifier counts are 2k4's again. `/proc/<pid>/exe` was
sampled about once a second: all 508 samples in the integration run
and all 6 in the root BPF run were Corretto's `java`. The samples can
miss a short JVM. Only Corretto's `java` was on the guest's root file
system (from the start of the services, in two copies with the same
hash). `ausearch` found no SELinux denials since boot, but it does not
show those that a `dontaudit` rule hides.

**Live attach to systemd services, by hand.** Four units each ran the
same small test program: every 200 ms it read a file, made a request to
its own HTTP server and wrote a counter to a file. Corretto was under
`/usr/lib/jvm`. A script copied the binary and jar to their installed
paths, and `restorecon` set the labels. The units:

- a: `User=` only;
- b: a with `PrivateTmp=yes`;
- c: b with `NoNewPrivileges=yes`, `ProtectSystem=strict`,
  `ProtectHome=yes`, `PrivateDevices=yes` and `StateDirectory=`;
- d: `DynamicUser=yes` and `StateDirectory=`. systemd turned on
  `PrivateTmp`, `NoNewPrivileges` and `ProtectSystem=strict`, and set
  `ProtectHome=read-only`.

Each session was the installed binary through sudo, confined:
`iormesh run -pid PID -project PROJECT -spool
/run/iormesh/spool/PROJECT -agent /opt/iormesh/lib/iormesh-agent.jar
-duration 40s`. The very first attempt, on a, used `-out` and a spool
under `/var/lib/iormesh`. It was refused before the session started:
`-out is not allowed under start or sudo: it writes files wherever it
points, as root`. After the refusal, `jcmd` ran against that JVM, so
the test's own service was restarted, and the a column below is the
new process. `jcmd` also ran after each session, so once between a's
two sessions.

| | a | b | c | d | a, second session |
|---|---|---|---|---|---|
| JVM's age at the session's start | 70 s | 70 s | 70 s | 70 s | 608 s |
| Events from the first `java` event on | 6866 | 6945 | 6880 | 6959 | 6955 |
| … `java` | 3969 | 3996 | 3942 | 4000 | 4029 |
| … `none` | 2897 | 2949 | 2938 | 2959 | 2926 |
| `none`: `read` and `write` | 1874 | 1920 | 1920 | 1930 | 1884 |
| `none`: `fcntl` | 808 | 812 | 804 | 812 | 832 |
| `none`: one of three `fstat`s per round | 202 | 203 | 201 | 203 | 208 |
| `none`: others | 13 | 14 | 13 | 14 | 2 |

Every session reported `joined, 37 natives probed`, lost no records and
exited with 0. The `MainPID`, `InvocationID` and start time stayed the
same, `NRestarts` stayed 0 and the counter kept growing, during the
session and for 15 s after it. The `java` events include the program's
file calls and both ends of its requests, in `LiveApp#readFile`,
`#writeFile`, `#request` and `#answer`. b, c and d have their own mount
namespaces, so the jar and spool were staged in their private `/tmp`,
as [java-attach.md](../java-attach/live-attach.md#caveats) describes. In a's
second session, the JVM logged `already installed, resyncing its ring`, and
the tracer counted one unpaired exit. Task 2s4 found it in the trace: the
JVM's Attach Listener thread, which the first session's attach had
created, was blocked in `accept` on its attach socket when the second
began. The accept returned when the session loaded the agent, so its exit
came without an enter; the trace has the thread's `read` of the attach
command on fd 15 but no accept. Such an exit is no loss and is now counted
apart, as a call begun before tracing ([decisions.md
#63](../decisions/decided/tracing-docs-agents.md)).

42.1% to 42.7% of the events counted in the table have no Java method.
About 65% of those are `read`s and `write`s, about 28% `fcntl`s, the
same groups as in the run above (decision #61, task jr4).

**A bug, fixed since (task yr4)**: the trace of a's second session has
4854 HTTP events from before its command started at 20:58:12 UTC. They
date from 20:49:59 to 20:58:11, all are `none`, and all come before the
table's events. The first session had ended, and no session was tracing
that JVM. The other four traces have no such events. The agent had
recorded them while no session read its ring, and the next session
turned them into events. A session now shows only the records that
completed once it traced the JVM
([java-attach.md](../java-attach/sessions.md#only-the-sessions-own-requests)).
This run predates the fix and was not repeated on el9.

**Left on the host while the JVMs ran** (what is left after a JVM with
the agent exits was not checked):

- each JVM's `.java_pid<pid>` socket, in the `/tmp` that it sees;
- the project spool directories, and a's ring in its spool;
- the sessions' segments, as always, in `/opt/iormesh/traces`;
- deleted files that the JVMs still held: the agent's bridge jar in all
  four, mapped and open, and in b to d also the staged ring (mapped)
  and the staged agent jar (open).

The staged directories were gone. No `.attach_pid*` file was left in
the JVM's working directory or in `/tmp`, `/var/tmp`, `/run` or
`/var/lib`.

**Not covered**:

- a confined SELinux domain: all four JVMs ran as
  `unconfined_service_t`, and the tracer as `unconfined_t`, not in a
  unit. That no denials were found does not show that a confined
  service works;
- `iormesh start` and `iormesh attach` with a service's JVM, and
  `iormesh upgrade` (a script copied the files). No integration test
  attaches to a service's JVM: `TestSystemdUnit` traces a `sleep`;
- a second session on b to d, and a production service;
- the agent's unit tests, the smoke runs and the agentspool tests (on
  el9, they ran only on 2026-11-30), and mage itself in the guest;
- performance, arm64, the Alpine (musl) build, other Corretto versions
  or kernels, real hardware, and a comparison with stock OpenJDK 21.

## Following on el9 (task vq4, 2026-12-04)

The cq4 branch (decisions #45 to #58) on Rocky 9.9: a QEMU/KVM guest
on the laptop (the owner's yes of 2026-12-03; no f3), the image and
checks of bq4, 5.14.0-741.22.1.el9_9.x86_64, 4 CPUs, 6 GiB, SELinux
enforcing, user-mode networking. The guest loaded `bonding`, `8021q`
and `bridge` itself. Binaries were built on the laptop as in 2k4, from
b1edabe's tree (its BPF object byte for byte), staged under
`/opt/vq4` and run serially as root with the gates' lists and
arguments minus `-test.failfast`; JDK 25.0.5.1 and Corretto 21.0.13.1.
The guest was stopped and its disk removed afterwards.

| Gate | Result | Wall time |
|---|---|---|
| Root BPF (`gatecmd.RootBPFTests`) | 93 of 93 pass, 24 subtests | 618 s |
| Root CLI (`TestFollowLimitRealCounter` and two more) | 3 of 3 | 25 s |
| Integration (`gatecmd.IntegrationTests`) | 98 of 98, 145 subtests | 1312 s |

No test or subtest skipped; all 172 tracer summaries of the
integration run say "skipped runs 0". An earlier integration run of
the same task counted a skipped run in two of its 172 sessions: in
one it made `TestFollowLocalInbound/bridge` skip, the other
(`TestJavaRingOneReaderTwoPaths`) still passed. So a clean run still
depends on the guest's load. The follow tests ran every case in both
directions, TCP and UDP, over the rig's `eth0` (a veth), a
secondary address, a VIP, IPv6, both loopbacks, and a bond
(`bond0`, IPv4 and IPv6), a VLAN and a
bridge (`integrationtests/followlinks_test.go`), and the Java ones on
both JDKs. Outside the rig, a script started mesh-nodes in the guest's
own namespace, over its real `eth0` (virtio): 10.0.2.15, its own IPv6
address `fec0::5054:ff:fe12:3456`, and the VIPs 10.0.2.99/32 and
`fd00:99::99/128` added to `eth0` for the run. In all 16 cases (four
addresses, TCP and UDP, outbound and inbound) the peer was followed
and its write was in the trace.

**Two defects found, red first, fixed:**

- `TestForkClassPidNS` failed in 2 of 20 runs (8 of 60 in an
  instrumented build): "no exit
  record of 17". el9's `sched_process_exit` has no `group_dead`, so
  the exit handler read `signal->live` twice; a thread that saw the
  group live for its record and dead for the forget dropped the
  entries, and no group-dead record came. The handler now reads it
  once (b1edabe); 60 of 60 runs pass. An el9 kernel gap.
- `TestAdoptSweep` failed in the guest's first minutes: the sweep's
  limit, boot clock minus age, wrapped in uint64 on a host up for
  less than the age (989a8e3). Not el9's: any freshly booted host.

`TestSeedPassCost` also failed there, from el9's root default of 1024
open files, not the kernel; its holder now raises its limit (4f2d423).

**Load time**, by the method of
[s3-overhead/following.md](../spikes/s3-overhead/following.md)
(the deployed caps, CPU 3 of 4, idle guest), medians of 5:

| build | verified insns | xlated MB | load wall / CPU |
|---|--:|--:|--:|
| main (`5df913b`) | 1 112 476 | 2.07 | 1.4 / 0.96 s |
| head, following off | 2 002 719 | 3.75 | 2.75 / 1.64 s |
| head, following on | 3 171 115 | 5.35 | 3.63 / 2.50 s |

Following on costs +58 % verified instructions and +0.9 s of CPU
once per session; with it off, head takes 1.7 times main's CPU. el9's
verifier was not slower here: the laptop (7.3, busy) took 3.5 and
5.2 s.

**Also checked on el9:** the start stamps (`TestStartStamps`,
`…PidNS`, `…ExecWatch`, `TestStartFallback`,
`TestSockOwnerStartPair`); `BPF_MAP_LOOKUP_AND_DELETE_ELEM` on a hash
map, which `IgnoreExec` used before task wt4 (a raw probe: it takes
the value out; an array refuses with ENOTSUPP), and
`TestExecWatchAdoptAndIgnore`;
the clocksource check (`kvm-clock`) and `TestCmpxchgProbe`. Skipped
runs are counted on el9: its `trace_call_bpf` and `bpf_trace_run2`
call `bpf_prog_inc_misses_counter` (read from `/proc/kcore`), so the
backport is there. No skip was forced, but the first integration
run counted two (above).

**Not covered:** arm64 (no machine was available; the `de_thread`
order of [process-order.md](../decisions/decided/process-order.md)
stays an open limit), real hardware, f3's VMs, a bond over two real
NICs.

## el9 checks of dq4, ut4, vt4, wt4, xt4 (2026-12-06)

The five fixes of tasks dq4, ut4, vt4, wt4 and xt4 (all pushed on main
and green on the 7.3 laptop) ran on Rocky 9.9 in one temporary QEMU/KVM
guest on the laptop (the owner's yes of 2026-12-06; no f3): 4 CPUs,
6 GiB, kernel 5.14.0-741.22.1.el9_9.x86_64, SELinux enforcing,
user-mode networking, util-linux 2.37.4. The image was the one of bq4,
`Rocky-9-GenericCloud-Base-9.9-20261112.0.x86_64.qcow2`, SHA-256
`4f88f420...6d50e`, equal to Rocky's CHECKSUM file (the signature was
checked in bq4, not again). The `./internal` test binary was built
statically on the laptop with the BPF object embedded and staged with
`internal/testdata/btf/`; it ran as root, `-test.run` as the gate does
(minus `-test.failfast`). The guest, its overlay, seed and key were
removed afterwards.

| Task | Test | el9 5.14 |
|---|---|---|
| dq4 | `TestSeedPreopenedMPTCPListener` | pass, after a test fix (below) |
| ut4 | `TestAdoptStaleExec` | pass |
| vt4 | `TestSeedKeepsLinksBounded` (and `TestSeedPassCost`) | pass |
| wt4 | `TestAdoptDismiss` | pass |
| xt4 | `TestAdoptSweepTimeNS` (`unshare -T`) | pass |

**The one defect, in the test and not in sock.c.** el9 ships
`net.mptcp.enabled = 0`, and then `socket(IPPROTO_MPTCP)` fails with
"protocol not available", so the child could not listen and
`TestSeedPreopenedMPTCPListener` failed (red on el9). With the switch
on, the unchanged `iormesh_seed_listen` sees the MPTCP listener on 5.14
and the test passes, so the seeding needed no change. The test now calls
`enableMPTCP`, which sets the switch for its run and restores it.

**The whole `gatecmd.RootBPFTests` list** (101 tests, one run): 96 pass.
`TestEl9RecordLayout`, `TestStartFallback` and `TestNetnsFallback`
failed only because the first run's working directory was not
`<dir>/internal`, where they read `testdata/btf`; run again from there,
all three pass. `TestJavaMarkNamesTheNative` and `TestJavaMarkOnHeldRead`
failed with "no java on PATH": the guest had no JDK. Task fu4 ran all
five in one run with Rocky's JDK 25: [all pass](el9/java-marks.md).

## el9 record layout (task of4)

lb4's dispatch bug, the raw_syscalls record read at upstream's
offsets on el9, showed only on el9. Two root tests in `mage
bpfRootTest` now hold the fix on a 7.x host:

- **`TestEl9RecordLayout`** (`internal/btf_root_test.go`)
  relocates the dispatchers and close's two handlers against a
  committed el9 BTF, set as libbpf's `btf_custom_path`. Their
  record loads must sit at id 16 and args/ret 24. Relocated
  against the host BTF, they must match the host's tracefs
  format file (8 and 16 on 7.2). The host kernel refuses the
  el9-relocated programs: their BTF-typed `task_struct` loads
  carry el9 offsets. So the test reads libbpf's relocated
  instructions (`bpf_program__insns`, `internal/corereloc`), not
  the loaded ones. With `preserve_access_index` dropped from the
  enter struct it fails: id is then read at 0, the pt_regs slot,
  and args at 8. Each program must read its field at the wanted
  offset and nothing of the record below it; a later load is no
  regression (task bg4). A relocation the trimmed BTF cannot
  satisfy makes libbpf poison the instruction (a call with imm
  `0xbad2310`); the test then fails with a hint to regenerate
  the BTF instead of reporting wrong offsets. The data calls'
  enter and exit handlers (tail-call targets the dispatchers
  do not cover, reading `tcp_sock` fields for `tcp_seq`) are
  relocated against the same BTF and checked for poison only
  (task wi4; the four msghdr calls' handlers too since task
  oh4). A `mage test`
  gate (`internal/buildgate/testonly_test.go`) keeps
  `internal/corereloc` out of every non-test file.
- **`TestDispatchSeesSeveralKinds`** traces an open/read/close
  loop and requires more than one syscall kind, and all three
  enters. The el9 bug sent nearly every call to the read
  handler.

The BTF is
`internal/testdata/btf/rocky9.9-5.14.0-741.22.1.el9_9.x86_64.min.btf`
(11 KB), trimmed to what the object's CO-RE relocations name. It
was extracted from the Rocky kernel-core RPM
(`BaseOS/x86_64/os/Packages/k/kernel-core-5.14.0-741.22.1.el9_9.x86_64.rpm`
on the Rocky 9.9 mirror, sha256
`8a339817a1d896907da0a776a00f5a022bf73aa84f1e8983f1da2c314fe81294`,
as the repository's `primary.xml` lists it); a trim of iom1's
live BTF is byte-identical. To regenerate it after `mage
bpfBuild` (needed when the programs gain relocations against
types the file lacks):

```sh
sha256sum kernel-core-5.14.0-741.22.1.el9_9.x86_64.rpm  # 8a339817…
rpm2cpio kernel-core-5.14.0-741.22.1.el9_9.x86_64.rpm | cpio -idm
scripts/extract-vmlinux lib/modules/*/vmlinuz > vmlinux  # kernel tree
bpftool gen min_core_btf vmlinux el9.min.btf internal/c/iormesh.bpf.o
# or: ssh root@iom1 cat /sys/kernel/btf/vmlinux > el9.btf
```

**Last regenerated by task kq4 (2026-12-02)**, when the activation
(decision #51) made every syscall handler read `group_leader` and
`start_boottime`, which the old file lacked. The RPM came from
`dl.rockylinux.org/pub/rocky/9.9/` with the sha256 above, checked
before use. `bsdtar -x` took `vmlinuz` out of the RPM (the same as
`rpm2cpio | cpio`); the vmlinuz's first gzip stream that inflates to
an ELF file (at byte 21185) is the 66,299,088-byte vmlinux, sha256
`cb0666d0…`, found the way `extract-vmlinux` looks (by a small
Python decompressor; that script needs a kernel tree). The full BTF
of that vmlinux has `task_struct.group_leader`, `start_boottime` and
`sighand`; the trimmed file (10,895 bytes, sha256 `abfbda72…`, the
same from a second trim) has them, and also `skc_net` and `ns.inum`.
That proves the object relocates against el9's types, not that el9
loads or runs it. Trimmed again: ks4 (below), [nu4](el9/raw-tcp-state.md).

The test picks the file by `GOARCH` (`el9BTFs` in
`internal/btf_root_test.go`): the object's `pt_regs` accesses
follow `__TARGET_ARCH`, so an arm64 object finds no field in
x86's BTF. The aarch64 one,
`rocky9.9-5.14.0-741.22.1.el9_9.aarch64.min.btf`, is trimmed
the same way from the emulated el9 aarch64 guest's
`/sys/kernel/btf/vmlinux` for the object `IORMESH_TARGET_ARCH=arm64
mage bpfBuild` builds (task jl4, previous sections).

**aarch64 file regenerated by task ks4 (2026-12-06).** The jl4 file
lacked `group_leader` and `start_boottime` (the test failed in the
guest). The new file (10,942 bytes, sha256 `a1420863…`) is
`bpftool gen min_core_btf` of the booted guest's BTF (5,416,316 bytes, sha256 `1167cf6c…`,
kernel `5.14.0-741.22.1.el9_9.aarch64`) for the object
`IORMESH_TARGET_ARCH=arm64 mage bpfBuild` builds; it has
`group_leader`, `start_boottime`, `skc_net` and `ns.inum`. That
BTF equals the one in the kernel-core RPM (sha256 `387b7871…`,
as the mirror's `primary.xml` lists it), at byte 23,494,588 of
the inflated `vmlinuz`; the image's sha256 `5fe11a8b…` matched
its CHECKSUM. `TestEl9RecordLayout`, `TestStartFallback` and
`TestNetnsFallback` of the `tracer-arm64` builder's test binary
(clang-19 object) passed as root in a fresh TCG guest, since
removed with its disks and keys.

The nf4 review changed `TestProcessExitGroupDead` in the same
change-set. It waits for the record it needs, then for a 200 ms
quiet period, instead of a fixed second. Where
`sched_process_exit` has `group_dead`, read from the format file,
it requires exactly one `group_dead` record; the el9 fallback
keeps "at least one". The child locks its main thread in
`init()`. `TestJavaMarkNamesTheNative` reports a missing
off-launcher-thread mark in an error of its own, which names
commit 46ba0e49.
