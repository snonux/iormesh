package types

// Class is what the kernel says of a process: why it is traced, or what is
// known of its creator (decision #48). The values are hand-kept copies of
// the IORMESH_CLASS_* defines in internal/c/filter.c;
// TestClassMatchesTheBPFDefines fails when they drift apart.
type Class uint32

const (
	// ClassUnknown counts as a target. A fork record has it if the kernel
	// has no traced entry for the creator, which can still be a target's
	// descendant; an exit record if the process has no entry by then. A
	// record of an older object, or with a value not named here, has it too.
	ClassUnknown Class = iota
	// ClassNone is a fork record's only: the creator was certainly not
	// traced, so the child has no class from it.
	ClassNone
	// ClassTarget is a target or a child of one.
	ClassTarget
	// ClassFollowed is a target's local peer (decision #45), or a child of
	// one, or a peer of a peer, and so on.
	ClassFollowed
)

// classShift and classMask are the class's place in scope_flags and
// exit_flags (IORMESH_CLASS_SHIFT).
const (
	classShift = 8
	classMask  = 0xff
)

// classOf is the class in flags.
func classOf(flags uint32) Class {
	if c := Class(flags >> classShift & classMask); c <= ClassFollowed {
		return c
	}
	return ClassUnknown
}

// Flags is the class as scope_flags and exit_flags hold it.
func (c Class) Flags() uint32 { return uint32(c) << classShift }

// Class is the class the kernel gave the child, or a new thread's process.
func (t *TaskNewtaskEvent) Class() Class { return classOf(t.ScopeFlags) }

// Class is the class of the process of the task that exited.
func (p *ProcessExitEvent) Class() Class { return classOf(p.ExitFlags) }
