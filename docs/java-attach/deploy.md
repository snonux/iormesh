# The Java agent on deployed hosts

Part of [Attaching the Java agent](../java-attach.md).

## On hosts iormeshctl deploys to

The jar ships like the tracer (task kf4, decisions.md #28):
`mage agentBuild` copies it to `dist/iormesh-agent.jar`, `mage
sign` signs it at the release version, and `iormeshctl deploy`
pushes it to every host with a project that uses the agent — a
registry entry carrying `-spool` or `-agent` — after checking it
against the pinned key. On the host `sudo iormesh upgrade`
checks it again against the root-owned key, requires the
tracer's version, and installs it as
`/opt/iormesh/lib/iormesh-agent.jar` (root's, 0644). A deployed
session may use only that jar and its project's spool,
`-spool /opt/iormesh/spool/<project> -agent
/opt/iormesh/lib/iormesh-agent.jar` on the registry entry; the
`add` and `deploy` commands are in the guide,
[8. Java code flow and query](../guide/08-java-query.md#turn-on-the-java-agent).

`-agent` reaches the JVMs running when the session starts. A
JVM started later, matched at exec, needs the agent at launch —
the same installed jar, e.g. through the environment so the
command line the pattern matches stays as it is:

```
JAVA_TOOL_OPTIONS=-javaagent:/opt/iormesh/lib/iormesh-agent.jar=spool=/opt/iormesh/spool/shop \
    java -jar shop.jar
```

That line is an example for operators, not something iormesh
sets: the product never touches a JVM's environment. The M4
acceptance runner uses it to start its microservices
([testing.md](../testing/m4-acceptance.md#m4-acceptance-on-two-real-hosts-task-lb4)).
Mind what `JAVA_TOOL_OPTIONS` does: every JVM started with it
in its environment prints `Picked up JAVA_TOOL_OPTIONS: …` on
stderr, and child processes inherit it, so a JVM that spawns
other JVMs loads the agent into all of them (each writing its
ring into the same spool) — prefer `-javaagent` on the command
line where the pattern allows it.

### A late JVM's start-up

A JVM that starts during a session gets the agent by late
attach (below), up to 30 s after its exec. Its start-up I/O —
class loading, config reads, the first connections — happens
before that and stays unattributed; the tracer says so with
`agent loaded into pid N; its I/O before now stays
unattributed`. This is an accepted limit (milestones.md M3, task
mk4): only `-javaagent` at launch covers a JVM's start, and
that is a change to how the application is started, which the
operator makes. iormesh never writes an application's unit,
drop-in, environment or pod spec, and `iormeshctl deploy`
applies nothing to it.

For an application run as a systemd unit, a drop-in does it
without touching the unit file or the command line a `-pattern`
matches (here the unit `shop.service`, project `shop`):

```
sudo systemctl edit shop.service
```

```
[Service]
Environment=JAVA_TOOL_OPTIONS=-javaagent:/opt/iormesh/lib/iormesh-agent.jar=spool=/opt/iormesh/spool/shop
```

then `sudo systemctl restart shop.service`. A drop-in made for a
release up to 0.5.0 names `/run/iormesh/spool/shop`: change it to
this path and restart the service (decision #79). Before that:

- **An existing `JAVA_TOOL_OPTIONS`.** If the unit sets one
  already (`Environment=`, or an `EnvironmentFile=`, which wins
  over `Environment=`), the drop-in replaces it: put the
  `-javaagent:` option into that value instead.
- **A hardened unit.** Under `ProtectSystem=strict` `/opt` is
  read-only for the JVM; add
  `ReadWritePaths=-/opt/iormesh/spool/shop` to the drop-in so
  the agent can create its ring. A JVM in a confined SELinux
  domain may be denied the jar or the spool; the audit log
  names the denial.
- **No session running.** The spool exists from the project's
  first session after boot (the tracer mounts a tmpfs on
  `/opt/iormesh/spool`, creates it and leaves both). A JVM started
  before that finds none: its stderr (the unit's journal) gets
  `iormesh-agent: disabled: …` and it runs on without the agent.
  The next session's start-time attach (`-agent`) then loads it
  live, from that point on. A JVM started while no session runs
  but the spool exists keeps its ring there (full, it drops and
  counts), and the next session of the project picks the ring up;
  it shows only the JVM's requests from its own start on ("Only
  the session's own requests").
- **Every JVM in the unit.** All JVMs the unit starts inherit
  the variable (see the `Picked up` note above), traced or not.

Remove the drop-in (`sudo systemctl revert shop.service`, which
drops every drop-in of the unit, or delete the file `systemctl
edit` created) and restart to undo it.

In a Kubernetes pod ([kubernetes.md](../kubernetes.md#debug-or-sidecar))
`-javaagent` needs the jar and a spool shared with the tracer
inside the app container — a workload change for which iormesh
ships and tests no recipe (decision #14 is open with the
owner), so a pod's JVM start-up stays unattributed there.
