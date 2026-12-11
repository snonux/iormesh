package schema

// The kernel's restart codes (include/linux/errno.h): what a syscall's
// exit carries when a signal interrupted the call and the kernel has not
// yet decided how it ends. The signal path then runs the call again (a
// second row of the same call follows; after ERESTART_RESTARTBLOCK the
// kernel continues it through restart_syscall) or turns the value into
// EINTR, so no program ever sees one: such a row is the tracer's view of
// the syscall exit, not a result user space got (decision #76, and #7's
// note for the two rows). 515, ENOIOCTLCMD, lies between them and is no
// restart code; internal/c/filter.c has the same four.
const (
	restartSys     = 512 // ERESTARTSYS
	restartNoIntr  = 513 // ERESTARTNOINTR
	restartNoHand  = 514 // ERESTARTNOHAND
	restartByBlock = 516 // ERESTART_RESTARTBLOCK
)

// RestartNames are the names RestartName gives, in the order of their
// numbers.
var RestartNames = []string{"ERESTARTSYS", "ERESTARTNOINTR", "ERESTARTNOHAND", "ERESTART_RESTARTBLOCK"}

// RestartName is the kernel's name of restart code errno (positive, as
// the constants are), "" for any other number. The tracer writes it into
// an event's err, where golang.org/x/sys knows no name for these numbers,
// and the controller's -errno accepts it (internal/query).
func RestartName(errno int64) string {
	switch errno {
	case restartSys:
		return RestartNames[0]
	case restartNoIntr:
		return RestartNames[1]
	case restartNoHand:
		return RestartNames[2]
	case restartByBlock:
		return RestartNames[3]
	}
	return ""
}

// Restarted reports whether ret, a syscall's return value, is a restart
// code: the row of a call the kernel runs again or ends with EINTR.
func Restarted(ret int64) bool { return ret < 0 && RestartName(-ret) != "" }
