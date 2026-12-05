package cli

import (
	"errors"
	"fmt"
	"time"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/correlate"
)

// Looking up a traced JVM's ring outside the session's spools (decision
// #58, task rq4). The agent keeps its first load's spool, so a JVM that got
// it from another session — a follower, an ended or killed one, another
// project's — or from a -javaagent with another spool= writes its ring
// where this session never scans. The session looks for it among the
// JVM's own mappings (agentspool.FindMapped) when it begins to trace a
// process (tracedFrom), when it follows one, and after its own agent
// loads, at once and then 1, 2, 4, 8 and 16 s after each try: the agent
// creates its ring at install, a -javaagent while the JVM starts. A ring
// found goes to the join with the spool's rings (scan), whose trust rules
// (javatrust.go) and one-ring-per-inode rule (addRing) apply unchanged.

// lookupDelays are the waits after each try that found no ring; a process
// is not looked for again after the last.
var lookupDelays = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second,
	16 * time.Second}

// maxLookups bounds the processes waiting for a lookup: a pattern session
// may adopt many processes in a burst, and each try reads one maps file.
const maxLookups = 1024

// findMapped looks a process's ring up (agentspool.FindMapped on /proc);
// lookupNow is the clock the backoff reads. Variables, so tests need no
// JVM and no waiting.
var (
	findMapped = func(pid uint32, start uint64) (correlate.AgentRing, error) {
		r, err := agentspool.FindMapped("/proc", pid, start)
		if r == nil {
			return nil, err
		}
		return r, err
	}
	lookupNow = time.Now
)

// ringLookup is one process waiting to be looked up.
type ringLookup struct {
	tries int
	next  time.Time
}

// lookupKey is a process incarnation: pid and /proc start.
type lookupKey struct {
	pid   uint32
	start uint64
}

// lookFor asks for pid's ring at the next scan, and on the backoff after
// it. Asked again, it starts the backoff anew: a load or a follow may have
// just put the agent there. Safe for the late attacher's goroutine.
// Without -spool it does nothing; a process of unknown start is not looked
// for (FindMapped checks the incarnation).
func (o *javaOutput) lookFor(pid uint32, start uint64) {
	if o == nil || start == 0 {
		return
	}
	o.lookMu.Lock()
	defer o.lookMu.Unlock()
	k := lookupKey{pid, start}
	if o.looks == nil {
		o.looks = map[lookupKey]*ringLookup{}
	}
	if _, ok := o.looks[k]; !ok && len(o.looks) >= maxLookups {
		if !o.lookFull {
			o.lookFull = true
			o.warn(fmt.Errorf("java ring of pid %d not looked for: %d processes wait for a lookup "+
				"already (named once)", pid, maxLookups))
		}
		return
	}
	o.looks[k] = &ringLookup{next: lookupNow()}
}

// lookups tries the lookups that are due and returns the rings found. A
// process with no ring yet is tried again on the backoff; one gone, or in
// another PID namespace (decision #58: not looked up), is dropped
// quietly; any other failure is a refused ring, named and counted as the
// spool's skipped files are.
func (o *javaOutput) lookups() []correlate.AgentRing {
	o.lookMu.Lock()
	defer o.lookMu.Unlock()
	now := lookupNow()
	var out []correlate.AgentRing
	for k, l := range o.looks {
		if now.Before(l.next) {
			continue
		}
		r, err := findMapped(k.pid, k.start)
		switch {
		case err == nil:
			out = append(out, r)
		case noRingYet(err) && l.tries < len(lookupDelays):
			l.next = now.Add(lookupDelays[l.tries])
			l.tries++
			continue
		case noRingYet(err), errors.Is(err, agentspool.ErrGone),
			errors.Is(err, agentspool.ErrOtherPIDNamespace):
		default:
			o.skipped++
			o.warn(fmt.Errorf("skipped agent ring of pid %d: %w", k.pid, err))
		}
		delete(o.looks, k)
	}
	if len(o.looks) < maxLookups {
		o.lookFull = false
	}
	return out
}

// noRingYet says a lookup found no ring to read yet: none mapped (no
// agent yet), or one whose header the agent has not finished, which the
// spool scan tries again too (agentspool.ErrNotReady).
func noRingYet(err error) bool {
	return errors.Is(err, agentspool.ErrNoMappedRing) || errors.Is(err, agentspool.ErrNotReady)
}
