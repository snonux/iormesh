package servicedb

import (
	"cmp"
	"context"
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
)

// link is a connection between two traced programs (zero: untraced).
type link struct {
	client, server Program
	endpoint       string
	hostname       string
}

// linksDB is a database holding links.
func linksDB(t *testing.T, links []link) *DB {
	t.Helper()
	var s Snapshot
	end := func(p Program) End {
		if p == (Program{}) {
			return End{}
		}
		return End{Project: p.Project, Host: "h-" + p.Project, App: p.App, Comm: "java"}
	}
	for i, l := range links {
		o := Observation{Host: "h", ConnID: strconv.Itoa(i), Role: RoleClient, State: schema.StateFused,
			Project: cmp.Or(l.client.Project, l.server.Project),
			Client:  end(l.client), Server: end(l.server), Endpoint: netip.MustParseAddrPort(l.endpoint),
			Hostname: l.hostname, TLS: -1, First: wall0, Last: wall0}
		if l.client == (Program{}) {
			o.Role = RoleServer
		}
		o.MergedID = "m" + o.ConnID
		if l.client == (Program{}) || l.server == (Program{}) {
			o.State, o.Reason, o.MergedID = schema.StateUnresolved, "no_match", ""
		}
		s.Conns = append(s.Conns, o)
	}
	d, _ := openTemp(t)
	importSnap(t, d, s)
	return d
}

func pattern(project, glob string) Program { return Program{project, schema.AppNodeID(project, glob)} }

// TestDefaultNames holds each rule of decision #80: what a program is
// called without a naming rule, and when it must not take a name that
// would fold several services into one.
func TestDefaultNames(t *testing.T) {
	edge, orders, db := pattern("edge", "*nginx*"), pattern("orders", "*orders*"), Program{"db", ""}
	shopA, shopB := pattern("shop", "*a.jar*"), pattern("shop", "*b.jar*")
	wide, pid := pattern("wide", "*java*"), Program{"pid", ""}
	for name, c := range map[string]struct {
		links []link
		want  []string
	}{
		"a chain through servers that are clients too": {
			[]link{{Program{}, edge, "10.0.0.1:80", ""}, {edge, orders, "10.0.0.2:8081", ""},
				{orders, db, "10.0.0.3:5432", ""}},
			[]string{Untraced + " -> edge", "edge -> orders", "orders -> db"}},
		"one server by address and by name, once unresolved": {
			[]link{{edge, orders, "10.0.0.2:8081", ""}, {edge, Program{}, "10.0.0.2:8081", "app1"}},
			[]string{"edge -> orders"}},
		"two apps in one project": {
			[]link{{shopA, shopB, "10.0.0.2:8081", ""}},
			[]string{"shop/*a.jar* -> shop/*b.jar*"}},
		"a pattern that matches several services keeps their ports": {
			[]link{{wide, wide, "10.0.0.2:8081", ""}, {wide, wide, "10.0.0.2:8082", ""}},
			[]string{"wide -> wide:8081", "wide -> wide:8082"}},
		"no app and several ports": {
			[]link{{pid, pid, "10.0.0.2:8081", ""}, {pid, pid, "10.0.0.2:8082", ""}},
			[]string{"java -> 10.0.0.2:8081", "java -> 10.0.0.2:8082"}},
		"no app, talking to itself": {
			[]link{{pid, pid, "10.0.0.2:8081", ""}},
			[]string{"java -> 10.0.0.2:8081"}},
		"a port session beside an app of its project (expand enrolls so)": {
			[]link{{orders, Program{"orders", ""}, "10.0.0.3:5432", ""}},
			[]string{"orders -> 10.0.0.3:5432"}},
		"an address two programs served": {
			[]link{{edge, orders, "10.0.0.2:80", ""}, {edge, db, "10.0.0.2:80", ""}},
			[]string{"edge -> 10.0.0.2:80"}},
	} {
		t.Run(name, func(t *testing.T) {
			in, err := linksDB(t, c.links).Interactions(context.Background(), Filter{})
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]bool{}
			for _, i := range in {
				got[i.From+" -> "+i.To] = true
			}
			if g := slices.Sorted(maps.Keys(got)); !slices.Equal(g, c.want) {
				t.Errorf("edges %q, want %q", g, c.want)
			}
		})
	}
}

// TestDefaultNamesUnderFilter: a build of one project names the far ends
// as the build of all does.
func TestDefaultNamesUnderFilter(t *testing.T) {
	edge, orders := pattern("edge", "*nginx*"), pattern("orders", "*orders*")
	d := linksDB(t, []link{{edge, orders, "10.0.0.2:8081", ""}, {Program{}, edge, "10.0.0.1:80", ""}})
	in, err := d.Interactions(context.Background(), Filter{Project: "orders"})
	if err != nil || len(in) != 1 || in[0].From != "edge" || in[0].To != "orders" {
		t.Errorf("edges of orders: %+v, %v; want edge -> orders", in, err)
	}
}

// TestDefaultNamesOfLocalServices: a program on every host's loopback is
// as many services, so its local endpoints keep their addresses; one that
// runs on one host only has its name.
func TestDefaultNamesOfLocalServices(t *testing.T) {
	sidecar, app := pattern("sidecar", "*envoy*"), pattern("app", "*app*")
	for hosts, want := range map[string][]string{"hA": {"sidecar"},
		"hA hB": {"127.0.0.1:9000@hA", "127.0.0.1:9000@hB"}} {
		var s Snapshot
		for _, h := range strings.Fields(hosts) {
			s.Conns = append(s.Conns, Observation{Host: h, ConnID: "1", Role: RoleClient, State: schema.StateFused,
				MergedID: h, Project: "app", Client: End{Project: "app", Host: h, App: app.App},
				Server:   End{Project: "sidecar", Host: h, App: sidecar.App},
				Endpoint: netip.MustParseAddrPort("127.0.0.1:9000"), TLS: -1, First: wall0, Last: wall0})
		}
		d, _ := openTemp(t)
		importSnap(t, d, s)
		if got := endpointLabels(t, d); !slices.Equal(got, want) {
			t.Errorf("on %s: labels %v, want %v", hosts, got, want)
		}
	}
}

// TestRuleNamesOfAppless: a rule names the processes of a session without
// an app only while they look like one service. A gateway traced beside the
// inventory it calls does not take the name of the inventory's port; a
// lone server keeps the rule's name as a client too.
func TestRuleNamesOfAppless(t *testing.T) {
	edge, orders := Program{"edge", ""}, Program{"orders", ""}
	d := linksDB(t, []link{{edge, edge, "10.0.0.1:80", ""}, {edge, orders, "10.0.0.2:443", ""},
		{orders, edge, "10.0.0.1:80", ""}})
	for _, r := range []Rule{{HostGlob: "10.0.0.1", Port: 80, Service: "inventory"},
		{HostGlob: "10.0.0.2", Port: 443, Service: "orders"}} {
		if _, err := d.AddRule(context.Background(), r); err != nil {
			t.Fatal(err)
		}
	}
	in, err := d.Interactions(context.Background(), Filter{})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, i := range in {
		got = append(got, i.From+" -> "+i.To)
	}
	want := []string{"java -> inventory", "java -> orders", "orders -> inventory"}
	if slices.Sort(got); !slices.Equal(got, want) {
		t.Errorf("edges %q, want %q", got, want)
	}
}
