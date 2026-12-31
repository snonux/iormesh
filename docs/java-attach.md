# Attaching the Java agent

The Java agent (`iormesh-agent.jar`, milestones.md "M3 — Java agent")
names the Java method, stack and thread behind each syscall of a
JVM. It gets into a JVM in one of two ways (decision #2):

- **`-javaagent` at launch — the primary path.** The JVM starts
  with `-javaagent:/opt/iormesh/lib/iormesh-agent.jar=spool=DIR` and
  `iormesh run -spool DIR` joins its I/O from the first syscall
  on. Silent, nothing missed. A session shows only what the JVM
  did while it traced it, even if the JVM started earlier (see
  "Only the session's own requests").
- **Live attach to a running JVM** — for "trace this PID now"
  without a restart, at the cost of the caveats below.

## Parts

This file is the index: each part below is its own file. Read the summaries,
then open only the part you need.

- [The Java agent on deployed hosts](java-attach/deploy.md) — how the jar
  ships and installs, `-javaagent` at launch, and a late JVM's start-up (a
  systemd drop-in, pods).
  - [On hosts iormeshctl deploys
    to](java-attach/deploy.md#on-hosts-iormeshctl-deploys-to)
    - [A late JVM's start-up](java-attach/deploy.md#a-late-jvms-start-up)
- [Live attach, its caveats and safety](java-attach/live-attach.md) — `run
  -agent` and `iormesh attach`, the late attach and its bounds, the attach
  protocol, the caveats (JEP 451, users, containers) and what keeps the
  target JVM safe.
  - [Live attach](java-attach/live-attach.md#live-attach)
  - [Caveats](java-attach/live-attach.md#caveats)
  - [Safety](java-attach/live-attach.md#safety)
- [A JVM across sessions](java-attach/sessions.md) — identity rules, the
  reader epoch and
  resync, one reader per ring, a ring's lifetime, the dormant agent, mixed
  versions, why a session shows only its own requests, and a ring in
  another session's spool: its lookup and the hand-over.
  - [Second sessions](java-attach/sessions.md#second-sessions)
    - [Only the session's own
      requests](java-attach/sessions.md#only-the-sessions-own-requests)
    - [Another session's
      ring](java-attach/sessions.md#another-sessions-ring)
- [The JDKs the attach was checked on](java-attach/jdks.md) — the JDK table,
  Amazon Corretto 21 on the laptop and on Rocky 9.9 (bq4), following a JVM
  on JDK 25 and Corretto 21 (tq4), and what is not checked on Corretto.
  - [Checked JDKs](java-attach/jdks.md#checked-jdks)
