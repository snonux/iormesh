# Decided — following local peers

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).
How a session follows the local processes its targets talk to, and
how the kernel tells those from the targets.

## Parts

Each part is its own file; open only the one you need.

- [A session follows its targets' local
  peers](following/local-peers.md) — #45: whom a session follows and
  how far, what counts as local and as proof of a peer, loops, other
  sessions on the host, the agent, the end of a session, confined and
  deployed sessions, pods and other containers, what the reviews
  changed, and what the line about a followed peer promises.
- [The class of a process](following/process-class.md) — #48: the
  kernel gives each process its class, target or followed, which its
  children inherit, and the followed ones a budget; the table of all
  cases, races and order, a followed process that becomes a target,
  and what is open.
- [A followed process that becomes a
  target](following/promotion.md) — #52: it and its descendants move
  to `target_map` with an exact bound, the activation record names a
  followed process's creator, the slot is freed, the fork hook's
  order, the budget's walk, the app link on the matching exec, the
  races and the constructions compared.
- [One switch stops the followed processes](following/drain-switch.md)
  — #53: at a session's end one kernel switch, a barrier and a mark
  replace removing followed processes one by one; what the kernel
  hides, forks while it flips, promotions in flight, words that never
  activate, the entries left, #48's last open point, the races and
  the constructions compared.
- [One seeding per round, beside the trace loop](following/seeding.md)
  — #54: what a seeding pass costs and how often it ran, one pass for
  all take-ons of a round on a goroutine of its own, at most one
  running and one waiting, where the loop still waits, the lines, the
  races and the constructions compared.
- [Claims between sessions](following/claims.md) — #55: a session
  follows nothing another live session traces; the other sessions'
  kernel maps are the claims, found by map id and held by a verified
  tracer, decided under a root-only lock; PID and mount namespaces,
  a failed scan, unprivileged users, the spike's measurements, the
  races, the constructions compared and the v5.14 APIs.
- [UDP peers](following/udp.md) — #56, #65: a UDP peer is followed where a
  connect ties it (a mirror, a traced socket connected to a service, a
  client connected to a traced socket); the kernel's lookup order,
  several sockets with the same holders, NAT, who the peer is, the
  triggers, what stays out and why, the races, the constructions
  compared and the v5.14 sources read; #65: the build joins a UDP
  flow's two ends that two sessions traced, by the address pair.
- [A JVM's ring between sessions](following/handover.md) — #58: a
  following session hands a followed JVM's ring over to a session
  that targets it, on that session's `target_map` entry; a ring
  outside the spool is found through `map_files` and checked; the
  build counts a connection, bytes and requests once; the window the
  owner accepted, unprivileged users, limits and the constructions
  compared.
- [Root lets confined sessions follow](following/confined.md) — #59:
  the root-owned file `/opt/iormesh/etc/confined-follow-local`
  (until #79 `/etc/iormesh/confined-follow-local`), off
  unless it says `on`; the checks of the file and its path, who
  reads it, what it changes and what stays (`iormeshctl`, pods), the
  start line, the claims, the test variable and why it is safe, why
  `/etc/iormesh` then, and the tests.
