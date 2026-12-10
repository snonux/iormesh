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

## The descriptor filter of a network-only run (task gv4, 2026-12-09)

Decision [#72](../../decisions/decided/workload-overhead.md):
`iormesh run -no-trace-families file` attaches the socket family
alone and drops, in the kernel, the nine shared calls on anything
but a socket (`internal/c/fdfilter.c`). Four tests of
`internal/fdfilter_root_test.go`, in `mage bpfRootTest`, trace a
seq child that makes every one of those calls on a regular file,
a pipe and its TCP socket, and reports its descriptor numbers:

- `TestFdFilterSocketsOnly`, by the typed walk and by the probe-read
  walk of kernels before 6.2 (forced by a test-only bit of
  `IORMESH_FD_FILTER`): the socket's `connect`, `read`, `readv`,
  `write`, `writev`, two `fcntl` and `close` are each one event and
  move exactly the bytes sent and received; nothing is on the file,
  its `dup`, `dup2`, `dup3` and `fcntl` copies, the pipe or the
  number that was never open (EBADF), except the one `dup2` of the
  file onto the socket's copy, which closes a socket; the file
  write through that number afterwards is not in the trace; no exit
  without its enter.
- `TestFdFilterKeepsPipesWithIPC`: with `ipc` on, the pipe's read,
  write and closes are events too, the file's still are not.
- `TestFdFilterOffByDefault`: the default families trace the same
  child as before, every file call included; the file write through
  the former socket number belongs to no connection.
- `TestFdFilterKeepsFolds`: 200 socket writes with a file write
  between any two still fold, and the socket's write events move
  exactly the bytes sent.

On the laptop (7.3.4) they pass 3 of 3 with `-test.count=3`. The
filter's assertions held from the first run; that run was red on
three expectations of the test itself (an open, a `pipe2` and a
`tcp_state` record name the descriptor they made). The exit hook's
verdict branch is in the accounting harness
(`internal/generate/enterstate_fallback_test.go`: a scenario and
two mutations), and `TestNetworkOnly` runs the real tracer
([suite](../integration/suite.md)). el9:
[el9/network-only.md](../el9/network-only.md).

**What it costs and saves** (laptop, 7.3.4, busy with other tasks'
gates; a scratch test, not in the repository: a traced child makes
300,000 one-byte file writes, 300,000 one-byte socket writes and
40,000 `pwrite64` calls to warm up, three rounds, the modes in
turn):

| Mode | Records to user space | File write, ns per call | Socket write, ns per call |
|---|---|---|---|
| untraced | 0 | 1810–2375 | 967–1611 |
| default, folded | 80,054–80,060 | 2301–3169 | 1317–2329 |
| network-only, folded | 32–42 | 2339–4024 | 1395–2175 |
| default, unfolded | 1,280,027 | 2541–2979 | 1688–1899 |
| network-only, unfolded | 600,019 | 2175–2566 | 1462–1862 |

A file write's loop holds an `lseek` too, which no mode traces.
Unfolded, the default sends two records for every call, and the
network-only run only the socket writes' 600,000: the file writes'
600,000 are dropped by the filter, and `pwrite64` is not attached.
Folded, both runs fold the writes into a few records, and the
default's 80,000 are the `pwrite64` calls. In the traced process a
dropped file write cost 276 to 455 ns less than an unfolded traced
one in each round, and about what a folded one costs (the rounds
differ by more than the modes). A socket write pays the walk and
shows no difference outside the rounds' spread. The tracer's own
CPU time, which decision #25 found to be the larger cost per
record, was not measured.
