package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

// tracerType is the SELinux type of a binary systemd may exec.
const tracerType = "bin_t"

// labelTracer gives the installed tracer at path the type bin_t where
// SELinux is on: start runs it as a unit, and systemd may not exec a file
// labelled like a home directory's (user_home_t, decision #79). It changes
// the label's type only, as chcon -t does; a restorecon over the home
// undoes it until the next upgrade, unless the host's policy names the path
// (semanage fcontext).
func labelTracer(path string) error {
	if _, err := os.Stat("/sys/fs/selinux/enforce"); err != nil {
		return nil // SELinux is off
	}
	return setLabelType(path, tracerType)
}

// setLabelType sets the type field of path's SELinux label to typ.
func setLabelType(path, typ string) error {
	fail := func(err error) error {
		return fmt.Errorf("label %s %s, without which SELinux keeps systemd from running it: %w "+
			"(as root: chcon -t %s %s)", path, typ, err, typ, path)
	}
	buf := make([]byte, 256)
	n, err := unix.Getxattr(path, selinuxXattr, buf)
	if err != nil {
		return fail(err)
	}
	label, ok := withLabelType(strings.TrimRight(string(buf[:n]), "\x00"), typ)
	if !ok {
		return fail(errors.New("it has no SELinux label to change"))
	}
	if err := unix.Setxattr(path, selinuxXattr, append([]byte(label), 0), 0); err != nil {
		return fail(err)
	}
	return nil
}

// withLabelType is label, user:role:type:level, with the type typ.
func withLabelType(label, typ string) (string, bool) {
	f := strings.SplitN(label, ":", 4)
	if len(f) < 3 {
		return "", false
	}
	f[2] = typ
	return strings.Join(f, ":"), true
}
