//go:build !linux

package boottime

import "errors"

// Now has no boot clock off Linux: the controller builds there (it never
// calls it), and the tracer does not.
func Now() (uint64, error) {
	return 0, errors.New("boottime: no CLOCK_BOOTTIME on this OS")
}
