# Decided — rows of a peer lookup

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).

- **#49 A socket listed twice is one socket** — task gr4,
  2026-12-01. It amends what
  [#45](following/local-peers.md) says about the one mirrored socket
  that a live connection needs. Two rows with the connection's
  mirrored ends made the lookup ambiguous, so the peer was not
  followed, also if both rows were the same socket's.

  - **What was seen.** `TestFollowLocalMesh` failed twice in full
    integration runs. In both, the lookup of the target's inbound
    connection was refused as ambiguous, and those outputs do not show
    the rows. For an inbound connection, only two rows with the same
    ends give that error. Later, with a temporary log line, it failed
    the same way in 1 of 25 runs. There the two rows were equal in all
    that the rule below compares, and the last two of the view's 8. So
    that failure is proven to be a repeated row. For the first two it
    is likely.
  - **Proven on one kernel** (Fedora, Linux 7.3.4, x86-64, in a network
    namespace of its own): if a listener is added after the first read
    call of `/proc/net/tcp`, a connection's row is listed twice, in 6000
    of 6000 reads of the table, with equal ends, state, uid and inode.
    In each printed example it was the last connection's row. Without
    a new listener, no row was repeated in 12000 reads, 6000 of them
    beside a short connection. No row of an open connection was missing
    in any of the 18000. Buffers of 4 KiB, 64 KiB and 1 MiB
    took as many read calls as each other, so a larger one does not help.
    `TestRepeatedRowCaptured` has one of these tables.
  - **The likely reason, from the source** of upstream Linux 5.14 and
    6.16 (`tcp_seq_start` in `net/ipv4/tcp_ipv4.c`; not read for 7.3.4
    or el9). After the last socket, the read that looks for the table's
    end cannot resume there. It counts from the first socket again, to
    the position it had reached. If sockets were added meanwhile, it
    lists the last ones of the new order, some of which can be old
    ones. That does not need a table larger than one read. A read that
    resumes within a hash bucket could repeat a row as well, which was
    not tried. **Not tested on el9.**
  - **The rule.** Two rows of one read of one namespace are one socket
    only if all of this is the same: the table (tcp or tcp6, which says
    the family), both ends, the state, the uid and the inode, which must
    not be 0. They count once, however often they are listed. All other
    rows with the same ends stay ambiguous, and nobody is followed.
    Nothing is remembered of an ambiguous lookup: a later connection is
    looked up anew.
  - **Why equal rows are not a guess.** Rows with different inodes
    never count as one, whatever `SO_REUSEPORT`, another namespace or
    many short connections do. That equal ones are one socket assumes
    that no two sockets have the same inode number while the table is
    read. The search for a socket's holders assumes that already, as
    it finds them by that number alone. The number comes from a 32-bit
    counter that can wrap, so the assumption can fail, for both. That
    search, and the check of the sockets after it, stay as they were.
  - **Inode 0** is a TIME_WAIT entry, a connection request, a
    connection that is not accepted yet, or one whose process has
    closed it while it still ends (FIN_WAIT, LAST_ACK). It does not say
    which socket a row is, so two equal rows may be two sockets.
  - **Cost.** A comparison per row with ends seen before. There is no
    second read of the tables and nothing new in the trace loop.
  - **Limits.** A socket whose state (or uid) changed between its two
    rows stays ambiguous, and so does any repeated row with inode 0.
    The peer is then not followed, unless another connection reveals it.
  - **Open: rows that are left out (task xr4).** This decision changes
    nothing about a socket that a read leaves out. A live peer can be
    missed. If both ends of a connection that a listener could have
    accepted are left out, it looks closed. If the listener's holders
    are remembered, no second read checks that, so they may be named
    instead of the process that has the connection. And a read that
    leaves out one of two sockets with the same ends hides that the
    lookup is ambiguous.

  Rejected: the first or the last matching row, as rows of different
  sockets would become a guess; comparing only the ends and the inode,
  as a row that differs in anything else is not shown to be the same;
  another read of an ambiguous table, as it can leave out one of two
  real sockets, so it would hide what the first read showed; the union
  or intersection of several reads, as neither is the table at any one
  time; a larger read buffer (above).
