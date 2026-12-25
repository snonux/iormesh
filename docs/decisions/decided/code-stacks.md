# Code in languages other than Java

Part of [Decided](../decided.md). The narrated form is
[code-stacks.md](../../code-stacks.md).

- **#91 Native stacks show the code of Go, Rust, C, C++, Python, Ruby
  and Bash programs, by function, file and line.** The owner asked on
  2026-12-25 for tracing of other than Java code. `-native-stacks`
  existed, but its stacks were raw frames that followed frame pointers:
  of a C program built with `gcc -O2` they held `write` and then
  addresses that were no code, and of a script only the interpreter.
  - *From outside, without an agent.* An agent per language would need
    each program restarted or changed, and seven of them. The kernel
    sees the calling thread at every syscall, stopped at a defined
    point, so its stack can be read there.
  - *One flag.* `-native-stacks` stays opt-in (#25) and now means the
    code behind a call in whatever the program is written in.
    `iormeshctl add -stacks` turns it on, as `-java` does the agent.
  - *The kernel side is told how, per executable.* Userspace reads each
    executable once (`internal/langs`) and writes one entry of offsets,
    keyed by inode, device and size. The probe (`internal/c/codestack.c`)
    has one walker per way: frame pointers, a copy, Python, Ruby, Bash.
  - *Go keeps the kernel's walk.* Its compiler always keeps frame
    pointers.
  - *C, C++ and Rust are unwound in userspace from a copy* of the
    registers and 8 KiB of stack, with the `.eh_frame` tables every such
    program has (`internal/ehframe`), as `perf --call-graph dwarf`
    does. Unwinding in the kernel, as profilers do, would need every
    table compiled into maps ahead of time; iormesh records thousands
    of calls a second, not millions.
  - *Interpreters are walked in the kernel.* Their frames lie all over
    the heap and are right only while the thread sits in the call.
    Offsets come from the interpreters' symbols and version: fixed ones
    for 3.9 to 3.12, Python's own table of them from 3.13. A code object
    is sent once, with its line table; userspace finds the line.
  - *A wrong offset can only give a wrong name.* All reads of the
    process are `bpf_probe_read_user`. Nothing is written to it.
  - *Events come first.* Stack copies are left out, and counted, once
    the ring buffer is a quarter full.
  - *The trace keeps names, never memory.* Copies are dropped once
    unwound.
  - *Views show the program's own innermost frame*, as they do for Java
    (#42): `code[].runtime` marks the language's own code.
  - *The stack record follows its enter* instead of preceding it: a
    second program sends it, so that the 300 generated handlers stay
    small. Both have the same thread and time.
  - Left for later: requests of non-Java programs as conversations,
    which today come from the Java agent's HTTP hooks, and more
    interpreters (Node.js, PHP, Perl).
