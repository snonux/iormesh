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
  - *Bounded*: 64 stacks a process, the busiest, 1000 calls a tree,
    32,768 functions. What is left out is counted.
  - Left for later: Java stacks hold the 10 innermost frames
    (`StackIds.MAX_FRAMES`), so a tree can begin in the middle of a
    framework. The walk is most of what a traced call costs: measured
    on JDK 21, 4 µs for 10 frames, 9 for 32 and 15 for 64.

- **#93 Sources are found by the traced functions, not by names, and
  libraries have places of their own.** The owner asked on 2026-12-25 for
  several sources for several projects, for the libraries they use, and
  for runbooks with which an LLM finds the sources from "a top level list
  of directories with potential candidates".
  - *The command measures, the agent judges.* `iormeshctl find-source`
    counts for every checkout how many functions of the last build are in
    it at the traced line. That is quick, the same every time, and tells
    an old clone from the deployed one. Which of two equal copies is
    meant, or how to get a library, is not in the trace: the runbooks
    lead an agent through that
    ([find-source](../../skills/iormesh/references/find-source.md),
    [library-source](../../skills/iormesh/references/library-source.md)).
  - *It lists; `-apply` writes down only what is certain*: the checkout
    that fits best, by more than a file name and one function. Equal
    copies are never picked from, and another copy of what was picked is
    never added for the few functions that moved.
  - *A checkout is a directory with a repository or a build file*, or
    the one right below the directory named. The outer one is taken where
    both fit alike.
  - *A library is told by its place in the path*, as each language keeps
    them: `x@v1.2.3`, `registry/src`, `site-packages`, `gems`, `vendor`.
    Its files match only that library: every crate has a `src/lib.rs`.
    Java's class paths do not name the jar, so what fits decides.
  - *`libraries:` in the registry is apart from `source:`*, per project
    or for all (`*`). A project's own file wins over a library's that
    fits alike, and libraries take at most half of the 16 MiB of source
    in a build.
  - *The exact directory of a version is named, not the whole cache*:
    each build walks what is named. A cache can be named by hand; a build
    looks there only for the file names it has.
  - *Archives are read, never unpacked.* A file of a source jar is read
    into memory, at most 1 MiB. For an editor it is copied to `opened/`
    in iormeshctl's directory, read-only, under a name of our own.
  - *Nothing is downloaded by iormeshctl.* The runbook does it with the
    language's own tool, after a yes, without building or installing.
