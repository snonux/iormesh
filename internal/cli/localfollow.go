package cli

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"time"

	"iormesh/internal/correlate"
	"iormesh/internal/target"
	"iormesh/internal/types"
)

// followLocalDefault is -follow-local's default. Decision #45 wants it on,
// but not before sessions on one host keep out of each other's way;
// until then following is only on when asked for.
const followLocalDefault = false

const (
	// maxLiveFollowing is how many traced processes a session may have
	// and still follow more: half of target_map, so the targets'
	// children and a pattern's pending execs keep their room.
	maxLiveFollowing = 8192
	// maxPeerRetries is how often a peer that has a target_map entry
	// already is tried again, once per tick (liveCheckEvery): its fork
	// record, or the verdict on its exec, is on its way.
	maxPeerRetries = 25
	// exitedPeerFor is how long an exited process stays in the graph, so
	// the result of a lookup it caused still counts.
	exitedPeerFor = 5 * time.Second
	// goneChildFor is how long a child that was gone already (goneChild)
	// is remembered if its exit record, after which it is forgotten as
	// any exited process, never comes.
	goneChildFor = time.Minute
	// sweepPeers is how many of the peers not followed are asked each
	// tick whether they still run: all maxRefusedPeers in 13 s.
	sweepPeers = 64
	// maxNamed bounds the distinct lines about peers not followed.
	maxNamed = 256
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
	// gone are the children that had exited when their fork record was
	// handled, by pid (goneChild).
	gone map[uint32]goneProcess
	// ending says the session is in its final drain, and marked that the
	// drain's mark came (followdrain.go).
	ending, marked bool
	// exited are the processes to forget, oldest first.
	exited []exitedPeer
	// max is -follow-local-max (0: none), and slots who used it.
	max   int
	slots []followSlot
	named map[string]bool
	now   func() time.Time
}

type exitedPeer struct {
	p  incarnation
	at time.Time
}

// goneProcess is a goneChild, and when its fork record was handled.
type goneProcess struct {
	p  incarnation
	at time.Time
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
		ends: map[connEnd]ownEnd{}, gone: map[uint32]goneProcess{}, named: map[string]bool{}, now: time.Now}
	// So via and waiting are bounded as the graph is.
	l.graph.dropped = func(p incarnation) {
		delete(l.via, p)
		delete(l.waiting, p)
	}
	return l
}

// followText says whether a session run with cfg follows local peers, and
// how to turn that off or why it is off.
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
	return "following local peers" + limits + " (-follow-local=false turns it off)"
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
// 0, also if it was followed before.
func (s *session) setTarget(pid uint32, start uint64) error {
	if s.local == nil || start == 0 {
		return nil
	}
	s.late.promote(pid)
	return s.takePeers(s.local.graph.target(incarnation{pid, start}))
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

// forked notes a traced process's child, forked at bootNS. A child whose
// parent is not known counts as the target's own, as without following.
func (s *session) forked(parent, child uint32, bootNS uint64) error {
	if s.local == nil {
		return nil
	}
	from := s.followed(parent)
	_, known := s.local.graph.traced(from)
	delete(s.local.gone, child)
	start := s.live[child]
	switch {
	case start == 0 && known:
		s.goneChild(from, incarnation{child, bootNS | 1})
		return nil
	case start == 0:
		return nil
	case !known:
		return s.setTarget(child, start)
	}
	if err := s.takePeers(s.local.graph.fork(from, incarnation{child, start})); err != nil {
		return err
	}
	return s.stopPeer(child, start)
}

// goneChild notes child, which exited before its fork record was handled:
// its start time can no longer be read, but its connections still say
// whom it talked to, and from is an ancestor to look them up through
// (target.PeerQuery.Kin). Its start stands for that time and is odd, so
// it is no process's, whose times are whole clock ticks. Its own children
// take its hop, and so its class, through it: their fork records come
// before its exit record, which starts the time after which it is
// forgotten (exited), however late they are handled. It is never one the
// session waits for.
func (s *session) goneChild(from, child incarnation) {
	s.local.graph.fork(from, child)
	s.local.gone[child.pid] = goneProcess{child, s.local.now()}
}

// followed is the graph's name for the process the session knows as pid.
func (s *session) followed(pid uint32) incarnation {
	if s.local != nil {
		if gone, ok := s.local.gone[pid]; ok {
			return gone.p
		}
	}
	return incarnation{pid, s.live[pid]}
}

// exited notes that pid, traced since start, has exited.
func (s *session) exited(pid uint32, start uint64) {
	if s.local != nil && start != 0 {
		s.local.exited = append(s.local.exited, exitedPeer{incarnation{pid, start}, s.local.now()})
	}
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
	p := s.followed(r.Pid)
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
// has no peer is named; that the peer is remote or gone is not.
func (s *session) seePeers(r target.PeerResult) []incarnation {
	l, q := s.local, r.Query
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

// takePeers follows ready, and the peers each adoption lets it follow.
// The sockets they have open already are seeded (decision #35) once, for
// all of them: the connection that revealed a peer is one, and within
// the fuse window its two ends still fuse.
func (s *session) takePeers(ready []incarnation) error {
	if s.local.ending {
		return nil
	}
	adopted := false
	for len(ready) > 0 {
		p := ready[0]
		ready = ready[1:]
		ok, err := s.takePeer(p)
		if err != nil {
			return err
		}
		if ok {
			adopted = true
			q := s.local.via[p]
			delete(s.local.via, p)
			ready = append(ready, s.local.graph.adopted(p)...)
			hop, _ := s.local.graph.traced(p)
			_, _ = fmt.Fprintf(s.log, "iormesh: following pid %d (hop %d): %s of pid %d\n",
				p.pid, hop, connText(q), q.PID)
		}
	}
	if adopted {
		s.seedSockets()
	}
	return nil
}

// takePeer adopts p, which the graph offers, and reports whether it did.
// One the graph has forgotten since is not taken: it could not be given
// its hop, and a traced process without one counts as a target. Only an
// entry that could not be taken back ends the session: it might trace a
// stranger later.
func (s *session) takePeer(p incarnation) (bool, error) {
	l := s.local
	if _, ok := l.graph.traced(p); ok || !l.graph.knows(p) {
		return false, nil
	}
	id := attachIdentity(p.pid)
	if id.StartNS == 0 || id.StartNS != p.start || s.never(p) {
		l.forget(p) // gone, reused, or nothing to follow
		return false, nil
	}
	if len(s.live) >= maxLiveFollowing {
		l.name(s, "live", "not following pid %d: %d processes are traced already", p.pid, maxLiveFollowing)
		return false, nil
	}
	slot, ok := l.slot(p)
	if !ok {
		l.name(s, fmt.Sprint("max", p), "not following pid %d: %d processes are followed already (-follow-local-max)",
			p.pid, l.max)
		return false, nil
	}
	added, err := s.tr.AddNewTarget(p.pid)
	switch {
	case err != nil:
		l.name(s, err.Error(), "not following pid %d: %v", p.pid, err)
		return false, nil
	case !added:
		l.waiting[p]++ // traced or judged soon; retryPeers asks again
		return false, nil
	case !processAlive(p.pid, p.start):
		l.forget(p)
		return false, s.tr.RemoveTarget(p.pid)
	}
	slot()
	s.late.followed(p.pid, p.start)
	return true, s.takeOn(p.pid, id)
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

// retryPeers is followPeers' periodic part: it tries the waiting peers
// again and forgets the processes that exited a while ago.
func (s *session) retryPeers() error {
	if s.local == nil {
		return nil
	}
	l := s.local
	for len(l.exited) > 0 && l.now().Sub(l.exited[0].at) >= exitedPeerFor {
		l.forget(l.exited[0].p)
		l.exited = l.exited[1:]
	}
	for _, g := range l.gone {
		if l.now().Sub(g.at) >= goneChildFor {
			l.forget(g.p)
		}
	}
	l.graph.sweep(sweepPeers, func(p incarnation) bool { return processAlive(p.pid, p.start) })
	before := maps.Clone(l.waiting)
	var again []incarnation
	for p, tries := range before {
		if _, ok := l.graph.traced(p); ok || tries > maxPeerRetries {
			delete(l.waiting, p)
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
	if l.gone[p.pid].p == p {
		delete(l.gone, p.pid)
	}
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

// connText names q's connection by its two ends, the traced process's
// first. It claims no role, which may be a guess (connection).
func connText(q target.PeerQuery) string {
	return fmt.Sprintf("connection %s - %s", q.Local, q.Remote)
}

// bounded returns m, emptied if it holds limit entries.
func bounded[K comparable, V any](m map[K]V, limit int) map[K]V {
	if len(m) >= limit {
		clear(m)
	}
	return m
}
