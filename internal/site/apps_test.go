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
func appModel(t *testing.T, rules ...servicedb.Rule) viewmodel.Model {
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
				o.CallerIP = netip.MustParseAddr("198.51.100.8")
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
	for _, r := range rules {
		if _, err := db.AddRule(ctx, r); err != nil {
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
	check(body, "7 nodes, 9 edges", "web → store", "store → store",
		"198.51.100.8 → store · TCP 7001", "198.51.100.8 → web · TCP 7001", ">TCP 7001</text>",
		"web → 192.0.2.1:80", "web → 192.0.2.1:443", "web → 192.0.2.2:443", "store → local:4318",
		"7 lost events", "9 skipped probe runs", "11 unresolved connections", "12 connections", "1 unresolved")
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
	check(line, "TCP 7001", "TCP 7002", "5 matched", "1 unresolved", "6 matched", "7 nodes")
	check(screen(follow(line, "TCP 7001")), "10.1.0.1:7001", "127.0.0.1:7001", "store-api", "service &amp; processes")
	check(screen(follow(line, "TCP 7002")), "[::1]:7002", "10.1.0.2:7002")
	unknown := screen("#/mesh/app/unknown")
	check(unknown, "3 nodes, 7 edges", "Unknown → store", "Unknown → web", "Calls in", "Calls out", "6 connections", "View addresses", "iormeshctl expand", "check client sessions")
	bundle := screen(follow(unknown, "web → Unknown"))
	check(bundle, "6 connections", "6 unresolved", "no session traces the server")
	for _, panel := range []string{unknown, bundle} {
		if strings.Contains(panel, "192.0.2.") || strings.Contains(panel, "TCP 443") {
			t.Error("Unknown expanded inside app view")
		}
	}
	peers := screen(follow(unknown, "View addresses"))
	check(peers, "Unidentified destinations", "192.0.2.1</a> · 5 connections", "6 nodes, 8 edges", "192.0.2.1", "192.0.2.2", "untraced callers", "11 unresolved connections")
	check(screen(follow(peers, "web → 192.0.2.1")), "5 connections", "TCP 80", "TCP 443", "no session traces the server")
	check(screen("#/mesh/app/1"), "Ports served and callers", "TCP 7001", "TCP 7002", "Unknown", "11 connections")
}

func TestBrowserDNS(t *testing.T) {
	m := appModel(t)
	m.DNSNames = map[string]string{"192.0.2.1": "shared.example", "192.0.2.2": "shared.example"}
	screen := func(hash string) string {
		t.Helper()
		_, body, _ := strings.Cut(browse(t, m, hash), "<main>")
		body, _, _ = strings.Cut(body, "</main>")
		return body
	}
	m.DNSNames["198.51.100.8"] = "client.example"
	apps := screen("#/mesh")
	for _, want := range []string{"6 nodes, 8 edges", "web → shared.example:443", "web → shared.example:80", "client.example → store · TCP 7001"} {
		if !strings.Contains(apps, want) {
			t.Errorf("missing %q in app view", want)
		}
	}
	body := screen("#/mesh/addresses")
	for _, want := range []string{"6 nodes, 8 edges", "web → shared.example", "shared.example</a> (192.0.2.1)", "shared.example</a> (192.0.2.2)", `data-key="D"`} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q in address view", want)
		}
	}
	_, body, _ = strings.Cut(browse(t, m, "#/selftest"), `<pre id="selftest">`)
	if !strings.HasPrefix(body, fmt.Sprintf("selftest: ok %d routes</pre>", selftestRoutes(m))) {
		t.Errorf("key selftest failed: %.900s", body)
	}
}

func TestAppRule(t *testing.T) {
	m := appModel(t, servicedb.Rule{HostGlob: "192.0.2.1", Port: 443, Service: "payments"},
		servicedb.Rule{HostGlob: "127.0.0.1", Port: 4318, Service: "collector"})
	var named, otherPort, local, callers, total int64
	for _, e := range m.AppEdges {
		total += e.Unresolved
		if e.From == servicedb.Untraced {
			callers += e.Conns
		}
		for _, d := range e.Targets {
			switch {
			case d.ByRule:
				if e.To != "payments" || e.External || d.Port != 443 || d.Unresolved != d.Conns || d.Why == "" {
					t.Errorf("rule changed evidence: %+v", e)
				}
				named += d.Conns
			case e.To == "192.0.2.1" && e.External && d.Port == 80:
				otherPort += d.Conns
			case e.To == "127.0.0.1" && e.External && d.Host == "ha":
				local += d.Conns
			}
		}
	}
	if named != 2 || otherPort != 3 || local != 1 || callers != 3 || total != 11 {
		t.Errorf("named %d, other port %d, local %d, unknown clients %d, unresolved %d", named, otherPort, local, callers, total)
	}
	t.Run("browser", func(t *testing.T) {
		dom := browse(t, m, "#/mesh")
		_, body, _ := strings.Cut(dom, "<main>")
		body, _, _ = strings.Cut(body, "</main>")
		for _, want := range []string{"web → payments", "2 named by rule", "11 unresolved connections", "web → 192.0.2.1:80"} {
			if !strings.Contains(body, want) {
				t.Errorf("missing %q", want)
			}
		}
	})
}
