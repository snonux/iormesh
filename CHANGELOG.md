# Changelog

All notable changes to iormesh are recorded here, in the style of
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/); versions
follow `internal/version.Version`. [docs/milestones.md](docs/milestones.md)
and [docs/decisions.md](docs/decisions.md) hold the milestones and
decisions; this file only summarises.

Older releases: [0.2.0](docs/changelog/0.2.0.md), the first published one.

## [Unreleased]

## [0.10.0] - 2026-12-31

### Added

- Opt-in Java caller identity rules, an offline jar checker and signed
  project deployment. Query and explore scheme, outcome, account and
  connection coverage in the summary, browser and terminal. Upgrade
  strict trace readers before enabling the new `auth` events (#104–106).
- A companion `iormesh-identity` skill includes a fillable rules template,
  a tested example, a checker for multiple deployments and runbooks for
  mapping a library, validating one host and rolling back.

### Changed

- In saved and live web views, Escape retraces navigation and local
  settings one step at a time, including filters, direct connections,
  pane layout and zoom (decision #102).
- The app mesh shows busy unknown destinations by hostname and port,
  callers by host, and the called ports on incoming lines (#103).
  Upgrade controllers sharing a service database together. Opening
  the database upgrades it to version 5.

### Fixed

- The arm64 tracer builds on an amd64 release host even when its kernel
  header lacks the arm64 registers used for native stacks.

## [0.9.0] - 2026-12-31

### Added

- The live browser control center offers all controller command
  forms, scoped execution and review in the TUI. Vi keys reach
  dialogs, fields, activity and page controls (decision #101).
- `iormeshctl tui -web` serves the live mesh from the terminal.
  Both screens share scheduled updates, jobs and optional host
  selection. Use Ctrl+K in the browser to search commands.
- Explore peers, follow one direction of traffic, compare builds,
  save layouts, choose line weights and fold panels with labeled
  controls. The browser streams job progress and tracer status
  (decision #100).
- `iormeshctl live` opens a private browser view that checks tracers
  and refreshes the mesh every minute. Review a registered host and
  project to deploy a signed tracer from the view (decision #99).

### Changed

- `build` and `refresh` now look up peer names by default, including
  from the TUI. Use `-resolve-dns=false` to skip reverse DNS and its
  cache (decision #98).

### Fixed

- In a live TUI, `r` on Hosts checks status without collecting traces.
  Reloading the mesh keeps the selected projects and leaves the update
  indicator visible if the load fails.
- Terminal forms ignore pasted text in normal mode. Escape returns
  to navigation after editing in vi mode.

## [0.8.0] - 2026-12-30

### Added

- `build -resolve-dns` and `refresh -resolve-dns` add reverse DNS names
  to the site and TUI. Press `D` to see the IPs. The controller caches
  answers locally and retries transient failures (decision #97).

- Maximize any site tab, hide individual panes, and search keyboard
  shortcuts by typing in help. Wider mesh lines show more connections.
  Select a node or line for **Direct connections**, then expand
  or collapse individual branches (decisions #95 and #96).

- The address view ranks unidentified destinations by connections.
  Verified remote peers can be named with existing service rules.
  The mesh marks rule-only names and keeps unresolved counts (#94).
  See [Too many calls involving
  Unknown](docs/troubleshooting.md#too-many-calls-involving-unknown).

## [0.7.0] - 2026-12-30

### Added

- The local mesh opens on apps. Select a line for connection counts
  by TCP port or an app for its callers on each port. Follow a port
  to the hosts, addresses and original service details. One Unknown
  node collects untraced callers and destinations until you switch
  to the address view (decision #93).

- `iormeshctl tui` is the control center: every `iormeshctl` command
  can be run from it. `a` lists what can be done, first with the
  selected row, and opens a form in plain words that also shows the
  shell command; `8` shows the hosts, their state and the next step;
  `9` what the commands printed; `:` takes any command as typed in a
  shell. Removing, installing and deleting ask first. Without a build
  it opens on the hosts instead of failing, and it has `-registry`
  (decision #89).
- Sampling for busy servers. Above 2000 events per second (`iormesh
  run -sample-budget`) a session records plain reads and writes as
  exact sums and only a share of them one by one, so the mesh and all
  totals stay exact. `-sample`, `-sample-always` and `-sample-never`
  set shares, errors, slow calls and ports. `status`, `show` and
  `build` say when it is at work. With a
  [runbook](docs/skills/iormesh/references/sampling.md) for the agent
  (decision #86).
- The local site works by keys: every control has one and shows it,
  a bar at the bottom names those of the moment, and `?` lists all.
  They are the terminal UI's where both do the same (decision #87).
- The local site can be gone into and folded: a mesh of more than 40
  services starts as groups that open, a service has a screen of its
  own with its callers, processes and callees, calls and file runs
  of a conversation close, long lists come in groups, and a timeline
  narrows the conversations to a time. A trail leads back out, and
  each has a key (decision #90).
- The model keeps up to 400 conversations older than the newest 100,
  a sample over the whole run: failed, slow, and evenly spread
  (decision #90).
- TAB completion for bash, zsh, fish and PowerShell: `iormeshctl
  completion SHELL` prints the script, and so do `iormesh`,
  `iormesheval` and `iormeshtrial`. It completes subcommands, flags,
  registered hosts and pods, projects and other known values; [how to
  turn it on](docs/guide/03-release.md#complete-commands-with-tab)
  (decision #88).
- The code behind a call for programs in Go, Rust, C, C++, Python, Ruby
  and Bash: function, file and line, without an agent or a restart.
  `iormeshctl add -stacks` (`iormesh run -native-stacks`) turns it on.
  `show processes`, `show report`, the local site and the terminal UI
  name the functions that did the I/O, also of Java programs, and
  `query -method` and `-frames` take and print them. [What each language
  needs](docs/code-stacks.md) (decision #91).
- The called code can be browsed. The local site (`6`), the terminal UI
  (`c` on a process or a step) and `iormeshctl show code` have the call
  tree behind each process's I/O, with every function's source, callers
  and calls. `iormeshctl source -project P DIR` names where the source
  is on your machine. In the terminal UI `e` opens the function in
  `$EDITOR` at its line. [How to](docs/browse-code.md) (decision #92).

### Changed

- The local site stays quick on a large run: it reads the details of
  conversations, threads and processes when they are looked at, and
  draws the busiest part of a mesh and the rows in sight
  (decision #90).
- iormesh writes no trace to a drive that is 95% used, and no flag
  lifts that (decision #85). `-disk-limit` defaults to 95, was 90; 0 now
  means 95, and more is refused. `run -out`, pods, `collect` and `build`
  keep to it too. `iormeshctl status` shows an `ERROR` with the numbers
  and exits 1 when the limit stopped a session or a drive is that full.
- `iormeshctl build` is about 15 times faster (3.6 million events:
  89 s before, 6 s now), needs a bounded amount of memory per
  connection, and says how long a store of a GiB or more takes
  (decision #86).
- The local site has a new look, dark neon in the logo's colours; it
  no longer follows a light system theme. The drawing fills the
  window, a selection keeps its pan and zoom, a long conversation
  opens at a readable size with the lifelines' names in sight, and
  the health numbers are tiles that turn amber when not 0.

### Fixed

- The local site names each host of a service once, not once per
  process.

## [0.6.1] - 2026-12-25

### Added

- `deploy -all`, `deploy -at-once N`, `bootstrap -apply` for several
  hosts, and `add -java` for the flags of a Java project (decisions
  #82 and #83).
- An edge says why connections of it are unresolved: no session
  traces the other end, or they are older than its session (`WHY
  UNRESOLVED` in `show edges`, `why` in the model; decision #81).

- `iormeshctl tui` has vi's keys: `l` opens and `h` goes back, `H` `M`
  `L`, `ctrl+d` `ctrl+u` `ctrl+f` `ctrl+b`, `n` `N` among the filtered
  rows, `:N` for a row, `:q`, and `ctrl+w` between list and detail,
  beside the arrows, `⏎` and `esc` (decision #84).

### Changed

- In `iormeshctl tui`, `h` goes back and no longer shows the health
  screen; `7` does (decision #84).
- `iormeshctl build` and `refresh` take about half the time: up to
  four segments are checked, and sessions loaded, at once (each
  check child keeps its own 1 GiB cap), segments are decoded
  beside the work on them, and the service database's statements
  are prepared once.
- A server without a naming rule is named after the project that
  traces it, as its client side already was, so one process is one
  service in the mesh (decision #80). Rules still win. `show services`
  says `project` under `NAMED`.
- `deploy`, `ensure`, `collect`, `refresh`, `status` and `bootstrap
  -apply` work on eight hosts at once; the output stays in host order
  (decision #82).
- `deploy` waits up to five minutes more for a session that is slow to
  attach, in place of calling it failed, and ends with a line that
  counts the sessions; `status` shows such a session as `starting`.
- A usage error prints the message and the subcommand's synopsis, not
  130 lines of usage; `iormeshctl -h` lists the subcommands by task,
  `help SUBCMD` one's flags, `help all` everything (decision #83).
- `expand` folds the ports of one address skipped for one reason into
  one line, and the summary puts all sessions still running in one.

### Fixed

- The container build recognizes the controller’s short help output.
  The release check previously rejected working controller binaries.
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
- The rollup (`iormeshctl show report`, `report.json`) counts what a
  process reads and writes through a copy of a file's descriptor
  (`dup`, `dup2`, `dup3`, `fcntl`), as a shell makes one for
  `command > file`. Those bytes were missing from the file's totals.
  A change relative to an open directory, such as an `unlinkat`, is
  listed for the path it changed, no longer for the directory.
- The rollup lists a new symlink under the link's own path. It showed
  the text the link holds, such as `../target`, as a changed file and
  left the link out.
- The rollup says it is partial (`untracked`) when its tracking cap
  leaves no room for the new path of a rename. It listed the old path
  alone and passed for complete.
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
- A file path longer than 255 bytes is recorded whole. The tracer
  kept its first 255 bytes and said nothing, so all files deep in
  one directory were one file in the trace and the graph, under a
  path that does not exist. An executable's path that long is left
  out of its `exec` event instead of being cut.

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
