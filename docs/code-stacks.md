# The code behind a call, in any language

iormesh can say which function, file and line made a file or socket
call. For Java the agent does it ([guide chapter
8](guide/08-java-query.md)). For **Go, Rust, C, C++, Python, Ruby and
Bash** no agent is needed: turn on native stacks and the tracer reads
the program's call stack from outside, at the call. The program is not
changed, restarted or loaded with anything.

```sh
iormeshctl add -project shop -pattern '*/shop.py*' -stacks app1
iormeshctl deploy app1
```

`-stacks` stores the tracer flag `-native-stacks` with the entry. On a
host by hand it is `iormesh run -native-stacks …`. For a project that is
already registered, add `-native-stacks` to its `flags:` in
`~/.iormesh/servers.yaml` and deploy again.

## What you see

`iormeshctl show processes`, the terminal UI and the local site name the
program's language, the functions that did most of its I/O, and who
worked on each file:

```text
process    shop/app1/python3[31145] incarnation 1  app1.example.org  (as a client: python3)
  events   701, 0 with a Java stack, 691 with a python stack
  code     Store.save_order(p.py:9): 547 events, 1799 B
  code     Store.save_order(p.py:11): 139 events, 0 B
  file     /tmp/w/py-79: 0 B read, 13 B written; unlink; by Store.save_order(p.py:9), …
```

The function shown is the program's own that is closest to the call: the
language's standard library is passed over, so it is
`Store.save_order(p.py:9)` and not `open`. `show report` has the same
names. `query` finds events by them and prints whole stacks, innermost
first:

```sh
iormeshctl query -project shop -method 'Store.save_order' -frames
```

```json
{…,"event":"openat",…,"stack_id":87,
 "code_frames":["Store.save_order(p.py:9)","handle(p.py:14)","main(p.py:20)","<module>(p.py:24)"]}
```

To go through the whole call stacks, with the source of each function,
see [browse the code](browse-code.md).

`-method` takes a function, or `function(file:line)`, with `*`. A Go
function may be given without its package's path: `store.*.Save`.

## What each language needs

| Language | Works with | Function | File and line |
|----------|-----------|----------|---------------|
| Go | every Go program, `-ldflags='-s -w'` too | always | always; inlined calls from Go 1.20 |
| Rust | `.eh_frame`, which every build has | unless stripped | with debug information (`debug = 1` in the profile) |
| C, C++ | `.eh_frame`, the default of gcc and clang on x86_64 and arm64 | unless stripped | with `-g`, or the distribution's debuginfo package |
| Python | CPython 3.9 to 3.14, not free-threaded builds | always | always |
| Ruby | CRuby 3.0 to 3.3, on x86_64 | always | always |
| Bash | 5.1 and 5.2 | always | always |

- Python before 3.11 gives a method without its class: `save_order`,
  not `Store.save_order`.
- Optimized programs are fine: calls the compiler inlined are shown as
  calls, where debug information says so.
- Debug information in a package of its own is found under
  `/usr/lib/debug/.build-id` on the traced host.
- A function without a name is shown as `program+0x1234`. Rebuild
  without stripping, or keep the build and look the address up.
- For another version of Python, Ruby or Bash, or one iormesh cannot
  read, the stack shows the interpreter's C functions. The session's log
  says so once per program: `no python stacks, its native ones instead:
  …`.
- Other languages compiled to machine code (Zig, Swift, Fortran, …) are
  read as C. Node.js, PHP, Perl and .NET show their interpreter's C
  functions; their scripts are not read.

## Limits

- **HTTP conversations are Java's.** The requests in `show conv` and
  the sequence diagrams come from the Java agent. For other programs
  you see connections, bytes and code, not requests.
- C, C++ and Rust stacks are unwound from the topmost 8 KiB of the
  stack. A function with larger local arrays ends the stack early.
- The first calls of a program can show the interpreter's C functions:
  the tracer reads the program file when it first sees it.
- An embedded interpreter (Python in nginx, say) is read as C. So are
  Python's sub-interpreters.
- A script's name longer than 255 bytes keeps its end; function names
  are cut at 127 bytes. Bash stacks have at most 16 functions.
- Calls the tracer sums up (`args.count`, `args.unsampled`) have no
  stack.
- On arm64, Ruby is not read, and nothing of this has run on arm64
  hardware yet.

## What it costs

Off, it costs nothing. On, every recorded call sends its stack too.
Measured on 4 cores with a C program that opens and closes files: 1.6 µs
more per call, and 12% of a core for the tracer at 16,000 events per
second. Go is cheaper (the kernel walks the stack), and so are scripts
(no copy).

A stack copy never displaces an event: when the ring buffer is a quarter
full, calls go without their stack until it drains, and the session's
last line counts them (`skipped while busy N`). On a busy host use it
with [sampling](sampling.md).

A trace holds each distinct stack once per process. Programs that start
thousands of short processes, shell scripts above all, make a large
`stacks` table: `iormeshctl build` reads up to 2 million stacks and
names the table it leaves out beyond that.

## What leaves the host

The trace gets function names, source file paths and line numbers of the
traced programs. The stack copies stay in the tracer's memory: they are
unwound and dropped, and no byte of them is written.

How it works and why it is built this way is decision #91 in
[code-stacks](decisions/decided/code-stacks.md); the format is in
[native stacks](schema/native-stacks.md).
