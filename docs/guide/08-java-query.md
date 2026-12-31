# 8. Java code flow and query

Without the Java agent, iormesh still sees every file and socket
call of a JVM, but not which Java code made it. With the agent,
every step carries the stack of the thread behind it (chapter 7
shows them). Programs in Go, Rust, C, C++, Python, Ruby and Bash need
no agent: `add -stacks` instead of `-java`, see [the code behind a
call](../code-stacks.md). This chapter turns the agent on for a project, then
goes from a step down to its raw events with `query`.

## Add caller identity to a Java library

The agent can record which account a handler saw and whether a check
ran. This is opt-in. Before changing the project, use the
[library runbook](../skills/iormesh-identity/references/library.md)
to fill in the methods and account paths from the versions you deploy.
Use the [trial runbook](../skills/iormesh-identity/references/trial.md)
to validate coverage on one host. For the full rules format see
[caller identity](../caller-identity.md).

## Turn on the Java agent

The agent jar ships like the tracer: a release archive carries
it (or `mage agentBuild` puts it in `dist/iormesh-agent.jar`),
you sign it with the tracer (`iormeshctl sign` or `mage sign`,
[chapter 3](03-release.md)), and `deploy` pushes it to every host
with a project that uses it, where the tracer installs it as
`/opt/iormesh/lib/iormesh-agent.jar`. `add -java` turns it on:

```sh
iormeshctl add -project shop -pattern 'java -jar */shop.jar*' -java app1 \
    -duration 8h
iormeshctl deploy app1
```

It stores the two tracer flags behind it with the entry, `-spool
/opt/iormesh/spool/shop -agent /opt/iormesh/lib/iormesh-agent.jar`,
as `list` shows; given after HOST by hand they do the same.

A deployed session may use only that jar and its own project's
spool, `/opt/iormesh/spool/<project>`. `add` refuses a project
that is already registered on the host. To add the flags to an
existing one, add them to its `flags:` list in
`~/.iormesh/servers.yaml` and `deploy` again: changed
flags stop the session and start it with the new ones (decision
#19). `iormeshctl rm -project shop app1` and `add` work too, but
only while the host has another project: rm of a host's last
project removes the host, which uninstalls `/opt/iormesh`, and the
next deploy then needs bootstrap first
(`/opt/iormesh/bin/iormesh is not installed`; run on Rocky 9.9,
task 4k4).

Up to 0.5.0 the spool was `/run/iormesh/spool/<project>`. An entry
that still says so is refused with the new value. Change it there,
and in the `-javaagent` option of every JVM that names the old one,
and restart those JVMs (decision #79).

The agent needs a home that every JVM's user can reach. On a host
with another home than `/opt/iormesh`
([chapter 4](04-register-bootstrap.md#another-directory-on-a-host)),
`-java` puts that directory into the two paths. If it lies in a home
directory (0700 on Rocky 9), the session refuses JVMs of other
users: `the JVM's user cannot reach the agent's files: uid 991 is
shut out by /home/ops (mode 0700)`.

Run on Rocky 9.9 (task 4k4), deploying a shop JVM that already
ran:

```text
$ iormeshctl deploy iom1
verified dist/iormesh-linux-amd64: iormesh-linux-amd64 0.1.0
verified dist/iormesh-agent.jar: iormesh-agent.jar 0.1.0
iom1: iormesh: iormesh-linux-amd64 0.1.0 is already installed
iom1: iormesh: installed iormesh-agent.jar 0.1.0 as /opt/iormesh/lib/iormesh-agent.jar
iom1: iormesh: started iormesh-shop.service: session b6a80912 on iom1, pid 4965, tracing pattern "java -jar */shop.jar*" until 2026-11-26T16:37:00Z
…
```

and the session's log (`journalctl -u iormesh-shop.service`):

```text
iormesh: agent loaded into pid 3876; its I/O before now stays unattributed, and unless it runs with -XX:+EnableDynamicAgentLoading the JVM printed JEP 451's warning on its stderr
iormesh: java agent of pid 3876 joined, 38 natives probed
```

What `-agent` reaches:

- **JVMs running when the session starts** get the agent at once
  (live attach). Their I/O before that moment stays unattributed.
- **JVMs started later in the session** (a later `-pattern`
  match, a restarted `-listen-port` owner) get it by late attach,
  up to 30 s after their exec. Their start-up — class loading,
  config reads, the first connections — stays unattributed; the
  tracer says so on its log: `agent loaded into pid N; its I/O
  before now stays unattributed`.
- **To cover a JVM's start**, start it with
  the option
  `-javaagent:/opt/iormesh/lib/iormesh-agent.jar=spool=/opt/iormesh/spool/shop`
  for a systemd service through a drop-in that sets
  `JAVA_TOOL_OPTIONS`. That is a change to how the application
  starts, which iormesh never makes for you.

> **Human step.** A `-javaagent` drop-in changes how a production
> service starts and needs its restart. The service owner decides
> and applies it.

**Checkpoint:** after the next `refresh`, the steps of `show
sequence` carry `at class#method(File.java:line)` frames, and
`show` reports few `unattributed` events. A JVM that refused the
agent is named on the session's log (`no Java attribution for pid
…: …`) and traced on without stacks.

Reference: [java-attach.md](../java-attach.md) (the drop-in recipe
and its caveats, live and late attach, second sessions, checked
JDKs), [troubleshooting.md](../troubleshooting.md#java-agent)
(every agent message).

## From a step to its raw events: `query`

Every step's `ref` is one raw event away. From chapter 7's
checkout, billing's rename of its invoice (step 36):

```text
$ iormeshctl query -ref iormesh-it/local/host1-79d2d3d5/4679
{"schema_version":1,"project":"iormesh-it","seq":4679,"boot_ns":1353285566928846,"wall_ns":1795512264031679218,"host_id":"machine-id","pid":2483913,"pid_incarnation":1353273770000000,"tid":2484384,"comm":"java","event":"rename","fd":-1,"fd_gen":0,"ret":0,"latency_ns":30640,"bytes":0,"args":{"path":"/tmp/TestMicroservices1125629951/002/billing.d/invoice-42.json.tmp","new_path":"/tmp/TestMicroservices1125629951/002/billing.d/invoice-42.json"},"attribution":"java","java":{"thread":"HTTP-Dispatcher","stack":[274,275,276,277,278,265,266,267,268,269]}}
```

One NDJSON line per event, in the trace schema. The `stack` holds
method ids of the session's methods table, not frames. Add
`-frames` to any query and each line with a stack ends in
`java_frames`, the same stack by name, innermost first; an id the
tables lack reads `method#ID` (decision #42). From the test golden
`internal/ctl/testdata/query_frames.golden`:

```text
$ iormeshctl query -project shop -host appJ -event openat -frames
{…,"event":"openat",…,"args":{"path":"/data/order-42.json"},"attribution":"java","java":{"thread":"worker-1","stack":[1,3]},"java_frames":["com.shop.DataStore#save(DataStore.java:42)","com.shop.Main#run(Main.java:3)"]}
```

That is the way to an event's code when no conversation holds it
— a `main` thread's unlink of a certificate, say, found with
`-file`. A conversation's steps carry their frames in `show
sequence ID -json` too (every step's stack, top first; `show
sequence` prints only the top one,
[chapter 7](07-read-the-mesh.md#one-conversation-show-sequence)),
and in the site's and the TUI's step detail. The first frame
outside the JDK is the application method, e.g. `DataStore#save`
under a `java.io.FileOutputStream#write`. From that method back to
all its events: `query -method
'iormesh.workload.scenarios.DataStore#save'`. `query -event http`
prints every http event the same way, both ends of each hop:
[query-http.ndjson](../examples/query-http.ndjson).

`query` reads the store, not a build, so it works on whatever
`collect` fetched. Its filters AND:

| Filter | Selects |
|---|---|
| `-ref REF` | one event, by a step's ref |
| `-event KIND` | one event kind, exactly (`openat`, `connect`, `http`, …) |
| `-host GLOB`, `-app GLOB`, `-pid PID`, `-thread GLOB` | where: store host or FQDN, app pattern or comm, process, Java thread name or kernel tid |
| `-file GLOB` | events naming a path the glob matches whole, and the fds opened from it |
| `-method GLOB` | a Java frame, `class#method` or `class#method(file:line)`, or a function of [another language](../code-stacks.md), `function` or `function(file:line)` |
| `-conn ID` (`-follow`) | one merged connection (and its threads' other events while they used it) |
| `-errno NAME` | calls that failed with it (`ENOENT` or `2`); `ERESTARTSYS` and the other restart codes select the rows of calls a signal interrupted ([schema](../schema/envelope.md)) |
| `-otel-trace ID` | events inside an OpenTelemetry trace's spans |
| `-from T`, `-to T` | a window; `-to` is exclusive |

`-frames` selects nothing: it adds `java_frames`, or `code_frames` for
other languages, to what the filters print.

The GLOBs are Go `path.Match` patterns: `*` stops at `/`. A
`-file` glob must match the whole path, so `-file
'/tmp/*/billing.crt'` finds a `billing.crt` one directory below
`/tmp`, while `-file '*billing.crt*'` matches no absolute path at
all. When a `-file` glob matched no path but a path's last
element, query still prints what it found (nothing, for the file)
and says so on stderr (decision #41). From the test fixture of
`internal/ctl/query_test.go`:

```text
$ iormeshctl query -file '*shop.conf*'
query: -file "*shop.conf*" matched no path, only the last element of /etc/shop.conf: '*' stops at '/' and the glob must match the whole path; try -file '/etc/*shop.conf*'
```

`T` is RFC 3339, `YYYY-MM-DDTHH:MM:SS` (UTC), or a bare
`HH:MM:SS` (UTC) while the store spans one UTC day; query echoes
the resolved window on stderr. A folded run's `run` line in `show
sequence` is such a query, ready to paste.

The output stops at `-max-bytes` (1 MiB by default); a cut slice
ends in a truncation record. From the test golden
`internal/ctl/testdata/query_capped.golden`:

```text
{"schema_version":1,"event":"truncated","args":{"emitted":3,"remaining":19}}
```

Narrow the filters rather than raising the cap.

To go through the call stacks with the source beside them instead of
reading them as text, see [browse the code](../browse-code.md).

## The rollup

`iormeshctl show report` prints the summary, then the per-run
rollup the build wrote to `report.json`: per process its files,
connections, threads with their requests in order, and the top
Java methods. It is the first thing to read (or to hand to an
LLM, [chapter 13](13-agents.md)) before slicing with `query`.

Reference: [output-contract.md](../output-contract.md) (why the
trace is shaped for reading), [schema.md](../schema.md) (every
field and event kind, the rollup),
[visualization.md](../visualization.md) (how steps, stacks and
refs are built).

---

← [7. Read the mesh](07-read-the-mesh.md) · [Contents](README.md) · Next: [9. Tracing for days](09-tracing-for-days.md) →
