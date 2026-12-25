package langs

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// libraryDirs are where the dynamic linkers of the common distributions
// look without being told.
var libraryDirs = []string{"/lib64", "/usr/lib64", "/lib", "/usr/lib", "/usr/local/lib64", "/usr/local/lib",
	"/lib/x86_64-linux-gnu", "/usr/lib/x86_64-linux-gnu", "/lib/aarch64-linux-gnu", "/usr/lib/aarch64-linux-gnu"}

// Finder looks for libraries below root ("/" or a process's /proc/<pid>/root),
// for an executable at path exe there: in its run path, then in the
// system's directories. A library found this way may, in odd set-ups, not be
// the one the process maps; the kernel side then finds none that fits and
// copies the stack instead.
func Finder(root, exe string) LibraryFinder {
	return func(soname string, runpath []string) (io.ReaderAt, error) {
		if strings.ContainsRune(soname, '/') {
			return nil, fmt.Errorf("langs: library name %q", soname)
		}
		origin := filepath.Dir(exe)
		var dirs []string
		for _, d := range runpath {
			d = strings.NewReplacer("$ORIGIN", origin, "${ORIGIN}", origin).Replace(d)
			if filepath.IsAbs(d) {
				dirs = append(dirs, d)
			}
		}
		for _, d := range append(dirs, libraryDirs...) {
			if f, err := OpenRegular(filepath.Join(root, d, soname)); err == nil {
				return f, nil
			}
		}
		return nil, fmt.Errorf("langs: %s: %w", soname, os.ErrNotExist)
	}
}

// OpenRegular opens path for reading if it is a regular file, without
// waiting for whoever else may hold a FIFO or device there: the path can be
// the traced process's choice.
func OpenRegular(path string) (*os.File, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		return nil, errors.Join(fmt.Errorf("%s: not a regular file", path), f.Close())
	}
	return f, nil
}
