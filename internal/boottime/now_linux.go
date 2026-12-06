package boottime

import "golang.org/x/sys/unix"

// Now reads CLOCK_BOOTTIME on the kernel's raw clock, in ns.
func Now() (uint64, error) {
	var ts unix.Timespec
	if err := unix.ClockGettime(unix.CLOCK_BOOTTIME, &ts); err != nil {
		return 0, err
	}
	return Raw(uint64(ts.Nano())), nil
}
