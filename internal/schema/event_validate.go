package schema

import "fmt"

// Validate checks the envelope's invariants — the ones every consumer
// (normalizer, golden check, merge, LLM) relies on without rechecking.
// It returns the first violation, wrapped in ErrInvalid. The receiver is
// a pointer, as for every Event method: the sink validates each event,
// and copying the envelope into each check cost more than the checks
// (decision #25's per-event budget, task wc4).
func (e *Event) Validate() error {
	if e.SchemaVersion != Version {
		return invalidf("schema_version %d, want %d", e.SchemaVersion, Version)
	}
	if e.Project == "" {
		return invalidf("empty project")
	}
	if e.HostID == "" {
		return invalidf("empty host_id")
	}
	if e.Seq == 0 {
		return invalidf("seq 0: sequence numbers start at 1")
	}
	if !KnownKind(e.Event) {
		return invalidf("unknown event kind %q", e.Event)
	}
	if err := e.validateFD(); err != nil {
		return err
	}
	if e.Err != "" && e.Ret >= 0 {
		return invalidf("err %q with non-negative ret %d", e.Err, e.Ret)
	}
	if err := e.validatePayloads(); err != nil {
		return err
	}
	if err := e.validateArgOwners(); err != nil {
		return err
	}
	if e.StackID != nil && *e.StackID == 0 {
		return invalidf("stack_id 0: stack table ids start at 1")
	}
	if err := e.validateIPCArgs(); err != nil {
		return err
	}
	return e.validateKindArgs()
}

// validateArgOwners checks the args that belong to one kind alone. The
// host-level ones first: a lost count on a read, say, would make "sum
// args.lost" over a trace lie.
func (e *Event) validateArgOwners() error {
	if (e.Args.Lost != nil || e.Args.DropReason != nil) && e.Event != KindDrop {
		return invalidf("args.lost or args.drop_reason on a %s event (drop only)", e.Event)
	}
	if e.Args.Program != nil && e.Event != KindDrop {
		return invalidf("args.program on a %s event (skipped_runs drop only)", e.Event)
	}
	if e.Args.EndReason != nil && e.Event != KindEnd {
		return invalidf("args.end_reason on a %s event (end only)", e.Event)
	}
	// argv is recorded through the redaction policy on exec events and on
	// the attach of a process already running when the trace took it on
	// (task nh4: it has no exec to carry it); one anywhere else came from
	// a producer that may have skipped the policy.
	if e.Args.Argv != nil && e.Event != KindExec && e.Event != KindAttach {
		return invalidf("args.argv on a %s event (exec or attach only)", e.Event)
	}
	return nil
}

// validatePayloads keeps the nested objects with their kind: the Java
// attribution with its flag, the http object on http events, the dns
// object on dns events, the session object on the session header — and
// the pod object (any kind) to an in-pod tracer's events (pod.go).
func (e *Event) validatePayloads() error {
	if err := e.validateAttribution(); err != nil {
		return err
	}
	if err := e.validateHTTP(); err != nil {
		return err
	}
	if err := e.validateOtel(); err != nil {
		return err
	}
	if (e.Event == KindAuth) != (e.Auth != nil) || e.Auth != nil && !e.Auth.Valid() {
		return invalidf("invalid auth payload on %s", e.Event)
	}
	if err := e.validateDNS(); err != nil {
		return err
	}
	if (e.Event == KindSession) != (e.Session != nil) {
		return invalidf("session object on a %s event (set exactly on session events)", e.Event)
	}
	return e.validatePod()
}

// KnownKind reports whether kind is part of schema v1: an M1
// kind, exec (M2 step 8), fork and attach (M4, task ze4), one of the M2
// file surface (kinds_file.go) or of
// M2 step 7's socket addresses and opt-in families (kinds_ipc.go), or
// M3's http (kinds_http.go) and dns (kinds_dns.go).
func KnownKind(kind string) bool {
	switch kind {
	case KindOpen, KindOpenat, KindOpenat2, KindRead, KindWrite,
		KindClose, KindConnect, KindAccept, KindAccept4,
		KindTCPState, KindMarker, KindDrop, KindSession, KindEnd, KindExec,
		KindFork, KindAttach:
		return true
	}
	return fileKind(kind) || ipcKind(kind) || kind == KindHTTP || kind == KindDNS || kind == KindAuth
}

// validateFD enforces the fd conventions: NoFD is the only negative fd,
// and an absent fd has no generation to count.
func (e *Event) validateFD() error {
	if e.FD < NoFD {
		return invalidf("fd %d below %d", e.FD, NoFD)
	}
	if e.FD == NoFD && e.FDGen != 0 {
		return invalidf("fd_gen %d without an fd", e.FDGen)
	}
	return nil
}

// validateAttribution keeps the attribution flag and the Java payload in
// agreement, so "java" never points at an empty stack and "none" never
// hides one.
func (e *Event) validateAttribution() error {
	switch e.Attribution {
	case AttributionJava:
		if e.Java == nil || len(e.Java.Stack) == 0 {
			return invalidf("attribution java without a java stack")
		}
	case AttributionNone:
		if e.Java != nil {
			return invalidf("java payload with attribution none")
		}
	default:
		return invalidf("attribution %q, want %q or %q",
			e.Attribution, AttributionJava, AttributionNone)
	}
	return nil
}

// validateOtel keeps the otel object with its source and form: the ids
// come from the Java agent, so only with attribution java, and they are
// valid W3C ids — a consumer joins them to OTEL backends unchecked.
func (e *Event) validateOtel() error {
	if e.Otel == nil {
		return nil
	}
	if e.Attribution != AttributionJava {
		return invalidf("otel object with attribution %s (java only)", e.Attribution)
	}
	if !w3cID(e.Otel.TraceID, 32) {
		return invalidf("otel.trace_id %q: want 32 lowercase hex digits, not all zero", e.Otel.TraceID)
	}
	if !w3cID(e.Otel.SpanID, 16) {
		return invalidf("otel.span_id %q: want 16 lowercase hex digits, not all zero", e.Otel.SpanID)
	}
	return nil
}

// ValidTraceID reports whether s is an otel.trace_id Validate accepts:
// 32 lowercase hex digits, not all zero (query -otel-trace, task wh4).
func ValidTraceID(s string) bool {
	return w3cID(s, 32)
}

// w3cID reports whether s is a W3C trace-context id of n lowercase hex
// digits, not all zero (the invalid id).
func w3cID(s string, n int) bool {
	if len(s) != n {
		return false
	}
	zero := true
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
		zero = zero && c == '0'
	}
	return !zero
}

// validateKindArgs requires the arguments a kind cannot be read without:
// an open (creat is one) without its path, or a marker without its name,
// would make the correlator's and normalizer's joins silently miss.
func (e *Event) validateKindArgs() error {
	if err := e.validateTCPSeq(); err != nil {
		return err
	}
	if err := e.validateSockSnapshot(); err != nil {
		return err
	}
	if err := e.validateLifecycleArgs(); err != nil {
		return err
	}
	if err := e.validateStreamSeq(); err != nil {
		return err
	}
	if err := e.validateBytesPartial(); err != nil {
		return err
	}
	if err := e.validatePeek(); err != nil {
		return err
	}
	switch e.Event {
	case KindOpen, KindOpenat, KindOpenat2, KindCreat:
		if e.Args.Path == nil || *e.Args.Path == "" {
			return invalidf("%s without args.path", e.Event)
		}
	case KindMarker:
		if e.Args.Marker == nil || *e.Args.Marker == "" {
			return invalidf("marker without args.marker")
		}
	case KindTCPState:
		if e.Args.SockState == nil || *e.Args.SockState == "" {
			return invalidf("tcp_state without args.sock_state")
		}
	case KindSignal:
		if e.Args.Signal == nil || e.PID == 0 {
			return invalidf("signal without args.signal or a receiving pid")
		}
	default:
		return e.validateSyntheticArgs()
	}
	return nil
}

// validateDropReason checks a drop's reason against its pid. attach_gap
// and unattributed are one process's loss: without its pid nobody could
// tell whose records are missing. skipped_runs is the opposite: the
// kernel skipped the program before its target filter, so no process
// can be named and a pid would claim an attribution nobody made.
func validateDropReason(r *string, pid uint32) error {
	if r == nil {
		return nil
	}
	switch *r {
	case DropAttachGap, DropUnattributed:
		if pid == 0 {
			return invalidf("%s drop without a pid", *r)
		}
	case DropSkippedRuns:
		if pid != 0 {
			return invalidf("%s drop with pid %d (host-level only)", *r, pid)
		}
	default:
		return invalidf("drop reason %q, want %q, %q, %q or none", *r,
			DropAttachGap, DropUnattributed, DropSkippedRuns)
	}
	return nil
}

// validateDropProgram keeps args.program (task hs4) to what it means: the
// program a skipped_runs drop counts the skipped runs of. On another drop
// it would name a program that has nothing to do with the loss, and empty
// it names nothing.
func validateDropProgram(program, reason *string) error {
	if program == nil {
		return nil
	}
	if reason == nil || *reason != DropSkippedRuns {
		return invalidf("args.program on a drop that is not %s", DropSkippedRuns)
	}
	if *program == "" {
		return invalidf("empty args.program")
	}
	return nil
}

// validateSyntheticArgs checks the host-level kinds: a drop without its
// count, an end without a known reason or a header without the boot id
// would turn "the trace says how complete it is" into a guess.
func (e *Event) validateSyntheticArgs() error {
	switch e.Event {
	case KindDrop:
		if e.Args.Lost == nil || *e.Args.Lost == 0 {
			return invalidf("drop without a positive args.lost")
		}
		if err := validateDropReason(e.Args.DropReason, e.PID); err != nil {
			return err
		}
		if err := validateDropProgram(e.Args.Program, e.Args.DropReason); err != nil {
			return err
		}
	case KindEnd:
		if e.Args.EndReason == nil || !KnownEndReason(*e.Args.EndReason) {
			return invalidf("end without a known args.end_reason")
		}
	case KindSession:
		s := e.Session
		if s.BootID == "" || s.FQDN == "" || s.Kernel == "" || s.Arch == "" {
			return invalidf("session with an empty boot_id, fqdn, kernel or arch")
		}
		return validateFamilies(s.Families)
	}
	return nil
}

// validateFamilies keeps session.families (task gv4) to a list a reader
// can act on: every name set and none twice. Which names exist is the
// tracer's to say (internal/tracepoints), and a reader only asks for file.
func validateFamilies(families []string) error {
	seen := map[string]bool{}
	for _, f := range families {
		if f == "" || seen[f] {
			return invalidf("session with an empty or repeated family in families %q", families)
		}
		seen[f] = true
	}
	return nil
}

// KnownEndReason reports whether reason is one of the End* constants.
func KnownEndReason(reason string) bool {
	switch reason {
	case EndDuration, EndStop, EndTargetsExited, EndDiskLimit, EndError:
		return true
	}
	return false
}

// invalidf formats a validation failure wrapped in ErrInvalid.
// Brief names an event for an error about it: its kind, process, thread
// and fd. A writer that rejects an event drops it, so its error is the
// only trace of the record left to debug the producer with (task mf4).
func (e *Event) Brief() string {
	return fmt.Sprintf("%q pid %d tid %d fd %d fd_gen %d ret %d",
		e.Event, e.PID, e.TID, e.FD, e.FDGen, e.Ret)
}

func invalidf(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{ErrInvalid}, args...)...)
}

// validateIPCArgs keeps M2 step 7's args to their kinds: a second fd's
// generation names nothing without the fd, a second fd belongs to the kinds
// that have one (fd2Kind), and signal numbers or pids on
// other kinds would make "count the SIGTERMs" or "who signalled whom" lie.
func (e *Event) validateIPCArgs() error {
	a := e.Args
	if a.FD2Gen != nil && a.FD2 == nil {
		return invalidf("args.fd2_gen without args.fd2 on a %s event", e.Event)
	}
	if a.FD2 != nil && !fd2Kind(e.Event) {
		return invalidf("args.fd2 on a %s event", e.Event)
	}
	if (a.Signal != nil || a.TargetPID != nil) && !signalKind(e.Event) {
		return invalidf("args.signal or args.target_pid on a %s event", e.Event)
	}
	if a.SenderPID != nil && e.Event != KindSignal {
		return invalidf("args.sender_pid on a %s event (signal only)", e.Event)
	}
	if err := e.validateUnsampled(); err != nil {
		return err
	}
	return e.validateCount()
}

// validateCount keeps args.count (M2 step 11) to what it means: the calls
// of a folded read or write loop, at least two — a single call carries no
// count, so "count 1" and "absent" never both describe one call.
func (e *Event) validateCount() error {
	c := e.Args.Count
	if c == nil {
		return nil
	}
	if e.Event != KindRead && e.Event != KindWrite && e.Args.Unsampled == nil {
		return invalidf("args.count on a %s event (read, write and unsampled data calls only)", e.Event)
	}
	if *c < 2 {
		return invalidf("args.count %d, want ≥ 2 or none", *c)
	}
	return nil
}

// validateUnsampled keeps args.unsampled (decision #86) to what it means:
// the sums of data calls the sampling held back. They belong to no thread
// and to no instant of the stream.
func (e *Event) validateUnsampled() error {
	u := e.Args.Unsampled
	switch {
	case u == nil:
		return nil
	case !*u:
		return invalidf("args.unsampled false, want true or none")
	case !sampledKind(e.Event):
		return invalidf("args.unsampled on a %s event (data calls only)", e.Event)
	case e.TID != 0:
		return invalidf("args.unsampled with tid %d, want 0", e.TID)
	case e.Args.TCPSeq != nil:
		return invalidf("args.tcp_seq on an unsampled %s", e.Event)
	}
	return nil
}

// sampledKind reports whether the sampling may sum calls of kind
// (internal/generate, sampledCalls).
func sampledKind(kind string) bool {
	switch kind {
	case KindRead, KindWrite, KindReadv, KindWritev, KindPread64, KindPwrite64, KindPreadv, KindPwritev,
		KindPreadv2, KindPwritev2, KindSendto, KindRecvfrom, KindSendmsg, KindRecvmsg:
		return true
	}
	return false
}

// validateTCPSeq keeps the four tcp_sock fields (M4, decision #26) to
// tcp_state records and together: the merge rebuilds the ISN-pair join
// key from all four, so a partial set would rebuild a wrong key, and a
// key on another kind would claim a connection the record does not name.
func (e *Event) validateTCPSeq() error {
	a := e.Args
	set := 0
	for _, present := range []bool{a.SndUna != nil, a.RcvNxt != nil,
		a.BytesAcked != nil, a.BytesReceived != nil} {
		if present {
			set++
		}
	}
	switch {
	case set == 0:
		return nil
	case e.Event != KindTCPState:
		return invalidf("args.snd_una/rcv_nxt/bytes_acked/bytes_received on a %s event (tcp_state only)", e.Event)
	case set != 4:
		return invalidf("tcp_state with %d of the four tcp_sock fields, want all or none", set)
	}
	return nil
}

// validateSockSnapshot keeps args.sock_snapshot to tcp_state records and
// its known values. A final snapshot (task sf4) needs the four tcp_sock
// fields, which validateTCPSeq keeps to tcp_state: it exists for its
// counters alone, and a reader that skips it as no transition must find
// it marked on that kind only. An initial one (decision #35, task cm4)
// carries them when its state can rebuild the key — not one still in
// SYN_SENT, nor a torn read.
func (e *Event) validateSockSnapshot() error {
	s := e.Args.SockSnapshot
	switch {
	case s == nil:
		return nil
	case e.Event != KindTCPState:
		return invalidf("args.sock_snapshot on a %s event (tcp_state only)", e.Event)
	case *s == SockSnapshotInitialClient || *s == SockSnapshotInitialServer:
		return nil
	case *s != SockSnapshotFinal:
		return invalidf("args.sock_snapshot %q, want %q, %q or %q", *s, SockSnapshotFinal,
			SockSnapshotInitialClient, SockSnapshotInitialServer)
	case e.Args.BytesAcked == nil:
		return invalidf("args.sock_snapshot %q without the four tcp_sock fields", *s)
	}
	return nil
}

// InitialRole is the role an initial snapshot names (args.sock_snapshot
// initial_client or initial_server: a socket already open when the
// session started, decision #35) — "client" or "server" — and "" for any
// other event. It is role evidence like a connect or an accept: the merge,
// the report and the service database read it where those name none.
func (e *Event) InitialRole() string {
	if e.Event != KindTCPState || e.Args.SockSnapshot == nil {
		return ""
	}
	switch *e.Args.SockSnapshot {
	case SockSnapshotInitialClient:
		return "client"
	case SockSnapshotInitialServer:
		return "server"
	}
	return ""
}

// validateStreamSeq keeps args.tcp_seq (M4, task gb4) to the records
// whose instants the merge's clock bounds read: one call that moved
// bytes on a stream. On a folded record boot_ns is the first call's
// enter and latency_ns a sum, so no instant there belongs to the call
// that moved a given byte; without bytes there is no range to match, and
// without a conn_id no connection to match it on.
func (e *Event) validateStreamSeq() error {
	if e.Args.TCPSeq == nil {
		return nil
	}
	switch {
	case !IsStreamSend(e.Event) && !IsStreamReceive(e.Event):
		return invalidf("args.tcp_seq on a %s event (socket data kinds only)", e.Event)
	case e.Args.Count != nil:
		return invalidf("args.tcp_seq on a folded %s (count %d)", e.Event, *e.Args.Count)
	case e.Bytes == 0:
		return invalidf("args.tcp_seq on a %s that moved no bytes", e.Event)
	case e.ConnID == "":
		// A sequence range on no connection can be matched to no peer.
		return invalidf("args.tcp_seq on a %s without conn_id", e.Event)
	}
	return nil
}

// IsStreamSend reports whether kind queues bytes on a socket stream: the
// send side of a message the merge matches by args.tcp_seq. sendmsg and
// sendmmsg joined in task oh4; a sendmmsg's bytes are its messages' sum.
func IsStreamSend(kind string) bool {
	switch kind {
	case KindWrite, KindWritev, KindSendto, KindSendfile64, KindSendmsg, KindSendmmsg:
		return true
	}
	return false
}

// IsStreamReceive reports whether kind returns bytes from a socket
// stream: the receive side of a message the merge matches. recvmsg and
// recvmmsg joined in task oh4.
func IsStreamReceive(kind string) bool {
	switch kind {
	case KindRead, KindReadv, KindRecvfrom, KindRecvmsg, KindRecvmmsg:
		return true
	}
	return false
}

// validateBytesPartial keeps args.bytes_partial (task oh4) to what it
// means: the tracer could not sum every message of a sendmmsg or
// recvmmsg, so bytes is a lower bound. Only those two kinds sum, and
// only true is ever written: "false" and "absent" must not both describe
// a complete sum. A partial sum names no exact range, so no tcp_seq.
func (e *Event) validateBytesPartial() error {
	p := e.Args.BytesPartial
	switch {
	case p == nil:
		return nil
	case !IsMmsg(e.Event):
		return invalidf("args.bytes_partial on a %s event (sendmmsg and recvmmsg only)", e.Event)
	case !*p:
		return invalidf("args.bytes_partial false, want true or none")
	case e.Args.TCPSeq != nil:
		return invalidf("args.tcp_seq on a %s whose bytes are partial", e.Event)
	}
	return nil
}

// validatePeek keeps args.peek (task ok4) to what it means: a receive
// called with MSG_PEEK, which copied bytes without consuming them. Only
// the receive calls that take flags can peek, and only true is ever
// written. A peek moved no stream bytes, so it has no tcp_seq.
func (e *Event) validatePeek() error {
	p := e.Args.Peek
	switch {
	case p == nil:
		return nil
	case !IsPeekable(e.Event):
		return invalidf("args.peek on a %s event (recvfrom, recvmsg and recvmmsg only)", e.Event)
	case !*p:
		return invalidf("args.peek false, want true or none")
	case e.Args.TCPSeq != nil:
		return invalidf("args.tcp_seq on a %s that peeked", e.Event)
	}
	return nil
}

// IsPeekable reports whether kind is a receive whose flags argument can
// carry MSG_PEEK: recvfrom, recvmsg and recvmmsg.
func IsPeekable(kind string) bool {
	switch kind {
	case KindRecvfrom, KindRecvmsg, KindRecvmmsg:
		return true
	}
	return false
}

// StreamBytes is what ev adds to its direction's stream byte sums - the
// merge's (internal/federate) and the report's, whose per-connection,
// per-thread and per-method bytes all use it (task cl4): its bytes, or 0
// for a receive that peeked (args.peek, task ok4), whose bytes stay
// queued for the receive that consumes and counts them.
func (e *Event) StreamBytes() uint64 {
	if e.Args.Peek != nil {
		return 0
	}
	return e.Bytes
}
