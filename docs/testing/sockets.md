# Socket edge cases

Part of [Testing strategy](../testing.md).

The root tests of the socket calls' edge cases and snapshots, and of
the process side the socket records stand on: exact process starts,
the classes of processes, the activation and taking a running process
on. Each section names its task and what was run where.

## Parts

This file is the index: each part below is its own file. Read the summaries,
then open only the part you need.

- [The msghdr calls and MSG_PEEK](sockets/data-calls.md) — `sendmsg`,
  `recvmsg` and their mmsg forms on TCP and UDP, MSG_PEEK counted once,
  the datagram peer in the msghdr.
  - [msghdr data calls (task oh4,
    2026-11-22)](sockets/data-calls.md#msghdr-data-calls-task-oh4-2026-11-22)
  - [MSG_PEEK receives (task ok4,
    2026-11-24)](sockets/data-calls.md#msg_peek-receives-task-ok4-2026-11-24)
  - [The msghdr calls' datagram peer (task nk4,
    2026-11-24)](sockets/data-calls.md#the-msghdr-calls-datagram-peer-task-nk4-2026-11-24)
  - [The descriptor filter of a network-only run (task gv4,
    2026-12-09)](sockets/data-calls.md#the-descriptor-filter-of-a-network-only-run-task-gv4-2026-12-09)
- [Socket snapshots](sockets/snapshots.md) — the final socket snapshot
  and the connections open before the session (seeding), on the laptop
  and on el9, and what one seeding pass costs.
  - [Final socket snapshot (task sf4,
    2026-11-21)](sockets/snapshots.md#final-socket-snapshot-task-sf4-2026-11-21)
  - [Connections open before the session (task cm4,
    2026-11-26)](sockets/snapshots.md#connections-open-before-the-session-task-cm4-2026-11-26)
- [Exact process starts](sockets/process-starts.md) — decision #47's
  stamps in every record, the socket owner's check and its mutations.
  - [Exact process starts (task iq4,
    2026-11-30)](sockets/process-starts.md#exact-process-starts-task-iq4-2026-11-30)
- [Classes of processes](sockets/process-classes.md) — decision #48: the
  fork hook's harness and order, the real object's forks and table, the
  session, real sessions, end to end, and the static cost; decision
  #53: the drain switch; decision #54: the seeding per round; decision
  #55: the claims between sessions.
  - [Classes of processes (task jq4,
    2026-12-01)](sockets/process-classes.md#classes-of-processes-task-jq4-2026-12-01)
  - [The drain switch (task nq4,
    2026-12-03)](sockets/process-classes.md#the-drain-switch-task-nq4-2026-12-03)
  - [The seeding per round (task mq4,
    2026-12-03)](sockets/process-classes.md#the-seeding-per-round-task-mq4-2026-12-03)
  - [Claims between sessions (task qq4,
    2026-12-03)](sockets/process-classes.md#claims-between-sessions-task-qq4-2026-12-03)
- [The activation and taking a process on](sockets/activation.md) —
  decision #51: the activation record before a process's own, taking a
  running process on in a private PID namespace, the switch, and the
  costs; decision #52: a promotion with its descendants, the creator's
  link, the freed followed room and the walk; decision #57: a lost fork
  record found by the end check.
  - [Activation (task kq4,
    2026-12-02)](sockets/activation.md#activation-task-kq4-2026-12-02)
  - [Taking a running process on (task kq4, step
    6)](sockets/activation.md#taking-a-running-process-on-task-kq4-step-6)
  - [Promotion (task oq4,
    2026-12-03)](sockets/activation.md#promotion-task-oq4-2026-12-03)
  - [Lost fork records (task pq4,
    2026-12-03)](sockets/activation.md#lost-fork-records-task-pq4-2026-12-03)
