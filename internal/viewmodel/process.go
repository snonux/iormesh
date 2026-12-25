package viewmodel

import (
	"strconv"

	"git.buetow.org/iormesh/internal/report"
)

// Processes (V2, docs/visualization.md screen 4 "Process"): per host,
// each traced process incarnation with its threads, files and sockets.
// They are projected from the run's rollup (internal/report), which
// build already collects on the merge's read — no reading of the trace
// of their own, and the same counts `show report` prints. The model
// keeps a compact copy (what a screen lists; the rollup's per-request
// and per-method detail stays in report.json) so the three surfaces
// render it from the model alone, and adds what only the model knows:
// the name the process carries on the conversations' lifelines.
//
// A kernel thread that carried virtual threads keeps their I/O apart:
// Carried and CarriedCalls count it, so a surface never shows it as the
// carrier's own work (report.Thread.Carried).

// Process is one traced process incarnation.
type Process struct {
	// ID is the merged graph's process node id.
	ID      string `json:"id"`
	Project string `json:"project"`
	// Host is the store's host directory, FQDN the session's.
	Host        string `json:"host"`
	FQDN        string `json:"fqdn"`
	PID         uint32 `json:"pid"`
	Incarnation uint64 `json:"pid_incarnation"`
	// Incarnations counts the listed incarnations of the pid on this
	// project's host: more than one is a restart or a reused pid.
	Incarnations int    `json:"incarnations"`
	Comm         string `json:"comm"`
	App          string `json:"app"`
	// ContainerID is the 64-hex runtime id of the container it ran in,
	// from its events' pod.container_id (an in-pod tracer's sibling
	// container, task sh4); "" outside a pod and for the tracer's own.
	// Container is that container's name from the pod's container map
	// (task jk4: containers.json, collected with the pod's segments);
	// "" when the map does not name it — a session collected before the
	// map — and the surfaces then show the id. Both are absent from the
	// JSON when empty.
	ContainerID string `json:"container_id,omitempty"`
	Container   string `json:"container,omitempty"`
	// Service is its name on the conversations' lifelines: its
	// program's name, else the app, else the comm (namer.process).
	Service    string   `json:"service"`
	Serves     []string `json:"serves"`
	Events     uint64   `json:"events"`
	JavaEvents uint64   `json:"java_events"`
	// Language and CodeEvents are the rollup's: what the program is
	// written in, and its events with a stack of that language (iormesh
	// run -native-stacks, decision #91).
	Language    string       `json:"language,omitempty"`
	CodeEvents  uint64       `json:"code_events,omitempty"`
	Threads     []ProcThread `json:"threads"`
	MoreThreads int          `json:"more_threads"`
	Files       []ProcFile   `json:"files"`
	MoreFiles   int          `json:"more_files"`
	Sockets     []ProcSocket `json:"sockets"`
	MoreSockets int          `json:"more_sockets"`
	// Code is what in the program did most of its I/O: Java methods, or
	// functions at a line.
	Code     []ProcCode `json:"code,omitempty"`
	MoreCode int        `json:"more_code,omitempty"`
	// Calls is the call tree its events were made from (code.go), and
	// MoreStacks how many of its distinct call stacks are not in it.
	// UnlistedStackEvents were made from stacks too many to tell apart.
	Calls               []Call `json:"calls,omitempty"`
	MoreStacks          int    `json:"more_stacks,omitempty"`
	UnlistedStackEvents uint64 `json:"unlisted_stack_events,omitempty"`
}

// ProcThread is one kernel thread of a process, in first-seen order.
type ProcThread struct {
	// Name is the Java thread name, else "tid N".
	Name   string `json:"name"`
	TID    uint32 `json:"tid"`
	Events uint64 `json:"events"`
	Bytes  uint64 `json:"bytes"`
	// Carried counts the events among Events that were virtual threads'
	// I/O it carried; CarriedCalls the virtual threads' requests among
	// the rollup's listed calls (report.MaxCalls), not among those cut.
	Carried      uint64 `json:"carried"`
	Calls        int    `json:"calls"`
	CarriedCalls int    `json:"carried_calls"`
}

// ProcFile is one path the process opened or changed.
type ProcFile struct {
	Path       string   `json:"path"`
	ReadBytes  uint64   `json:"read_bytes"`
	WriteBytes uint64   `json:"write_bytes"`
	Ops        []string `json:"ops"`
	MoreOps    int      `json:"more_ops"`
	// By names the first methods or functions that worked on the file.
	By []string `json:"by,omitempty"`
}

// ProcCode is one method or function and the events and bytes it caused.
type ProcCode struct {
	Name   string `json:"name"`
	Events uint64 `json:"events"`
	Bytes  uint64 `json:"bytes"`
}

// ProcSocket is one connection end of the process.
type ProcSocket struct {
	// ID is the merged conn id (`iormeshctl query -conn`).
	ID string `json:"id"`
	// FD is the descriptor holding this end (-1 unknown): a process may
	// hold both ends of one connection or pipe (report.Conn.FD).
	FD        int32    `json:"fd"`
	Role      string   `json:"role"`
	Local     string   `json:"local"`
	Remote    string   `json:"remote"`
	Service   string   `json:"service"`
	PeerState string   `json:"peer_state"`
	Peers     []string `json:"peers"`
	SentBytes uint64   `json:"sent_bytes"`
	RecvBytes uint64   `json:"recv_bytes"`
	Requests  int      `json:"requests"`
}

// processes projects the rollup's processes, in its order (project,
// host, pid, incarnation), naming each one's container from its host
// directory's container map (containers, by host directory).
func processes(r *report.Report, n namer, containers map[string]map[string]string) ([]Process, int) {
	out := []Process{}
	if r == nil {
		return out, 0
	}
	// One pid's incarnations: the same project's host directory and pid
	// (another project's host directory may be another machine).
	incs := map[[3]string]int{}
	for _, p := range r.Processes {
		incs[[3]string{p.Project, p.Host, itoa(p.PID)}]++
	}
	for _, p := range r.Processes {
		key := [3]string{p.Project, p.Host, itoa(p.PID)}
		out = append(out, Process{ID: p.ID, Project: p.Project, Host: p.Host, FQDN: p.FQDN, PID: p.PID,
			Incarnation: p.Incarnation, Incarnations: incs[key], Comm: p.Comm,
			App: p.App, ContainerID: p.ContainerID, Container: containerName(containers, p.Host, p.ContainerID),
			Service: n.processID(p.Project, p.ID, p.PID), Serves: nonNil(p.Serves), Events: p.Events,
			JavaEvents: p.JavaEvents, Threads: procThreads(p.Threads), MoreThreads: p.MoreThreads,
			Files: procFiles(p.Files), MoreFiles: p.MoreFiles, Sockets: procSockets(p.Conns),
			MoreSockets: p.MoreConns, Language: p.Language, CodeEvents: p.CodeEvents,
			Code: procCode(p.Methods), MoreCode: p.MoreMethods})
	}
	return out, r.MoreProcesses
}

// containerName is container id's name in host's container map; "" for
// no id, or one the map does not name (a session collected before the
// map, task jk4). Only the process's own host directory's map counts:
// another pod's map cannot name it.
func containerName(containers map[string]map[string]string, host, id string) string {
	if id == "" {
		return ""
	}
	return containers[host][id]
}

// procThreads projects a process's threads.
func procThreads(ts []report.Thread) []ProcThread {
	out := make([]ProcThread, 0, len(ts))
	for _, t := range ts {
		pt := ProcThread{Name: t.Name, TID: t.TID, Events: t.Events, Bytes: t.Bytes, Carried: t.Carried,
			Calls: len(t.Calls) + t.MoreCalls}
		for _, c := range t.Calls {
			pt.CarriedCalls += btoi(c.Carrier)
		}
		out = append(out, pt)
	}
	return out
}

// procFiles projects a process's files.
func procFiles(fs []report.File) []ProcFile {
	out := make([]ProcFile, 0, len(fs))
	for _, f := range fs {
		out = append(out, ProcFile{Path: f.Path, ReadBytes: f.ReadBytes, WriteBytes: f.WriteBytes,
			Ops: nonNil(f.Ops), MoreOps: f.MoreOps, By: f.Methods})
	}
	return out
}

// procCode projects the methods and functions behind a process's I/O.
func procCode(ms []report.MethodStat) []ProcCode {
	out := make([]ProcCode, 0, len(ms))
	for _, m := range ms {
		out = append(out, ProcCode{Name: m.Method, Events: m.Events, Bytes: m.Bytes})
	}
	return out
}

// procSockets projects a process's connection ends.
func procSockets(cs []report.Conn) []ProcSocket {
	out := make([]ProcSocket, 0, len(cs))
	for _, c := range cs {
		out = append(out, ProcSocket{ID: c.ID, FD: c.FD, Role: c.Role, Local: c.Local, Remote: c.Remote,
			Service: c.Service, PeerState: c.PeerState, Peers: nonNil(c.Peers), SentBytes: c.SentBytes,
			RecvBytes: c.RecvBytes, Requests: len(c.Requests) + c.MoreRequests})
	}
	return out
}

// nonNil turns a nil slice into an empty one, so the JSON says [].
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func itoa(v uint32) string { return strconv.FormatUint(uint64(v), 10) }
