# Decided

Part of [Decisions](../decisions.md).

The settled decisions, grouped by area; the groups are not in
numeric order — the "By number" list in
[decisions.md](../decisions.md#by-number) is.

## Parts

Each part is its own file; open only the one you need.

- [Storage, transport and the join key](decided/storage-transport.md)
  — #3 graph storage, #4 Go eBPF library, #12 controller
  transport, #39 patched distribution rsync on the controller, #16
  trace-file segmentation, #26 cross-host join key, #43 a
  one-sided connection in a build's tail is pending, #73 deploy
  refuses, and ensure skips, hosts that share a machine-id, #77
  cloned hosts get a host identity from the controller, from the
  machine-id and the hostname, #78 iormesh handles no sudoers file;
  the SSH user has sudo without a password, #79 one directory,
  `IORMESH_HOME`, holds everything, #85 no trace is written to a
  drive that is 95% used, and iormeshctl says so.
- [Test workload and overhead budget](decided/workload-overhead.md)
  — #5 test workload scope, #25 tracer overhead and volume budget,
  #66 the held queue is bounded, #72 a run can leave the file
  family out, #74 a host that expand enrolls inherits its revealing
  project's family flags.
- [Using the controller](decided/controller-use.md) — #80 a server
  without a naming rule is named after the project that traces it,
  #81 an edge says why connections of it are unresolved, #82 a
  command works on eight hosts at once, #83 help comes in three
  sizes, #84 the terminal UI's keys are vi's, #87 the local site
  works by keys, and shows them, #88 the shells complete every
  command, #89 the terminal UI runs every command.
- [Sampling](decided/sampling.md) — #86 a busy session records
  plain reads and writes as exact sums past an event budget, and a
  merge stays bounded.
- [The local site on a large run](decided/site-scale.md) — #90 the
  site draws a bounded part of a run, and its conversations are a
  sample of the whole run. #93 shows apps first, then TCP ports.
  #94 lets a rule identify an untraced remote destination. #95 adds
  pane controls, full screen and relative line widths. #96 follows
  direct connections one hop at a time. #97 adds optional reverse
  DNS labels to the site and terminal UI. #98 enables them by default.
  #99 adds live updates and host actions.
  #100 shares the controller with the TUI and adds live workspaces.
  #101 adds browser command forms and vi navigation.
  #102 restores previous web settings and #103 groups unknown peers.
- [Code in languages other than Java](decided/code-stacks.md) — #91
  native stacks show the code of Go, Rust, C, C++, Python, Ruby and
  Bash programs.
- [Browsing the called code](decided/code-browser.md) — #92 the call
  tree behind each process's I/O, with the functions' source from the
  operator's own copy.
- [Runtime control, explorer and the Java
  agent](decided/runtime-java.md) — #19 runtime control, #11
  explorer form factor, #2 Java agent attach strategy, #6 Java
  stack source, #27 agent → tracer transport, #60 a session counts
  the agent's drops since the ring was last read empty, #61 a JDK's
  own plumbing stays unattributed, #62 an end numbers only a
  connection its ring holds whole, #104 opt-in identity rules and
  #105 the auth event and #106 signed project rules.
- [Repository layout, BPF C, release and
  Go](decided/layout-release.md) — #30 repository-root layout,
  #31 verifier-safe array indexes, #32 unsigned release archives,
  #33 invalid UTF-8 in NDJSON and the supported Go range, #38
  `iormeshctl keygen` makes the operator's key without a terminal,
  #40 an untagged build for tests, marked and kept apart, #50
  Linux 5.12 is the kernel floor, #75 the pinned generation set
  is Linux 7.3's.
- [Container ids, pre-session connections and calls, docs and
  agents](decided/tracing-docs-agents.md) — #34 the pod sandbox's
  container id, #35 connections open before the session, #36
  large docs as an index plus parts, #37 a smaller agent installs
  and uses iormesh, #41 a `-file` glob that matches only a last
  element says so, #42 `query -frames` names a Java stack's
  frames, #63 a call begun before tracing is no unpaired exit,
  #76 a restart code has its kernel name in `err`.
- [Redaction](decided/redaction.md) — #44 positional secrets are
  masked by per-program rules (under open #9 and #22).
- [Following local peers](decided/following.md), an index of its
  own — [#45](decided/following/local-peers.md) a session follows its
  targets' local peers; [#48](decided/following/process-class.md) the
  kernel gives each process its class, target or followed, and
  followed ones a budget; [#52](decided/following/promotion.md) a
  followed process that becomes a target takes its descendants
  along; [#53](decided/following/drain-switch.md) one kernel switch
  stops the followed processes at a session's end;
  [#54](decided/following/seeding.md) one seeding per round, beside
  the trace loop; [#55](decided/following/claims.md) a session
  follows nothing that another live session traces;
  [#56](decided/following/udp.md) a UDP peer is followed where a
  connect ties it.
  [#58](decided/following/handover.md) a following session hands a
  JVM's ring over to the session that targets it;
  [#59](decided/following/confined.md) root lets confined sessions
  follow, per server, through one root-owned file;
  [#65](decided/following/udp.md) the build joins a UDP flow's two
  ends that two sessions traced.
- [Which process a queued record belongs to](decided/process-order.md)
  — #46 no userspace fix for the records queued when a running
  process is taken on: the open bug, the rejected fixes and what the
  kernel has to provide; #47 the kernel stamps internal records with
  an exact process start, which #51 uses.
- [Taking on a running process exactly](decided/activation.md) — #51
  the kernel activates a process it is given only if its start passes
  a bound, behind an activation record, where the session and the
  correlator switch the pid; no undo after a failed take-on; safe
  target hints and pending entries.
- [A tracer in a time namespace](decided/time-namespace.md) — #68
  the tracer converts `/proc` start times and its boot clock to the
  kernel's raw one by the boottime offset of the namespace its clocks
  are in, which its `timens_offsets` file shows only if its children's
  namespace is the same; the limits kept (monotonic offsets,
  sub-tick boottime offsets).
- [Targets the session did not see](decided/lost-records.md) — #57 a
  PID or port session's end runs the activation pass, a mark and a
  check of the maps first, so a target's descendant whose fork record
  was lost keeps it going; only exact records keep a session open;
  unknown processes are named and counted. #64 a session counts the
  kernel's skipped runs per program and names them in its summary and as
  `args.program` of its `skipped_runs` drops, with what can be missing.
  #67 the recursion guard that skips them is one per CPU for the whole
  host, shared by every session and held by kprobe and classic
  tracepoint programs and `bpf()` map calls; the dispatchers stay
  behind it.
- [The TCP state program outside the shared
  guard](decided/tcp-state-raw.md) — #71 `handle_inet_sock_set_state`
  is a raw tracepoint program, so a state change in softirq on top of
  a guard holder is recorded; what its runs can now interleave with
  and why that is safe; what its skipped runs mean now; the exec, exit
  and host-mode fork programs stay classic; on a kernel that preempts
  tracepoint runs (7.3) it loses more than the classic form once every
  CPU is busy, and a preemption fence does not help (task 8v4).
- [Rows of a peer lookup](decided/peer-lookup.md) — #49 a socket
  listed twice in a TCP table is one socket, if its rows are equal
  and have an inode; all others with the same ends stay ambiguous.
  Amended: a row one read leaves out never makes a lookup name a
  process; a listener needs a second read, and a read that
  contradicts itself is read again once.
