package ctl

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/tui"
)

func TestLiveStream(t *testing.T) {
	l := &liveController{}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	srv := httptest.NewUnstartedServer(nil)
	srv.Config.Handler = l.handler(ctx, srv.Listener.Addr().String(), "/private/")
	srv.Start()
	defer srv.Close()
	req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/private/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatal(res.Status)
	}
	scanner := bufio.NewScanner(res.Body)
	read := func() liveSnapshot {
		t.Helper()
		var s liveSnapshot
		for scanner.Scan() {
			if data, ok := strings.CutPrefix(scanner.Text(), "data: "); ok {
				if err := json.Unmarshal([]byte(data), &s); err != nil {
					t.Fatal(err)
				}
				return s
			}
		}
		t.Fatal("stream ended", scanner.Err())
		return s
	}
	if read().Paused {
		t.Fatal("paused at startup")
	}
	liveResponse(t, l, liveRequest("action", `{"Action":"interval","Interval":1}`), 400)
	liveResponse(t, l, liveRequest("action", `{"Action":"interval","Interval":90}`), 202)
	if read().Interval != 90 {
		t.Fatal("interval did not propagate")
	}
	if err := l.Control(ctx, "pause", "", ""); err != nil {
		t.Fatal(err)
	}
	if !read().Paused {
		t.Fatal("terminal pause did not propagate")
	}
}

func TestLiveHistoryAndWorkspace(t *testing.T) {
	f := newBuildFixture(t)
	f.mustRun(t, "build")
	l := &liveController{backend: &tuiBackend{e: f.e}}
	if err := l.load(); err != nil {
		t.Fatal(err)
	}
	id := l.state.Run
	if list := liveResponse(t, l, liveRequest("history", ""), 200); !strings.Contains(list, id) {
		t.Fatal(list)
	}
	for _, path := range []string{"history/" + id, "data"} {
		data := liveResponse(t, l, liveRequest(path, ""), 200)
		if !json.Valid([]byte(data)) || !strings.Contains(data, "part-conversations-0") || strings.Contains(data, "function startLive") {
			t.Fatalf("expected inert build data from %s", path)
		}
	}
	liveResponse(t, l, liveRequest("history/../latest", ""), 404)
	liveResponse(t, l, liveRequest("workspaces", `{"Name":"review","Settings":{"metric":"throughput"}}`), 200)
	other := &liveController{backend: l.backend}
	if !strings.Contains(liveResponse(t, other, liveRequest("workspaces", ""), 200), "throughput") {
		t.Fatal("workspace missing on restart")
	}
	other.cfg.projects = projectList{"shop"}
	if strings.Contains(liveResponse(t, other, liveRequest("workspaces", ""), 200), "review") {
		t.Fatal("cross-project workspace")
	}
	r := liveRequest("workspaces", `{"Name":"review"}`)
	r.Header.Del("Origin")
	liveResponse(t, l, r, 403)
	liveResponse(t, l, liveRequest("workspaces", `{"Name":"review"}`), 200)
	if strings.Contains(liveResponse(t, l, liveRequest("workspaces", ""), 200), "review") {
		t.Fatal("workspace still present")
	}
}

func TestLiveObservedActions(t *testing.T) {
	f := newBuildFixture(t)
	f.mustRun(t, "build")
	f.e.run = run
	l := &liveController{backend: &tuiBackend{e: f.e}}
	if err := l.load(); err != nil {
		t.Fatal(err)
	}
	for _, a := range []string{
		`{"Action":"name","Target":"203.0.113.9:5432","Label":"shop","Revision":2}`,
		`{"Action":"name","Target":"*:5432","Label":"shop","Revision":1}`,
		`{"Action":"dns","Target":"203.0.113.9:5432","Revision":1}`,
		`{"Action":"name","Target":"127.0.0.1:8080","Label":"shop","Revision":1}`,
	} {
		liveResponse(t, l, liveRequest("action", a), 400)
	}
	liveResponse(t, l, liveRequest("action", `{"Action":"name","Target":"203.0.113.9:5432","Label":"audit-db","Revision":1}`), 202)
	l.jobs.Wait()
	if !bytes.Contains(l.page, []byte("audit-db")) || l.state.Revision != 2 {
		t.Fatal(l.state.Activity)
	}
}

func TestLiveProjectCollection(t *testing.T) {
	f := newDeployFixture(t)
	var calls [][]string
	f.e.run = func(args []string, _ env) int { calls = append(calls, args); return 0 }
	l := &liveController{cfg: liveConfig{buildFlags: buildFlags{projects: projectList{"shop"}, builds: t.TempDir()}}, backend: &tuiBackend{e: f.e}}
	l.check(t.Context())
	request := func(p string) *http.Request {
		return liveRequest("action", fmt.Sprintf(`{"Action":"project","Project":%q,"Checked":%d}`, p, l.state.Checked))
	}
	liveResponse(t, l, request("billing"), 400)
	liveResponse(t, l, request("shop"), 202)
	l.jobs.Wait()
	if len(calls) != 2 || !slices.Equal(calls[0], []string{"collect", "-project", "shop"}) || calls[1][0] != "build" {
		t.Fatal(calls)
	}
}

func TestLiveTerminalQueue(t *testing.T) {
	f := newBuildFixture(t)
	started := make(chan struct{})
	release := make(chan struct{})
	f.e.run = func(args []string, e env) int {
		if args[0] == "refresh" {
			close(started)
			select {
			case <-release:
			case <-e.root().Done():
			}
		}
		if args[0] == "show" {
			_, _ = io.WriteString(e.stdout, "terminal-private")
		}
		return 0
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	f.e.ctx = ctx
	f.e.terminal = func() bool { return true }
	f.e.opener = func(string) error { t.Error("opened browser with -no-open"); return nil }
	f.e.tui = func(o tui.Options) error {
		if o.Live == nil {
			t.Fatal("no live bridge")
		}
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		var output bytes.Buffer
		done := make(chan int, 1)
		go func() { done <- o.Backend.Run(ctx, []string{"show"}, "", &output, io.Discard) }()
		for {
			s, ch := o.Live.Watch()
			if len(s.Log) > 1 {
				if s.Log[0].State != "queued" || s.Log[1].State != "running" {
					t.Fatal(s.Log)
				}
				break
			}
			select {
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			case <-ch:
			}
		}
		close(release)
		if <-done != 0 || output.String() != "terminal-private" {
			t.Fatal("terminal output missing")
		}
		s, _ := o.Live.Watch()
		if strings.Contains(s.Log[0].Output, "terminal-private") || s.Log[0].Source != "Terminal" {
			t.Fatal(s.Log)
		}
		return nil
	}
	if err := tuiCommand([]string{"-web", "-no-open"}, f.e); err != nil {
		t.Fatal(err)
	}
}
