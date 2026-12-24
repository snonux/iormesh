package ctl

import (
	"context"
	"errors"
	"fmt"
	"time"

	"git.buetow.org/iormesh/internal/segment"
)

// The controller's half of the disk ceiling (decision #85): collect moves
// the servers' traces onto this machine's drive, and build writes what it
// makes of them, so both stop where the tracer does, at
// segment.MaxUsedPercentCeiling. What was not fetched stays on the server,
// whose own watchdog bounds it.

// diskPoll is how often a running fetch looks at the drive: a statfs costs
// microseconds, while a fast network fills the 5% above the ceiling of a
// small drive within half a second (seen at 500 ms: a 265 MB one was full).
const diskPoll = 20 * time.Millisecond

// diskRoom fails with an ERROR naming the numbers when dir's drive (its
// nearest existing parent's, for a directory yet to be made) is at the
// ceiling.
func (e env) diskRoom(dir string) error {
	dir, err := segment.ExistingDir(dir)
	if err != nil {
		return fmt.Errorf("disk check: %w", err)
	}
	err = segment.Watchdog{Dir: dir, Statfs: e.statfs}.Check()
	if errors.Is(err, segment.ErrDiskLimit) {
		return fmt.Errorf("ERROR: %w on this machine: nothing more is written to it; free space "+
			"(iormeshctl prune deletes collected traces)", err)
	}
	return err
}

// whileDiskRoom runs work, which writes into dir, unless the drive is at
// the ceiling, and cancels it once the drive gets there; the error is then
// diskRoom's.
func (e env) whileDiskRoom(ctx context.Context, dir string, work func(context.Context) error) error {
	if err := e.diskRoom(dir); err != nil {
		return err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	watched := make(chan struct{})
	go func() {
		defer close(watched)
		tick := time.NewTicker(diskPoll)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if err := e.diskRoom(dir); err != nil {
					cancel(err)
					return
				}
			}
		}
	}()
	err := work(ctx)
	cancel(nil)
	<-watched
	if cause := context.Cause(ctx); err != nil && errors.Is(cause, segment.ErrDiskLimit) {
		return cause
	}
	return err
}
