# Decided — following local peers

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).

- **#45 A session follows its targets' local peers** — task cq4,
  2026-11-29. A session traced only its targets and their forked
  children, so a connection to another process of the same server
  stayed `unresolved`. `iormeshctl expand` (M6) is a different
  feature, for peers on other hosts, and does not change.

  **The owner's words**, all of 2026-11-29: "automatically follow
  all local"; "but with the option to opt-out"; "also trace all
  directions by default."; "also over its own IP address which may
  not be loopback to be traced. check eth0, bond0 and other common
  network interfaces."; "auto detect loops, e.g. when a local
  process is already traced." Everything below is the
  orchestrator's and the implementer's reading of them, not the
  owner's text.

  **Status.** Decided before the code. Following does not ship on
  by default until the claims between sessions (below) work and are
  tested; until then this entry describes the goal, not a release.

  - **The switch.** `iormesh run` follows in every target mode.
    `-follow-local=false` turns it off for the whole session, and
    the session then behaves and costs as it did before. The
    opt-out also works as a tracer flag of a registry entry
    (`iormeshctl add … HOST -follow-local=false`). The session's
    start line says whether following is on and how to turn it
    off. There are no per-process exclusion patterns: nobody asked
    for them.
  - **Who is followed.** Any program, any uid, at every hop.
    `-follow-local-hops` and `-follow-local-max` are optional
    limits; 0, the default, is no limit. Forked children of a
    followed process are traced as any target's are and are not
    counted by the max. The consequence is documented, not
    hidden: a shared database, proxy or resolver pulls in its
    other local clients and, through them, possibly most of the
    server.
  - **Both directions, at every hop.** Outbound: a traced process
    connects, and the peer is the holder of the listener that
    accepts it. Resolving the listener rather than the live
    connection makes short connections work. Inbound: a local
    process connects to a traced one, and the peer is the holder
    of the live socket with the reversed 4-tuple. A client gone
    before the lookup is not guessed; its connection stays
    unresolved. Connections open before the session or before an
    adoption count too (the seeded sockets, #35): a pool may
    never connect again. The triggers are the TCP state records
    the kernel side already sends, so no BPF change is needed.
  - **What "local" means.** An address is local if the network
    namespace of the traced process that saw the connection owns
    it; the interface's name and type decide nothing. The sources
    are the kernel's own, read through `/proc/<pid>/net`: the
    `/32 host LOCAL` entries of `fib_trie`'s Local and Main tables
    for IPv4, `if_inet6` for IPv6, and 127.0.0.0/8 and ::1.
    `fib_trie` holds every address of every interface —
    secondary, VIP, bond, VLAN, bridge, veth, wireless, tunnel —
    without entering the namespace. A wider local route (AnyIP)
    and an address found only in another table, such as a VRF's,
    are not proof and are not followed. A link-local IPv6 address
    counts only if exactly one interface owns it, since the
    records carry no scope id. The tables are read for each
    lookup and not kept from the start of the session, so a new
    address counts and a VIP that moved away stops counting.
  - **The peer must be proven.** A remote address never matches a
    local listener on the same port. While the connection lives,
    its other end must be in that namespace's own socket table
    with the mirrored 4-tuple; a live connection without it goes
    through NAT, a proxy or another namespace and is not
    followed. A connection already closed is accepted only if NAT
    is ruled out: conntrack is not loaded or tracks nothing in
    the namespace, or its entry's reply tuple is the plain
    mirror; and IPVS is not loaded. Otherwise nothing is
    guessed. A specific bind is preferred over a wildcard and
    IPv4 over dual-stack, as the kernel does; sockets of equal
    rank are one `SO_REUSEPORT` group only under one uid, else
    the owner is ambiguous and nothing is adopted. TPROXY,
    `sk_lookup` and tc redirects are not visible to these checks;
    that is a documented limit.
  - **UDP** is followed only if it can be done soundly: exactly
    one local socket matches. Otherwise it is left out and the
    docs say why. Unix sockets and pipes are not network traffic
    and are out of scope.
  - **Never followed**, which is not an allowlist: service
    managers (#23), any iormesh tracer, kernel-owned sockets, and
    the controller's SSH/rsync transport by `expand`'s rule
    (port 22, and its ssh, sshd, rsync, scp and sftp-server
    names): following sshd would pull in every login shell. A
    socket only systemd holds adopts nothing until a service
    holds it.
  - **Loops, within a session.** The visited set is keyed by
    process incarnation (pid and start time), never by pid alone,
    and covers targets, pattern matches, children and followed
    processes. Each incarnation gets one adoption, one attach
    event, at most one agent load sequence and one slot of the
    max. A peer already traced is not a refusal and prints
    nothing. A hop count is the shortest distance to a target: a
    shorter path found later lowers it and re-checks what the
    limit refused there and below. Hops only go down and hop 0
    stays 0, so this ends, and with only the hop limit set the
    result does not depend on the order of discovery. The max is
    first come, first served; a restarted process may take its
    dead predecessor's slot. Exited incarnations are forgotten.
  - **Between sessions on one host.** Two sessions must not
    follow one process or each other's targets: its events would
    be recorded twice, and an agent ring is consumed by its
    reader (#27), so two readers would each lose records. The
    intended design is a host-wide claim per incarnation made of
    kernel-held locks on a file only root can open: atomic,
    released by the kernel when a session dies (`kill -9`
    included), and closed to unprivileged users. An automatic
    follow never takes a process another session claims. An
    explicit target always works as today: the following session
    yields, and the ring is opened only once the other reader
    has let go. Overlapping explicit targets keep today's
    behaviour. What two sessions on one process do today is
    tested first, and this entry is amended with the result.
    Pods that share no lock file cannot see each other's claims;
    that is a documented limit.
  - **Cost.** A traced connect never starts a `/proc` scan in the
    trace loop. One worker takes a bounded, deduplicated queue
    (network namespace, address and port, rate-limited, not
    dropped), and only the session's goroutine changes session
    state. Overflow, a full `target_map` and the other bounds
    that protect the tracer are named on stderr and never end
    the session or cost an existing target. stderr lines name
    pids and addresses only, never an argv.
  - **With `-agent`** every followed JVM gets the late attach,
    under the existing trust checks. Following can so load the
    agent into JVMs of other users and services.
  - **Session end.** Followed processes never keep a `-pid` or
    `-listen-port` session alive, and a restarted port owner's
    grace starts when the hop-0 processes are gone. A pattern
    session still ends only by its duration or a stop, and keeps
    its followed processes until then. A process that is both a
    target and followed is hop 0.
  - **Confined sessions** (`start`, and `run` through the sudoers
    rule) do not follow, and their user cannot turn it on;
    `-follow-local=false` only restricts and is accepted. The
    start output says that following is off and why. The shipped
    rule allows every argument, so under it a user can already
    trace any process. But a site may have written a narrower
    rule, such as one fixed `-pattern`, and following would reach
    past it; the tracer cannot see which rule let it run. No
    rule, check or grant is widened. *Open question for the
    owner:* whether root should be able to allow following for
    confined sessions, and where that setting would live. Every
    `iormeshctl deploy` is confined, so until then deployed
    sessions do not follow.

  Rejected: an opt-in with an allowlist and small default limits
  (the first design; the owner's words replaced it); outbound
  only (likewise); deciding by interface name — a name proves
  nothing about who owns the address; matching listeners by port
  alone, or in the tracer's own namespace — a remote peer's port
  would match a local service; a list of addresses kept from the
  start of the session — DHCP and VIP failover change it; a
  visited set keyed by pid — a reused pid would pass for the old
  process; pid files as claims — they go stale after a
  `kill -9`; abstract unix sockets as claims — any user can bind
  one first and block a session.
