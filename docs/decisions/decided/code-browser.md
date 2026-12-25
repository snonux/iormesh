# Browsing the called code

Part of [Decided](../decided.md). The narrated form is
[browse-code.md](../../browse-code.md).

- **#92 The build has the call tree behind each process's I/O, and shows
  the functions' source from the operator's own copy.** The owner asked
  on 2026-12-25 to see "the real functions", with the call stack, "so
  the user can actually browse the code being called", and in the
  terminal UI to open them in the editor `$EDITOR` names.
  - *The stacks were in the trace already.* The rollup kept only the
    innermost function of each. It now counts events and bytes per
    distinct stack, and the view model joins a process's stacks into one
    tree, outermost function first. No tracer or agent change.
  - *A node is a function at a line*, not a function: the line is the
    place that made the call, which is what one goes to read. Calls from
    two lines of one function are two nodes.
  - *Source is not read from the traced hosts.* A server often has none
    (Go, Rust and C programs, jars), and copying files off it would add
    contents to a trace that holds metadata only
    ([trace data](../../security/trace-data.md)). The operator names the
    directories on their own machine, per project: `iormeshctl source
    -project P DIR`, kept in the registry's `source:`.
  - *A path from a trace is never opened.* It only chooses among the
    source files listed in those directories, by the longest common end
    of the two paths. No symbolic link is followed. Two files that fit
    alike are none. A name alone (`main.py`) counts only when the
    function is there, at that line.
  - *The end of a function is found by how it is written*, its
    definition's line and the indentation, not by eight parsers. When
    the function is not at the traced line, the copy is of another
    version: the views say so and mark no function.
  - *The build copies the files it needs into the model*, so the site
    stays one file that works offline, and shows the code as it was at
    the build. 16 MiB of source at most, 1 MiB a file. The site then
    holds source code: whoever gets the folder can read it.
  - *The language's own code is hidden until asked for* (`i`): of a Go
    program's `os.Create` seven functions lie below the program's. What
    they did is said of the function that called them.
  - *The editor is run through the shell*, as git does, because
    `$EDITOR` may hold options. The file is an argument of its own, so
    its name cannot run anything. The line is given in the form the
    editor takes; one iormesh does not know gets the file alone.
  - *Source is coloured by eye*: comments, strings and keywords, by one
    pattern for `#` languages and one for the others, no parser and no
    dependency. The site and the terminal UI each have the pattern in
    their own language; a test holds their word lists together. The
    terminal uses its own 16 colours, so its theme keeps them readable.
  - *Bounded*: 64 stacks a process, the busiest, 1000 calls a tree,
    32,768 functions. What is left out is counted.
  - Left for later: Java stacks hold the 10 innermost frames
    (`StackIds.MAX_FRAMES`), so a tree can begin in the middle of a
    framework. The walk is most of what a traced call costs: measured
    on JDK 21, 4 µs for 10 frames, 9 for 32 and 15 for 64.
