# The msghdr calls and MSG_PEEK

Part of [Socket edge cases](../sockets.md).

## msghdr data calls (task oh4, 2026-11-22)

`TestMsgCallsTCP` and `TestMsgCallsUDP`
(`internal/msgcalls_root_test.go`, in `mage bpfRootTest`) run
through the seq child of the tcp_seq tests. On TCP: a `sendmsg`
of two buffers and a `sendmmsg` of two messages, then a
`recvmsg` and a `recvmmsg` of two messages, each pinned to its
bytes and to `tcp_seq` from the handshake's `snd_una`/`rcv_nxt`;
the mmsg calls' `ret` stays their message count. Between two
UDP sockets (unconnected since task nk4): a `sendmmsg` of three
datagrams and the `recvmmsg` taking them carry the datagrams'
byte sum, the
single `sendmsg`/`recvmsg` their size, and no record carries
`tcp_seq`. Red first on the 7.2 laptop: before the change both
failed (`sends: calls moved [] bytes, want [7 11]`, `udp
sendmmsg moved 0 bytes, want 60`). The incomplete sums no
kernel produces — the 1024-message cap, a faulting read, a lost
park — are pinned by `TestMmsgHarness`, the real
`internal/c/mmsg.c` compiled against simulated maps, ring and
user memory with the cap lowered to 4, plus its mutations
(`TestMmsgHarnessCatchesMutations`). `TestMmsgVerifierHeadroom`
loads the four mmsg handlers on the running kernel and logs the
instructions its verifier processed (`verified_insns`): on the
7.2 laptop 821 for each enter and about 42k for each exit (the
loop), below its bound of 100k, a tenth of the 1M limit. That
is 7.2's verifier; on el9 (task rj4) the count is the same,
42,078 — see "el9 runbook and runs" below.


## MSG_PEEK receives (task ok4, 2026-11-24)

`TestPeekCountedOnce` (`internal/peek_root_test.go`, in `mage
bpfRootTest`) runs through the seq child too: the parent sends
one 12-byte chunk, the child peeks at it with `recvfrom`,
`recvmsg` and `recvmmsg` (each `MSG_PEEK`) and then reads it.
Each peek keeps its 12 bytes, is marked `args.peek` and carries
no `tcp_seq`; the read carries the chunk's range; the receives'
`StreamBytes` sum is 12. Red first on the 7.2 laptop: before the
change the peeks were unmarked and the receives counted 48
bytes. `recvmmsg`'s enter moved from `fd_event` to
`fd_size_event` to carry its flags; no CO-RE relocation was
added (`TestEl9RecordLayout` already relocates the handler).
It passes on el9 since task vq4 ([el9](../el9.md)).


## The msghdr calls' datagram peer (task nk4, 2026-11-24)

`TestMsgCallsUDP` now runs its UDP sockets unconnected: every
send names the receiving socket in `msg_name` (each `sendmmsg`
message too), every receive asks for the sender there, so the
peer is only in the msghdr. Each of the four events must name
the other socket as `remote_addr:remote_port`. Red first on the
7.2 laptop: before the change all four failed (`udp sendmmsg
names no peer, want 127.0.0.1:46226`, likewise sendmsg, recvmmsg
and recvmsg). `TestMsghdrAddrHooks` (internal/generate) pins
that the four calls park their msghdr and read it as one, and
that bind, connect, sendto and recvfrom do not. The mmsg exits'
verifier count on 7.2 grew from 41,943/41,964 (sendmmsg/recvmmsg)
to 42,554/42,579; `TestEl9RecordLayout` still relocates them
clean against the el9 BTF. It passes on el9 since task vq4.
