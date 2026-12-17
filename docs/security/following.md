# Following local peers: what a local user can cause

Part of [Security & scope](../security.md).

`iormesh run` follows the processes of the same server that its
traced processes talk to, of any program and any user, by default
([trace-scope.md](../trace-scope.md#following-local-peers),
decision #45 in [decisions.md](../decisions.md)). So a user
without any privilege on the host decides, by connecting, what a
root session traces. Deployed (confined) sessions follow only
where the server's root wrote `on` into
`/opt/iormesh/etc/confined-follow-local` (decision #59,
[sudoers.md](sudoers.md)), and a run in a pod or another
container does not by default; this page is about a session that
follows, started by hand on a host or deployed where root allows
it, which follows unless run with `-follow-local=false`. Where
root allows it, everything below also holds for a deployed
session, whose user may have a narrower sudo rule than the
targets it follows; and with `-agent`, the agent is loaded into
the followed JVMs of any user. Each effect below has its limit. Numbers
are from this laptop (Linux 7.3, 2026-12-04, task uq4,
[the cost of following](../spikes/s3-overhead/following.md)).

- **Be traced.** A user's process that connects to a target, or
  that a target connects to, is followed with its children: its
  file and socket metadata, argv (redacted) and signals land in
  the trace, which root owns. That is the user's own data, shown
  to the operator; no privilege is gained. *Limit:*
  `-follow-local-hops`, `-follow-local-max`, and the opt-out
  `-follow-local=false`. A process the user cannot see (another
  network namespace, NAT) is never guessed.
- **Get the Java agent loaded.** With `-agent`, each followed JVM
  gets the agent, with the trust checks of
  [java-agent.md](java-agent.md). *Limit:* followed JVMs have
  their own attach bounds (1 handshake, 16 tried, 1024 queued),
  so they never keep the agent from a target.
- **Spend the tracer's CPU.** Every record a followed process
  makes costs the tracer about what a target's does, 1.3 µs on this
  laptop, and taking a process on about 2.5 ms (300 clients that
  connected within 0.4 s: 0.8 s of CPU). *Limit:* the session's
  one-core cap (`CPUQuota=100%` for `iormesh start`; a
  hand-started run has none unless it is given one). Past it the
  ring fills and records are lost, the targets' too: a followed
  process shares the ring with them.
  Every loss is counted and is a `drop` event, never silent. The
  lookups that find peers run on a thread of their own and use at
  most a fifth of a CPU.
- **Spend the tracer's memory.** The kernel's room for followed
  processes is fixed when the session loads (8192, children
  included); the session remembers at most 4096 peers it did not
  follow and 4096 connections waiting for a lookup. *Limit:* all
  of these are bounded; past each, stderr says so once and
  nothing more is taken. 300 followed clients raised the
  tracer's peak to 120 MB. Not specific to following: a user's
  connection to a target whose other end stays untraced holds the
  target's events behind it in memory for up to 5 s, which near
  ~100 000 events/s can reach the 1 GiB cap
  ([the cost page](../spikes/s3-overhead/following.md#the-correlators-hold-back-memory-near-the-cap-not-following));
  following such a peer shortens the wait, but does not end it.
- **Fill the followed room.** A user who starts many processes
  that connect to a target can take all 8192 places. *Limit:*
  targets keep their own room; later peers are refused and named
  once, the summary counts refused children (`follow_limit`).
  `-follow-local-max` caps the followed processes, not counting
  their children, first come, first served.
- **Delay other lookups.** Many sockets or processes on the host
  make each lookup longer, as it reads the host's fd tables; the
  thread's fifth of a CPU then covers fewer lookups, so a peer is
  found later or, if it is gone by then, not at all.
- **Fill the trace disk.** A followed process's events go into
  the session's trace like a target's. *Limit:* the disk limits
  (`-disk-limit`, `-disk-min-free`, `-disk-max-bytes`) stop the
  session cleanly before the partition fills; that also ends the
  tracing of the targets.
- **Fill stderr.** Each followed process gets one line, up to
  256; past that one line says that no more are named, and the
  summary counts every followed process. Lines about peers not
  followed are bounded the same way.
- **Take over or block following.** Not possible: the claims
  between sessions sit behind a lock file only root can open, and
  a user cannot forge a session's maps (decision #55).
- **Keep a session alive.** Not possible: followed processes
  never keep a `-pid` or `-listen-port` session going, and a
  pattern session ends at its `-duration`.
