# Live attach, its caveats and safety

Part of [Attaching the Java agent](../java-attach.md).

## Live attach

With the installed binary through sudo, load the agent into the JVMs
the session starts with:

```
sudo /opt/iormesh/bin/iormesh run -pid 4242 -project shop \
    -spool /opt/iormesh/spool/shop -agent /opt/iormesh/lib/iormesh-agent.jar
```

Such a session is confined
([sudoers.md](../security/sudoers.md#signed-tracer-binary-and-sudo)):
it refuses `-out`, its spool must be `/opt/iormesh/spool/<project>`
(it creates the directories) and its jar the installed one. It writes
parquet segments to `/opt/iormesh/traces/<project>/ready`. Through
sudo, the installed binary refuses `iormesh attach` altogether.

A build outside `/opt/iormesh`, run with your own full sudo, is not
confined (unless `/opt/iormesh/bin/iormesh` is a symlink). It takes
`-out` and any spool, and it can load the agent later:

```
# -spool creates only its last directory, so make the one above it.
# Only root may write to it, as -out must not be in a directory that
# other users can write to: root would follow their symlinks there
sudo install -d -m 755 /var/lib/iormesh

# load the agent into the JVMs the session starts with
sudo bin/iormesh run -pid 4242 -project shop -out /var/lib/iormesh/trace \
    -spool /var/lib/iormesh/spool -agent /opt/iormesh/lib/iormesh-agent.jar

# or load it later, into a JVM a `run -spool` is already tracing;
# -spool is that run's spool
sudo bin/iormesh attach -pid 4242 -agent /opt/iormesh/lib/iormesh-agent.jar \
    -spool /var/lib/iormesh/spool
```

Run by root without sudo (no `SUDO_UID` in its environment), the
installed binary takes the second form too.

`run -agent` attaches to the processes the session starts with —
the `-pid` list, the `-listen-port` owners, the JVMs a `-pattern`
finds running at start — before its `-ready` file appears; a
process that is no JVM is noted and traced without Java
attribution. A JVM that appears later in the session gets the
agent too (late attach, task lh4): a pattern match exec'd later,
a traced process — a child forked later included — that execs a
JVM, a restarted `-listen-port` owner the session adopts, and,
as the session follows local peers (by default on a host), every
followed JVM, whoever runs it
([trace-scope.md](../trace-scope.md#following-local-peers)). Such a
JVM is still starting at its exec, so the tracer tries it every
250 ms from its exec until the load succeeds, for at most 30 s:
a process that still maps no `libjvm.so` 5 s after its exec is
no JVM and dropped without a word, a JVM without its SIGQUIT
handler yet or still starting (see "Safety") is tried again. One that refuses
(`-XX:+DisableAttachMechanism`, dynamic loading disabled, no
stage possible), is still not ready after 30 s or exits first is
named once on stderr, `no Java attribution for pid N: …`, and
never tried again; a load prints the same `agent loaded into
pid N` line as at start. A JVM the session starts with that
execs while its own start-time load still runs is left to that
load, so it never gets two SIGQUITs at once (task 7l4); it is
tried late afterwards, its windows from that exec, only if its
load found no JVM or no SIGQUIT handler yet — one loaded or
refused then gets no agent in the new image. What counts is
when the exec was made, not when its record arrives (task dl4):
a load that times out waiting for the socket after its SIGQUIT
takes 10 s, and an exec record from before its end that arrives
only after it is left to that load as well, so even then the
JVM gets no second SIGQUIT. Its claim ends
with its own load, not the others' (task 9l4): a JVM loaded at
start that execs a new JVM while a later pid's load still runs
gets the late attach there like any other exec. Every check of
the start-time attach applies unchanged — the same handshake
and its checks of the JVM's uid and namespaces, the same trusted (in a confined
session pinned) jar, a stage inside a foreign root removed when
the session ends. The attaches run beside the trace, never in
its loop: at most 2 handshakes at a time and 64 processes
waiting. JVMs the session only follows have bounds of their own
and take none of that: 1 handshake, 16 processes being tried and
1024 waiting for their turn, each checked by its start time
before the load, so a reused pid never gets the agent. A process
past those 1024 gets none, which is named. A followed JVM that
becomes a target moves to the targets' bounds. A process exec'd
while 64 wait gets nothing; the first one of each such overflow
is named on stderr (`… pid N gets no agent, nor does any other
process exec'd before one of them is done`), and once a waiting
attach ends, processes exec'd after are tried again and the next
overflow is named anew. The I/O such a JVM does before its load
stays unattributed — its start-up, mostly —
so give a JVM whose start matters `-javaagent`, e.g. through
`JAVA_TOOL_OPTIONS`. A process forked without an exec (a JVM's
fork) is no new JVM and gets nothing; one that turns up in the
start-time scan and execs while it is loaded, its exec record
reaching the session only after that load ended, may be loaded
twice: the agent, already installed, installs nothing twice but
resyncs its ring, as for any second load (above). `iormesh
attach` returns once the JVM
confirmed the agent started; the running tracer then prints
`java agent of pid N joined, K natives probed` at its next spool
scan (within ≈200 ms) — from there on the JVM's I/O is
attributed. What the line guarantees once `iormesh attach` has
returned too: every hook is installed (the load returns after
the agent's retransformation) and every native of the agent's
whole hook table is probed, so a call the JVM makes from then on
is bracketed and marked. The tracer waits for the table to be
complete (a record after its last row) before it probes;
probing a partly written table left later hooks' I/O
unattributed (task tf4).

The tracer needs no JDK: it speaks HotSpot's attach protocol
itself (`internal/javaattach`, the same handshake `jcmd` and
`VirtualMachine.attach` use). It creates the trigger file
`.attach_pid<pid>` in the JVM's working directory (or its
`/tmp`), sends one SIGQUIT, waits for the JVM's socket
`/tmp/.java_pid<pid>` (reached through `/proc/<pid>/root`) and
sends the load request over it. That is a client connection to
the JVM's own socket: the tracer still listens on nothing.

## Caveats

- **Everything before the attach is missed.** The agent brackets
  only what runs after it installed: earlier I/O stays
  `attribution: none`, and the tracer never guesses it. The same
  holds for state built before the attach — a connection's HTTP
  codec created earlier is not tracked (the agent poisons Netty
  codecs it did not see created), and the OTEL span context is
  read only once the app's OTEL storage is armed (a live attach
  arms the ones already initialized).
  Likewise a connection open before the attach gets no `req_seq`
  on this JVM's end, as its ring lacks the connection's earlier
  requests (under `-javaagent` one open before the session is
  numbered by the connection id of its requests;
  [sessions.md](sessions.md#only-the-sessions-own-requests),
  decisions.md #62, #70).
- **JEP 451's warning.** From JDK 21 on, a JVM that loads an agent
  dynamically prints four lines on its own stderr:

  ```
  WARNING: A Java agent has been loaded dynamically (/opt/iormesh/lib/iormesh-agent.jar)
  WARNING: If a serviceability tool is in use, please run with -XX:+EnableDynamicAgentLoading to hide this warning
  WARNING: If a serviceability tool is not in use, please run with -Djdk.instrument.traceUsage for more information
  WARNING: Dynamic loading of agents will be disallowed by default in a future release
  ```

  Starting the JVM with `-XX:+EnableDynamicAgentLoading` silences
  it. JDK 17 prints nothing.
- **Dynamic loading disabled.** A JVM started with
  `-XX:-EnableDynamicAgentLoading` refuses the load — as every JVM
  will once a later release makes that the default (JEP 451). The
  JVM keeps running unharmed; the attach fails with
  `dynamic agent loading is disabled in the target JVM (start it
  with -XX:+EnableDynamicAgentLoading, or use -javaagent)` (exit
  1 for `iormesh attach`, a note and no Java attribution for that
  JVM under `run -agent`), and the tracer does not retry. Opt in
  with `-XX:+EnableDynamicAgentLoading` at the JVM's next start,
  or switch to `-javaagent`.
- **Loaded classes are retransformed.** The JDK's I/O classes are
  loaded long before the attach, so the agent rewrites them in
  place: S1 measured ≈90–130 ms for the install on a loaded host
  (≈150–175 ms with the handshake), with the JIT dropping the
  compiled code of the rewritten methods.
- **The install's own I/O is in the trace.** Reading the agent
  jar, extracting its bridge jar into the JVM's temporary
  directory and creating the ring show up as the JVM's events on
  its `Attach Listener` thread, attribution none. A repeated load
  reads the agent jar only: the bridge and ring are there.
- **Users.** The JVM accepts an attacher whose effective uid (and
  gid) are its own, or root. `iormesh` runs as root, so it reaches
  a JVM of any user — but the agent then runs as that user: the
  jar must be readable by it (`/opt/iormesh`, not a mode-0700 home
  directory; a session refuses a JVM that cannot reach the jar or
  the spool, by the modes on the path, decision #79) and, since
  root loads it into every user's JVM, changeable by nobody but
  root (see "Safety"); the spool (mode 1733) is writable by all,
  so the tracer reads a ring only once its process is traced (an
  event of that pid and incarnation, its attach or fork event at
  the latest, has passed the Java join). A ring found earlier —
  the agent loaded at exec through `JAVA_TOOL_OPTIONS`, before the
  session adopted the JVM — waits unread and is read from then on;
  one of a JVM the session never traces (it inherited
  `JAVA_TOOL_OPTIONS` but is no target) is never read: no events,
  no table rows, no probes. Nor is a ring whose JVM's start time
  cannot be read when it is found. Another user's `<pid>.ring` in
  the spool, which the agent cannot delete, does not stop it: it
  creates `<pid>.<hex>.ring` instead (task 9j4), checked the same
  way. A ring is at most 64 MiB (`ringsize=`) and a record at most
  64 KiB ([security.md](../security.md), "The agent spool is
  untrusted input").
- **Containers.** Paths are resolved inside the JVM's mount
  namespace. For a JVM in another one (an app container beside
  an in-pod tracer, decision #14, provisional), `run -agent`
  stages a copy of the jar and a spool inside the JVM's root:
  `/tmp/iormesh-<random>/` (root's, 0755) holding
  `iormesh-agent.jar` and `spool/` (1733), created through
  descriptors opened from `/proc/<pid>/root`, refused when the
  JVM's `/` or `/tmp` could be swapped by another user (not
  root's or the JVM user's, or writable by others without the
  sticky bit), read through its held descriptor and removed
  when the session ends. A JVM without a writable, trusted
  `/tmp` (an `emptyDir` at `/tmp`, 0777 and not sticky, is not
  trusted), or in another PID namespace than the tracer's, gets
  no Java attribution and a note naming `-javaagent`; a non-root
  JVM in a root-owned 1777 `/tmp` is staged for like any other.
  `iormesh attach` stages nothing — its spool belongs to a
  separate `run` — so for it the jar and spool must exist in the
  JVM's namespace under the same names, and for a JVM in another
  mount namespace it says it could not verify the ring. In a pod
  the tracer needs `SYS_PTRACE`, `DAC_OVERRIDE`, `KILL` and
  `CHECKPOINT_RESTORE` ([security.md](../security.md)
  "Kubernetes"). When the app container restarts, the JVM that
  comes back starts after the tracer and gets the agent from `run
  -agent` only when the session follows it — a `-pattern` match,
  a restarted `-listen-port` owner — through the late attach
  ("Live attach" above), staged like any other. A debug-mode tracer does not even outlive the restart:
  `kubectl debug --target` puts it in the app container's PID
  namespace, and the kernel kills it along with that namespace's
  init (task ah4). `iormeshctl deploy` then starts a fresh debug
  tracer, which live-attaches to the JVM running at that point. For
  a pod that restarts, use the sidecar and `-javaagent`
  (decisions.md #14).

## Safety

An attach must never take the target down. SIGQUIT's default
action kills a process, and a JVM whose attach listener already
runs answers it with a thread dump on its stdout, so the tracer:

- refuses a process that maps no `libjvm.so`
  (`not a HotSpot JVM`), and a JVM without a SIGQUIT handler yet
  — still starting; try again once it runs
  (`the JVM has no SIGQUIT handler`). A JVM run with `-Xrs`
  starts its listener at startup and needs no signal: it attaches;
- waits for a JVM that has the handler but is still starting: a
  signal sent then can be lost, and the JVM gets only one. It has
  started once its `VM Periodic Task Thread` and `Notification
  Thread` run, or once it is 20 s old. If that takes longer than
  the attach's 10 s, the line says `the JVM is still starting`. A
  JVM whose listener runs but which still refuses the load for that
  reason is asked again, without another signal;
- refuses a JVM with `-XX:+DisableAttachMechanism` on its command
  line or in `JAVA_TOOL_OPTIONS`/`JDK_JAVA_OPTIONS`. The flag in
  an `@argfile` is not seen: such a JVM prints a thread dump and
  the attach times out;
- signals only when the socket is missing, once, through a pidfd
  (a recycled pid is never signalled), and removes its trigger
  file afterwards. A socket a `/tmp` cleaner deleted under a
  running listener gets the signal too — a thread dump, as with
  `jcmd`. A trigger file that is there already is used only if it
  is a regular file of root or the JVM's user; anything else (a
  planted symlink, another user's file) refuses the attach before
  any signal;
- sends the load request only when the connected peer is the
  target process itself: the kernel's `SO_PEERCRED` must name the
  target's pid and effective uid. The socket's path is the
  target's to point anywhere — a symlink to a root JVM's socket
  is refused, whatever the path's owner;
- bounds the whole attach by `-timeout` (default 10 s; `run
  -agent` uses 10 s per JVM, while it keeps reading the BPF
  stream — per try for a late attach, whose tries a JVM still
  starting ends quickly). Giving up never touches the JVM again, but a load the
  JVM already started still completes inside it — a running
  `run -spool` then picks up its ring at the next scan.

The tracer runs as root and the target owns every path of the
handshake, so it also never lets the target steer it into the
host's tree: the JVM's working directory and `/tmp` are opened
as directory fds — `/tmp` with `openat2`'s `RESOLVE_IN_ROOT`,
refusing a `/tmp` that is a symlink — and the trigger file is
created (`O_EXCL|O_NOFOLLOW`), checked and removed relative to
those fds, never re-resolved by path. And it loads only an agent
jar nobody else can change: the jar and every directory above it
must belong to root or the caller and not be writable by group or
others (a sticky directory such as `/tmp` excepted); the JVM gets
the jar's resolved real path.
