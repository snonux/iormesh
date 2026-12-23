package servicedb

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
)

// Untraced labels the client of a connection only its server end saw.
const Untraced = "(untraced)"

// Filter narrows a query to projects: a connection belongs to a project
// when either end was traced in it. Project and Projects together name
// the projects; none is every project. Projects is what a build of
// several projects together reads (docs/milestones.md M4 "Build": a
// cross-project connection is one edge, counted once).
//
// Hosts, when set, narrows further to the connections one of those
// traced hosts (host ids) saw, either end: a namespace-filtered build
// reads its pods' connections only (task sh4). nil is every host; the
// two narrowings AND.
//
// From and To, when not 0, narrow to a time window [From, To) in wall
// ns, the clock first_seen and last_seen are recorded in: a connection
// is in it when its seen range overlaps the window, and a request count
// only from the rows (one per source segment) whose seen range does. A
// windowed build reads them (task yh4): the database holds every import
// ever made, pruned segments' included, and the window's views must not
// show its whole history. 0 leaves that side open.
type Filter struct {
	Project  string
	Projects []string
	Hosts    []string
	From, To uint64
}

// Endpoint is one observed server endpoint (hostname, IP, port) and what
// talked to it, named by the rules.
type Endpoint struct {
	Hostname, IP string
	Port         uint16
	// Host is the traced host a loopback or link-local IP belongs to,
	// "" for any other address. Such an address names a different
	// machine on every host, so it scopes the endpoint: two hosts each
	// running a local service on 127.0.0.1:5432 are two endpoints.
	Host        string
	Service     string // "" when no rule names it
	Default     string // its name without a rule (decision #80), "" for none
	Conns       int64  // connections seen
	Unresolved  int64  // of which the far end stayed unresolved
	TLS         string // "tls", "plain", "mixed" or "" (unknown)
	First, Last uint64 // wall ns
	Clients     []string
	// Servers are the traced programs that accepted these connections:
	// what lets a client be named after the service it serves too.
	Servers  []Program
	Requests []EndpointRequest
	// clients are Clients as the rows tell them, until they are named.
	clients []client
}

// EndpointRequest counts one method and path at an endpoint.
type EndpointRequest struct {
	Method, Path string
	Count        int64
}

// Label is the endpoint's display name: its service, else its default
// name (the project that traces its server, decision #80), else
// hostname:port, else ip:port; the unnamed forms of a host-scoped
// endpoint (a loopback or link-local IP) end in "@host", so two hosts'
// 127.0.0.1:5432 stay two nodes of the interaction graph, which keys by
// label. A service name is the operator's choice and stands alone.
func (e Endpoint) Label() string { return cmp.Or(e.Service, e.Default, e.Address()) }

// Address is the endpoint's Label without its names.
func (e Endpoint) Address() string {
	at := ""
	if e.Host != "" {
		at = "@" + e.Host
	}
	if e.Hostname != "" {
		return e.Hostname + ":" + strconv.Itoa(int(e.Port)) + at
	}
	if a, err := netip.ParseAddr(e.IP); err == nil {
		return netip.AddrPortFrom(a, e.Port).String() + at
	}
	return e.IP + ":" + strconv.Itoa(int(e.Port)) + at
}

// Endpoints lists the observed endpoints — unnamed ones first, the ones
// a human still has to name (docs/milestones.md M4), then those named after
// their project, then the rules', each by hostname, IP and port. Connections whose anchor had no role name no endpoint and are left
// out.
func (d *DB) Endpoints(ctx context.Context, f Filter) ([]Endpoint, error) {
	rules, err := d.Rules(ctx)
	if err != nil {
		return nil, err
	}
	eps, err := d.endpointRows(ctx, f)
	if err != nil {
		return nil, err
	}
	progs, err := d.programs(ctx)
	if err != nil {
		return nil, err
	}
	byKey := map[epKey]*Endpoint{}
	for i := range eps {
		eps[i].Default = progs.endpoint(addrKey{eps[i].IP, eps[i].Port, eps[i].Host})
		eps[i].Service = resolve(rules, eps[i].Hostname, eps[i].IP, eps[i].Port)
		byKey[keyOf(eps[i])] = &eps[i]
	}
	if err := d.endpointLists(ctx, f, byKey); err != nil {
		return nil, err
	}
	if err := d.endpointRequests(ctx, f, byKey); err != nil {
		return nil, err
	}
	names := progs.names(eps)
	for i := range eps {
		eps[i].nameClients(names)
	}
	slices.SortStableFunc(eps, func(a, b Endpoint) int {
		return cmp.Compare(a.namedBy(), b.namedBy())
	})
	return eps, nil
}

// namedBy orders the endpoints by who named them: nobody, the project, a
// rule.
func (e Endpoint) namedBy() int {
	switch {
	case e.Service != "":
		return 2
	case e.Default != "":
		return 1
	}
	return 0
}

// nameClients turns the endpoint's client programs into their names.
func (e *Endpoint) nameClients(names Names) {
	e.Clients = nil
	for _, c := range e.clients {
		e.Clients = addSorted(e.Clients, c.name(names))
	}
	e.clients = nil
}

// client is one connection's client end as a row tells it; host is ""
// when only the server end was traced.
type client struct{ host, project, app, comm string }

func (c client) name(names Names) string {
	if c.host == "" {
		return Untraced
	}
	return names.Of(c.project, c.app, c.comm)
}

// epKey identifies an endpoint row: hostname, IP and port, plus the
// scoping host of a loopback or link-local IP (EndpointHost).
type epKey struct {
	hostname, ip string
	port         uint16
	host         string
}

func keyOf(e Endpoint) epKey { return epKey{e.Hostname, e.IP, e.Port, e.Host} }

// projectClause selects the rows of a Filter's projects and hosts, bound
// as ?1 to Filter.arg's JSON array of projects and as ?2 to hostArg's of
// host ids (json_each: one bind for any number of either); "null" for
// ?2 is every host, so an empty Hosts list that is set still selects
// nothing. ?3 and ?4 are the window's From and To (0: open side): the
// row's seen range must overlap it (timeClause). Bind them all with
// Filter.args.
const projectClause = `(?1 = '[]' OR project IN (SELECT value FROM json_each(?1))
	OR client_project IN (SELECT value FROM json_each(?1))
	OR server_project IN (SELECT value FROM json_each(?1)))
	AND (?2 = 'null' OR host IN (SELECT value FROM json_each(?2))
	OR client_host IN (SELECT value FROM json_each(?2))
	OR server_host IN (SELECT value FROM json_each(?2)))
	AND ` + timeClause

// timeClause keeps a row whose [first_seen, last_seen] overlaps the
// window [?3, ?4), each side open when 0. It names the columns bare, so
// it works on conn and on http_request alike.
const timeClause = `(?3 = 0 OR last_seen >= ?3) AND (?4 = 0 OR first_seen < ?4)`

// args are the binds of projectClause (and requestCounts): the
// projects, the hosts and the window's two sides. Wall ns never pass
// int64 (the reader bounds them), so the conversion is exact.
func (f Filter) args() []any {
	return []any{f.arg(), f.hostArg(), int64(f.From), int64(f.To)}
}

// arg is the filter's projects as the JSON array projectClause binds,
// "[]" for every project.
func (f Filter) arg() string {
	ps := slices.Clone(f.Projects)
	if f.Project != "" {
		ps = append(ps, f.Project)
	}
	if ps == nil {
		ps = []string{}
	}
	b, _ := json.Marshal(ps) // a []string always marshals
	return string(b)
}

// hostArg is the filter's host ids as the JSON array projectClause binds
// as ?2, "null" for every host.
func (f Filter) hostArg() string {
	b, _ := json.Marshal(f.Hosts) // a []string always marshals; nil is null
	return string(b)
}

// endpointRows aggregates the connections per endpoint: hostname, IP,
// port and, for a loopback or link-local IP, the anchor host it was seen
// on (endpointHostSQL), so two hosts' local services never fold into one.
func (d *DB) endpointRows(ctx context.Context, f Filter) ([]Endpoint, error) {
	rows, err := d.db.QueryContext(ctx, `SELECT hostname, ip, port, `+endpointHostSQL+`,
		COUNT(*), SUM(state = 'unresolved'), MIN(first_seen), MAX(last_seen), MIN(tls), MAX(tls)
		FROM conn WHERE role <> 'unknown' AND ip <> '' AND `+projectClause+`
		GROUP BY 1, 2, 3, 4 ORDER BY 1, 2, 3, 4`, f.args()...)
	if err != nil {
		return nil, fmt.Errorf("servicedb: %w", err)
	}
	defer func() { _ = rows.Close() }() // read-only: rows.Err reports failures
	var out []Endpoint
	for rows.Next() {
		var e Endpoint
		var port, first, last int64
		var lo, hi sql.NullInt64
		if err := rows.Scan(&e.Hostname, &e.IP, &port, &e.Host, &e.Conns, &e.Unresolved,
			&first, &last, &lo, &hi); err != nil {
			return nil, fmt.Errorf("servicedb: %w", err)
		}
		e.Port, e.First, e.Last = uint16(port), uint64(first), uint64(last)
		e.TLS = tlsLabel(lo, hi)
		out = append(out, e)
	}
	return out, rows.Err()
}

// tlsLabel summarizes the TLS hints of an endpoint's connections; MIN
// and MAX skip the unknown ones (NULL).
func tlsLabel(lo, hi sql.NullInt64) string {
	switch {
	case !lo.Valid:
		return ""
	case lo.Int64 == 1:
		return "tls"
	case hi.Int64 == 0:
		return "plain"
	}
	return "mixed"
}

// endpointLists fills each endpoint's clients (named later, nameClients)
// and its server programs, sorted.
func (d *DB) endpointLists(ctx context.Context, f Filter, byKey map[epKey]*Endpoint) error {
	rows, err := d.db.QueryContext(ctx, `SELECT DISTINCT hostname, ip, port, `+endpointHostSQL+`,
		client_host, client_project, client_app, client_comm, server_host, server_project, server_app
		FROM conn WHERE role <> 'unknown' AND ip <> '' AND `+projectClause+`
		ORDER BY server_project, server_app`, f.args()...)
	if err != nil {
		return fmt.Errorf("servicedb: %w", err)
	}
	defer func() { _ = rows.Close() }() // read-only: rows.Err reports failures
	for rows.Next() {
		var k epKey
		var port int64
		var c client
		var serverHost string
		var g Program
		if err := rows.Scan(&k.hostname, &k.ip, &port, &k.host, &c.host, &c.project, &c.app, &c.comm,
			&serverHost, &g.Project, &g.App); err != nil {
			return fmt.Errorf("servicedb: %w", err)
		}
		k.port = uint16(port)
		if e := byKey[k]; e != nil {
			e.clients = append(e.clients, c)
			if serverHost != "" && !slices.Contains(e.Servers, g) {
				e.Servers = append(e.Servers, g)
			}
		}
	}
	return rows.Err()
}

// requestCounts counts each endpoint's requests by method and path. Per
// connection, each view (the client's carries http_host, the server's
// does not) sums over its sources; the two views count the same
// requests, so the connection's count is the larger view — the one whose
// segments a build kept more of — never the two added up. Connections
// then add up per endpoint (keyed as endpointRows keys it, the scoping
// host of a local IP included). A row stored with a raw path, before the
// templating, is folded by the built-in rules first (pathTemplateSQL,
// paths.go), so it counts under its route's template; a stored template
// is taken as it is. The filter is projectClause's, spelled out on c,
// but for the window: that one (timeClause) applies to the request rows
// themselves, one per connection and source segment, so a windowed
// build counts the requests of the segments seen in its window — an
// endpoint with none there is left out by endpointRows already.
const requestCounts = `WITH per_view AS (
		SELECT host, conn_id, method, ` + pathTemplateSQL + ` AS path, http_host <> '' AS client,
			SUM(requests) AS n
		FROM http_request WHERE ` + timeClause + ` GROUP BY 1, 2, 3, 4, 5),
	per_conn AS (
		SELECT host, conn_id, method, path, MAX(n) AS n FROM per_view GROUP BY 1, 2, 3, 4)
	SELECT c.hostname, c.ip, c.port, iormesh_endpoint_host(c.ip, c.host), r.method, r.path,
		SUM(r.n)
		FROM per_conn r JOIN conn c ON c.host = r.host AND c.conn_id = r.conn_id
		WHERE c.role <> 'unknown' AND c.ip <> '' AND
			(?1 = '[]' OR c.project IN (SELECT value FROM json_each(?1))
				OR c.client_project IN (SELECT value FROM json_each(?1))
				OR c.server_project IN (SELECT value FROM json_each(?1)))
			AND (?2 = 'null' OR c.host IN (SELECT value FROM json_each(?2))
				OR c.client_host IN (SELECT value FROM json_each(?2))
				OR c.server_host IN (SELECT value FROM json_each(?2)))
		GROUP BY 1, 2, 3, 4, 5, 6 ORDER BY 1, 2, 3, 4, 5, 6`

// endpointRequests fills each endpoint's requests by method and path.
func (d *DB) endpointRequests(ctx context.Context, f Filter, byKey map[epKey]*Endpoint) error {
	rows, err := d.db.QueryContext(ctx, requestCounts, f.args()...)
	if err != nil {
		return fmt.Errorf("servicedb: %w", err)
	}
	defer func() { _ = rows.Close() }() // read-only: rows.Err reports failures
	for rows.Next() {
		var k epKey
		var port int64
		var r EndpointRequest
		if err := rows.Scan(&k.hostname, &k.ip, &port, &k.host, &r.Method, &r.Path,
			&r.Count); err != nil {
			return fmt.Errorf("servicedb: %w", err)
		}
		k.port = uint16(port)
		if e := byKey[k]; e != nil {
			e.Requests = append(e.Requests, r)
		}
	}
	return rows.Err()
}

// addSorted inserts s into a sorted set, skipping "" and duplicates.
func addSorted(set []string, s string) []string {
	i, found := slices.BinarySearch(set, s)
	if s == "" || found {
		return set
	}
	return slices.Insert(set, i, s)
}
