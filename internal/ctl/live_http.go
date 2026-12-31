package ctl

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"git.buetow.org/iormesh/internal/site"
	"git.buetow.org/iormesh/internal/viewmodel"
)

// The private URL grants control for this process only. Neither snapshots
// nor external web pages can call the action endpoint (decision #99).
func serveLive(e env, c liveConfig) error {
	ctx, cancel := context.WithCancel(e.root())
	defer cancel()
	l := &liveController{cfg: c, reset: make(chan struct{}, 1), backend: &tuiBackend{e: e, registry: c.registry}}
	l.state.Interval, l.state.Terminal, l.state.DNS = 60, c.terminal != nil, c.resolveDNS
	if err := l.load(); err != nil {
		page, pageErr := site.LivePage(viewmodel.Model{}, 0)
		if pageErr != nil {
			return pageErr
		}
		l.page = page
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer func() { _ = listener.Close() }()
	addr, base := listener.Addr().String(), "/"+rand.Text()+"/"
	url := "http://" + addr + base
	l.url = url
	s := &http.Server{Handler: l.handler(ctx, addr, base), ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout: 10 * time.Second, WriteTimeout: time.Minute, IdleTimeout: 30 * time.Second,
		MaxHeaderBytes: 16 << 10}
	done := make(chan error, 1)
	go func() { done <- s.Serve(listener) }()
	defer func() {
		cancel()
		deadline, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		if err := s.Shutdown(deadline); err != nil {
			_ = s.Close()
		}
		l.jobs.Wait()
	}()
	if c.terminal == nil {
		if _, err := fmt.Fprintf(e.stdout, "Private live URL (allows deployment)  %s\nStatus and refresh every minute. Ctrl-C stops the controller.\n", safe(url)); err != nil {
			return err
		}
	}
	if e.opener != nil && !c.noOpen {
		if err := e.opener(url); err != nil {
			_, _ = fmt.Fprintf(e.stderr, "Open the private URL in a browser (W in the TUI) (%s).\n", errText(err))
		}
	}
	l.tick(ctx, time.Now().Add(time.Minute))
	stopped := make(chan struct{})
	go func() { defer close(stopped); l.schedule(ctx) }()
	defer func() { cancel(); <-stopped }()
	if c.terminal != nil {
		o := *c.terminal
		o.Live = l
		o.Backend = &sharedTerminal{tuiBackend: l.backend, live: l}
		o.Context = ctx
		return e.tui(o)
	}
	select {
	case <-ctx.Done():
		return nil
	case err := <-done:
		return err
	}
}

func (l *liveController) schedule(ctx context.Context) {
	for {
		l.mu.Lock()
		delay := time.Until(time.UnixMilli(l.state.Next))
		l.mu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-l.reset:
			continue
		case <-time.After(delay):
			l.mu.Lock()
			if time.Now().UnixMilli() < l.state.Next {
				l.mu.Unlock()
				continue
			}
			l.state.Next = time.Now().Add(time.Duration(l.state.Interval) * time.Second).UnixMilli()
			l.signal()
			l.mu.Unlock()
			_ = l.start(ctx, liveAction{Action: "refresh"}, true)
		}
	}
}

// A full snapshot on reconnect also recovers changes missed during sleep.
func (l *liveController) stream(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/event-stream")
	rc := http.NewResponseController(w)
	ping := time.NewTicker(15 * time.Second)
	defer ping.Stop()
	for {
		s, changed := l.watch()
		data, err := json.Marshal(s)
		if err != nil {
			return
		}
		_ = rc.SetWriteDeadline(time.Now().Add(25 * time.Second))
		if _, err := w.Write(append(append([]byte("data: "), data...), '\n', '\n')); err != nil || rc.Flush() != nil {
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-r.Context().Done():
			return
		case <-changed:
		case <-ping.C:
		}
	}
}

var liveSVG = regexp.MustCompile(`^[0-9]+/(graph\.svg|sequence/[0-9]+\.svg)$`)

func (l *liveController) handler(ctx context.Context, addr, base string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Cache-Control", "no-store")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Security-Policy", "frame-ancestors 'none'")
		path, ok := strings.CutPrefix(r.URL.Path, base)
		if !ok || r.Host != addr || r.URL.RawQuery != "" {
			http.NotFound(w, r)
			return
		}
		if r.Method == http.MethodPost && (path == "action" || path == "workspaces" || path == "forms") {
			if r.Header.Get("Origin") != "http://"+addr || r.Header.Get("X-Iormesh-Live") != "1" ||
				r.Header.Get("Content-Type") != "application/json" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			if path == "forms" {
				l.formHandler(ctx, w, r)
				return
			}
			if path == "workspaces" {
				l.workspaces(w, r)
				return
			}
			l.action(ctx, w, r)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if path == "events" {
			l.stream(ctx, w, r)
			return
		}
		if path == "forms" {
			l.formHandler(ctx, w, r)
			return
		}
		if path == "workspaces" {
			l.workspaces(w, r)
			return
		}
		state, page, dir := l.snapshot()
		switch {
		case path == "":
			h.Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(page)
		case path == "history" || path == "data" || strings.HasPrefix(path, "history/"):
			l.history(w, path, dir, state, page)
		case path == "state":
			h.Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(state)
		case state.Revision > 0 && liveSVG.MatchString(path):
			// A tab can still be exploring an earlier run. Never give it
			// another run's conversation with the same numeric ID.
			revision, file, _ := strings.Cut(path, "/")
			if revision != strconv.FormatUint(state.Revision, 10) {
				http.Error(w, "This mesh has changed. Open the new mesh to see current diagrams.", http.StatusGone)
				return
			}
			f, err := os.OpenInRoot(dir, file)
			if err != nil {
				http.NotFound(w, r)
				return
			}
			defer func() { _ = f.Close() }()
			h.Set("Content-Type", "image/svg+xml")
			h.Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'; frame-ancestors 'none'")
			_, _ = io.Copy(w, f)
		default:
			http.NotFound(w, r)
		}
	})
}

func (l *liveController) action(ctx context.Context, w http.ResponseWriter, r *http.Request) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	var a liveAction
	if dec.Decode(&a) != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid action", http.StatusBadRequest)
		return
	}
	if err := l.perform(ctx, a, "Web"); err != nil {
		code := http.StatusBadRequest
		if errors.Is(err, errLiveBusy) {
			code = http.StatusConflict
		}
		http.Error(w, errText(err), code)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (l *liveController) perform(ctx context.Context, a liveAction, source string) error {
	switch a.Action {
	case "pause", "resume", "interval", "sync", "independent", "focus", "send":
	default:
		if source == "Terminal" {
			return l.enqueue(liveTask{ctx: ctx, action: a, title: "Refresh mesh", source: source})
		}
		return l.start(ctx, a, false)
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	switch a.Action {
	case "interval":
		if a.Interval < 15 || a.Interval > 3600 {
			return errors.New("choose 15 to 3600 seconds")
		}
		l.state.Interval = a.Interval
		l.state.Next = time.Now().Add(time.Duration(a.Interval) * time.Second).UnixMilli()
		select {
		case l.reset <- struct{}{}:
		default:
		}
	case "pause", "resume":
		l.state.Paused = a.Action == "pause"
	case "sync", "independent":
		if !l.state.Terminal {
			return errors.New("start with tui -web to link selection")
		}
		l.state.Sync = a.Action == "sync"
	case "focus", "send":
		if !l.state.Terminal || a.Action == "focus" && !l.state.Sync {
			return errors.New("selection sync is off")
		}
		found := false
		for _, h := range l.state.Hosts {
			if h.Target == a.Target && h.Project == a.Project {
				found = true
				break
			}
		}
		if !found {
			return errors.New("host is no longer registered")
		}
		l.state.Selection++
		l.state.Focus, l.state.FocusProject, l.state.Origin = a.Target, a.Project, source
	}
	l.signal()
	return nil
}
