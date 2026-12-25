# Trace scope — what we trace and why

The mental-model inventory: an app needs more than file and
socket events to be understood. The decisions it cites are in
[decisions.md](decisions.md); the events it produces are described
in [output-contract.md](output-contract.md) and
[schema.md](schema.md).

Metadata only — nothing below is payload. Not all of it is on
by default (decision #7): files, sockets (TCP, unix, UDP) and
the lifecycle are; IPC, signals, poll/epoll and zero-copy are
event families `iormesh run -trace-families` adds (see
[schema.md](schema.md)). A run can also leave the file family
out, [network only](#network-only-runs).

- **Identity & lifecycle** — exec (exe, argv — redacted by
  policy), fork/clone, thread create/exit, comm/thread renames;
  PID incarnation ids so a reused PID is never confused with the
  old one. Sessions bound to a
  process-name pattern auto-detect restarts and follow the app
  to its new PID. Sessions bound to a listening port
  (`-listen-port`) follow the port to a restarted owner, within
  `-listen-grace`, if it runs the original owner's executable
  under a uid one of the original holders had, and still is the
  process the port listing saw (decision #23). A
  privilege-separated server — a root master and workers of the
  same binary under their own uid — is followed whole; another
  program that only inherited the listener fd is not. A restart
  onto an upgraded path (a JDK in a versioned directory,
  `.../25.0.5/bin/java` to `.../25.0.6/bin/java`) is followed
  if the executable keeps its base name, the uid is the same and
  it runs in the original's cgroup — its systemd unit or login
  session scope (no escalation: the uid must match); without a
  known cgroup only the exact path is followed (task kk4). A
  socket-activated port that only systemd holds — the service is
  idle, not running — starts a session with no target, also
  under `expand -apply` (task lk4): systemd itself is never a
  target, since tracing it would follow every service it spawns.
  The session pins the listening socket systemd holds and waits
  up to `-listen-grace` for the service systemd activates: a
  process that holds that very socket and runs in a `.service`
  unit of that manager (pid 1's units, or below a user manager's
  `user@UID.service` and running as that user, task el4) is
  adopted, and from then on followed like a start owner. A shell,
  another user's process or another unit's process holding a copy
  of the fd is refused and named on stderr. No activation within
  the grace ends the session; `-listen-grace 0` refuses the port
  at start as before. Not covered: `Accept=yes` sockets (each
  instance gets a connection, never the listener) and a socket
  unit restarted while the session waits. *Who exists, spawned
  by whom, for how long.*
- **Filesystem** — the full syscall surface, not just data
  movement: open/close, read/write/pread, stat family, create
  (open O_CREAT, creat, mkdir), delete (unlink/rmdir), rename &
  move (renameat2, cross-directory and cross-device),
  touch-style timestamps (utimensat/futimens), symlinks
  (symlink/readlink, lstat's no-follow distinction), hard links,
  truncate, chmod/chown, xattrs, zero-copy paths
  (sendfile/splice/copy_file_range). File mmaps (which JARs,
  libs, data files are mapped) are not traced yet.
  *What data is touched — and what happened to it structurally:
  files created, deleted, renamed, relinked, touched.*
- **Descriptor lifecycle** — dup/dup2/fcntl(F_DUPFD), fd
  inheritance across fork/exec, per-fd generation numbers.
  *Which fd is really which file/socket after aliasing or reuse.*
- **Network** — TCP lifecycle with full 4-tuples, read from the
  socket's state transitions rather than syscall arguments (so
  Java's non-blocking connects are covered), plus a
  NAT-tolerant join key (decision #26); connections a target
  already held when the session started (a keep-alive client, a
  connection pool) are seeded at the start with one initial
  snapshot per socket, which names the end's role — server when
  a listener holds its local port — so they become connections
  and edges without a reconnect (decision #35); UDP per-packet
  peers (sendto/recvfrom), the msghdr data calls
  sendmsg/recvmsg/sendmmsg/recvmmsg with their bytes (the mmsg
  calls' summed over their messages) and TCP sequence ranges
  (task oh4) and, on a datagram socket, their peer from the
  msghdr's `msg_name` — the mmsg calls' first message's, one
  per call (task nk4); their 8 handlers are on by default, and a
  sendmmsg/recvmmsg exit pays up to 1024 user-memory reads per
  call, one per message — heavy for UDP workloads that batch
  with them — poll/epoll wait registrations, DNS hostname↔IP
  maps (from the agent's hooks, decision #8), and ingress route
  maps for proxy hops that hide the peer. TLS
  peer identity is later (decision #8). *Who talks to whom,
  under what name — and which threads wait on what.*
- **HTTP/HTTPS** — method, scheme, host, path/URI, status,
  sizes, latency per request — captured at the Java HTTP
  client/server API boundary by the agent (so HTTPS included,
  nothing sniffed off the wire), sensitive headers and query
  params redacted by policy, path segments verbatim (decision
  #22; the controller's per-path counts fold ids into
  templates, task xh4). *What is actually
  said, at the level the mesh routes on.*
- **Local IPC** — pipes and socketpairs (both ends), unix stream
  connections (paired by the kernel), loopback TCP pairs and
  UDP flows joined locally. eventfd and shared memory are not
  traced yet. *Single-host edges a "mesh" would otherwise
  miss.*
- **Signals** — delivery with sender PID. *Who touched the
  process — e.g. which supervisor sent the SIGTERM.*
- **Java** — class↔JAR map, thread names (kernel TID ↔ Java
  thread), the Java stack at every I/O boundary as
  `class#method(file:line)` frames (line numbers when debug
  info is present), and the active OTEL span (trace/span ids) when the app is
  OpenTelemetry-instrumented. The agent instruments only the
  points where Java hands I/O to the kernel — never every
  method — so its cost follows the I/O rate. *The
  source-level truth every event above is annotated with.*
- **Non-Java processes** — traced in a degraded but explicit
  shape: files, sockets, IPC, signals and lifecycle, optional
  [stacks in their own language](code-stacks.md); no Java stacks, no http events, no
  agent-sourced hostnames. Their events are marked
  unattributed, so "not a JVM" never reads as "nothing
  happened". *Real meshes end at nginx, a database or a
  sidecar — the graph says so honestly.*

## Local edges

How the local IPC above becomes edges in the graph (M2 step 7): a
pipe or socketpair is one connection node, fused at creation,
joined by whoever inherits an end; a unix stream connection fuses
through the kernel's own pairing of its two sockets; UDP has no
connection, so its unit is the flow — one local/remote address
pair — whose two loopback sides fuse like TCP's ends, while a flow
to another host stays unresolved. A signal one traced process sends
another is a `signaled` edge; a kernel-raised one (timer, SIGCHLD)
has no sender.

## Following local peers

A session traces its targets and their forked children. By default
`iormesh run` also follows the processes of the same server that
its traced processes talk to over TCP, or over UDP where a connect
ties them (below), and theirs in turn (decision #45); the sessions
on one host keep out of each other's way (#55).
`-follow-local=false` turns it off for the whole session. It is
off by default where the session is deployed or runs in a
container (below), and the session's start line says whether it
follows, and if not, why. `iormeshctl expand` is another feature:
it proposes peers on other hosts.

- **Both directions.** A live connection leads to the process
  that holds its other end, also when that is a child the server
  forked for it, or an old instance beside the one that listens
  now. A connection a traced process made that is closed, or not
  accepted yet, leads to the listener. A client that is gone
  before the lookup is not guessed. Connections open before the
  session, or before a process was followed, count too.
- **Who.** Any program of any user, and its children from then
  on. *A shared database, proxy or resolver pulls in its other
  local clients and, through them, possibly most of the server.*
  `-follow-local-hops N` follows at most N connections away from
  a target, by the shortest path. A shorter path found later
  counts for the peers the limit refused, if they still run; one
  that exited meanwhile is missed. Only 4096 peers that are not
  followed are remembered. Past that, which stderr says once, an
  earlier one is forgotten until another connection reveals it,
  and what is followed then depends on the order of connections.
  `-follow-local-max N` follows at most N processes, not counting
  their children, first come, first served; when one exits, only
  the same app on the same port takes its place. 0,
  the default of both, is no limit. Each process is taken on
  once, however many connections, loops or directions reveal it.
- **What is local.** An address the traced process's own network
  namespace owns, on whatever interface: loopback, eth0, bond0, a
  VLAN, bridge or tunnel, a secondary address or a VIP. The
  kernel's tables decide: a VIP that moved away stops counting at
  once, and an added address counts at once, or within 1 s if a
  connection just found it remote. The kernel names the
  connection's namespace, so a short-lived child that has gone,
  or goes while the lookup reads through it, is looked up through
  a traced ancestor in that namespace, or not at all. If every
  such process exited before the read finished, the lookup is
  lost: stderr names the first, and the summary counts them
  (`peer lookups lost N`, decision #45). An IPv6
  address still under duplicate detection (unless optimistic),
  or one that failed it, does not count. IPv6
  link-local addresses count only if one interface alone has
  both, and only while the connection is accepted and open.
  Not proof, so not followed: a wider local route (AnyIP), and an
  address only in another routing table, as a VRF's may be.
- **Never guessed.** The other end must be proven to be there. A
  live connection whose other end is not in that namespace's
  socket table (NAT, a container proxy, another namespace) is not
  followed. One that closed already is followed only over
  loopback or if both its ends have one address, since otherwise
  it may have left the host (a device-bound socket, a VRF, a
  policy rule), and only if conntrack and IPVS rule NAT out. An
  empty conntrack table does so for 2 s; if a site lets entries
  expire sooner, it proves nothing. Nor is it followed if
  listeners of two
  users could own it. stderr names each such case once. The
  kernel's socket table can leave out a row while sockets close,
  so no peer is named on one read of it (decision #49). A
  redirect by TPROXY, `sk_lookup` or tc cannot be seen from these
  tables and is not detected. If traced processes have both ends,
  nothing is looked up, so an untraced worker that was passed the
  accepted socket (SCM_RIGHTS) is missed.
- **Never followed.** systemd and other tracers; ssh, sshd,
  rsync, scp and sftp-server, their connections and those of the
  SSH port, the controller's transport (following sshd would
  trace every login); sockets only the kernel holds. A listener
  only systemd holds is looked up for 10 s, so the service the
  connection starts is found.
- **How long.** Followed processes do not keep a `-pid` or
  `-listen-port` session going: it ends, or starts its grace, when
  its own targets are gone. It first waits, at most 30 s, until
  every thread of every target has ended and all the records they
  made themselves were read. Then one switch in the kernel stops
  tracing every followed process at once, their children included,
  and it reads, again at most 30 s, what those did until then
  (decision #53). The drain after a signal or the duration sets that
  switch too. Nothing new is followed from the switch on, and no
  drain judges a matching exec or moves a followed process to the
  targets in the kernel. A target's descendant the session learns
  of only in the drain still counts as a target in the session, but
  stays followed in the kernel, so the switch stops it. Last, at
  most 2 s, it waits until the targets' TCP sockets have changed
  no state for 300 ms. A limit that is reached, so that
  records may be missing, is said on stderr and in the trace (a
  drop event). A closed socket can wait much longer for its other
  end. It then has only its last state in the trace, not its close,
  and stderr says how many sockets that concerns. Records the
  kernel drops stay lost and are counted where it can. A target's
  child whose fork record was dropped is traced all the same: it
  joins the session at its activation record, and before a `-pid`
  or `-listen-port` session ends it runs the activation pass and
  waits for a mark behind it, so such a child that made no record
  yet keeps the session going. One the session still cannot place
  after three tries is named on stderr and counted, and the session
  ends without it (decisions.md #57). So nothing promises that a
  trace is complete. A pattern session keeps its
  followed processes until it ends. A followed process that
  restarts is found at its next connection with a traced one.
- **Bounds.** Lookups run beside the trace, on a thread of their
  own that rests four times as long as the CPU time it used, also
  within a long lookup, after each 100 ms. So over time it uses at
  most a fifth of a CPU, and on a host with many processes or
  sockets a peer waits longer. Reading one process's fd table or
  one namespace's tables is never interrupted, so one burst may be
  longer, and its rest too. The garbage collector's work is not
  counted. A round takes up to 256 connections; up to 4096 wait.
  The kernel traces at most 8192 followed processes, their
  children included, apart from the targets, which keep their own
  room. Past that, the session follows no more processes, and
  stderr says so once. New children of followed processes are then
  not traced. stderr names that once (`follow_limit`), unless the
  first one is refused just before the end. The summary at the end
  has their number, but not that of their own children. They were
  never traced, so they count as no lost records and are not in the
  trace. None of these limits ends the session.
- **A followed process that becomes a target** takes its descendants
  with it (decisions.md #52). It becomes one when its exec matches the
  `-pattern`, or when it becomes the new owner of a `-listen-port`
  session's port. The session then moves it and every descendant the
  kernel still follows to the targets' room, each checked against its
  own exact start, or the time of its fork before its first record:
  a later process of a reused pid is never moved. Nothing that
  following them has done is repeated: no attach event, seeding or
  agent load. Their new children are targets. The session knows a
  descendant also when its fork record was lost, as the first record
  of a followed process names its creator. Every `-pid` or
  `-listen-port` session runs one more activation pass when its last
  target is gone, with a mark after it (decisions.md #57), so such a
  descendant that has made no record yet shows itself; a port's
  grace starts at that pass. The exec event of the match carries
  `args.pattern` and links the process to the app; a port's new
  owner gets no such link (a port session names no app).
  If the new owner cannot be made a target, for example because the
  room for targets is full, the session ends at once, with an error
  that names it. A descendant that cannot be moved for that reason
  stays followed in the kernel, and its children use the followed
  processes' room: stderr names the first, the summary counts them,
  and the session goes on. A followed process activates its move at
  its own next event, which frees its room among the followed ones.
  *Known limits:* a process that the activation pass or the seeding
  activates as a target keeps its followed room until it exits; the
  activation pass does not activate the move of a process whose
  followed word is already active, its own next event does. When the
  followed room is full, a followed process's child still goes to the
  targets' room if an ancestor at most 8 steps up is a target; a chain
  longer than that, or broken by an exit, refuses it (`follow_limit`).
  The summary counts such a child among those refused, and the
  kernel does not say which it was: one the session still learns of
  (its pid had a live word of an earlier process, so its fork record
  came) is moved to the targets and traced after all, which the
  `follow_limit` line allows for.

stderr names each followed process once, with its pid, hop and the
connection that revealed it, never its command line. It names the
first 256 so, then says `further followed processes are not named;
the summary counts them`; the summary at the end says `local peers
followed N` (task uq4). `following pid
N (hop H)` comes after the session has looked for the sockets the
process had open. It looks once for all processes it took on in one
turn of its loop, beside the loop, which reads records meanwhile: at
most one look runs and one waits (decisions.md #54); one look reads
the host's whole file table, a few milliseconds on a laptop. If you
want such a connection in the trace, keep it open until that line (a
socket may still be missed without a count, task 3s4). If that look
failed or did not happen, as the session ends with an error, stderr
says why, and the line is
`following pid N, but connections it had open may be missing (hop
H)`. In both cases the process may have exited by then.

TCP and UDP are followed, not unix sockets or pipes, which are not
network traffic. A UDP peer is followed only where a connect ties
the two sockets ([decisions #56](decisions/decided/following/udp.md)):
- both are connected to each other, at any address the namespace owns;
- the traced process's socket is connected to a service, and the
  service's socket is the one the kernel hands its datagrams to; or
- a client's socket is connected to the traced process's socket, and
  that socket is the one the kernel hands the client's datagrams to.

The last two hold only over loopback or with one address at both
ends, which a client that binds no address has at the host's own
addresses, eth0's and a VIP's among them. Several sockets count as one
peer when the same processes hold each, as a server with one
`SO_REUSEPORT` socket per thread has. NAT must be ruled out, as for a
closed TCP connection. *Not followed, and why:* neither socket
connected (a `sendto` client of a `recvfrom` server, statsd, syslog):
nothing in the kernel ties the two, and a socket that takes a closed
one's port looks the same; multicast and broadcast; sockets of
different processes the kernel may pick from; two different own
addresses without the mirror. A connected socket that only writes and
reads shows the session its connect alone, so its lookup is repeated
for up to 10 s until the flow is proven. The datagram that revealed a
peer is only in the traced process's part of the trace.

A connection open before its process was followed is fused only if
its socket was still open when the session looked, and that was
within the 5 s fuse window (shorter where the session cut it short
to bound its memory, which its last line counts: docs/decisions.md
#66). A short connection can close before
that, even if it revealed the process and the process was found in
time. It then has only one end in the trace, and nothing says so or
counts it. *This cannot be ruled out*: a socket can always close
before the session looks. What the process did before it was
followed is not in the trace.

A session never follows a process another live session on the host
traces, as a target, a child of one, or a followed process
([decisions #55](decisions/decided/following/claims.md)). It says
`not following pid N: another iormesh session traces it`. It looks
at the other sessions' kernel maps under a lock file only root can
open, `/opt/iormesh/run/follow.lock` (`run/` of its home, decision
#79); a session killed with `kill -9` leaves nothing behind. If it
cannot look (the lock file is unsafe, another session follows from
another mount namespace, from another home or with a release up to
0.5.0, it runs in a PID namespace below another session), it
follows nothing new and says `following no new local peer for now:
…` once; its targets are traced as always. Explicit targets are not
affected: two sessions may still both target one process, and one
may target a process another follows; a `-pid` start target or a
`-pattern` match taken while another session follows that process
overlaps the follow, and both trace it. "Never" has two more gaps,
which #55 accepts: a child forked with `CLONE_PARENT`, and a child
whose creator was preempted between entering the process table and
its session's fork hook for longer than one round, can be followed
by a second session too.

With the agent, only one session reads a JVM's ring at a time, and
the agent keeps the spool it was first loaded with
([decision #58](decisions/decided/following/handover.md)). A
session that only follows a JVM gives its ring up to a session that
traces the JVM as a target, at its next tick (200 ms), and says
`java ring of pid N handed over …`; it takes it back once no session
targets the JVM (`… read again …`). Meanwhile its events of that JVM
are unattributed and counted in its summary (`handed over N`). The
targeting session finds the ring among the JVM's own mappings, in
whatever spool it lives, and reads it; so does any session whose
JVM got the agent from another project's session, ended, killed or
running. The window in which the target's session misses the JVM's
Java records is one follower tick, which the owner accepted; the
resync any new reader of a ring needs comes on top
([java-attach/sessions.md](java-attach/sessions.md#another-sessions-ring)).
A target is never handed over. A build over two sessions that both
traced a process counts its connections, bytes and requests once.

Deployed sessions follow only where the server's root allows it
(decision #59). On a server, `iormesh start`, and `run` through
sudo, do not follow, refuse `-follow-local` and
accept `-follow-local=false`, unless root wrote `on` into the
root-owned file `/opt/iormesh/etc/confined-follow-local`. Then they
follow as a plain run does, and `-follow-local=false` (also as a
registry entry's flag) still opts a project out. The start line
says which, and why: `following local peers (root allows it under
start or sudo: /opt/iormesh/etc/confined-follow-local; …)` or `not
following local peers: under start or sudo only if root allows it
in /opt/iormesh/etc/confined-follow-local (the file is missing)`. A
file that a user could have written or replaced, or one reached
through a symlink, counts as off; the checks are in
[security/sudoers.md](security/sudoers.md). `iormeshctl` still
refuses every following flag but `-follow-local=false`, as it
cannot know a server's setting.
In a pod, `iormeshctl` refuses the same flags for an entry, and
the setting changes nothing: a pod's tracer is never a confined
session. The
containers it starts, `deploy/sidecar-patch.yaml` and
`deploy/debug-profile.json` also set `IORMESH_FOLLOW_LOCAL=false`,
which keeps following off although it is on by default. It is a
variable because an image is not tied to a version, and one older
than the flag would refuse it and not start. Any value but a true
one (`true`, `1`, …) turns the default off, and no value turns
following on. A run with any of `POD_NAME`, `POD_NAMESPACE` and
`POD_UID` set does not follow by default either. All containers
made from the files in `deploy/` have those, so a sidecar from
before the new variable stays off when only its image is updated.

Nor does a run inside any other container, Kubernetes or plain:
one with `KUBERNETES_SERVICE_HOST` or the variable `container` set
(the kubelet, podman, systemd-nspawn and LXC set them), or with
`/.dockerenv` (Docker) or `/run/.containerenv` (podman). The start
line names the sign it saw, such as `not following local peers:
inside a container (/.dockerenv exists) unless -follow-local asks
for it`. A session you start by hand in a container cannot be told
from a deployed one, so it follows only with the flag
`-follow-local`, which overrides all of this. A container with
none of these signs counts as a host: run there with
`-follow-local=false` if it should not follow.

### What following costs

Measured on a laptop (Linux 7.3, 2026-12-04, task uq4; method and
all figures in
[s3-overhead/following.md](spikes/s3-overhead/following.md); el9's
are task vq4's), with the deployed caps of one core and 1 GiB:

- **Load.** Following on makes the kernel's verifier check 61 % more
  instructions: the session takes 5 s of CPU to attach instead of
  3.5 s, once. On el9 (task vq4, an idle guest) it took 2.5 s
  instead of 1.6 s.
- **Per event.** A followed process's event costs the tracer 1.3 µs,
  a target's 1.0–1.2 µs, both within decision #25's 2 µs, and the
  kernel about 23 ns more. A process the session does not trace pays
  nothing more (bystander 1.11× on, 1.13× off). With nothing to
  follow, a following session costs what one that does not follow
  costs.
- **Memory.** 0.24 GB of the 1 GiB cap with or without following
  (the followed room's maps included). A connection whose other end
  is not traced holds every event behind it for up to 5 s in memory;
  a target with ~100 000 events/s can then come near the cap, with
  following on or off (0.93 GiB seen with it off). Following a local
  peer fuses the connection sooner and shortens that wait, but does
  not remove it (0.24–0.39 GB seen).
- **Who is caught.** A client that keeps its connection open for
  40 ms or more was followed every time; one for 20 ms or less never
  (25 ms: 2 of 5).
- **Many peers.** Each followed process cost the tracer about 2.5 ms
  of CPU when it was taken on (300 at once: 0.8 s).

What a local user can make a following session do, and the limit
on each: [security/following.md](security/following.md).

## Several sessions and the recursion guard

Sessions on one host (decision #55) share one thing the claims do not
cover: the kernel's guard against nested BPF runs. It is one counter
per CPU for the whole host (`bpf_prog_active`). A classic tracepoint
program, which is what the syscall dispatchers, the exec and exit
programs and host mode's `handle_task_newtask` are, is not run while
a kprobe or another classic tracepoint program, or a task inside a
`bpf()` map call, holds it on that CPU; that holder may be another
session, another tool or the session itself. Raw tracepoint,
`fentry`, XDP and tc programs do not hold it, and it does not stop
them: `handle_inet_sock_set_state` is a raw tracepoint program for
that reason (decision #71), and what skips it is its own guard, which
no session shares. A skip is counted only as the program's
`recursion_misses`, and the skip happens before the target filter.
Two consequences, from decision #67 (what was read in which kernel's
sources, the figures, and the ways to leave the shared guard, rejected
or open, are there):

- **One skip, counted by every session on that tracepoint.** Two
  sessions report the same `skipped runs` figure for the same skip of
  a classic program, so it is one loss counted twice, not two. A
  session that traces nothing busy still reports it.
- **A lone session skips too.** The holder can be the session's own
  programs or its own map calls. The records that may be missing are
  the ones `skipped program NAME` names; the target's syscall records
  only when a dispatcher is named.

There is no setting to give a session a guard of its own. Of the
programs other than the dispatchers, the TCP state program left the
shared guard (#71); the exec, exit and host-mode fork programs stay
behind it, for the reasons #71 gives. A skip of the TCP state program
is its own session's alone and still means a connection's state
record (`CLOSE` or `FIN_WAIT2` among them) may be missing. On a
kernel that preempts tracepoint runs (Linux 7.3 does, el9's does
not) a host whose CPUs are all busy skips it far more often than the
shared guard skipped it, and the program cannot fence its run
against that (#71, "Measured again at full rate"). A test
that needs a run without skips tries again on a skip, like the
two-project tests do.

## Network-only runs

`iormesh run -no-trace-families file` traces a process's network
I/O without its file I/O (decision #72). Only `file` can be left
out; the opt-in families still add (`-trace-families ipc`).

- **Attached**: the socket family (connect, the accepts, bind,
  the datagram and msghdr calls, TCP state), `read`, `write`,
  `readv`, `writev` and `close`, and the descriptor calls `dup`,
  `dup2`, `dup3` and `fcntl`, through which a connection is
  followed onto its copies. Not attached: the opens, the stat
  family, positional I/O and the rest of the filesystem surface.
- **Dropped in the kernel**: those nine shared calls on anything
  that is no socket (with `ipc` on: no socket and no pipe) send no
  record, so a JVM's or a database's file I/O costs the tracer one
  small map write per call in place of two records. A call on a
  number that is not open (EBADF) is dropped too. Nothing is
  counted as lost for them.
- **What the trace lacks**: every file's path (`exec` and `attach`
  events still name the executable, a unix socket's `bind` and
  `connect` its path), every file node and
  `opened` edge, the scenario markers (so `iormesh normalize
  -bracket` refuses such a trace, saying why), and a pattern
  session's reads of its own configuration. Connections, their
  byte sums, their Java stacks, the mesh and the merge's clock
  bounds are what they are in a default run.
- **The trace says so**: the session header names the families
  ([schema](schema/envelope.md#host-level-events-session-drop-end)),
  the run prints `not tracing file I/O (-no-trace-families file)`
  when it starts, and `iormeshctl show health` ends the session's
  line with `families: socket (file I/O not traced)`.
- **Not filtered**: the opt-in `poll` and `zerocopy` families
  report what they always did, a file descriptor in an epoll set
  or a `sendfile` from a file included.
- **It follows the mesh**: a host `iormeshctl expand -apply`
  enrolls inherits the family flags of the project that revealed
  it, so a network-only project's new peers are traced network
  only (decision #74,
  [guide chapter 10](guide/10-expand.md#apply-one-round)).

Use it when only the service mesh matters, or when a target's
file I/O is most of the volume ([loss and ring
drops](troubleshooting.md#loss-and-ring-drops)); keep the default
when you want to know which files a request touched.

## Not traced as built

The inventory is the target. Not traced as built (2026-11-22;
`internal/tracepoints`, default_set.go and trace_family.go): file
mmaps, eventfd and shared memory (no probes); TLS peer identity
(later, decision #8). The peer address inside a sendmsg/recvmsg
msghdr is traced since task nk4 (see the network family above).

## The end-goal picture

One level up from the inventory: a complete picture of how every
service talks to every other service — every edge, in the order
it happened, attributed to the Java threads that drove it, and
interleaved with those threads' local file I/O. The graph is the
source; the sequence view and the controller's
service-interaction database are the renderings of it (see
[milestones.md](milestones.md), M4/M5, and
[output-contract.md](output-contract.md)).
