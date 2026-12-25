# Browse the code behind the I/O

iormesh shows which functions made a program's file and socket calls:
the whole call stack, as a tree, with the source of each function. You
can go through it in the browser, in the terminal, or open a function in
your editor.

You need two things:

1. **Call stacks in the trace.** Register the project with `-java` for
   Java, or `-stacks` for Go, Rust, C, C++, Python, Ruby and Bash
   ([what each language needs](code-stacks.md)).
2. **The source on your own machine.** Tell iormesh where it is, once
   per project. Without it you still get the call tree, only no source.

```sh
iormeshctl source -project shop ~/src/shop
iormeshctl build
```

A project can have several directories, and a directory several projects
(repeat `-project`). `iormeshctl source` lists them, and `-rm` forgets
them. Your files are only read. Check out the version that is deployed:
where a function is not at the traced line, iormesh says that the copy is
of another version.

## Let iormesh find the source

Many projects, or not sure which checkout is the right one? Name the
directory they are all in:

```sh
iormeshctl build
iormeshctl find-source ~/src            # lists what fits
iormeshctl find-source -apply ~/src     # writes down what is certain
iormeshctl build
```

```text
project billing: the source of 0 of 12 functions
  source   /home/me/src/billing  12 functions, one of several alike: choose
  source   /home/me/src/billing-fix  12 functions, one of several alike: choose

project shop: the source of 61 of 64 functions
  source   /home/me/src/shop  42 functions, found
  source   /home/me/src/shop-2023  9 of the 40 functions of its files, another copy of the above
  library  github.com/jackc/pgx/v5@v5.7.1  /home/me/go/pkg/mod/github.com/jackc/pgx/v5@v5.7.1  19 functions, found
  missing  library github.com/redis/go-redis/v9@v9.7.0 (go)  3 functions; here is github.com/redis/go-redis/v9@v9.5.1
```

It takes the functions of the last build and counts, for every checkout
below `~/src`, how many are there at the traced line. The name of a
directory plays no part. Copies that fit equally well are yours to choose:
name one with `iormeshctl source`. In the terminal UI it is "Find the
source code" in the menu (`a`).

An agent can do all of this for you, and settle what is left open: it has
runbooks for [finding the source](skills/iormesh/references/find-source.md)
and for [getting that of libraries](skills/iormesh/references/library-source.md).

## Libraries

`find-source` also looks for the libraries the programs use, without a
directory too:

| Language | Where |
|---|---|
| Go | the module cache, `vendor/` |
| Rust | cargo's registry and git checkouts, `vendor/` |
| Python | virtual environments below the directories you name, the user's and the system's packages |
| Ruby | installed gems, those of rbenv and rvm |
| Java | `-sources.jar` files in Maven's and Gradle's caches (`mvn dependency:sources` gets them) |
| C, C++ | nowhere by itself: name the directory |

Name others yourself, for one project or, without `-project`, for all. A
source jar or a zip works like a directory:

```sh
iormeshctl source -library -project shop ~/libs/HikariCP-5.0.1-sources.jar
iormeshctl source -library ~/go/pkg/mod
```

A library's function says which library and version it is of. iormesh
never takes one library's file for another's. When only another version
is there, it shows that one and says so where the function is not at the
line.

## In the browser

`iormeshctl open`, then the tab **Code** (`6`). It lists the processes,
those with source first. Go into one with `l`:

![The call tree of a Go program and the source of one function](examples/site-code.png)

On the left each function calls those below it. The numbers are the
events and bytes of a function and all it called, and `did` is what it
did itself. On the right are the function's source with the traced line
marked, who called it, and what it called.

| Key | Does |
|-----|------|
| `j` `k` | next, previous function |
| `e` | the whole file, with every traced line marked |
| `n` `N` | in a file: next, previous traced line |
| `i` | also show the language's own code (the standard library, the JDK) |
| `z` `Z` | close or open a function's calls, all |
| `p` | the process |
| `x` `h` | back out |

In a sequence, the details of a step show its stack the same way, and
the source of the function that made the call.

## In the terminal

In `iormeshctl tui`, press `6` for the processes and `⏎` on one, or `c`
on a step of a sequence. `0` returns to the code you had open.

```text
 EVENTS  FUNCTION  of shop/vm1/gateway[3018]    │function   example.org/shop/gateway/ledger.(*Book).writeLine(ledger.go:33)
 479     main.main(main.go:42)                  │source     gateway/ledger/ledger.go   (e opens it in your editor)
 280       main.placeOrder(main.go:36)          │made       40 events, 370 B; write run/ledger
 200         ledger.(*Book).Append(ledger.go:20)│called by  example.org/shop/gateway/ledger.(*Book).Append(ledger.go:25)
 40          ledger.(*Book).Append(ledger.go:25)│           main.placeOrder(main.go:36)
 40            ledger.(*Book).writeLine(ledger.g│           main.main(main.go:42)
 40          ledger.(*Book).Append(ledger.go:28)│
 199       main.placeOrder(main.go:32)          │    32  func (b *Book) writeLine(f *os.File, item, price string) error {
 79          main.quote(main.go:26)             │>   33      _, err := fmt.Fprintf(f, "%s %s\n", item, price)
 40          main.quote(main.go:22)             │    34      return err
 40          main.quote(main.go:17)             │    35  }
```

`e` opens the file in your editor at the traced line, `E` at the start
of the function. The terminal UI comes back when you leave the editor.
`i` shows the language's own code, `l` scrolls the source.

A file from a source jar opens as a read-only copy.

The editor is `$EDITOR`, else `$VISUAL`, else `vi`. Options are fine:
`EDITOR='code --wait'`. The line works with vi, vim, neovim, nano,
emacs, micro, kakoune, helix, VS Code and its relatives, Sublime Text,
Zed and the JetBrains editors. Any other editor, or a script of your
own, gets the file without the line.

## As text

```sh
iormeshctl show code                    # every process's call tree
iormeshctl show code 'Store.save*'      # functions: callers, calls, source
iormeshctl show code -json
```

A function is named whole, without its package and class, or as
`function(file:line)`, with `*`.

## Limits

- Only functions that led to a file or socket call are there. iormesh
  sees calls into the kernel, not every function that runs.
- **Java stacks have at most the 10 innermost functions**, the JDK's
  included. In a deep framework a tree begins in the middle, and one
  method can begin several.
- The tree has the 64 busiest stacks of a process and says how many it
  left out.
- A file is found by the end of its path. When two in your directories
  fit equally well (`x/util/io.py` in two of them), none is shown:
  name the project's own directory, not the one above it.
- `find-source` knows the functions that did I/O, not the whole program.
  A checkout of which one function was seen under a common file name is
  only listed as `perhaps`.
- A Java class does not name its jar. When two versions of a library fit
  alike, `find-source` takes one and names the other.
- Files over 1 MiB, and generated code that is not in your directories,
  have no source.
- **The site holds the source files it shows.** Whoever gets the
  folder can read them. `iormeshctl source -rm -project shop` and a new
  `build` leave them out.

Why it is built this way are decisions #92 and #93 in
[code-browser](decisions/decided/code-browser.md).
