package ctl

import (
	"cmp"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"git.buetow.org/iormesh/internal/source"
)

// The TUI's e (decision #92): the source of a traced function in the
// editor $EDITOR names, at its line.

// Edit finds path, a source file of a build, below project's source
// directories as they are registered now.
func (b *tuiBackend) Edit(project, path string, line int) (*exec.Cmd, error) {
	r, err := loadRegistry(b.reg(), b.quiet())
	if err != nil {
		return nil, err
	}
	file := source.Locate(r.Source[project], path)
	if file == "" {
		return nil, fmt.Errorf("%s is no longer in a source directory of project %s", path, project)
	}
	return editorCommand(cmp.Or(os.Getenv("EDITOR"), os.Getenv("VISUAL"), "vi"), file, line), nil
}

// editorCommand runs editor on a line of file. $EDITOR may hold options
// ("code --wait"), so the shell splits it, as git and crontab have it; the
// file is an argument of its own, which no name can turn into shell code.
func editorCommand(editor, file string, line int) *exec.Cmd {
	return exec.Command("/bin/sh", append([]string{"-c", editor + ` "$@"`, "editor"}, editorArgs(editor, file, line)...)...)
}

// editorArgs names a line of file the way the editor takes it. One not
// known here gets the file alone: a +N it does not understand would be
// another file to it.
func editorArgs(editor, file string, line int) []string {
	n := strconv.Itoa(line)
	words := strings.Fields(editor)
	if len(words) == 0 {
		return []string{file}
	}
	name := strings.TrimSuffix(filepath.Base(strings.Trim(words[0], `"'`)), ".exe")
	switch name {
	case "vi", "vim", "nvim", "gvim", "mvim", "view", "nvi", "elvis", "ex", "nano", "pico", "emacs", "emacsclient",
		"mg", "jed", "joe", "jmacs", "micro", "kak", "ne", "mcedit", "less", "gedit", "vis":
		return []string{"+" + n, file}
	case "code", "code-insiders", "codium", "vscodium", "cursor", "windsurf":
		return []string{"--goto", file + ":" + n}
	case "hx", "helix", "subl", "sublime_text", "zed", "zeditor":
		return []string{file + ":" + n}
	case "idea", "goland", "pycharm", "clion", "rubymine", "rustrover", "mate":
		return []string{"--line", n, file}
	}
	return []string{file}
}
