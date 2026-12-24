# Changelog

All notable changes to iormesh are recorded here, in the style of
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions
follow `internal/version.Version`. [docs/milestones.md](docs/milestones.md)
and [docs/decisions.md](docs/decisions.md) hold the milestones and
decisions; this file only summarises.

## [Unreleased]

### Changed

- `iormeshctl build` and `refresh` take about half the time: up to
  four segments are checked, and sessions loaded, at once (each
  check child keeps its own 1 GiB cap), segments are decoded
  beside the work on them, and the service database's statements
  are prepared once.

### Fixed

- `iormeshctl deploy` and `ensure` no longer keep an old record of
  what a host runs when they stop its session and cannot tell
  whether the new one started. A later `deploy` with the old
  command line could take the session for unchanged and leave the
  wrong one running.
- A `-pattern` session no longer traces the `sudo … iormesh start`
  command that started it, whose command line names the pattern.
  It showed up as a process of the application.
- The Java agent loads into a JVM that has only just started. The
  tracer asked too early and gave up on the first refusal, which
  left a JVM started during a `-pattern -agent` session without
  Java attribution now and then, most often with JDK 25. It now
  waits for the JVM's start to end.
- A UDP flow ends when `dup2` or `dup3` puts another file on its
  descriptor, as it does on a `close`.
- In `iormeshctl tui`, `esc` brings back the conversation, the
  scope, the filter and the row that `⏎` was pressed on. After a
  walk through a thread it showed that thread's newest
  conversation instead, and an unscoped list.
- The tracer's cost of a rename or unlink no longer grows with the
  files the traced processes hold open: with 20,000 open files one
  rename and unlink took 0.9 ms of the tracer's CPU, now under
  1 µs.
- `iormeshctl build` and `refresh` no longer slow down quadratically
  with a client's DNS lookups, or by every drop event of a session
  for each of its connections.

## [0.6.0] - 2026-12-17

### Changed

- **Breaking:** one directory holds everything (decision #79,
  amending #1, #55, #59 and #78, task m45): `/opt/iormesh` on a
  traced host, `~/.iormesh` for iormeshctl, which needs no sudo on
  the controller. `IORMESH_HOME` overrides it for any `iormesh` or
  `iormeshctl` command. What to change after the update:
  - *The controller's files* are no longer read from
    `~/.config/iormesh` and `~/.local/share/iormesh`. Stop any
    `ensure` timer and run an iormeshctl command: where files are
    missing in `~/.iormesh` it stops and prints the `mkdir` and
    `mv` commands. It moves nothing itself. `traces/` is now
    `store/`.
  - *The Java agent's spool* is `/opt/iormesh/spool/<project>`, a
    tmpfs the tracer mounts, not `/run/iormesh/spool/<project>`. A
    registry entry with the old `-spool` is refused with the new
    value. A JVM with a `-javaagent` option (a
    `JAVA_TOOL_OPTIONS` drop-in) that names the old spool needs
    the new path and a restart.
  - *Root's setting* for following local peers is
    `/opt/iormesh/etc/confined-follow-local`;
    `/etc/iormesh/confined-follow-local` is not read, so following
    is off until root writes the new file.
  - *Running sessions* of 0.5.0 keep their lock in `/run/iormesh`.
    Until `deploy` has restarted them, sessions that follow local
    peers take no new peer on.
- `iormeshctl bootstrap` installs nothing outside the home: no
  `/etc/tmpfiles.d/iormesh.conf` any more (`iormesh uninstall`
  still removes the one an older bootstrap marked). It pushes to
  `/opt/iormesh/staging` instead of `~/.iormesh/staging`, places
  the tracer last, and takes it as the sign of a bootstrapped
  host.
- `iormesh uninstall` removes only the files iormesh made in its
  home, also inside a project's directory, then each directory if
  it is empty, and names what it left. Volumes stay mounted, and
  mounts below `traces/` and the other directories stay untouched.
- iormesh creates, changes and removes no sudoers file on any host
  (decision #78, amending #1, task k45). It assumes that the SSH
  user of every traced host has sudo without a password, so
  whoever holds that user's SSH key is root there. `iormeshctl
  bootstrap` installs no rule; `iormesh uninstall` (`iormeshctl rm`) leaves
  sudoers files alone, also the `/etc/sudoers.d/iormesh` that a
  bootstrap up to 0.5.0 installed (a host's tracer removes it
  until `deploy` has upgraded it). Messages say "through sudo"
  instead of "through the sudoers rule".

### Added

- `iormeshctl add -home DIR`: another home than `/opt/iormesh` for
  a host, as `home:` in its registry entry. Under SELinux the
  tracer there is labelled `bin_t` (run on Rocky 9.9, task w55:
  docs/testing/el9/one-home.md). A session with the Java agent refuses a JVM whose user
  cannot reach that directory.

### Removed

- `iormeshctl bootstrap -user`: it named the rule's user.

## [0.5.0] - 2026-12-11

### Changed

- Machines cloned from one image — one `/etc/machine-id`,
  hostnames of their own — can now be traced and built together
  (decision #77, amending #73, task 7y4). `iormeshctl deploy` and
  `ensure` read the machine-id and the hostname of every
  registered host in one unprivileged `cat`; each clone gets the
  `host_id` `<machine-id>-<16 hex digits>` (from SHA-256 over the
  two), recorded as `host_id:` in its registry entry and passed
  to its tracer as the new `-host-id` flag of `iormesh run` and
  `start`, which accepts only the id the host's own machine-id
  and hostname derive, and none in a pod. Hosts with a
  machine-id of their own are unchanged. Still refused: one
  machine under two registry names (same machine-id and
  hostname), a recorded `host_id` the host no longer derives,
  and clones whose shared id is not 32 hex digits. `expand
  -apply` still enrolls no clone of a traced machine. The
  sudoers rule is unchanged.

## [0.4.0] - 2026-12-11

### Changed

- An event whose `ret` is one of the kernel's restart codes (-512,
  -513, -514, -516: the exit of a call a signal interrupted, which
  the kernel runs again or ends with `EINTR`) now has the kernel's
  name of the code in `err` (`ERESTARTSYS`, `ERESTARTNOINTR`,
  `ERESTARTNOHAND`, `ERESTART_RESTARTBLOCK`), where `err` was empty
  (decision #76, task 0x4). `iormeshctl query -errno` takes these
  names and numbers. The schema says that such a row is no result
  the program saw, and that a negative `ret` whose number has no
  name has no `err` (docs/schema/envelope.md).
- In a run with `-no-trace-families file`, the exit of a call the
  descriptor filter dropped no longer reads the clock: its handler
  looks the enter's verdict up first (decision #72, amended; task
  xv4). No trace changes. On an el9 guest whose clocksource is
  `hpet` a dropped file read or write added 0.7 µs to the traced
  JVM where it had added 6.6 to 7.5 µs; on a laptop with `tsc`
  the two builds did not differ outside the runs' spread, and in
  an el9 guest with `kvm-clock` by at most 0.1 µs a call (task
  xw4)
  (docs/testing/el9/dropped-exit-clock.md).
- A host that `iormeshctl expand -apply` enrolls inherits the
  family flags (`-trace-families`, `-no-trace-families`) of the
  project that revealed it, so the peers of a network-only project
  are traced network only (decision #74, task ov4); before, such a
  host traced files. No other flag is inherited and no existing
  entry is changed. The plan names the flags (`flags` in
  `expand -json`), and a peer whose revealing hosts register the
  project with different families is skipped as `family_conflict`
  for the operator to add by hand.
- The generated handlers are pinned to Linux 7.3's tracepoint set
  (they were 7.2's), so `mage generate` runs on the generation
  host again. The set gains 7.3's `fchroot`; no trace family
  attaches it, so a run traces what it traced before
  (decisions.md #75, docs/build/building-and-testing.md,
  "Generation host").

### Fixed

- The report no longer counts a file as changed by a call that
  failed with a number the kernel has no name for (negative `ret`,
  empty `err`, e.g. -524 `ENOTSUPP`): its op is listed with the
  number, `rename -> NEW (-524)`, where it read as a success (task
  wx4).
- The sequence view labels such a call with the number too,
  `unlink /srv/a (-524)`, where it said `(error)` (task yx4).

## [0.3.0] - 2026-12-10

### Added

- `mage release` also writes the four controller-only binaries,
  `iormeshctl-<version>-<os>-<arch>` (linux and darwin, amd64 and
  arm64; the same bytes as in the archives), and
  `RELEASE_NOTES.md` with a Downloads table and the version's
  changes (docs/build/signing-releases.md, "Releases";
  decisions.md #32, amended).
- `iormesh run -no-trace-families file` traces network I/O without
  file I/O (decision #72, task gv4): the socket family attaches
  alone, and `read`, `write`, `readv`, `writev`, `close`, `dup`,
  `dup2`, `dup3` and `fcntl` on anything but a socket are dropped
  in the kernel. The default is unchanged. The session header's
  new optional `families` records it (also for a session with
  opt-in families such as `-trace-families ipc`; an older strict
  NDJSON reader rejects the key), and `iormeshctl show health`
  prints it. Per project: `iormeshctl add … HOST
  -no-trace-families=file`.

### Changed

- `iormeshctl deploy` and `ensure` read `/etc/machine-id` of
  every registered host first (one unprivileged `cat` each, also
  on hosts the command does not name; none with a single
  registered host) before any tracer is started, and say when
  hosts share one: `app1 and app2 share machine-id …: one
  machine under two names, or machines cloned with one
  /etc/machine-id`, then the fix, exit 1. `deploy` refuses the
  whole command, nothing started; `ensure` does not restart the
  sessions of those hosts, still collects them, and ensures every
  other host as before. Until now the operator learned it at the
  build, which rejects such segments (that rule is unchanged). A
  host that cannot be asked is left out of the comparison; pod
  entries are not compared (decision #73, task kv4).
- One `SHA256SUMS` lists the archives and the controller-only
  binaries; 0.2.0 has a separate `SHA256SUMS-iormeshctl`.
- The socket family holds `readv`, `writev`, `dup`, `dup2`, `dup3`
  and `fcntl` too (they stay in the file family); the default
  attach set is the same.

### Fixed

- `iormeshctl build` and `query` no longer fail with a bare
  `no readable segment … (9 bad)`: each bad segment is listed
  with its reason first. A build that leaves a whole session out
  names it in its closing error, and the reason for hosts that
  share one `/etc/machine-id` (cloned machines) says so; the
  troubleshooting table has the fix, and a row for an rsync too
  old for collect's `--fsync` (task hv4).
- `iormeshctl collect`, `refresh`, `ensure` and `rm` check the
  controller's rsync before their first fetch and fail in one
  line when it is older than 3.2.4 (`controller rsync 2.6.9
  (/usr/bin/rsync) is too old: collect needs rsync 3.2.4 or
  newer, first in PATH, for --fsync (guide ch. 2, …)`), with no
  host contacted (`rm`: after the probe, nothing stopped, and
  only when there is something to fetch), instead of rsync's
  `unrecognized option --fsync` once per host; version output
  that cannot be read is quoted, a missing rsync named (task
  jv4).
- A trace segment whose footer names a compression codec other
  than zstd or none is refused before it is decoded: a flipped
  codec byte could make the reader allocate without bound.

## [0.2.0] - 2026-12-09

The first published release. `v0.1.0` was tagged afterwards, on
the commit where the last milestone, M8, was accepted (ff370d5,
2026-11-27), and has no archives; this section holds everything
up to 0.2.0. What exists: the milestones first, then the features
and changes of the latest round.

### Added

- M0: the traceable Java test workload and its scenarios.
- M1, M2: the eBPF tracer (`iormesh`): trace a PID or an exec
  pattern, socket and file I/O fused into edges, parquet trace
  segments.
- M3: the Java agent, joining JDK I/O to syscalls with code-flow
  stacks.
- M4: the controller (`iormeshctl`): deploy, collect and merge
  from servers over SSH, signed builds (minisign).
- M5: views, query and the LLM eval (accepted 2026-11-26: Claude
  Sonnet 5.5 1.00, GLM 5.3 0.90 against the pinned 0.8).
- M6: mesh expansion, following edges from the controller.
- M7: Kubernetes sidecar and debug-container deployment.
- `mage release`: reproducible per-arch archives with checksums,
  unsigned (docs/build.md, "Releases"; decisions.md #32).
- `iormeshctl sign -key KEY DIR`: operators sign an unpacked
  release with their own minisign key, the one deploy and
  bootstrap verify against.
- `iormeshctl keygen -key KEY [-pub PUB]`: makes that key pair
  without a terminal, the password from
  `$IORMESH_MINISIGN_PASSWORD` (decisions.md #38).
- The MIT licence (`LICENSE`).
- The iormesh guide ([docs/guide/](docs/guide/README.md)):
  thirteen step-by-step chapters, for a human or an agent working
  with one; the quickstart is now a pointer into it.
- `iormeshctl bootstrap`: the one-time, verified tracer install
  ([guide, chapter 4](docs/guide/04-register-bootstrap.md),
  [security.md](docs/security.md)).
- `iormeshctl ensure`: restarts ended or dead sessions and
  collects ([architecture.md](docs/architecture.md)).
- `iormeshctl status` (sessions per host) and `list` (registry)
  ([guide, chapter 5](docs/guide/05-deploy-status.md)).
- `iormeshctl prune`: lists old segment files, deletes them with
  `-apply` ([guide, chapter 9](docs/guide/09-tracing-for-days.md)).
- `build -from`/`-to`/`-last` (windowed builds) and `-namespace`
  ([visualization.md](docs/visualization.md)).
- `open`, `show` and `tui` read namespace and windowed builds with
  `-namespace` and `-windowed`
  ([visualization.md](docs/visualization.md)).
- `iormeshctl query` filters, writing merged-trace slices
  ([schema.md](docs/schema.md), "Query slices").
- `query -window-segments`: a time window skips the segments
  outside it, trading exactness for speed
  ([implementation.md](docs/implementation.md), M5 "Query").
- Dated times of day (`2025-11-21T00:54:20`, UTC) in `build` and
  `query` windows; `query` echoes its resolved window on stderr
  ([troubleshooting.md](docs/troubleshooting.md)).
- URI path templates (`/orders/{id}`) in the service database's
  per-path counts ([output-contract.md](docs/output-contract.md)).
- `-listen-port` sessions follow the port to a restarted owner
  within `-listen-grace` ([trace-scope.md](docs/trace-scope.md)).
- Following local peers: `iormesh run` also traces the local
  processes the targets talk to over TCP, and over UDP where a
  connect ties the two sockets (#56; unconnected pairs, multicast
  and broadcast are left out), in both directions, with
  `-follow-local-hops` and `-follow-local-max` as optional
  limits. On by default, `-follow-local=false` turns it off
  (below, "Changed"); never in sessions `iormeshctl` deploys, on
  hosts or in pods, whose containers set
  `IORMESH_FOLLOW_LOCAL=false`
  ([trace-scope.md](docs/trace-scope.md#following-local-peers),
  decisions.md #45). At most 8192 followed processes are traced,
  and they never take the targets' room (#48). A followed process
  whose exec matches `-pattern`, or that becomes the new owner of a
  `-listen-port` session's port, is a target and takes its
  descendants with it: each moves to the targets' room, checked
  against its own exact start, without a second attach, seeding or
  agent load, also when its fork record was lost (#52). The exec
  event of that match carries `args.pattern` and links the process
  to the app. A descendant the targets' room has no space for stays
  followed: stderr names the first, the summary counts `descendants
  not moved to the targets`. The line `following pid N`
  comes once the process's open sockets were seeded; if that failed,
  it says that its connections may be missing.
- Late Java attach: a JVM started after the session gets the
  agent ([java-attach.md](docs/java-attach.md)).
- End-to-end tests of following a running JVM with the agent, on
  JDK 25 and Amazon Corretto 21 (each named by an environment
  variable and checked in the JVM's `/proc/<pid>/exe`), in both
  directions, over a non-loopback address, opted out, and with
  two projects on one JVM
  ([testing.md](docs/testing.md), "The JDKs of the Java following
  tests"). http-plain's client takes `--attach-gate` for them.
- `sendmsg`, `recvmsg`, `sendmmsg` and `recvmmsg` tracing
  ([schema.md](docs/schema.md)).
- Pod, namespace and container id on every event of an in-pod
  tracer ([schema.md](docs/schema.md), "Pod fields on events").
- The microservices-as-pods acceptance on kind
  ([testing.md](docs/testing.md)).
- Quickstart and troubleshooting guides
  ([quickstart.md](docs/quickstart.md),
  [troubleshooting.md](docs/troubleshooting.md)) and the
  Kubernetes guide ([kubernetes.md](docs/kubernetes.md)).
- GitHub Actions CI runs the unprivileged mage gates
  ([build.md](docs/build.md), "CI").
- Mage finds libbpfgo from a linked git worktree
  ([build.md](docs/build.md)).

### Changed

- `iormesh run` follows local peers by default (task xq4,
  decisions.md #45). `-follow-local=false` opts a run out, and
  after HOST in `iormeshctl add` a project, which deploy, ensure
  and restarts keep. Off by default, and on only with
  `-follow-local`, inside a pod or any other container
  (`KUBERNETES_SERVICE_HOST`, the variable `container`,
  `/.dockerenv`, `/run/.containerenv`); confined sessions
  follow only where root allows it (next entry). The start line
  says whether the run follows, and if not, why
  ([trace-scope.md](docs/trace-scope.md#following-local-peers)).
- Deployed (confined) sessions follow local peers where the
  server's root wrote `on` into the root-owned file
  `/etc/iormesh/confined-follow-local` (task yq4, decisions.md
  #59); off by default. A missing file, another content, a file
  or directory a user could write or own, or a symlink in the
  path counts as off, and `start` names why.
  `-follow-local=false` still opts a project out; pods stay off.
  The test-only `IORMESH_TEST_CONFINED_FOLLOW` names another
  setting file for the root tests; a run through the sudoers rule
  and `start` refuse it
  ([security/sudoers.md](docs/security/sudoers.md)).
- A session that follows names the first 256 followed processes on
  stderr, then says that it names no more, and its summary ends with
  `local peers followed N` (task uq4). The cost of following and
  what a local user can make it do are documented
  ([s3-overhead/following.md](docs/spikes/s3-overhead/following.md),
  [security/following.md](docs/security/following.md)).
- The tracer needs Linux 5.12 or later on x86_64, and on arm64 a
  kernel whose BPF JIT has compare-and-exchange (upstream 5.18),
  which it probes for. It refuses a kernel without, or a
  tick-resolution clocksource, before it loads anything
  (decisions.md #50, #51).
- A `-pattern` now has to match the program that runs, not only a
  wrapper that execs it: if a process execs again before its match
  is applied (`sh -c 'exec java …'`, jspawnhelper), its later exec
  is judged on its own (decisions.md #51, #23).
- A process taken on while it runs (a port's new owner, a followed
  peer, a pattern's match, a start target) is traced from the
  kernel's activation record on, and a reused pid's queued records
  stay its earlier process's: exits and sockets go by their exact
  start. A fork record of class `none` for a process the session
  did not take on is an untraced child, and a refused process no
  longer keeps a session going. stderr names refused processes, and
  the summary counts `activations refused`, `bounds not taken`,
  `words withdrawn` and, when there are any, followed processes
  raised for an unknown creator and processes not taken on without
  exact starts (decisions.md #51,
  [troubleshooting.md](docs/troubleshooting.md#processes-taken-on)).
  A signal or rename of a process just taken on again, and the
  children it forks then, are traced; a child whose fork record is
  held gets its parent's fds as the record found them.
- Promotion with descendants (decisions.md #52): the children of a
  followed process whose exec matches `-pattern`, and theirs, are
  no longer refused by the followed limit, nor counted as followed
  ones of unknown hop after a lost fork record; a descendant that a
  port's new owner forked before its move no longer lets the
  session end while it runs. A promoted process frees its room
  among the followed when it activates as a target itself. When
  that room is full, a followed process's child whose ancestor (at
  most 8 steps up) is a target goes to the targets' room instead of
  being refused. Left: a process that the activation pass or the
  seeding activates keeps its followed room until it exits; a chain
  longer than 8, or broken by an exit, is refused and counted
  (`follow_limit`); the activation pass does not activate the moved
  word of a process whose followed word is active, its own next
  event does. Also without following, a target-class activation
  record of a process the session did not know (its fork record
  lost) now adds it to the live set, so it keeps a `-pid` or
  `-listen-port` session going. A `-listen-port` session that
  follows runs one more activation pass when its last target is
  gone, and its grace starts at that pass. The activation record
  grows from 40 to 56 bytes, and `follow_map`'s value from 8 to 32
  (only when following). A matching exec record of a process that has
  exited no longer makes its pid's next process a target, also when
  the record has no start or the two started within one clock tick
  and the exact starts tell them apart. A fork of a
  promoted process while another of its threads activates its move is
  a target's, and the full-room walk no longer counts a later target
  at an exited ancestor's pid. The summary's `follow_limit` figure is
  now `children of followed processes refused N`: a target's
  descendant among them that the session learns of is still moved and
  traced.
- The drain switch (decisions.md #53): at a session's end one kernel
  switch stops every followed process at once, its children
  included, and the end waits for a grace period before its mark, so
  no record a followed process made itself comes after the mark.
  Followed processes are no longer removed one by one: a child forked
  meanwhile was traced until its fork record was handled, and a pid a
  followed process had left to a target's child could take that
  target's entry with it. The drain after a signal or the duration
  sets the switch too, and no drain takes a matching exec on or
  moves a followed process to the targets in the kernel any more: a
  target's descendant learned of late in a drain is a target in the
  session (#52) but stays followed, and the switch stops it. A
  failed switch is a cut-off, on stderr and as a drop event.
  Targets are traced as before.
- One seeding per round (decisions.md #54): the sockets of the
  processes a session takes on while it runs are seeded once for all
  of them that one turn of the trace loop took on, on a goroutine
  beside the loop, at most one running and one waiting. Before, the
  loop seeded once per take-on (three peers of one batch, or three
  new owners of a port, were three walks of the host's file table)
  and read no record meanwhile.
- The line `port P: following new owner pid N` (and `… socket-activated
  service …`) comes once the owner's open sockets were seeded, as a
  followed peer's does; if that failed, it says that its connections
  may be missing (decisions.md #54, "The lines").
- Claims between sessions (decisions.md #55): a session that follows
  local peers takes no process on that another live session on the
  host traces. The other sessions' kernel maps are the claims, found
  by map id and trusted only with BTF and a verified root iormesh
  holder; the decision and the insert run under a lock file only root
  can open, `/run/iormesh/follow.lock`, which `iormeshctl bootstrap`
  has systemd-tmpfiles make at boot and `iormesh uninstall` removes
  the line of. A session that cannot look follows nothing new and
  says so once; a following session ignores the terminal's stop
  signals. Explicit targets are unchanged.
- A JVM's ring between sessions (decisions.md #58): a session with
  `-spool` also finds a traced JVM's ring among the JVM's own
  mappings (`/proc/<pid>/map_files`, checked as a spool's ring), so a
  JVM that got the agent from another project's session, ended,
  killed or running, or from a `-javaagent` with another spool, is
  read; a ring found twice is one, and keeps its spool name, so the
  ring of a JVM killed with SIGKILL is still removed; a ring not
  written yet is tried again, a JVM in another PID namespace is
  passed over quietly. A session that only follows a JVM
  hands its ring over to a session that targets it (its `target_map`
  entry is the request) and takes it back once none does; stderr
  names each move, and the Java summary gains `handed over N`. A load
  into a JVM that already had the agent now says so. The build
  counts a process two sessions traced once (per-process spans,
  later session first), folds another session's end of a connection
  one session saw whole into it, and counts a request read under
  another session's conn id on its connection.
- Lost fork records (decisions.md #57): before a `-pid` or
  `-listen-port` session ends, it runs the activation pass, waits for
  a mark behind it and looks at the kernel's maps, so a target's child
  whose fork record a full ring lost, and that made no record yet,
  keeps the session going instead of being dropped at its end. One
  still not placed after three tries is named and counted, and the
  session ends; a process waiting after a refused target word that no
  longer has one leaves the session. stderr and the summary gain
  `targets found without their fork record`, `targets not known at
  the end` and `followed processes not known at the end`; the trace
  and the exit code are unchanged. Test-only:
  `IORMESH_TEST_LOSE_FORKS`.
- `mage sign` refuses a secret key that is symlinked,
  someone else's, or open to group or other (`chmod 600`;
  decisions.md #32).
- A bare time of day in `build` or `query` is refused when the
  store's segments start on more than one UTC date, so a prune can
  no longer shift it to another day
  ([troubleshooting.md](docs/troubleshooting.md)).
- `iormesh stop` records `operator_stop`, and `ensure` leaves such
  a session stopped ([architecture.md](docs/architecture.md)).
- `iormeshctl status` says in its NOTE column which stopped
  sessions `ensure` leaves alone
  ([architecture.md](docs/architecture.md)).
- A `-listen-port` that only systemd holds (socket activation)
  waits within `-listen-grace` for the activated service instead
  of failing the start ([trace-scope.md](docs/trace-scope.md)).
- Port follow adopts an upgraded executable path in the same
  cgroup ([trace-scope.md](docs/trace-scope.md)).
- `iormesh start` appends the journal's tail when a run exits
  before attaching ([troubleshooting.md](docs/troubleshooting.md)).
- `prune -apply` makes the service database forget the pruned
  segments ([guide, chapter 9](docs/guide/09-tracing-for-days.md)).
- Build outputs go to the gitignored `bin/`, never the repository
  root ([build.md](docs/build.md)).
- The mage targets live in `magefiles/`, and `mage clean` sweeps
  the root build artifacts too ([build.md](docs/build.md)).
- `mage test` builds the jars and binaries its tests need
  ([build.md](docs/build.md)).
- The first session on a JVM started earlier with `-javaagent` no
  longer shows the HTTP requests and DNS lookups that JVM made
  before the session; the summary line counts them (`before the
  session N`)
  ([java-attach.md](docs/java-attach/sessions.md#only-the-sessions-own-requests),
  decisions.md #27).
- A run that keeps the graph (`-out`) no longer rebuilds a
  connection's graph node and edge for each of its socket events:
  two allocations an emitted socket write instead of six, about a
  fifth less time in the correlator's benchmark. The graph is the
  same.

### Fixed

- A TCP state record (`CLOSE` and `FIN_WAIT2` among them) is no
  longer lost when its state change lands on a CPU where another
  tracing program or a `bpf()` map call was under way: the state
  program is a raw tracepoint program, outside the host-wide guard.
  On Rocky 9.9 a session alone lost about 0.04 % of its `CLOSE`
  records before and none after; what is left is the program's own
  guard ([decisions.md](docs/decisions.md) #71). On a kernel that
  preempts tracepoint runs (Linux 7.3) that guard costs more than
  the host-wide one did once every CPU is busy: 1.3 to 7 % of the
  `CLOSE` records with four busy threads per CPU, where the classic
  program lost 0.07 %. Turning preemption off in the program does
  not help (measured, not built).
- A UDP flow whose two ends two sessions traced is one flow in the
  build, one socket node with a fused edge, not two
  ([decisions.md](docs/decisions.md) #65).
- Two sessions on one spool that trace the same JVM no longer read
  its ring at the same time, each losing the records the other
  took: the second waits until the first has ended. A session that
  does not trace a JVM leaves its ring alone, and no longer makes
  the agent resend its tables
  ([java-attach.md](docs/java-attach/sessions.md#second-sessions)).
- Unix-socket accepts of a reused socket no longer fuse into one
  connection ([schema.md](docs/schema.md)).
- A later session on a running JVM no longer shows the HTTP and
  DNS events its agent recorded while no session ran: only those
  that completed once the session traced the JVM
  ([java-attach.md](docs/java-attach/sessions.md#only-the-sessions-own-requests)).
- A later session on a running JVM no longer reports an earlier
  session's agent drops as its own loss, nor leaves out `req_seq`
  for an HTTP record an earlier session lost
  ([decisions.md](docs/decisions.md) #60).
- A session that starts while a target is blocked in a call (a
  server waiting in `accept` or `read`) no longer reports that
  call's exit as an unpaired exit, a sign of loss: the stop line
  counts it apart, as `calls begun before tracing N`
  ([decisions.md](docs/decisions.md) #63).
- `req_seq` no longer pairs the wrong requests of a connection when
  an earlier session read one end's ring or a later one loaded its
  agent: an end numbers only a connection the session saw begin
  after its ring was whole; one open before the session has no
  `req_seq`. The agent marks a `-javaagent` load in the ring
  header ([decisions.md](docs/decisions.md) #62).
- HTTP records carry a per-connection id (ring format version 9,
  the tracer still reads 8), so a connection open before the
  session keeps `req_seq` when its JVM's agent was loaded at the
  JVM's start and no other session read its ring: the requests are
  counted by the id, not by their ends, which a reused port shares
  ([decisions.md](docs/decisions.md) #70).
- A JVM restarted under the pid of one the session already read
  no longer continues that one's per-connection request counts
  (its `req_seq` was too high and paired the wrong requests): the
  counters belong to a ring and end with it
  ([decisions.md](docs/decisions.md) #70).
- A target with a connection to a process the session does not
  trace no longer makes the tracer read the ring three times
  slower while events wait for that connection's other end, which
  lost a third of an unfolded burst's records: the queue of
  waiting events no longer copies itself as it grows
  ([decisions.md](docs/decisions.md) #66).
- Start-time and late attach never send one JVM a second SIGQUIT
  ([java-attach.md](docs/java-attach.md)).
- The agent jar rebuilds to the same bytes from the same commit
  and JDK, so a release rebuilt from its tag matches the
  published archive ([build.md](docs/build/signing-releases.md#releases)).
- A connection in a build's last minute whose far end a running
  session has not published yet is `pending`, not unresolved, so
  an edge between two traced services no longer reads `mixed`
  because the build cut the sessions' traces at different
  instants ([decisions.md](docs/decisions.md) #43).
