# Decided — storage, transport and the join key

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).

- **#3 Graph storage** — none on the server. The tracer writes
  parquet segments; the controller rebuilds the merged graph
  from them offline, on every build. There is no long-lived
  collector whose state would need to survive a restart. (The
  controller's service database is separate — #24.)
- **#4 Go eBPF library** — ior's stack (`aquasecurity/libbpfgo`,
  cgo, Mage, Docker generation host), adopted with its
  generation pattern. Mechanics: copy/adapt ior's
  `internal/generate`, recording the ior commit each copied
  file came from, so later ior fixes can be ported
  deliberately. Extracting a shared package into ior is the
  alternative to revisit once the copies diverge.
- **#12 Controller transport** — SSH with the operator's key;
  collect syncs over rsync, which must be present on servers
  (`deploy` fails fast if it is missing); server registry in
  `~/.config/iormesh/servers.yaml`. The controller never
  trusts a host key on first use: ssh runs with
  `StrictHostKeyChecking=yes` and `BatchMode=yes`, so a server's
  key must already be in the operator's known_hosts, and no
  password prompt can hang a run; keepalives, rsync's I/O
  timeout and a per-host deadline keep a stalled host from
  hanging one either (M4 "Collect"). The k8s fetch path is
  provisionally settled in #18: an exec-streamed tar, no
  `kubectl cp`.
- **#39 Patched distribution rsync on the controller** (owner,
  2026-11-27, task zm4) — the controller's rsync must be 3.4.0
  or newer, or a distribution build of 3.2.4 or newer with the
  January 2025 receiver fixes backported: CVE-2024-12087 (path
  traversal) and CVE-2024-12088 (`--safe-links` bypass). el9's
  `rsync-3.2.7-1.el9_8` and later qualify; its changelog names
  them by Red Hat's ids, RHEL-70208 and RHEL-70210, not by CVE.
  Reasons: the main target's own package is 3.2.7 with the fixes,
  every agent of the M8 trial stopped on a bare "3.4.0" rule, and
  one built rsync from an unnamed source instead; a distribution
  build is maintained, a self-built one is not. 3.2.4 is the
  floor because collect needs `--fsync`. The guide (ch. 2) gives
  a one-line check per distribution; the M4 acceptance preflight
  reads the package changelog of the rsync first in `PATH`.
  iormeshctl checks the floor itself (`rsync --version`, task
  jv4): collect, refresh, ensure and rm fail in one line naming
  the version found before their first fetch, instead of once per
  host with rsync's own error. The backported fixes are not
  checked there; they stay the operator's check.
  [security.md](../../security/access.md) keeps the reasons for
  the rule itself.
- **#16 Trace-file segmentation** — rotate once per minute,
  close-then-rename into `ready/`, collect-while-running via
  rsync with delete-after-sync (see M4). Compression is
  parquet-internal zstd — whole-file compression
  (`.parquet.zst`) would make segments unqueryable without a
  decompress step. Variable event arguments map to one
  nullable column per argument field (see "Trace output
  contract"). A size cap forces an early rotation for very hot
  sessions (settled by S3): a segment rotates at one minute or
  64 MB (≈ 3.5 minutes at the #25 reference rate of 18 MB per
  minute), whichever comes first, so a segment never outgrows
  what one `collect` moves comfortably.
- **#26 Cross-host join key** — the TCP initial-sequence-number
  pair (decided by S2, 2026-11-18): the client's `(iss, irs)`
  equals the server's `(irs, iss)`, which NAT leaves untouched.
  Each tracer records `snd_una`, `rcv_nxt`, `bytes_acked` and
  `bytes_received` with the socket's role on its TCP state
  records, at `ESTABLISHED` or later; the merge rebuilds the pair
  (connecting side `iss = snd_una − bytes_acked`, accepting side
  one less, both `irs = rcv_nxt − bytes_received − 1`, mod 2³²)
  and joins on it, inside a coarse time window that guards
  against ISN-clock wrap. The 4-tuple plus a time window breaks
  under NAT and port reuse and is not a fallback across hosts.
  Conntrack on the NAT host is optional — it needs a tracer or
  netlink access there and adds nothing the two ends lack. When
  no pair matches (sequence-randomizing firewalls, SYN proxies,
  an untraced far end), the edge stays unresolved, never a
  guess; L4/L7 proxies that terminate the connection stay the
  route map's job (#15). Details:
  [docs/spikes/s2-cross-host.md](../../spikes/s2-cross-host.md).
- **#43 A one-sided connection in a build's tail is pending, not
  unresolved** — task cn4 (2026-11-27), from #37's rerun (task
  8n4): three edges between traced services read `mixed`, one
  one-sided connection each, all in the last round before the
  collect. Two things cut each session's trace at its own
  instant. Each running session rotates its segment a minute
  after its own start (#16), so sessions started seconds apart
  are collected up to different rotations. And records reach
  the segment late: the correlator holds a socket event whose
  conn id is not known yet — every connect or accept whose
  other end another session traces — for its fuse window (5 s,
  `internal/correlate` `release`), and every event behind it
  waits too; the Java join holds an http record for that window
  plus its 2 s timeout. So a session's collected records stop up
  to 7 s before its rotation — in the rerun every session's
  near 00:49:02–03 though they rotated 00:49:05–11 — and a
  connection made in that tail has only its near half in the
  store (inventory lacks the accepts at 00:49:02.62 and
  00:49:03.87, billing the one at 00:49:03.03, which its round-4
  JVM went on to serve). The merge called it `no_match`, the
  service database stored it unresolved, and its edge read
  mixed. Now the merge marks a `no_match` half `pending` when
  the far end may still come: the half lies within one segment
  interval plus 10 s of the build's newest record (older ones'
  far ends are collected already, if any session traces them:
  a running session's unpublished records all lie in its open
  segment), and a running session that did not record the half
  — a collected segment's session with no `end` event — has
  records only up to 10 s after it (its next segment may hold
  the far end). The 10 s must exceed that hold — the
  correlator's fuse window plus the http timeout, 7 s — with
  room for the writer's tick and two hosts' clocks;
  `TestSettleSlackCoversHold` fails if the hold outgrows it. A
  pending half is no verdict: it is left out of the unresolved
  count, the edges of the model and `show edges`, and the
  service database (`graph.json` still marks its connected edge
  `unresolved`: the graph states what is fused); the summary
  counts it (`tcp …, N pending` and a `pending` line saying to
  collect again), `expand` skips its peer until a later build,
  and a later build fuses it or, once older than that minute,
  calls it `no_match`. The far end is not known, so a half is
  judged against every other running session: an idle one, one
  that died without its end, or an unrelated one makes a tail
  `no_match` pending too, an untraced external peer's included;
  a windowed build whose `-to` lies in the past keeps its tail
  pending however often it is rebuilt (widen the window). A
  session alone, NDJSON trace directories (finished runs) and
  sessions that recorded their end have nothing more to
  publish, so their halves are judged as before. Why: the M8
  mesh check requires every
  cross-service edge fused (#37, amended), and a mixed edge must
  mean one end really was not traced, not that the build cut
  the trace at another instant. Rejected: asking every session
  to publish its open segment at collect time — a new control
  path to the root tracer on every host, and a collect running
  while connections are made still cuts some; aligning
  rotations to the wall-clock minute — the cut instants match,
  but a connection straddling one still splits by write lag,
  and the segment names and the store's windows (#16) would
  change; leaving the tail unresolved and teaching the reader to
  rebuild — every build has a new tail, so an edge between two
  traced services could read mixed at any time.
- **#73 Deploy refuses, and ensure skips, hosts that share a machine-id**
  — amended by #77 (2026-12-11): clones with hostnames of their
  own now get a host identity from the controller, and what
  stays refused is one machine under two names, a recorded
  identity the machine no longer matches, and a host whose
  machine-id or hostname cannot be read as below. The read is
  #77's, of the machine-id and the hostname in one command.
  Task kv4 (2026-12-10), from task hv4: machines cloned from
  one image keep its `/etc/machine-id`, every tracer stamps it as
  `host_id`, and the build, which ties a host identity to one
  store directory and cannot tell a clone from a forged segment,
  rejects their segments. The operator learned that only after
  tracing and collecting. Now `iormeshctl deploy` and `ensure`
  read `/etc/machine-id` of every registered SSH host before
  they start, upgrade or collect anything, and act when a host
  they work on shares its id with another registered host: one
  line per group naming the hosts and the id, then the two fixes
  (an id of its own for each machine; `iormeshctl rm` for one
  machine under two names), registry unchanged, exit 1. The
  build's rule is unchanged.
  - **Deploy refuses the whole command**: nothing is started,
    upgraded or pushed on any host, pods included. The operator
    is there, and a mesh started without some of its hosts
    would have to be started again anyway.
  - **Ensure skips only the hosts concerned** (coordinator,
    2026-12-10): it runs from a timer over days, and failing the
    whole run would stop restarts and collects for the hosts
    with an id of their own too. A host sharing its id gets no
    status read and no restart; every other target is ensured as
    before; the run exits 1 at its end, naming the hosts left
    without a restart. Such a host is still collected:
    collecting starts nothing, keeps a session that is still
    running from filling the host's disk with segments, and the
    operator may want them to build that host alone.
  - **The read** is the one `expand -apply` already makes:
    `cat /etc/machine-id` over the same Transport, unprivileged,
    changing nothing on the host. No new sudo path.
  - **Every registered host is read**, also one the command does
    not name and whatever its projects: hosts are usually
    deployed one command at a time, a build takes the store's
    projects together, and its pins hold an id to one directory
    across them. That is one more ssh call per registered host,
    and a host the command was not asked about is contacted (it
    is registered, principle #3). With a single registered host
    nothing is read.
  - **Only a group holding a host of the command counts.**
    Two other hosts sharing an id do not keep a host with its
    own from being deployed, nor fail an ensure of it: its
    segments build.
  - **A host whose id cannot be read** (unreachable, no file, an
    empty one) is left out of the comparison, with a note when
    the command does not work on it; one it works on fails on
    its own path. It never refuses the others.
  - **Pod entries are not compared**: an in-pod tracer's
    `host_id` is `pod-<uid>`, never a machine-id.
  - **A shared FQDN**, which the build rejects too, is not
    looked for: the tracer resolves its own name, and asking for
    it would be a new remote command. It still shows at the
    build.
  - **`bootstrap` and `add` do not check**: `add` contacts no
    host and bootstrap starts no tracer; the deploy that follows
    does.
  - The id is what a host answers. A hostile host claiming
    another's id can get the deploy of both refused and
    their sessions left without a restart
    (as its forged segments would get both left out of a
    build); it cannot make the controller do more than it was
    asked to.
  - The reads cost one ssh per registered host, one after
    another, before any target is handled. Each is bounded at 30
    seconds (task kv4 review): a host hanging on a live
    connection is left out of the comparison like an unreachable
    one and cannot hold up the others for the host deadline's
    hour.

  Rejected: identifying a host by machine-id plus FQDN, so that
  clones build — it weakens the forgery rule and is the owner's
  to decide (the owner decided it in #77, with the kernel's
  hostname, the controller choosing the id and the tracer
  checking it); comparing only the hosts a command names — clones
  deployed one command at a time would never meet; a warning
  instead of a refusal — the sessions it starts produce segments
  no build uses; ensure refusing its whole run like deploy — a
  timer's healthy hosts would lose their restarts and fill their
  disks over two other machines' ids.
- **#77 Cloned hosts get a host identity from the controller,
  from the machine-id and the hostname** — task 7y4 (2026-12-11),
  amends #73. The owner's cloned VMs have hostnames of their own
  and one `/etc/machine-id`, so #73 refused them all. The owner
  chose "controller assigns ids" and "also use the hostname for
  identifying the machine, not just the machine ID".
  - **The read**: `deploy` and `ensure` read, per registered SSH
    host, `cat /etc/machine-id /proc/sys/kernel/hostname` — one
    unprivileged command, two lines, the kernel's hostname (what
    the tracer's `os.Hostname` returns), still bounded at 30
    seconds. They read when two or more SSH hosts are registered,
    or when a host they work on has a recorded identity (below).
  - **A machine-id no other registered host has**: nothing
    changes. Its `host_id` stays the machine-id, nothing is
    recorded, no flag is passed. Existing hosts and stores are
    not migrated.
  - **One machine-id, different hostnames** (clones): each host
    the command works on gets the `host_id`
    `<machine-id>-<16 hex digits>`, the digits being the first 8
    bytes of SHA-256 over the machine-id, a newline and the
    hostname. The controller records it as `host_id:` in the
    host's registry entry and starts the host's sessions with
    `-host-id ID`; the tracer stamps it instead of the
    machine-id. The record keeps the identity when the other
    clone is removed later: a recorded `host_id` is passed
    whenever the host is started, its clone registered or not.
    `ensure` records too: a clone it restarts gets its id as
    `deploy` would.
  - **The format**: lowercase hex and one dash, 49 characters.
    It holds no `:`, `/` or `@`, which the graph's node ids split
    on (`proc:<host_id>/<pid>@<inc>`, `file:<host_id>:<path>`),
    and never starts with `pod-`, so `k8sname.PodNamespace` and
    the store's pod directories never take it for a pod. The
    prefix is the shared machine-id, so a clone family reads as
    one in `hosts.json` and the views; a hash of the hostname,
    not the name itself, keeps the length and characters fixed
    whatever name a host has. It is deterministic: the same
    machine-id and hostname always give the same id, so a lost
    record derives the same one again. Only a machine-id of
    machine-id(5)'s form, 32 lowercase hex digits, is derived
    from; clones whose shared id is not are refused as below.
  - **Still refused** (`deploy`: the whole command, nothing
    started, registry unchanged; `ensure`: the hosts concerned
    are only collected, the run exits 1, as #73): one machine-id
    and one hostname under two registry names — now told apart
    from clones, and called one machine under two names; a
    recorded `host_id` that the host's machine-id and hostname
    no longer give (renamed, reinstalled, its id regenerated) —
    the identity is never changed silently, since the build's
    pins (`hosts.json`) would then reject the host's new
    sessions; the fix is to restore the name, or to delete the
    `host_id:` line, after which the next deploy assigns the new
    identity and the old segments are handled as
    [troubleshooting](../../troubleshooting.md#damaged-segments)
    says. A host whose machine-id or hostname cannot be read is
    treated as #73 treats an unreadable id: left out of the
    comparison; one the command works on is started with its
    recorded `host_id`, if any, and the tracer checks it.
  - **The tracer checks the flag**: `iormesh run` and `start`
    accept `-host-id` only in the format above and only when it
    equals what the tracer derives from its own `/etc/machine-id`
    and hostname; anything else is a usage error. In a pod it is
    refused: a pod's `host_id` is `pod-<uid>`, never compared.
    So the flag only picks between the two identities the machine
    itself determines; it cannot name another machine.
  - **Sudoers**: unchanged. The rule names the installed binary
    with any arguments, and `start` forwards the run flags set on
    its command line; the check above is what makes `-host-id`
    safe for a confined session.
  - **Forgery**: the build's rule is unchanged — one identity
    per store directory, pinned. The identity is chosen by the
    controller, the trusted side, from what the host answers,
    and a hostile host could already answer anything (#73); a
    sudoer on the host cannot stamp an id the machine does not
    give, and changing the hostname takes root.
  - **A host traced before its clone was registered** (or while
    the clone could not be read) carried the plain machine-id;
    once both are read it gets the derived id, and a build that
    pinned the old one refuses its new sessions until the pin and
    the old segments are dealt with
    ([troubleshooting](../../troubleshooting.md#damaged-segments)).
    Nothing is migrated: which clone wrote which old segment is
    what the shared id cannot tell.
  - **`expand -apply`** still reads only `/etc/machine-id` and
    never assigns an identity: a candidate whose machine-id is a
    traced host's `host_id`, or the prefix of one, is the same
    machine or a clone and is unregistered again as before. A
    clone is added by name and deployed.

  Rejected: letting the first registered clone keep the
  machine-id — its identity would depend on registry order and
  history; a random id per host — the tracer could not check it,
  so a sudoer could stamp any id; a boolean flag telling the
  tracer to derive its id — a renamed host would change identity
  silently, where a recorded id makes the tracer refuse; the
  hostname itself as suffix — any length and characters, into
  every node id; regenerating the clones' machine-ids from the
  controller — root and a reboot on every clone, which the owner
  did not choose.

- **#78 iormesh handles no sudoers file; the SSH user has sudo
  without a password** (owner, 2026-12-17, task k45; amends #1;
  amended by #79: the tmpfiles lines are gone, and the installed
  tracer is the sign of a bootstrapped host).
  No iormesh program and no step the docs give creates, changes or
  removes a sudoers file on any host, the controller included.
  iormesh assumes instead that the SSH user of every traced host
  becomes root with `sudo -n`; who grants that, and how, is the
  host's administrator's business.
  - **Bootstrap** installs the tracer, the pinned key and the
    tmpfiles lines (#55), no rule. `-apply` is the ordinary way;
    without it the same steps are printed, contacting nothing. A
    host whose `sudo -n true` fails is refused. The `-user` flag,
    which only named the rule's user, is gone.
  - **Already bootstrapped** was the rule's presence. It is now
    `/etc/tmpfiles.d/iormesh.conf`, the last file bootstrap
    installs: there, bootstrap refuses and points at `deploy`;
    missing, a rerun starts over, after a failed bootstrap or on a
    host bootstrapped before #55 (its tracer and key are replaced
    by the controller's verified ones).
  - **Uninstall** (rm's last step) removes `/opt/iormesh` and the
    marked tmpfiles lines only. A rule that a bootstrap up to 0.5.0
    installed stays where it is: it names a binary in a root-owned
    directory, so left behind it grants nothing while the binary
    is gone, and the administrator removes it when they like.
  - **The tracer's gate stays** (`internal/cli/confine.go`): with
    `SUDO_UID` set the installed binary runs only the lifecycle
    subcommands, sessions keep their pinned paths, and `upgrade`
    installs only signed builds. Against a user with full sudo
    that is no privilege boundary. It keeps a wrong or hostile
    registry entry from becoming a root write, and it still bounds
    a user whose administrator allows them this binary only.
    Messages say "through sudo"; where older decisions say
    "through the sudoers rule", read the same.
  - **The cost**: whoever can log in as the SSH user, so whoever
    holds the operator's SSH key, is root on every traced host.
    Before, they could only run the tracer. The key and the
    account are to be guarded as root's.

  Rejected: keeping the rule as an option (`-apply -rule`) — the
  owner wants no sudoers file handled at all; removing old rules
  on uninstall — that is handling one; dropping the gate with the
  rule — it costs nothing and catches mistakes.

- **#79 One directory, `IORMESH_HOME`, holds everything** (owner,
  2026-12-17, task m45; amends #1, #55, #59 and #78, and the paths
  wherever an older decision names them). The tracer on a traced
  host installs and writes nothing outside its home, `/opt/iormesh`;
  iormeshctl keeps its files in its own, `~/.iormesh`, and needs no
  root and no root-owned directory on the controller. The variable
  `IORMESH_HOME` overrides the home of the command it is set for.
  - **The tracer's home** holds `bin/`, `etc/` (the pinned key and
    root's setting of #59), `lib/` (the agent jar), `traces/`,
    `spool/`, `run/` and `staging/`. `internal/hostlayout` is the
    one source of these paths. A home is an absolute, clean path of
    `[A-Za-z0-9._/-]` and no directory of the system's (`/`,
    `/usr`, `/home`, `/opt`, …); it may lie in a home directory.
  - **The controller's home** holds, flat, `servers.yaml`,
    `routes.yaml`, `minisign.pub`, `services.db`, `hosts.json`,
    `routes-discovered.json`, `deployed.json`, `store/` (the
    collected traces), `builds/` and `ssh/` (the control sockets;
    `internal/ctlhome`). `store/` is not called `traces/`, so one
    directory can be both homes. It is made 0700 on the first write.
    Every path flag still wins. Where the home's path is too long
    for a unix socket (104 bytes), the sockets go to
    `$XDG_CACHE_HOME/iormesh/ssh` as before, on macOS to
    `~/.iormesh/ssh`.
  - **Nothing is moved.** Where a file is missing in the home but
    there in `~/.config/iormesh` or `~/.local/share/iormesh`, a
    command that needs it stops and prints the `mkdir` and `mv`
    commands: going on would look like an empty registry.
  - **Another home for a host** is the registry entry's `home:`,
    set by `iormeshctl add -home DIR`; without it the home is
    `/opt/iormesh` and the registry stays as it was, byte for byte.
    `IORMESH_HOME` on an iormeshctl command never changes a host's
    home. iormeshctl runs the tracer of such a host as `sudo -n env
    IORMESH_HOME=DIR DIR/bin/iormesh …`; the default home's command
    line is unchanged.
  - **A bare `sudo DIR/bin/iormesh`** lost the variable to sudo's
    `env_reset`. The installed binary then takes the home it lies
    in: `DIR/bin/iormesh` beside `DIR/etc/minisign.pub`, which no
    build tree has. Any other binary works in `/opt/iormesh`.
    Through sudo an installed binary refuses a variable that names
    another home than its own; one that names its own through a
    symlink gets the binary's path. `start` hands the home to its unit
    with `systemd-run --setenv`.
  - **The claims' lock** (#55) is `HOME/run/follow.lock`. `run/` is
    root's, 0700, and made when needed; the file persists, so no
    boot-time rule is needed and `/etc/tmpfiles.d/iormesh.conf` is
    no longer installed. `uninstall` still removes one that an
    older bootstrap marked as its own. Two sessions with different
    lock files — one started by a release up to 0.5.0 and one by a
    later one, or two homes on one host — follow no new peer while
    both run, by #55's rule on mount namespaces: stop the old one.
  - **The agents' spool** is `HOME/spool/<project>`. `/run` was a
    tmpfs. The rings are mapped files, and on a disk their writes
    would cost writeback and could stall a traced JVM. So a
    confined session with a spool mounts a tmpfs (`nosuid`,
    `nodev`, `noexec`, `mode=0755`, `size=20%`) at `HOME/spool`
    unless one is there. Check and mount run under a `flock` on
    `run/`, which no user can open, so two starts never stack
    mounts. It is gone after a reboot and made again by the next
    start; `uninstall` unmounts it, lazily while a JVM still maps a
    ring. A `run -spool DIR` of root's outside the gate stays free.
  - **Root's setting** (#59) is `HOME/etc/confined-follow-local`,
    with the same checks on the file and every directory above it.
    The old `/etc/iormesh/confined-follow-local` is not read.
  - **Staging** is `HOME/staging`, 0700, the SSH user's (`sudo -n
    install -d -o UID`, the uid from a plain `id -u`), in place of
    `~/.iormesh/staging` on the host, so bootstrap makes the home
    before it pushes. Deploy runs that one command beside the
    tracer too, so a sudo rule for the binary alone no longer
    suffices for a deploy; #78 assumes full sudo.
  - **Already bootstrapped** is now the installed tracer binary.
    Bootstrap places the pinned key first and the binary last; then
    `upgrade` verifies both and the layout, and `status` proves
    sudo. A host where only these last two failed counts as
    bootstrapped: deploy's own `upgrade` reports the same fault.
  - **Uninstall** never deletes a directory as a tree. It removes,
    in the seven directories, in each project's and in its
    `ready/`, only files with the names iormesh gives them, then
    each directory and the home if they are empty, and names what
    it left. So `IORMESH_HOME=/home/ops` by mistake, or a
    directory shared with the controller's files, loses nothing
    foreign. The home and its seven directories may be volumes:
    they are emptied and stay. What is mounted further below is
    left alone, a bind mount too (`statx` tells a mount point). A
    failure in one directory does not keep the rest from going,
    but then the tracer and its key stay, so that `uninstall` can
    be run again.
  - **The checks under a user's directory.** With the default home
    every directory above the tracer must be root's, as before.
    With another home the sudo caller may own the home and what is
    above it; `bin/`, `etc/`, `lib/`, `run/` and `spool/` stay
    root's. That keeps every *other* user out. It does not protect
    root from the SSH user, who can rename the whole home; that
    user has all of sudo anyway (#78). Where the administrator
    allows the account only this binary, keep `/opt/iormesh`: a
    rule for the binary alone does not cover `sudo env` either.
  - **SELinux.** systemd may not exec a file labelled
    `user_home_t`. When the home is not the default one and SELinux
    is on, `upgrade`, which bootstrap and deploy run, sets the
    binary's type to `bin_t`, or fails with the `chcon` command. A
    `restorecon` undoes it until the next upgrade, unless the
    host's policy names the path (`semanage fcontext`). Run on
    Rocky 9.9 ([record](../../testing/el9/one-home.md)).
  - **The Java agent needs a reachable home.** Home directories are
    0700 on Rocky 9, so a JVM of another user can neither load the
    jar from `lib/` nor write a ring. A session refuses, at its
    start or per JVM at its attach, naming the directory that shuts
    the JVM's user out and `/opt/iormesh` as the way out; it judges
    by the path's modes for the JVM's uid and groups. `start` warns
    where the spool is closed to other users. iormesh never changes
    the mode of a user's directory.
  - **Exceptions**, by design: a container's own mounts (the pods'
    data volume, the files staged in a container, its `/tmp` for an
    attach); systemd's transient unit and the journal; what a
    root-run foreground `iormesh run` is told with `-out`,
    `-trace-dir` or `-spool`.

  Rejected: `/opt/iormesh/ctl` for the controller — it needs sudo
  and a root-made directory on a laptop (the owner's first wish,
  withdrawn the same day); moving the old files without asking — a
  registry in use would change place under a running timer; a plain
  directory as the spool — the writeback above; trusting any
  binary's parent as its home — a build in `bin/` of a source tree
  would take that tree for one; a tmpfs unit or an fstab line for
  the spool — files outside the home.

- **#84 No trace is written to a drive that is 95% used, and iormeshctl
  says so.** The owner's rule: iormesh must never fill a drive. #17's
  watchdog stopped at 90%, but `-disk-limit 0` or `100` turned it off, a
  run with `-out` alone had none, nothing bounded the controller's
  drive, and the stop read as one more end reason.
  - *95% is a ceiling, not a default only.* `-disk-limit` can lower it;
    0 means the ceiling and more than 95 is refused. The default moves
    from 90 to 95. The free-bytes floor (256 MiB) stays beside it, and
    may still be turned off.
  - *Between two checks* (5 s) a burst could still fill a small drive,
    so 4 MiB of new events ask for a check too. After the stop a run
    writes only what it has buffered, a few MiB: the last segment has to
    be whole to be of use.
  - *Pods too.* Their `-disk-limit 0` left the node's fullness to the
    kubelet. The node's drive is a drive: its tracers stop at 95% now,
    and wait there as they do at their byte cap. The kubelet evicts at
    90% by default, so a healthy node never gets there.
  - *The controller.* `collect` fetches nothing at the ceiling and stops
    a running fetch there; what it did not fetch stays on the server.
    An rsync needs a moment to end, so one onto a drive under 50 GiB is
    held to 2% of the drive a second. Without that, a fetch over a fast
    link filled a 265 MB drive before it had stopped.
    `build` does not start.
  - *An ERROR, not a note.* `status` puts `ERROR:` and the numbers first
    in the NOTE and exits 1, for a session the limit ended (state.json's
    `end_detail`) and for a drive that is at the ceiling now
    (`disk_error`): a run refused at its start leaves no state behind.
  - *No switch for tests.* On a machine that is 95% used the integration
    tests end as `disk_limit`. A switch would be the way around the rule.
  Rejected: deleting the oldest segments to go on tracing, which loses
  data nobody has seen.
