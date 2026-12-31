package viewmodel

import (
	"cmp"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"git.buetow.org/iormesh/internal/servicedb"
)

// AppEdge counts one ordered pair of programs. External distinguishes
// an unowned destination address from a program of the same name.
type AppEdge struct {
	From       string      `json:"from"`
	To         string      `json:"to"`
	External   bool        `json:"external,omitempty"`
	Conns      int64       `json:"conns"`
	Unresolved int64       `json:"unresolved"`
	Targets    []AppTarget `json:"targets"`
}

// AppTarget keeps the share of a service edge (index into Model.Edges)
// that reached one port and host. Host is the server's trace host ID,
// or the scope of a local address. Port zero means unknown. ByRule
// marks an untraced destination identified only by a naming rule.
type AppTarget struct {
	Identities []servicedb.Identity `json:"identities,omitempty"`
	Identified int64                `json:"identified,omitempty"`
	Edge       int                  `json:"edge"`
	Port       uint16               `json:"port"`
	Host       string               `json:"host,omitempty"`
	Address    string               `json:"address,omitempty"`
	Conns      int64                `json:"conns"`
	Unresolved int64                `json:"unresolved"`
	Why        string               `json:"why,omitempty"`
	ByRule     bool                 `json:"by_rule,omitempty"`
	CallerIP   string               `json:"caller_ip,omitempty"`
	Hostname   string               `json:"hostname,omitempty"`
}

type appPair struct {
	from, to string
	external bool
}

type appGroups map[appPair]*AppEdge

func (g appGroups) add(from, owner, address string, t AppTarget) {
	k := appPair{from, cmp.Or(owner, address), owner == ""}
	if g[k] == nil {
		g[k] = &AppEdge{From: from, To: k.to, External: k.external}
	}
	e := g[k]
	e.Conns += t.Conns
	e.Unresolved += t.Unresolved
	e.Targets = append(e.Targets, t)
}

func (g appGroups) sorted() []AppEdge {
	var out []AppEdge
	for _, e := range g {
		out = append(out, *e)
	}
	slices.SortFunc(out, func(a, b AppEdge) int {
		return cmp.Or(cmp.Compare(a.From, b.From), cmp.Compare(btoi(a.External), btoi(b.External)), cmp.Compare(a.To, b.To))
	})
	return out
}

// owners keeps a name only while every accepting end agrees on it.
// A different DNS alias can still reach the same address.
type owners map[string]string

func (o owners) record(key, name string) {
	if old, ok := o[key]; ok && old != name {
		name = ""
	}
	o[key] = name
}

func appEdges(in Input, why whys) []AppEdge {
	idx := map[[2]string]int{}
	for i, e := range in.Interactions {
		idx[[2]string{e.From, e.To}] = i
	}
	owned, local := owners{}, owners{}
	// A client-only loopback call may have used the other IP family.
	// Only the same host's unique port owner can explain it.
	hostPort := func(host string, port uint16) string { return net.JoinHostPort(host, strconv.Itoa(int(port))) }
	addresses := make([]string, len(in.Endpoints))
	for i, e := range in.Endpoints {
		e.Hostname = ""
		addresses[i] = e.Address()
	}
	for _, d := range in.Destinations {
		if d.Host != "" {
			owned.record(addresses[d.Endpoint], d.Server)
			local.record(hostPort(d.Host, in.Endpoints[d.Endpoint].Port), d.Server)
		}
	}
	g := appGroups{}
	for _, d := range in.Destinations {
		ep := in.Endpoints[d.Endpoint]
		addr := addresses[d.Endpoint]
		observed, seen := owned[addr]
		owner := cmp.Or(d.Server, observed)
		// A rule cannot tell one host's loopback from another's,
		// or settle conflicting observations of the same address.
		byRule := owner == "" && !seen && ep.Host == "" && ep.Service != ""
		if byRule {
			owner = ep.Service
		}
		if owner == "" && ep.Host != "" {
			if ip, err := netip.ParseAddr(ep.IP); err == nil && ip.Unmap().IsLoopback() {
				owner = local[hostPort(ep.Host, ep.Port)]
			}
		}
		var hostname string
		if owner == "" && ep.Host == "" {
			hostname = ep.Hostname
		}
		g.add(d.From, owner, ep.IP, AppTarget{Edge: idx[[2]string{d.From, d.To}], Port: ep.Port, ByRule: byRule,
			Identities: d.Identities, Identified: d.Identified, CallerIP: d.CallerIP, Hostname: hostname,
			Host: cmp.Or(d.Host, ep.Host), Address: addr, Conns: d.Conns, Unresolved: d.Unresolved, Why: why.of(d.Interaction)})
	}
	return g.sorted()
}

// Applications also lets a recorded model from before #93 be rendered
// again. Use the labels its processes served, and never distribute an
// edge's counts across several possible addresses or ports.
func (m Model) Applications() []AppEdge {
	if len(m.AppEdges) > 0 {
		return m.AppEdges
	}
	served := owners{}
	for _, p := range m.Processes {
		for _, s := range p.Serves {
			served.record(s, p.Service)
		}
	}
	services := map[string]Service{}
	for _, s := range m.Services {
		services[s.Name] = s
	}
	g := appGroups{}
	for i, e := range m.Edges {
		s := services[e.To]
		t := AppTarget{Edge: i, Conns: e.Conns, Unresolved: e.Unresolved, Why: e.Why}
		if len(s.Endpoints) == 1 {
			t.Address = s.Endpoints[0]
		} else if len(s.Endpoints) == 0 {
			t.Address = e.To
		}
		address, host, _ := strings.Cut(t.Address, "@")
		t.Host = host
		ip, port, _ := net.SplitHostPort(address)
		if len(s.Endpoints) > 1 {
			for j, endpoint := range s.Endpoints {
				a, _, _ := strings.Cut(endpoint, "@")
				_, p, _ := net.SplitHostPort(a)
				if j > 0 && p != port {
					port = ""
					break
				}
				port = p
			}
		}
		if n, err := strconv.ParseUint(port, 10, 16); err == nil {
			t.Port = uint16(n)
		}
		owner := served[e.To]
		if s.Named {
			owner = e.To
		} else if owner == "" {
			switch {
			case s.ByProject:
				owner = strings.TrimSuffix(e.To, ":"+port)
			case ip == "" || (e.State == StateFused && e.To != t.Address):
				owner = e.To
			}
		}
		g.add(e.From, owner, ip, t)
	}
	return g.sorted()
}
