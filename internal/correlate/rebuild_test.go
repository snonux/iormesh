package correlate

import (
	"encoding/json"
	"fmt"
	"slices"
	"testing"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/pathindex"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/types"
)

// execBoth feeds an exec the way the tracer reports one: the
// sched_process_exec record, then the exec event (Exec) once the argv is
// read.
func (f feeder) execBoth(comm string) {
	f.execRecord(comm)
	if err := f.c.Exec(ExecInfo{PID: f.pid, TID: f.tid, BootNS: f.tick(), Exe: "/bin/" + comm}); err != nil {
		f.t.Fatal(err)
	}
}

// rebuildCase drives a correlator through parent (pid 10) and child
// (pid 20) feeders sharing one clock.
type rebuildCase struct {
	name string
	run  func(parent, child feeder)
}

// TestRebuiltGraphIsTheCorrelators (task ze4, decision #3): the graph the
// controller rebuilds from the events (federate.RebuildGraph) is the
// correlator's own, for the graph state the fork and attach events and
// F_SETFD's flags carry: forked edges, a child's inherited fds,
// close-on-exec set by fcntl, app nodes and incarnation edges, a target
// that never made a traced call, a pid reused within the session, and the
// activation records' keep and switch (decision #51).
func TestRebuiltGraphIsTheCorrelators(t *testing.T) {
	for _, tc := range slices.Concat(fdRebuildCases(), lifecycleRebuildCases(), heldForkRebuildCases(),
		activationRebuildCases()) {
		t.Run(tc.name, func(t *testing.T) {
			c, sink := newTest(t)
			now := new(uint64)
			tc.run(feeder{t, c, 10, 11, now}, feeder{t, c, 20, 20, now})
			if err := c.Close(); err != nil {
				t.Fatal(err)
			}
			want, got := graphJSON(t, c.Graph()), graphJSON(t, federate.RebuildGraph(sink.events))
			if got != want {
				t.Errorf("rebuilt\n%s\nthe correlator's\n%s", got, want)
			}
		})
	}
}

// fdRebuildCases: the fd table through forks, fcntl, execs and dups,
// and the connections of pipes and unix sockets.
func fdRebuildCases() []rebuildCase {
	return []rebuildCase{
		{"a child's rename moves the fd it inherited", func(p, c feeder) {
			p.open("/d/a.tmp", 0, 4)
			p.fork(20)
			p.close(4)
			c.rename("/d/a.tmp", "/d/a")
		}},
		{"an F_SETFD close-on-exec fd is gone after the child's exec", func(p, c feeder) {
			p.open("/d/x", 0, 4)
			p.fcntl(4, unix.F_SETFD, unix.FD_CLOEXEC, 0)
			p.fork(20)
			c.execBoth("sh")
			p.rename("/d/x", "/d/y")
		}},
		{"F_SETFD clearing close-on-exec keeps the fd", func(p, c feeder) {
			p.open("/d/x", unix.O_CLOEXEC, 4)
			p.fcntl(4, unix.F_SETFD, 0, 0)
			p.fork(20)
			c.execBoth("sh")
			c.rename("/d/x", "/d/y")
		}},
		{"F_GETFD reveals close-on-exec", func(p, _ feeder) {
			p.open("/d/x", 0, 4)
			p.fcntl(4, unix.F_GETFD, 0, unix.FD_CLOEXEC)
			p.execBoth("java")
			p.rename("/d/x", "/d/y")
		}},
		{"dup2 onto itself keeps the path", func(p, _ feeder) {
			p.open("/d/x", 0, 4)
			p.fdCall(types.SYS_ENTER_DUP2, types.SYS_EXIT_DUP2, 4, 4)
			p.rename("/d/x", "/d/y")
		}},
		{"a pipe shared with a forked child", func(p, c feeder) {
			p.pipe2(0, 5, 6)
			p.fork(20)
			c.read(5, 1)
			p.write(6, 1)
		}},
		{"two unix accepts of reused sockets", reusedUnixAccepts},
		{"renames and unlinks among many open files", manyOpenFiles},
	}
}

// manyOpenFiles holds more files open than the tables walk for a rename
// (pathindex.MinPaths), and changes them in every way after the first
// rename made the index: both tables must still move the right ones.
func manyOpenFiles(p, c feeder) {
	const n = 3 * pathindex.MinPaths
	name := func(i int) string { return fmt.Sprintf("/d/part-%d/log", i) }
	for i := range n {
		p.open(name(i), 0, int64(100+i))
	}
	p.rename("/d/other.tmp", "/d/other") // nobody's: makes the index
	p.rename(name(1), "/d/part-1/log.1")
	p.rename("/d/part-1/log.1", "/d/part-1/log.2") // the new name moves too
	p.close(102)
	p.rename(name(2), "/d/closed") // closed: stays
	p.fdCall(types.SYS_ENTER_DUP2, types.SYS_EXIT_DUP2, 103, 104)
	p.rename(name(4), "/d/replaced")  // dup2 closed it: stays
	p.rename("/d/part-3", "/d/dir-3") // moves 103 and its dup
	p.pathCall(types.SYS_ENTER_UNLINK, types.SYS_EXIT_UNLINK, atFDCWD, name(5), 0, 0)
	p.rename(name(5), "/d/reborn") // another file of that name: stays
	p.rename(name(6), name(7))     // 107's file is gone, 106 has its name
	p.rename(name(7), "/d/seven")
	p.fork(20)
	c.rename(name(8), "/d/eight") // moves the parent's and the child's
	c.execBoth("sh")
	p.rename("/d", "/e")
}

// lifecycleRebuildCases: attaches, and a pid reused by a fork or an
// attach after its first process leaked an open fd — a later rename must
// not move the dead process's fd (the reviewer's repro).
func lifecycleRebuildCases() []rebuildCase {
	reused := Identity{Comm: "again", StartNS: 7000}
	leak := func(p, c feeder) {
		p.fork(20)
		c.open("/d/x", 0, 4) // never closed: pid 20 exits holding it
		c.c.cfg.ProcInfo = func(pid uint32) (string, uint64) { return "again", reused.StartNS }
	}
	return []rebuildCase{
		{"a target that never calls", func(p, _ feeder) {
			if err := p.c.Seed(30, testIdentity(30)); err != nil {
				p.t.Fatal(err)
			}
			p.open("/d/x", 0, 4)
		}},
		{"pattern incarnations under one app", func(p, _ feeder) {
			for i, pid := range []uint32{40, 41} {
				if err := p.c.Incarnation("*app*", pid, testIdentity(pid), uint64(i)); err != nil {
					p.t.Fatal(err)
				}
			}
			p.open("/d/x", 0, 4)
		}},
		{"a pid reused by a fork", func(p, c feeder) {
			leak(p, c)
			p.fork(20)
			p.rename("/d/x", "/d/y")
		}},
		{"a pid reused by an attach", func(p, c feeder) {
			leak(p, c)
			if err := p.c.Incarnation("*app*", 20, reused, 0); err != nil {
				p.t.Fatal(err)
			}
			p.rename("/d/x", "/d/y")
		}},
	}
}

// heldForkRebuildCases (decision #51): a child taken on before its fork
// record keeps its state at that record, with its parent's fds as the
// record found them.
func heldForkRebuildCases() []rebuildCase {
	return []rebuildCase{
		{"a child taken on before its fork record", func(p, c feeder) {
			takenBeforeFork(p, c)
			c.activation(1025) // its own: kept, with the parent's fds
			c.rename("/d/a", "/d/b")
		}},
		// Review item 5 of task os4: the parent reuses fd 4 while its
		// child's fork record is held. The child has fd 4 as the record
		// found it, and so has the rebuild, whose fork event is at the
		// record's place: the rename moves the child's fd.
		{"a held fork record copies the parent's fds at the record", func(p, c feeder) {
			takenBeforeFork(p, c)
			p.close(4)
			p.open("/d/later", 0, 4)
			c.activation(1025) // its own: kept, with fd 4 of the record's time
			c.rename("/d/a", "/d/b")
		}},
	}
}

// takenBeforeFork has the parent open /d/a at fd 4, the session take the
// child on (seeded, with the bound 1500, and its seeding's activation),
// and then the parent's fork record of it come, which the correlator
// holds.
func takenBeforeFork(p, c feeder) {
	p.open("/d/a", 0, 4)
	id := testIdentity(20)
	id.Bound = 1500
	if err := p.c.Seed(20, id); err != nil {
		p.t.Fatal(err)
	}
	*p.now = 2000
	c.activation(1025) // the seeding's: kept
	p.fork(20)         // held
}

// activationRebuildCases (decision #51): an activation record switches a
// pid to its next process, which no event marks.
func activationRebuildCases() []rebuildCase {
	return []rebuildCase{
		{"an activation switches the pid", func(p, c feeder) {
			p.fork(20)
			c.activation(*p.now - 5)
			c.open("/d/x", 0, 4)
			c.activation(*p.now + 100) // its next process, taken on
			c.open("/d/y", 0, 5)
			p.rename("/d/x", "/d/z")
		}},
		{"a late fork record of a replaced creator", func(p, c feeder) {
			p.open("/d/p", 0, 3)
			p.fork(20)
			start := *p.now - 5
			c.activation(start)
			c.open("/d/x", 0, 4)
			if err := p.c.Seed(20, Identity{Comm: "next", StartNS: 9000}); err != nil {
				p.t.Fatal(err)
			}
			c.handle(&types.TaskNewtaskEvent{EventType: types.TASK_NEWTASK_EVENT, Time: c.tick(), Pid: 30,
				Tid: 30, CreatorPid: 20, CreatorStart: start}) // the first process's
			feeder{p.t, p.c, 30, 30, p.now}.rename("/d/x", "/d/z")
		}},
	}
}

// activation is the activation record of f's process that started at
// start (decision #51).
func (f feeder) activation(start uint64) {
	f.handle(&types.ActivationEvent{EventType: types.ACTIVATION_EVENT, Time: f.tick(), Pid: f.pid, Start: start})
}

func graphJSON(t *testing.T, g schema.Graph) string {
	t.Helper()
	b, err := json.MarshalIndent(g, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
