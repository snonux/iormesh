package site

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/viewmodel"
)

// browserEnv opts in to TestBrowserSelftest: it starts a real browser,
// which `mage test` must not need (docs/testing.md "Local site").
const browserEnv = "IORMESH_SITE_BROWSER"

// TestBrowserSelftest loads a site of the hostile sample model from
// file:// in headless Chrome or Chromium at #/selftest — the page renders
// every screen, service, edge, thread, process, conversation and step in
// turn — and checks the DOM reports every route rendered and the
// console stayed empty: an exception, a CSP refusal (which is how a
// request or an injected script would show) or any other message fails
// it. Set IORMESH_SITE_BROWSER=1 (or a browser's path) to run it.
func TestBrowserSelftest(t *testing.T) {
	dom := browse(t, sampleModel(hostile), "#/selftest")
	if want := "selftest: ok " + strconv.Itoa(selftestRoutes(sampleModel(hostile))) + " routes"; !strings.Contains(dom, want) {
		t.Errorf("selftest did not pass with %q; DOM:\n%s", want, dom)
	}
	// The host filter, host by host (task mj4): exactly the pinned
	// conversations, threads and services.
	for _, want := range hostFilterWant {
		if !strings.Contains(dom, "<li>"+want+"</li>") {
			t.Errorf("host filter: want %q in #hostfilter; got %s", want, hostFilterGot(dom))
		}
	}
}

// TestBrowserScale loads the site of a large model at #/selftest/scale:
// every screen stays within its number of elements, groups and lists
// open, and what is not drawn is found (app.js scaletest).
func TestBrowserScale(t *testing.T) {
	// The whole element: the page also holds app.js, and so both words.
	const report = `<pre id="selftest">scaletest: `
	if dom := browse(t, scaleModel(400), "#/selftest/scale"); !strings.Contains(dom, report+"ok</pre>") {
		i := strings.Index(dom, report)
		if i < 0 {
			t.Fatal("scaletest did not finish")
		}
		t.Errorf("scaletest did not pass: %.2000s", dom[i:])
	}
}

// TestBrowserLive checks that the live CSP allows the event stream and
// that it updates a real page, without accessing a registry or SSH.
func TestBrowserLive(t *testing.T) {
	bin := browser(t)
	page, err := LivePage(sampleModel(hostile), 3)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /private/{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(page)
	})
	mux.HandleFunc("GET /private/events", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, `data: {"Revision":3,"States":[{"State":"running"},{"Failed":true}]}`+"\n\n")
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	dom := browseURL(t, bin, srv.URL+"/private/#/health")
	for _, want := range []string{"1 / 2 running · 1 error", `href="3/graph.svg"`, `data-key="H"`} {
		if !strings.Contains(dom, want) {
			t.Errorf("live page missing %q", want)
		}
	}
}

// browse loads m's site at the given hash and returns the DOM; any
// console message fails the test.
func browse(t *testing.T, m viewmodel.Model, hash string) string {
	t.Helper()
	bin := browser(t)
	dir, err := Write(filepath.Join(t.TempDir(), "sites"), schema.Graph{}, m)
	if err != nil {
		t.Fatal(err)
	}
	return browseURL(t, bin, "file://"+filepath.Join(dir, IndexName)+hash)
}

func browseURL(t *testing.T, bin, url string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--headless=new", "--disable-gpu", "--disable-extensions", "--no-first-run",
		"--user-data-dir="+t.TempDir(), "--enable-logging=stderr", "--v=0", "--virtual-time-budget=5000",
		"--dump-dom", url)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v\n%s", bin, err, stderr.String())
	}
	for _, line := range strings.Split(stderr.String(), "\n") {
		if strings.Contains(line, "CONSOLE") || strings.Contains(line, "Refused to") {
			t.Errorf("console: %s", line)
		}
	}
	return string(out)
}

// hostFilterGot is the selftest's #hostfilter list out of the dumped
// DOM, for a failure message.
func hostFilterGot(dom string) string {
	i := strings.Index(dom, `<ul id="hostfilter">`)
	if i < 0 {
		return "no #hostfilter list"
	}
	rest := dom[i:]
	if j := strings.Index(rest, "</ul>"); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// selftestRoutes is how many routes app.js's selftest renders for m:
// the six screens, seven guarded deep links, then every service (in the
// mesh and on its own), edge,
// routed edge, route flag, thread, process, call, function, conversation
// and step — so
// a screen the selftest skipped (the routed edges, task bf4) fails the
// count.
func selftestRoutes(m viewmodel.Model) int {
	// The 7: the out-of-range and hostile deep links the selftest
	// checks land on their "no such …" guard (mesh/route/999,
	// mesh/flag/-1, mesh/route/__proto__, mesh/group/none*,
	// mesh/bundle/g:a/__proto__, code/999, source/__proto__).
	n := 6 + 7 + 2*len(m.Services) + len(m.Edges) + len(m.Routes) + len(m.Health.RouteFlags) + len(m.Threads) +
		len(m.Processes) + len(m.Functions)
	for _, p := range m.Processes {
		n += len(p.Calls)
	}
	for _, c := range m.Conversations {
		n += 1 + len(c.Steps)
	}
	return n
}

// browser is the browser to run, or skips the test.
func browser(t *testing.T) string {
	t.Helper()
	v := os.Getenv(browserEnv)
	if v == "" {
		t.Skipf("set %s=1 to load the site in a headless browser", browserEnv)
	}
	if v != "1" {
		return v
	}
	for _, name := range []string{"chromium", "chromium-browser", "google-chrome", "google-chrome-stable"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	t.Skip("no Chrome or Chromium on PATH")
	return ""
}
