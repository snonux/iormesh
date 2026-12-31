# Sampling

How a session on a busy host keeps its trace, and the merge of it,
at a size that can be handled. Sampling is on by default. To choose
a setting for a workload, follow the
[runbook](skills/iormesh/references/sampling.md); this file says
what the settings do and why. The reasons are
[decision #86](decisions/decided/sampling.md).

For [live mesh weights](visualization/renderers.md#live-controller),
distinguish the trace settings from the process rollup's socket
limits. The browser can show only the client bytes and requests
present in that build. Check for coverage gaps before comparing rates.

## The rule: the map is never sampled

Most events of a busy service are plain `read`, `write`, `send` and
`recv` calls. They say how much moved, not who talks to whom. So
only they are sampled:

| Always recorded, one by one | Sampled |
|---|---|
| process start, fork, exec, exit | `read`, `write`, `readv`, `writev` |
| connect, accept, close, TCP states | `pread64`, `pwrite64`, `preadv`, `pwritev`, `preadv2`, `pwritev2` |
| open, rename, unlink and the other path calls | `sendto`, `recvfrom`, `sendmsg`, `recvmsg` on TCP and Unix stream sockets |
| every UDP call | |
| HTTP, DNS and other records of the Java agent | |

A sampled call that is not recorded one by one is **added to a sum**
in the kernel, per process, descriptor and syscall. The sum is
sent as one event with `args.unsampled` at least every 5 seconds, and
when the descriptor closes or the process ends. It has the exact
number of calls, bytes and time.

So whatever the setting, these stay exact: services, edges,
connections, files opened, byte totals and call totals. What
gets thinner is the detail: single calls with their thread, Java
stack and latency.

This differs from trace sampling in most tools, where a dropped
trace is gone and the totals have to be scaled up.

## What is picked

- **Connections are picked whole.** A connection is recorded call by
  call, or summed, for 10 seconds at a time. The choice is a hash of
  the TCP initial sequence number, which both hosts see. So two
  tracers pick the same connections without talking to each other,
  also through NAT, and a picked one has both its ends.
- **A lower share is a part of a higher one.** What 1% picks, 10%
  picks too. Two hosts at different shares still agree on the
  connections of the lower one.
- **File and pipe calls are picked one by one**, at random.
- **Errors and slow calls are recorded at any share**: a call that
  failed (`EAGAIN` and restarts are no failures), and one that took
  100 ms or more. A socket receive is never "slow": it waits
  for the peer.

## The automatic limit

By default (`-sample auto`) everything is recorded until the session
makes more than **2000 events per second**. Then the shares are
lowered until it fits, down to 0.1%:

- three seconds over the budget, or one at three times the
  budget, lower them;
- five seconds well under the budget double them;
- when half of the ring buffer is full, the kernel sums every
  plain call at once, before a record can be lost. This also
  overrides "errors and slow calls".

A session that stays under the budget is not sampled at all.

The budget bounds the merge as well as the tracer. At 2000 events per
second all day, a host writes about 173 million events. See
[What a merge costs](#what-a-merge-costs).

## Settings

They are flags of the tracer. In `iormeshctl add` they go after
HOST, and the next `deploy` applies them.

| Flag | Default | Meaning |
|---|---|---|
| `-sample auto` | yes | everything, less when over the budget |
| `-sample 10%` | | at most 10% of connections and of file calls |
| `-sample net=25%,file=1%` | | connections and files apart |
| `-sample off` | | every call, no sums, no budget |
| `-sample-budget N` | `2000` | events per second to stay under; `0`: never lower the shares |
| `-sample-always LIST` | `errors,slow=100ms` | what to record at any share: `errors`, `slow=DURATION`, `port=N`; or `none` |
| `-sample-never port=N,...` | | ports whose connections are only summed |

A port matches either end of a connection. `-sample-always` replaces
the default list, so repeat `errors,slow=100ms` when you add a port.
A port in both lists is recorded. The budget still applies to a
share you set. It never lowers an always port; only the full ring's
brake does.

```sh
iormeshctl add -project shop -pattern 'java -jar */shop.jar*' app1 -duration 8h -sample-never=port=9090
```

## Seeing it

- `iormeshctl status` says `busy: sampling 12.5% of connections, 3%
  of file calls` beside a session the budget holds down.
- The session's journal has a line when the limit starts, changes or
  ends, and the totals at the end:

  ```text
  iormesh: sampling: recording 1% of connections and 1% of file calls one by one, held under 2000 events/s; 167485 calls so far as sums
  ```

- `iormeshctl build` and `show` say how many calls are known only by
  their sums:

  ```text
  sampling   3273858 reads and writes recorded as totals only: bytes are complete, single calls are a sample
  ```

- In the trace, a sum is an event with `args.unsampled: true` and
  `args.count` ([schema](schema/envelope.md#sampled-reads-and-writes)).

## What a merge costs

`iormeshctl build` reads every event several times, so its time
grows with the events in the store. Measured on 4 cores with a test
server that made 480,000 calls per second for 8 seconds:

| Trace | Events | Segment | Build before | Build now |
|---|---|---|---|---|
| not sampled | 3.6 million | 53 MB | 89 s | 6 s |
| sampled | 0.3 million | 4.4 MB | – | 0.6 s |

Nearly all of the sampled trace's events are from the first second,
before the limit acted. After it, the session made about 1500 a
second.

Three things keep it bounded:

- the tracer's budget limits how many events there are;
- a build decodes segments by column, on up to four cores;
- it holds a bounded number of records per connection for the clock
  bounds, however long the trace.

As a rule, a build takes about a minute per 50 million events, or
one to two minutes per GiB of segments. It says so first when the store is that large.
`build -last 1h` reads only the newest hour, and `prune` trims the
store ([guide, chapter 9](guide/09-tracing-for-days.md)).

## Best practices behind it

| Practice | Here |
|---|---|
| Keep errors and slow requests at 100%, and a small share of the rest ([Grafana Cloud, sampling policies](https://grafana.com/docs/grafana-cloud/adaptive-telemetry/adaptive-traces/guides/best-practices-policies)) | `-sample-always errors,slow=100ms` is the default |
| Make sure every kind of traffic shows up at least now and then (same source, "diversity") | every connection, process and file is recorded; at least 0.1% of calls stay |
| Drop what is never useful, sample what is only noisy (same source) | `-sample-never` for health checks; a share for the rest |
| Deciding at the start is cheap but misses rare events; deciding at the end finds them but needs buffers ([Grafana Cloud, sampling](https://grafana.com/docs/grafana-cloud/observe-and-act/send-data/traces/configure/sampling.md)) | the share is decided at the start of a call, errors and slow calls at its end, in the kernel, with a sum as the only buffer |
| Do not sample a small volume ([OpenTelemetry](https://opentelemetry.io/docs/concepts/sampling/)) | nothing is sampled under the budget |
| Pick the same traces everywhere, at any share ([OpenTelemetry, consistent probability](https://opentelemetry.io/docs/specs/otel/trace/tracestate-probability-sampling/)) | the hash of the TCP sequence number |

## Limits

- **Only plain data calls can be held back.** A target that
  opens files or connections thousands of times a second can still go
  over the budget. Leave out its file I/O with
  `-no-trace-families=file`, or trace fewer processes.
- **UDP is always recorded**, because each datagram may name another
  peer.
- **The Java agent's records are always kept**: an HTTP service with
  very many requests makes at least one event per request.
- A sum has no thread and no Java stack. In a sampled session, a
  request's steps show the calls that were picked, not all.
- While the ring brake holds everything, a failed or slow call
  is in the sums too: the count of failures is then a lower bound.
- A session tracks 65,536 descriptors, and four syscalls on each. Calls
  beyond that are recorded one by one.
- A connection is picked again every 10 seconds, by each host's own
  clock. When the clocks differ, calls near such an edge may be
  picked on one host only.
