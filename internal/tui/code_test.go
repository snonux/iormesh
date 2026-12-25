package tui

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"git.buetow.org/iormesh/internal/viewmodel"
)

// codeFixture is the fixture whose process read its config: main calls
// load, load the JDK, over a source file with an escape in it.
func codeFixture() viewmodel.Model {
	m := fixture()
	m.Functions = []viewmodel.Function{
		{Text: "com.shop.Main#run" + esc + "(Main.java:3)", Project: "shop", Name: "com.shop.Main#run", File: "com/shop/Main.java", Line: 3, Lang: "java"},
		{Text: "com.shop.Config#load(Config.java:9)", Project: "shop", Name: "com.shop.Config#load", File: "com/shop/Config.java",
			Line: 9, Lang: "java", Source: 1, From: 7, To: 10},
		{Text: "java.io.FileInputStream#read(FileInputStream.java:-1)", Project: "shop", Name: "java.io.FileInputStream#read", Lang: "java", Runtime: true},
	}
	m.Sources = []viewmodel.SourceFile{{Project: "shop", Path: "com/shop/Config.java",
		Lines: strings.Split("package com.shop;\n\n\n\nclass Config {\n    /** Reads it. */\n    Config load() {\n"+
			"        var in = open(path);\n\t\treturn parse(in"+esc+");\n    }\n}", "\n")}}
	m.Processes[0].Calls = []viewmodel.Call{{Function: 0, Events: 9, Bytes: 512},
		{Function: 1, Depth: 1, Events: 9, Bytes: 512}, {Function: 2, Depth: 2, Events: 9, Bytes: 512, Did: []string{"read /etc/orders" + esc + ".conf"}}}
	m.Processes[0].MoreStacks = 2
	return m
}

// TestCodeOfProcess: ⏎ on a process shows its calls, the detail the
// function's source; e opens it in the editor at the line, E at the start;
// i lists the language's own code.
func TestCodeOfProcess(t *testing.T) {
	b, vm := testHosts(), codeFixture()
	m := newCenter(t, b, &vm, 120, 30)
	do(t, m, "6", "enter")
	wants(t, m, "FUNCTION  of shop/orders/", "Main#run", "  Config#load(Config.java:9)")
	if strings.Contains(plain(m), "FileInputStream#read(") {
		t.Errorf("the JDK's code is listed:\n%s", plain(m))
	}
	do(t, m, "e")
	wants(t, m, "nothing to edit")
	do(t, m, "x", "j") // any key ends the note
	wants(t, m, "source     com/shop/Config.java", "called by  ", "com.shop.Main#run", "     7      Config load() {", ">    9  \"        return parse(in\\x1b",
		"made       9 events, 512 B; ", "/etc/orders")
	do(t, m, "e", "E")
	if want := []string{"shop com/shop/Config.java:9", "shop com/shop/Config.java:7"}; !slices.Equal(b.edited, want) {
		t.Errorf("edited %q, want %q", b.edited, want)
	}
	do(t, m, "i")
	wants(t, m, "FileInputStream#read(", "Config load() {") // the cursor stays
	do(t, m, "i", "h")
	wants(t, m, "HOST", "PROCESS")
}

// TestCodeOfStep: c on a step of a sequence shows its stack, the cursor on
// the innermost function whose source is there.
func TestCodeOfStep(t *testing.T) {
	b, vm := testHosts(), codeFixture()
	m := newCenter(t, b, &vm, 120, 30)
	do(t, m, "3", "enter", "c")
	wants(t, m, "no code: this step has no recorded stack")
	do(t, m, "x", "j", "c")
	wants(t, m, "FUNCTION  behind ", "read /etc/orders", "Main#run", "  Config#load(Config.java:9)", "return parse(in")
	do(t, m, "e")
	if want := []string{"shop com/shop/Config.java:9"}; !slices.Equal(b.edited, want) {
		t.Errorf("edited %q, want %q", b.edited, want)
	}
	do(t, m, "h", "j", "c") // Db#call, which no process of the build has
	wants(t, m, "com.shop.Db#call(Db.java:15)", "no source: its file is not among")
	do(t, m, "e")
	wants(t, m, "nothing to edit")
}

// TestCodeNotes: c where there is no code says so, and so does an editor
// that fails.
func TestCodeNotes(t *testing.T) {
	vm := fixture()
	m := newCenter(t, testHosts(), &vm, 120, 30)
	do(t, m, "c")
	wants(t, m, "c shows the code behind")
	do(t, m, "x", "6", "c")
	wants(t, m, "no call stacks of this process")
	send(t, m, editedMsg{errors.New("exit status 127" + esc)})
	wants(t, m, "exit status 127")
	do(t, m, "x", "0")
	checkFrame(t, m, 120, 30)
}

// TestCodeFramesFit: the code screen at every size, whatever the source.
func TestCodeFramesFit(t *testing.T) {
	for _, size := range [][2]int{{20, 6}, {40, 12}, {80, 24}, {200, 60}} {
		vm := codeFixture()
		m := newCenter(t, testHosts(), &vm, size[0], size[1])
		for _, k := range []string{"6", "enter", "j", "i", "j", "l", "j", "h", "h", "0"} {
			do(t, m, k)
			checkFrame(t, m, size[0], size[1])
			if strings.Contains(m.Render(), esc) {
				t.Fatalf("an escape reaches the terminal after %s", k)
			}
		}
	}
}
