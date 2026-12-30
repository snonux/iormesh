# Testing strategy

How iormesh is tested. The milestones whose acceptance it records
are in [milestones.md](milestones.md), the decisions it cites in
[decisions.md](decisions.md).

The test workload comes *first*, not last — and it comes first
per milestone:

- The workload framework (M0) lands before any tracer code. Every
  later milestone adds its own scenarios before its tracer code,
  so each one lands against a known target. milestones.md's scenario
  catalogue says which scenarios prove which milestone.
- A walking skeleton (M1) runs the whole chain once — probes,
  correlator, schema, normalizer, golden check, harness — on the
  smallest scenario, before the traced surface widens.
- The risky mechanisms are proven by spikes before milestones
  depend on them: the Java↔syscall join, the cross-host join,
  and the overhead budget.
- The app has client and server modes — and a microservices flavor
  where several service roles talk REST over plain HTTP and TLS —
  so cross-host fusion and mesh expansion can be rehearsed on
  loopback, between two test VMs/containers or across test hosts,
  without going near anything live. One scenario talks to a
  non-Java peer, so the degraded node shape is tested too.
- Only once a milestone passes against the workload is it considered
  ready for a live process.

## Parts

This file is the index: each part below is its own file. Read the summaries,
then open only the part you need.

- [Golden checks, race gate and CI](testing/golden-and-ci.md) — what a golden
  check asserts, beyond single-host, the race gate, the docs size gate,
  CI.
  - [What a golden check
    asserts](testing/golden-and-ci.md#what-a-golden-check-asserts)
  - [Beyond single-host](testing/golden-and-ci.md#beyond-single-host)
  - [Race detector gate (task
    ij4)](testing/golden-and-ci.md#race-detector-gate-task-ij4)
    including the live controller
  - [Docs size gate (task
    sm4)](testing/golden-and-ci.md#docs-size-gate-task-sm4)
  - [CI](testing/golden-and-ci.md#ci)
- [Integration tests follow ior](testing/integration.md) — the integration
  suite, and the rig runs for M2–M6.
  - [The suite today](testing/integration/suite.md) — what the integration
    suite covers; M2 acceptance.
    - [Following tests run alone (task
      ot4)](testing/integration/suite.md#following-tests-run-alone-task-ot4)
      — no t.Parallel for the following tests: a skipped program run
      counts in every tracer attached at the time, and they judge one
      run.
    - [The JDKs of the Java following
      tests](testing/integration/suite.md#the-jdks-of-the-java-following-tests)
      — JDK 25 and Amazon Corretto 21, named by `IORMESH_JDK25_JAVA` and
      `IORMESH_CORRETTO21_JAVA` (sudo's `secure_path` hides a `java` on
      the caller's `PATH`), and how to provide Corretto 21: a pinned
      tarball under `bin/jdk/`, checked against its SHA256 and GPG
      signature, nothing installed.
  - [M3 scenarios and live attach](testing/integration/m3.md) — M3 scenarios
    ahead of the agent; live attach (ge4).
  - [M4 on the rig](testing/integration/m4.md) — the microservices scenario
    (jb4), two-host and NAT'ed pairs (kb4).
  - [M5 and M6 on the rig](testing/integration/m5-m6.md) — M6 (tb4) and M5
    (rb4) on the rig.
- [M4 acceptance on two real hosts (task lb4)](testing/m4-acceptance.md) — the
  two-host acceptance (lb4): setup, runs on Rocky 9.9, reruns.
  - [Prerequisites and running it](testing/m4-acceptance/setup.md) —
    prerequisites (incl. the manual bootstrap), running it, what it checks.
  - [Local, el9 and agent runs](testing/m4-acceptance/first-runs.md) — local
    verification, the Rocky 9.9 run, the run with the agent (kf4).
  - [Root suites on Rocky 9.9 (task nf4,
    2026-11-21)](testing/m4-acceptance/root-suites.md) — the root suites on el9
    (nf4).
  - [M5 and M6 on Rocky 9.9](testing/m4-acceptance/m5-m6.md) — M5 and M6 on el9
    (3f4), M6 on three hosts (wg4).
  - [Reruns and the guide walk](testing/m4-acceptance/reruns.md) — M4/M6 rerun
    at 9bca1b2 (3k4), the guide walk (4k4).
- [Socket edge cases](testing/sockets.md) — msghdr calls, MSG_PEEK, datagram
  peers, the final socket snapshot, connections open before the session,
  exact process starts, classes of processes, the activation, taking a
  running process on, a promotion with its descendants.
  - [The msghdr calls and MSG_PEEK](testing/sockets/data-calls.md) — the
    msghdr data calls (oh4), MSG_PEEK (ok4), the datagram peer (nk4).
  - [Socket snapshots](testing/sockets/snapshots.md) — the final socket
    snapshot (sf4), connections open before the session (cm4).
  - [Exact process starts](testing/sockets/process-starts.md) — the
    stamps of decision #47 (iq4).
  - [Classes of processes](testing/sockets/process-classes.md) — decision
    #48 (jq4).
  - [The activation and taking a process
    on](testing/sockets/activation.md) — decision #51 (kq4), a promotion
    with its descendants, decision #52 (oq4).
- [arm64, the clang pin and releases](testing/arm64-and-release.md) — arm64 on
  an emulated el9 kernel, the arm64 root gate, the builder clang pin, the
  release dry run, the reproducible agent jar.
  - [arm64 on an emulated el9 kernel (task 8k4,
    2026-11-24)](testing/arm64-and-release.md#arm64-on-an-emulated-el9-kernel-task-8k4-2026-11-24)
  - [The root BPF gate on arm64 (task jl4,
    2026-11-24)](testing/arm64-and-release.md#the-root-bpf-gate-on-arm64-task-jl4-2026-11-24)
  - [Builder clang pin (task ll4,
    2026-11-24)](testing/arm64-and-release.md#builder-clang-pin-task-ll4-2026-11-24)
  - [Release dry run v0.1.0 (task 7k4,
    2026-11-26)](testing/arm64-and-release.md#release-dry-run-v010-task-7k4-2026-11-26)
  - [Reproducible agent jar (task bm4,
    2026-11-26)](testing/arm64-and-release.md#reproducible-agent-jar-task-bm4-2026-11-26)
- [el9 runbook and record layout](testing/el9.md) — the el9 runbook and runs,
  Corretto 21 on el9 (bq4: two runs, the second with the full gate and
  systemd services), following on el9 (vq4: the gates, every link,
  load time, two defects fixed), the el9 checks of dq4 to xt4, the el9
  record layout check (of4).
  - [el9 runbook and runs](testing/el9.md#el9-runbook-and-runs)
  - [Corretto 21 on el9 (task bq4,
    2026-11-30)](testing/el9.md#corretto-21-on-el9-task-bq4-2026-11-30)
  - [Corretto 21 on el9, full gate and services (task bq4,
    2026-12-01)](testing/el9.md#corretto-21-on-el9-full-gate-and-services-task-bq4-2026-12-01)
  - [Following on el9 (task vq4,
    2026-12-04)](testing/el9.md#following-on-el9-task-vq4-2026-12-04)
  - [el9 checks of dq4, ut4, vt4, wt4, xt4
    (2026-12-06)](testing/el9.md#el9-checks-of-dq4-ut4-vt4-wt4-xt4-2026-12-06)
  - [el9 record layout (task of4)](testing/el9.md#el9-record-layout-task-of4)
  - [Java mark tests on el9 (task fu4,
    2026-12-06)](testing/el9/java-marks.md) — the two Java mark tests
    and the three BTF fallback tests in one el9 run with Rocky's JDK
    25: all five pass.
  - [Review fixes' root tests on el9 (task 4v4,
    2026-12-08)](testing/el9/review-fixes.md) — the tests of qu4, tu4,
    su4 and gu4 on el9: twelve pass in one run, the full `target_map`
    measured on both kernels, `TestSkippedProgramNamed` inconclusive in
    3 runs of 10, and the time-namespace thread probe for 3v4.
  - [`TestSkippedProgramNamed`'s forcing on el9 (task 5v4,
    2026-12-08)](testing/el9/skip-forcing.md) — the old form as a
    control (8 of 10 inconclusive) and the new one, which steers the
    loopback's receive side to the guard holder's CPU: a skip in 30 of
    30 runs within 24 ms, and the neighbours undisturbed. Since
    decision #71 that forcing is `TestSockStateKeptBesideGuardHolder`'s
    (no record lost beside the holder).
  - [The raw TCP state program on el9 (task nu4, decision #71,
    2026-12-09)](testing/el9/raw-tcp-state.md) — the 5.14 verifier
    takes it; no `CLOSE` record lost beside the guard holder; the
    program's own guard forced in 40 of 40 runs; the root tests of
    `./internal`; losses under plain loads as a classic and as a raw
    program; the trimmed el9 BTF files regenerated; why the object's
    checksum follows the build directory.
  - [Network-only runs on el9 (task gv4, decision #72,
    2026-12-09)](testing/el9/network-only.md) — the 5.14 verifier
    takes the object with the descriptor filter off and on, on the
    host and in a PID namespace; the four filter tests 6 of 6; the
    records it saves and what a dropped call costs; a real client
    and server traced both ways.
  - [`TestSockSeqStress` on el9, with a control (task pv4,
    2026-12-10)](testing/el9/sockseq-stress.md) — gv4's one failure
    did not come back in 246 runs (73,800 rounds), half with the build
    before gv4: the cause stays unknown; `TestDrainMarkAfterEnd`
    failed in 3 of 6 whole-binary runs with both builds (task wv4).
  - [`TestDrainMarkAfterEnd` on el9 (task wv4,
    2026-12-10)](testing/el9/drain-fin-wait2.md) — why it failed
    there: the kernel keeps a closed socket in FIN_WAIT2 for
    `tcp_fin_timeout`, and softirqs on the exiting target's CPU are
    skipped runs; both were the test's assumptions, and its setup now
    rules them out. Also the first el9 runs of the handlers pinned to
    Linux 7.3's tracepoints.
  - [The tracer's CPU with and without the file family (task qv4,
    2026-12-10)](testing/el9/network-only-tracer-cpu.md) — decision
    #25's method on a JVM's file burst in an el9 guest doing nothing
    else: 1.80 µs of tracer CPU per event by default, unfolded, and
    0.09 s in all for the network-only run's 3 events; the guest's
    `hpet` clock makes the absolute figures its own.
  - [A dropped call's exit reads no clock (task xv4,
    2026-12-10)](testing/el9/dropped-exit-clock.md) — the exit of a
    call the descriptor filter dropped looks the verdict up before
    its clock read: in the same guest a dropped call then added
    0.66 µs to the JVM where it had added 7.51 µs; no difference
    outside the spread on a laptop with `tsc`, and at most 0.1 µs
    in an el9 guest on KVM with `kvm-clock` (task xw4).
  - [A second `connect` in the fd-filter tests (task tw4,
    2026-12-11)](testing/el9/restarted-call.md) — the Go runtime's
    preemption signal met the child's blocking `connect`, the kernel
    ran the call again, and the trace has both runs, as decided; the
    seq child now runs without that signal, and the test counts a
    restarted call once. On 7.3 too.
  - [`TestForkClassPidNS`: an exit record of class 0 (task uw4,
    2026-12-11)](testing/el9/late-group-dead.md) — on el9 two
    threads can both report their process dead, the second after
    the first removed its entries; the test read the last record's
    class, and now the first's. Not reproduced as it is in 170 runs,
    8 of 50 with the race window widened.
  - [`TestStreamSeqConcurrentSenders` forces its overlap (task zw4,
    2026-12-11)](testing/el9/forced-overlap.md) — the test wanted
    some of its two senders' writes to overlap and left that to the
    scheduler; in one run none did, and every write rightly carried
    `tcp_seq`. It now reads nothing until both senders sleep in a
    `write`, which makes one write without `tcp_seq` certain. Not
    reproduced in 200 runs, 40 of 40 with the senders serialized.
  - [One directory, `IORMESH_HOME` (task w55,
    2026-12-17)](testing/el9/one-home.md) — over real ssh: the
    upgrade from 0.5.0, bootstrap, a home in the SSH user's
    directory under SELinux, and uninstalls with volumes and foreign
    files in the way.
- [Focused checks and baselines](testing/focused-checks.md) — comm renames, CLI
  help, the local site, the LLM introspection eval, performance baselines,
  independent parquet readers.
  - [Comm renames (task 0g4)](testing/focused-checks.md#comm-renames-task-0g4)
  - [Command-line help (task
    vh4)](testing/focused-checks.md#command-line-help-task-vh4)
  - [Local site (task nb4)](testing/focused-checks.md#local-site-task-nb4)
    including app counts, direct connections and live browser checks
  - [LLM introspection eval (task
    qb4)](testing/focused-checks.md#llm-introspection-eval-task-qb4)
    - [First runs with real models (task 9k4,
      2026-11-26)](testing/focused-checks.md#first-runs-with-real-models-task-9k4-2026-11-26)
  - [Performance baselines](testing/focused-checks.md#performance-baselines)
  - [Independent parquet readers (task
    ee4)](testing/focused-checks.md#independent-parquet-readers-task-ee4)
  - [Skipped programs (task
    hs4)](testing/focused-checks.md#skipped-programs-task-hs4)
- [Kubernetes: capabilities, PID namespaces, transport](testing/k8s-tracer.md)
  — the k8s capability set (ub4), PID namespaces (4f4), the k8s transport
  (wb4).
  - [K8s capability set (task
    ub4)](testing/k8s-tracer.md#k8s-capability-set-task-ub4)
  - [PID namespaces (task 4f4)](testing/k8s-tracer.md#pid-namespaces-task-4f4)
  - [K8s transport (task wb4)](testing/k8s-tracer.md#k8s-transport-task-wb4)
- [Kubernetes: controller, manifests, route map](testing/k8s-controller.md) —
  controller wiring (af4), manifests and pod identity (vb4), route map and
  ClusterIP join (xb4).
  - [K8s controller wiring (task
    af4)](testing/k8s-controller.md#k8s-controller-wiring-task-af4)
  - [K8s manifests and pod identity (task
    vb4)](testing/k8s-controller.md#k8s-manifests-and-pod-identity-task-vb4)
  - [Route map and ClusterIP join (task
    xb4)](testing/k8s-controller.md#route-map-and-clusterip-join-task-xb4)
- [M7 acceptance on kind (task yb4)](testing/m7-acceptance.md) — the kind
  acceptance (yb4), pods, an existing cluster on el9, SELinux reruns.
  - [Microservices as pods (task uh4)](testing/m7-acceptance/pods.md) — the
    microservices scenario as pods (uh4).
  - [M7 on an existing cluster](testing/m7-acceptance/existing-cluster.md) — an
    existing cluster (zg4), the Rocky 9.9 run, the load refusal hint (6h4).
  - [SELinux reruns](testing/m7-acceptance/selinux.md) — spc_t (5h4), app
    container restart (8h4), the iormesh_container_t type (7h4).
  - [kind reruns](testing/m7-acceptance/kind-reruns.md) — debug tracer
    replacement (ah4), rerun with pod fields (6k4).
- [The M8 agent trial harness](testing/agent-trial.md) — running
  `mage agentTrial`, the sandbox, the scripted user, preparation, budget
  and score, the tests (mm4), the first trial's four cells (nm4), the
  rerun (8n4), the third run that accepted M8 (bp4), Haiku 5.5 at
  high effort as an extra data point (ip4) and its skill rounds
  (4q4).
  - [Running it (task mm4)](testing/agent-trial.md#running-it-task-mm4)
  - [The sandbox](testing/agent-trial.md#the-sandbox)
  - [The scripted user](testing/agent-trial.md#the-scripted-user)
  - [Preparation, budget and
    score](testing/agent-trial.md#preparation-budget-and-score)
  - [Known limits](testing/agent-trial.md#known-limits)
  - [Tests](testing/agent-trial.md#tests)
  - [The M8 trial runs](testing/agent-trial/acceptance-runs.md) — the
    first trial (nm4), the rerun (8n4), the third run (bp4).
    - [The first trial (task nm4,
      2026-11-26)](testing/agent-trial/acceptance-runs.md#the-first-trial-task-nm4-2026-11-26)
    - [The rerun (task 8n4,
      2026-11-27)](testing/agent-trial/acceptance-runs.md#the-rerun-task-8n4-2026-11-27)
    - [The third run (task bp4,
      2026-11-27)](testing/agent-trial/acceptance-runs.md#the-third-run-task-bp4-2026-11-27)
  - [Extra M8 trial runs](testing/agent-trial/extra-runs.md) — Haiku
    5.5 at high effort (ip4), the skill rounds after it (4q4).
    - [Haiku 5.5 at high effort (task ip4,
      2026-11-27)](testing/agent-trial/extra-runs.md#haiku-55-at-high-effort-task-ip4-2026-11-27)
    - [Haiku 5.5 high, skill rounds (task 4q4,
      2026-11-28)](testing/agent-trial/extra-runs.md#haiku-55-high-skill-rounds-task-4q4-2026-11-28)
