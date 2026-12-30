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
	l := &liveController{cfg: c, backend: &tuiBackend{e: e, registry: c.registry}}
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
	if _, err := fmt.Fprintf(e.stdout, "Private live URL (allows deployment)  %s\nStatus and refresh every minute. Ctrl-C stops the controller.\n", safe(url)); err != nil {
		return err
	}
	if e.opener != nil {
		if err := e.opener(url); err != nil {
			_, _ = fmt.Fprintf(e.stderr, "Open the URL above in a browser (%s).\n", errText(err))
		}
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	l.tick(ctx, time.Now().Add(time.Minute))
	for {
		select {
		case <-ctx.Done():
			return nil
		case err := <-done:
			return err
		case now := <-ticker.C:
			l.tick(ctx, now.Add(time.Minute))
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
		if r.Method == http.MethodPost && path == "action" {
			if r.Header.Get("Origin") != "http://"+addr || r.Header.Get("X-Iormesh-Live") != "1" ||
				r.Header.Get("Content-Type") != "application/json" {
				http.Error(w, "forbidden", http.StatusForbidden)
				return
			}
			l.action(ctx, w, r)
			return
		}
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		state, page, dir := l.snapshot()
		switch {
		case path == "":
			h.Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(page)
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
	switch a.Action {
	case "pause", "resume":
		l.mu.Lock()
		l.state.Paused = a.Action == "pause"
		l.mu.Unlock()
	default:
		if err := l.start(ctx, a, false); err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, errLiveBusy) {
				code = http.StatusConflict
			}
			http.Error(w, errText(err), code)
			return
		}
	}
	w.WriteHeader(http.StatusAccepted)
}
