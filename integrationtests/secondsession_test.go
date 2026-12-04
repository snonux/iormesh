package integrationtests

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.buetow.org/iormesh/internal/schema"
)

// The tests of which requests a session shows when the agent's ring holds
// records from before it (task yr4): an HTTP or DNS record gets an event
// only if it completed at or after the session began to trace its JVM.
//
// They drive http-plain's server from the test process, which no session
// traces. The server answers its three calls in order, then exits. With
// no executor set, the JDK's HttpServer reads a request and runs its
// handler on its one dispatcher thread, and the agent records the request
// when the handler's exchange closes. So once the server has read the
// first bytes of the next request, the previous request's record is in
// the ring. The tests wait for exactly that, in the kernel's socket table,
// never for a time.

const (
	helloPath, echoPath, missingPath = "/plain/hello", "/plain/echo", "/plain/missing"
)

// twoSessionRun is a judged run: its last session, the one before it (no
// tracer run when Dir is empty), and the boot time just before each tracer
// was started.
type twoSessionRun struct {
	tracedRun
	first                   Run
	firstBefore, lastBefore uint64
}

func (r twoSessionRun) sessions() []Run {
	if r.first.Dir == "" {
		return []Run{r.Run}
	}
	return []Run{r.first, r.Run}
}

// twoSessionBinds are the ways a session finds a JVM that already runs.
// Each takes its start at another point (task yr4).
var twoSessionBinds = map[string]func(h *Harness, port string) error{
	"pid": func(*Harness, string) error { return nil },
	"listen-port": func(h *Harness, port string) (err error) {
		// No wait for a restarted owner: the session ends with the server.
		h.ListenGrace = "0"
		h.ListenPort, err = strconv.Atoi(port)
		return err
	},
	"pattern": func(h *Harness, port string) error {
		h.Pattern = "*http-plain --role server --port " + port
		return nil
	},
}

// TestHTTPSecondSession: one JVM with the agent since its start, a
// session, a request made while no session runs, and a second session.
// The first session shows /plain/hello, which it saw complete. The echo
// request began in the first session and completed in the gap: neither
// session shows it. /plain/missing began in the gap and completed in the
// second session, which shows it with its whole span and its Java
// method, so the dictionary was resent for that session (task 5j4).
func TestHTTPSecondSession(t *testing.T) {
	enableParallelIfRequested(t)
	for name, bind := range twoSessionBinds {
		t.Run(name, func(t *testing.T) {
			run := traceSessions(t, bind, true)
			assertPaths(t, "first session", run.first, helloPath)
			assertAfterStart(t, "first session", run.first, run.firstBefore, "")
			assertSkipped(t, "first session", run.first, 0)
			assertPaths(t, "second session", run.Run, missingPath)
			assertAfterStart(t, "second session", run.Run, run.lastBefore, missingPath)
			assertSkipped(t, "second session", run.Run, 1)
		})
	}
}

// TestHTTPFirstSessionLateReader: the first session on a JVM that had the
// agent since its start, and served a request before the session, follows
// the same rule (the owner's decision on task yr4): /plain/hello completed
// before it and is not in its trace. /plain/echo began before it and
// completed inside it, and is.
func TestHTTPFirstSessionLateReader(t *testing.T) {
	enableParallelIfRequested(t)
	run := traceSessions(t, twoSessionBinds["pid"], false)
	assertPaths(t, "session", run.Run, echoPath, missingPath)
	assertAfterStart(t, "session", run.Run, run.lastBefore, echoPath)
	assertSkipped(t, "session", run.Run, 1)
}

// traceSessions runs http-plain's server under the agent, judged on kernel
// loss, through one or (twice) two sessions bound by bind.
func traceSessions(t *testing.T, bind func(*Harness, string) error, twice bool) twoSessionRun {
	t.Helper()
	h := newHarness(t)
	h.JavaAgent = absPath(t, agentJarDefault)
	h.Spool = filepath.Join(h.Dir, "spool")
	return judge(t, func() (twoSessionRun, error) {
		port := freePort(t)
		if err := bind(h, port); err != nil {
			return twoSessionRun{}, err
		}
		if twice {
			return traceTwiceOnce(h, port)
		}
		return traceLateOnce(h, port)
	})
}

// traceTwiceOnce is one attempt of TestHTTPSecondSession. The server runs
// before the first session starts, so every bind finds a running JVM.
func traceTwiceOnce(h *Harness, port string) (twoSessionRun, error) {
	var r twoSessionRun
	server, client, err := startPlainServer(h, port)
	if err != nil {
		return r, err
	}
	r.pids = []int{server.PID}
	tracer, before, err := h.startSession(server, &r.first)
	r.firstBefore = before
	if err != nil {
		return r, fmt.Errorf("first session: %w", err)
	}
	if err := client.request(helloPath); err != nil {
		return r, err
	}
	echo, err := client.begin(echoPath) // hello's record is in the ring now
	if err != nil {
		return r, err
	}
	defer echo.close()
	if err := endSession(h, tracer, server, &r.first, true); err != nil {
		return r, fmt.Errorf("first session: %w", err)
	}
	if err := echo.finish(); err != nil {
		return r, err
	}
	missing, err := client.begin(missingPath) // and echo's
	if err != nil {
		return r, err
	}
	defer missing.close()
	if tracer, r.lastBefore, err = h.startSession(server, &r.Run); err != nil {
		return r, fmt.Errorf("second session: %w", err)
	}
	if err := missing.finish(); err != nil {
		return r, err
	}
	return r, endSession(h, tracer, server, &r.Run, false)
}

// traceLateOnce is one attempt of TestHTTPFirstSessionLateReader.
func traceLateOnce(h *Harness, port string) (twoSessionRun, error) {
	var r twoSessionRun
	server, client, err := startPlainServer(h, port)
	if err != nil {
		return r, err
	}
	r.pids = []int{server.PID}
	if err := client.request(helloPath); err != nil {
		return r, err
	}
	echo, err := client.begin(echoPath) // hello's record is in the ring now
	if err != nil {
		return r, err
	}
	defer echo.close()
	tracer, before, err := h.startSession(server, &r.Run)
	r.lastBefore = before
	if err != nil {
		return r, err
	}
	if err := echo.finish(); err != nil {
		return r, err
	}
	if err := client.request(missingPath); err != nil {
		return r, err
	}
	return r, endSession(h, tracer, server, &r.Run, false)
}

// startPlainServer starts and releases http-plain's server on port.
func startPlainServer(h *Harness, port string) (*Workload, *plainClient, error) {
	server, err := h.StartNoDir("http-plain", "--role", "server", "--port", port)
	if err != nil {
		return nil, nil, err
	}
	server.ReleasedWhen = "listening "
	if err := release([]*Workload{server}); err != nil {
		return nil, nil, err
	}
	return server, &plainClient{addr: net.JoinHostPort("127.0.0.1", port)}, nil
}

// startSession starts a session on the running server into run and waits
// until the JVM's natives are probed. It returns the tracer and the boot
// time just before the tracer was started.
func (h *Harness) startSession(server *Workload, run *Run) (*process, uint64, error) {
	h.runs++
	run.Dir = filepath.Join(h.Dir, fmt.Sprintf("trace-%d", h.runs))
	before := bootNow()
	tracer, err := h.startTracer([]*Workload{server}, run.Dir)
	if err != nil {
		return nil, before, err
	}
	joined := fmt.Sprintf("java agent of pid %d joined", server.PID)
	return tracer, before, tracer.waitStderr(joined, attachTimeout)
}

// endSession ends a session and reads its trace: by SIGINT (stop), or
// once the server exited after its last call, which ends a -pid or port
// session by itself (a pattern session waits for the app to come back,
// so it gets SIGINT then).
func endSession(h *Harness, tracer *process, server *Workload, run *Run, stop bool) error {
	if !stop {
		if err := server.proc.wait(runTimeout); err != nil {
			return err
		}
	}
	if stop || h.Pattern != "" {
		if err := stopPatternTracer(tracer); err != nil {
			return err
		}
	}
	return finishRun(tracer, run)
}

// assertPaths: the run's http events are exactly these requests, once
// each and in this order, each joined to its Java method.
func assertPaths(t *testing.T, name string, run Run, want ...string) {
	t.Helper()
	var got []string
	for _, e := range run.Trace.Events {
		if e.Event != schema.KindHTTP {
			continue
		}
		got = append(got, e.HTTP.Path)
		if e.Attribution != schema.AttributionJava {
			t.Errorf("%s: %s is attribution %s, want java", name, e.HTTP.Path, e.Attribution)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("%s: http events %v, want exactly %v", name, got, want)
	}
}

// assertAfterStart: no event of the run completed before its tracer was
// started (before), nor began before it, except the one request to across
// (if set), which must have. The tracer takes its start after this time,
// so this alone proves nothing about a request made while the tracer
// starts; the join's unit tests check the exact point.
func assertAfterStart(t *testing.T, name string, run Run, before uint64, across string) {
	t.Helper()
	spanned := 0
	for _, e := range run.Trace.Events {
		switch end := e.BootNS + e.LatencyNS; {
		case end < before:
			t.Errorf("%s: event seq %d (%s) completed %d ns before the tracer was started",
				name, e.Seq, e.Event, before-end)
		case e.BootNS >= before:
		case e.Event == schema.KindHTTP && across != "" && e.HTTP.Path == across:
			spanned++
		default:
			t.Errorf("%s: event seq %d (%s) began %d ns before the tracer was started",
				name, e.Seq, e.Event, before-e.BootNS)
		}
	}
	if across != "" && spanned != 1 {
		t.Errorf("%s: %d events of %s began before the tracer was started, want 1",
			name, spanned, across)
	}
}

// assertSkipped: the summary line counts n records from before the session.
func assertSkipped(t *testing.T, name string, run Run, n int) {
	t.Helper()
	if want := fmt.Sprintf(", before the session %d,", n); !strings.Contains(run.Logged, want) {
		t.Errorf("%s: summary does not say %q:\n%s", name, want, run.Logged)
	}
}

// plainClient sends http-plain's requests, each on its own connection, on
// raw sockets: a request can then be sent in two parts, and the test sees
// when the server has read the first.
type plainClient struct {
	addr string
}

// pendingRequest is a request sent up to its last part, which finish
// sends before it reads and checks the reply.
type pendingRequest struct {
	conn   net.Conn
	rest   string
	status int
}

// request sends one whole request and checks its reply.
func (p *plainClient) request(path string) error {
	r, err := p.begin(path)
	if err != nil {
		return err
	}
	defer r.close()
	return r.finish()
}

// begin sends path's request but its last part — the echo's body's end,
// the other's header block's end — and returns once the server has read
// what was sent: its dispatcher thread is in this request's exchange, so
// the exchange before it has closed and the agent recorded it.
func (p *plainClient) begin(path string) (*pendingRequest, error) {
	head := fmt.Sprintf("GET %s HTTP/1.1\r\nHost: %s\r\n", path, p.addr)
	r := &pendingRequest{rest: "Connection: close\r\n\r\n", status: http.StatusOK}
	switch path {
	case echoPath:
		head = fmt.Sprintf("POST %s HTTP/1.1\r\nHost: %s\r\nContent-Length: 5\r\n"+
			"Connection: close\r\n\r\npi", path, p.addr)
		r.rest = "ng!"
	case missingPath:
		r.status = http.StatusNotFound
	}
	c, err := net.DialTimeout("tcp", p.addr, runTimeout)
	if err != nil {
		return nil, err
	}
	r.conn = c
	if err = c.SetDeadline(time.Now().Add(runTimeout)); err == nil {
		_, err = io.WriteString(c, head)
	}
	if err == nil {
		err = waitRead(c)
	}
	if err != nil {
		r.close()
		return nil, err
	}
	return r, nil
}

// finish sends the request's last part and checks the reply's status.
func (r *pendingRequest) finish() error {
	if _, err := io.WriteString(r.conn, r.rest); err != nil {
		return err
	}
	resp, err := http.ReadResponse(bufio.NewReader(r.conn), nil)
	if err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, resp.Body)
	if cerr := resp.Body.Close(); err == nil {
		err = cerr
	}
	if err == nil && resp.StatusCode != r.status {
		err = fmt.Errorf("%d, want %d", resp.StatusCode, r.status)
	}
	return err
}

func (r *pendingRequest) close() { _ = r.conn.Close() }

// waitRead waits until the server end of c has read everything c sent:
// its socket, in the kernel's table, holds no unread byte. Before the
// server accepted the connection, its socket waits in the listener's
// queue with the bytes unread.
func waitRead(c net.Conn) error {
	local, remote := c.LocalAddr().(*net.TCPAddr), c.RemoteAddr().(*net.TCPAddr)
	for deadline := time.Now().Add(runTimeout); ; time.Sleep(readyPoll) {
		read, err := serverRead(remote.Port, local.Port)
		if err != nil || read {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the server did not read the request on port %d within %v",
				local.Port, runTimeout)
		}
	}
}

// serverRead reports whether the socket from port to peer port, in
// /proc/net/tcp or tcp6 (the JVM's sockets are dual-stack), exists and
// holds no unread byte.
func serverRead(port, peer int) (bool, error) {
	for _, table := range []string{"/proc/net/tcp", "/proc/net/tcp6"} {
		data, err := os.ReadFile(table)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return false, err
		}
		for _, line := range strings.Split(string(data), "\n") {
			f := strings.Fields(line)
			if len(f) < 5 || hexPort(f[1]) != port || hexPort(f[2]) != peer {
				continue
			}
			_, rx, _ := strings.Cut(f[4], ":")
			n, err := strconv.ParseUint(rx, 16, 64)
			return err == nil && n == 0, err
		}
	}
	return false, nil
}

// hexPort is the port of a /proc/net/tcp address, ADDR:PORT in hex; -1
// when it does not parse.
func hexPort(addr string) int {
	_, p, ok := strings.Cut(addr, ":")
	n, err := strconv.ParseUint(p, 16, 16)
	if !ok || err != nil {
		return -1
	}
	return int(n)
}
