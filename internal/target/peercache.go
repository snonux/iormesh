package target

import (
	"net/netip"
	"time"
)

// What a PeerResolver remembers between rounds, so a busy process costs
// few reads (decision #45). Everything expires and is bounded; a cache
// that is full is emptied, which only costs reads.

const (
	// remoteFor is how long an address found to be remote stays so without
	// its namespace's addresses being read again. Only remote answers are
	// remembered. So an address that moved away counts as remote at once,
	// one no connection went to counts as local at once, and one that was
	// remote and is added later counts after remoteFor.
	remoteFor = time.Second
	// failedFor is how long a failed lookup is not repeated for the same
	// process: long enough that a kernel service's client costs no scan
	// per connect, short enough to find a service that starts.
	failedFor = time.Second
	// listenerFor is how long a listener's holders are used without a
	// search, which alone finds a process that came to hold it since.
	listenerFor = 10 * time.Second
	// maxListeners bounds the listeners remembered, maxFailed the
	// failures and the remote addresses, each.
	maxListeners = 256
	maxFailed    = 1024
)

// listener is what a search found of a listening socket, and until when
// that counts. Its holders are checked again at each use.
type listener struct {
	holders []Holder
	until   time.Time
}

// remoteKey is an address as one network namespace sees it.
type remoteKey struct {
	ns   string
	addr netip.Addr
}

// failKey is a lookup that failed: the process that asked, as one
// incarnation, and the socket (by inode) or the server it asked about.
// Another process is never answered with its failure.
type failKey struct {
	PID     uint32
	StartNS uint64
	what    string
}

// failures are recent failures, and why.
type failures struct {
	why map[failKey]failure
	now func() time.Time
}

type failure struct {
	until time.Time
	err   error
}

// get returns why k failed, nil if it is not known to have.
func (f *failures) get(k failKey) error {
	if w, ok := f.why[k]; ok && f.now().Before(w.until) {
		return w.err
	}
	return nil
}

// put remembers that k failed with err, if it did.
func (f *failures) put(k failKey, err error) {
	if err != nil {
		f.why = bounded(f.why, maxFailed)
		f.why[k] = failure{until: f.now().Add(failedFor), err: err}
	}
}

// bounded returns m, emptied if it holds limit entries.
func bounded[K comparable, V any](m map[K]V, limit int) map[K]V {
	if len(m) >= limit {
		clear(m)
	}
	return m
}
