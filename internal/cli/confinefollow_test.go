package cli

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain keeps every test of the package off the real setting file
// (decision #59): defaultConfinement reads it through confinedFollowFS,
// which here finds nothing, so neither the machine's home nor a setting
// its root wrote changes a test.
func TestMain(m *testing.M) {
	confinedFollowFS = settingFS{
		lstat: func(string) (os.FileInfo, error) { return nil, fs.ErrNotExist },
		open:  func(string, int) ([]byte, os.FileInfo, error) { return nil, nil, fs.ErrNotExist },
	}
	os.Exit(m.Run())
}

// fakeInfo is a file's info as lstat or fstat gives it, with its owner.
type fakeInfo struct {
	mode     os.FileMode
	uid, gid uint32
	ino      uint64
}

func (f fakeInfo) Name() string       { return "x" }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() os.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return &syscall.Stat_t{Uid: f.uid, Gid: f.gid, Ino: f.ino, Dev: 1} }

// settingTree is a fake file system holding the setting: infos by path,
// the file's content, and what open finds (opened, if set, else the
// file's own info, as without a swap).
type settingTree struct {
	infos   map[string]fakeInfo
	content string
	opened  *fakeInfo
	openErr error
}

const settingPath = "/opt/iormesh/etc/confined-follow-local"

// rootTree is the setting as root writes it: every directory root's and
// 0755, the file root:root, 0644, saying "on".
func rootTree() *settingTree {
	dir := fakeInfo{mode: fs.ModeDir | 0o755}
	return &settingTree{content: "on\n", infos: map[string]fakeInfo{
		"/": dir, "/opt": dir, "/opt/iormesh": dir, "/opt/iormesh/etc": dir,
		settingPath: {mode: 0o644, ino: 7},
	}}
}

func (s *settingTree) fs() settingFS {
	return settingFS{
		lstat: func(p string) (os.FileInfo, error) {
			fi, ok := s.infos[p]
			if !ok {
				return nil, fs.ErrNotExist
			}
			return fi, nil
		},
		open: func(p string, n int) ([]byte, os.FileInfo, error) {
			if s.openErr != nil {
				return nil, nil, s.openErr
			}
			fi := s.infos[p]
			if s.opened != nil {
				fi = *s.opened
			}
			data := s.content
			if len(data) > n {
				data = data[:n]
			}
			return []byte(data), fi, nil
		},
	}
}

// TestFollowSettingOn: root's file in root's directories, saying "on"
// with or without white space, allows following; a sticky directory
// above the file's own (as /tmp is) does not keep it from it.
func TestFollowSettingOn(t *testing.T) {
	for name, change := range map[string]func(*settingTree){
		"as written":         func(*settingTree) {},
		"white space":        func(s *settingTree) { s.content = "  on \n\n" },
		"read-only file":     func(s *settingTree) { s.infos[settingPath] = fakeInfo{mode: 0o400, ino: 7} },
		"sticky above":       func(s *settingTree) { s.infos["/opt"] = fakeInfo{mode: fs.ModeDir | fs.ModeSticky | 0o1777} },
		"dir with a group":   func(s *settingTree) { s.infos["/opt/iormesh/etc"] = fakeInfo{mode: fs.ModeDir | 0o750, gid: 10} },
		"64 bytes in all":    func(s *settingTree) { s.content = "on" + strings.Repeat(" ", 62) },
		"tab and no newline": func(s *settingTree) { s.content = "\ton" },
	} {
		tree := rootTree()
		change(tree)
		got := readFollowSetting(settingPath, tree.fs())
		if !got.on || got.why != "" || got.path != settingPath {
			t.Errorf("%s: %+v, want on", name, got)
		}
	}
}

// TestFollowSettingOff: every state but root's file saying "on" is off,
// and the verdict names what is wrong.
func TestFollowSettingOff(t *testing.T) {
	dir := func(mode os.FileMode, uid uint32) fakeInfo { return fakeInfo{mode: fs.ModeDir | mode, uid: uid} }
	cases := []struct {
		name   string
		change func(*settingTree)
		why    string
	}{
		{"missing", func(s *settingTree) { delete(s.infos, settingPath) }, "missing"},
		{"no directory", func(s *settingTree) { delete(s.infos, "/opt/iormesh/etc") }, "/opt/iormesh/etc is unreadable"},
		{"empty", func(s *settingTree) { s.content = "" }, `does not say "on"`},
		{"off", func(s *settingTree) { s.content = "off\n" }, `does not say "on"`},
		{"yes", func(s *settingTree) { s.content = "yes" }, `does not say "on"`},
		{"on twice", func(s *settingTree) { s.content = "on\non\n" }, `does not say "on"`},
		{"too long", func(s *settingTree) { s.content = "on" + strings.Repeat(" ", 63) }, "longer than 64 bytes"},
		{"unreadable", func(s *settingTree) { s.openErr = fs.ErrPermission }, "unreadable"},
		{"fifo", func(s *settingTree) { s.infos[settingPath] = fakeInfo{mode: fs.ModeNamedPipe | 0o644} }, "not a regular file"},
		{"dir is a file", func(s *settingTree) { s.infos["/opt/iormesh/etc"] = fakeInfo{mode: 0o644} }, "/opt/iormesh/etc is not a directory"},
		{"other world-writable dir", func(s *settingTree) { s.infos["/opt"] = dir(0o777, 0) }, "/opt is writable"},
		{"sticky own dir", func(s *settingTree) { s.infos["/opt/iormesh/etc"] = dir(fs.ModeSticky|0o777, 0) }, "/opt/iormesh/etc is writable"},
		{"root not root's", func(s *settingTree) { s.infos["/"] = dir(0o755, 1000) }, "/ is not root's"},
		{"swapped while read", func(s *settingTree) { s.opened = &fakeInfo{mode: 0o644, ino: 8} }, "changed while it was read"},
		{"chowned while read", func(s *settingTree) { s.opened = &fakeInfo{mode: 0o644, ino: 7, uid: 1000} }, "not root:root"},
		{"chmodded while read", func(s *settingTree) { s.opened = &fakeInfo{mode: 0o666, ino: 7} }, "writable by group or others"},
	}
	for _, c := range cases {
		tree := rootTree()
		c.change(tree)
		got := readFollowSetting(settingPath, tree.fs())
		if got.on || !strings.Contains(got.why, c.why) {
			t.Errorf("%s: %+v, want off because %q", c.name, got, c.why)
		}
	}
	for _, p := range []string{"etc/iormesh/x", "/etc/../etc/iormesh/x", ""} {
		if got := readFollowSetting(p, rootTree().fs()); got.on || !strings.Contains(got.why, "clean absolute") {
			t.Errorf("path %q: %+v, want off", p, got)
		}
	}
}

// TestFollowSettingUnprivileged: what an unprivileged user can make —
// their own file, a file in their own directory, a symlink to a root file
// that says "on", a group- or world-writable file or directory they can
// write into — never turns following on.
func TestFollowSettingUnprivileged(t *testing.T) {
	const user = 1000
	cases := map[string]func(*settingTree){
		"the user's file":           func(s *settingTree) { s.infos[settingPath] = fakeInfo{mode: 0o644, uid: user, gid: user} },
		"root's file, user's group": func(s *settingTree) { s.infos[settingPath] = fakeInfo{mode: 0o644, gid: user} },
		"group-writable file":       func(s *settingTree) { s.infos[settingPath] = fakeInfo{mode: 0o664, ino: 7} },
		"world-writable file":       func(s *settingTree) { s.infos[settingPath] = fakeInfo{mode: 0o646, ino: 7} },
		"symlinked file":            func(s *settingTree) { s.infos[settingPath] = fakeInfo{mode: fs.ModeSymlink | 0o777} },
		"symlinked directory": func(s *settingTree) {
			s.infos["/opt/iormesh/etc"] = fakeInfo{mode: fs.ModeSymlink | 0o777}
		},
		"symlinked /opt":       func(s *settingTree) { s.infos["/opt"] = fakeInfo{mode: fs.ModeSymlink | 0o777} },
		"the user's directory": func(s *settingTree) { s.infos["/opt/iormesh/etc"] = fakeInfo{mode: fs.ModeDir | 0o755, uid: user} },
		"group-writable dir":   func(s *settingTree) { s.infos["/opt/iormesh/etc"] = fakeInfo{mode: fs.ModeDir | 0o775} },
		"world-writable /opt":  func(s *settingTree) { s.infos["/opt"] = fakeInfo{mode: fs.ModeDir | 0o757} },
	}
	for name, change := range cases {
		tree := rootTree()
		change(tree)
		if got := readFollowSetting(settingPath, tree.fs()); got.on || got.why == "" {
			t.Errorf("%s: %+v, want off and why", name, got)
		}
	}
}

// TestFollowSettingRealFiles: on the real file system, a file the test
// does not let root own is off, a symlink to a good file is off, and a
// FIFO neither blocks the open nor counts. As root the test hands its file
// to nobody (65534) first, so it proves the same either way.
func TestFollowSettingRealFiles(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "setting")
	if err := os.WriteFile(file, []byte("on\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 {
		if err := os.Chown(file, 65534, 65534); err != nil {
			t.Fatal(err)
		}
	}
	if got := readFollowSetting(file, hostSettingFS); got.on || got.why == "" {
		// As non-root the temp dir is not root's either, so this proves a
		// path not root's is off; as root, a file not root's.
		t.Errorf("a file or its path not root's: %+v, want off", got)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(file, link); err != nil {
		t.Fatal(err)
	}
	if _, _, err := openNoFollow(link, 8); !errors.Is(err, syscall.ELOOP) {
		t.Errorf("open of a symlink: %v, want ELOOP", err)
	}
	fifo := filepath.Join(dir, "fifo")
	if err := syscall.Mkfifo(fifo, 0o644); err != nil {
		t.Fatal(err)
	}
	data, fi, err := openNoFollow(fifo, 8)
	if err != nil || fi == nil || fi.Mode().IsRegular() || len(data) != 0 {
		t.Errorf("open of a FIFO: %q, %v, %v; want its info and nothing read", data, fi, err)
	}
}

// onSetting is a setting that allows following, as root wrote it.
var onSetting = followSetting{on: true, path: settingPath}

// TestFollowConfinedAllowed: with root's setting on, a confined session
// follows as a plain run does: by default, as -follow-local and its limits
// ask, and not with -follow-local=false or where the run's default was off
// (a container). The start line names the setting.
func TestFollowConfinedAllowed(t *testing.T) {
	k := confinement{traceRoot: defaultTraceDir, spoolRoot: defaultSpoolRoot, agent: installedAgent, follow: onSetting}
	base := runConfig{project: "p", traceDir: defaultTraceDir, followLocal: true}
	set, limited := base, base
	set.followLocalSet = true
	limited.followHops, limited.followMax = 2, 5
	for name, cfg := range map[string]runConfig{"default": base, "-follow-local": set, "limits": limited} {
		got, err := k.apply(cfg)
		if err != nil || !got.followLocal || !strings.Contains(followText(got), "root allows it under start or sudo: "+settingPath) {
			t.Errorf("%s: %q, %v; want following, naming the setting", name, followText(got), err)
		}
	}
	optOut := runConfig{project: "p", traceDir: defaultTraceDir, followLocalSet: true}
	inContainer := runConfig{project: "p", traceDir: defaultTraceDir, followOff: "inside a container (x)"}
	for name, cfg := range map[string]runConfig{"-follow-local=false": optOut, "container": inContainer} {
		if got, err := k.apply(cfg); err != nil || got.followLocal || got.followOff != cfg.followOff || got.followOn != "" {
			t.Errorf("%s: %+v, %v; want it off as asked", name, got, err)
		}
	}
}

// TestFollowConfinedRefusalNamesSetting: with the setting off, turning
// following on is refused, and the error and the start line name the
// setting and why it is off.
func TestFollowConfinedRefusalNamesSetting(t *testing.T) {
	off := followSetting{path: settingPath, why: "the file is missing"}
	k := confinement{traceRoot: defaultTraceDir, spoolRoot: defaultSpoolRoot, agent: installedAgent, follow: off}
	cfg := runConfig{project: "p", traceDir: defaultTraceDir, followLocal: true, followLocalSet: true}
	if _, err := k.apply(cfg); !errors.Is(err, errUsage) || !strings.Contains(err.Error(), settingPath) {
		t.Errorf("-follow-local: %v, want a refusal naming %s", err, settingPath)
	}
	cfg.followLocalSet = false
	got, err := k.apply(cfg)
	text := followText(got)
	if err != nil || got.followLocal || !strings.Contains(text, settingPath+" (the file is missing)") {
		t.Errorf("default: %q, %v; want off, naming the setting and why", text, err)
	}
}

// TestRunConfinementTestSetting: a confined run that did not come through
// sudo (the unit's run) reads the test variable's file and
// says so; through sudo it reads the real file only.
func TestRunConfinementTestSetting(t *testing.T) {
	unit := map[string]string{unitConfinedEnv: "1", testConfinedFollowEnv: "/test/setting"}
	k, ok := runConfinement("/home/u/iormesh", func(n string) string { return unit[n] })
	if !ok || !k.follow.test || k.follow.path != "/test/setting" || k.follow.on {
		t.Errorf("unit's run: %+v, %v; want the test file, read and off", k.follow, ok)
	}
	var w bytes.Buffer
	sayConfinedFollowTest(&w, k.follow)
	if !strings.HasPrefix(w.String(), "iormesh: TEST ONLY: ") || !strings.Contains(w.String(), testConfinedFollowEnv) {
		t.Errorf("TEST ONLY line %q", w.String())
	}
	sudo := map[string]string{"SUDO_UID": "1000", "SUDO_GID": "1000", testConfinedFollowEnv: "/test/setting"}
	k, ok = runConfinement(installedBinary, func(n string) string { return sudo[n] })
	if !ok || k.follow.test || k.follow.path != settingPath {
		t.Errorf("through sudo: %+v, %v; want the real file", k.follow, ok)
	}
	w.Reset()
	sayConfinedFollowTest(&w, k.follow)
	if w.Len() != 0 {
		t.Errorf("a TEST ONLY line for the real file: %q", w.String())
	}
}

// TestStartRefusesTestSetting: start refuses the test variable whoever
// runs it, and never reads it: its unit would not see it.
func TestStartRefusesTestSetting(t *testing.T) {
	c, _ := testControl(nil, map[string]string{testConfinedFollowEnv: "/test/setting"})
	if _, err := c.parseStart([]string{"-project", "shop", "-pattern", "*app*"}); !errors.Is(err, errUsage) ||
		!strings.Contains(err.Error(), testConfinedFollowEnv) {
		t.Fatalf("start with %s: %v, want a refusal", testConfinedFollowEnv, err)
	}
	if c.confine.follow.test || c.confine.follow.path != settingPath {
		t.Errorf("start's setting %+v, want the real file", c.confine.follow)
	}
}

// TestStartFollowsWhereAllowed: with root's setting on, start's run
// follows and its line names the setting, takes the limits, and still
// takes -follow-local=false; a container's marker file turns the default
// off as in the unit's run.
func TestStartFollowsWhereAllowed(t *testing.T) {
	orig := containerFile
	t.Cleanup(func() { containerFile = orig })
	containerFile = noFiles
	c, _ := testControl(nil, map[string]string{})
	c.confine.follow = onSetting
	args := []string{"-project", "shop", "-pattern", "*app*"}
	cfg, err := c.parseStart(args)
	if err != nil || !cfg.run.followLocal || !strings.Contains(followText(cfg.run), settingPath) {
		t.Fatalf("start: %q, %v; want following, naming the setting", followText(cfg.run), err)
	}
	if cfg, err = c.parseStart(append(args, "-follow-local-hops=2")); err != nil || cfg.run.followHops != 2 {
		t.Errorf("start with a limit: %+v, %v", cfg.run, err)
	}
	if cfg, err = c.parseStart(append(args, "-follow-local=false")); err != nil || cfg.run.followLocal {
		t.Errorf("start -follow-local=false: following %v, %v", cfg.run.followLocal, err)
	}
	containerFile = func(p string) bool { return p == "/.dockerenv" }
	if cfg, err = c.parseStart(args); err != nil || cfg.run.followLocal || !strings.Contains(followText(cfg.run), "/.dockerenv") {
		t.Errorf("start in a container: %q, %v; want off, naming the marker", followText(cfg.run), err)
	}
}
