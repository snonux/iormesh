# Runbook: get the source of the libraries

For the agent: `iormeshctl find-source` lists libraries as `missing`, or
in the wrong version (`here`). It ends with their source on this machine
and named. Start with [find-source.md](find-source.md): it finds the
libraries this machine has already.

**Know first.**

- A library's version matters: the lines differ. Take the one in the
  traced name (`github.com/x/y@v1.2.3`, `rack-3.0.8`), never the newest.
- Each command below downloads from the language's package registry.
  That is a step: name the registry, and wait for a yes. A company often
  has a registry of its own; use the project's settings, and do not
  switch to the public one when it fails.
- **Only download, never build or install.** Installing can run a
  package's own code. The commands here do not.
- Do not write into the user's project. Where a command needs a
  directory, use one of its own, such as `~/.cache/iormesh-libraries`
  (`LIBS` below).

## 1. Is it worth it?

Sort `missing` by `functions`. Get the ones the user asks about, or the
first five. A library with one function is rarely read. Say what you
leave out.

## 2. Get it

| Language | Traced as | Command | Then |
|---|---|---|---|
| Go | `github.com/x/y@v1.2.3` | `go mod download github.com/x/y@v1.2.3` | step 3 |
| Rust | `tokio-1.40.0` | in the project's checkout: `cargo fetch --locked` | step 3 |
| Python | `requests` (no version) | `pip download --no-deps --only-binary :all: -d LIBS/wheels requests==VERSION`, then `python3 -m zipfile -e LIBS/wheels/FILE.whl LIBS/python` | `iormeshctl source -library -project P LIBS/python` |
| Ruby | `rack-3.0.8` | in `LIBS/ruby`: `gem fetch rack -v 3.0.8`, then `gem unpack rack-3.0.8.gem` | `iormeshctl source -library -project P LIBS/ruby` |
| Java, Maven | the package only | in the project's checkout: `mvn dependency:sources`, or for one `mvn dependency:get -Dartifact=GROUP:NAME:VERSION:jar:sources` | step 3 |
| Java, Gradle | the package only | the Maven command for one library | step 3 |
| C, C++ | a path of the machine that built it | the distribution's source package, unpacked: `apt-get source NAME`, `dnf download --source NAME` | `iormeshctl source -library -project P DIR` |

**Which version, where the trace does not say:**

- Python: `requirements.txt` or the lock file of the checkout. Else ask
  for `pip freeze` of the deployed environment.
- Java: from the package to the library with the build file
  (`com.zaxxer.hikari` is `com.zaxxer:HikariCP`), the version with
  `mvn dependency:list` or `gradle dependencies`.
- A Go library in `vendor/` is part of the checkout and needs nothing.

No source to get: a Python package that is compiled (`.so`), a jar
without `-sources`, a closed library. Say so, and go on.

## 3. Name it

What went into a cache of the language is found there:

```sh
iormeshctl find-source
iormeshctl find-source -apply
iormeshctl build
```

- `same` names other versions of a Java library that fit as well. Take
  the version from the build file. When it is not the one listed, name
  its jar: `iormeshctl source -library -project P FILE-sources.jar`.
- A library every project uses: leave out `-project`.
- Whole caches can be named too (`iormeshctl source -library
  ~/go/pkg/mod`). Then a new version needs no new `find-source`, but
  each build looks through all of it.

## 4. Check

`iormeshctl show code FUNCTION` for one function of each library: it has
a `library` line with the version you expect, and source without a
`note`. A `note` about another version: the version is wrong, back to
step 2.

## Reading library code

- Say whose code it is: the `library` line, or the user's.
- The user's own function that called the library is most often what they
  need. Go up the callers (`called by`) to the first one without a
  `library` line, and show that first.
