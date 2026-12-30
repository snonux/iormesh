package ctl

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const liveAddr = "127.0.0.1:12345"

func liveRequest(path, body string) *http.Request {
	method := "GET"
	if body != "" {
		method = "POST"
	}
	r := httptest.NewRequest(method, "http://"+liveAddr+"/private/"+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Origin", "http://"+liveAddr)
	r.Header.Set("X-Iormesh-Live", "1")
	return r
}

func liveResponse(t *testing.T, l *liveController, r *http.Request, want int) string {
	t.Helper()
	w := httptest.NewRecorder()
	l.handler(t.Context(), liveAddr, "/private/").ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s: got %d want %d: %.300s", r.URL, w.Code, want, w.Body.String())
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("live response must not be cached")
	}
	return w.Body.String()
}

func TestLiveViews(t *testing.T) {
	f := newBuildFixture(t)
	f.mustRun(t, "build")
	l := &liveController{backend: &tuiBackend{e: f.e}}
	if err := l.load(); err != nil {
		t.Fatal(err)
	}
	page := liveResponse(t, l, liveRequest("", ""), 200)
	for _, want := range []string{"connect-src 'self'", "const liveRevision = 1", "Hosts and tracers", "orders.example"} {
		if !strings.Contains(page, want) {
			t.Errorf("live page missing %s", want)
		}
	}
	if saved := f.output(t, "sites/latest/index.html"); strings.Contains(saved, "fetch(") || !strings.Contains(saved, "connect-src 'none'") {
		t.Fatal("live client in saved report")
	}
	liveResponse(t, l, liveRequest("1/graph.svg", ""), 200)
	liveResponse(t, l, liveRequest("1/sequence/0001.svg", ""), 200)
	liveResponse(t, l, liveRequest("2/sequence/0001.svg", ""), 410)
	for _, path := range []string{"model.json", "action", "1/../graph.svg", "1/sequence/x.svg"} {
		liveResponse(t, l, liveRequest(path, ""), 404)
	}
	if err := l.load(); err != nil || l.state.Revision != 1 {
		t.Fatal("unchanged build", err)
	}
	f.mustRun(t, "services", "name", "-port", "5432", "203.0.113.9", "payments")
	f.mustRun(t, "build")
	if err := l.load(); err != nil || l.state.Revision != 2 || !bytes.Contains(l.page, []byte("payments")) {
		t.Fatal("new build", err)
	}
	if err := os.RemoveAll(f.builds); err != nil {
		t.Fatal(err)
	}
	if err := l.load(); err == nil || l.state.Revision != 2 || !bytes.Contains(l.page, []byte("payments")) {
		t.Fatal("lost last good view", err)
	}
}

func TestLiveDeploy(t *testing.T) {
	f := newDeployFixture(t)
	f.e.run = run
	f.answers["app1 "+strings.Join(sudoTr, " ")+" status -json"] = reply{out: `[{"project":"shop","state":"running","ready_segments":4}]`}
	f.answers["app2 "+strings.Join(sudoTr, " ")+" status -json"] = reply{out: "[]"}
	l := &liveController{cfg: liveConfig{buildFlags: buildFlags{projects: projectList{"shop"}}, dist: f.dist}, backend: &tuiBackend{e: f.e}}
	l.check(t.Context())
	if len(l.state.Hosts) != 2 || len(l.state.States) != 2 || l.state.States[0].State != "running" || l.state.States[0].Uncollected != "4" || l.state.States[1].State != "none" {
		t.Fatalf("state %+v", l.state)
	}
	f.log = nil
	deploy := fmt.Sprintf(`{"Action":"deploy","Target":"app2","Project":"shop","Checked":%d}`, l.state.Checked)
	for _, change := range []func(*http.Request){
		func(r *http.Request) { r.Header.Del("X-Iormesh-Live") },
		func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") },
		func(r *http.Request) { r.Header.Set("Origin", "https://example.org") },
	} {
		r := liveRequest("action", deploy)
		change(r)
		liveResponse(t, l, r, 403)
	}
	r := liveRequest("state", "")
	r.Host = "localhost"
	liveResponse(t, l, r, 404)
	r = liveRequest("state", "")
	r.URL.Path = "/state"
	liveResponse(t, l, r, 404)
	for _, body := range []string{
		`{"Action":"deploy","Target":"app1","Project":"billing"}`,
		`{"Action":"deploy","Target":"missing","Project":"shop"}`,
		`{"Action":"deploy","Target":"app2","Project":"shop","dist":"other"}`,
		`{"Action":"deploy","Target":"app2","Project":"shop","Checked":1}`,
		`{"Action":"rm"}`, deploy + deploy, strings.Repeat("x", 5000),
	} {
		liveResponse(t, l, liveRequest("action", body), 400)
	}
	if len(f.log) != 0 {
		t.Fatal("unexpected work", f.log)
	}
	liveResponse(t, l, liveRequest("action", deploy), 202)
	l.jobs.Wait()
	checkLog(t, f.log, preflightLog("app2", "amd64"),
		startLog("app2", "shop", "start", "-project", "shop", "-pattern=*orders*"),
		[][]string{sudoCall("app1", "status", "-json"), sudoCall("app2", "status", "-json")})
	if !strings.Contains(l.state.Deployment, "app2") || l.state.Job != "" {
		t.Fatalf("%+v", l.state)
	}
}

func TestLiveSchedule(t *testing.T) {
	f := newBuildFixture(t)
	started := make(chan []string, 1)
	done := make(chan struct{})
	f.e.run = func(args []string, e env) int {
		started <- args
		select {
		case <-done:
		case <-e.root().Done():
		}
		return 1
	}
	l := &liveController{cfg: liveConfig{buildFlags: buildFlags{store: f.store, registry: filepath.Join(t.TempDir(), "servers.yaml")}},
		backend: &tuiBackend{e: f.e}}
	next := time.Now().Add(time.Minute)
	l.tick(t.Context(), next)
	args := <-started
	if !slices.Contains(args, "-resolve-dns=false") || !slices.Contains(args, f.store) || args[0] != "refresh" {
		t.Fatal(args)
	}
	l.tick(t.Context(), next)
	liveResponse(t, l, liveRequest("action", `{"Action":"refresh"}`), 409)
	liveResponse(t, l, liveRequest("action", `{"Action":"pause"}`), 202)
	close(done)
	l.jobs.Wait()
	l.tick(t.Context(), next)
	l.jobs.Wait()
	if len(started) != 0 || !l.state.Paused || l.state.BuildError == "" || l.state.Next != next.UnixMilli() {
		t.Fatalf("%+v", l.state)
	}
	liveResponse(t, l, liveRequest("action", `{"Action":"resume"}`), 202)
	l.tick(t.Context(), next)
	l.jobs.Wait()
	if len(started) != 1 {
		t.Fatal("resume did not restore timer")
	}
}

func TestLiveCommand(t *testing.T) {
	f := newBuildFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	f.e.ctx = ctx
	f.e.run = func([]string, env) int { return 0 }
	opened := make(chan string, 1)
	f.e.opener = func(url string) error { opened <- url; return nil }
	done := make(chan error, 1)
	go func() { done <- liveCommand(nil, f.e) }()
	var url string
	select {
	case url = <-opened:
	case err := <-done:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Fatal("expected a loopback URL")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	page, err := io.ReadAll(resp.Body)
	if closeErr := resp.Body.Close(); err != nil || closeErr != nil || !bytes.Contains(page, []byte("const liveRevision = 0")) {
		t.Fatal("empty controller", err, closeErr)
	}
	cancel()
	if err := <-done; err != nil && !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
