# Runbook: which sampling for this workload

For the agent: follow it top to bottom. It ends with one set of
flags per project. What the flags do is in
[sampling](../../../sampling.md).

**Know first.** The mesh (services, edges, connections, files) and
all byte and call totals are exact at any setting. Sampling only
decides how many single reads and writes are recorded with their
thread, Java stack and latency. So never refuse a mesh because the
trace is sampled, and never scale totals up.

**Default answer: change nothing.** The default records everything
under 2000 events per second and samples above it. Pick something
else only when a step below says so.

## 1. Ask what the user wants to learn

| The user wants | Go to |
|---|---|
| who talks to whom, which files, how many bytes | step 2 |
| why something is slow or fails | step 3 |
| every single call of one request or test | step 4 |
| to trace for days, or many hosts | step 5 |

## 2. Only the mesh and totals

- Use the default.
- The user wants no file activity at all: add
  `-no-trace-families=file`. This saves more than any sampling.

## 3. Slow or failing calls

- Use the default: errors and calls of 100 ms or more are
  recorded at any share.
- "Slow" means less than 100 ms for this service: put
  `-sample-always=errors,slow=20ms` with the user's number. Not
  under 10 ms: too many calls would match.
- One connection matters most, such as the database on port 5432:
  `-sample-always=errors,slow=100ms,port=5432`. Repeat `errors` and
  `slow`: the list replaces the default.
- An always port is not held under the budget. Do not name a port
  that carries most of the traffic.

## 4. Every single call

- A short run on a quiet host or a test system:
  `-sample=off` with `-duration 10m` or less.
- On a busy production host: do not. Say why (the trace can
  lose records and takes long to merge), and offer step 3 with
  an always port.

## 5. Long runs and many hosts

Merge time decides here. All hosts together should stay under
about 300 million events per build: about 6 minutes on 4 cores.

1. Events per build, at most = budget × seconds in the build × hosts.
   Example: 2000 × 3600 × 10 hosts = 72 million for one hour:
   one to two minutes.
2. Over 300 million: build a window (`iormeshctl build -last 1h`)
   before you lower anything.
3. The user needs the whole period in one build: lower the budget,
   for example `-sample-budget=500`.

## 6. Look at the traffic

| Traffic | Add |
|---|---|
| health checks or a metrics endpoint on a port of its own | `-sample-never=port=9090` |
| a file-heavy target (database, log shipper, search index) whose network matters | `-sample=net=100%,file=1%` |
| a proxy or gateway: many connections, few files | nothing |
| mostly UDP (DNS server, StatsD, QUIC) | nothing helps, UDP is always recorded: trace fewer processes or a shorter time |
| thousands of file opens or new connections per second | not sampled: `-no-trace-families=file`, or fewer processes |

Drop what is never useful (`-sample-never`), sample what is only
noisy (`-sample`). Do not use `-sample-never` to save volume on a
port the user cares about.

## 7. Apply it

Explain the step and wait for a yes, as for every change on a host.
The flags go after HOST. Repeat all flags the project already has:
`add` replaces the entry.

```sh
iormeshctl list
iormeshctl add -project shop -pattern '*/shop.jar*' app1 -duration 8h -sample-never=port=9090
iormeshctl deploy app1
```

## 8. Check after two minutes, and once more after a day

```sh
iormeshctl status
iormeshctl show health
```

| You see | It means | Do |
|---|---|---|
| no `busy:` note | under the budget, nothing is sampled | nothing |
| `busy: sampling 10% of connections, …` | the limit works | nothing, unless the user misses single calls: step 3 |
| `busy: sampling 0.1% …` for long | at the floor: what cannot be sampled fills the budget | step 6 |
| `N lost` above 0 | records were lost before the limit acted | lower `-sample-budget`, add `-no-trace-families=file`, or trace fewer processes |
| `build` says it reads several GiB | the store is large | `iormeshctl build -last 1h`, then offer `iormeshctl prune` |

## Reading a sampled trace

- `args.unsampled: true` marks a sum: `args.count` calls, `bytes` in
  all. It has no thread and no Java stack. That is not an error.
- "How many calls or bytes": sums plus single events, exact.
- "Which method did it": single events only. Say that it is a sample.
- "No slow call found": certain only for calls over the `slow=`
  limit, and not for the time in which the journal says calls were
  `braked`.

In the [live workspace](live.md), use `M` to switch from connections
to client bytes per second or HTTP request events. These two weights
use the client sockets available in the process rollup. Check for
tracking limits and missing clients. A dash means insufficient data.
The refresh interval controls collection, independently of sampling
on the hosts. Capture the settings and the trace span when comparing
two runs.
