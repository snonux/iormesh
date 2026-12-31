package servicedb

import (
	"cmp"
	"context"
	"fmt"
	"slices"
)

// Interaction is one who-talks-to-whom edge (docs/milestones.md M4: "orders →
// inventory"): a client, by service name when it serves one, else by
// program name; and an endpoint, by its Label.
type Interaction struct {
	From, To    string
	Conns       int64
	Unresolved  int64
	First, Last uint64 // wall ns
	// LastUnresolved is when the newest unresolved connection was first
	// seen (wall ns), 0 without one: with the far end's session start it
	// says whether that end was traced yet.
	LastUnresolved uint64
}

// Interactions lists the edges between clients and endpoints, sorted by
// (From, To). A client is shown by its program's name (DB.Names): the
// service the rules name every endpoint it serves, else its default name;
// without either as its app id or process name.
func (d *DB) Interactions(ctx context.Context, f Filter) ([]Interaction, error) {
	eps, err := d.Endpoints(ctx, f)
	if err != nil {
		return nil, err
	}
	names, err := d.Names(ctx, eps)
	if err != nil {
		return nil, err
	}
	edges, _, err := d.Mesh(ctx, f, eps, names)
	return edges, err
}

// Destination preserves the server end before several endpoints are
// folded into one service edge. Endpoint indexes the build's endpoints.
// Server and Host are empty when only the client was traced.
type Destination struct {
	Interaction
	Endpoint     int
	key          identityKey
	Identities   []Identity
	Identified   int64
	Server, Host string
	CallerIP     string // only for an untraced client
}

// Mesh reads the service edges and their breakdown from the same
// filtered counts. eps and names are Endpoints and Names for this build.
func (d *DB) Mesh(ctx context.Context, f Filter, eps []Endpoint, names Names) ([]Interaction, []Destination, error) {
	index := map[epKey]int{}
	for i, e := range eps {
		index[keyOf(e)] = i
	}
	var dests []Destination
	var missing bool
	agg := map[[2]string]*Interaction{}
	err := d.clientRows(ctx, f, func(c client, k epKey, server End, callerIP string, in Interaction) {
		i, ok := index[k]
		if !ok {
			missing = true
			return
		}
		in.From, in.To = c.name(names), eps[i].Label()
		var owner string
		if server.Host != "" {
			owner = cmp.Or(names[Program{server.Project, server.App}], eps[i].Service, server.App, server.Comm)
		}
		dests = append(dests, Destination{key: identityKey{c, k, server, callerIP}, Interaction: in, Endpoint: i, Host: server.Host, Server: owner, CallerIP: callerIP})
		key := [2]string{in.From, in.To}
		cur := agg[key]
		if cur == nil {
			agg[key] = &in
			return
		}
		cur.Conns += in.Conns
		cur.Unresolved += in.Unresolved
		cur.LastUnresolved = max(cur.LastUnresolved, in.LastUnresolved)
		cur.First, cur.Last = min(cur.First, in.First), max(cur.Last, in.Last)
	})
	if err != nil {
		return nil, nil, err
	}
	if missing {
		return nil, nil, fmt.Errorf("servicedb: endpoint set changed while reading interactions")
	}
	out := make([]Interaction, 0, len(agg))
	for _, in := range agg {
		out = append(out, *in)
	}
	slices.SortFunc(out, func(a, b Interaction) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
	return out, dests, nil
}

// clientRows groups by client, endpoint and server. An untraced client
// keeps its caller IP. As in endpointRows, a local endpoint includes its
// scoping host. Call fn once per group in a stable order.
func (d *DB) clientRows(ctx context.Context, f Filter, fn func(client, epKey, End, string, Interaction)) error {
	rows, err := d.db.QueryContext(ctx, `SELECT
		client_host, client_project, client_app, client_comm,
		hostname, ip, port, `+endpointHostSQL+`,
		server_host, server_project, server_app, server_comm, caller_ip,
		COUNT(*), SUM(state = 'unresolved'), MIN(first_seen), MAX(last_seen),
		MAX(CASE WHEN state = 'unresolved' THEN first_seen ELSE 0 END)
		FROM conn WHERE role <> 'unknown' AND ip <> '' AND `+projectClause+`
		GROUP BY 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13
		ORDER BY 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13`, f.args()...)
	if err != nil {
		return fmt.Errorf("servicedb: %w", err)
	}
	defer func() { _ = rows.Close() }() // read-only: rows.Err reports failures
	for rows.Next() {
		var c client
		var server End
		var callerIP string
		var k epKey
		var port, first, last, unresolved int64
		var in Interaction
		if err := rows.Scan(&c.host, &c.project, &c.app, &c.comm, &k.hostname, &k.ip, &port, &k.host,
			&server.Host, &server.Project, &server.App, &server.Comm, &callerIP, &in.Conns, &in.Unresolved,
			&first, &last, &unresolved); err != nil {
			return fmt.Errorf("servicedb: %w", err)
		}
		k.port, in.First, in.Last = uint16(port), uint64(first), uint64(last)
		in.LastUnresolved = uint64(unresolved)
		fn(c, k, server, callerIP, in)
	}
	return rows.Err()
}
