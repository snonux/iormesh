# Runbook: find the source of the traced projects

For the agent: the user points at a directory of checkouts, such as
`~/src`, and wants to read the traced code. Follow it top to bottom. It
ends with each project's source named and a build that shows it. What
the commands do is in [browse-code](../../../browse-code.md).

**Know first.**

- The command compares, you decide what it leaves open. It counts for
  each checkout how many traced functions are in it **at the traced
  line**. Never pick a directory because of its name.
- Nothing here contacts a host. Your files are only read, and
  `find-source` lists; `-apply` and `source` change the registry alone.
- Function names and paths go to your model provider, and with
  `show code FUNCTION` the source itself. Ask once whether that is fine.
- The site holds the source it shows. Say so before the user shares it.

## 1. Is there anything to look for?

```sh
iormeshctl show code
```

| You see | Do |
|---|---|
| call trees | step 2 |
| `no call stacks` | the project was traced without `-java` or `-stacks`: propose the `add` and `deploy` for it, then trace again |
| `no build` | `iormeshctl build`, then again |

## 2. Look

One command for all projects. Give every directory the user named; do
not add the home directory or `/`.

```sh
iormeshctl find-source -json ~/src
```

Per project: `functions` (how many to find), `fit` (how many are found),
`sources`, `libraries`, `missing`.

| `state` | It means | Do |
|---|---|---|
| `named` | the user named it before | keep it; is a `worse` one better by `fit`, say so |
| `found` | fits best, and by more than a name | step 4 |
| `tie` | several copies fit equally well | step 3 |
| `weak` | one function under a common file name | step 3 |
| `worse` | another copy of one above | nothing |

`seen` above `fit`: the file is there, but not the function at that
line. Up to a tenth is normal (generated code, macros). Much more means
that the copy is of another version: step 5.

## 3. Settle a tie or a weak one

Look, in this order, and stop at the first that decides:

1. **Which commit runs?** Ask the user for the deployed version, or
   where it is written (an image tag, a release). For a Go program,
   `go version -m BINARY` prints `vcs.revision`; on a host that is a
   step to explain first.
2. **Which copy has it?** For each `DIR`:

   ```sh
   git -C DIR remote get-url origin
   git -C DIR log -1 --format='%H %cd %D'
   git -C DIR status --short
   ```

   Another `origin` is a fork: ask which one is deployed. A copy
   without changes at the deployed commit wins over one with changes.
3. **Where does the user work?** Copies at one commit are the same
   to read, but `e` in the terminal UI opens the one that is named. Ask.

For `weak`, compare one more function by eye: `file` and `line` of the
project's functions are in `iormeshctl show code -json`. No second match:
do not name it, and tell the user.

Ask in one message, with a line per project:

```text
billing: ~/src/billing (main, 2 days old) and ~/src/billing-fix
(branch fix-vat, 3 changed files) fit alike. Which do you work in?
```

## 4. Write it down

Explain the step and wait for a yes. Take what was `found`, then add
what the user chose:

```sh
iormeshctl find-source -apply ~/src
iormeshctl source -project billing ~/src/billing
iormeshctl build
```

- One checkout for several projects: repeat `-project`.
- A project with several checkouts: name each. `find-source` proposes
  the second one by itself.
- Wrong directory: `iormeshctl source -rm -project P DIR`.

## 5. The copy is of another version

Do not change what the user has checked out. Offer a second work tree at
the deployed commit, and name that instead:

```sh
git -C ~/src/shop worktree add ~/src/shop-deployed COMMIT
iormeshctl source -rm -project shop ~/src/shop
iormeshctl source -project shop ~/src/shop-deployed
```

## 6. What is `missing`

| Entry | It is | Do |
|---|---|---|
| has `library` | a library this machine does not have | [library-source.md](library-source.md) |
| Java, a package that is not the user's | a library: the class does not say which | [library-source.md](library-source.md) |
| `file` in the program's own directory | a checkout that is not below the directories you gave | ask where it is, then step 2 with that directory |
| `file` in a build directory (`target/`, `gen/`, `_obj/`) | generated code | offer to run the project's code generator; else leave it |
| a script of the system, `environment` (bash) | not the user's code | nothing |

## 7. Check

```sh
iormeshctl find-source
iormeshctl show code FUNCTION
```

Take the busiest function of each project from `show code`. Its source
must be there with a `>` at a line that makes a call, and without a
`note`. Then tell the user, per project: the directory, `fit` of
`functions`, and what is still missing and why. Never say that all is
found when `fit` is below `functions`.
