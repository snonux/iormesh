package stacks

import (
	"regexp"
	"strings"

	"git.buetow.org/iormesh/internal/langs"
	"git.buetow.org/iormesh/internal/schema"
)

// Which code is the language's own (schema.CodeFrame.Runtime): the reader
// asks "which code of mine did this", and the answer is the first frame
// that is not. A library the program chose to use is not the language's.

var rubyLib = regexp.MustCompile(`/share/ruby(gems)?/|/lib(64)?/ruby/(\d+\.\d+\.\d+|site_ruby|vendor_ruby)/`)

// scriptRuntime is about a Python or Ruby file.
func scriptRuntime(lang, file string) bool {
	if lang == langs.Ruby {
		return strings.HasPrefix(file, "<internal:") || rubyLib.MatchString(file) && !strings.Contains(file, "/gems/")
	}
	// "__init__" is the file of the frame that CPython 3.12 and later put
	// around a constructor.
	if strings.HasPrefix(file, "<frozen ") || file == "__init__" {
		return true
	}
	_, rest, ok := strings.Cut(file, "/python3.")
	return ok && !strings.Contains(rest, "/site-packages/") && !strings.Contains(rest, "/dist-packages/") &&
		(strings.Contains(file, "/lib/python3.") || strings.Contains(file, "/lib64/python3."))
}

// systemLibs are the C and C++ runtimes, by the start of their file names.
var systemLibs = []string{"libc.so", "libc-", "ld-linux", "ld-musl", "ld-2.", "libpthread", "libstdc++", "libc++", "libgcc_s",
	"libm.so", "libdl.so", "librt.so", "[vdso]"}

// goStd are the first elements of the standard library's package paths. A
// module path's own first element has a dot, or is the module's name.
var goStd = func() map[string]bool {
	m := map[string]bool{}
	for _, p := range strings.Fields(`archive bufio bytes cmp compress container context crypto database debug
		embed encoding errors expvar flag fmt go hash html image index internal io iter log maps math mime net os
		path plugin reflect regexp runtime slices sort strconv strings structs sync syscall testing text time
		type: unicode unique unsafe vendor weak`) {
		m[p] = true
	}
	return m
}()

var rustStd = []string{"std", "core", "alloc", "__rust", "rust_begin_unwind", "_start"}

// nativeRuntime is about a frame f of a compiled program in lang. What a
// system header has inlined into the program (glibc's checked open, the C++
// library's templates) is no code of its own either.
func nativeRuntime(lang string, f schema.CodeFrame) bool {
	function := f.Function
	if strings.HasPrefix(f.File, "/usr/include/") {
		return true
	}
	for _, l := range systemLibs {
		if strings.HasPrefix(f.Module, l) {
			return true
		}
	}
	switch lang {
	case langs.Go:
		return goRuntime(function)
	case langs.Rust:
		return rustRuntime(function)
	}
	// Only the C library's start-up code and the C++ library's templates are
	// compiled into a program's own file.
	return function == "_start" || function == "__libc_start_main" ||
		strings.HasPrefix(function, "std::") || strings.HasPrefix(function, "__gnu_cxx::")
}

func goRuntime(function string) bool {
	pkg, rest, _ := strings.Cut(function, "/")
	if rest == "" {
		pkg, _, _ = strings.Cut(function, ".")
	}
	return goStd[pkg] || !strings.Contains(function, ".") // assembly: _rt0_amd64_linux
}

// rustRuntime also knows trait methods, "<std::fs::File as std::io::Write>::
// write", by the type they are of.
func rustRuntime(function string) bool {
	name := strings.TrimLeft(function, "<&*([")
	for strings.HasPrefix(name, "mut ") || strings.HasPrefix(name, "dyn ") {
		name = strings.TrimLeft(name[4:], "<&*([")
	}
	crate, _, _ := strings.Cut(name, "::")
	if of, trait, ok := strings.Cut(crate, " as "); ok && !strings.Contains(of, "::") {
		crate = trait // of a primitive type: "<u32 as core::fmt::Display>::fmt"
	}
	for _, s := range rustStd {
		if crate == s || s == "__rust" && strings.HasPrefix(crate, s) {
			return true
		}
	}
	return false
}
