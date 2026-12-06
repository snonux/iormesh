package integrationtests

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/schema"
)

// TestHTTPOpenConnectionByID (task 9u4, decisions.md #70): a keep-alive
// connection open before the session is numbered by the connection id
// the JDK HttpServer's records carry. One JVM runs with the agent since
// its start, the test's own client opens a connection and makes the first
// request on it, then a first session starts on the JVM, and the second
// and third requests follow on the same connection. Every request the
// session shows takes the ordinal it has on the connection — also the
// ones that began in it though the connection did not — as the first
// request from before the session, which the session skips, took its
// ordinal 1. Without the id the three get none (decisions.md #62).
func TestHTTPOpenConnectionByID(t *testing.T) {
	enableParallelIfRequested(t)
	h := newHarness(t)
	h.JavaAgent = absPath(t, agentJarDefault)
	h.Spool = filepath.Join(h.Dir, "spool")
	run := judge(t, func() (twoSessionRun, error) {
		return keepAliveOnce(h, freePort(t))
	})
	seq := map[string]uint32{}
	for _, e := range run.Trace.Events {
		if e.Event == schema.KindHTTP {
			seq[e.HTTP.Path] = e.HTTP.ReqSeq
		}
	}
	// The first request's record may land in the ring a moment after the
	// session began, and then the session shows it too, as request 1.
	want := map[string]uint32{helloPath: 1, echoPath: 2, missingPath: 3}
	for _, p := range []string{echoPath, missingPath} {
		if got, ok := seq[p]; !ok || got != want[p] {
			t.Errorf("%s: req_seq %d (shown %v), want %d", p, got, ok, want[p])
		}
	}
	if got, ok := seq[helloPath]; ok && got != 1 {
		t.Errorf("%s: req_seq %d, want 1 when shown", helloPath, got)
	}
}

// keepAliveOnce is one attempt of TestHTTPOpenConnectionByID.
func keepAliveOnce(h *Harness, port string) (twoSessionRun, error) {
	var r twoSessionRun
	server, client, err := startPlainServer(h, port)
	if err != nil {
		return r, err
	}
	r.pids = []int{server.PID}
	c, err := net.DialTimeout("tcp", client.addr, runTimeout)
	if err != nil {
		return r, err
	}
	defer func() { _ = c.Close() }()
	ka := &keepAlive{conn: c, in: bufio.NewReader(c), addr: client.addr}
	if err := c.SetDeadline(time.Now().Add(2 * runTimeout)); err != nil {
		return r, err
	}
	if err := ka.call(helloPath, false); err != nil {
		return r, err
	}
	tracer, before, err := h.startSession(server, &r.Run)
	r.lastBefore = before
	if err != nil {
		return r, err
	}
	if err := ka.call(echoPath, false); err != nil {
		return r, err
	}
	if err := ka.call(missingPath, true); err != nil {
		return r, err
	}
	return r, endSession(h, tracer, server, &r.Run, false)
}

// keepAlive is one client connection that sends http-plain's requests in
// turn and reads each reply before the next.
type keepAlive struct {
	conn net.Conn
	in   *bufio.Reader
	addr string
}

// call sends path's request (the echo is a POST) on the connection and
// checks the status of the reply; last asks the server to close after it.
func (k *keepAlive) call(path string, last bool) error {
	method, body, want := "GET", "", http.StatusOK
	switch path {
	case echoPath:
		method, body = "POST", "ping!"
	case missingPath:
		want = http.StatusNotFound
	}
	req := fmt.Sprintf("%s %s HTTP/1.1\r\nHost: %s\r\nContent-Length: %d\r\n", method, path,
		k.addr, len(body))
	if last {
		req += "Connection: close\r\n"
	}
	if _, err := io.WriteString(k.conn, req+"\r\n"+body); err != nil {
		return err
	}
	resp, err := http.ReadResponse(k.in, nil)
	if err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, resp.Body)
	if cerr := resp.Body.Close(); err == nil {
		err = cerr
	}
	if err == nil && resp.StatusCode != want {
		err = fmt.Errorf("%s: status %d, want %d", path, resp.StatusCode, want)
	}
	return err
}
