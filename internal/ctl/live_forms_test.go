package ctl

import (
	"encoding/json"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/tui"
)

func TestLiveForms(t *testing.T) {
	f := newBuildFixture(t)
	f.e.run = run
	l := &liveController{backend: &tuiBackend{e: f.e}}
	var forms []webForm
	if err := json.Unmarshal([]byte(liveResponse(t, l, liveRequest("forms", ""), 200)), &forms); err != nil {
		t.Fatal(err)
	}
	if len(forms) != len(tuiCommands()) {
		t.Fatal(len(forms))
	}
	for i, c := range tuiCommands() {
		if strings.Join(forms[i].Name, " ") != strings.Join(c.Name, " ") || len(forms[i].Fields) != len(c.Fields) {
			t.Fatal(c.Name)
		}
	}
	post := func(body string, want int) string {
		t.Helper()
		return liveResponse(t, l, liveRequest("forms", body), want)
	}
	post(`{"Name":"version","Values":{},"Mode":"read"}`, 202)
	l.jobs.Wait()
	if s, _, _ := l.snapshot(); len(s.Activity) != 1 || s.Activity[0].State != "done" || s.Activity[0].Output == "" {
		t.Fatal(s.Activity)
	}
	for _, test := range []string{
		`{"Name":"show","Mode":"read","Values":{"View":"sequence","Which one":" -store=tmp"}}`,
		`{"Name":"help","Mode":"read","Values":{"Command":"rm app1"}}`,
		`{"Name":"query","Mode":"read","Values":{"store":"tmp"}}`,
		`{"Name":"prune","Mode":"read","Values":{"apply":"true","older-than":"2h"}}`,
		`{"Name":"rm","Mode":"read","Values":{"Host":"app1"}}`,
		`{"Name":"rm","Mode":"draft","Values":{"Host":"app1"}}`,
	} {
		post(test, 409)
	}
	for _, test := range []string{
		`{"Name":"version","Mode":"read","Values":{"args":"x"}}`,
		`{"Name":"query","Mode":"read","Values":{"host":"one\ntwo"}}`,
		`{"Name":"sign","Mode":"preview","Values":{"Password":"x"}}`,
		`{"Name":"show","Mode":"read","Values":{"View":"bad"}}`,
		`{"Name":"unknown","Mode":"read","Values":{}}`,
	} {
		post(test, 400)
	}
	l.cfg.projects = projectList{"shop"}
	post(`{"Name":"query","Mode":"read","Values":{"project":"other"}}`, 409)
	post(`{"Name":"services edges","Mode":"read","Values":{}}`, 409)
	l.state.Terminal = true
	draft := `{"Name":"add","Mode":"draft","Values":{"Host":"app1","project":"shop","pattern":"*shop*"}}`
	if s := post(strings.Replace(draft, "draft", "preview", 1), 200); !strings.Contains(s, "'*shop*'") {
		t.Fatal(s)
	}
	post(draft, 202)
	post(draft, 409)
	state, _ := l.Watch()
	if state.Draft != "add" || len(state.Log) != 1 {
		t.Fatal(state)
	}
	if name, _ := l.TakeDraft(state.DraftID + 1); name != nil {
		t.Fatal(name)
	}
	name, values := l.TakeDraft(state.DraftID)
	if strings.Join(name, " ") != "add" || values["Host"] != "app1" {
		t.Fatal(name, values)
	}
	if name, _ := l.TakeDraft(state.DraftID); name != nil {
		t.Fatal(name)
	}
	if s, _, _ := l.snapshot(); len(s.Activity) != 1 {
		t.Fatal("draft ran a command")
	}
}

func TestLiveFormRouting(t *testing.T) {
	l := &liveController{}
	l.cfg.projects = projectList{"shop"}
	l.cfg.resolveDNS = true
	l.state.Hosts = []tui.Host{{Target: "app1", Project: "shop"}}
	for _, tc := range []struct {
		name, mode string
		values     tui.Values
	}{
		{"help", "read", tui.Values{"Command": "services name"}},
		{"query", "read", tui.Values{"project": "shop", "host": "app*"}},
		{"show", "read", tui.Values{"project": "shop", "View": "edges", "json": "true"}},
		{"services edges", "read", tui.Values{"project": "shop"}},
		{"services list", "draft", tui.Values{"project": "other"}},
		{"prune", "read", tui.Values{"project": "shop", "older-than": "1h"}},
		{"status", "check", tui.Values{"project": "shop"}},
		{"build", "build", tui.Values{"project": "shop"}},
		{"refresh", "refresh", tui.Values{"project": "shop"}},
		{"build", "draft", tui.Values{"project": "shop", "last": "3h"}},
		{"refresh", "draft", tui.Values{"project": "shop", "resolve-dns": "false"}},
		{"deploy", "deploy", tui.Values{"project": "shop", "Hosts": "app1"}},
		{"deploy", "draft", tui.Values{"project": "shop", "Hosts": "app1", "restart": "true"}},
		{"collect", "collect", tui.Values{"project": "shop", "Hosts": "app1"}},
		{"collect", "draft", tui.Values{"project": "shop", "Hosts": "app2"}},
		{"tui", "shell", tui.Values{"web": "true"}},
	} {
		raw, err := json.Marshal(formRequest{Mode: "preview", Name: tc.name, Values: tc.values})
		if err != nil {
			t.Fatal(err)
		}
		body := liveResponse(t, l, liveRequest("forms", string(raw)), 200)
		var plan struct{ Mode, Line string }
		if json.Unmarshal([]byte(body), &plan) != nil || plan.Mode != tc.mode || !strings.HasPrefix(plan.Line, "iormeshctl "+tc.name) {
			t.Errorf("%s want %s got %s", raw, tc.mode, body)
		}
	}
}

func TestLiveTerminalScope(t *testing.T) {
	f := newBuildFixture(t)
	f.mustRun(t, "build", "-project", "shop")
	b := sharedTerminal{tuiBackend: &tuiBackend{e: f.e}, live: &liveController{}}
	b.live.cfg.projects = projectList{"shop"}
	m, err := b.Load([]string{"-project", "shop"})
	if err != nil || len(m.Services) == 0 {
		t.Fatal(m.Run, err)
	}
	for _, args := range [][]string{{"-project", "other"}, {"-project", "shop", "-store", "elsewhere"}, {"-project", "shop", "-windowed"}, {"-project", "shop", "-registry", "another"}} {
		if _, err := b.Load(args); err == nil || !strings.Contains(err.Error(), "separate TUI") {
			t.Fatal(args, err)
		}
	}
}
