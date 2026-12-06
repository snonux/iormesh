package cli

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"time"

	"git.buetow.org/iormesh/internal/bpf"
	"git.buetow.org/iormesh/internal/correlate"
	"git.buetow.org/iormesh/internal/target"
	"git.buetow.org/iormesh/internal/types"
)

// followLocalDefault is -follow-local's default: on (decision #45, task
// xq4), since the claims between sessions (#55) are built and the
// hand-written-container limit is closed. optionalBool.defaultFromEnv
// turns it off in a pod or any other container, and confinement.apply in
// a confined session unless root's setting allows it (decision #59);
// -follow-local=false turns it off for any run.
const followLocalDefault = true

const (
	// maxPeerRetries is how often a peer that has an entry in the
	// kernel's maps already is tried again, once per tick (liveCheckEvery): its fork
	// record, or the verdict on its exec, is on its way. Past it the peer is
	// named once and given up on (retryPeers).
	maxPeerRetries = 25
	// exitedPeerFor is how long an exited process stays in the graph after
	// its last records were handled (pastProcess), so the result of a
	// lookup they caused still counts.
	exitedPeerFor = 5 * time.Second
	// sweepPeers is how many of the peers not followed are asked each
	// tick whether they still run: all maxRefusedPeers in 13 s.
	sweepPeers = 64
	// maxNamed bounds the distinct lines about peers not followed.
	maxNamed = 256
	// maxFollowedNamed bounds the lines that name a followed process,
	// one each; past it one line says that no more are named, and the
	// summary counts them all (followedText; decision #45, task uq4).
	// Without it a local user who connects to a target from ever new
	// processes writes one line each into the session's journal.
	maxFollowedNamed = 256
)

// The kernel's TCP states a connection's records are told apart by
// (include/net/tcp_states.h).
const (
	tcpEstablishedRec = 1
	tcpSynSentRec     = 2
	tcpSynRecvRec     = 3
	tcpCloseRec       = 7
)

// localFollow is a session's following of its targets' local peers
// (decision #45). The session's goroutine owns it; only the finder's
// worker runs beside it. nil is a session that does not follow.
type localFollow struct {
	graph  *followGraph
	finder *peerFinder
	// via is the connection that revealed each peer not traced yet.
	via map[incarnation]target.PeerQuery
	// waiting are the peers to try again (maxPeerRetries), and how often
	// they were tried.
	waiting map[incarnation]int
	// ends are the traced processes' ends of connections seen lately
	// (ownends.go).
	ends map[connEnd]ownEnd
	// flows are the UDP flows asked about lately, and when (udpfollow.go).
	flows map[udpFlow]time.Time
	// past are the processes that have exited, by pid, until their records
	// were handled (followpast.go).
	past map[uint32][]*pastProcess
	drainState
	// max is -follow-local-max (0: none), and slots who used it.
	max   int
	slots []followSlot
	named map[string]bool
	// lost counts the peer lookups lost because every process that could
	// read the connection exited (target.ErrPeerViewLost, task 2u4).
	lost int
	// followed counts the local peers the session took on, each once at
	// its one peer line (not a port owner's line), and unseeded those of
	// them whose open sockets may be missing: the lines stop at
	// maxFollowedNamed, the summary has both (followedText).
	followed, unseeded int
	// saidRefused says nameRefused has printed its line. It is not one of
	// named, whose number is limited.
	saidRefused bool
	now         func() time.Time
	// claims are the other sessions' (decision #55, claims.go); nil only in
	// unit tests that do not ask. claimsDown says that following stopped
	// for want of them and was named; roundFailed that the round under way
	// failed, so the rest of it waits.
	claims                  claimer
	claimsDown, roundFailed bool
	// handDown says the followed JVMs' rings are kept for want of the
	// claims, and that was named (handover.go, decision #58).
	handDown bool
}

// followSlot is one of -follow-local-max: the process that took it, its
// owner key and the service its connection was to. Once it has exited,
// only the same app on the same service may take the slot over, so a
// restart does not use up another one and the max still bounds which
// services are followed.
type followSlot struct {
	p       incarnation
	owner   target.Owner
	known   bool // owner was readable
	service peerService
}

// peerService is the server's port of a connection, and whether the peer
// is its client.
type peerService struct {
	port    uint16
	inbound bool
}

// newLocalFollow returns the following of a session run with cfg, nil if
// it does not follow. Its finder starts with the trace (startFollowing).
func newLocalFollow(cfg runConfig) *localFollow {
	if !cfg.followLocal {
		return nil
	}
	l := &localFollow{graph: newFollowGraph(cfg.followHops), max: cfg.followMax,
		via: map[incarnation]target.PeerQuery{}, waiting: map[incarnation]int{},
		ends: map[connEnd]ownEnd{}, flows: map[udpFlow]time.Time{}, past: map[uint32][]*pastProcess{},
		named: map[string]bool{}, now: time.Now}
	// So via and waiting are bounded as the graph is.
	l.graph.dropped = func(p incarnation) {
		delete(l.via, p)
		delete(l.waiting, p)
	}
	return l
}

// followedRoom is how many followed processes the kernel may trace for a
// session run with cfg (decision #48), 0 if it does not follow.
func followedRoom(cfg runConfig) uint32 {
	if !cfg.followLocal {
		return 0
	}
	return bpf.DefaultFollowed
}

// followText says whether a session run with cfg follows local peers, and
// how to turn that off or why it is off; a confined session that follows
// also names root's setting (followOn).
func followText(cfg runConfig) string {
	switch {
	case !cfg.followLocal && cfg.followOff != "":
		return "not following local peers: " + cfg.followOff
	case !cfg.followLocal:
		return "not following local peers"
	}
	limits := ""
	if cfg.followHops > 0 {
		limits += fmt.Sprintf(", at most %d hops away", cfg.followHops)
	}
	if cfg.followMax > 0 {
		limits += fmt.Sprintf(", at most %d processes", cfg.followMax)
	}
	why := ""
	if cfg.followOn != "" {
		why = cfg.followOn + "; "
	}
	return "following local peers" + limits + " (" + why + "-follow-local=false turns it off)"
}

// refusedText is the summary's part about the children of followed
// processes that had no room (bpf.Losses.Refused), empty if the session
// does not follow. It says refused, not untraced: one the session moves
// later is traced after all (nameRefused).
func refusedText(cfg runConfig, l bpf.Losses) string {
	if !cfg.followLocal {
		return ""
	}
	return fmt.Sprintf(", children of followed processes refused %d (follow_limit)", l.Refused)
}

// nameRefused says on stderr, once, that children of followed processes
// had no room. The summary has their number (refusedText). They are not in
// the trace: they were never traced, so none of their records was lost. A
// process whose exec matched the pattern moves to the targets with its
// descendants (decision #52), so their children are not among them, but
// for a descendant target_map had no room for (promote). The kernel counts
// a refused child and names none, so the session cannot tell which: one
// whose fork record still came (its pid had a live entry of an earlier
// process) is a target's descendant the session moves (followGraph.due),
// with its fork bound, and then it is traced (review of task oq4). The
// line says so, rather than that all of them stay untraced.
func (s *session) nameRefused(l bpf.Losses) {
	if s.local == nil || l.Refused == 0 || s.local.saidRefused {
		return
	}
	s.local.saidRefused = true
	_, _ = fmt.Fprintf(s.log, "iormesh: follow_limit: %d children of followed processes had no room: they are not "+
		"traced, nor are their own children, unless the session moves one to the targets as a target's descendant "+
		"(decision #52): %v\n", l.Refused, bpf.ErrFollowedFull)
}

// startFollowing starts the lookups.
func (s *session) startFollowing() {
	if s.local != nil {
		s.local.finder = newPeerFinder(target.NewPeerResolver(target.HostProcFS(), bootNow))
	}
}

// stopFollowing ends the lookups and waits for their worker.
func (s *session) stopFollowing() {
	if s.local != nil {
		s.local.finder.stop()
	}
}

// peersFound receives when followPeers has something to do.
func (s *session) peersFound() <-chan struct{} {
	if s.local == nil {
		return nil
	}
	return s.local.finder.wake()
}

// setTarget makes pid, traced since start, a target of the session: hop
// 0, also if it was followed before, and so are its descendants. Those the
// kernel follows move to target_map (promoteDue, decision #52): it, if the
// caller has not moved it, and its descendants forked before.
func (s *session) setTarget(pid uint32, start uint64) error {
	if s.local == nil || start == 0 {
		return nil
	}
	s.late.promote(pid)
	p := incarnation{pid, start}
	ready := s.local.graph.target(p)
	s.promoteDue(p)
	return s.takePeers(ready)
}

// movedTarget is setTarget for a process that ran already when the session
// put it into target_map. The kernel may have followed it before. A new
// port owner is one, also if the session followed it (moveHolder): it is
// noted as moved first, so only its descendants move here.
func (s *session) movedTarget(pid uint32, start uint64) error {
	if s.local != nil {
		s.local.graph.moved(incarnation{pid, start})
	}
	err := s.setTarget(pid, start)
	if s.local != nil {
		s.local.graph.moved(incarnation{pid, start})
	}
	return err
}

// lateExec schedules the late attach of a traced process that exec'd at
// bootNS, as a target's or a followed process's.
func (s *session) lateExec(pid uint32, bootNS uint64) {
	start := s.live[pid]
	if s.isTarget(pid, start) {
		s.late.execBoot(pid, bootNS)
		return
	}
	s.late.followedExec(pid, start, bootNS)
}

// isTarget reports whether pid, traced since start, is one of the
// session's own processes: a target or a child of one. The others are
// followed, and do not keep the session going.
func (s *session) isTarget(pid uint32, start uint64) bool {
	if s.local == nil {
		return true
	}
	hop, ok := s.local.graph.traced(incarnation{pid, start})
	return !ok || hop == 0
}

// forked handles the fork record r of a traced process's child, which
// started at start, 0 if it is gone. The kernel gave the child its class
// (decision #48), and r says which. Its creator only adds the hop and the
// link, if the session knows it (creator). A process the session
// has under the child's pid already is its successor if it started after
// the record was made: the record says nothing about that one. Otherwise
// it is the pid's earlier process, whose exit record was lost, or the
// child itself, which the session took on before.
//
// An untraced creator (types.ClassNone) gives no class, so a child the
// session has taken on keeps its own. One it has not taken on never comes
// here: it is an untraced child (untracedChild, decision #51). An unknown
// class for a followed process is #51's known limit (youngCreator).
func (s *session) forked(r *types.TaskNewtaskEvent, start uint64) error {
	var from incarnation // before setLive, which can end the creator's own
	if s.local != nil {
		from = s.creator(r)
		s.youngCreator(r)
	}
	old, had := s.live[r.Pid]
	joined := old <= r.Time && (!had || old != start)
	if old <= r.Time {
		s.setLive(r.Pid, start)
	}
	if s.local == nil {
		if joined {
			s.targetJoined() // without following every process is a target
		}
		return nil
	}
	child := incarnation{r.Pid, start}
	if start == 0 {
		s.goneChild(from, incarnation{r.Pid, (r.Time - 1) | 1}, r.Class()) // odd, and not after r.Time
		return nil
	}
	if _, traced := s.local.graph.traced(child); traced && r.Class() == types.ClassNone {
		return nil
	}
	ready := s.local.graph.fork(from, child, r.Class())
	if r.Class() == types.ClassFollowed {
		// The fork bound: the child's identity for a move until its
		// activation record gives its exact start (decision #52).
		s.local.graph.setBound(child, r.Time, false)
	}
	if s.isTarget(r.Pid, start) {
		if joined {
			s.targetJoined() // a followed child, as the graph places it, does not
		}
		s.late.promote(r.Pid)
		s.promoteDue(child)
	}
	// At the drain the kernel's switch has stopped a followed child
	// already; nothing is removed (decision #53).
	return s.takePeers(ready)
}

// goneChild notes child, which had ended before its fork record was
// handled: its start time can no longer be read, but its connections
// still say whom it talked to, and from is an ancestor to look them up
// through (target.PeerQuery.Kin). Its start stands for the record's time,
// so its own records are not before it (whose), and is odd, so it is no
// process's, whose times are whole clock ticks.
// Its own children take their hop through it, as any past process's do,
// however late their fork records are handled. It is never one the
// session waits for, but a target's records are. A target whose parent is
// not known is not noted: there is no hop to take.
func (s *session) goneChild(from, child incarnation, class types.Class) {
	if class != types.ClassFollowed && !s.local.graph.gives(from, class) {
		s.local.endMark = 0 // see addPast
		return
	}
	s.local.graph.fork(from, child, class)
	s.local.addPast(&pastProcess{p: child, at: s.local.now(), ended: true})
}

// connection looks up the peer of the connection r reports, if r is the
// first record that shows it established. It only queues the lookup, or
// needs none if a process the session traces has the other end
// (otherEnd): then the two are linked at once, and a lookup still
// waiting for that end is dropped. The SSH port at either end excludes
// it: which end is the server's is a guess for a connection open before
// the session (decision #35), and a wrong one for a server that listens
// with MPTCP, as Go's do by default.
func (s *session) connection(r *types.TcpStateEvent) error {
	if s.local == nil {
		return nil
	}
	local, remote := correlate.Tuple(r)
	if r.Newstate == tcpCloseRec {
		s.local.endClosed(r.Netns, local, remote)
	}
	p := s.whose(r.Pid, r.Time)
	inbound, ok := establishedPeer(r)
	if !ok || r.Pid == 0 || p.start == 0 || !local.IsValid() ||
		local.Port() == target.SSHPort || remote.Port() == target.SSHPort {
		return nil
	}
	q := target.PeerQuery{PID: p.pid, StartNS: p.start, NetNS: r.Netns, Local: local, Remote: remote,
		Kin: s.local.graph.kin(p), Inbound: inbound, BootNS: r.Time}
	other, ok := s.local.otherEnd(q)
	if !ok {
		s.local.finder.find(q)
		return nil
	}
	s.local.finder.drop(other)
	return s.takePeers(s.seePeers(target.PeerResult{Query: q,
		Holders: []target.Holder{{PID: other.PID, StartNS: other.StartNS}}}))
}

// establishedPeer reports whether r is the first record of an established
// connection, and whether the peer connected to the process: a connect
// that succeeded, an accept, or a connection open before the session (or
// before its process was taken on), which may be its last sign.
func establishedPeer(r *types.TcpStateEvent) (inbound, ok bool) {
	switch r.Oldstate {
	case tcpSynSentRec:
		return false, r.Newstate == tcpEstablishedRec
	case types.TCP_STATE_INITIAL_CLIENT:
		return false, r.Newstate != tcpSynSentRec
	case types.TCP_STATE_SNAPSHOT, types.TCP_STATE_INITIAL_SERVER:
		return true, r.Newstate != tcpCloseRec && r.Newstate != tcpSynRecvRec
	}
	return false, false
}

// followPeers takes the finished lookups and follows the peers they found.
func (s *session) followPeers() error {
	if s.local == nil {
		return nil
	}
	results, lines := s.local.finder.collect()
	for _, l := range lines {
		_, _ = fmt.Fprintf(s.log, "iormesh: %s\n", l)
	}
	var ready []incarnation
	for _, r := range results {
		ready = append(ready, s.seePeers(r)...)
	}
	return s.takePeers(ready)
}

// seePeers puts one lookup's peers into the graph and returns the
// processes that may be adopted because of it. Why a local connection
// has no peer is named; that the peer is remote or gone is not. A lookup
// lost because every process that could read the connection exited is
// counted, and the first is named (task 2u4, decision #45).
func (s *session) seePeers(r target.PeerResult) []incarnation {
	l, q := s.local, r.Query
	if errors.Is(r.Err, target.ErrPeerViewLost) {
		l.lost++
		l.name(s, "viewlost", "lost the peer of %s of pid %d: every process that could read its connection "+
			"exited; the summary counts these", connText(q), q.PID)
	}
	if errors.Is(r.Err, target.ErrPeerUnproven) || errors.Is(r.Err, target.ErrPeerAmbiguous) ||
		errors.Is(r.Err, target.ErrManagerOnly) {
		l.name(s, fmt.Sprint(q.Remote, r.Err), "not following %s of pid %d: %v", connText(q), q.PID, r.Err)
	}
	if r.Err != nil || target.IsTransport(processIdentity(q.PID).Comm) {
		return nil
	}
	var ready []incarnation
	for _, h := range r.Holders {
		p := incarnation{h.PID, h.StartNS}
		may := l.graph.see(incarnation{q.PID, q.StartNS}, p)
		ready = append(ready, may...)
		_, traced := l.graph.traced(p)
		if !traced && l.graph.knows(p) {
			l.via[p] = q
		}
		if !traced && !slices.Contains(may, p) && l.graph.limit > 0 && !s.never(p) {
			l.name(s, fmt.Sprint("hops", p), "not following pid %d: more than %d hops away (-follow-local-hops)",
				p.pid, l.graph.limit)
		}
	}
	if l.graph.full {
		l.graph.full = false
		l.name(s, "refused", "more than %d peers are not followed; the first of them are forgotten, "+
			"and a shorter path to them may be missed", maxRefusedPeers)
	}
	return ready
}

// takenPeer is a process a round took on, with what its line names: for a
// peer its hop then and the connection that revealed it; for a holder of a
// port session's port (traceHolder, task 4s4; moveHolder, task 7t4) what
// it is to the port ("new owner", "socket-activated service"), set only
// for such a holder.
type takenPeer struct {
	p    incarnation
	hop  int
	via  target.PeerQuery
	what string
}

// takePeers follows ready, and the peers each adoption lets it follow.
// The sockets they have open already are seeded (decision #35) by one
// seeding for the whole round of the trace loop, beside it (askSeeding,
// decision #54), and only once that has ended is each one's line printed
// (seedEnded). Whoever waits for the line may end the connection that
// revealed the peer, so the seeding must have seen it by then (task hr4);
// within the fuse window its two ends still fuse. If the seeding fails, or
// another peer's error ends the round, which then asks for no seeding, the
// line says that connections may be missing. A peer taken on gets its line
// also if it has exited since: its attach event is in the trace. The
// take-ons run under the claims' lock (decision #55, claimRound), which
// the lines wait for.
func (s *session) takePeers(ready []incarnation) error {
	if s.local.ending || len(ready) == 0 {
		return nil
	}
	unlock, ok := s.claimRound(ready)
	if !ok {
		return nil
	}
	taken, err := s.adoptPeers(ready)
	unlock()
	if err != nil {
		for _, t := range taken {
			s.sayFollowing(t, false)
		}
		return err
	}
	if len(taken) > 0 {
		s.askSeeding(taken...)
	}
	return nil
}

// adoptPeers takes on ready, and what each adoption makes ready, in order,
// and returns the peers it took on. An error ends it, and those taken on
// until then are returned with it.
func (s *session) adoptPeers(ready []incarnation) ([]takenPeer, error) {
	var taken []takenPeer
	for len(ready) > 0 {
		p := ready[0]
		ready = ready[1:]
		ok, err := s.takePeer(p)
		if err != nil {
			return taken, err
		}
		if !ok {
			continue
		}
		q := s.local.via[p]
		delete(s.local.via, p)
		ready = append(ready, s.local.graph.adopted(p)...)
		hop, _ := s.local.graph.traced(p)
		taken = append(taken, takenPeer{p: p, hop: hop, via: q})
	}
	return taken, nil
}

// sayFollowing prints t's line: the plain one once its open sockets were
// seeded, else one that says that its connections may be missing. A port's
// holder has the port's line (decision #23), with the same two forms. A
// port's line is always printed, as a port has few owners, and is not
// counted: a new owner is a target, and a followed peer that became one
// (moveHolder) was counted at its peer line. Each local peer gets exactly
// one peer line, so it is counted there, once, for the summary
// (followedText); those lines stop after maxFollowedNamed, with one line
// that says so (decision #45: one line per adoption, then summaries past
// a fixed number; task uq4).
func (s *session) sayFollowing(t takenPeer, seeded bool) {
	l := s.local
	but := ""
	if !seeded {
		but = ", but connections it had open may be missing"
	}
	if t.what != "" {
		_, _ = fmt.Fprintf(s.log, "iormesh: port %d: following %s pid %d%s\n", s.follow.port, t.what, t.p.pid, but)
		return
	}
	if l != nil {
		l.followed++
		if !seeded {
			l.unseeded++
		}
		if l.followed > maxFollowedNamed {
			return
		}
	}
	_, _ = fmt.Fprintf(s.log, "iormesh: following pid %d%s (hop %s): %s of pid %d\n",
		t.p.pid, but, hopText(t.hop), connText(t.via), t.via.PID)
	if l != nil && l.followed == maxFollowedNamed {
		_, _ = fmt.Fprintf(s.log, "iormesh: further followed processes are not named; "+
			"the summary counts them\n")
	}
}

// followedText is the summary's part about the processes the session
// followed (sayFollowing), empty if it does not follow.
func (l *localFollow) followedText() string {
	if l == nil {
		return ""
	}
	text := fmt.Sprintf(", local peers followed %d", l.followed)
	if l.unseeded > 0 {
		text += fmt.Sprintf(" (%d with connections maybe missing)", l.unseeded)
	}
	if l.lost > 0 {
		text += fmt.Sprintf(", peer lookups lost %d (every process that could read the connection exited)", l.lost)
	}
	return text
}

// takePeer adopts p, which the graph offers, and reports whether it did.
// One the graph has forgotten since is not taken: it could not be given
// its hop, and a traced process without one counts as a target. The
// tracer takes it on as decision #51 says (addRunning): nothing is undone
// if that fails, so no failure here ends the session. On a kernel without
// exact starts no peer is taken on: the activation could not tell it from
// a later process of its pid, as a session never guesses an owner.
func (s *session) takePeer(p incarnation) (bool, error) {
	l := s.local
	if _, ok := l.graph.traced(p); ok || !l.graph.knows(p) {
		return false, nil
	}
	if !s.tr.StartsKnown() {
		s.noStart[p.pid] = true // the summary counts each once; one line says why
		l.name(s, "nostart", "not following local peers: this kernel's BTF has no exact process start, "+
			"so a running process cannot be taken on safely (decision #51)")
		return false, nil
	}
	id := attachIdentity(p.pid)
	if id.StartNS == 0 || id.StartNS != p.start || s.never(p) {
		l.forget(p) // gone, reused, or nothing to follow
		return false, nil
	}
	if s.heldBack(p) {
		return false, nil // another session's, or not knowable now (decision #55)
	}
	slot, ok := l.slot(p)
	if !ok {
		l.name(s, fmt.Sprint("max", p), "not following pid %d: %d processes are followed already (-follow-local-max)",
			p.pid, l.max)
		return false, nil
	}
	if !s.followPeer(p) {
		return false, nil
	}
	slot()
	s.late.followed(p.pid, p.start)
	return true, s.takeOn(p.pid, id)
}

// followPeer has the tracer take p on as followed and reports whether it
// did. A peer the kernel traces as a target already, or whose exec awaits
// its verdict, or for which no bound could be taken, waits: retryPeers asks
// again. One that has gone is forgotten. No room, or any other failure, is
// named once.
func (s *session) followPeer(p incarnation) bool {
	l := s.local
	bound, a, err := s.tr.TakeOn(p.pid, types.ClassFollowed, func() bool { return processAlive(p.pid, p.start) })
	if err == nil && a.Taken() {
		s.bounds[p.pid] = bound // for its attach (takeOn)
		s.taken[p.pid] = bound  // against an earlier word's refusal (refusedLive)
	}
	switch {
	case errors.Is(err, bpf.ErrFollowedFull):
		l.name(s, "room", "not following pid %d: %v", p.pid, bpf.ErrFollowedFull)
	case err != nil:
		l.name(s, err.Error(), "not following pid %d: %v", p.pid, err)
	case a == bpf.AdoptBusy || a == bpf.AdoptUnbound:
		l.waiting[p]++
	case !a.Taken():
		l.forget(p)
	}
	return err == nil && a.Taken()
}

// never reports whether p is not to be followed whatever it talks to:
// this session, another tracer, or the controller's transport. Service
// managers are never found (target.PeerResolver).
func (s *session) never(p incarnation) bool {
	return s.isSelf(p.pid) || target.IsTransport(processIdentity(p.pid).Comm)
}

// tracerProcess is never's default isSelf.
func (s *session) tracerProcess(pid uint32) bool {
	return pid == uint32(os.Getpid()) || s.isTracer(pid, "")
}

// claimsTick is the claims' work of every tick of a following session,
// in the loop (retryPeers) and in both final drains (drainQuiet,
// drainStopped), also with no peer to take on: copies of a dead session's
// maps must not outlive the tick (decision #55), and a followed JVM's
// ring goes to a session that targets it, or comes back (decision #58).
// Neither takes the lock. Its error is fatal (handOver).
func (s *session) claimsTick() error {
	if s.local == nil || s.local.claims == nil {
		return nil
	}
	s.local.claims.Prune()
	return s.handOver()
}

// retryPeers is followPeers' periodic part: it tries the waiting peers
// again and forgets the processes that exited a while ago.
func (s *session) retryPeers() error {
	if s.local == nil {
		return nil
	}
	l := s.local
	if err := s.claimsTick(); err != nil {
		return err
	}
	if err := s.checkPast(); err != nil {
		return err
	}
	l.graph.sweep(sweepPeers, func(p incarnation) bool { return processAlive(p.pid, p.start) })
	before := maps.Clone(l.waiting)
	var again []incarnation
	for p, tries := range before {
		if _, ok := l.graph.traced(p); ok {
			delete(l.waiting, p)
			continue
		}
		if tries > maxPeerRetries {
			// Given up on: named once, within the cap (name).
			delete(l.waiting, p)
			l.name(s, fmt.Sprint("waited ", p), "not following pid %d: still waiting after %v for its "+
				"fork record or exec verdict", p.pid, maxPeerRetries*liveCheckEvery)
			continue
		}
		again = append(again, p)
	}
	err := s.takePeers(again)
	// One whose count did not rise was adopted, or refused for another
	// reason than its entry.
	for _, p := range again {
		if l.waiting[p] == before[p] {
			delete(l.waiting, p)
		}
	}
	return err
}

// slot returns what makes p take one of -follow-local-max's slots, if it
// may: a free one, or that of an exited process it replaces.
func (l *localFollow) slot(p incarnation) (take func(), ok bool) {
	if l.max == 0 {
		return func() {}, true
	}
	q := l.via[p]
	s := followSlot{p: p, service: peerService{q.Remote.Port(), false}}
	if q.Inbound {
		s.service = peerService{q.Local.Port(), true}
	}
	owner, err := procOwner(p.pid)
	s.owner, s.known = owner, err == nil
	for i, old := range l.slots {
		if s.known && old.known && old.service == s.service && s.owner.SameApp(old.owner) &&
			!processAlive(old.p.pid, old.p.start) {
			return func() { l.slots[i] = s }, true
		}
	}
	return func() { l.slots = append(l.slots, s) }, len(l.slots) < l.max
}

// forget drops p from everything but the slots.
func (l *localFollow) forget(p incarnation) {
	l.graph.forget(p)
	l.forgetPast(p)
	delete(l.via, p)
	delete(l.waiting, p)
}

// name prints a line about a peer that is not followed, once per key, and
// says when it stops doing so. Lines hold pids, addresses and errors,
// never an argv.
func (l *localFollow) name(s *session, key, format string, args ...any) {
	if l.named[key] || len(l.named) > maxNamed {
		return
	}
	l.named[key] = true
	if len(l.named) > maxNamed {
		format, args = "further peers that are not followed are not named", nil
	}
	_, _ = fmt.Fprintf(s.log, "iormesh: "+format+"\n", args...)
}

// hopText is hop for stderr.
func hopText(hop int) string {
	if hop == farHop {
		return "unknown"
	}
	return fmt.Sprint(hop)
}

// connText names q's connection, or UDP flow (decision #56), by its two
// ends, the traced process's first. It claims no role, which may be a
// guess (connection).
func connText(q target.PeerQuery) string {
	if q.UDP {
		return fmt.Sprintf("UDP flow %s - %s", q.Local, q.Remote)
	}
	return fmt.Sprintf("connection %s - %s", q.Local, q.Remote)
}

// bounded returns m, emptied if it holds limit entries.
func bounded[K comparable, V any](m map[K]V, limit int) map[K]V {
	if len(m) >= limit {
		clear(m)
	}
	return m
}
