# Decided — a UDP peer is followed where a connect ties it

Part of [Following local peers](../following.md), in
[Decisions](../../../decisions.md). It settles what
[#45](local-peers.md) left open: "UDP is followed only if it can be
done soundly: exactly one local socket matches. Otherwise it is left
out and the docs say why."

- **#56 A UDP peer is followed where a connect ties it** — task sq4,
  2026-12-03. Decided before the code. A followed UDP peer is taken
  on as a TCP one is, so the claims between sessions
  ([#55](claims.md)) apply unchanged.

  **The owner's words** are #45's. This entry is the implementer's
  reading of "automatically follow all local", "trace all directions
  by default", "also over its own IP address which may not be
  loopback" and "auto detect loops" for UDP. Two choices are the
  owner's, answered for task sq4 on 2026-12-03: unconnected pairs are
  left out and documented with the reason, and several sockets with
  the same holders count as one peer (below).

  **Why UDP differs from TCP.** A live TCP connection has two kernel
  sockets that a handshake bound to each other, and its mirrored row
  in the namespace's table proves its other end (#45). A closed one
  leaves TIME_WAIT behind, which keeps its 4-tuple from a new
  connection for a while. UDP has neither.
  - *A datagram does not name its receiver.* The kernel picks the
    socket for each datagram by a lookup whose inputs the tables in
    `/proc/<pid>/net/udp{,6}` do not all show: a socket's bound
    device, an `IPV6_V6ONLY` flag, a `SO_REUSEPORT` group's hash or
    program, an `sk_lookup` program, TPROXY. It may also find none
    and drop the datagram.
  - *A datagram's source does not name its sender for long.* Its
    source port is the sending socket's own port, but nothing in the
    kernel outlives that socket's close. Another socket may take the
    port at once and looks the same in the table. Short-lived
    clients (a DNS lookup opens a socket per query) make this common:
    with a few hundred new sockets a second on one host, a port is
    taken again within a second often enough to matter.
  - *The kernel's own lookup is out of reach.* The helpers that run
    it (`bpf_sk_lookup_udp`) are not given to tracepoint, kprobe, raw
    tracepoint or tracing programs in Linux 5.14
    (`kernel/trace/bpf_trace.c`, `bpf_tracing_func_proto` and
    `tracing_prog_func_proto`), only to tc, XDP, cgroup
    socket-address and similar programs.

  What does tie two UDP sockets is `connect()`: a connected socket
  sends to one address and port only and accepts datagrams only from
  them. Connecting stores the remote end, fills in a local address
  that was a wildcard, and sets the state to `TCP_ESTABLISHED`
  (`__ip4_datagram_connect`, `__ip6_datagram_connect`), which the
  table prints as state `01`, with the remote address and port. An
  unconnected socket has state `07` and is tied to nobody.

  **The rule.** A traced process's UDP socket *X*, with its own end
  *L*, and a remote end *R* that one of its datagram records names
  (below) have a proven peer only in one of three cases, all read in
  the namespace's own tables:
  1. *Mirror.* X is connected to R, and one socket *Y* of the
     namespace is bound at R and connected to L; no other socket at L
     is connected to R. Like a live TCP connection, R may be any
     address the namespace owns (#45), loopback or not, IPv6
     link-local only under #45's one-link rule.
  2. *X connects to a service.* X is connected to R, and Y is the
     socket the kernel hands X's datagrams to (the order below),
     unconnected.
  3. *A client connects to X.* Some socket Y is bound at R and
     connected to X's end, and X is the socket the kernel hands Y's
     datagrams to. If X is bound to a wildcard, Y's remote address is
     the one used, and it must be owned.

  Cases 2 and 3 are like a TCP connection that is closed or not
  accepted yet (#45): R must be loopback, or both ends must have the
  same address; a link-local R is never used. An IPv4 socket that
  does not bind its address sends to a local destination from the
  local route's preferred source, else from the destination itself
  (`ip_route_output_key_hash_rcu`). So a client of an address that is
  the primary one of its subnet, on eth0, bond0 or a VIP of its own,
  meets the rule. Which source a secondary address's local route
  prefers, and IPv6's choice, were not read; the end-to-end tests
  show them.

  **The kernel's order** (`__udp4_lib_lookup`, `__udp6_lib_lookup`,
  their `compute_score`, Linux 5.14) for a datagram to D:p from S:s:
  1. The sockets bound to D itself, at port p, are scored. A socket
     connected to another end, bound to another device or IPv6-only
     (for an IPv4 datagram) does not match. A connected one scores
     highest (IPv4 +4 each for address and port, IPv6 +1 each); for
     an IPv4 datagram an IPv4 socket scores 2, a dual-stack one 1; a
     matching device adds the same to every socket, so a binding only
     excludes; one whose last datagram came in on this CPU gets 1
     more, so equal sockets are picked by chance. The first socket of
     a `SO_REUSEPORT` group that scores above every socket before it in
     the chain stands for the group, which then picks by the datagram's
     hash or its program, and the pass ends there (`udp4_lib_lookup2`
     returns early), unless one of its sockets ever connected
     (`reuseport_has_conns`, a flag that stays): then the scores decide.
  2. A connected socket found there ends the lookup. Otherwise an
     `sk_lookup` program, if one is attached, may pick any socket.
  3. An unconnected socket found in step 1 ends the lookup. Otherwise
     the wildcard sockets are scored the same way.

  So the proof needs the pass that decides to have one row at the
  best score the table shows (connected to the other end, then IPv4
  before dual-stack), or several rows there that all have the same
  holders (below). Rows of other holders there are ambiguous (a
  `SO_REUSEPORT` group of several processes, two `SO_REUSEADDR`
  binds) and nothing is followed. A row of the kernel's own (inode 0)
  counts and has no holder. For an IPv4 R a dual-stack IPv6 wildcard
  is not proof in case 2, as it may be IPv6-only; in case 3 X's own
  record of an IPv4 datagram proves that it is not.

  **Several sockets with the same holders** (the owner's answer;
  amends #45's "exactly one local socket matches"). Where the rule
  needs one socket, several count as one peer if every one of them is
  held by exactly the same processes: a server with one socket per
  thread on a port (`SO_REUSEPORT`) is then followed, whichever of
  them the hash picks. Sockets held by different processes stay
  ambiguous.

  **NAT.** UDP has no handshake that NAT would break, so every case
  rules NAT out as #45 does for closed TCP connections, with
  conntrack's UDP lines (`ct_seq_show`: `udp 17`, then the original
  and the reply direction's `src= dst= sport= dport=`, only the
  namespace's own entries): IPVS present, a translated entry in
  either direction, or no entry for the flow in a table that tracks
  anything is no proof; no conntrack at all is. The flow must have
  moved a datagram by then: a record of a send or a receive is the
  trigger, and a connect alone is asked again for a bounded time
  until the first one is seen.

  **Who the peer is.** The proven socket's holders, found by the
  search #45 uses, service managers left out (`ErrManagerOnly`),
  with #49's second read: no process is named on one read of the
  tables. The tables are read by position, so a socket that closes
  during a read can shift a row out of it or into it twice
  (`udp_get_idx`), as with TCP. Every process that holds the socket
  is followed, as for TCP's mirror: children that share it after a
  fork, and whoever got it through `SCM_RIGHTS`. A process that
  passed it on and closed its copy is not.

  **Triggers.** Only a traced process's own records: the socket
  addresses its sendto, recvfrom, sendmsg, recvmsg, sendmmsg and
  recvmmsg exits carry (sockaddr.c), and its connects. R is the call's
  address argument (a send's destination, a receive's source), else
  the socket's connected remote. An mmsg call names its first
  message's peer only. A port of 0 (an ICMP ping socket's), a
  multicast or broadcast R and an R the namespace does not own start
  nothing. One flow (process incarnation, L, R) is asked at most once
  in 5 s, in a bounded cache, so a busy socket costs a map lookup per
  record. A namespace is read through the traced process, which must
  hold the socket its row lists for L (#45's rule for a connection
  without a named namespace): every case needs X's own socket still
  open, so no kernel field is needed. Unlike TCP's, two traced ends
  of one flow are not linked without a lookup: a UDP record names no
  connection both ends share. A lookup that names a process traced
  already only adjusts its hop (#45).

  **Out, and why.** Each case below is left unresolved and the docs
  say so.
  - *Neither socket connected* (a `sendto` client of a `recvfrom`
    server, statsd, syslog, most servers' replies): nothing in the
    kernel ties the two sockets, and the port of a socket that closed
    looks the same when another one takes it. Only a probe in the
    untraced process's send or receive path would know, which the
    owner chose not to pay for (constructions, below).
  - *Multicast and broadcast*: many receivers, none proven.
  - *Sockets of different holders at the deciding score*: whichever
    one the kernel's hash or program picks is not shown.
  - *Cases 2 and 3 between two different own addresses*: as a closed
    TCP connection between them (#45). The mirror is followed.
  - *UDP-Lite* (its own table), *VRF addresses* (#45: not owned) and
    a namespace where conntrack or IPVS cannot rule NAT out.

  **Known limits.** What the tables do not show is not detected,
  as #45 says for TCP: a device binding or `IPV6_V6ONLY` that keeps
  the datagrams from the socket the table ranks first (the peer then
  never received them; and where a wildcard socket on the port is
  there too, it gets them, so case 2 follows the bound socket's
  holder, the wrong process, unnoticed), an `sk_lookup` program that
  takes a datagram the unconnected socket of case 2 would get,
  TPROXY, tc's `bpf_sk_assign`, and stateless NAT without conntrack.
  A peer is the process the kernel's state names *at the lookup*: in
  cases 1 and 3 a socket that took Y's port since and is connected to
  X the same way is a peer of X's too; in case 2 a socket that took
  R's port since receives X's next datagrams, which is #45's rule for
  a listener. The datagram that revealed a peer is in the trace from
  X's side only; the flow's two sides fuse from the peer's next
  datagram on (the correlator's loopback flows).

  **Races, and what decides each.**

  | race | result |
  | --- | --- |
  | Y closes before the lookup | no row, `ErrPeerGone`, nothing followed |
  | X closes or connects elsewhere before the lookup | X's row is gone or other; nothing followed |
  | a socket binds Y's port in between | followed only if it meets case 1 or 3 itself: then it is a current peer (known limits) |
  | a socket binds R's port in case 2 | followed as R's current receiver, #45's listener rule |
  | a row is left out or listed twice while the table changes | #49: a second read after the search; a read that contradicts itself is read once more; twice-listed rows are one socket only if equal |
  | the socket's inode is reused during the search | the second read must show the same row with the same inode |
  | a holder's pid is reused | its start time is checked, as for TCP |
  | the namespace's number is reused | #45's known limit |
  | a datagram's flow is NATed after the lookup | the lookup judged the flow it saw; a later rule is not followed up |
  | the first datagram follows the connect | the connect's lookup waits for conntrack's entry, bounded |

  **Constructions compared.**
  - *A: connect-anchored, from the tables* (chosen). No BPF change and
    no probe on any send or receive path; bystanders pay nothing. It
    leaves out unconnected pairs.
  - *A0: the sole socket on a port.* Follow the one socket of the
    namespace on R's port, connected or not. Rejected: a source port
    taken again by an unrelated socket after a short-lived client
    closed would be followed, and a datagram to a sole socket that a
    device binding keeps out is not delivered. Both are guesses.
  - *B: kernel witnesses in the untraced process.* kprobes on
    `udp_sendmsg`/`udpv6_sendmsg` (the sender, `current` exact) and on
    `skb_consume_udp` (the reader, with the datagram's headers),
    filtered by a map of traced UDP ends. Exact for every case, also
    unconnected pairs, multicast and `SO_REUSEPORT`. But every UDP
    send and every datagram read on the host, by anyone, runs a
    program while following is on; Linux 5.14 has no BPF trampoline
    on arm64 (`arch/arm64/net/bpf_jit_comp.c` has no
    `arch_prepare_bpf_trampoline`; 6.0 has it), so el9 aarch64 needs
    kprobes; the functions are not ABI; and a program skipped behind
    `bpf_prog_active` (dispatch.c) loses the witness. The project has
    kept such probes off hot paths (tcpseq.c, m1's `__sk_destruct`).
    Not built: the owner chose to leave unconnected pairs out.
  - *C: the namespace's own socket dump.* `sock_diag` (netlink) or a
    `bpf_iter` over UDP shows a socket's device, its reuseport group
    and more, so A's device limit would go. Both read the namespace of
    whoever opens them, so the tracer would enter each namespace. It
    does not remove A0's port reuse. Not built; a later refinement of
    A.
  - *D: the kernel's own lookup from a tracing program.* Not offered
    by Linux 5.14 (above).

  **Cost.** No kernel change. The session looks at every socket
  address record of a traced process for one cache lookup; a lookup
  per new flow reads the namespace's two UDP tables, its addresses,
  conntrack's table where it is loaded (for each flow it judges; a
  failure is kept for 1 s) and, for a proof, the host's fd tables,
  within #45's worker limit of a fifth of a CPU. Task uq4 measured
  TCP following against #25
  ([s3-overhead/following.md](../../../spikes/s3-overhead/following.md));
  a UDP flow's lookup was not timed on its own (open).

  **Kernel facts.** Read in the Linux 5.14 source for this entry:
  `net/ipv4/udp.c` and `net/ipv6/udp.c` (`compute_score`,
  `udp4_lib_lookup2`, `__udp4_lib_lookup` and their IPv6 twins, the
  table's walk and `udp4_format_sock`), `net/ipv4/datagram.c` and
  `net/ipv6/datagram.c` (connect, `__ip6_dgram_sock_seq_show`),
  `include/net/sock_reuseport.h` (`reuseport_has_conns`),
  `net/netfilter/nf_conntrack_standalone.c` (`ct_seq_show`),
  `net/ipv4/route.c` (a local route's source), and the tracing helper
  lists and arm64's JIT named above. The table's columns are TCP's:
  slot, local and remote address and port, state, queues, timer,
  retransmits, uid, timeout, inode, refcount, pointer, drops; the
  IPv4 table lists only IPv4 sockets, the IPv6 one the dual-stack
  ones too. The end-to-end tests check the behaviour on this laptop's
  kernel and, in task vq4, on el9, where they pass.

  **Tests** (task sq4): unit tests of the resolver on `/proc`
  fixtures, each red first, for the three cases, the order, the same
  holders, the address rule, NAT, the reads and the triggers;
  end-to-end tests in the mesh rig's private namespaces
  (`TestFollowLocalUDP*`), each direction on its own at loopback,
  eth0's address, a VIP, a global IPv6 address and ::1, the mirror
  between eth0's and a secondary address, and the cases that stay
  out. A client of a secondary address that binds none is not tested.

- **#65 A UDP flow's two ends in two sessions are one flow in the
  build** — task ws4, 2026-12-06. [#58](handover.md) left them two
  rows "until #56's flows have a key across sessions". There is none:
  UDP has no handshake, so no ISN pair as TCP's join key
  ([#26](../storage-transport.md)). The build joins on what the
  correlator itself joins on inside one session (`correlate/ipc.go`:
  "the two sides of a loopback flow mirror each other"), seen across
  sessions: on one host (one network namespace, as the TCP fold of
  sessions assumes), conn ids whose datagram events (`sendto`,
  `recvfrom`, `sendmsg`, `recvmsg`, `sendmmsg`, `recvmmsg`) name the
  same unordered pair of (address, port), a wildcard local address
  towards a loopback peer counted as the peer's address, are one flow
  when all of these hold:
  - each conn id was reported by a session of its own, and no session
    reported two of the cluster's ids: one session's second id for the
    pair is a flow after a close that reused the tuple, or one that
    session left unfused, and is never joined to the other end;
  - their activity (first to last datagram, wall clock) lies within
    the merge's window of each other's, so a tuple reused long after is
    another flow;
  - no conn id has TCP state records (TCP has its own join) or names
    two flows.
  The smallest conn id stays and the others are its aliases, renamed
  like the TCP fold's; the connected edges of the joined flow are
  `fused`. A cluster that fails a rule joins nothing: not unique, not
  guessed. Nothing else changes: no BPF or tracer change, the
  correlator's records are as before, and the join reads only traces.
  **Limits.** Two sessions' flows are joined by their addresses alone,
  so two processes that reuse one address pair within the window, in
  two sessions each, would join wrongly; an unconnected flow
  (#56 "out") has the same two traced ends and is joined the same way,
  since it is two traced sockets that name each other, not a followed
  peer. A flow with a wildcard local address towards a non-loopback
  peer carries no local address in its events and is not joined.
  Dedup of events and bytes ([#58](handover.md)) is unchanged: a UDP
  datagram is seen by one end's session only.
  **Tests** (task ws4): unit tests of the clusters in
  `internal/federate/udpjoin_test.go`, each rule red first; the end to
  end test `TestBuildUDPTwoSessions`, the udp-loopback workload's
  server and client in the rig's private namespace, one session each:
  one socket in the build, which was two before.
