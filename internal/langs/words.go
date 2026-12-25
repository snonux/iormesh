// Package langs finds out in which language a traced program is written and,
// for Python, Ruby and Bash, where the interpreter keeps its call stack
// (decision #91, iormesh run -native-stacks). It reads ELF files only and is
// cgo-free; internal/bpf hands the result to the kernel side
// (internal/c/codestack.c), which walks the stack.
package langs

// Words is struct iormesh_lang (internal/c/maps.h): what the kernel side
// needs to know of one executable, indexed by the constants below.
type Words [48]uint64

// Exe names an executable file: its inode on a device, in the kernel's own
// numbers, and its size, which tells an upgraded program from the old one
// whose inode number it was given.
type Exe struct{ Ino, Dev, Size uint64 }

// The kinds of stack walk (codestack.c, IORMESH_KIND_*).
const (
	// KindCopy copies registers and stack for userspace to unwind.
	KindCopy = 0
	// KindFramePtr lets the kernel follow frame pointers.
	KindFramePtr = 1
	KindPython   = 2
	KindRuby     = 3
	KindBash     = 4
)

// Indexes of Words, codestack.c's IORMESH_L_* (TestWordsMatchC).
const (
	wKind = 0
	// wExeCode is the lowest virtual address of the executable's code
	// segments: mm->start_code less that is where it was loaded.
	wExeCode = 1
	// wExeDebug is the address of the DT_DEBUG entry's value.
	wExeDebug = 2
	// wLibDyn is the address of the interpreter library's dynamic section,
	// 0 when the executable is the interpreter.
	wLibDyn = 3
	wSym0   = 4
	wSym1   = 5
	wSym2   = 6
	wMinor  = 7

	wIThreads   = 8
	wTNext      = 9
	wTID        = 10
	wTNative    = 11
	wTFrame     = 12
	wCFrame     = 13
	wCFrameCur  = 14
	wFBack      = 15
	wFCode      = 16
	wFInstr     = 17
	wFOwner     = 18
	wInstrMode  = 19
	wCOAdaptive = 20
	wCOName     = 21
	wCOFile     = 22
	wCOFirst    = 23
	wCOTable    = 24
	wStrASCII   = 25
	wStrCompact = 26

	wCFPSize   = 8
	wInsnsInfo = 9
	wEntrySize = 10
	wStrNew    = 11
)

// How a Python frame says where it is (IORMESH_INSTR_*).
const (
	instrBytes   = 0
	instrUnits   = 1
	instrPointer = 2
	instrNone    = 3
)

// Languages as a trace names them (schema.Stack.Lang).
const (
	C      = "c"
	CPP    = "c++"
	Rust   = "rust"
	Go     = "go"
	Java   = "java"
	Python = "python"
	Ruby   = "ruby"
	Bash   = "bash"
)

// Info is what Describe found out about an executable.
type Info struct {
	Lang string
	// Minor is the interpreter's minor version (Python 3.Minor, Ruby
	// 3.Minor), 0 for the others.
	Minor int
	Words Words
	// Note says why an interpreter's own frames cannot be read, so its
	// stacks show the interpreter's native code only; "" when they can.
	Note string
}
