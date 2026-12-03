# Exact process starts

Part of [Socket edge cases](../sockets.md).

## Exact process starts (task iq4, 2026-11-30)

These tests check only the stamps of decision #47. Nothing uses the
stamps yet. All of them are in `mage bpfRootTest`.

`TestStartStamps` and, in a PID namespace of its own,
`TestStartStampsPidNS` (`internal/startstamp_root_test.go`) trace a
child of the test binary. It runs every command on a thread that
started in a later clock tick than its process, so a thread's start
never passes for the leader's. Rounded down to a clock tick, each
start must be field 22 of `/proc/<pid>/stat`, and all of one process's
must be equal to the nanosecond:

- a socket connected before the session, a connect and an accept. For
  the first and the last, also the next state change, which has the
  start saved in the map;
- the fork record: the creator's start, where the child's is in
  another clock tick;
- the exec, argv and exit records of the child, and the exit record of
  a thread;
- an exec by a thread that is not the leader, and the exit after it;
- a child that shuts down its parent's socket: still the parent's pid
  and start. If it calls connect on the socket first, they are the
  child's;
- a state change after the owner has exited and been reaped. The peer
  had not read, so the socket could send its FIN only once the test
  process, which does not own it, read the rest.

`TestStartStampExecWatch` checks the exec record of an untraced
process. `TestSockOwnerStartPair` writes owners into its own map. The
state change and the final snapshot must have start 0, and the pid
and fd as written, if the check does not hold for the pid, the start
and this socket's address:

- another socket's whole owner, for a socket that has no file: it was
  closed while its peer did not read, so nothing compares the inode;
- the same pid with a later process's start and that process's check
  for another socket;
- mixes of two owners. In three of them, the two values that differ
  from the check's cancel out under a plain XOR: pid and address,
  start and address, or pid and start.

Two owners of this very socket, one with a file and one without, must
keep their exact start. The test writes the entries itself: it does
not make the kernel reuse an element while a program reads it.
`TestStartFallback` is described in
[the el9 runbook](../el9.md#el9-runbook-and-runs). The decoder tests are
in `internal/types/startstamp_test.go`.

Each of these changes was made alone, and a test failed every time: a
thread's start, the current task's in a state change, the first
owner's after a second registration, the child's in the fork record,
the wrong offset in the exec decoder, no check at all, and each of the
three existence checks left out. Nothing forces the seeding walk onto
a released thread, so no test covers the `sighand` check itself.

The check with the address (review of iq4): on b08cb9c, whose check
was `start ^ pid`, the first two cases above and "pid and start"
failed in both readers. Then each of these failed, made alone:

- the address left out where it is read, or on both sides in C: the
  two controls. Where it is read, real sockets fail as well;
- left out for connect and accept: real sockets in `TestStartStamps`
  and `TestStartStampsPidNS`. Left out for the seeding: only the
  seeded socket's state change in these two, as its snapshot does not
  use the map;
- left out in C and in the test's copy of the check: exactly the first
  two cases above;
- a plain XOR of all three, in C and in the test's copy: exactly the
  three that cancel out;
- no check in the final snapshot, or none in the state handler: all
  eight cases that must have start 0, only in that record.

With a thread's start instead of the leader's, these fail in both
tests now that all checks run: connect, accept and its state change,
the inherited socket, the fork by a thread, a thread's exit, the
child's exec and argv against its exit, the process's exit, and the
state change after it. Not affected are the seeded socket (the walk
visits the leader there), the socket registered again (its child
calls connect on the leader), and the exec and argv records of the
exec by a thread, as that exec copies the start.
