# A JVM across sessions

Part of [Attaching the Java agent](../java-attach.md).

## Second sessions

A JVM outlives tracer sessions: a session ends (after 4 h by
default), the tracer restarts or is redeployed, and the JVM keeps
its agent. The ring is consume-once, and the agent writes its
dictionary records — the hook table (HOOK), each thread
(THREAD), stack (STACK) and class (CLASS) — once each, so a later
session would read brackets it could never attribute. Each reader
therefore adds one to the ring header's reader epoch (offset 40)
when it opens the ring (task 5j4, decisions.md #27). The agent's
watermark thread polls the word every tick (`watermark=`, 10 ms):
the first reader finds everything still in the ring and needs
nothing; from the second reader on, the thread writes the hook
table again, closes it with a WATERMARK, and bumps a generation
that makes each thread, stack and class be written once more at
its next bracket. The tracer probes the JVM's natives once that
WATERMARK has arrived, as it waits for the install's table (task
tf4). While the ring is too full for the whole table — a new
reader still freeing what the last session left — the agent
writes no watermark at all and retries the table every tick, so
the tracer never probes a partly resent table; it holds the JVM's
syscalls meanwhile, up to its join timeout. Brackets read before
the resent table stay unattributed until their thread and stack
show up again.

A ring has one reader at a time (decisions.md #45). A session
finds every ring of its spool, also those of JVMs it does not
trace: those it only maps and checks, without a lock or any
change, so a session that does trace the JVM can read it. Once
the trace names the ring's process, the session takes an
exclusive lock (`flock`) on the file it opened and checks it
again: one link at most, and the owner, size and header it found.
Only then does it bump the reader epoch and read. It holds the
lock until it closes the ring; the kernel drops it when the
tracer dies, `kill -9` included. A ring whose name is gone or
replaced by then is still read through the open file, since its
JVM deletes it as it exits. If another session reads the ring, it
is left as it is, named once on stderr, and tried again at every
poll (every 50 ms while events come, else at the 200 ms tick), so
the session takes over once the other one ends, or hands it over
(below, "Another session's ring"). Until then its events of that
JVM stay unattributed. Before this lock both sessions read the
ring and each lost what the other took; a tracer older than the lock does
not take it and still does. The JVM's own user can hold the lock
too and so keep their own JVM unattributed, which they can do
anyway, by truncating the ring.

The resync costs the application what its first brackets cost (a
THREAD per thread, a stack walk's description and a CLASS per
distinct call site), happens at most once a second however often
readers open the ring (one asked for sooner waits), and never
blocks or throws into an application thread. With `watermark=0`
there is no watermark thread and no resync. Loading the agent
into a JVM that has it already (`iormesh attach` again, a second
`-javaagent`) installs nothing twice but asks for the same
resync; the first load's ring and options stay. It finds the
bridge in the bootstrap loader before extracting anything (task
8j4), so it costs the JVM no temporary jar, descriptor, mapping
or bootstrap search-path entry.

A ring therefore lives as long as its JVM (task 2j4, decisions.md #27).
The JVM's agent unlinks its own ring in its shutdown hook, right
after the last watermark: a tracer that reads the ring has had it
mapped since its first scan, and unlinking leaves the mapping
alone. A JVM killed without its shutdown hooks (SIGKILL) leaves
the file to the tracer: the Java join, told of every traced
process's group-dead exit, reads that JVM's ring one last time
once every event the process may still have upstream is decided
(the correlator's fuse window plus the join timeout past the
exit), then closes and unlinks it and forgets the JVM; and each
spool scan unlinks a ring whose process is gone, such as one left
while no session ran. Nothing unlinks a live JVM's ring. Every
unlink looks at the entry through the spool directory's
descriptor without following a symlink and removes it only if it
is still the regular, single-link file meant — the inode the
reader mapped, the scan listed, or the agent created — so a new
JVM that reused the pid keeps its fresh ring. The join also
forgets a virtual thread once its last bracket is Retain (10 s)
behind the watermark; the agent writes a virtual thread's THREAD
record again at its first bracket 5 s after the last one, so the
thread is known as virtual again before its I/O is joined (an
older agent leaves such a thread unnamed and unflagged, like one
whose THREAD record was dropped). A virtual thread idle that long
then gets a second, identical row in the thread table.

Between sessions the agent goes dormant (task ej4, decisions.md #27).
Once the ring's tail has stood still for 10 s while the ring kept
dropping records (it is full; the watermark thread's own
watermarks drop when the application is quiet) and no reader
bumped the epoch, the watermark thread sets a flag that every
hook reads first among its work: a dormant hook walks no stack and
runs no HTTP probe, and counts the record it skipped as dropped
in the ring header, as the full ring would have, so the watermarks
stay honest about the time it slept. A DNS lookup counts nothing
and is recorded at its next resolution. An awake hook pays one
volatile read for this. The flag clears as soon as the tail moves
(a stalled tracer draining again) or the epoch does (a new
reader), or the agent is loaded again, and waking goes through
the same resync as a new reader. Without the watermark thread
(`watermark=0`) the agent never goes dormant.

Mixed versions: the epoch sits in what was zero padding, so the
ring format version did not change. An agent older than 5j4 never
reads the word: under a newer tracer its first session works and
later ones get no hook table (attribution none), as before; a
newer jar loaded into such a JVM says it found an older agent and
changes nothing. A tracer older than 5j4 never bumps it: a newer
agent under it resyncs only when loaded again (an old
`iormesh attach` still triggers that), which the old tracer reads
as duplicate HOOK rows. The first newer session after old ones
still gets a resync: the agent sees the epoch move after the
ring's tail already had, so some earlier reader consumed the
dictionary.

For [identity rules](../caller-identity.md), ring v9 uses bytes
352–383 of header padding for the SHA-256 digest of the original
file, zero without rules. The first agent keeps its configuration.
A requested digest mismatch gives a restart warning. The tracer
ignores identity records without matching rules. An older reader
skips record type 9 and counts an unknown record. Older strict
trace readers reject the appended `auth` kind. Upgrade readers
before enabling rules. The new agent option is omitted by default.

### Only the session's own requests

The agent records while no session reads its ring (until it is
full), and the next reader drains it all: a later session, or the
first one on a JVM that has had the agent since its start. A
session shows an HTTP or DNS record only if it completed at or
after the moment it began to trace that JVM (task yr4, decisions.md
#27): for the `-pid` targets and the port's owners at the start,
when the tracer had attached its programs; for a running JVM taken
on later (a `-pattern`'s match at the start, a port's new owner),
right after the tracer added it; for a `-pattern` match at its
exec, the exec; for a child followed from its fork, all of it. Not
the session's header nor the `attach` event: they come up to a
second after the first traced syscall. The moment is compared on
the agent's clock (CLOCK_MONOTONIC), so a suspend changes nothing.

A request that began before and completed after it is in the trace
whole, with its real start, latency and `held`: the only event that
may begin earlier. The others are left out — no event, no method
row — and counted in the summary line (`, before the session N`),
not as loss. They take no ordinal (`req_seq`) unless their record
carries a connection id (below); an earlier `sendAsync` still stops
the numbering. So the first
session on a JVM started earlier with
`-javaagent` no longer shows what it served before, and a host name
resolved only then has no `dns` event until its next new mapping.
Thread names the agent wrote meanwhile stay in the thread table:
the session's events need them. A JVM in another time namespace
has another CLOCK_MONOTONIC, which the tracer does not correct, so
this rule is off by its offset there. A JVM stamps its own records:
it can hide or show only its own requests
([security.md](../security.md)).

Two edges remain. A JVM that execs and matches a `-pattern`
between the session's exec watch and its start scan is adopted by
the scan first, at the scan's moment, and its exec record lowers
that to the exec only when handled; records read in between are
judged by the later moment, so requests between the exec and the
scan can be left out (its syscalls then are in the attach gap
anyway). When the tracer cannot read the clock offset to convert
an exec's time, it takes the moment it adopts the JVM instead: later,
so it may leave out more, never show older. (A JVM that was
SIGKILLed or crashed within about 50 ms of creating its ring, and is
adopted while still an unreaped zombie, takes the moment from the
join's list of recently exited incarnations, kept ten seconds, task
is4.)

The agent's drop counters in the ring header run as long as the
ring, so a session counts only what the agent dropped since a
reader last drained the ring up to its head (task zr4,
decisions.md #60): its `agent lost` and the drops that stop
`req_seq` are its own, not an earlier session's. Drops while no
session read the ring do count: the next session reads what the
agent kept.

Ordinals pair the two ends only if both rings hold every request
of the connection (task 0s4, decisions.md #62). A JVM's end
numbers a connection the session saw begin after the agent created
its ring and, when another reader had read the ring before this
session took it, after that take. A connection open before the
session gets no `req_seq` on an end whose records carry no
connection id: its hops pair by time. A record of ring version 9
may carry one (task 9u4, decisions.md #70): the agent's per-JVM
number for the connection object the request ran on. An end whose
agent was loaded with `-javaagent` (marked in the ring header) and
whose ring no other reader took from counts each id's requests
from the ring's first record, those before the session included,
and numbers the session's own after them; a connection open before
the session then keeps `req_seq` safely. Counting the requests by
the ends they name would not: an earlier connection on a reused
port shares them. A live attach, a ring read before, an agent of
ring version 8 and the libraries with no such object (Apache,
servlets, `java.net.http`) keep the rule above. One edge remains:
a connection begun while a live attach was still installing its
HTTP hooks can still be numbered short.

### Another session's ring

The agent keeps the spool of its first load (task rq4, decision
#58). A JVM that got it from another session — one that followed
it, one of another project, one that has ended or was killed — or
from a `-javaagent` with another `spool=`, writes its ring where
this session never scans. So a session with `-spool` also looks for
a traced process's ring among the process's own mappings: when it
begins to trace a running or exec'ing process or takes one on,
after each of its own agent loads, and 1, 2, 4, 8 and 16 s after
either. It opens the mapping through `/proc/<pid>/map_files`, the
very file the JVM maps, and checks it as a spool's ring: a regular
file of the JVM's user with at most one link, a header naming the
JVM's pid, created after the JVM started, and the process still the
one traced after the open. Exactly one mapping must pass. A ring
whose header is not written yet is tried again; a JVM in another PID
namespace is not looked up, without a word. The ring is then read
like a spool's (one reader, one lock), and found twice — in the
session's own spool too, as after its own load — it is still one
ring, which keeps the spool's name: the session removes it once a
SIGKILL ended the JVM, as above. A ring in another spool this
session never deletes; that spool's scan does once the JVM is gone.
A load that finds no ring
in the session's spool now says that the JVM may have had the agent
already. At most 1024 processes wait for a lookup; the next one is
named once (`java ring of pid N not looked for: …`). A traced child
that execs a JVM is looked up only after a load of the session's
own.

A session that only *follows* a JVM gives its ring up when another
live session traces that JVM as a target: the request is that
session's entry in its kernel `target_map`, read as decision #55
reads claims, so no file and no user can make or stop one. At each
tick (200 ms) it reads the ring once more, gives up its lock
without deleting anything, and names it once (`java ring of pid N
handed over to the session that traces it as a target`). Its later
events of that JVM are unattributed at once and counted in its
summary line (`handed over N`). When no session targets the JVM any
more, it takes the ring back (`… read again: no other session
targets it`), as a new reader, with the resync that brings; a
session that cannot see the other sessions keeps its rings and says
so once. A target, explicit or not, never gives its ring up.

The window in which the targeting session misses Java records of
the JVM is the follower's last tick before the hand-over (the ring
is consume-once; the owner accepted this). On top comes what any
new reader of a ring waits for: the agent's resync, at most once a
second. Measured on JDK 25 (TestFollowLocalHandover, five runs):
the hand-over came 0.03 to 153 ms after the target's session was
ready, and that session read the ring's resent hook table 1.205 to
1.216 s after it was ready. A session of another spool read a ring
left by an ended or killed session about 200 ms (201 to 251 ms)
after it was ready.
