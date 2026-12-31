package ctl

import (
	"encoding/json"
	"strings"
	"testing"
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
