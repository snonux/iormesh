package correlate

import (
	"net/netip"
	"slices"
	"strings"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/schema"
)

// The http events of the Java join (M3 step 7, decision #22). The agent's
// HTTP hooks write one HTTP record per finished request; the joiner turns
// each into an http event and merges it into the event stream by time.
//
// Order: an http event is stamped when its request completed, so it must
// follow the syscalls that completed before it — on its own thread above
// all (the golden checks per-thread order). Events reach the joiner in
// completion order (the correlator numbers them so), so an http event
// waits until an event that completed Grace after it has arrived, or
// Timeout has passed; it then goes out ahead of the first held event that
// completed after it.
//
// Connection: the record names the request's socket ends, as far as the
// library still held them. The joiner keeps the ends of every TCP socket
// event that passed with a conn_id (tcp_state, connect, accept; a local
// port 0 is no end), forgets all of a connection's ends Retain after
// its close, and looks the request's up: both ends, else the remote, else the
// local one (a server's local end reads as unknown once the exchange
// closed the connection; a client's remote is known only for a literal
// IP host). A held request those ends do not tell (a servlet's behind a
// proxy names only the listener's end: task 7j4) is joined by its
// thread's own socket I/O inside its span (javahttpio.go). A request
// still unmatched keeps no conn_id.
//
// Numbering: req_seq counts a connection's requests per process and end
// (client or server: a same-JVM loopback call has both) in completion
// order, which is request order over HTTP/1.1 (one at a time per
// connection, pipelined or not) — up to the clock: two requests on one
// connection completing within the agent's stamp resolution of each
// other on different threads could swap (documented in
// docs/schema.md). It is left out — the hops then pair by time only —
// for HTTP/2, which multiplexes, for a request without a connection,
// for every request of a JVM that may have lost an HTTP record (a lost
// request would shift the count silently), on a connection the ring may
// not hold whole (one already open when the session began, or begun
// before the agent's ring or before this session took a ring another
// reader had read: whole; a request with a connection id in a ring that
// holds the JVM's every request is counted by that id instead,
// javaconnid.go), from the first request
// that took several exchanges on a connection on (a client library's
// own redirect or authentication retry: the server saw each exchange
// as a request), and from the first unordered record on (a sendAsync
// completion, stamped after the app's own callbacks: task wd4 review).

// pendingHTTP is an HTTP record — or, with dns set, a DNS record (task
// wd4), which waits in the same queue by the same rule — waiting for its
// turn in the stream.
type pendingHTTP struct {
	boot uint64 // ExitMono on the boot clock
	v    *jvm
	rec  agentspool.HTTP
	dns  *agentspool.DNS
	auth *schema.Auth
}

// connEnd and connPair key the socket index; addresses are unmapped
// (the JVM's dual-stack sockets show IPv4 peers as ::ffff:a.b.c.d to the
// kernel, as a.b.c.d to Java).
type connEnd struct {
	pid  uint32
	addr netip.AddrPort
}

type connPair struct {
	pid           uint32
	local, remote netip.AddrPort
}

// connKey is a connection as one process holds it: the unit the index
// forgets on a close (a loopback connection's two ends in two processes
// share the conn_id but close apart).
type connKey struct {
	pid  uint32
	conn string
}

// connSeq keys a request counter: a connection's requests as one end of
// it saw them. The side matters when both ends are one process (a
// same-JVM loopback call): they share the conn_id, and one counter would
// number the client's requests 1, 3, 5 and the server's 2, 4, 6.
type connSeq struct {
	pid    uint32
	conn   string
	server bool
}

// seqStopped marks a counter that numbers no more: one of its requests
// took several exchanges (a redirect or authentication retry the client
// library made by itself), so the server counted more requests than the
// client and every later ordinal would pair wrongly.
const seqStopped = ^uint32(0)

// closedConn is a closed socket's index entry, forgotten Retain after the
// close: an http event of its last request may be emitted after the
// close's event passed.
type closedConn struct {
	key connKey
	at  uint64
}

// connSet is the connections seen on one key (an end or both): a lookup
// answers only when exactly one is known, never a guess between several
// — a client's two connections to one server share the remote end, a
// server's accepted ones its local end.
type connSet map[string]struct{}

// connIndex finds a request's connection by its socket ends.
type connIndex struct {
	byPair   map[connPair]connSet
	byLocal  map[connEnd]connSet
	byRemote map[connEnd]connSet
	seq      map[connSeq]uint32
	// idSeq counts a request's connection id's requests, per ring
	// (javaconnid.go); ids is how many counters there are in all, idsOf
	// ties them to the kernel connection they were found on, for purge,
	// and idFull says the counters hit their bound.
	idSeq  map[ringKey]map[uint64]uint32
	ids    int
	idsOf  map[connKey][]idKey
	idFull bool
	// born is when the session saw each connection begin in a process
	// (whole, task 0s4): the first event it indexed, if that was the
	// connection's start; one already open when the session began has
	// none.
	born   map[connKey]uint64
	closed []closedConn
	// keys is every pair a connection was indexed under — its tuple may
	// change within one life (a wildcard local address at SYN_SENT, the
	// real one from ESTABLISHED on) — so purge forgets them all.
	keys map[connKey][]connPair
	// io is each thread's latest socket calls, for the join by a held
	// request's own I/O (javahttpio.go, task 7j4).
	io map[threadKey][]threadIO
}

func newConnIndex() *connIndex {
	return &connIndex{byPair: map[connPair]connSet{}, byLocal: map[connEnd]connSet{},
		byRemote: map[connEnd]connSet{}, seq: map[connSeq]uint32{},
		idSeq: map[ringKey]map[uint64]uint32{}, idsOf: map[connKey][]idKey{}, born: map[connKey]uint64{},
		keys: map[connKey][]connPair{}, io: map[threadKey][]threadIO{}}
}

// observe indexes a TCP socket event's ends under its conn_id; a closed
// socket's entries stay until purge.
//
// Only the event kinds that name a TCP connection's own ends are
// indexed: tcp_state, connect, accept (task 1j4). A UDP flow's sendto/recvfrom
// also carries a conn_id and both ends, but no CLOSE ever forgets it, so
// its local port would stay a second candidate for the TCP connection
// that later reuses the port, and the lookup by that local end would
// answer nothing. An HTTP request runs over TCP; a TCP socket's own
// sendto/recvfrom adds nothing its tcp_state events do not.
func (x *connIndex) observe(ev *schema.Event) {
	a := ev.Args
	if ev.ConnID == "" || !tcpEndsEvent(ev.Event) || a.LocalAddr == nil || a.LocalPort == nil {
		return
	}
	local := eventEnd(*a.LocalAddr, *a.LocalPort)
	if local.Port() == 0 {
		// Every outbound connect's SYN_SENT names the local port 0 (not
		// assigned yet): no end of this connection, and a key all of a
		// process's connects would share for ever.
		local = netip.AddrPort{}
	}
	remote := netip.AddrPort{}
	if a.RemoteAddr != nil && a.RemotePort != nil {
		remote = eventEnd(*a.RemoteAddr, *a.RemotePort)
	}
	k := connKey{ev.PID, ev.ConnID}
	_, known := x.keys[k]
	x.add(k, connPair{ev.PID, local, remote})
	if !known && connStart(ev) {
		x.born[k] = ev.BootNS
	}
	if ev.Event == schema.KindTCPState && a.SockState != nil && *a.SockState == "CLOSE" {
		x.closed = append(x.closed, closedConn{key: k, at: ev.BootNS})
	}
}

// connStart reports whether an event the index keys a connection by is
// that connection's start: a connect or an accept, or a transition into
// one of the handshake's states or ESTABLISHED that the session saw —
// not an initial snapshot (decision #35), whose socket was open before
// the session began. No request on the connection completed before it.
func connStart(ev *schema.Event) bool {
	if ev.Event != schema.KindTCPState {
		return true
	}
	if ev.Args.SockSnapshot != nil || ev.Args.SockState == nil {
		return false
	}
	switch *ev.Args.SockState {
	case "SYN_SENT", "SYN_RECV", "NEW_SYN_RECV", "ESTABLISHED":
		return true
	}
	return false
}

// tcpEndsEvent reports whether an event of this kind with a conn_id and
// ends is a TCP socket's: tcp_state always, connect and accept for an inet
// socket (a unix one names no addresses, a datagram connect no conn_id).
func tcpEndsEvent(kind string) bool {
	return kind == schema.KindTCPState || kind == schema.KindConnect || kind == schema.KindAccept
}

// add indexes p under k's conn_id by every end it knows and remembers p
// as one of k's pairs.
func (x *connIndex) add(k connKey, p connPair) {
	if !p.local.IsValid() && !p.remote.IsValid() {
		return
	}
	if !slices.Contains(x.keys[k], p) {
		x.keys[k] = append(x.keys[k], p)
	}
	if p.local.IsValid() {
		addTo(x.byLocal, connEnd{p.pid, p.local}, k.conn)
	}
	if p.remote.IsValid() {
		addTo(x.byRemote, connEnd{p.pid, p.remote}, k.conn)
		if p.local.IsValid() {
			addTo(x.byPair, p, k.conn)
		}
	}
}

func addTo[K comparable](m map[K]connSet, k K, conn string) {
	set := m[k]
	if set == nil {
		set = connSet{}
		m[k] = set
	}
	set[conn] = struct{}{}
}

// lookup returns the conn_id of a request's ends: by both ends, else the
// remote, else the local one; "" when unknown or when several
// connections are known on that key.
func (x *connIndex) lookup(pid uint32, local, remote string) string {
	l, r := parseEnd(local), parseEnd(remote)
	switch {
	case l.IsValid() && r.IsValid():
		return only(x.byPair[connPair{pid, l, r}])
	case r.IsValid():
		return only(x.byRemote[connEnd{pid, r}])
	case l.IsValid():
		return only(x.byLocal[connEnd{pid, l}])
	}
	return ""
}

// only is the set's one connection, "" for none or several.
func only(set connSet) string {
	if len(set) != 1 {
		return ""
	}
	for c := range set {
		return c
	}
	return ""
}

// purge forgets the sockets closed more than retain before now under
// every pair they were indexed by, and their request counters and
// starts, and the threads idle for retain (pruneIO). Like the
// counters, the unit is the conn_id in one process: a same-JVM loopback
// connection's two ends are forgotten with the first close (a later
// event of the other end indexes it again until its own close).
func (x *connIndex) purge(now, retain uint64) {
	n := 0
	for ; n < len(x.closed) && x.closed[n].at+retain < now; n++ {
		k := x.closed[n].key
		for _, p := range x.keys[k] {
			removeFrom(x.byPair, p, k.conn)
			removeFrom(x.byLocal, connEnd{p.pid, p.local}, k.conn)
			removeFrom(x.byRemote, connEnd{p.pid, p.remote}, k.conn)
		}
		delete(x.keys, k)
		delete(x.born, k)
		delete(x.seq, connSeq{k.pid, k.conn, false})
		delete(x.seq, connSeq{k.pid, k.conn, true})
		for _, id := range x.idsOf[k] {
			x.forgetID(id)
		}
		delete(x.idsOf, k)
	}
	x.closed = slices.Delete(x.closed, 0, n)
	x.pruneIO(now, retain)
}

func removeFrom[K comparable](m map[K]connSet, k K, conn string) {
	if set := m[k]; set != nil {
		delete(set, conn)
		if len(set) == 0 {
			delete(m, k)
		}
	}
}

// eventEnd parses a socket event's address, unmapped; invalid if it does
// not parse.
func eventEnd(addr string, port uint16) netip.AddrPort {
	a, err := netip.ParseAddr(addr)
	if err != nil {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(a.Unmap(), port)
}

// parseEnd parses the agent's "ip:port" ("[ip]:port"); invalid when empty
// or malformed.
func parseEnd(s string) netip.AddrPort {
	ap, err := netip.ParseAddrPort(s)
	if err != nil {
		return netip.AddrPort{}
	}
	return netip.AddrPortFrom(ap.Addr().Unmap(), ap.Port())
}

// addHTTP queues an HTTP record by its time; records arrive in nearly
// time order, so the insertion point is searched from the back.
func (j *JavaJoin) addHTTP(v *jvm, r agentspool.HTTP) {
	j.queue(pendingHTTP{boot: j.boot(r.ExitMono), v: v, rec: r})
}

// queue inserts a pending agent event by its time, and counts it for its
// ring (jvm.queued).
func (j *JavaJoin) queue(p pendingHTTP) {
	p.v.queued++
	i := len(j.https)
	for i > 0 && j.https[i-1].boot > p.boot {
		i--
	}
	j.https = slices.Insert(j.https, i, p)
}

// httpDue reports whether the next HTTP record goes out before held
// event ev (nil: none held): it completed earlier, or ev is the trace's
// end, which stays last.
func (j *JavaJoin) httpDue(ev *schema.Event) bool {
	if len(j.https) == 0 {
		return false
	}
	return ev == nil || ev.Event == schema.KindEnd || j.https[0].boot < ev.BootNS+ev.LatencyNS
}

// httpReady reports whether the next HTTP record may go out now: every
// event that completed before it has arrived (one that completed Grace
// after it did), or Timeout passed beyond the correlator's longest hold
// (UpstreamHold). scanned is the clock, not the stream: behind a socket
// event waiting for an end on another host the stream arrives up to the
// hold late, and a record released by the clock alone would beat its
// connection's own connect or accept and find no connection (task 1f4).
func (j *JavaJoin) httpReady() bool {
	h := j.https[0]
	if j.scanned >= h.boot+j.cfg.UpstreamHold+j.cfg.Timeout {
		return true
	}
	// A java.net.http client request also waits for its JVM's watermark
	// to pass its stamp: then every sendAsync marker stamped before it
	// has been read (netHTTPNumbered). A ring handed over (Release) is read
	// no more, so no later watermark will come: it waits for none, as
	// pending does not for the JVM's syscall events.
	if h.dns == nil && h.rec.NetHTTP && !h.rec.Server && !h.v.released && h.v.watermark < h.rec.ExitMono {
		return false
	}
	return j.maxEnd >= h.boot+j.cfg.Grace
}

// popHTTP removes and returns the next queued record. It reslices the
// queue past its front instead of shifting the rest down: a shift made
// draining a backlog of n records cost n*n copies (task 1s4). The popped
// slot is cleared so it holds no JVM or record, and the space before the
// front is given back when queue's insert outgrows the capacity.
func (j *JavaJoin) popHTTP() pendingHTTP {
	h := j.https[0]
	j.https[0] = pendingHTTP{}
	j.https = j.https[1:]
	h.v.queued--
	return h
}

// emitHTTP sends the next queued record as an http (or dns) event, unless
// it completed before the session traced its process (skipOld). Records
// are judged here, in completion order, not when read: an earlier request
// still takes its ordinal before the session's own on its connection.
// A closed ring's last record takes its ring's counters with it
// (idsDone), after it was numbered.
func (j *JavaJoin) emitHTTP() error {
	h := j.popHTTP()
	err := j.emitRecord(h)
	j.idsDone(h.v)
	return err
}

// emitRecord sends, or skips, one record taken from the queue.
func (j *JavaJoin) emitRecord(h pendingHTTP) error {
	if j.beforeSession(h) {
		j.skipOld(h)
		return nil
	}
	if h.dns != nil {
		ev, err := j.dnsEvent(h)
		if err != nil {
			return err
		}
		return j.emit(&ev)
	}
	ev, err := j.httpEvent(h)
	if err != nil {
		return err
	}
	return j.emit(&ev)
}

// httpEvent builds the http event of one record: envelope from the JVM
// and the stream, the request redacted again by the tracer's own policy
// (the agent's is a copy; this one is the reference, decision #9), the
// connection and its ordinal, and the Java side from the record's stack
// with the OTEL span the request was recorded in.
func (j *JavaJoin) httpEvent(h pendingHTTP) (schema.Event, error) {
	v, r := h.v, h.rec
	ev := schema.Event{SchemaVersion: schema.Version, Project: j.project, HostID: j.hostID,
		BootNS: h.boot, WallNS: uint64(int64(h.boot) + j.wallOff), PID: v.pid,
		PIDInc: v.incarnation(), TID: uint32(r.KTID), Comm: v.comm, Event: schema.KindHTTP,
		FD: schema.NoFD, Attribution: schema.AttributionNone, Pod: j.podOf(v)}
	if h.auth != nil {
		return j.authEvent(h, ev)
	}
	ev.HTTP = &schema.HTTP{Method: r.Method, Scheme: r.Scheme, Host: r.Host,
		Path: j.policy.URL(r.Path), Status: uint16(min(r.Status, 999)), Version: r.Version,
		ReqHeaders: j.headers(r.ReqHeaders), RespHeaders: j.headers(r.RespHeaders),
		ReqBytes: bodySize(r.ReqBytes), RespBytes: bodySize(r.RespBytes)}
	j.span(&ev, r)
	// Held only with a span to hold: a request without its start has
	// none (schema HTTP.Held).
	ev.HTTP.Held = r.Held && ev.LatencyNS > 0
	if ev.HTTP.Method == "" {
		ev.HTTP.Method = "?" // a library that lost its method still made a request
	}
	ev.ConnID = j.conns.lookup(v.pid, r.Local, r.Remote)
	if ev.ConnID == "" && ev.HTTP.Held && platform(v, r) {
		// Behind a proxy the record names the listener's end only
		// (task 7j4): the thread's own socket I/O inside the span
		// tells which of its connections was this request's.
		ev.ConnID = j.conns.byThread(v.pid, ev.TID, ev.BootNS, ev.BootNS+ev.LatencyNS,
			r.Local, r.Remote)
	}
	ev.HTTP.ReqSeq = j.reqSeq(v, ev.ConnID, r)
	j.stats.HTTP++
	if ev.ConnID == "" {
		j.stats.HTTPNoConn++
	}
	stack, err := j.stack(v, r.StackID)
	if err != nil || stack == nil {
		return ev, err
	}
	ev.Attribution, ev.Java = schema.AttributionJava, j.httpJava(v, r, ev.TID, stack)
	ev.Otel = otelOf(r.Otel) // with java only: the schema ties otel to it
	return ev, nil
}

// httpJava is an http event's Java side, named as setJava names a
// syscall's: a platform thread by its name; a virtual thread's request
// flagged carrier and named after the carrier its tid is — the carrier
// runs other virtual threads inside the request's span, so a view must
// not pin their work on it (task mb4 review); a thread whose THREAD
// record never came gets no name, which says just that.
func (j *JavaJoin) httpJava(v *jvm, r agentspool.HTTP, tid uint32, stack []uint64) *schema.Java {
	java := &schema.Java{Stack: stack}
	switch th, ok := v.threads[r.ThreadID]; {
	case ok && th.Virtual:
		java.Carrier, java.Thread = true, v.names[int32(tid)]
	case ok:
		java.Thread = v.nameAt(th, r.ExitMono)
	}
	return java
}

// platform reports whether a record's thread is a known platform thread:
// a virtual one's tid is its carrier, which runs others inside the span.
func platform(v *jvm, r agentspool.HTTP) bool {
	th, ok := v.threads[r.ThreadID]
	return ok && !th.Virtual
}

// span gives an http event the envelope's syscall shape when the record
// knows the request's start (task wd4): boot_ns is the start, latency_ns
// the time to completion, so boot_ns + latency_ns is still the stamp the
// event is ordered by. Without a start the event keeps its completion as
// boot_ns and a zero latency.
func (j *JavaJoin) span(ev *schema.Event, r agentspool.HTTP) {
	if r.StartMono == 0 || r.StartMono > r.ExitMono {
		return
	}
	ev.LatencyNS = r.ExitMono - r.StartMono
	ev.BootNS -= ev.LatencyNS
	ev.WallNS -= ev.LatencyNS
}

// bodySize is a record's body size for the event: nil (absent) when the
// library did not know it (-1).
func bodySize(n int64) *uint64 {
	if n < 0 {
		return nil
	}
	v := uint64(n)
	return &v
}

// reqSeq numbers a request on its connection, as its end (client or
// server) saw it; 0 (absent) when it cannot be numbered soundly: no
// connection, HTTP/2, a ring that may lack the connection's earlier
// requests (whole), a JVM that lost an HTTP record (dropped, abandoned
// or undecodable — any of them, the reader cannot tell the type of the
// last two), or a connection on which a request took several exchanges
// (that request and every later one: the ends' counts no longer agree).
func (j *JavaJoin) reqSeq(v *jvm, conn string, r agentspool.HTTP) uint32 {
	if r.ConnID != 0 && v.complete {
		return j.idSeq(v, conn, r) // by the connection's id, open before the session or not
	}
	if conn == "" || strings.HasPrefix(r.Version, "HTTP/2") || !j.whole(v, conn) ||
		httpLost(v.ring.Losses()) || !netHTTPNumbered(v, r) {
		return 0
	}
	k := connSeq{v.pid, conn, r.Server}
	// An unordered record (a sendAsync completion, stamped after the
	// app's callbacks) used one request of the connection at a place in
	// its order the stamp cannot tell: no ordinal, and none after it.
	if j.conns.seq[k] == seqStopped || r.Exchanges > 1 || r.Unordered {
		j.conns.seq[k] = seqStopped
		return 0
	}
	j.conns.seq[k]++
	return j.conns.seq[k]
}

// whole reports whether v's ring holds every request connection conn
// carried in v's process (task 0s4, decisions.md #62): the session saw
// the connection start, and at or after v.wholeFrom — once the agent
// had its ring, and once this session had taken a ring that another
// reader had read. An end counts from its ring's first record, so one
// whose ring began later than the connection's would number its
// requests below the other end's and pair the wrong ones. A connection
// already open when the session began has no known start: neither end
// numbers it by this rule, also when the agent was loaded at the JVM's
// start (Header.AtStart): its requests from before the session could be
// matched to it only by its ends, which an earlier connection on a
// reused port shares. A request whose record carries the agent's
// connection id is numbered by it instead (reqSeq, task 9u4, decisions.md
// #70); this rule is what the others — an agent of ring version 8, a
// library with no connection object, a ring read before or loaded late —
// keep.
func (j *JavaJoin) whole(v *jvm, conn string) bool {
	born, ok := j.conns.born[connKey{v.pid, conn}]
	return ok && born >= v.wholeFrom
}

// netHTTPNumbered reports whether a request may be numbered as far as
// sendAsync is concerned (task wd4 review round 2). An async request's
// HTTP/1.1 connection goes back to the pool once its body is read, while
// its record waits for the agent's completion, which runs after the
// app's callbacks: another request on that connection can complete and
// be recorded first and would take the async one's ordinal. So once a
// JVM issued any sendAsync (its marker, written at the call before the
// request can reach a connection), none of its java.net.http client
// requests completing after it is numbered — conservatively, on every
// connection. The marker is under the watermark promise: only a
// watermark past the request's stamp proves no earlier marker is still
// unread; without one (released by the timeout) the request is not
// numbered either. Server ends and HttpURLConnection are unaffected.
func netHTTPNumbered(v *jvm, r agentspool.HTTP) bool {
	if r.Server || !r.NetHTTP {
		return true
	}
	if v.watermark < r.ExitMono {
		return false
	}
	return v.asyncFrom == 0 || r.ExitMono < v.asyncFrom
}

// httpLost reports whether a ring may have lost an HTTP record this
// session reads among (Ring.Losses: since the ring was last read empty,
// decision #60).
func httpLost(l agentspool.Losses) bool {
	return l.DroppedHTTP+l.Abandoned+l.Malformed > 0
}

// headers re-applies the tracer's header policy to "name: value" lines;
// the policy also masks a URL header's relative reference
// ("location: /next?token=x", redact.Policy.URLHeaders).
func (j *JavaJoin) headers(hs []string) []string {
	if len(hs) == 0 {
		return nil
	}
	out := make([]string, len(hs))
	for i, h := range hs {
		name, value, ok := strings.Cut(h, ": ")
		if !ok {
			out[i] = j.policy.Text(h)
			continue
		}
		out[i] = name + ": " + j.policy.Header(name, value)
	}
	return out
}

// podOf is the pod object of a JVM's http or dns event (task sh4): its
// last joined event's, which names its container, or before it had one
// the pod alone, as a host-level event of the stream carried it. nil
// outside a pod.
func (j *JavaJoin) podOf(v *jvm) *schema.Pod {
	if v.pod != nil {
		return v.pod
	}
	return j.hostPod
}

// seen takes what the http events borrow from the stream as ev passes:
// the envelope's project, host, pod and clock offset, the latest completion
// time, the socket ends of a socket event and its thread's call on its
// connection.
func (j *JavaJoin) seen(ev *schema.Event) {
	j.project, j.hostID = ev.Project, ev.HostID
	if ev.PID == 0 {
		j.hostPod = ev.Pod // the pod alone (task sh4): the session header's
	}
	if ev.WallNS != 0 {
		j.wallOff = int64(ev.WallNS) - int64(ev.BootNS)
	}
	j.maxEnd = max(j.maxEnd, ev.BootNS+ev.LatencyNS)
	j.conns.observe(ev)
	if j.jvms[ev.PID] != nil {
		j.conns.noteIO(ev) // only a JVM's records are joined by it
	}
}
