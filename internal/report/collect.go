package report

import (
	"cmp"
	"net/netip"
	"slices"
	"strconv"

	"git.buetow.org/iormesh/internal/langs"
	"git.buetow.org/iormesh/internal/normalize"
	"git.buetow.org/iormesh/internal/schema"
)

// maxTracked caps the entries the collector keeps while reading —
// processes, files, open fds, connections, threads, methods, requests
// together — the same bound as query's filter state: a hostile trace
// cannot grow the build's memory through the rollup. An open fd number, a
// copy's too, counts once and only while it is open: its close returns
// the entry (fdEvent), so the cap bounds the state held at once, never
// the number of opens a long trace makes. Past it, events that would need
// a new entry are counted in Report.Untracked.
const maxTracked = 1 << 20

// scripts are the languages an interpreter written in C runs.
var scripts = []string{langs.Python, langs.Ruby, langs.Bash}

// Open flags and fcntl commands as Linux defines them: the trace is
// Linux's whatever machine builds the rollup (iormeshctl also runs on
// macOS).
const (
	oAccMode = 0o3
	oRDOnly  = 0o0
	oCloexec = 0o2000000

	fDupFD        = 0
	fDupFDCloexec = 1030
)

// Source names the session an event came from: its store directories,
// FQDN and the federate session key that scopes its method ids.
type Source struct {
	Project, Host, FQDN, Session string
}

// Collector accumulates the rollup from the events a build merges.
// Not safe for concurrent use.
type Collector struct {
	// methods holds each session's method table by id, keyed by
	// Source.Session.
	methods map[string]map[uint64]schema.Method
	// code holds what each session's native stacks say, by stack id.
	code  map[string]map[uint32]Code
	procs map[procKey]*procAcc
	// limit is maxTracked; tests lower it to reach the cap.
	limit     int
	stacks    int                  // distinct call stacks followed (stacks.go)
	frames    map[methodKey]*Frame // the Java ones' frames
	tracked   int
	untracked uint64
}

// procKey names a process incarnation on one host (host id).
type procKey struct {
	host string
	pid  uint32
	inc  uint64
}

// fdKey names one fd instance of a process.
type fdKey struct {
	fd  int32
	gen uint32
}

// procAcc is one process so far; the maps are indexes into the
// first-seen-ordered slices.
type procAcc struct {
	p       Process
	hostID  string
	files   []*fileAcc
	fileIdx map[string]int
	// fds is the open fd numbers that name a file (collect_fd.go).
	fds   map[int32]*fdAcc
	conns []*connAcc
	// ends lists, per host-local conn id, the indexes of the process's
	// ends of it: one process may hold both (a JVM calling its own server
	// over loopback, a pipe within one process), and each end is an entry
	// of its own.
	ends    map[string][]int
	threads []*threadAcc
	thrIdx  map[uint32]int
	methods map[string]*MethodStat
	// stacks are the distinct call stacks; moreStacks counts the events
	// of those past the caps.
	stacks     map[stackKey]*stackAcc
	moreStacks uint64
}

// fileAcc is one file of a process while the collector reads; changed
// records that a file-system change on it succeeded (fileRank).
type fileAcc struct {
	File
	ops, methods map[string]bool
	changed      bool
}

// connAcc is one end of a connection: the conn id and the fd instance
// that holds it (fd -1 until an event with an fd names it).
type connAcc struct {
	local        string // the host-local conn id
	fd           fdKey
	role         string
	addrL, addrR string
	sent, recv   uint64
	requests     []Request
	moreRequests int
}

type threadAcc struct {
	Thread
	calls []callAcc
}

// callAcc is a request on a thread's line before the connection's role
// and merged id are known.
type callAcc struct {
	end                  *connAcc
	method, scheme, path string
	status               uint16
	carrier              bool // a virtual thread's request (java.carrier)
}

// NewCollector returns an empty collector; methods are the sessions'
// method tables (keyed by Source.Session), nil without Java.
func NewCollector(methods map[string]map[uint64]schema.Method) *Collector {
	return &Collector{methods: methods, procs: map[procKey]*procAcc{}, limit: maxTracked,
		frames: map[methodKey]*Frame{}}
}

// Code is what the rollup takes from a native stack (schema.Stack, decision
// #91): the program's language and its own innermost frame, "function(file:
// line)", "" when every frame is the language's.
type Code struct {
	Lang, Cause string
	// Frames is the whole stack, innermost first.
	Frames []*Frame
}

// WithCode names the I/O of programs other than Java from their stacks,
// keyed by Source.Session and stack id, and returns c.
func (c *Collector) WithCode(code map[string]map[uint32]Code) *Collector {
	c.code = code
	return c
}

// Add folds one event of src into the rollup. It keeps no reference to
// ev. Host-level records (pid 0: loss, session, end) belong to no
// process; the view model reports them. An event some part of which
// found no room under the cap counts once in untracked.
func (c *Collector) Add(src Source, ev *schema.Event) {
	if !c.add(src, ev) {
		c.untracked++
	}
}

// add is Add, false when the cap left part of ev untracked.
func (c *Collector) add(src Source, ev *schema.Event) bool {
	if ev.PID == 0 {
		return true
	}
	p := c.proc(src, ev)
	if p == nil {
		return false
	}
	p.p.Events++
	if ev.Comm != "" {
		p.p.Comm = ev.Comm
	}
	// The tracer reads a process's container once and its children
	// inherit it, so every event of the process carries the same id.
	if ev.Pod != nil && ev.Pod.ContainerID != "" {
		p.p.ContainerID = ev.Pod.ContainerID
	}
	method := ""
	if ev.Attribution == schema.AttributionJava && ev.Java != nil {
		p.p.JavaEvents++
		method = normalize.CausingMethod(*ev, c.methods[src.Session])
	} else if ev.StackID != nil {
		if code, ok := c.code[src.Session][*ev.StackID]; ok {
			p.p.CodeEvents++
			// The last one counts, but C does not follow a script: an
			// interpreter's calls before and after it runs are C code.
			if !(code.Lang == langs.C && slices.Contains(scripts, p.p.Language)) {
				p.p.Language = cmp.Or(code.Lang, p.p.Language)
			}
			method = code.Cause
		}
	}
	c.stack(p, src, ev)
	// Sampled sums hold many threads' calls and name none (decision #86).
	ok := ev.Args.Unsampled != nil || c.thread(p, ev)
	ok = c.method(p, method, ev.StreamBytes()) && ok
	switch ev.Event {
	case schema.KindExec:
		p.p.Language = "" // another program
		p.p.Argv = append([]string(nil), ev.Args.Argv...)
	case schema.KindAttach:
		if ev.Args.Pattern != nil {
			p.p.App = *ev.Args.Pattern
		}
		// A process already running at attach has no exec: its attach
		// carries the argv /proc showed then (task nh4). It comes before
		// any exec of the process, which replaces it.
		if len(ev.Args.Argv) > 0 {
			p.p.Argv = append([]string(nil), ev.Args.Argv...)
		}
	}
	if ev.ConnID != "" {
		ok = c.conn(p, ev) && ok
	}
	return c.file(p, ev, method) && ok
}

// take reserves one tracked entry, false once the cap is reached.
func (c *Collector) take() bool {
	if c.tracked >= c.limit {
		return false
	}
	c.tracked++
	return true
}

// proc finds or starts ev's process; nil past the cap.
func (c *Collector) proc(src Source, ev *schema.Event) *procAcc {
	k := procKey{ev.HostID, ev.PID, ev.PIDInc}
	if p, ok := c.procs[k]; ok {
		return p
	}
	if !c.take() {
		return nil
	}
	p := &procAcc{hostID: ev.HostID, fileIdx: map[string]int{}, fds: map[int32]*fdAcc{},
		ends: map[string][]int{}, thrIdx: map[uint32]int{}, methods: map[string]*MethodStat{}}
	p.p = Process{ID: schema.ProcessNodeID(ev.HostID, ev.PID, ev.PIDInc), Project: src.Project,
		Host: src.Host, FQDN: src.FQDN, PID: ev.PID, Incarnation: ev.PIDInc}
	c.procs[k] = p
	return p
}

// thread counts ev on its thread and names the thread after the first
// Java thread name it carries. Its bytes are the bytes the thread moved
// through files and streams (Event.StreamBytes): a MSG_PEEK receive adds
// none, so a peek-then-read counts once, as on the connection (task
// cl4).
func (c *Collector) thread(p *procAcc, ev *schema.Event) bool {
	i, ok := p.thrIdx[ev.TID]
	if !ok {
		if !c.take() {
			return false
		}
		i = len(p.threads)
		p.thrIdx[ev.TID] = i
		p.threads = append(p.threads, &threadAcc{Thread: Thread{TID: ev.TID}})
	}
	t := p.threads[i]
	t.Events++
	t.Bytes += ev.StreamBytes()
	if ev.Java != nil && ev.Java.Carrier {
		t.Carried++
	}
	if t.Name == "" && ev.Java != nil && ev.Java.Thread != "" {
		t.Name = ev.Java.Thread
	}
	return true
}

// method counts an event on its causing method ("" for none); bytes is
// the event's StreamBytes, so a peek adds the event but no bytes (task
// cl4).
func (c *Collector) method(p *procAcc, method string, bytes uint64) bool {
	if method == "" {
		return true
	}
	m, ok := p.methods[method]
	if !ok {
		if !c.take() {
			return false
		}
		m = &MethodStat{Method: method}
		p.methods[method] = m
	}
	m.Events++
	m.Bytes += bytes
	return true
}

// addrPort formats an address and port as the event carried them: ""
// without a port or with port 0 (a connect's local end before the
// kernel bound it: a later record of the connection names the real
// one), ":PORT" without an address.
func addrPort(addr *string, port *uint16) string {
	if port == nil || *port == 0 {
		return ""
	}
	if addr == nil {
		return ":" + strconv.Itoa(int(*port))
	}
	if a, err := netip.ParseAddr(*addr); err == nil {
		return netip.AddrPortFrom(a, *port).String()
	}
	return *addr + ":" + strconv.Itoa(int(*port))
}
