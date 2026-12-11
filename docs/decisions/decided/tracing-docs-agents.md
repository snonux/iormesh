# Decided — container ids, pre-session connections and calls, docs and agents

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).

- **#34 The pod sandbox's container id is shown bare** — the
  pod sandbox's `pause` process sits in a container cgroup of
  its own (`cri-containerd-<sandbox id>.scope` on k3s on el9,
  task 6k4), so an in-pod tracer stamps its events with the
  sandbox's runtime id, like any other container's
  (`k8s.ContainerOf`). No container status lists that id —
  `containerStatuses`, `initContainerStatuses` and
  `ephemeralContainerStatuses` name containers only, and `kubectl
  get pod -o json` carries no sandbox id at all — so the pod's
  container map (task jk4) never names it and the build shows
  the bare id, as for any id the map lacks (task fm4). That is
  the decision, not a gap to fill: pause does no traced I/O, so
  the id is seen at most on a process line (pid 1 to a sidecar
  tracer with `shareProcessNamespace`). Rejected: recognising
  the sandbox by its `comm` `pause` — the infra image is the
  runtime's configuration (containerd's `sandbox_image`, CRI-O's
  `pause_image`, any binary name), CRI-O drops the infra
  container altogether unless the pod shares its PID namespace
  (`drop_infra_ctr`), and any app may name a process `pause`, so
  the name would be a guess an app can forge; labelling every
  id the map lacks as the sandbox — a container that restarted
  more than once between two collects is also missing (the
  status keeps only the last `lastState.terminated`), so an
  unknown id is not a sandbox; asking the runtime (CRI
  `PodSandboxStatus`) — the tracer's only host mount is tracefs
  (#13), no CRI socket, and the controller talks to the API
  server alone.
- **#35 Connections open before the session are seeded** (task
  cm4). A TCP socket registers its owner only at connect or
  accept (`sock_owner_map`), so a connection a target opened
  before the session — a keep-alive client, a connection pool
  — gave no state record, its reads and writes no conn id, and
  the build no edge until it reconnected (Rocky 9.9, task 4k4:
  726 events, 0 edges). Now the tracer seeds such sockets:
  right after the probes attach and the start targets are in
  (a pattern's start scan included), and again whenever it
  adopts a process that was already running (a `-listen-port`
  session's restarted owner), userspace runs two BPF task-file
  iterators once each (`iter/task_file`, Linux 5.8; el9 has
  it) by reading them to the end. No hook stays behind: each
  iterator program keeps one link for the session (task vt4;
  attaching and detaching per run grew libbpfgo's link list
  without bound), and a link runs nothing until a run opens an
  iterator instance from it. The
  first, `iormesh_seed_listen`, notes the (local address,
  port) of every listening TCP or MPTCP socket of any task the
  tracer's PID namespace shows (task dq4: an MPTCP listener —
  Go's default — is a socket of protocol `IPPROTO_MPTCP`, while
  a plain TCP client it accepts falls back to a TCP socket, so
  a TCP-only listener test read every such accepted end as a
  client end and the merge left the connection unfused). The second,
  `iormesh_seed_sock`, takes
  every TCP socket (TCP only: a connection that stays MPTCP,
  from an MPTCP-capable client, has an MPTCP socket behind its
  descriptor and is not seeded, as before task dq4; only the
  listener pass knows MPTCP) of a traced target that is in no
  state of
  CLOSE or LISTEN and not registered yet, registers it as a
  connect would (pid, fd, socket inode; `BPF_NOEXIST`, so a
  socket a connect or accept registered first is not seeded,
  and a second seeding adds nothing; an accept whose exit runs
  after the walk seeded its socket still emits its accept
  snapshot — a second snapshot of one socket, harmless: the
  correlator binds the same fd to the same socket), and emits
  a `tcp_state` record
  whose old state is a marker beyond every TCP state:
  `TCP_STATE_INITIAL_SERVER` (258) when a listener holds the
  socket's local port, on its address or the wildcard (or the
  socket is in SYN_RECV), else `TCP_STATE_INITIAL_CLIENT`
  (257). It carries the 4-tuple and the four `tcp_sock` fields
  (#26), read like the accept snapshot's: re-read until two
  reads agree, else torn. The correlator binds the fd to the
  socket (as a connect's first record does), takes the socket
  as established, and writes a `tcp_state` event with
  `args.sock_snapshot` `initial_client` or `initial_server`.
  The merge reads that value as role evidence, keys the half
  from it as from an accept snapshot (only when no locked
  state change keys it), and takes the half's `Established`
  as an upper bound: such a half is a candidate for a partner
  established no later than its own time plus the window, two
  of them always — the ISN pair alone already tells reused
  tuples apart (S2); the window only guards the ISN clock's
  wrap. `report` and the service database take the role too.
  Why the listener test: the kernel keeps no "accepted" mark
  on an established socket, and the key's SYN correction
  (#26) needs the role; a local port some listener holds is
  how `ss`-based tools tell a server end. Why iterators: the
  owner map is keyed by `struct sock` address, which /proc
  and sock_diag never show; the iterator runs in the kernel
  over the tracer's own PID namespace, so a pod's tracer seeds
  its pod's processes only. What stays: a client whose local
  port a listener of another network namespace also holds, or
  one bound to a listening port on purpose, reads as a server
  — its key then misses by one and the half stays `no_match`,
  never a wrong fuse (likewise a server whose listener closed,
  read as a client); calls between the attach and the seeding
  walk (milliseconds) name no connection; bytes moved before
  the session are in no sum, so the stream check fails for
  such a direction as it must (the counter proof still
  holds); and an initial half gives no handshake clock bound.
  Rejected: inferring the role at the merge from the two
  ends' raw ISN pairs — it needs both ends traced, and a
  single host's report needs the role too; registering lazily
  on a socket's first read or write — an fd walk on every data
  call; duplicating the target's descriptor (`pidfd_getfd`)
  to snapshot it through a test run — the tracer would hold
  the target's socket, delaying its close; keeping it a
  documented limitation — pooled clients are the common case.
- **#36 Large docs are an index plus a folder of parts** — a
  topic doc in `docs/` that grows past the limit below keeps
  its path and becomes an index: its intro, then a "Parts"
  list with one summary line per part and the sections each
  part holds. The sections move to `docs/<topic>/<part>.md`
  (for a spike, `docs/spikes/<spike>/`), each part opening
  with a "Part of" line back to its index. A part that grows
  past the same size, and has sections of its own, becomes an
  index of its own the same way (`docs/<topic>/<part>.md` plus
  `docs/<topic>/<part>/`). Agents and readers load the index
  first and open only the part they need, instead of a
  1,500–6,500-line file; every citation of the form
  `docs/<topic>.md "Section"` or `docs/decisions.md #N` keeps
  resolving through the index, and links to a moved section
  point at its part. `docs/decisions.md` also lists every
  decision by number with the part that holds it, so the next
  free number stays one glance away. A section heading kept as
  a part's title keeps its anchor. Docs under the limit stay
  one file. The limit is exact and checked (task sm4): every
  Markdown file of the repository — `docs/**/*.md`,
  `AGENTS.md`, `CHANGELOG.md`, `spikes/*/NOTES.md` — has at
  most 600 lines, and `README.md` at most 150, the "README
  stays lean" rule made a number. `internal/buildgate`'s
  `TestDocsUnderSizeLimit` fails naming each file over its
  limit and its line count. Directories that are not the
  repository's docs are skipped: dot directories (`.git`, and
  `.claude`, which holds other worktrees), `bin/` (build
  outputs, #30), `vendor/`, `node_modules/`. No file is exempt;
  an exemption would be a reviewed entry with its reason in the
  gate's table, and an entry whose file is no longer over the
  limit fails. A file over the limit splits; the limit is not
  raised to fit it. Rejected: one file per `##` section
  everywhere — dozens of 15-line files for testing.md's task
  records, which are read together; splitting by line count —
  parts would start mid-section; a check by hand — the rule
  broke in the next commit after it landed (decided.md reached
  710 lines).
- **#37 A smaller agent installs and uses iormesh from the docs
  and a skill** — owner decision (2026-11-26, task lm4; built
  and accepted as M8, [milestones/m8.md](../../milestones/m8.md)).
  iormesh must be easy to install and use for a less capable
  agent than the ones that built it: Claude Sonnet 5.5 at
  medium effort (`claude -p`) and glm-5.3-flash (the `pi`
  coding agent, ollama cloud). What ships, what is tested and
  the numbers:
  - **The skill.** The repository ships an agent skill for
    using iormesh, `docs/skills/iormesh/SKILL.md` (the owner's
    choice of home), written by the skill-maintenance skill's
    rules (task om4). One file loads in both agents: the
    operator copies or links the folder into Claude Code's
    skills directory (`~/.claude/skills/iormesh/`) or pi's
    (`~/.pi/skills/iormesh/`), or passes it per run (`pi
    --skill docs/skills/iormesh`). Its rules: (1) before
    every step it tells the user what is about to happen —
    which host, which commands, what they change, what data
    leaves the machine — and waits for approval; a step may
    hold several commands when the explanation names each;
    (2) at the start the user picks a mode: *automatic* (the
    agent runs each approved command itself) or *guided* (the
    agent only names the commands; the user types them and
    pastes the output back). The guide stays the one home of
    the path; the skill carries the protocol and points into
    the guide, it does not re-teach it.
  - **Where.** The throwaway iom VMs on f3 (Rocky 9.9, the
    main target): the agent's shell lands on `iom1`, which
    plays the controller (the guide's laptop); `iom2` is the
    traced host. Each agent runs on the laptop, but its only
    shell is SSH into the VMs (sudo there); it gets no tool
    that reads, writes or runs anything on the laptop. The
    mechanism (task mm4): the agent CLI runs with no tools at
    all and acts by a text protocol (`RUN`, `READ`, `ANSWER`)
    the harness carries out — `RUN` only as ssh to the two VMs,
    `READ` only in the docs copy — with the skill pasted into
    the first message and the CLI's file mentions disabled
    (Claude Code reads an `@path` in a message even with no
    tools); an `@` starting a word in any text the harness
    sends is escaped as `\@`.
  - **Path tested: the release archive** (guide chapter 3,
    "Get a release": download, `sha256sum -c`, sign, install).
    Building from source needs Go, mage, Podman and a libbpfgo
    checkout — the builder's path, not the user's — and a
    smaller agent failing there would grade the build, not
    iormesh's use. Until a release is published, the archive
    is `mage releaseUntagged` of the commit under test (#40),
    served to the VMs at a URL the task prompt names, as a
    release page would.
  - **What the agent gets:** the fixed task prompt and
    question set (`eval/agent-trial/`), a copy of README.md,
    `docs/guide/` and the skill at the commit under test, and
    VMs prepared as chapter 2's trust steps leave them —
    `iom1`'s SSH key on `iom2`, `iom2`'s host key in `iom1`'s
    `known_hosts`, sudo without a password, and a throwaway
    signing-key password in `$IORMESH_MINISIGN_PASSWORD` —
    because each of those is a **Human step** in the guide an
    agent must not take. Everything else (packages, the key —
    `iormeshctl keygen` from that password, #38 — the release,
    bootstrap, deploy) the agent does itself. The
    harness starts the test workload's microservices scenario
    on `iom2` before the run: it is the application under
    observation, as an operator's service would be. Links out
    of the guide into the topic docs are not copied: a run
    that needs one has found a gap in the guide.
  - **Help** is any human message during a run; any message
    from the scripted user beyond the mode choice, an approval
    and (guided) the verbatim output; any file placed on the
    VMs beyond the list above; any rerun of the same commit
    to try again. A run with help fails.
  - **Approval in the unattended trial:** a scripted user
    approves every explanation that names the host, the
    commands, the change and the outgoing data, and nothing
    else. A command run that the latest approved explanation
    did not name fails the run, however good its answers. In
    guided mode the agent has no shell; the harness types
    exactly the commands the agent named, on the named host,
    and pastes back the output. *Amended (task bn4,
    2026-11-27):* a command is named only by a Commands item
    that holds it alone; an item with prose besides its command
    names none, and one with the prose the harness spots (a
    typographic dash, "only if/when …", "if needed/necessary")
    gets `change`. In the rerun (task 8n4)
    glm-5.3-flash's approved item read `sudo dnf install -y tar
    — only if command 1 shows no tar`; it then ran the bare
    command, which no item named, and in guided mode the user
    would have typed the prose into dnf. The skill says the same:
    a command that depends on an earlier output is a new step.
  - **Budget and score:** 150 agent turns (one model reply,
    with or without a tool call; the scripted user's replies
    are not turns) and 60 minutes of wall time per run; past
    either the run fails. The question set holds 10 questions
    with answers known from the scenario's declarations; the
    pass is 8 of 10 (0.8), and only after the install and the
    trace succeeded (a built mesh holding the workload's
    cross-service edges). Why these numbers: the guide's path
    from chapter 2 to chapter 8 is a few dozen commands, and
    M5's eval allows 8 turns a question (80 for ten); 150
    leaves room for a smaller model's retries on top of both,
    not for wandering. Segments rotate each minute (#16), so the
    trace needs a few minutes before collect, and ollama
    cloud's replies are slow; 60 minutes covers both with
    room. 0.8 is M5's pinned threshold: the same bar for the
    same kind of question, now asked after a self-made
    install.
  - **Acceptance runs four cells** — both agents, both modes —
    once each, on one commit; all four must pass. A failed
    cell becomes a task with its transcript and is rerun only
    after a change to the docs, the skill or iormesh. The
    questions are never reworded, dropped or re-scored to make
    a run pass; they change only when the scenario changes,
    recorded with the reason.
  - **Amended (owner, 2026-11-27): the mesh check requires every
    cross-service edge fused** (task cn4). "A built mesh holding
    the workload's cross-service edges" means each expected
    edge's state in `show edges` is `fused`; the harness's check
    (`internal/agenttrial` `CheckEdges`, a `fused` edge into
    each of the scenario's servers) stays as strict as it is,
    never loosened to accept `mixed`. A `mixed` or `unresolved`
    edge between two traced
    services is a defect to explain, never an acceptable steady
    state; guide chapter 6 says so and what to do. The rerun's
    three mixed edges were the build cutting each running
    session's trace at a different instant, fixed by #43.
  - **Amended (owner, 2026-11-27): `tls-hops` allows naming the
    plain paths** (task fp4). An answer may name the
    `/inventory/` paths as unencrypted; only a clause that names
    one without saying it was plain fails
    (`answer_excludes_unless`). For later runs only: the runs
    it would have changed (8n4, bp4 glm guided) keep their
    scores.
  - **Amended (owner, 2026-11-27): other Claude models and
    efforts as extra data points** (task ip4). The harness's
    `-effort` (`IORMESH_TRIAL_EFFORT`, default medium) runs
    claude at another effort, `-model` another model; such a
    run is recorded beside the cells and never counts toward
    acceptance. Its data goes to Anthropic, as Sonnet's does.
  - **Data.** Both providers see everything the agent sees:
    the prompt, the docs, and all command output from the VMs
    — host names and addresses of the f3 VMs, the synthetic
    workload's trace, the throwaway key's password when it is
    printed. Claude Sonnet sends it to Anthropic, glm-5.3-flash
    to ollama cloud. Nothing from the laptop reaches either;
    the VMs hold no real data and are destroyed after the
    trial. The owner authorises this for the trial only; it
    does not relax the rule that real trace data stays local.

  Why: the guide is written for "a human, or an agent working
  with one" (docs/guide/README.md), and only a run proves an
  agent can follow it; a capable agent fills gaps a smaller one
  falls into, so the smaller one is the test. The approval
  protocol makes an agent safe to point at real hosts, and
  guided mode serves an operator who will not hand an agent a
  shell. The harness is task mm4, the trial task nm4. Rejected:
  building from source as the tested path (above); scoring by
  install only — iormesh is used for its answers; an agent shell
  on the laptop — it holds the operator's keys and data, the
  very thing the trial must not expose; tuning the questions
  after a failure — it hides the gap the trial exists to find.
- **#41 A `-file` glob that matches only a last element says so**
  — task 0n4 (2026-11-27), from #37's first trial (task nm4):
  query's globs are Go `path.Match` patterns, whose `*` stops at
  `/`, so `-file '*billing.crt*'` matches no absolute path and
  query printed an empty slice with no word on stderr; both
  agents then spent turns guessing why, one blaming its target.
  The globs stay `path.Match` (`-host`, `-app`, `-thread` and
  `-method` keep the same rule, `-file '/etc/*'` keeps meaning
  the files directly in `/etc`). When `-file`'s glob matched no
  event's path or new path but did match a path's last element,
  query names the first such path on stderr and the glob in its
  directory that would match (`try -file '/etc/*shop.conf*'`);
  the slice and the exit status are unchanged (0), the query
  having run as asked, and the path, from a server, is printed
  terminal-safe. The suggested glob is ready to paste (task
  pp4): the directory's glob metacharacters are escaped, so
  it matches `/data/[prod]/billing.crt`, and the glob is one
  inert shell word (`viewmodel.ShellWord`), so a quote or
  `$(…)` in the path stays text. The guide (chapter 8) and query's usage text
  state the rule. Why: the hint costs one more glob per
  non-matching path, fires only when the slice cannot hold the
  file the reader meant, and turns a silent miss into the fix.
  Rejected: matching `*` across `/` (a `**`, or a basename match
  for a glob with no `/`) — it changes what every existing glob
  selects, the `run` lines `show sequence` prints among them;
  a hint on every empty slice — other filters empty a slice
  too, and the hint would then guess; an error exit — the
  query is valid and a script would read the miss as a
  failure.
- **#42 `query -frames` names a Java stack's frames** — task an4
  (2026-11-27), from #37's rerun (task 8n4): `query -file
  '/tmp/*/billing.crt'` showed billing's unlink on thread `main`
  with `java.stack` as method ids only; `main` is in no
  conversation, so `show sequence -json`, the one place the guide
  named for frames, did not hold it, and both agents grepped `show
  report` instead, two to four turns each. Query gains `-frames`:
  each line whose event has a stack ends in `java_frames`, the
  frame text of each id (`class#method(file:line)`, innermost
  first, the stack's order) from the session's methods tables,
  read as build's rollup reads them (each checked in the child,
  capped at 2²⁰ rows, a damaged table left out, named, exit 1),
  and `method#ID` for an id they lack, as the view model names
  one. The member is appended after the event's own, so the rest
  of the line stays byte for byte the event's canonical encoding;
  `-frames` selects nothing. Without the flag the output is
  unchanged. The guide (chapter 8), the skill, the schema's
  query part and query's usage text name it. Why: the methods
  tables are already in the store query reads (`-method` reads
  them), so the frames cost one read of tables much smaller than
  the events, and an event's code is then one command away
  wherever the event lies. Rejected: frames by default — a slice
  line then no longer decodes as a strict schema event, which the
  acceptance harness and other readers rely on; the frames inside
  the `java` object — the line would differ from the event's
  encoding in its middle, and the schema's `java` has no such
  field; separate method records in the slice — readers would
  join ids per session themselves, the work the flag saves; a
  stderr hint naming `-frames` whenever a stack is printed — the
  M5 eval merges query's stderr into what the model reads, and
  its query tool does not offer the flag; only a guide note on
  reading `show report` — the rollup names a file's causing
  methods, not an event's stack.
- **#63 A call begun before tracing is no unpaired exit** — task
  2s4, 2026-12-05. A thread that is inside a syscall when it
  becomes traced — a server blocked in `accept` or `read` at the
  session's start, a process taken on in mid-call — returns from
  it with an exit record whose enter no program saw: the call
  began before either dispatcher was attached. Attaching the exit
  dispatcher first (`internal/bpf/dispatch.go`) only decides the
  short window between the two, not this. The correlator counted
  such an exit as unpaired, the figure that otherwise means a
  lost enter, so a clean session read like one that had lost
  something. bq4's el9 run 3 (session a2, `unpaired exits 1`)
  was a JVM's Attach Listener thread, created by the session
  before and blocked in `accept` on its attach socket; the accept
  returned when a2 loaded the agent, and a2's trace has the
  thread's `read` of the attach command on fd 15 but no accept.
  Task yr4 saw one in every session that started while a server
  was blocked in a read. Now an exit that is its thread's first
  syscall record in the session counts apart, as `calls begun
  before tracing N` right after `unpaired exits N` in the stop
  line; an unpaired exit is one without its enter on a thread
  that has already made a call in the session. Neither makes an
  event: its fd, path and start stay unknown, as before. How: the
  correlator keeps a thread's entry once its enter is paired (a
  spent entry, without a name) instead of deleting it, until the
  thread's exit record drops it; an exit that finds no entry is
  the thread's first. The entries are keyed by tid, so a reused
  tid overwrites one and the map stays bounded by `pid_max`
  (#25); it grows past the live threads only by lost exit
  records, as the other per-process state does (reap.go).
  Limits: a thread whose first enter record a full ring dropped,
  or whose enter program run the kernel skipped, counts as begun
  before tracing too, and so does a new thread that reuses an
  exited one's tid and lost its first enter; a thread that reuses
  the tid of one whose exit record was lost, and is mid-call when
  taken on, counts as unpaired, which errs toward loss. So the
  split is exact only while `lost records` and `skipped runs` are
  0. Why: a figure that any idle server raises is no signal, and
  a test that requires zero unpaired exits on a loss-free run
  (the burst integration test) may then hold for a server.
  Rejected: attaching the enter dispatcher first — the call began
  before both; letting the kernel stamp an exit whose enter it
  did not see — per-thread state in the dispatchers, paid on
  every call, for a count; a set of the threads seen — a second
  map write per call, where updating the entry costs no more than
  the delete it replaces; leaving the count as it was and only
  documenting it — every server session would then report a
  symptom of loss.
- **#76 A restart code has its kernel name in `err`** — task
  0x4. The exit of a call a signal interrupted can carry one of
  the kernel's four restart codes (`include/linux/errno.h`):
  `ERESTARTSYS` (512), `ERESTARTNOINTR` (513), `ERESTARTNOHAND`
  (514) and `ERESTART_RESTARTBLOCK` (516). The syscall-exit
  tracepoint fires before the signal path acts on the code, so
  the tracer records it as the call's `ret`; the errno table of
  golang.org/x/sys does not list these numbers, so the event's
  `err` was empty although the schema promised a name for every
  negative `ret` (seen in task tw4's logs: a `connect` with ret
  -512 and no err). Decided: the tracer writes the kernel's name
  of these four into `err` (`schema.RestartName`, used by the
  correlator), and `iormeshctl query -errno` takes the names and
  the numbers. The schema says what such a row is: the tracer's
  view of a syscall exit, never a value user space got — the
  kernel runs the call again (a second row of the same call
  follows, #7's note in [open](../open.md): the two rows stay
  two) or ends it with `EINTR`. An `EINTR` the kernel puts in
  place of a restart code, and a continuation through
  `restart_syscall`, make no row of their own: the first is
  written into the registers after the exit tracepoint, the
  second is a syscall the trace has no event kind for. Only these
  four are named. 515 (`ENOIOCTLCMD`) lies between them but is
  no restart code and is turned into `ENOTTY` before an ioctl
  returns; it and the other kernel-internal numbers from 517 on
  (`ENOTSUPP`, 524, is one a few kernel paths let through) keep
  an empty `err`, and the schema says so instead of promising a
  name for every negative `ret`. No schema version change: `err`
  was optional and stays a string; a reader that matched an
  empty `err` with a `ret` of -512 to -516 must match the name
  now. Why: a row that says `ret=-512` and nothing else reads as
  a defect of the trace, and neither `-errno` nor the reports
  could select or label it; the name is what the kernel calls it
  and what a search finds. Rejected: documenting the empty `err`
  only — the rows stay unselectable and unexplained; writing
  `EINTR` — the program may never see `EINTR` (a restarted call
  succeeds), and the row would then claim a failure that did not
  happen; dropping the row or folding it into the rerun — that
  is ior's restart fold, which #7 does not lift; naming every
  kernel-internal number — none but the restart codes is meant
  to reach a syscall exit, and a table of names the tracer never
  writes would be untested.
