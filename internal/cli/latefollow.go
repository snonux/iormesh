package cli

import (
	"fmt"
	"slices"
	"time"
)

// The JVMs a session only follows (decision #45) have late attach bounds
// of their own. So however many of them there are, the room of its
// targets and their restarts (lateAttachParallel, lateAttachPending)
// stays free. A followed JVM that finds no room waits for its turn.
const (
	lateFollowedParallel = 1    // handshakes in flight
	lateFollowedPending  = 16   // processes being tried
	lateFollowedWaiting  = 1024 // processes waiting for their turn
)

// lateWait is a followed process waiting for its turn. The wait may be
// long: start tells it apart from a process that reused its pid, which
// may be anyone's and must not get the agent.
type lateWait struct {
	pid   uint32
	start uint64
}

// followed is exec for pid, started at start, which the session only
// follows: it takes none of the targets' room.
func (a *lateAttacher) followed(pid uint32, start uint64) {
	a.execAs(pid, 0, true, start)
}

// followedExec is execBoot for such a process.
func (a *lateAttacher) followedExec(pid uint32, start, bootNS uint64) {
	a.execAs(pid, bootNS, true, start)
}

// promote makes pid a target's if its attach is still to come: it was
// followed and has become a target.
func (a *lateAttacher) promote(pid uint32) {
	if a == nil {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if j, ok := a.pending[pid]; ok {
		a.promoteJob(j)
		return
	}
	i := slices.IndexFunc(a.waiting, func(w lateWait) bool { return w.pid == pid })
	if i >= 0 && a.ctx.Err() == nil {
		a.schedule(pid, time.Now(), false, a.waiting[i].start)
	}
}

// promoteJob makes j a target's, under mu, and gives its place among the
// followed ones to the next.
func (a *lateAttacher) promoteJob(j *lateJob) {
	if !j.followed {
		return
	}
	j.followed = false
	close(j.promoted)
	a.nFollowed--
	a.startWaiting()
}

// wait puts a followed process behind those waiting, under mu, and starts
// whoever there is room for. One that waits already keeps its place.
// Past lateFollowedWaiting it gets no agent, which is named once until
// none waits any more.
func (a *lateAttacher) wait(w lateWait) {
	i := slices.IndexFunc(a.waiting, func(o lateWait) bool { return o.pid == w.pid })
	switch {
	case i >= 0:
		a.waiting[i] = w // maybe another process under the pid by now
	case len(a.waiting) < lateFollowedWaiting:
		a.waiting = append(a.waiting, w)
		a.startWaiting()
	case !a.followFull:
		a.followFull = true
		a.lines = append(a.lines, fmt.Sprintf("%d followed processes wait for the agent already; pid %d "+
			"gets no agent, nor does any further one until none waits", lateFollowedWaiting, w.pid))
	}
}

// startWaiting starts the attaches of the waiting processes there is room
// for, under mu. Their jobs find out if one is not the same process any
// more (run, attempt).
func (a *lateAttacher) startWaiting() {
	for len(a.waiting) > 0 && a.nFollowed < lateFollowedPending && a.ctx.Err() == nil {
		w := a.waiting[0]
		a.waiting = a.waiting[1:]
		a.nFollowed++
		a.start(&lateJob{pid: w.pid, start: w.start, execAt: time.Now(), followed: true,
			promoted: make(chan struct{})})
	}
	if len(a.waiting) == 0 {
		a.followFull = false
	}
}

// ended takes j out of pending and starts whoever its place lets in.
func (a *lateAttacher) ended(j *lateJob) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.pending, j.pid)
	if j.followed {
		a.nFollowed--
	} else {
		a.full = false // a slot is free: the next overflow is named again
	}
	a.startWaiting()
}

// token takes a handshake token for j and returns where it goes back to:
// its class's. A followed process that becomes a target while it waits
// takes a target's.
func (a *lateAttacher) token(j *lateJob) (chan struct{}, error) {
	a.mu.Lock()
	followed := j.followed
	a.mu.Unlock()
	if followed {
		select {
		case a.followSem <- struct{}{}:
			return a.followSem, nil
		case <-j.promoted:
		case <-a.ctx.Done():
			return nil, a.ctx.Err()
		}
	}
	select {
	case a.sem <- struct{}{}:
		return a.sem, nil
	case <-a.ctx.Done():
		return nil, a.ctx.Err()
	}
}
