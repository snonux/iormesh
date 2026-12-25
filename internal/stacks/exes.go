package stacks

import (
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/langs"
	"git.buetow.org/iormesh/internal/types"
)

// Describer answers the kernel side's question what an executable is
// (types.LangExeEvent, decision #90): internal/bpf's SetLang and ForgetLang.
type Describer interface {
	SetLang(ino, dev uint64, w langs.Words) error
	ForgetLang(ino, dev uint64) error
}

// exeQueue bounds the executables waiting to be described. One that finds
// it full is asked about again at its next syscall.
const exeQueue = 256

// exes describes executables on a goroutine of its own: reading a 50 MB
// interpreter's symbols must not hold up the correlator.
type exes struct {
	procRoot string
	to       Describer
	warn     func(string)
	jobs     chan exeJob
	wg       sync.WaitGroup
}

type exeJob struct {
	file     *os.File
	path     string // in the process's own root
	root     string
	ino, dev uint64
	pid      uint32
}

func newExes(procRoot string, to Describer, warn func(string)) *exes {
	e := &exes{procRoot: procRoot, to: to, warn: warn, jobs: make(chan exeJob, exeQueue)}
	e.wg.Go(func() {
		for j := range e.jobs {
			e.describe(j)
		}
	})
	return e
}

func (e *exes) close() {
	close(e.jobs)
	e.wg.Wait()
}

// ask queues the executable r's process runs. It is opened here, before the
// process can exit. A process gone already leaves the kernel side to ask
// again when another one runs the same executable.
func (e *exes) ask(r *types.LangExeEvent) {
	dir := filepath.Join(e.procRoot, strconv.FormatUint(uint64(r.Pid), 10))
	link := filepath.Join(dir, "exe")
	name, err := os.Readlink(link)
	if err == nil {
		var f *os.File
		if f, err = langs.OpenRegular(link); err == nil {
			if !sameInode(f, r.Ino) {
				_ = f.Close() // it exec'd meanwhile
			} else {
				select {
				case e.jobs <- exeJob{file: f, path: name, root: filepath.Join(dir, "root"), ino: r.Ino, dev: r.Dev, pid: r.Pid}:
					return
				default:
					_ = f.Close()
				}
			}
		}
	}
	_ = e.to.ForgetLang(r.Ino, r.Dev)
}

func sameInode(f *os.File, ino uint64) bool {
	var st unix.Stat_t
	return unix.Fstat(int(f.Fd()), &st) == nil && st.Ino == ino
}

func (e *exes) describe(j exeJob) {
	defer func() { _ = j.file.Close() }()
	info, err := langs.Describe(j.file, j.path, langs.Finder(j.root, j.path))
	if err != nil {
		return // no program we can read: the zero entry, stack copies, stays
	}
	if info.Note != "" && e.warn != nil {
		e.warn("pid " + strconv.FormatUint(uint64(j.pid), 10) + " (" + j.path + "): no " + info.Lang +
			" stacks, its native ones instead: " + info.Note)
	}
	_ = e.to.SetLang(j.ino, j.dev, info.Words)
}

// interpreters are where hosts keep the interpreters whose programs are often
// over before a question about them is answered.
var interpreters = []string{"/bin/bash", "/usr/bin/bash", "/usr/local/bin/bash",
	"/usr/bin/python3*", "/usr/local/bin/python3*", "/usr/libexec/platform-python3*",
	"/usr/bin/ruby*", "/usr/local/bin/ruby*"}

// DescribeInterpreters tells to about the interpreters installed on this
// host before any process asks, and returns how many it found. A file
// system whose device numbers stat reports differently (btrfs) makes the
// entry useless, not wrong: the process then asks.
func DescribeInterpreters(to Describer) int {
	seen := map[[2]uint64]bool{}
	for _, pattern := range interpreters {
		paths, _ := filepath.Glob(pattern)
		for _, p := range paths {
			describeInstalled(to, p, seen)
		}
	}
	return len(seen)
}

func describeInstalled(to Describer, path string, seen map[[2]uint64]bool) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return
	}
	f, err := langs.OpenRegular(real)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	var st unix.Stat_t
	if unix.Fstat(int(f.Fd()), &st) != nil {
		return
	}
	key := [2]uint64{st.Ino, kernelDev(st.Dev)}
	if seen[key] {
		return
	}
	info, err := langs.Describe(f, real, langs.Finder("/", real))
	if err != nil || info.Words[0] == langs.KindCopy {
		return
	}
	if to.SetLang(key[0], key[1], info.Words) == nil {
		seen[key] = true
	}
}

// kernelDev is stat's device number as the kernel holds it (MKDEV).
func kernelDev(dev uint64) uint64 {
	return uint64(unix.Major(dev))<<20 | uint64(unix.Minor(dev))
}
