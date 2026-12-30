# One view model, three renderers

Part of [Visualization — exploring a consolidated mesh](../visualization.md).

The three surfaces must never disagree. So none of them reads the
merged graph directly: the consolidation run builds one **view
model**, and each surface only renders it.

```
merged graph + events ──► view model ──┬─► site  (data files + JS)
(internal/federate)   (internal/viewmodel) ├─► TUI   (Bubble Tea)
                                          └─► text  (show, build)
```

```go
// Package viewmodel is everything a human-facing surface may
// show. It is computed once per consolidation run, is fully
// sorted, and holds no reference back into the raw trace —
// detail beyond it is fetched through internal/query.
package viewmodel

type Model struct {
    Run           Run            // project, hosts, time range, counts
    Health        Health         // drops, unattributed share, clock
                                 //   bounds, how each session ended
    Services      []Service      // named or host:port, sorted
    Edges         []Edge         // service → service, with stats
    DNSNames      map[string]string // optional IP to name hints
    AppEdges      []AppEdge      // program → program or external address
    Conversations []Conversation // one per traced request chain
    Processes     []Process      // per host: threads, files, sockets,
                                 //   the call tree (Calls)
    Functions     []Function     // of all call trees (#92)
    Sources       []SourceFile   // the operator's files they are in
}

type Edge struct {
    From, To    string
    State       string // fused | unresolved
    TLS         bool
    Protocol    string // http/1.1 | http/2 | tcp
    Connections int
    Requests    int
    Bytes       uint64
    P50, P99    time.Duration
    TopPaths    []PathStat // HTTP method + path template, by count
}

// Conversation is one line of the end-goal picture: a request
// entering the mesh and everything it caused, in happens-before
// order.
type Conversation struct {
    ID    string
    Start time.Time
    Steps []Step
}

type Step struct {
    Kind     string // request | response | file | note
    Service  string
    Thread   string
    To       string        // peer service, for request/response
    Label    string        // "GET /orders/{id}", "read orders.conf"
    Bytes    uint64
    Latency  time.Duration
    Ordering string        // causal | time-ordered
    Stack    []string      // class#method(file:line), top first
    Ref      string        // query handle for the raw events
}
```

Rules:

- **Sorted and deterministic.** The same merged graph yields the
  same model, byte for byte when serialized. Golden tests sit on
  the model, so all three surfaces are covered by one set.
- **Bounded.** The model is a summary: every list has a cap (top
  N paths per edge, at most N conversations per edge, newest
  first) and says so when it cuts (`truncated: 412 more`). Raw
  events never go into it.
- **Detail on demand.** Each step carries a `Ref`. The TUI and
  `show` resolve it through `internal/query`; the static site
  cannot run a query, so it shows the ready-made command
  (`iormeshctl query --ref …`) with a copy button.
- **Honest.** `unresolved`, `time-ordered`, `attribution: none`
  and `carrier` are fields of the model, so every surface has to
  show them — a renderer cannot quietly draw a guess.

## App edges

The interactive mesh uses `app_edges` (decision #93). Its counts cover
the same database rows as `edges`, with the same project, host and time
filters. The database read keeps the accepting program, server host and
numeric address before several ports or hosts can become one service
label. A connection contributes once, including a self-call. The model
does not estimate counts from sampled conversations or process sockets.

Each target in an app edge carries a destination port, host when known,
address, connection and unresolved counts, the reason for an unresolved
part (#81) and the index of the original service edge. Several targets
may point to that same edge. Group the target counts by port, then by
host and address. Adding the service edge's whole count for every target
would count some connections twice.

For a one-sided call, an unambiguous owner of the same address and
port can supply the app name. A local address includes the host ID.
For loopback, a unique owner on that host and port also covers a call
seen only on the other IP family. The call remains unresolved.
The site combines missing clients and unowned destinations into one
**Unknown** node in the app view. Switching to addresses separates
untraced callers and shows each unowned IP once across all its ports.

A target with `by_rule: true` has only a configured name for its
remote destination (#94). This fallback uses the service rule that
matched the endpoint. It leaves the original counts and reason intact.
It cannot settle conflicting observations or identify a host-scoped
address or a missing client. See [Too many calls involving
Unknown](../troubleshooting.md#too-many-calls-involving-unknown).

Older builds keep their original site. Rebuild to get the full breakdown.
When rendering an old model again, a served label can identify an app,
but a port or address that cannot be recovered is shown as unknown.

## Reverse DNS labels

With `-resolve-dns` on `build` or `refresh`, the controller asks its
system resolver for names of remote services and socket peers (#97).
The TUI offers **Look up DNS names** on both forms. The optional
`dns_names` map in `model.json` holds the results for this build.
The site and TUI show them on numeric endpoints. Press `D` to switch
back to IPs. Two addresses with the same name stay separate. A DNS
hint leaves Unknown, service rules and unresolved counts unchanged.
The name may reflect today's DNS even on a historical trace.

The controller skips loopback, link-local and other scoped addresses.
It tries the busiest peers first, one lookup at a time, with at least
100 ms between attempts, 750 ms per lookup and ten seconds overall.
It retries a transient failure once after 250 ms. A miss or timeout
leaves the IP visible. Run another build with the flag to try more
peers or refresh expired entries.

The private cache beside the service database defaults to
`~/.iormesh/services.db.rdns.json`. It holds up to 8,192 addresses
across builds. Names last an hour, missing records five minutes and
transient failures 30 seconds. A concurrent build can read the last
snapshot while the first one updates it. To clear it after changing
networks, remove the cache file between builds. Existing builds keep
their saved names. Without the flag the controller ignores the cache.
