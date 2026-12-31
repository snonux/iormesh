package viewmodel

import (
	"testing"

	"git.buetow.org/iormesh/internal/servicedb"
)

func TestLocalOwner(t *testing.T) {
	// The same port on another host, or two owners on one, cannot
	// identify the accepting end of a one-sided call.
	for _, tc := range []struct{ host, second, want string }{
		{"h1", "", "store"}, {"h2", "", "::1"}, {"h1", "other", "::1"},
	} {
		in := Input{Endpoints: []servicedb.Endpoint{
			{IP: "127.0.0.1", Port: 80, Host: "h1"},
			{IP: "::1", Port: 80, Host: tc.host},
		}}
		add := func(host, name string, i int) {
			e := servicedb.Interaction{From: "a", To: in.Endpoints[i].Address(), Conns: 1}
			if host == "" {
				e.Unresolved = 1
			}
			in.Interactions = append(in.Interactions, e)
			in.Destinations = append(in.Destinations, servicedb.Destination{Interaction: e, Server: name, Host: host, Endpoint: i})
		}
		add("h1", "store", 0)
		if tc.second != "" {
			add("h1", tc.second, 0)
		}
		add("", "", 1)
		m := New(in)
		found := false
		for _, e := range m.AppEdges {
			if e.To == tc.want && e.Unresolved == 1 {
				found = true
			}
		}
		if !found {
			t.Errorf("%+v: got %+v", tc, m.AppEdges)
		}
	}
}

func TestRecordedApps(t *testing.T) {
	m := Model{Processes: []Process{{Service: "store", Serves: []string{"[::1]:80@h"}}},
		Services: []Service{{Name: "store:81", ByProject: true, Endpoints: []string{"10.1.1.1:81", "10.1.1.2:81"}}},
		Edges:    []Edge{{From: "store", To: "[::1]:80@h", Conns: 2}, {From: "store", To: "store:81", Conns: 3}}}
	got := m.Applications()
	if len(got) != 1 || got[0].Conns != 5 || got[0].Targets[0].Port != 80 || got[0].Targets[1].Address != "" {
		t.Errorf("recorded model: %+v", got)
	}
}

func TestRuleDoesNotOverrideEvidence(t *testing.T) {
	for _, conflict := range []bool{false, true} {
		in := Input{Endpoints: []servicedb.Endpoint{
			{IP: "192.0.2.10", Port: 80},
			{IP: "192.0.2.10", Port: 80, Hostname: "alias", Service: "configured"},
		}}
		add := func(i int, from, host, server string) {
			e := servicedb.Interaction{From: from, To: in.Endpoints[i].Label(), Conns: 1}
			in.Interactions = append(in.Interactions, e)
			in.Destinations = append(in.Destinations, servicedb.Destination{Interaction: e, Endpoint: i, Host: host, Server: server})
		}
		add(0, "a", "ha", "first")
		if conflict {
			add(0, "b", "hb", "second")
		}
		add(1, "z", "", "")
		edges := New(in).AppEdges
		last := edges[len(edges)-1]
		want := "first"
		if conflict {
			want = "192.0.2.10"
		}
		if last.To != want || last.External != conflict || last.Targets[0].ByRule {
			t.Errorf("conflict %t: got %+v", conflict, last)
		}
	}
}

func TestAppDestinationHostname(t *testing.T) {
	ep := servicedb.Endpoint{IP: "192.0.2.1", Port: 443, Hostname: "db.example"}
	call := servicedb.Interaction{From: "web", To: ep.Label(), Conns: 7, Unresolved: 7}
	m := New(Input{
		Endpoints:    []servicedb.Endpoint{ep},
		Interactions: []servicedb.Interaction{call},
		Destinations: []servicedb.Destination{{Interaction: call}},
	})
	if len(m.AppEdges) != 1 || !m.AppEdges[0].External || m.AppEdges[0].To != ep.IP || len(m.AppEdges[0].Targets) != 1 {
		t.Fatalf("hostname changed ownership: %+v", m.AppEdges)
	}
	d := m.AppEdges[0].Targets[0]
	if d.Hostname != ep.Hostname || d.Address != "192.0.2.1:443" || d.Unresolved != call.Conns {
		t.Fatalf("lost endpoint evidence: %+v", d)
	}
}
