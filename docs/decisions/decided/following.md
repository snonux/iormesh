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
  deployed sessions, what the reviews changed, and what the line about
  a followed peer promises.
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
