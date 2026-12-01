# Decided — following local peers

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).
#48 (at the end) builds #45's classes and their budget.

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
    sessions do not follow. The orchestrator is asking the owner.

  **Amended (design review, 2026-11-29, before the default is
  turned on).** The orchestrator accepted these points; where they
  differ from the text above, they replace it. Each is built in a
  commit of its own, and turning the default on is the last one.

  - **The proven peer is the live socket's holder.** An accepted
    connection may be held by another process than its listener:
    a server that forks for each connection, or an old and a new
    instance side by side. While the mirrored socket is live and
    has an inode, its holders are the peer. The listener's
    holders are used only for a connection that is closed or not
    accepted yet, and never when the mirror says otherwise.
  - **Room for explicit targets.** The kernel adds forked children
    to `target_map` too. Processes there are explicit or
    followed, a class forks inherit; the followed ones have a
    budget the kernel enforces, so they never take the room of
    explicit targets, their children or a pattern's verdicts. A
    followed process that becomes an explicit target changes
    class with its descendants. A child lost to the budget is a
    named drop of its own. "All" means up to this bound.
    `target_hint_user` bits, so far never cleared, are cleared
    once no live target needs them.
    *After the phase 1 review, amended after the phase 2 one:* a
    process keeps the class of its ancestors, also when one between
    them exited before its fork record was handled. The session can
    learn of an exit, from its check every 200 ms or from a new
    process under the pid, before it handles the records that were
    queued. So every process that exits or is replaced keeps its
    name, hop and class until those are handled: until its exit
    record is or, if that is lost, until a mark asked for after its
    end has come, and for 5 s more. A target is kept until it has
    ended, too. A record belongs to the latest process of its pid
    that had started by then; in the clock tick in which the pid's
    next process started, to the earlier one while its records are
    not all handled. So a process taken on under a reused pid is
    not credited with the old one's forks or connections, and the
    other way round, also if the old one's exit record was lost. A
    fork record made before the pid's present process started, and
    the exit record of a pid's earlier process, never end that
    present one, whether the session follows or not. A child whose
    parent is not known, because its fork record was lost, still
    counts as a target's; only the kernel's class can say otherwise.
    *Amended by #48:* the kernel's class says it now, not the parent.
    *Corrected after the third review:* these rules are only about
    what the session keeps itself: hops, classes, lookups and which
    processes live. The trace can still mix the two processes. A
    late fork record of a followed peer can also reset its state
    and make it a target. Both are open until the kernel gives the
    order (#46).
  - **One guard for every adoption.** Every way into the session
    (start, pattern, port, followed) checks the incarnation
    first. Making a process it traces already a target never
    resets its state, attaches it again or loads the agent again.
    A followed process's exec is still matched against the
    pattern.
  - **Lookups.** A round reads each namespace's tables once and
    makes one fd pass. It skips a connection whose other end the
    session traces already. Address ownership may be cached for a
    short, documented time, and negative results by incarnation,
    bounded and expiring. Holders are checked again, so a reused
    inode is no match. A lookup uses the namespace the connection
    was made in, or none. Sockets are seeded once per round, off
    the trace loop if that is free of races.
  - **Which namespace (amended in phase 2).** A child's namespace
    cannot be inherited from its parent: any thread may unshare,
    setns or fork, and `/proc/<pid>/net` shows only the leader's
    namespace. So the kernel names it: a socket's state changes
    and its accept snapshot carry its own namespace's inode, which
    amends "no BPF change is needed" above. A lookup reads that
    namespace through the process or one of its three nearest
    traced ancestors, while it is the same process and in exactly
    that namespace, else not at all. This also covers a child gone
    before its fork record is handled. A connection open before
    the session names no namespace; the process's own counts if
    it holds the socket listed there for its end. *After the
    phase 2 review:* the same holds where the kernel or its BTF
    lacks the fields of that namespace. Each is read behind its own
    check that it exists, which the compiled programs cannot go
    around, so the tracer still loads and the records carry 0,
    which means unknown. *A known limit:* the number can be reused.
    If a namespace is gone before a connection's lookup, and the
    process it is looked up through has moved to a new one with the
    same number, that one counts as the same. Following then needs
    it to have the connection's exact addresses and ports too, so
    it can follow a wrong process only if all of that meets.
  - **Owning an address is not enough (phase 1 review).** This
    replaces what the text above says about link-local addresses
    and closed connections. That the namespace owns the remote
    address does not say the connection used it: a gateway can
    have the same link-local address on another link, and a
    device-bound socket, a VRF or a policy rule can send a packet
    for any owned address elsewhere.
    - A *live* connection needs its exact mirrored socket, and
      only one. For IPv6 link-local addresses, both ends must also
      belong to one and the same interface, and no other may have
      either. The kernel lets a link-local source out only on the
      link that has it, so that is the connection's link.
    - A *closed* connection, without a mirrored socket, leads to
      the listener only if its remote address is loopback or both
      ends have the same address. A remote host would send its
      replies for that address to itself. For a link-local address,
      no listener is ever used, also while the connection is not
      accepted yet. Short connections between two different
      addresses of one host are missed.
    - An IPv6 address counts unless duplicate detection failed
      (`IFA_F_DADFAILED`), or it is tentative (`IFA_F_TENTATIVE`)
      and not optimistic (`IFA_F_OPTIMISTIC`), as the kernel
      judges (`__ipv6_chk_addr_and_flags`, Linux 5.14). A
      deprecated address still counts. `if_inet6` shows these
      flags.
    - An empty conntrack table is proof against NAT only within
      2 s of the connection's record, before an entry expires by
      the kernel's defaults (10 s for a reset one). A site that
      sets shorter timeouts is a documented limit.
  - **Lookup costs (phase 2).** Two ends seen within 5 s in one
    namespace, both of traced processes, are linked without a
    lookup. A connection an acceptor passed to an untraced process
    (SCM_RIGHTS) is then missed; a documented limit. Only remote
    verdicts are kept, per namespace and address, for 1 s: an
    address that moved away counts as remote at once, one that was
    remote and is added later counts after at most 1 s. Failures
    are kept for 1 s per asking incarnation. Each cache holds 1024
    entries. After a search of the fd tables the sockets are read
    again. A lookup whose sockets changed is repeated once, then
    dropped. *After the phase 1 review:* the worker's limit of a
    fifth of one CPU is enforced on its own thread's measured CPU
    time, without a longest rest, also within a round and up to
    its end; one fd table or one namespace's tables are read
    without a break. A round takes at most 256 connections. A
    search reads each fd table once, and a holder's once more. A
    live connection's end is always searched for: no cache can
    know that no other process holds it too. Only a listener's
    holders are kept, for 10 s.
  - **One reader per ring.** A reader takes an exclusive,
    non-blocking lock (flock) on the open ring file it has
    checked, before it bumps the ring's epoch, and keeps it while
    it reads. Without the lock it changes nothing. *Corrected
    after the phase 1 review:* the lock is taken when the session
    accepts the ring of a process it traces, not when it finds
    it. A ring only waiting there was locked, which kept another
    session from its JVM with following off too. Accepting checks
    the open file again. A busy ring waits and is named once.
    *Decided for the hand-over phase:* the flock stays. A JVM's
    own user can hold it, or truncate the ring, and so block the
    reading of their own JVM's ring: an accepted exception.
    Hand-over requests use root-only state, so no other user can
    block or start anything.
  - **Agent attaches.** Followed JVMs have their own bounded and
    retried budget. Explicit targets and their restarts have
    reserved slots, so followed ones cannot starve them.
  - **Claims.** This replaces the byte-range claims above. What a
    session traces is what its kernel `target_map` holds, forked
    children included, and that ends with the session, also after
    `kill -9`. A session decides and inserts under a non-blocking
    lock on a root-only file. It finds other sessions' maps by BPF
    map id and trusts one only if a live iormesh tracer of root,
    checked as such, holds exactly that map id: where
    unprivileged BPF is allowed, anyone can copy a map's name or
    contents. Pids are translated between PID namespaces, or the
    map is not used. If it cannot look, the session follows
    nothing and says so once. No capability is added. Explicit
    targets never wait for the lock.
  - **An explicit session is not harmed.** It may trace a process
    another session follows, as overlapping explicit sessions do,
    and the build must count nothing twice. It must keep the Java
    attribution it would have had if nothing had followed the
    JVM, although the agent keeps the first load's spool: a
    session that only follows a JVM closes its ring on request,
    without unlinking it, and frees the lock; the explicit
    session then finds and checks the JVM's real ring and reads
    it. A confined session may do so only for a JVM it explicitly
    traces and gains no other file access. No file a user can
    write may start or block a handover. *This is a condition for
    turning the default on.* If it cannot be made sound, the work
    stops, and only the owner can choose a weaker rule.
  - **The final drain (phase 1 review, replaced after the phase 2
    one).** A process does not stop making records when it exits.
    The kernel sets `PF_EXITING` first, then runs the exit
    tracepoint, then closes the files, and makes the thread a
    zombie last (6.16 `kernel/exit.c`; 5.14's was not read). Its
    sockets change state on their own even after that, and their
    records name it. The end has three parts:
    1. The session traces on until every target, its children too,
       *has ended*: it is gone, or its pid is another process's, or
       its leader is a zombie and the group's only thread. One read
       of `/proc/<pid>/stat` shows both, the state first and the
       thread count under the group's lock, or 0 if the thread was
       released by then, which proves nothing (5.14
       `fs/proc/array.c`). A zombie leader with other threads has
       not ended. Nor does it wait for exit records, which may be
       lost. Then it asks for the tracer's mark. The kernel gives
       records their places in order and the reader takes them in
       order, so the mark comes after all the targets' own records.
       A target that a queued record reveals starts this over, or
       resumes the session if it runs.
    2. It stops tracing the processes it only follows, and the
       children they forked meanwhile, and waits for a second mark,
       behind their records.
    3. Only the targets' sockets can make records now. As without
       following, it ends after 300 ms without a state change of
       theirs, 2 s at most. The followed processes' sockets do not
       count. A record names a socket's process by its pid only, so
       one nobody knows any more counts as a target's, and one of a
       reused pid as the new process's.

    The first two parts are cut off after 30 s each, the third after
    2 s: a drop event, and a line on stderr that says what may be
    missing. Its 1 stands for an unknown number, perhaps none.
    Nothing says that a trace is complete, and these limits are
    left: records the kernel drops, or runs it skips, are counted
    where it can, but never recovered. A socket's later changes are
    not waited for; in FIN_WAIT2, for example, it may take minutes.
    The final snapshot has its state instead, and stderr says how
    many sockets were still closing. One that closes between the
    end of part 3 and that snapshot is missing in both, unnoticed. A
    thread a debugger keeps as a zombie, or one stuck while exiting,
    costs the 30 s. A session that does not follow drains as before.
    The drain after a signal or the duration is unchanged: it waits
    for no target's end.
  - **Pods are deployed sessions too (phase 1 review).** No
    confined start checks a pod's flags, so `iormeshctl` refuses
    every one that turns following on or limits it, for deploy and
    ensure; `-follow-local=false` is accepted. Each tracer
    container also gets `IORMESH_FOLLOW_LOCAL=false`: a debug
    tracer, the sidecar patch and the shipped debug profile. Any
    value but a true one turns the default off, garbage included;
    no value turns following on, and only an explicit
    `-follow-local` overrides it. A flag would break older images:
    an entry's image is pinned by digest, nothing matches it to a
    version, and a tracer older than the flag refuses it and never
    starts. It ignores the variable, and it never follows.
    *A condition for turning the default on:* a sidecar that is
    already there must not start following when only its image is
    updated. So a run with any of the pod's downward-API variables
    does not follow by default either. The commit that added the
    shipped manifests (01ce646) added these variables, so all their
    containers have them. A run a user starts by hand there cannot
    be told from a deployed one, so in a pod only the explicit flag
    turns following on. A hand-written container with none of the
    variables counts as a host; before the default is turned on,
    that limit has to be accepted or closed.
  - **Hops and order.** The result is independent of the order of
    discovery only for peers that can still be found: a refused
    inbound client that has gone cannot be found again. *After the
    phase 1 review:* at most 4096 peers that are not traced are
    remembered, whatever refused them. One more takes the place of
    the one known to run for longest, which then counts again only
    if another connection reveals it; stderr says so once. Peers
    that have exited are forgotten, 64 checked every 200 ms. So the
    order counts as soon as a running peer was dropped, and always
    with `-follow-local-max`, with too many traced processes, or
    when an adoption fails. A peer that was dropped before it was
    taken on is not taken on.
  - **Limits for an unprivileged user.** What such a user can
    cause (being followed, agent loads, CPU, memory, trace disk)
    is documented with the limit on each. stderr has one line
    per adoption, then summaries past a fixed number.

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

- **#48 The kernel gives each process its class** — task jq4,
  2026-11-30. It builds #45's "Room for explicit targets", and the
  class that #46 asks for. The session used to work out a child's
  class from its parent, which fails if the parent's records are
  lost or its pid is reused.

  - **Two maps are the class.** `target_map` holds the targets and
    the execs that wait for a verdict, with its 16384 entries, as
    before. `follow_map` holds the followed processes, and its 8192
    entries are their budget. `target_map` wins if a pid is in both,
    so nothing can lower a target to followed. Explicit targets and
    pattern matches go into `target_map`, followed peers into
    `follow_map`. An insert into one map never uses room of the
    other. If the session does not follow, a load-time constant
    removes the `follow_map` code, and the map has one entry.
  - **What the records say.** Bits 8 to 15 of the fork record's
    `scope_flags` and the exit record's `exit_flags`: 0 unknown, 1
    none, 2 target, 3 followed. Any other value, and an older
    record, means unknown. No record grows. An exit record has the
    class of the process's entry, or unknown if it has none by then.
    A fork record has the class of this table. One that only says
    that the creator's fd table is shared has unknown, as its child
    has no class.

    | the creator's entry | what it proves | what the hook does | class |
    | --- | --- | --- | --- |
    | target | the child is a target's, unless the entry is stale | puts the child into `target_map` | target |
    | only in `follow_map` | it is a followed one's, with the same limit | puts the child into `follow_map`, but keeps one that is a target | followed, or the target class kept |
    | a pending verdict | nothing, it may become a target | raises a followed child to a target, adds no other | unknown |
    | none, hint bit set | it may have been removed, refused, or not fitted | the same | unknown |
    | none, no hint bit, pid above 1 | it had no entry since the bit was last cleared, but it can still descend from a target (below) | the same | unknown |
    | none, no hint bit, pid 1 | the namespace's first process has no parent in it, and it had no entry itself | leaves the child as it is | none |

    A creator outside the tracer's PID namespace makes no record, as
    before. `none` says nothing about the child, which keeps the
    class the session gave it. Unknown counts as a target, as today,
    in the session and, if the child has an entry, in the kernel.
  - **Why only pid 1 gives `none`.** The kernel can skip the fork
    hook, for example if a task was preempted in a `bpf()` map call
    on that CPU ([dispatch.c](../../../internal/c/dispatch.c)). A
    target's child then has neither an entry nor a bit. If it forks
    a peer that the session has just taken on, `none` would leave
    that peer followed, and the session could end while it runs. No
    skip is needed if the budget refuses R and R forks S: S has no
    bit either. The kernel also has no count of skipped runs that
    is there on every version. Telling the rest apart needs a start
    bound (kq4).
  - **A child that already has an entry.** Before its fork hook, only
    the session can have added one for the new child, as it has not
    run yet. Anything else is the pid's earlier process's.
    - *Target creator:* the child is in `target_map` afterwards, and
      any followed entry goes. If `target_map` is full, the followed
      entry goes as well, also one that an unknown creator raises. The
      child is lost, counted like today, and has no fork record. A
      wrong class would last.
    - *Followed creator, pending child:* a child that has not run
      cannot have exec'd, so the pending entry is the earlier
      process's. The child becomes followed and is traced. The
      pending entry stays until its verdict. *Corrected before the
      code:* the hook was to remove it. That could remove an explicit
      target that replaced it after the hook looked, as BPF has no
      conditional delete. A match is still applied to the new
      process, as before (#46, kq4). *Corrected after the code:* it
      also got the earlier process's gap. A followed process has none.
    - *Followed creator, target child:* the entry can be new
      (explicit) or stale. The kernel cannot tell, so it stays, and
      the record says target. A stale entry decides the class here.
      So does one if the creator has no entry. **Open until kq4's
      start bounds.**
  - **Races.** Each map operation is atomic, and each order below has
    no moment without an entry.
    - *Explicit target or verdict against followed:* `target_map`
      first, then remove from `follow_map`. A reader looks in
      `target_map`, `follow_map`, and `target_map` again. On a
      weakly ordered CPU, those loads have no barrier between them,
      so this is shown only for x86.
    - *Session adds a peer:* it looks in `target_map`, inserts into
      `follow_map` only if there is no entry, and looks in
      `target_map` again. If a target entry appeared, its own insert
      is undone, and the peer waits for its records. If it appears
      later, it wins. *Added before the code:* the fork hook does the
      same for a followed creator's child. Without the second look,
      an explicit insert in between would find nothing to remove. The
      followed entry would stay, and use up the budget for a target.
    - *Exec watch:* a pending entry does not stop a followed process
      from being traced. A match makes it a target, a dismissal
      leaves it followed.
    - *Exit:* both entries go. The hint bit is cleared by the thread
      that removed the `target_map` entry, or the `follow_map` one if
      there was no other. Two threads that both see the process dead
      clear it once. A session insert between their checks can still
      make both clear it. Today's code has that gap, too.
  - **Order.** The fork hook reserves its record, reads the creator's
    class, inserts the child, and then submits. Trial fq4 proved this
    with a promotion that changes the class before it reserves its
    own record, as long as neither record is lost. oq4 has to keep
    that order. A first look skips the reserve if neither creator nor
    child has an entry, as that would cost each fork on the host
    space in the ring. So a process that gets its first entry after
    that look does not pass it on for this fork, as today. If the
    ring is full, the child still gets its entry, and a record that
    was due is counted as lost.
  - **Why a second map.** v5.14's `hashtab.c` gives a preallocated
    hash exactly `max_entries` elements, and an insert takes one
    under its bucket's lock or fails with `E2BIG`. Replacing an
    element takes none, and a delete gives one back at once, only
    once. So there is no count that could drift. Followed entries
    that a lost exit run leaves behind use up the budget until
    their pid is used again, but never a target's room.
    *Rejected:* one map and a counter. A delete does not return the
    value it removed, so a read first can free the wrong class if the
    session promotes the process in between. The check and the add
    need one atomic step, which has no form in the object's oldest
    feature set (a fetching add needs 5.12). Userspace cannot change
    the map and the counter together. A spin lock would do all that,
    but is not allowed in these programs (fq4). A followed entry with
    a second entry as its token has the same gap.
  - **The limit** is 8192. It was the number of traced processes at
    which a session stopped following. Now only followed processes
    count, so many targets no longer stop it. The map needs 8192 x 64
    bytes for elements and 8192 x 16 for buckets, 640 KiB, plus one
    spare element per CPU (from v5.14's structures). A session that
    does not follow has one entry.
  - **Cost (#25).** The hint is still first, so a syscall of a process
    without a bit needs no lookup. A new thread of an untraced one
    costs one more hint check, also without following. With following,
    a target costs one lookup per syscall record, a followed process
    two, and one with a bit but no entry three. Nothing was timed
    (uq4). Static counts, and all that differs without following, are
    in [sockets.md](../../testing/sockets.md#classes-of-processes-task-jq4-2026-12-01).
  - **A refused child** is a `follow_limit` drop, with a counter of
    its own: a line on stderr and a count in the summary. Only
    `E2BIG` from `follow_map` counts, once per direct child, as its
    own children are unknown to the kernel. It never was a traced
    process, so it is not a lost record. It is *not in the trace*:
    an older strict reader rejects an unknown `drop_reason`
    (`validateDropReason`), and a plain drop, which the accepted
    design wanted, would say that records were lost. If the session
    itself finds no room for a peer, it names that on stderr, and
    nothing else changes. No test fills 8192 entries, so no test has
    reached the limit in a real session.
  - **What the session does.** The class comes from the record, and
    the parent only gives the hop and the link used for lookups. A
    followed child has its parent's hop, as before. If that is
    unknown, its hop is too. It counts as past every hop limit, so
    with a limit its peers are not followed until a shorter path is
    found. Which of a pid's processes made a fork record within one
    clock tick is decided among those of the record's class only.
    A followed process that the session makes a target (a port's
    owner, or an exec that matches) keeps its kernel class until
    oq4. Until then, its children stay targets, as today, though
    their records say followed. *Added before the code:* if the
    session has put a running process into `target_map`, records of
    its children can have either class, as those it forked before
    may still be queued. Both kinds make the child a target, as it
    is the session, not the record, that made the parent one.
  - **Open, for kq4:**
    - `none` for creators other than pid 1, so #46's
      `TestAdoptedBeforeItsForkRecord` unless pid 1 made the child;
    - a stale followed entry, which makes the pid's next process a
      target if its creator is unknown; a stale target entry, which
      wins over followed; a match of a stale pending entry;
    - both socket conflicts of #46;
    - if the session removes the creator's entry and adds the child as
      followed, both while its fork hook runs, the record says unknown
      but the child's entry followed. Its children's hops are unknown.
  - **Left to others.** oq4: promotion with descendants and its
    record. nq4: the drain still removes followed processes one by
    one. **Not proven on el9:** nothing here was loaded or run there.
    The v5.14 source above is upstream's, not el9's.
