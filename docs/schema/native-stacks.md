# Native stacks (M2 step 9, decision #91)

Part of [Trace schema (v1, frozen)](../schema.md).

`iormesh run -native-stacks` records the user stack each traced
thread had when it entered a syscall, and what it says in the
program's own language ([code-stacks](../code-stacks.md)); without the flag nothing
below exists and no event has `stack_id` (decision #25: it is
not free). An event's `stack_id` names one line of
`stacks.ndjson` in the same trace directory. A worker writes
each stack as it first appears and the tracer waits for it
before it exits, so a trace that ended normally has every
stack its events name; a crash can lose the stacks still
queued:

```json
{"schema_version":1,"stack_id":3,"pid":4711,"pid_incarnation":893115330000000,
 "frames":[{"addr":"0x408a8e","module":"/usr/bin/echopeer","offset":35470,
            "build_id":"f77d64fd…","symbol":"internal/runtime/syscall/linux.Syscall6+0xe"},
           {"addr":"0x4968e6","module":"/usr/bin/echopeer","offset":616678,
            "build_id":"f77d64fd…","symbol":"syscall.Syscall+0x45"},
           {"addr":"0x7f3c2d41b2a0"}],
 "lang":"go",
 "code":[{"function":"internal/runtime/syscall/linux.Syscall6","file":"/usr/lib/go/src/internal/…/asm_linux_amd64.s",
          "line":36,"module":"echopeer","runtime":true},
         {"function":"syscall.Syscall","file":"/usr/lib/go/src/syscall/syscall_linux.go","line":87,
          "module":"echopeer","runtime":true}]}
```

| Key | Type | Meaning |
|-----|------|---------|
| `schema_version` | int | always `1` |
| `stack_id` | int | the id events use, from 1, unique in the trace |
| `pid`, `pid_incarnation` | int | whose address space the addresses are in |
| `frames` | array | innermost first: the frame that made the syscall, then its callers (at most 64) |
| `frames[].addr` | string | the instruction address, hex (`0x…`): JSON numbers cannot hold 64 bits |
| `frames[].module` | string, optional | the mapping's path as `/proc/<pid>/maps` names it, or a pseudo mapping (`[vdso]`); absent for anonymous memory — JIT code |
| `frames[].offset` | int, optional | the address's offset in `module`'s file; set exactly for file mappings |
| `frames[].build_id` | string, optional | the module's GNU build id, hex |
| `frames[].symbol` | string, optional | the enclosing function from the module's ELF symbol tables, `name+0xN` (raw, not demangled) |
| `lang` | string, optional | what the program is written in: `go`, `rust`, `c`, `c++`, `python`, `ruby`, `bash`, `java`; `c` also stands for a compiled language not recognised |
| `code` | array, optional | the same stack as the source shows it, innermost first; calls the compiler inlined are frames of their own |
| `code[].function` | string | the function, demangled and without parameters and type arguments, or `MODULE+0xOFFSET` |
| `code[].file` | string, optional | the source file's path as the program states it |
| `code[].line` | int, optional | the line the frame is at |
| `code[].module` | string, optional | the program or library, a file name; compiled code only |
| `code[].runtime` | bool, optional | the language's own code: its standard library, libc, a system header |

`lang` and `code` came with decision #91; a table without them is an
older tracer's. For Python, Ruby and Bash `code` is the interpreter's
own call stack, and `frames` holds the instruction that made the
syscall only.

How it is captured and what it can and cannot say:

- **Kernel**: every emitted syscall enter is followed by a record
  of its stack, sent by a second program on the same tracepoint
  (`internal/c/codestack.c`). Which one depends on the
  executable, which the tracer reads once (`internal/langs`):
  registers and 8 KiB of stack for C, C++ and Rust, the
  interpreter's frames for Python, Ruby and Bash, and for Go and
  the JVM the kernel's own walk, below.
- **The kernel's walk** is `bpf_get_stackid(BPF_F_USER_STACK)`: an id
  into a stack map of 8192 buckets (`internal/c/stack.c`). User stacks
  only: at a `sys_enter` tracepoint the kernel stack is the
  syscall entry path. The map deduplicates, so each distinct
  stack is read back once. It never overwrites a bucket, so an
  id stays valid for the session. A stack the map refuses — its
  bucket holds another stack, or the map is full — is sent with
  its frames instead (`bpf_get_stack`, a 552-byte record) and
  deduplicated by them in the tracer, so it gets its `stack_id`
  all the same; collisions grow with the square of the distinct
  stacks, a few per couple of hundred. Only a walk that unwinds
  nothing leaves the event without `stack_id`. The run's
  summary line counts both: `native stacks N (inline I, scripts
  S, exited before read X; uncaptured M: collisions C, faults F,
  other O, skipped while busy B)`. `scripts` are the stacks of
  Python, Ruby and Bash; `exited before read`: see Symbolization
  below; `skipped while busy`, shown when not 0, the calls whose
  stack was left out because the ring buffer was a quarter full.
- **Not every event has one**: calls folded into a `read`/`write`
  with `args.count` (M2 step 11) and a held-back call's enter the
  fold sends later carry none, nor do synthetic events (`drop`,
  `tcp_state`, `signal`, `exec`).
- **Ids are per process image**: the same kernel stack in two
  processes, or before and after an exec, gets two ids, since
  the addresses mean different code. The stack record carries
  the image's `mm->arg_start`, which every exec draws anew and
  `/proc/<pid>/stat` shows as field 48.
- **Symbolization** happens in the tracer. At an image's first
  stack it reads `/proc/<pid>/maps` and believes it only when
  `/proc/<pid>/stat` shows the record's incarnation and image
  tag before and after — so a process that exec'd, exited or
  whose pid was reused before the tracer got to the record
  keeps bare addresses, never another image's names. The
  summary's `exited before read` counts the stacks left with
  nothing but bare addresses because their process was gone —
  reaped, a zombie, or its pid reused — when the tracer went to
  read the image's mappings, and names the processes: `exited
  before read 30 (pid 4711: 29, pid 4712: 1)`, the first 8 pids,
  the stacks of any further ones as `other pids: N`. A process
  that lives milliseconds and a tracer starved of CPU make this
  happen on a busy host, and nothing in the tracer can read a
  gone process's mappings. Not counted: a stack of an image
  whose mappings were read while it lived (it is symbolized
  from them even if the process is gone at a later re-read), a
  stack of an image that exec'd while its process still runs
  (once that process has exited too, it is counted: nothing
  tells the two apart then), and a stack whose record carries
  no image tag. The
  maps are re-read when a later address lies outside every mapping
  (a `dlopen`); an address that stays uncovered is remembered,
  not re-read for. The mapped files are opened right then
  through `/proc/<pid>/map_files/<range>` — the very file the
  mapping holds, no path lookup the traced process could steer
  — with `O_NONBLOCK` (which stops a FIFO or device from
  blocking, though not a regular file on a hung FUSE or NFS
  mount: such a target can still stall the tracer while
  `-native-stacks` is on, visible as loss), and only regular
  files are kept; a worker
  goroutine parses them (`.symtab`, `.dynsym`, build id) with a
  panic guard, since the files are the traced process's. Parsed
  files are cached by device, inode, size and mtime for the
  session, so a reused inode is another file. A stripped binary
  keeps module, offset and build id, which is what an offline
  symbolizer needs (`addr2line -e FILE OFFSET` after mapping the
  offset through the file's segments). The table forgets a
  process at its exec and exit, so a long session holds only the
  live ones.
- **Unwinding copies** happens in the tracer, with each file's
  `.eh_frame` (`internal/ehframe`); code without one, such as a
  JIT's, by frame pointers. At most 64 frames.
- **Function, file and line** come from the file's DWARF, or that
  of its separate debug file (`/usr/lib/debug/.build-id`), from
  Go's `.gopclntab`, or, without lines, from the symbol table.
  Debug information over 256 MiB a file or 1 GiB a session is not
  read; functions then have no lines.
- **The JVM's** own C++ frames (libjvm) unwind, but interpreted
  and JIT-compiled Java frames lie in anonymous memory, stay raw
  addresses, and the walk through them is unreliable. Java
  attribution comes from the agent (M3, `java.stack`), never
  from here.
