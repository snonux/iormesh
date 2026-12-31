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
For unowned remote destinations the optional target `hostname` keeps
the name from the client. The app mesh groups by that name, then
reverse DNS, then IP, always including the destination port (#103).
Loopback groups by port with a list of hosts in details. Five or more
unnamed remote IPs on one port share a box until expanded. The site
ranks groups across callers by connections and stops at 90% or ten
groups. The remainder shows how many destinations are folded.

For a server-only connection, `caller_ip` holds the peer IP without
its temporary port. The site shows one caller per IP, scoped by host
for loopback. Older rows with no address share **untraced callers**.
The combined view puts both directions under **Unknown**. The address
view shows one destination per IP across ports and a single caller
group. Changing views preserves every target's counts.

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

By default `build` and `refresh` ask the controller's system resolver
for names of remote services and socket peers (#97, #98). Use
`-resolve-dns=false` or clear **Look up DNS names** on either TUI form
to skip both lookups and the cache for that run. The optional
`dns_names` map in `model.json` holds the results for this build.
The site and TUI show them on numeric endpoints. Press `D` to switch
back to IPs. The app view keeps its groups while switching labels.
Use the address view to separate IPs sharing a DNS name. A DNS hint
leaves service rules, ownership and unresolved counts unchanged.
The name may reflect today's DNS even on a historical trace.

The controller skips loopback, link-local and other scoped addresses.
It tries the busiest peers first, one lookup at a time, with at least
100 ms between attempts, 750 ms per lookup and ten seconds overall.
It retries a transient failure once after 250 ms. A miss or timeout
leaves the IP visible. Run another build to try more peers or refresh
expired entries.

The private cache beside the service database defaults to
`~/.iormesh/services.db.rdns.json`. It holds up to 8,192 addresses
across builds. Names last an hour, missing records five minutes and
transient failures 30 seconds. A concurrent build can read the last
snapshot while the first one updates it. To clear it after changing
networks, remove the cache file between builds. Existing builds keep
their saved names.

## Caller identities

With [identity rules](../caller-identity.md), app targets carry observed
scheme, outcome, name or ID, missing rules and counts for this build.
The service database retains its connection history without persisting
the name list. Coverage compares connections with at least one name or
ID against all connections on the line. An uninstrumented connection
still counts in the denominator. The numerator may cover a shorter
period than the database. A call with multiple schemes counts once
under each. For a merged connection, incoming observations take
precedence over outgoing ones. Unlinked observations stay separate by
process, since the two ends cannot safely be paired.

Select an app or a line for the busiest identities. A caller label
complements its address. It never gives ownership of a shared account
to a particular app. An ID is marked separately, even when a name
appears elsewhere. Filter by scheme with `(` or outcome with `)` on
the web mesh. In the terminal, search service or edge rows with `/`
and a scheme, outcome, account name or ID. The summary includes
connection coverage and observations without a connection.
