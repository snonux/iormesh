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
  - **Rows that are left out** are the amendment below (task xr4).

  Rejected: the first or the last matching row, as rows of different
  sockets would become a guess; comparing only the ends and the inode,
  as a row that differs in anything else is not shown to be the same;
  another read of an ambiguous table, as it can leave out one of two
  real sockets, so it would hide what the first read showed; the union
  or intersection of several reads, as neither is the table at any one
  time; a larger read buffer (above).

  **Amended (task xr4, 2026-12-02): a row that one read leaves out.**
  A read can also leave out a socket that exists throughout. This
  never makes a lookup name a process on that one read.

  - **How a row can be left out**, read in the source of upstream
    Linux 5.14 (`tcp_seq_start` and `tcp_seek_last_pos` in
    `net/ipv4/tcp_ipv4.c`, `seq_read_iter` in `fs/seq_file.c`; not
    read for 7.3.4 or el9). Each read call that needs new rows starts
    the walk again and fills at most a page and the size of the read:
    27 rows of tcp's 150 bytes for iormesh's reads of 4096 bytes. It
    resumes at the start of the hash bucket where the last call
    stopped, and steps over as many sockets as that call had listed of
    the bucket. If one of those was closed meanwhile, it steps one too
    far, and the row of a socket that stays is skipped (past the
    bucket's end, the next bucket's first). Only sockets of the reading
    namespace and the table's family are counted. Listeners come first,
    in 32 buckets that all namespaces share, by the port plus a value
    of the namespace, so ports 32 apart share a bucket; then the
    established and other sockets, in the much larger established
    hash.
  - **Proven on one kernel** (Fedora, Linux 7.3.4, x86-64), in network
    namespaces of the trial's own, created without privileges: a
    namespace with a hash of its own of 128 buckets
    (`tcp_child_ehash_entries`, set in the trial's outer namespace, not
    the host's), 100 connections held open and four threads opening
    and closing others. In each of three runs of 2000 reads, 115 to
    118 rows of held sockets were left out; 761 in one run with 400
    held and eight threads. Each was one end of a connection, never
    both. With the shared hash of 262144 buckets, 4000 reads in the
    same way left out none, and none without the closing threads.
    gr4's 18000 reads did not try this. So it needs sockets that share
    a bucket, which a large hash makes rare and a small one common.
  - **What it did before this amendment** (found by reading the code;
    each case is a test with a fake `/proc` that serves each read its
    own table):
    1. Both rows of a live outbound connection left out, over loopback
       or with one address at both ends: it looks closed and leads to
       the listener. A first lookup reads the tables again after its
       search and goes again if they differ. But a listener whose
       holders were remembered (up to 10 s, #45) was taken on that one
       read. So the listener's holder could be followed instead of the
       child forked for the connection, or the old instance that holds
       it. A listener's own row left out does the same with the next
       best listener, such as another user's IPv6-only one.
    2. One of two live sockets with the mirrored ends left out (two
       VRFs): the other is taken. The read after the search shows both
       unless it leaves out the same one, and the lookup is then
       ambiguous. This was already right.
    3. Inbound, the client's end left out: `ErrPeerGone`, which is not
       printed. The client was not followed for this connection.
    4. Outbound, the server's end left out while the own end is listed
       as established: `ErrPeerUnproven`, printed, not followed.
  - **The rule.** No lookup leads to a listener on one read. A
    remembered listener's holders are taken only if a second read of
    the namespace's tables, made after the first, leads to the same
    listener sockets: the check that a first lookup makes after its
    search. If it does not, the lookup goes again, as one whose sockets
    changed during a search (#45: once per round, then nobody).
  - **Read again.** A read that lists the own end of a connection over
    loopback, or with one address at both ends, as established, but not
    its other end, contradicts itself: both ends of such a connection
    are sockets of one namespace while it lives, unless NAT moved one
    (then the one read more finds nothing). It is read again in the
    round's next pass, once, and then keeps its reason (`ErrPeerGone`
    inbound, `ErrPeerUnproven` outbound). Not read again: a
    connection with neither end listed, since that is how a
    closed one looks, and it leads to nobody inbound and to the rule
    above outbound; an own end that is not established; and a
    connection between two different addresses, whose other end NAT or
    a VRF may have put elsewhere.
  - **Why this is enough.** A lookup names only the holders of sockets
    that a read listed, and the kernel lists no socket that does not
    exist. A row left out can only make a connection look closed, or a
    listener the best one, and both now need two reads, apart in time,
    that leave out the same rows. Every other answer already needed
    a read after the search. *Likely, not proven:* a user who can make
    sockets in the namespace can close them often, and can put
    listeners into the bucket of a known port, so two equal reads are
    rarer, not impossible. Sockets of other namespaces are not counted,
    so they cannot. What that user gains is the listener's holder
    followed instead of the connection's, or one of their own IPv6-only
    listeners followed: a process of theirs traced, or a peer missed,
    never their choice of another user's process.
  - **Cost.** A pass reads a namespace's tables at most twice through
    each process it reads them through, as before: once for the
    lookups and once after the search or for the remembered listeners.
    A view is read anew only when that process exited or left the
    namespace, and is then read through the next lookup's process, so
    a pass never reads more than twice per lookup; with processes that
    stay, twice per namespace however many connections it has. A round
    has at most two passes. A round of remembered listeners alone now
    reads twice, not once, and still searches no fd table. A closed
    outbound connection checks conntrack at each of its reads, at most
    four times per round. All of it is the
    worker's, under its CPU limit (#45); nothing is added to the trace
    loop. Sockets closed in a loop make lookups take the second pass
    and end without a peer, within the same bounds.
  - **Proven, likely, open.** Proven with a fake `/proc`
    (`peermissing_test.go`): cases 1, 3 and 4 on the code before, the
    rule and its bounds after. Proven on this laptop's kernel: rows of
    held sockets are left out (above), one end at a time, which is
    cases 3 and 4. Not seen on a kernel: both ends left out in one
    read, which case 1 needs; it takes two rows skipped in one read.
    Likely on el9 (5.14), from the *upstream* v5.14 source, not el9's,
    and not tested there. el9's kernel may carry later backports of
    `tcp_seek_last_pos`: upstream later added a check that the resume
    stays in its bucket, which stops the skip into the next bucket but
    not the one within it. Open: a live connection with neither row in
    two reads is still taken for closed.

  Rejected: reading every lookup that ends with `ErrPeerGone` again,
  as that is how every short connection ends, so most rounds would
  read twice for nothing; a retry by the finder a second later, as a
  row is left out by one read, and by then the connection is often
  closed; a third read, which is no stronger against sockets closed
  in a loop and costs more; the union of reads (above).
