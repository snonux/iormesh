package bpf

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

// TestStopFollowedOrder (decision #53): StopFollowed sets the switch, and
// only then waits for the grace period (the barrier), so that every
// program that saw the switch open has ended when it returns. A switch
// that was not set, for want of a bound or by an error, has no barrier
// and is an error: the session must not take the mark that follows for
// one behind the followed processes' records. A failed barrier is an
// error too.
func TestStopFollowedOrder(t *testing.T) {
	for name, tc := range map[string]struct {
		ret        uint32
		opErr      error
		barrierErr error
		steps      []string
		wantErr    string
	}{
		"set":        {ret: 1, steps: []string{"switch", "barrier"}},
		"no bound":   {ret: 0, steps: []string{"switch"}, wantErr: "no bound"},
		"op fails":   {opErr: errors.New("test run"), steps: []string{"switch"}, wantErr: "test run"},
		"no barrier": {ret: 1, barrierErr: errors.New("grace"), steps: []string{"switch", "barrier"}, wantErr: "grace"},
	} {
		var steps []string
		err := stopFollowed(func() (uint32, error) {
			steps = append(steps, "switch")
			return tc.ret, tc.opErr
		}, func() error {
			steps = append(steps, "barrier")
			return tc.barrierErr
		})
		if !slices.Equal(steps, tc.steps) {
			t.Errorf("%s: steps %v, want %v", name, steps, tc.steps)
		}
		switch {
		case tc.wantErr == "" && err != nil:
			t.Errorf("%s: %v", name, err)
		case tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)):
			t.Errorf("%s: error %v, want one with %q", name, err, tc.wantErr)
		}
	}
}
