package bpf

import (
	"fmt"
	"slices"

	bpf "github.com/aquasecurity/libbpfgo"

	"git.buetow.org/iormesh/internal/tracepoints"
)

// FdFilter is the load-time value of IORMESH_FD_FILTER (internal/c/flags.h,
// fdfilter.c): whether, and how, the handlers of the calls any descriptor
// can make (tracepoints.FdFilteredSyscalls) drop the ones not on a socket.
type FdFilter uint32

// The filter's bits, fdfilter.c's IORMESH_FD_FILTER_*.
const (
	// FdFilterOff sends every call: a run that traces files.
	FdFilterOff FdFilter = 0
	// FdFilterSockets drops a call whose descriptor is surely no socket.
	FdFilterSockets FdFilter = 1
	// FdFilterPipes, with FdFilterSockets, keeps FIFOs too: the ipc
	// family sees a pipe's data through read, write and close.
	FdFilterPipes FdFilter = 2
	// FdFilterTestProbe, with FdFilterSockets, makes the kernel side take
	// its probe-read walk although the kernel has the typed one: the root
	// test's way to run the walk of kernels before 6.2 (task gv4). Never
	// set otherwise.
	FdFilterTestProbe FdFilter = 4
)

// FdFilterFor is the filter of a run of the given families (decision #72):
// off while the file family is traced; without it, sockets only, and
// pipes as well when the ipc family is on.
func FdFilterFor(families []tracepoints.TraceFamily) FdFilter {
	if tracepoints.TracesFiles(families) {
		return FdFilterOff
	}
	f := FdFilterSockets
	if slices.Contains(families, tracepoints.FamilyIPC) {
		f |= FdFilterPipes
	}
	return f
}

// setFdFilter sets the object's IORMESH_FD_FILTER before the load
// (setGlobals): the handlers read it as a constant, so with the filter off
// the verifier prunes the walk.
func setFdFilter(m *bpf.Module, f FdFilter) error {
	if err := m.InitGlobalVariable("IORMESH_FD_FILTER", uint32(f)); err != nil {
		return fmt.Errorf("set IORMESH_FD_FILTER: %w", err)
	}
	return nil
}
