# Decisions

Every design decision iormesh has taken, numbered, each with its
reasons. A decision is recorded here first — in the part for its
group below, and in the "By number" list — and the topic docs
([architecture](architecture.md), [trace scope](trace-scope.md),
[output contract](output-contract.md), [build](build.md),
[testing](testing.md), …) narrate it, and
[milestones.md](milestones.md) says where it was built. A new
decision takes the next free number.

Numbers are stable ids — references in the docs, the code and the
tests keep working — so the groups below are not in numeric
order; "By number" at the end is. Four groups: decided, open (grouped by the milestone they
were raised for, each with a default so work was never stalled on
a missing answer; those milestones are accepted on the defaults,
which stand until the owner decides otherwise), provisional
(settled under the 2026-11-20 sequencing relaxation, each naming
what the owner must confirm and what would overturn it), and
deferred.

## Parts

This file is the index: each part below is its own file. Read the summaries,
then open only the part you need.

- [Decided](decisions/decided.md) — settled decisions; an index of its
  own, by area.
  - [Storage, transport and the join
    key](decisions/decided/storage-transport.md) — #3, #4, #12, #39,
    #16, #26, #43, #73, #77, #78, #79, #85.
  - [Test workload and overhead
    budget](decisions/decided/workload-overhead.md) — #5, #25, #66,
    #72, #74.
  - [Using the controller](decisions/decided/controller-use.md) — #80,
    #81, #82, #83, #84, #87, #88, #89.
  - [Sampling](decisions/decided/sampling.md) — #86.
  - [The local site on a large
    run](decisions/decided/site-scale.md) — #90, #93–#103.
  - [Code in languages other than
    Java](decisions/decided/code-stacks.md) — #91.
  - [Browsing the called code](decisions/decided/code-browser.md) — #92.
  - [Runtime control, explorer and the Java
    agent](decisions/decided/runtime-java.md) — #19, #11, #2, #6, #27,
    #60, #61, #62, #69, #70, #104–#106.
  - [Repository layout, BPF C, release and
    Go](decisions/decided/layout-release.md) — #30–#33, #38, #40,
    #50, #75.
  - [Container ids, pre-session connections and calls, docs and
    agents](decisions/decided/tracing-docs-agents.md) — #34–#37,
    #41, #42, #63, #76.
  - [Redaction](decisions/decided/redaction.md) — #44.
  - [Following local peers](decisions/decided/following.md) — #45,
    #48, #52, #53, #54, #55, #56, #58, #59, #65; an index of its own.
  - [Which process a queued record belongs
    to](decisions/decided/process-order.md) — #46, #47.
  - [Rows of a peer lookup](decisions/decided/peer-lookup.md) — #49.
  - [Taking on a running process
    exactly](decisions/decided/activation.md) — #51.
  - [A tracer in a time
    namespace](decisions/decided/time-namespace.md) — #68.
  - [Targets the session did not
    see](decisions/decided/lost-records.md) — #57.
  - [Skipped programs named in a session](decisions/decided/lost-records.md)
    — #64, #67.
  - [The TCP state program outside the shared
    guard](decisions/decided/tcp-state-raw.md) — #71.
- [Open — built on the default](decisions/open.md) — open questions raised for
  M2, M3 and M4, each with the default built.
  - [Open — raised for M2 (built on the
    default)](decisions/open.md#open--raised-for-m2-built-on-the-default)
  - [Open — raised for M3 (built on the
    default)](decisions/open.md#open--raised-for-m3-built-on-the-default)
  - [Open — raised for M4 (built on the
    default)](decisions/open.md#open--raised-for-m4-built-on-the-default)
- [Provisional — M7 (2026-11-20)](decisions/provisional-m7.md) — the Kubernetes
  decisions settled provisionally.
- [Deferred — not in v1](decisions/deferred.md) — what v1 leaves out.

## By number

Every decision, in numeric order, with the part that holds it. The
next free number is #107.

- **#1** [Remote bootstrapping and sudo scope](decisions/open.md) — open,
  amended by #78 and #79
- **#2** [Java agent attach
  strategy](decisions/decided/runtime-java.md) — decided
- **#3** [Graph storage](decisions/decided/storage-transport.md) — decided
- **#4** [Go eBPF library](decisions/decided/storage-transport.md) —
  decided
- **#5** [Test workload scope](decisions/decided/workload-overhead.md) —
  decided
- **#6** [Java stack source](decisions/decided/runtime-java.md) — decided
- **#7** [Event families, default-on vs opt-in](decisions/open.md) — open
- **#8** [Hostname & TLS visibility](decisions/open.md) — open
- **#9** [Capture policy for argv and env](decisions/open.md) — open
- **#10** [Java exception events](decisions/deferred.md) — deferred
- **#11** [Explorer form factor](decisions/decided/runtime-java.md) —
  decided
- **#12** [Controller transport](decisions/decided/storage-transport.md) —
  decided
- **#13** [K8s privilege profile](decisions/provisional-m7.md) — provisional
- **#14** [K8s Java attach](decisions/provisional-m7.md) — provisional
- **#15** [Route-map source of truth](decisions/provisional-m7.md) —
  provisional
- **#16** [Trace-file
  segmentation](decisions/decided/storage-transport.md) — decided
- **#17** [Disk-watchdog semantics](decisions/open.md) — open,
  its percentage amended by #85
- **#18** [K8s debug-container config in
  iormeshctl](decisions/provisional-m7.md) — provisional
- **#19** [Runtime control](decisions/decided/runtime-java.md) — decided
- **#20** [OTEL integration mode](decisions/open.md) — open
- **#21** [Project semantics](decisions/open.md) — open
- **#22** [HTTP capture mechanics](decisions/open.md) — open
- **#23** [Target-pattern mechanics](decisions/open.md) — open
- **#24** [Service-interaction database](decisions/open.md) — open
- **#25** [Tracer overhead and volume
  budget](decisions/decided/workload-overhead.md) — decided
- **#26** [Cross-host join key](decisions/decided/storage-transport.md) —
  decided
- **#27** [Agent → tracer transport](decisions/decided/runtime-java.md) —
  decided
- **#28** [Signature scheme](decisions/open.md) — open
- **#29** [JDK version support](decisions/open.md) — open
- **#30** [Repository-root layout](decisions/decided/layout-release.md) —
  decided
- **#31** [Verifier-safe array indexes in the BPF
  C](decisions/decided/layout-release.md) — decided
- **#32** [Unsigned release archives; operators
  sign](decisions/decided/layout-release.md) — decided
- **#33** [Invalid UTF-8 in NDJSON, and the supported Go
  range](decisions/decided/layout-release.md) — decided
- **#34** [The pod sandbox's container id is shown
  bare](decisions/decided/tracing-docs-agents.md) — decided
- **#35** [Connections open before the session are
  seeded](decisions/decided/tracing-docs-agents.md) — decided
- **#36** [Large docs are an index plus a folder of
  parts](decisions/decided/tracing-docs-agents.md) — decided
- **#37** [A smaller agent installs and uses iormesh from the docs
  and a skill](decisions/decided/tracing-docs-agents.md) — decided
- **#38** [`iormeshctl keygen` makes the operator's key without a
  terminal](decisions/decided/layout-release.md) — decided
- **#39** [Patched distribution rsync on the
  controller](decisions/decided/storage-transport.md) — decided
- **#40** [An untagged build for tests, marked and kept
  apart](decisions/decided/layout-release.md) — decided
- **#41** [A `-file` glob that matches only a last element says
  so](decisions/decided/tracing-docs-agents.md) — decided
- **#42** [`query -frames` names a Java stack's
  frames](decisions/decided/tracing-docs-agents.md) — decided
- **#43** [A one-sided connection in a build's tail is pending, not
  unresolved](decisions/decided/storage-transport.md) — decided
- **#44** [Positional secrets: per-program
  rules](decisions/decided/redaction.md) — decided
- **#45** [A session follows its targets' local
  peers](decisions/decided/following/local-peers.md) — decided
- **#46** [No userspace fix for records queued at an
  adoption](decisions/decided/process-order.md) — decided
- **#47** [The kernel stamps internal records with an exact process
  start](decisions/decided/process-order.md) — decided
- **#48** [The kernel gives each process its
  class](decisions/decided/following/process-class.md) — decided
- **#49** [A socket listed twice is one
  socket](decisions/decided/peer-lookup.md) — decided
- **#50** [Linux 5.12 is iormesh's kernel
  floor](decisions/decided/layout-release.md) — decided
- **#51** [The kernel activates a process it is given, behind a
  record](decisions/decided/activation.md) — decided
- **#52** [A followed process that becomes a target takes its
  descendants along](decisions/decided/following/promotion.md) —
  decided
- **#53** [One kernel switch stops the followed processes at a
  session's end](decisions/decided/following/drain-switch.md) —
  decided
- **#54** [One seeding per round, beside the trace
  loop](decisions/decided/following/seeding.md) — decided
- **#55** [A session follows nothing that another live session
  traces](decisions/decided/following/claims.md) — decided
- **#56** [A UDP peer is followed where a connect ties
  it](decisions/decided/following/udp.md) — decided
- **#57** [A session's end looks for the targets it did not
  see](decisions/decided/lost-records.md) — decided
- **#58** [A following session hands a JVM's ring over to the session
  that targets it](decisions/decided/following/handover.md) — decided
- **#59** [Root lets confined sessions follow local peers, per server,
  through one root-owned file](decisions/decided/following/confined.md)
  — decided
- **#60** [A session counts the agent's drops since the ring was last
  read empty](decisions/decided/runtime-java.md) — decided
- **#61** [A JDK's own plumbing stays unattributed; `FileInputStream`'s
  `length` is hooked](decisions/decided/runtime-java.md) — decided
- **#62** [An end numbers only a connection its ring holds
  whole](decisions/decided/runtime-java.md) — decided
- **#63** [A call begun before tracing is no unpaired
  exit](decisions/decided/tracing-docs-agents.md) — decided
- **#64** [A session names the programs the kernel
  skipped](decisions/decided/lost-records.md) — decided
- **#65** [A UDP flow's two ends in two sessions are one flow in the
  build](decisions/decided/following/udp.md) — decided
- **#66** [The held queue is
  bounded](decisions/decided/workload-overhead.md) — decided
- **#67** [Sessions share the kernel's recursion guard, and it
  stays](decisions/decided/lost-records.md) — decided
- **#68** [A tracer in a time namespace reads the boot clock as the
  kernel does](decisions/decided/time-namespace.md) — decided
- **#69** [Size queries and `available()` are
  hooked](decisions/decided/runtime-java.md) — decided
- **#70** [HTTP records carry a per-connection id; it numbers
  connections open before the
  session](decisions/decided/runtime-java.md) — decided
- **#71** [The TCP state program is a raw tracepoint program; exec,
  exit and fork stay classic](decisions/decided/tcp-state-raw.md) —
  decided
- **#72** [A run can leave the file family
  out](decisions/decided/workload-overhead.md) — decided
- **#73** [Deploy refuses, and ensure skips, hosts that share a
  machine-id](decisions/decided/storage-transport.md) — decided,
  amended by #77
- **#74** [A host that expand enrolls inherits its revealing
  project's family flags](decisions/decided/workload-overhead.md) —
  decided
- **#75** [The pinned generation set is Linux
  7.3's](decisions/decided/layout-release.md) — decided
- **#76** [A restart code has its kernel name in
  `err`](decisions/decided/tracing-docs-agents.md) — decided
- **#77** [Cloned hosts get a host identity from the controller,
  from the machine-id and the
  hostname](decisions/decided/storage-transport.md) — decided
- **#78** [iormesh handles no sudoers file; the SSH user has sudo
  without a password](decisions/decided/storage-transport.md) —
  decided, amended by #79
- **#79** [One directory, `IORMESH_HOME`, holds
  everything](decisions/decided/storage-transport.md) — decided
- **#80** [A server without a naming rule is named after the project
  that traces it](decisions/decided/controller-use.md) — decided,
  amended by #93
- **#81** [An edge says why connections of it are
  unresolved](decisions/decided/controller-use.md) — decided
- **#82** [A command works on eight hosts at
  once](decisions/decided/controller-use.md) — decided
- **#83** [Help comes in three
  sizes](decisions/decided/controller-use.md) — decided
- **#84** [The terminal UI's keys are
  vi's](decisions/decided/controller-use.md) — decided
- **#85** [No trace is written to a drive that is 95% used, and
  iormeshctl says so](decisions/decided/storage-transport.md) — decided
- **#86** [A busy session records plain reads and writes as exact
  sums past an event budget, and a merge stays
  bounded](decisions/decided/sampling.md) — decided
- **#87** [The local site works by keys, and shows
  them](decisions/decided/controller-use.md) — decided
- **#88** [The shells complete every
  command](decisions/decided/controller-use.md) — decided
- **#89** [The terminal UI runs every
  command](decisions/decided/controller-use.md) — decided
- **#90** [The local site draws a bounded part of a run, and its
  conversations are a sample of the whole
  run](decisions/decided/site-scale.md) — decided
- **#91** [Native stacks show the code of Go, Rust, C, C++, Python,
  Ruby and Bash programs](decisions/decided/code-stacks.md) — decided
- **#92** [The build has the call tree behind each process's I/O, and
  shows the functions' source from the operator's own
  copy](decisions/decided/code-browser.md) — decided
- **#93** [The local mesh opens on apps and unfolds by TCP
  port](decisions/decided/site-scale.md) — decided
- **#94** [A naming rule can label an untraced remote destination
  in the app view](decisions/decided/site-scale.md) — decided
- **#95** [Make room for a view and scale lines by connection
  count](decisions/decided/site-scale.md) — decided
- **#96** [Walk the mesh one hop at a time](decisions/decided/site-scale.md)
  — decided
- **#97** [Optional reverse DNS labels for both interactive
  views](decisions/decided/site-scale.md) — decided, amended by #98
- **#98** [Look up peer names by
  default](decisions/decided/site-scale.md) — decided
- **#99** [A live browser view runs on the
  controller](decisions/decided/site-scale.md) — decided
- **#100** [One live controller for terminal and
  browser](decisions/decided/site-scale.md) — decided
- **#101** [Browser command forms and vi
  navigation](decisions/decided/site-scale.md) — decided
- **#102** [Escape retraces web views and local
  settings](decisions/decided/site-scale.md) — decided
- **#103** [Show busy unknown peers in the app
  mesh](decisions/decided/site-scale.md) — decided
- **#104** [Opt-in caller identity at application
  boundaries](decisions/decided/runtime-java.md) — decided
- **#105** [Append auth evidence to trace
  v1](decisions/decided/runtime-java.md) — decided
- **#106** [Sign project rules](decisions/decided/runtime-java.md) — decided
