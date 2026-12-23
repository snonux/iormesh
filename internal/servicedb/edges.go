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
	labels := map[epKey]string{}
	for _, e := range eps {
		labels[keyOf(e)] = e.Label()
	}
	names, err := d.Names(ctx, eps)
	if err != nil {
		return nil, err
	}
	agg := map[[2]string]*Interaction{}
	err = d.clientRows(ctx, f, func(c client, k epKey, in Interaction) {
		key := [2]string{c.name(names), labels[k]}
		cur := agg[key]
		if cur == nil {
			in.From, in.To = key[0], key[1]
			agg[key] = &in
			return
		}
		cur.Conns += in.Conns
		cur.Unresolved += in.Unresolved
		cur.LastUnresolved = max(cur.LastUnresolved, in.LastUnresolved)
		cur.First, cur.Last = min(cur.First, in.First), max(cur.Last, in.Last)
	})
	if err != nil {
		return nil, err
	}
	out := make([]Interaction, 0, len(agg))
	for _, in := range agg {
		out = append(out, *in)
	}
	slices.SortFunc(out, func(a, b Interaction) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(a.To, b.To))
	})
	return out, nil
}

// clientRows aggregates the connections per (client, endpoint) — the
// endpoint keyed as endpointRows keys it, a local IP's scoping host
// included — and calls fn for each, in order.
func (d *DB) clientRows(ctx context.Context, f Filter, fn func(client, epKey, Interaction)) error {
	rows, err := d.db.QueryContext(ctx, `SELECT
		client_host, client_project, client_app, client_comm,
		hostname, ip, port, `+endpointHostSQL+`,
		COUNT(*), SUM(state = 'unresolved'), MIN(first_seen), MAX(last_seen),
		MAX(CASE WHEN state = 'unresolved' THEN first_seen ELSE 0 END)
		FROM conn WHERE role <> 'unknown' AND ip <> '' AND `+projectClause+`
		GROUP BY 1, 2, 3, 4, 5, 6, 7, 8 ORDER BY 1, 2, 3, 4, 5, 6, 7, 8`, f.args()...)
	if err != nil {
		return fmt.Errorf("servicedb: %w", err)
	}
	defer func() { _ = rows.Close() }() // read-only: rows.Err reports failures
	for rows.Next() {
		var c client
		var k epKey
		var port, first, last, unresolved int64
		var in Interaction
		if err := rows.Scan(&c.host, &c.project, &c.app, &c.comm, &k.hostname, &k.ip, &port, &k.host, &in.Conns, &in.Unresolved,
			&first, &last, &unresolved); err != nil {
			return fmt.Errorf("servicedb: %w", err)
		}
		k.port, in.First, in.Last = uint16(port), uint64(first), uint64(last)
		in.LastUnresolved = uint64(unresolved)
		fn(c, k, in)
	}
	return rows.Err()
}
