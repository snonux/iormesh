package ctl

import (
	"io"
	"slices"
	"sync"
)

// Several hosts at once (decision #82): deploy, ensure, collect, status
// and the identity read before a deploy work on up to env.hosts hosts at
// a time. The hosts are independent — each has its own transport and its
// own deadline (env.onHost) — and one after the other the first session
// of a big mesh traces minutes before the last, every connection opened
// in between seen from one end only. rm stays one host at a time: it
// removes, and an operator reads along.

// hostsAtOnce is how many hosts one command works on at a time. Below
// sshd's default MaxStartups (10), from which on a jump host all these
// connections pass through starts dropping them before authentication.
// deploy -at-once sets another number: attaching costs a host tens of
// CPU seconds, so VMs that share one busy machine start slower together.
const hostsAtOnce = 8

// eachHost runs work(i, e) for every i below n, up to e.hosts at a time,
// and returns when all are done. The env work gets prints through
// hostOutput, so what the terminal shows is what one host after the
// other would print, in the same order. work reports its failures
// itself; whatever it shares with the other hosts it must guard.
func (e env) eachHost(n int, work func(i int, e env)) {
	if e.hosts <= 1 || n <= 1 {
		for i := range n {
			work(i, e)
		}
		return
	}
	out := &hostOutput{held: make([][]heldWrite, n), done: make([]bool, n)}
	slots := make(chan struct{}, e.hosts)
	var wg sync.WaitGroup
	for i := range n {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			defer out.finish(i)
			he := e
			he.stdout, he.stderr = out.writer(i, e.stdout), out.writer(i, e.stderr)
			work(i, he)
		})
	}
	wg.Wait()
}

// hostOutput keeps the output of hosts worked on at once in host order:
// the first host not done yet prints as it goes, so a long run shows
// progress, and what the ones after it print is held until their turn.
type hostOutput struct {
	mu   sync.Mutex
	head int // the host whose output goes straight through
	held [][]heldWrite
	done []bool
}

// heldWrite is one write waiting for its host's turn. stdout's and
// stderr's wait in one list, so their order is kept too.
type heldWrite struct {
	w io.Writer
	p []byte
}

// writer returns host i's w.
func (o *hostOutput) writer(i int, w io.Writer) io.Writer { return hostWriter{o: o, i: i, w: w} }

type hostWriter struct {
	o *hostOutput
	i int
	w io.Writer
}

// Write prints p, or holds a copy of it when it is not the host's turn.
func (h hostWriter) Write(p []byte) (int, error) {
	h.o.mu.Lock()
	defer h.o.mu.Unlock()
	if h.i == h.o.head {
		return h.w.Write(p)
	}
	h.o.held[h.i] = append(h.o.held[h.i], heldWrite{w: h.w, p: slices.Clone(p)})
	return len(p), nil
}

// finish marks host i done and hands the turn on: the hosts done since
// print what they held, up to and including the first that is not done.
// A write failing here has nobody left to report to; the operator's
// terminal is gone.
func (o *hostOutput) finish(i int) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.done[i] = true
	for o.head < len(o.done) && o.done[o.head] {
		o.head++
		if o.head == len(o.done) {
			return
		}
		for _, h := range o.held[o.head] {
			_, _ = h.w.Write(h.p)
		}
		o.held[o.head] = nil
	}
}
