package stacks

// exitedPIDs is how many processes ExitedByPID names. A session can see
// any number of short-lived processes, and the table must not grow with
// them (Forget exists for that), so the list is the first few and the
// rest is one count; a run's summary line stays one line.
const exitedPIDs = 8

// PIDCount is how many stacks of one pid were counted in Stats.Exited.
// The pid is the number only: two incarnations of a reused pid share an
// entry.
type PIDCount struct {
	PID    uint32
	Stacks uint64
}

// exitedList is Stats.Exited by process: the first exitedPIDs pids in
// the order they were first counted, and the stacks of every later pid
// together. The sum of both is Stats.Exited.
type exitedList struct {
	pids   []PIDCount
	others uint64
}

// add counts one more exited stack of pid.
func (l *exitedList) add(pid uint32) {
	for i := range l.pids {
		if l.pids[i].PID == pid {
			l.pids[i].Stacks++
			return
		}
	}
	if len(l.pids) == exitedPIDs {
		l.others++
		return
	}
	l.pids = append(l.pids, PIDCount{PID: pid, Stacks: 1})
}

// ExitedByPID splits Stats.Exited by process, for the run's summary line:
// the first exitedPIDs pids with a stack counted there, in the order they
// were first counted, and others, the stacks of all further pids. It lets
// a reader (integrationtests' TestNativeStacks is one) see whose stacks
// were read too late instead of inferring it from a run-wide count. Like
// Stats it is for the correlator's goroutine; the slice is a copy.
func (t *Table) ExitedByPID() (pids []PIDCount, others uint64) {
	return append([]PIDCount(nil), t.exited.pids...), t.exited.others
}
