package stacks

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"

	"git.buetow.org/iormesh/internal/boottime"
	"git.buetow.org/iormesh/internal/schema"
	"git.buetow.org/iormesh/internal/target"
)

// image names one process image: a process incarnation between two execs.
// tag is the image's mm->arg_start as the stack record carries it and
// /proc/<pid>/stat shows it (field 48): an exec draws a new one, so the
// tag, not the order in which the tracer hears of execs, says which
// image a record's addresses belong to.
type image struct {
	pid uint32
	inc uint64
	tag uint64
}

// snapshot is what the cache knows of one image: its executable
// mappings, each with the module key of the file the tracer opened for it,
// and the addresses no mapping covered even after a re-read (a bad frame,
// or code since unmapped), so they do not make every later stack re-read
// the maps.
type snapshot struct {
	maps   []mapping
	exe    string // the executable's path, as maps names it
	missed map[uint64]bool
}

// mapsCache keeps each image's mappings, read from /proc/<pid>/maps on
// the correlator's goroutine at the image's first stack (docs/schema.md,
// "Native stacks"). That read races the process: once it exited or
// exec'd, its maps are gone or another image's, so it is done as early as
// userspace can, and it is believed only when /proc/<pid>/stat shows the
// record's incarnation and image tag both before and after it. The slow
// part — parsing ELF files — is left to the resolver, off the hot path. A
// snapshot is kept until the process execs or exits (forget); an address
// it does not cover re-reads the maps once while the image lives.
//
// The mapped files are opened here too, through /proc/<pid>/map_files —
// the file object the mapping holds, with no path lookup the traced
// process could steer (a swapped component, a FIFO, a symlink that
// /proc/<pid>/root would resolve against the host's root) — non-blocking,
// and only regular files are kept. They are handed to the resolver open,
// once per module key for the session.
type mapsCache struct {
	procRoot string
	images   map[image]*snapshot
	opened   map[string]bool // module keys already handed to the resolver
	// unwinds are the unwind tables of the files opened since a stack copy
	// first arrived (wantUnwind; unwind.go), by module key; nil for a file
	// without one.
	unwinds    map[string]*unwindTable
	wantUnwind bool
	// files are opened files no job has taken yet, and gone says that the
	// process of the stack being unwound had exited.
	files map[string]*os.File
	gone  bool
}

// keep holds newly opened files for the next job.
func (c *mapsCache) keep(files map[string]*os.File) {
	if c.files == nil {
		c.files = files
		return
	}
	maps.Copy(c.files, files)
}

// takeFiles hands over the kept files.
func (c *mapsCache) takeFiles() map[string]*os.File {
	files := c.files
	c.files = nil
	return files
}

// exeOf is the path of img's executable, "" when its maps were never read.
func (c *mapsCache) exeOf(img image) string {
	if s := c.images[img]; s != nil {
		return s.exe
	}
	return ""
}

// resolver turns addresses into frames against a snapshot and the ELF
// files it maps. It runs on the table's worker goroutine and is best
// effort: whatever it cannot read leaves the frame with less detail. ELF
// files are parsed once per module key, from the file mapsCache opened.
type resolver struct {
	modules map[string]*module // nil = unreadable
	open    int                // modules whose file is kept open for its lines
	debug   int64              // bytes of debug information loaded
}

// maxOpen bounds the files kept open until their line information is needed;
// a module beyond it has function names only.
const maxOpen = 256

// close closes the files nobody needed.
func (r *resolver) close() {
	for _, m := range r.modules {
		if m != nil {
			m.close()
		}
	}
}

// add parses newly opened files. A module keeps its file for later
// (lookup); an unreadable one's is closed.
func (r *resolver) add(files map[string]*os.File) {
	for key, f := range files {
		m := safeReadModule(f)
		r.modules[key] = m
		if m == nil {
			_ = f.Close()
			continue
		}
		if m.file = f; r.open >= maxOpen {
			m.close()
			m.src = &source{seen: map[uint64][]schema.CodeFrame{}}
			continue
		}
		r.open++
	}
}

func newMapsCache(procRoot string) *mapsCache {
	return &mapsCache{procRoot: procRoot, images: map[image]*snapshot{}, opened: map[string]bool{},
		unwinds: map[string]*unwindTable{}}
}

func newResolver() *resolver {
	return &resolver{modules: map[string]*module{}}
}

// snapshot returns img's mappings, (re-)reading them while img is the
// process's current image when they are missing or miss one of ips not
// already known to be uncovered, and the newly opened module files (the
// caller passes them to the resolver, which closes them). Without a
// trustworthy read the image keeps the mappings it had; if it had none
// they are nil and every frame stays a bare address.
//
// exited is true for exactly the stacks Stats.Exited counts: the image
// has no mappings, and the read that would have got them was refused
// because the process was gone (imageGone). A refused re-read of an image
// that has mappings is not one, even if the process is gone by now: its
// stack is symbolized from the mappings read while it lived, and only the
// addresses they do not cover stay bare (the reviewer's case of task
// ku4).
func (c *mapsCache) snapshot(img image, ips []uint64) (maps []mapping, files map[string]*os.File, exited bool) {
	snap := c.images[img]
	if snap != nil && !snap.lacks(ips) {
		return snap.maps, nil, false
	}
	maps, files, st := c.read(img)
	if st != imageCurrent {
		if snap == nil {
			return nil, nil, st == imageGone
		}
		snap.remember(ips)
		return snap.maps, nil, false
	}
	exe, _ := os.Readlink(c.procPath(img.pid, "exe"))
	snap = &snapshot{maps: maps, exe: exe, missed: map[uint64]bool{}}
	snap.remember(ips)
	c.images[img] = snap
	return maps, files, false
}

// read reads img's maps and opens their files, if img is the process's
// current image before and after: the state is imageCurrent then. Any
// other state is a refused read with nothing opened, and says why:
// imageGone (exited, pid reused), imageReplaced (exec'd) or
// imageUnreadable. The caller counts imageGone (snapshot): that is the
// tracer being slower than the process, which no code of the tracer can
// undo, and a run's summary reports it so a test or an operator can tell
// it from a bug.
//
// A maps file that cannot be read is judged by a second look at stat: a
// process reaped between the first look and the open (ENOENT, or ESRCH
// from a read racing the exit) is as gone as one reaped before, and only
// a process still running its image is imageUnreadable. Without that
// second look the stack was bare and uncounted (task ku4).
//
// A record without an image tag (0: the kernel read no mm->arg_start when
// it took the stack, internal/c/stack.c) names no image /proc could
// confirm, so it is refused as imageUnreadable without a look at /proc
// and never counted as exited, whether its process still runs or not.
//
// The files' module keys count as handed to the resolver only on an
// accepted read: a refused one closes them unused, so a later image
// mapping the same file opens it again rather than leaving it
// unsymbolized for the session.
func (c *mapsCache) read(img image) ([]mapping, map[string]*os.File, imageState) {
	if img.tag == 0 {
		return nil, nil, imageUnreadable
	}
	if st := c.state(img); st != imageCurrent {
		return nil, nil, st
	}
	data, err := os.ReadFile(c.procPath(img.pid, "maps"))
	if err != nil {
		if st := c.state(img); st != imageCurrent {
			return nil, nil, st
		}
		return nil, nil, imageUnreadable
	}
	maps := parseMaps(data)
	files := c.openFiles(img.pid, maps)
	if st := c.state(img); st != imageCurrent {
		closeAll(files)
		return nil, nil, st
	}
	for key := range files {
		c.opened[key] = true
	}
	return maps, files, imageCurrent
}

// imageState is what /proc says of an image right now (state), or why its
// maps were not read (read).
type imageState int

const (
	// imageCurrent: the process still runs this image.
	imageCurrent imageState = iota
	// imageReplaced: the process runs, but another image (it exec'd).
	imageReplaced
	// imageGone: the process exited (no stat, or a zombie, whose mm and
	// so arg_start are gone: stat shows 0) or its pid was reused.
	imageGone
	// imageUnreadable: nothing says the process is gone, yet its maps
	// cannot be read: the record carries no image tag, or the maps file
	// of the running image fails to open or read (hidden from the
	// tracer). Only read returns it.
	imageUnreadable
)

// state reports whether pid still runs img: the same incarnation (start
// time) and the same image tag.
func (c *mapsCache) state(img image) imageState {
	line, err := os.ReadFile(c.procPath(img.pid, "stat"))
	if err != nil {
		return imageGone
	}
	st, err := target.ParseStat(line)
	switch {
	case err != nil:
		return imageGone
	case boottime.Raw(st.StartNS) != img.inc, st.ArgStart == 0:
		return imageGone
	case st.ArgStart != img.tag:
		return imageReplaced
	}
	return imageCurrent
}

// forget drops pid's snapshots: it exec'd or exited.
func (c *mapsCache) forget(pid uint32) {
	for img := range c.images {
		if img.pid == pid {
			delete(c.images, img)
		}
	}
}

// openFiles sets each file mapping's module key and returns the files not
// handed to the resolver before, one per module key: mappings of one file
// share the open. It does not mark them handed out — read does, once the
// read is accepted.
func (c *mapsCache) openFiles(pid uint32, maps []mapping) map[string]*os.File {
	var files map[string]*os.File
	byMapping := map[string]string{} // maps-line identity → module key
	for i := range maps {
		m := &maps[i]
		if !m.isFile() {
			continue
		}
		if key, ok := byMapping[m.ident()]; ok {
			m.mod = key
			continue
		}
		f, key, err := openMapped(c.procPath(pid, "map_files"), *m)
		if err != nil {
			continue
		}
		byMapping[m.ident()], m.mod = key, key
		if _, ok := c.unwinds[key]; !ok && c.wantUnwind {
			c.unwinds[key] = loadUnwind(f)
		}
		if c.opened[key] || files[key] != nil { // handed out, or opened by another maps line
			_ = f.Close()
			continue
		}
		if files == nil {
			files = map[string]*os.File{}
		}
		files[key] = f
	}
	return files
}

func (c *mapsCache) procPath(pid uint32, name string) string {
	return filepath.Join(c.procRoot, strconv.FormatUint(uint64(pid), 10), name)
}

// lacks reports whether ips holds an address neither the mappings nor the
// known misses cover.
func (s *snapshot) lacks(ips []uint64) bool {
	for _, ip := range ips {
		if _, ok := find(s.maps, ip); !ok && !s.missed[ip] {
			return true
		}
	}
	return false
}

// remember records the addresses of ips the mappings do not cover.
func (s *snapshot) remember(ips []uint64) {
	for _, ip := range ips {
		if _, ok := find(s.maps, ip); !ok {
			s.missed[ip] = true
		}
	}
}

// openMapped opens the file behind mapping m through dir
// (/proc/<pid>/map_files), non-blocking, and returns it with its module
// key, or an error for anything but a regular file. The key is device,
// inode, size and modification time of the opened file: an inode number
// reused by a later file, or a file rewritten in place, is another module.
func openMapped(dir string, m mapping) (*os.File, string, error) {
	path := filepath.Join(dir, fmt.Sprintf("%x-%x", m.start, m.end))
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NONBLOCK|unix.O_CLOEXEC|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, "", err
	}
	f := os.NewFile(uintptr(fd), path)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil || st.Mode&unix.S_IFMT != unix.S_IFREG {
		_ = f.Close()
		return nil, "", fmt.Errorf("%s: not a regular file", path)
	}
	key := fmt.Sprintf("%d:%d:%d:%d.%d", st.Dev, st.Ino, st.Size, st.Mtim.Sec, st.Mtim.Nsec)
	return f, key, nil
}

// frames symbolizes ips, innermost first, against the snapshot maps,
// parsing files first (taking ownership).
func (r *resolver) frames(maps []mapping, files map[string]*os.File, ips []uint64) []schema.StackFrame {
	r.add(files)
	frames := make([]schema.StackFrame, len(ips))
	for i, ip := range ips {
		frames[i] = schema.StackFrame{Addr: "0x" + strconv.FormatUint(ip, 16)}
		if m, ok := find(maps, ip); ok {
			r.fill(&frames[i], m, ip, i == 0)
		}
	}
	return frames
}

// fill adds module, offset, build id and symbol to a frame in mapping m.
// Every frame but the innermost holds a return address, the instruction
// after the call, which may already lie in the next function; its symbol
// is looked up one byte earlier, as unwinders do. Offset stays the
// address's own.
func (r *resolver) fill(f *schema.StackFrame, m mapping, ip uint64, innermost bool) {
	f.Module = m.path
	if !m.isFile() {
		return
	}
	off := ip - m.start + m.pgoff
	f.Offset = &off
	mod := r.modules[m.mod]
	if mod == nil {
		return
	}
	f.BuildID = mod.buildID
	lookup := off
	if !innermost && lookup > 0 {
		lookup--
	}
	f.Symbol = mod.symbolize(lookup)
}

func closeAll(files map[string]*os.File) {
	for _, f := range files {
		_ = f.Close()
	}
}
