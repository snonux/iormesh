package site

import (
	"fmt"
	"net/netip"
	"path/filepath"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/servicedb"
	"git.buetow.org/iormesh/internal/viewmodel"
)

// appModel goes through the real database. Both ports behind one
// service rule must survive, even when the rollup has no processes.
func appModel(t *testing.T) viewmodel.Model {
	t.Helper()
	ctx := t.Context()
	db, err := servicedb.Open(ctx, filepath.Join(t.TempDir(), "services.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var snap servicedb.Snapshot
	end := func(name, host string) servicedb.End {
		if name == "" {
			return servicedb.End{}
		}
		return servicedb.End{Project: name, Host: host, App: schema.AppNodeID(name, "*"+name+"*")}
	}
	connect := func(from, to, host, addr string, n int) {
		for range n {
			id := fmt.Sprint(len(snap.Conns) + 1)
			o := servicedb.Observation{Host: host, ConnID: id, Project: from, Role: servicedb.RoleClient,
				Endpoint: netip.MustParseAddrPort(addr), Client: end(from, host), Server: end(to, host),
				First: 1, Last: 2, State: schema.StateFused, MergedID: "m" + id}
			if from == "" {
				o.Role, o.Project = servicedb.RoleServer, to
			}
			if from == "" || to == "" {
				o.State, o.Reason, o.MergedID = schema.StateUnresolved, "no_match", ""
			}
			snap.Conns = append(snap.Conns, o)
		}
	}
	connect("web", "store", "ha", "10.1.0.1:7001", 3)
	connect("web", "store", "hb", "10.1.0.2:7002", 4)
	connect("web", "store", "ha", "127.0.0.1:7001", 2)
	connect("web", "", "ha", "127.0.0.1:7001", 1)
	connect("web", "store", "hb", "[::1]:7002", 2)
	connect("store", "store", "hb", "127.0.0.1:7001", 3)
	connect("store", "web", "hc", "127.0.0.1:7001", 1)
	connect("", "store", "ha", "10.1.0.1:7001", 2)
	connect("", "web", "hc", "127.0.0.1:7001", 1)
	connect("store", "", "ha", "127.0.0.1:4318", 1)
	connect("web", "", "ha", "192.0.2.1:80", 3)
	connect("web", "", "ha", "192.0.2.1:443", 2)
	connect("web", "", "hb", "192.0.2.2:443", 1)
	if err := db.Import(ctx, snap); err != nil {
		t.Fatal(err)
	}
	for _, port := range []uint16{7001, 7002} {
		if _, err := db.AddRule(ctx, servicedb.Rule{HostGlob: "10.1.*", Port: port, Service: "store-api"}); err != nil {
			t.Fatal(err)
		}
	}
	var in viewmodel.Input
	in.Endpoints, err = db.Endpoints(ctx, servicedb.Filter{})
	if err != nil {
		t.Fatal(err)
	}
	in.Names, err = db.Names(ctx, in.Endpoints)
	if err != nil {
		t.Fatal(err)
	}
	in.Interactions, in.Destinations, err = db.Mesh(ctx, servicedb.Filter{}, in.Endpoints, in.Names)
	if err != nil {
		t.Fatal(err)
	}
	m := viewmodel.New(in)
	m.Health.Lost, m.Health.SkippedRuns = 7, 9
	return m
}

func TestAppCounts(t *testing.T) {
	m := appModel(t)
	want := map[string]int64{"web/store": 12, "store/store": 3, "store/web": 1, "(untraced)/store": 2, "(untraced)/web": 1,
		"store/127.0.0.1": 1, "web/192.0.2.1": 5, "web/192.0.2.2": 1}
	original := make([]int64, len(m.Edges))
	for _, e := range m.AppEdges {
		k := e.From + "/" + e.To
		if want[k] != e.Conns || e.External != strings.Contains(e.To, ".") {
			t.Errorf("unexpected edge %+v", e)
		}
		delete(want, k)
		ports := map[uint16]int64{}
		var total, missing int64
		for _, d := range e.Targets {
			ports[d.Port] += d.Conns
			original[d.Edge] += d.Conns
			total += d.Conns
			missing += d.Unresolved
			if (d.Why != "") != (d.Unresolved > 0) {
				t.Errorf("reason: %+v", d)
			}
		}
		if total != e.Conns || missing != e.Unresolved {
			t.Errorf("totals: %+v", e)
		}
		if k == "web/store" && (ports[7001] != 6 || ports[7002] != 6 || missing != 1) {
			t.Errorf("ports: %+v", e)
		}
	}
	if len(want) != 0 {
		t.Errorf("missing %v", want)
	}
	for i, e := range m.Edges {
		if original[i] != e.Conns {
			t.Errorf("got %d for %+v", original[i], e)
		}
	}
}

func TestBrowserApps(t *testing.T) {
	m := appModel(t)
	screen := func(hash string) string {
		t.Helper()
		dom := browse(t, m, hash)
		_, body, _ := strings.Cut(dom, "<main>")
		body, _, _ = strings.Cut(body, "</main>")
		return body
	}
	check := func(body string, want ...string) {
		t.Helper()
		for _, w := range want {
			if !strings.Contains(body, w) {
				t.Errorf("missing %q in %.1500s", w, body)
			}
		}
	}
	body := screen("#/mesh")
	check(body, "3 nodes, 7 edges", "web → store", "store → store",
		"Unknown → store", "Unknown → web", "web → Unknown", "store → Unknown",
		"7 lost events", "9 skipped probe runs", "11 unresolved connections", "12 connections", "1 unresolved")
	if strings.Contains(body, "untraced callers") || strings.Contains(body, "TCP 7001") || strings.Contains(body, "192.0.2.") {
		t.Error("endpoint shown on opening")
	}
	// Follow the links as drawn, without depending on the order of IDs.
	follow := func(body, label string) string {
		t.Helper()
		before, _, ok := strings.Cut(body, `">`+label+`</a>`)
		i := strings.LastIndex(before, `href="`)
		if !ok || i < 0 {
			t.Fatalf("no link to %q", label)
		}
		return before[i+6:]
	}
	line := screen(follow(body, "web → store"))
	check(line, "TCP 7001", "TCP 7002", "5 matched", "1 unresolved", "6 matched", "3 nodes")
	check(screen(follow(line, "TCP 7001")), "10.1.0.1:7001", "127.0.0.1:7001", "store-api", "service &amp; processes")
	check(screen(follow(line, "TCP 7002")), "[::1]:7002", "10.1.0.2:7002")
	unknown := screen("#/mesh/app/unknown")
	check(unknown, "Calls in", "Calls out", "6 connections", "View addresses")
	bundle := screen(follow(body, "web → Unknown"))
	check(bundle, "6 connections", "6 unresolved", "no session traces the server")
	for _, panel := range []string{unknown, bundle} {
		if strings.Contains(panel, "192.0.2.") || strings.Contains(panel, "TCP 443") {
			t.Error("Unknown expanded inside app view")
		}
	}
	peers := screen(follow(unknown, "View addresses"))
	check(peers, "6 nodes, 8 edges", "192.0.2.1", "192.0.2.2", "untraced callers", "11 unresolved connections")
	check(screen(follow(peers, "web → 192.0.2.1")), "5 connections", "TCP 80", "TCP 443", "no session traces the server")
	check(screen("#/mesh/app/1"), "Ports served and callers", "TCP 7001", "TCP 7002", "Unknown", "11 connections")
}
