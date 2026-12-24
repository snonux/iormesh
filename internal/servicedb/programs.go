package servicedb

import (
	"cmp"
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Names given without a rule (decision #80). A session is registered as a
// project, so the operator has already named what it traces: the project
// name is the service's name until a rule gives another. That makes one
// node of a program that both serves and calls — by its address alone the
// serving end is "10.0.0.2:8081" and the calling end "app:orders/*orders*",
// and no request path can be followed through it.

// Program is what one project's session traces: the project, and the app
// of a -pattern session ("" for a -pid or -listen-port session).
type Program struct{ Project, App string }

// Names maps programs to the service names their processes are shown by.
// A program without one is shown as its app or process name.
type Names map[Program]string

// Of names an end of a connection: its program's name, else its app, else
// its process name.
func (n Names) Of(project, app, comm string) string {
	return cmp.Or(n[Program{project, app}], app, comm)
}

// addrKey is an endpoint without the name it was asked for: one server
// reached by address and by two DNS names is one program.
type addrKey struct {
	ip   string
	port uint16
	host string // the scoping host (EndpointHost)
}

// programs are the database's programs as the default names need them.
type programs struct {
	apps    map[string]map[string]bool   // project → its apps
	ports   map[Program]map[uint16]bool  // the ports a program accepted on
	self    map[Program]bool             // it has a connection to itself
	servers map[addrKey]map[Program]bool // who accepted at an address
	local   map[Program]map[string]bool  // the hosts a program accepted on locally (EndpointHost)
}

// programs reads every traced end, whatever the caller's Filter: a name
// must not change with the window or the projects of a build.
func (d *DB) programs(ctx context.Context) (programs, error) {
	p := programs{apps: map[string]map[string]bool{}, ports: map[Program]map[uint16]bool{},
		self: map[Program]bool{}, servers: map[addrKey]map[Program]bool{},
		local: map[Program]map[string]bool{}}
	rows, err := d.db.QueryContext(ctx, `SELECT DISTINCT server_project, server_app, ip, port,
		`+endpointHostSQL+`, client_host <> '' AND client_project = server_project AND client_app = server_app
		FROM conn WHERE server_host <> '' AND role <> 'unknown' AND ip <> ''
		UNION SELECT DISTINCT client_project, client_app, '', 0, '', 0 FROM conn WHERE client_host <> ''`)
	if err != nil {
		return p, fmt.Errorf("servicedb: %w", err)
	}
	defer func() { _ = rows.Close() }() // read-only: rows.Err reports failures
	for rows.Next() {
		var g Program
		var k addrKey
		var port int64
		var self bool
		if err := rows.Scan(&g.Project, &g.App, &k.ip, &port, &k.host, &self); err != nil {
			return p, fmt.Errorf("servicedb: %w", err)
		}
		if g.App != "" {
			add(p.apps, g.Project, g.App)
		}
		if k.ip == "" { // a client end
			continue
		}
		k.port = uint16(port)
		add(p.ports, g, k.port)
		add(p.servers, k, g)
		if k.host != "" {
			add(p.local, g, k.host)
		}
		p.self[g] = p.self[g] || self
	}
	return p, rows.Err()
}

// add puts v into m's set at k.
func add[K, V comparable](m map[K]map[V]bool, k K, v V) {
	if m[k] == nil {
		m[k] = map[V]bool{}
	}
	m[k][v] = true
}

// one reports whether g looks like one service: it accepted on one port
// at most and never called itself. A pattern as wide as '*java*' matches
// several services, which must not fold into one.
func (p programs) one(g Program) bool { return len(p.ports[g]) <= 1 && !p.self[g] }

// name is g's default name: its project's, when the project traces no
// other app, else "project/pattern". A session bound to a port has no app;
// it takes the project's name only while the project has no app at all and
// g looks like one service, since nothing else tells its processes apart.
// "" is no name.
func (p programs) name(g Program) string {
	apps := p.apps[g.Project]
	switch {
	case g.App == "" && (len(apps) > 0 || len(p.ports[g]) == 0 || !p.one(g)):
		return ""
	case g.App == "" || len(apps) == 1:
		return g.Project
	}
	return strings.TrimPrefix(g.App, "app:")
}

// endpoint is the default name of the endpoint at k: that of the one
// program that accepted there, with the port when the program looks like
// more than one service; "" when no session, or more than one program's,
// saw the accepting end. A program that serves on the loopback of several
// hosts names none of those: they are as many services, each its own
// host's only.
func (p programs) endpoint(k addrKey) string {
	if len(p.servers[k]) != 1 {
		return ""
	}
	for g := range p.servers[k] {
		n := p.name(g)
		if k.host != "" && len(p.local[g]) > 1 {
			return ""
		}
		if n == "" || p.one(g) {
			return n
		}
		return n + ":" + strconv.Itoa(int(k.port))
	}
	return ""
}

// Names are the names of the programs in eps' connections and of every
// other traced program: the one service the rules name all endpoints it
// accepted on (fused or not: its own trace saw it accept either way),
// else the default name. Nothing tells the processes of a session without
// an app apart, so there a rule names the endpoint only, not the
// processes, unless the program looks like one service (programs.one): in a
// -pid session of a gateway and the inventory it calls, the rule for the
// inventory's port is not the gateway's name.
func (d *DB) Names(ctx context.Context, eps []Endpoint) (Names, error) {
	p, err := d.programs(ctx)
	if err != nil {
		return nil, err
	}
	return p.names(eps), nil
}

func (p programs) names(eps []Endpoint) Names {
	out := Names{}
	for project, apps := range p.apps {
		for app := range apps {
			out[Program{project, app}] = p.name(Program{project, app})
		}
	}
	for g := range p.ports {
		if n := p.name(g); n != "" {
			out[g] = n
		}
	}
	for g, n := range RuleNames(eps) {
		if g.App != "" || p.one(g) {
			out[g] = n
		}
	}
	return out
}

// RuleNames maps a program to the one service the rules name its
// endpoints; one serving several names, or an endpoint no rule names,
// maps to none, so a guess never merges two programs.
func RuleNames(eps []Endpoint) Names {
	services := map[Program]map[string]bool{}
	for _, e := range eps {
		for _, g := range e.Servers {
			add(services, g, e.Service)
		}
	}
	out := Names{}
	for g, set := range services {
		if len(set) != 1 || set[""] {
			continue
		}
		for s := range set {
			out[g] = s
		}
	}
	return out
}
