package site

import (
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/viewmodel"
)

func TestBrowserIdentity(t *testing.T) {
	m := appModel(t)
	for i, e := range m.AppEdges {
		if e.From != "(untraced)" || e.To != "store" {
			continue
		}
		target := &m.AppEdges[i].Targets[0]
		target.Identified = 1
		target.Identities = []viewmodel.Identity{{Type: "signed", Outcome: "claimed", User: "<b>billing</b>", Direction: "in", Calls: 3}, {Type: "bearer", Outcome: "verified", Subject: "id-2", Direction: "in", Calls: 2, Missing: "login"}}
	}
	m.Unlinked = []viewmodel.Identity{{Type: "basic", Outcome: "failed", Process: "host/test[3]", Calls: 7}}
	dom := browse(t, m, "#/mesh")
	_, main, _ := strings.Cut(dom, "<main>")
	main, _, _ = strings.Cut(main, "</main>")
	for _, want := range []string{"calls as &lt;b&gt;billing&lt;/b&gt;", "id id-2", "7 identity observations without a connection", "Missing rules · login", "identities seen for 1 of 2 connections", "claimed", "verified"} {
		if !strings.Contains(main, want) {
			t.Errorf("missing %q", want)
		}
	}
	if strings.Contains(main, "<b>billing</b>") || !strings.Contains(dom, "all identity outcomes") {
		t.Error("unsafe name or missing filters")
	}
}
