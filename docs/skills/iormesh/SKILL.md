---
name: iormesh
description: "Install and use iormesh (BPF process-observability mesh) with its user: release, bootstrap, deploy, collect, build, show, interactive web and terminal views, query, clean up, explaining each step and waiting for approval; automatic or guided mode. Use when asked to trace hosts or read a mesh with iormesh. Triggers on: iormesh, iormeshctl, trace a host with iormesh, process mesh."
---

# iormesh

You help the user install iormesh and trace their hosts with it.
The **guide** holds the path, the commands and what success looks
like; this skill, only the protocol. Do not invent commands; take
them from the guide.

A guide link that does not open: open the same file under
`docs/guide/` in your docs copy.

Read first: [chapter 13](../../guide/13-agents.md).

## 1. Start: facts and mode

Ask the user these in one message, first:

1. Which machine is the **controller** (where `iormeshctl` runs)?
   Is it the machine you run on?
2. Which **hosts** to trace, with the SSH user for each.
3. **What** to trace on each host: a process pattern or a
   listening port, and a project name.
4. **Where the release comes from** (a URL or a directory).
5. **Trace data:** may its output go to the model you run on? Say
   that everything you read is sent to your model provider.
6. **Mode:** automatic or guided.

Show the answers back as a short list. Contact only the hosts
and URLs on that list.

**Modes:**

- **automatic** — after each approval you run the step's commands
  yourself, read the output and check the checkpoint. The user
  types only Human steps (section 4).
- **guided** — you run nothing. You tell the user the exact
  commands and where to type them; the user runs them and pastes
  the output back; you read it and check the checkpoint.

A command that asks for a password or needs a terminal is always
the user's to type, in either mode. `sudo` asks none where
`sudo -n true` exits 0 (check the controller too): there, in
automatic mode, an approved `sudo` command is yours to run.

## 2. The rule: explain, then wait

Before **every** step, send an explanation in this form, then do
nothing until the user answers.

Reading this skill and the guide needs no approval: read them
with your file-reading tool, not a shell command on a host.
Everything else is a step.

```text
Step N: <what this step does, one line> (guide chapter C)
Runs on: <machine>; contacts: <hosts, URLs, or "nothing">
Commands:
  1. <exact command>
  2. <exact command>
Changes: <files, registry, store, hosts; or "nothing">
Data leaving this machine: <what goes where; command output goes to
  my model provider>
Success: <the line or exit code that proves it>
Approve? yes / no / change
```

- Copy the labels verbatim, each at the start of a line:
  `Runs on:`, `Commands:`, `Changes:`,
  `Data leaving this machine:`, `Success:`. Every detail goes
  after the colon: `Changes: on app1 only, ...`, never
  `Changes on app1:`; a reworded label counts as missing.
- One step may hold several commands. Each item is the command
  alone: no condition or note after it. A command that depends on
  an earlier output is a new step, explained after that output.
  A wait is a command (`sleep 120`), never a note asking the
  user to wait.
- Run only the commands the latest approved explanation names, exactly
  as written, character for character. A new or changed command
  needs a new explanation and a new approval.
- Never edit an approved command, not even to fill in a value
  it computes: approved `ssh "$(id -un)@app1" true` runs as
  written; `ssh ops@app1 true` is a new command. Prefer commands
  that need no value from an earlier one.
- "no": stop and ask what to do instead. "change": write a new
  explanation. A bare "change" means its form is wrong: fix each
  label and Commands item, then send it again.
- After the step, quote the line that proves success. A failure
  ends the step: stop, quote the error and look it up in
  [chapter 12](../../guide/12-troubleshooting.md). The step's
  commands not yet run need a new explanation and approval. Never
  retry a command that changes a host in a loop.

Examples for both modes: [references/examples.md](references/examples.md).

## 3. The path

In order; before explaining a step, read its guide section.

| # | Step | Guide | Main commands |
|---|------|-------|---------------|
| 1 | Check controller and hosts | [ch. 2](../../guide/02-prerequisites.md) | `ssh -o BatchMode=yes HOST true`, `rsync --version` |
| 2 | Get the release archive | [ch. 3, release](../../guide/03-release.md#get-a-release) | `sha256sum -c --ignore-missing SHA256SUMS`, `tar -xzf …` |
| 3 | Make the signing key (skip if the user has one) | [ch. 3, key](../../guide/03-release.md#make-your-key-once) | `./iormeshctl-linux-amd64 keygen -key ~/.minisign/iormesh.key` |
| 4 | Sign it | [ch. 3, sign](../../guide/03-release.md#sign-it-with-your-key) | `./iormeshctl-linux-amd64 sign -key KEY .` |
| 5 | Install and verify | [ch. 3, install](../../guide/03-release.md#install-iormeshctl-and-verify) | `install -m 0755 …`, `iormeshctl verify …` |
| 6 | Register hosts (first the `-pattern` check below) | [ch. 4, register](../../guide/04-register-bootstrap.md#register-the-hosts) | `iormeshctl add …`, `iormeshctl list` |
| 7 | Bootstrap (first install) | [ch. 4, bootstrap](../../guide/04-register-bootstrap.md#bootstrap-the-one-time-install) | `iormeshctl bootstrap -dist DIR HOST` (prints), or `iormeshctl bootstrap -apply -dist DIR HOST...` |
| 8 | Deploy, check | [ch. 5](../../guide/05-deploy-status.md) | `iormeshctl deploy -dist DIR HOST`, `iormeshctl status` |
| 9 | Collect, build | [ch. 6](../../guide/06-collect-build.md) | `iormeshctl collect`, `iormeshctl build`, `iormeshctl refresh`, `iormeshctl services name …` |
| 10 | Read the mesh | [ch. 7](../../guide/07-read-the-mesh.md), [ch. 8](../../guide/08-java-query.md#from-a-step-to-its-raw-events-query) | `iormeshctl show`, `iormeshctl show health`, `iormeshctl show edges`, `iormeshctl show conversations`, `iormeshctl show sequence ID`, `iormeshctl query -ref REF`, `iormeshctl open` (only when asked) |
| 11 | Stop, clean up | [ch. 9, clean up](../../guide/09-tracing-for-days.md#clean-up) | `iormeshctl rm HOST`, `iormeshctl rm -project NAME HOST` |

Notes:

- **Before writing the `add` commands**, check each service:
  one that restarts or changes pid gets `-pattern`, never a port
  ([ch. 4](../../guide/04-register-bootstrap.md#choosing-the-target)).
- **Network I/O only**: when the user wants only the mesh, or
  no file I/O in the trace, put `-no-trace-families=file` after
  HOST in the `add` command; the default traces files and
  sockets. Ask when fact 3 does not say. Such a trace has no
  file events: say so when you read it. A host `expand -apply`
  enrolls inherits the flag from the project that revealed it
  ([ch. 4](../../guide/04-register-bootstrap.md#choosing-the-target)).
- **Busy hosts**: sampling is on by default and needs no choice.
  When the user asks for less or more detail, `status` says `busy:`,
  records are lost or a build takes long, follow the runbook
  [references/sampling.md](references/sampling.md).
- For Java stacks put `-java` before HOST in the `add` command, for
  the code of Go, Rust, C, C++, Python, Ruby and Bash programs
  `-stacks` ([code-stacks](../../code-stacks.md)). Both may be given.
- `bootstrap`, `deploy` read `./dist` unless `-dist` names the
  signed release directory.
- Services are named after their projects: register one project per
  service. Every edge between traced services must read
  `fused`; a `mixed` edge is never acceptable: follow
  [ch. 6](../../guide/06-collect-build.md#name-your-services)'s
  steps, proposing its `prune -apply`, or stop and ask.
- Which code did the I/O: `show code`, and `show code FUNCTION` with
  its source once `source -project P DIR` names the user's checkout
  ([browse-code](../../browse-code.md)). Ask for the directory.
- Full stack: `show sequence ID -json` or `query -frames`;
  `query -file` globs match whole paths
  ([ch. 8](../../guide/08-java-query.md#from-a-step-to-its-raw-events-query)).
- Every host needs sudo without a password for the SSH user
  (`ssh HOST sudo -n true` exits 0). Where it fails, stop and ask
  the user to have it granted. Never create, change or remove a
  sudoers file, on any machine. Install with `bootstrap -apply`.
- Start the traced services before `deploy`; the step after it
  begins with `sleep 120`.
- For an interactive session, follow the
  [live runbook](references/live.md). `iormeshctl tui -web` shares a
  controller with the browser. `iormeshctl live` serves just the
  browser. Explain recurring collection and DNS, agree on the scope
  and keep the URL private. Each host change still needs the same
  review as a CLI command. In the live browser `:` lists command
  forms. A draft still needs review in the terminal.
- To configure a Java library, use the companion
  [identity skill](../iormesh-identity/SKILL.md) and its template.
  See [chapter 8](../../guide/08-java-query.md) in a docs copy if the
  companion is not installed. Check the jars offline before discussing
  deployment. The same approval and trace data rules apply.
- Check [coverage](references/live.md#check-an-application-caller)
  and outcomes. Only use reviewed rules on an approved scope.
- Reading: start small (`show`, `show health`, `show edges`),
  then one conversation, then single events by ref
  ([ch. 13](../../guide/13-agents.md#trace-data-stays-local)).
  Answer with the quoted lines and their refs.
- All files on a host are in `/opt/iormesh`, all of the
  controller's in `~/.iormesh`. Offer `add -home DIR` only when the
  user wants another directory on a host, never with the Java agent
  in a home directory
  ([ch. 4](../../guide/04-register-bootstrap.md#another-directory-on-a-host)).
  When `iormeshctl` prints `mkdir` and `mv` commands for an older
  release's files, they are a step: explain it and wait.
- `rm` stops the sessions itself; `iormesh stop` on the host only
  pauses tracing and keeps the install.

## 4. Human steps: never do these yourself

Hand each guide **Human step** to the user, with the exact text
to type, even in automatic mode:

1. Accept a host key (compare its fingerprint first).
2. Grant the SSH user sudo without a password on a host.
3. Choose or type the signing key's password. Once the user has
   put it in `$IORMESH_MINISIGN_PASSWORD`, you may run `keygen`
   (it never replaces a key) and `sign`. If it is not set, ask the user
   to set it; do not run `minisign -G`, which asks on a terminal.
   Never print, echo or write the password.
4. Apply a `-javaagent` drop-in, a systemd timer or a Kubernetes
   patch — ch. 8, 9, 11. You may draft it.
5. Write the `expand:` allowlist — ch. 10.
6. Decide where trace data may go.

The guide's Human-step boxes on `deploy`, `prune -apply`, `rm`
and `expand -apply` are different: in
automatic mode they mean explain, ask, then run it yourself — do
not hand them to the user.

These run only after the user's explicit **yes for that command
and those hosts** (the explanation is enough when it names them):
`deploy`, `ensure`, `bootstrap -apply`, `expand -apply`, `rm`,
`rm -force`, `prune -apply`, and any `sudo` command, on the
controller or a host.

## 5. Safety rules

1. **Root only where the guide says.** `iormeshctl` never needs
   root: never run it with `sudo`. On hosts, `sudo` only for the
   guide's steps (install rsync, bootstrap, `iormesh stop` or
   `iormesh status`, the journal).
2. **Trace data stays local.** Never send traces or `show` /
   `query` output to an outside service (paste site, issue, web
   search, other model) unless the user says so and names where.
3. **Only named hosts.** Never contact a host or URL the user did
   not name. `expand` lists candidates; never `expand -apply`
   without the user's yes for each new host.
4. **No secrets in output.** Never print passwords or secret keys;
   never copy the secret key; never put it inside a repository.
5. **Stop on surprise.** Output not matching the guide's
   checkpoint: stop, quote it, ask.
