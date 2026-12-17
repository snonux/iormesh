package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"slices"
	"syscall"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/agentspool"
	"git.buetow.org/iormesh/internal/hostlayout"
	"git.buetow.org/iormesh/internal/project"
	"git.buetow.org/iormesh/internal/release"
	"git.buetow.org/iormesh/internal/segment"
)

// What uninstall removes of a home (decision #79). A home may be shared,
// with the controller's files or with everything else in a user's
// directory, and an administrator may mount volumes in it. So nothing is
// removed as a tree: each directory iormesh makes loses the files iormesh
// makes there, by name, and goes when that empties it.

// ourTree is what iormesh makes in one directory.
type ourTree struct {
	// files are path.Match patterns of regular files.
	files []string
	// isDir admits the directories iormesh makes there (nil: it makes
	// none), and sub is what it makes in each.
	isDir func(d *os.Root, e fs.DirEntry) bool
	sub   *ourTree
}

// homeEntry is one directory iormesh makes in its home.
type homeEntry struct {
	name string
	ourTree
}

// homeEntries are those the installed tracer can do without.
var homeEntries = []homeEntry{
	{"spool", ourTree{isDir: ourSpool, sub: &ourTree{files: []string{"[0-9]*.ring"}}}},
	{"traces", ourTree{isDir: ourTraces, sub: &projectTree}},
	{"staging", ourTree{files: stagedFiles()}},
	{"lib", ourTree{files: []string{release.AgentFile, upgradeTemp}}},
	{"run", ourTree{files: []string{"follow.lock"}}},
}

// installEntries are the install itself. They go last, and only once
// everything else went, so that a failed uninstall can be run again: the
// binary knows its home by the key beside it (installOf), so it never
// stays without the key.
var installEntries = []homeEntry{
	{"bin", ourTree{files: []string{"iormesh", ".iormesh.new", upgradeTemp}}},
	{"etc", ourTree{files: []string{"minisign.pub", ".minisign.pub.new", "confined-follow-local"}}},
}

// projectTree is what a session writes in its project's directory.
var projectTree = ourTree{
	files: []string{".lock", ".active-*" + segment.Ext, StateFile, "." + StateFile + ".*.tmp"},
	isDir: func(_ *os.Root, e fs.DirEntry) bool { return e.IsDir() && e.Name() == segment.ReadyDir },
	sub:   &ourTree{files: []string{"*" + segment.Ext}},
}

// stagedFiles are what bootstrap and deploy push, each with its signature
// and the temporary name rsync gives it while it arrives.
func stagedFiles() []string {
	var files []string
	for _, name := range []string{"iormesh-linux-amd64", "iormesh-linux-arm64", release.AgentFile, "minisign.pub"} {
		for _, f := range []string{name, name + release.SigSuffix} {
			files = append(files, f, "."+f+".??????")
		}
	}
	return files
}

// ourTraces admits a session's project directory: this user's (root's),
// named by a project label, with the writer's lock or a state in it.
func ourTraces(d *os.Root, e fs.DirEntry) bool {
	if !ownDirEntry(d, e) {
		return false
	}
	for _, f := range []string{".lock", StateFile} {
		if _, err := d.Lstat(e.Name() + "/" + f); err == nil {
			return true
		}
	}
	return false
}

// ourSpool admits a project's spool: this user's, with a spool's mode.
func ourSpool(d *os.Root, e fs.DirEntry) bool {
	fi, err := e.Info()
	return err == nil && ownDirEntry(d, e) && fi.Mode()&(fs.ModePerm|fs.ModeSticky) == agentspool.SpoolMode
}

// ownDirEntry reports whether e is a directory of this user named like a
// project.
func ownDirEntry(d *os.Root, e fs.DirEntry) bool {
	fi, err := d.Lstat(e.Name())
	if err != nil || !fi.IsDir() || !project.Valid(e.Name()) {
		return false
	}
	uid, ok := release.Owner(fi)
	return ok && uid == os.Geteuid()
}

// removeHome removes iormesh's own files of the home at root and then
// root itself, if nothing else is left in it. What stays is named.
// Everything goes through descriptors that never leave root (os.Root),
// whatever links a user who may write there plants meanwhile.
func (c control) removeHome(root string) error {
	fi, err := os.Lstat(root)
	if errors.Is(err, fs.ErrNotExist) {
		_, _ = fmt.Fprintf(c.stdout, "iormesh: nothing to remove: no %s\n", root)
		return nil
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return fmt.Errorf("%s is not a directory (mode %v)", root, fi.Mode())
	}
	if err := c.emptyHome(root); err != nil {
		return err
	}
	switch why, err := kept(os.Remove(root)); {
	case err != nil:
		return err
	case why != "":
		_, _ = fmt.Fprintf(c.stdout, "iormesh: removed iormesh from %s; kept the directory: %s\n", root, why)
	default:
		_, _ = fmt.Fprintf(c.stdout, "iormesh: removed %s\n", root)
	}
	return nil
}

// emptyHome unmounts the spool and removes the homeEntries, going on after
// an error, then the installEntries if there was none.
func (c control) emptyHome(root string) error {
	errs := []error{(tracerHome{Home: hostlayout.Home(root), user: -1}).unmountSpool()}
	d, err := os.OpenRoot(root)
	if err != nil {
		return errors.Join(append(errs, err)...)
	}
	defer func() { _ = d.Close() }()
	for _, e := range homeEntries {
		errs = append(errs, c.removeDir(d, root, e, true))
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	for _, e := range installEntries {
		if err := c.removeDir(d, root, e, true); err != nil {
			return err
		}
	}
	return nil
}

// removeDir empties the directory e of parent, whose path is at, of what is
// iormesh's and removes it if nothing is left. A name that is no directory
// is not iormesh's. Nor is what is mounted on a directory, whose files may
// belong to any other place, unless volume is set: the directories of the
// home itself may be volumes.
func (c control) removeDir(parent *os.Root, at string, e homeEntry, volume bool) error {
	name := at + "/" + e.name
	left := func(why string) { _, _ = fmt.Fprintf(c.stdout, "iormesh: left %s: %s\n", name, why) }
	fi, err := parent.Lstat(e.name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("%s: %w", name, err)
	case !fi.IsDir():
		left("not a directory of iormesh's")
		return nil
	}
	d, err := parent.OpenRoot(e.name)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	defer func() { _ = d.Close() }()
	if !volume {
		mounted, err := isMountPoint(d)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		if mounted {
			left(mountedWhy)
			return nil
		}
	}
	if err := c.empty(d, name, e.ourTree); err != nil {
		return err
	}
	why, err := kept(parent.Remove(e.name))
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if why != "" {
		left(why)
	}
	return nil
}

// empty removes what is t's from d, the directory at name: first its
// directories, going on after an error in one, then, if there was none, its
// files up to the first that fails. They go in the order of their names,
// in which state.json and minisign.pub, by which the next uninstall knows
// the directory or the home, come last.
func (c control) empty(d *os.Root, name string, t ourTree) error {
	entries, err := fs.ReadDir(d.FS(), ".")
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	var errs []error
	for _, e := range entries {
		if t.isDir != nil && t.isDir(d, e) {
			errs = append(errs, c.removeDir(d, name, homeEntry{e.Name(), *t.sub}, false))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return err
	}
	for _, e := range entries {
		if !e.Type().IsRegular() || !t.hasFile(e.Name()) {
			continue
		}
		// A file kept because something is mounted on it keeps its
		// directory, which is then named. One that is gone meanwhile (a
		// collect running beside the uninstall removes segments) is done.
		if _, err := kept(d.Remove(e.Name())); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("%s/%s: %w", name, e.Name(), err)
		}
	}
	return nil
}

// hasFile reports whether one of t's patterns matches name.
func (t ourTree) hasFile(name string) bool {
	return slices.ContainsFunc(t.files, func(pattern string) bool {
		ok, _ := path.Match(pattern, name) // the patterns are constants
		return ok
	})
}

// mountedWhy is why a mount point stays.
const mountedWhy = "something is mounted there"

// kept splits the error of a remove: why the name has to stay, when it
// holds other files or is a mount point, or the error it is.
func kept(err error) (why string, _ error) {
	switch {
	case errors.Is(err, syscall.ENOTEMPTY) || errors.Is(err, syscall.EEXIST):
		return "it holds files that are not iormesh's", nil
	case errors.Is(err, syscall.EBUSY):
		return mountedWhy, nil
	}
	return "", err
}

// isMountPoint reports whether d is the root of a mount. The kernel tells
// it of the open directory since 5.8, also of a bind mount from the same
// file system, which the device number would not show.
func isMountPoint(d *os.Root) (bool, error) {
	f, err := d.Open(".")
	if err != nil {
		return false, err
	}
	defer func() { _ = f.Close() }()
	var st unix.Statx_t
	if err := unix.Statx(int(f.Fd()), "", unix.AT_EMPTY_PATH, 0, &st); err != nil {
		return false, fmt.Errorf("statx: %w", err)
	}
	if st.Attributes_mask&unix.STATX_ATTR_MOUNT_ROOT == 0 {
		return false, errors.New("this kernel does not tell mount points")
	}
	return st.Attributes&unix.STATX_ATTR_MOUNT_ROOT != 0, nil
}
