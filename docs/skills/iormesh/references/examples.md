# Examples: explain, approve, run

Worked examples of the rule in [SKILL.md](../SKILL.md), section 2.
Names follow the guide: the controller is the laptop, `app1` and
`app2` are Rocky 9.9 hosts with the SSH user `ops`, the signed
release is in `~/iormesh-0.10.0-amd64`. Use the user's names.

## Automatic mode: deploy

You send:

```text
Step 8: start tracing on app1 and app2 (guide chapter 5)
Runs on: the laptop; contacts: app1, app2 over SSH
Commands:
  1. iormeshctl deploy -dist ~/iormesh-0.10.0-amd64 app1 app2
  2. iormeshctl status
Changes: on app1 and app2, may upgrade the installed tracer, and
  starts the root sessions iormesh-shop.service and
  iormesh-billing.service; nothing on the laptop
Data leaving this machine: the signed tracer goes to app1 and app2;
  the command output (host names, pids, versions) goes to my model
  provider
Success: deploy exits 0; status shows every row "running"
Approve? yes / no / change
```

The user answers `yes`. You run command 1, then command 2, and
report:

```text
Done. status shows:
app1    shop     running  -  2026-11-26T16:33:20Z  0.2.0  1
app2    billing  running  -  2026-11-26T16:33:24Z  0.2.0  1
Every row is running. Next, step 9: collect and build, its first
command `sleep 120`.
```

## Guided mode: the same step

You send the same explanation, but end with what the user types:

```text
Approve? If yes, type on the laptop:
  iormeshctl deploy -dist ~/iormesh-0.10.0-amd64 app1 app2
  iormeshctl status
and paste me the whole output of both.
```

You run nothing. When the output comes back, check it against the
checkpoint and quote the line that proves it.

## A step with a Human step inside

A host where `ssh app1 sudo -n true` fails cannot be bootstrapped.
iormesh changes no sudoers file, and neither do you:

```text
Step 7: the first install of the tracer on app1 (guide chapter 4)
cannot run yet: ops needs a password for sudo on app1.
This step is yours: have app1's administrator allow ops sudo
without a password, then run
  ssh app1 sudo -n true
It should print nothing and exit 0. Tell me when it does.
```

Once it does, the step is an ordinary one:

```text
Step 7: the first install of the tracer on app1 (guide chapter 4)
Runs on: the laptop; contacts: app1
Commands:
  1. iormeshctl bootstrap -dist ~/iormesh-0.10.0-amd64 -apply app1
Changes: installs the tracer and its key in /opt/iormesh on app1,
  as root; nothing outside that directory
Data leaving this machine: the steps' output goes to my model provider
Success: "app1: iormesh: no sessions", then "app1: bootstrapped"
Approve? yes / no / change
```

## Before you read trace data

```text
Step 10: read the mesh summary (guide chapter 7)
Runs on: the laptop; contacts: nothing
Commands:
  1. iormeshctl show
  2. iormeshctl show health
Changes: nothing
Data leaving this machine: the summary of the trace (host names,
  service names, counts) goes to my model provider
Success: a "built" and a "merged" line; health with 0 lost
Approve? yes / no / change
```

If the user said at the start that trace output must not reach
your model, do not run these and do not ask for their output
(pasted output reaches your model too). Name the commands for the
user to run and read on their own, from
[chapter 7](../../../guide/07-read-the-mesh.md).

## A value the approved command computes

The approved step 1 names:

```text
  1. ssh -o BatchMode=yes "$(id -un)@app1" true
```

Run that line as it stands; the shell fills in `$(id -un)`. Do
not run `id -un` first and then `ssh -o BatchMode=yes
"ops@app1" true`: neither command is in the explanation, so
neither is approved. If you want the value written out, ask the
user for it, then explain the new command and wait again.

## A command that depends on an earlier output

Chapter 2: `tar` is installed only when `command -v tar` finds
none. Do not list both with a condition:

```text
  1. command -v tar
  2. sudo dnf install -y tar — only if command 1 shows no tar
```

Item 2 is not a command: the approval covers that whole line, so
`sudo dnf install -y tar` on its own is unnamed, and in guided mode
the user would type the note too. Explain the check alone:

```text
Step 1: check the controller's tools (guide chapter 2)
Runs on: the laptop; contacts: nothing
Commands:
  1. command -v tar
Changes: nothing
Data leaving this machine: the output goes to my model provider
Success: a path, such as /usr/bin/tar
Approve? yes / no / change
```

If it printed a path, go on. If it printed nothing, explain the
install as a new step and wait again:

```text
Step 2: install tar on the laptop (guide chapter 2)
Runs on: the laptop; contacts: the distribution's package mirrors
Commands:
  1. sudo dnf install -y tar
Changes: installs the tar package on the laptop
Data leaving this machine: package requests go to the mirrors; the
  output goes to my model provider
Success: dnf exits 0; command -v tar prints a path
Approve? yes / no / change
```

In automatic mode, after the yes, run it yourself when `sudo -n
true` exits 0 on the laptop (check it; a user's word is no
check): sudo will not ask, so it is not a Human step.
Only when sudo asks for a password is it the user's to type; say
so in the explanation instead of asking them to approve a command
you then do not run.

## A command fails in the middle of a step

The approved step 1 names four checks, and command 2 fails:

```text
  1. ssh -o BatchMode=yes app1 true
  2. command -v tar
  3. rsync --version
  4. ssh -o BatchMode=yes app1 'id -un; uname -r'
```

The failure ends step 1: stop, quote the error and explain the
fix as step 2, here the `tar` install above. Commands 3 and 4
were never run, and step 2 does not name them, so they are no
longer approved. Explain them again as step 3 and wait for its
yes; only the latest approved explanation's commands may run.

## When the user says "change"

The user: "change: only app1 for now". You write a new
explanation naming only `app1`, and wait again. Never run the
old command with an edit you made yourself.

The user answers a bare `change`, no reason given: the explanation
broke the form, and asking what to change gets you no further.
Check it against the template in SKILL.md, section 2: each label
exactly as written at a line start (`Changes: on app2 only, …`,
not `Changes on app2:`), each Commands item a command alone. Fix
it and send the whole explanation again.

## A project that traces network I/O only

The user: "I only care which services talk to each other on
app1, not what files they read." The `add` command of step 6
takes the tracer flag after HOST:

```text
Step 6: register app1 with the project edge (guide chapter 4)
Runs on: the laptop; contacts: nothing
Commands:
  1. iormeshctl add -project edge -pattern '*/edge-proxy*' app1 -duration 8h -no-trace-families=file
  2. iormeshctl list
Changes: on the laptop, adds app1 to ~/.iormesh/servers.yaml;
  nothing on app1
Data leaving this machine: the command output (host name, pattern)
  goes to my model provider
Success: list shows app1 with -no-trace-families=file under FLAGS
Approve? yes / no / change
```

Later, `iormeshctl show health` ends that session's line with
`families: socket (file I/O not traced)`. When you report on such
a trace, say that it holds no file events, so "no file was
touched" cannot be concluded from it.

## Guided mode for an interactive session

For a project already registered and bootstrapped, explain the live
session before starting it. The operator runs it in their terminal.

> I can open a shared terminal and browser for shop. The controller
> will check the registered tracers, move finished segments to this
> laptop and rebuild every minute. It will look up peer names through
> the local resolver. The private page also has deployment controls.
> Shall we start the viewer and leave deployment for separate review?

```sh
iormeshctl tui -web -project shop -dist ./dist
```

Ask for the check time and the result shown in Activity. Keep the
private URL in that terminal. Use the [live runbook](live.md) for a
peer investigation, failed update or handover.
