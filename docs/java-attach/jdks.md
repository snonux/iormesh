# The JDKs the attach was checked on

Part of [Attaching the Java agent](../java-attach.md).

## Checked JDKs

| JDK | live attach | JEP 451 warning | `-XX:-EnableDynamicAgentLoading` |
|---|---|---|---|
| 17.0.19 | works | none | — |
| 21.0.12 | works | yes | refused, JVM runs on |
| Amazon Corretto 21.0.13.1 | works | yes | refused, JVM runs on |
| 25.0.4 | works | yes | refused, JVM runs on |
| 27-ea+35 | works | yes | refused, JVM runs on |

25 runs in `mage integrationTest` (`TestJavaLiveAttach`,
`TestJavaLiveAttachAtStart`, `TestJavaAttachDynamicLoading`,
[testing.md](../testing/integration/m3.md#live-attach-task-ge4)); 21 and 27-ea
through `IORMESH_ATTACH_JDKS`, 17 by hand (the workload needs
21).

Amazon Corretto 21 (21.0.13.1, x86-64, on the Fedora laptop, task
bq4) ran as the `java` on `PATH` of all three suites: `mage
agentTest` (its agentspool tests included), all 44 tests of `mage
bpfRootTest` (the uprobes on libjava's natives included) and `mage
integrationTest`, with live attach to a running
JVM, at a session's start, to a late JVM, to another user's JVM and
across mount namespaces. The two tests with a JVM run as `nobody`
passed in a separate run, with the JDK where that user can read
it, and `TestFileAttrs` passed once it had a golden for Corretto
21's `fchmod`. sudo's `secure_path` hides a `java` put first on
`PATH`, so root got its own `PATH`, and the `/proc/<pid>/exe` of
the running JVMs was sampled once a second in `bpfRootTest` and the
main `integrationTest` run: only Corretto.

The same build ran on Rocky 9.9 (5.14.0-741.22.1.el9_9.x86_64, SELinux
enforcing) in a temporary QEMU/KVM guest on that laptop, 2026-11-30, at
1c57dd3
([el9.md](../testing/el9.md#corretto-21-on-el9-task-bq4-2026-11-30) has
every count and what the run leaves out). The five live attach tests
passed five times each, `nobody`'s JVM included. All 44 root BPF tests
passed, in one run. The integration gate did **not** pass: 47 of 54.
The other seven stopped in the mesh rig's setup, before any tracer or
JVM. On this kernel, that setup failed if the caller's network
namespace had an `eth0`, as this guest's did. Two attaches by hand to
JVMs that had already run for 70 s and 80 s, one with `run -agent` and
one with `run` and then `iormesh attach`, kept the pid and the program
running. After them, the test program's opens, reads and closes of its
file and both ends of its HTTP requests carried their Java methods.
Opens of that file before the first event with a Java method were
unattributed, as expected.

On 2026-12-01, 00aee0f ran in a new guest with the same kernel, image
and Corretto build, SELinux enforcing
([el9.md](../testing/el9.md#corretto-21-on-el9-full-gate-and-services-task-bq4-2026-12-01)
has the method, every count and the limits). Task ir4 had fixed the
rig by then. The integration list passed, 55 of 55 in one serial run
without `-test.failfast`, with the guest's own `eth0` in place. The
root BPF list passed too, 44 of 44 in one run. `run -agent` by hand
then attached to four systemd services of a small test program, 70 s
after each had started:

- a: `User=` only;
- b: a with `PrivateTmp=yes`;
- c: b with `NoNewPrivileges=yes`, `ProtectSystem=strict`,
  `ProtectHome=yes`, `PrivateDevices=yes` and a `StateDirectory=`;
- d: `DynamicUser=yes` with a `StateDirectory=`.

In each, the agent joined with no lost records, and the same process
of the service kept working. For b to d, which have their own mount
namespaces, the jar and spool were staged in the private `/tmp`. A
second session on a joined too, but its trace held 4854 HTTP events
from before it started, all from the eight minutes between the
sessions: the bug task yr4 fixed since ("Only the session's own
requests"; that run predates the fix). All four JVMs ran as
`unconfined_service_t`, so this says nothing about a confined one.

**Not everything after the attach is attributed.** From the first
event with a Java method on, about 48% of all the JVM's events in the
two runs of 2026-11-30 and 42–43% in the five sessions of 2026-12-01
had none. They are reads and writes (the largest group), `fcntl`s, one
`fstat` in each round of the test program, and a few others; el9.md
has the counts. Task jr4 named the native behind each group, the same
on Corretto 21 and OpenJDK 25 (decision #61): the `fstat` is
`FileInputStream.readAllBytes` sizing the file, hooked since; the
reads and writes are the eventfd wakeups of the selectors behind the
JDK's `HttpServer` and `HttpClient`, the `fcntl`s the server's
switches of blocking mode, and the rest the JVM's own work. Those stay
`none` ([schema/java.md](../schema/java.md)). On the laptop (Corretto
21.0.13.1, 2026-12-05), `run -agent` on the same program after 20 s
reproduced the el9 run with the old tables: 47.0% `none` from the
first Java event on, 207 of 414 `fstat`s among them. With the new row
the tracer probed 38 natives, all 414 `fstat`s carried
`FileInputStream#length` or `#open` under `LiveApp#readFile`, and
43.1% stayed `none`: the eventfd and `fcntl` groups, but for 17
events: the agent's four `/proc/thread-self` lookups, the loads of two
of its classes and the two connections' final socket states.

**Following a JVM (task tq4, laptop, 2026-12-04).** The
`TestFollowLocalJava*` tests run each case on JDK 25 (OpenJDK
25.0.5, root's `/usr/bin/java`) and on Amazon Corretto 21.0.13.1.2
(x86-64, a local tarball named by `IORMESH_CORRETTO21_JAVA`;
[suite.md](../testing/integration/suite.md#the-jdks-of-the-java-following-tests)
says how to provide it). A session that follows a running JVM loads the
agent into it late, once, and attributes its HTTP and file work after
the load, in both directions and over the rig's eth0 address; with
`-follow-local=false` the JVM gets nothing; two projects share one JVM
through the claim or the hand-over (#58). All 12 cases passed five
times on both JDKs at the merge of c2fe7fc, 60 of 60; each logs which
binary every JVM ran (`/proc/<pid>/exe`). The ring is there before the
agent has installed its hooks: a request served between the join and
the end of the load has no `http` event, so the tests wait for the
load's line.

Not checked on Corretto:

- arm64, the Alpine (musl) build, other Corretto versions, and el9 on
  real hardware;
- performance: the attach's pause and the agent's overhead;
- live attach to a JVM in a confined SELinux domain. The runs without
  SELinux denials do not show that it works;
- live attach to a production service. No integration test attaches
  to a service's JVM either (`TestSystemdUnit` traces a `sleep`);
- `iormesh start` and `iormesh attach` with a service's JVM, and
  `iormesh upgrade` on el9 with Corretto;
- a second session on services b to d, and what is left on the host
  after a JVM with the agent exits.
