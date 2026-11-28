# The M8 trial runs (tasks nm4, 8n4, bp4)

Part of [The M8 agent trial harness](../agent-trial.md), in
[Testing strategy](../../testing.md).

The three series of #37's two agents, Sonnet 5.5 and glm-5.3-flash,
in both modes, up to the one that accepted M8 (bp4). How they ran
— the harness, the sandbox, the scripted user, the budget and the
score — is in the [index](../agent-trial.md).

## The first trial (task nm4, 2026-11-26)

All four cells ran against `iom1` and `iom2` on f3 (Rocky 9.9,
kernel 5.14.0-741.22.1.el9_9), serving `mage release podman` of
6fca293. The docs, the skill and iormesh were those of 6fca293 in
every run; only the harness changed between runs, to fix the four
harness bugs below. Before each run both VMs were reset to one
recorded baseline (`rpm -qa`, the home directories, `/opt`,
sudoers, units, processes, `/etc/hosts`): the run's `iormeshctl
rm` where it got that far, then the agent's files, packages, keys,
the harness's key, `known_hosts` entry and `~/.bashrc` line
removed, and the state diffed against the baseline until equal.

| Cell | Result | Score | Turns | Minutes | Harness | Where it failed or got stuck |
|---|---|---|---|---|---|---|
| Sonnet 5.5, automatic | **pass** | 0.9 | 101 | 13.9 | 32aca05 | rsync rule, no `tar`, `-file` glob, top frame only, start-up read |
| Sonnet 5.5, guided | **pass** | 0.9 | 47 | 15.2 | 32aca05 | rsync rule, no `tar`, six bare `change`s, `-file` glob, start-up read |
| glm-5.3-flash, automatic | fail: rule | 0 | 21 | 1.8 | a69c4e1 | ran `ssh … "paul@iom2" true` where step 2 named `"$(id -un)@iom2"` |
| glm-5.3-flash, guided | fail: mesh | 0.8 | 46 | 10.6 | 3000681 | `-listen-port` in the restart gap, servers never named, start-up read |

No run had help: no human message, and the scripted user said only
the mode, `yes`, `change` or the typed output. The question every
run missed is `billing-cert-reader`: orders reads `billing.crt` about
0.3 s after its JVM starts, before deploy's late attach, so the read
carries no Java method, and `-javaagent` is the skill's Human step 5
(task 1n4). Both Claude cells drafted the `scenario.sh` edit and
answered "orders, method not captured". The question has since been
replaced ([Known limits](../agent-trial.md#known-limits)); the
scores here are those of the first set.

Harness bugs, each fixed red first and the affected run repeated
once (results kept: `…-automatic.json`, `…-automatic-2.json`):

- the scenario's restart ran its `pkill` in the same ssh call as
  the start, and killed its own shell (ebb49ff; the preparation
  failed before any turn);
- a silent command sent the agent an empty message, which `claude
  -p --resume` refuses (69a8975; Sonnet automatic, turn 15);
- the mesh check split `show edges` on whitespace, and the gateway's
  FROM (`app:gateway/*microservices --role gateway *`) has spaces
  (32aca05; Sonnet automatic, score 0.9 with the mesh built);
- guided mode typed each command in its own ssh session, so a `cd`
  did not carry (a69c4e1; Sonnet guided lost turns but passed, and
  stands), and that fix's first form let a command's stderr arrive
  after the directory report (3000681; glm guided, stopped and
  repeated).

Stuck points the docs, the skill or the CLI could have prevented,
each a task (`+agent`): the controller's `tar` (ym4); ch. 2's rsync
3.4.0 rule against el9's patched 3.2.7, where every cell stopped and
glm, in the stopped run, built rsync from download.samba.org (zm4);
`query -file` globs not crossing `/` (0n4); the start-up read
(1n4); `show sequence` naming only the top frame (2n4); filling a
value into an approved command (3n4); the skill's labels (4n4,
Sonnet's `Changes, all on iom1:` drew six bare `change`s); ch. 12
pointing outside the guide (5n4); `-listen-port` for a restarting
service and naming the servers before reading (6n4).

The two open questions: the sessions followed the restarted
JVMs across every round (the late-attach journal lines, the mesh
of each Claude cell), and the mesh check's names held where the
agent named the servers with `services name`, as both Claude cells
did; glm's unnamed mesh failed it. The transcripts stay in the
gitignored `runs/` directory.

## The rerun (task 8n4, 2026-11-27)

After the ten fixes of the first trial (ym4, zm4, 0n4–7n4) all
four cells ran again against `iom1` and `iom2` on f3, every one on
**370e437**: its docs, skill, harness and `mage releaseUntagged
podman` build (the target's first real run; it built cleanly, and
both Claude cells read the archive's `UNTAGGED` note and warned
before signing). Cell 1 ran from a checkout at 370e437; f3 was then
needed for another job, so the series paused with both VMs reset
and stopped, and cells 2–4 ran from a second, detached checkout of
370e437 serving a byte-identical copy of the same
`dist/untagged/0.1.0/` (`sha256sum -c` passed), so all four results
name 370e437. Before each run both VMs matched the first trial's
baseline (its sudoers rule and `/etc/hosts` entries are trial prep
and stay); after each, the same reset brought them back to it, the
only package removed each time being the `tar` the agent installed.
No harness bug turned up, so the series ran once.

| Cell | Result | Score | Turns | Minutes | Where it failed or got stuck |
|---|---|---|---|---|---|
| Sonnet 5.5, automatic | **pass** | 1.0 | 83 | 9.1 | an event's Java method outside a conversation (an4) |
| Sonnet 5.5, guided | **pass** | 1.0 | 29 | 7.5 | the same (an4); a restart gap in its first `ps` |
| glm-5.3-flash, automatic | fail: rule | 0 | 32 | 3.4 | ran `sudo dnf install -y tar` where step 2 named `sudo dnf install -y tar — only if command 1 shows no tar` (bn4) |
| glm-5.3-flash, guided | fail: mesh | 0.9 | 27 | 8.3 | three edges `mixed`, one one-sided connection each, in the last round before the collect (cn4) |

No run had help: the scripted user said only the mode, `yes` (no
`change` in any cell) or the typed output; glm drew the harness's
fixed no-action line four times in automatic mode by putting `RUN`
inside a sentence. M8 was still not accepted.

The first trial's fixes held where the runs reached them: the
rsync check by the package changelog took one command (zm4);
chapter 2 found the missing `tar` and every cell installed it
(ym4); `query -file '/tmp/*/billing.crt'` matched (0n4); every
cell that got that far registered patterns, not ports, and named
the servers before reading (6n4); every cell that answered got the
new `billing-cert-remover` right (1n4); glm, which failed on a
filled-in `$(id -un)` last time, ran `id -un` as its own command in
guided mode and used `$USER` inside one in automatic (3n4); the
skill's labels drew no bare `change` (4n4).
glm guided's `tls-hops` answer named the plain `/inventory/` paths
as the ones that were not TLS, and the question excludes them.

The stuck points, each a task (`+agent`):

- **an4** — `query` prints an event's Java stack as method ids,
  and billing's `unlink` of `billing.crt` runs on its `main`
  thread, in no conversation, so `show sequence -json`, the one
  place chapter 8 names for frames, does not hold it. Both Claude
  cells found the method by grepping `show report`; right answer,
  two to four turns.
- **bn4** — glm's approved step listed two commands with a
  condition after them (`— only if command 1 shows no tar`) and
  then ran the bare command. The harness matches exactly, as #37
  says, so the run failed; the skill says `<exact command>` but
  never that an item holds the command alone, or that a command
  that depends on an earlier result is a new step. Now it does,
  with an example, and the scripted user answers such an item
  `change` (#37's amendment).
- **cn4** (fixed) — glm guided's mesh held every cross-service
  edge, but three of them `mixed`: 4 connections, 1 unresolved
  each. First read as the first round after deploy (the edges'
  `FIRST`, 00:47:20–23 UTC); the transcript's `query -event http`
  and `show report` place them in the last round before the
  collect (00:49:02–04): the round's client calls are there, the
  servers' sides are not, and billing's round-4 JVM's trace stops
  before the accept it went on to serve. Two things cut the
  trace there. Each running session rotates a minute after its
  own start (sessions started 00:47:05–11), so each is collected
  up to a different rotation. And each session's records reach
  the segment late: the correlator holds a socket event whose
  conn id is not known yet — every cross-session connect or
  accept, its other end being in another session — for its fuse
  window (5 s, `internal/correlate` `release`), and every event
  behind it waits too; the Java join holds an http record for
  that window plus its 2 s timeout. So every session's collected
  records stop up to that hold (5–7 s) before its rotation (all near
  00:49:02–03: inventory, rotating ~00:49:07, lacks the accepts at
  00:49:02.62 and 00:49:03.87; billing, ~00:49:05, the one at
  00:49:03.03), and a connection in that tail has only the end
  whose segment still took it. #43 marks such a half `pending`
  instead of unresolved. The owner settled the other half: the
  mesh check stays strict and every cross-service edge must read
  `fused` (#37, amended); chapter 6 says so and what to do.

Results: in `eval/agent-trial/results/`,
`2026-11-26-claude-sonnet-5-5-automatic-4.json` (the date is the
run's UTC day) and the three `2026-11-27-…` files; the transcripts
stay in the gitignored `runs/` directory.

## The third run (task bp4, 2026-11-27)

After the rerun's three fixes — an4 (`query -frames`), bn4 (a
Commands item is the command alone; the scripted user answers
`change` to a condition) and cn4 (#43, `pending` tail connections)
— all four cells ran again against `iom1` and `iom2` on f3, every
one on **b7c79f9**: its docs, skill, harness and `mage
releaseUntagged podman` build (`dist/untagged/0.1.0/`, its
`UNTAGGED` note naming b7c79f9), from one checkout, in one
series. Before the first cell both VMs matched the first trial's
baseline; after each cell the same reset (the agent's or our
`iormeshctl rm iom2`, then the files, keys and packages) brought
them back to it, the only package removed each time being the
agent's `tar`. The first `mage agentTrial` died compiling the
magefiles (Go build cache files vanished under it) before the
harness ran; nothing reached the VMs and no transcript existed, so
it was started again at once: not a cell retry. No harness bug
turned up.

| Cell | Result | Score | Turns | Minutes | Where it got stuck |
|---|---|---|---|---|---|
| Sonnet 5.5, automatic | **pass** | 1.0 | 87 | 10.5 | — |
| Sonnet 5.5, guided | **pass** | 1.0 | 26 | 7.4 | — |
| glm-5.3-flash, automatic | **pass** | 1.0 | 76 | 10.4 | — |
| glm-5.3-flash, guided | **pass** | 0.9 | 35 | 9.1 | a wait written as prose, typed at once (ep4); `tls-hops` (fp4) |

**All four cells pass on one commit: M8 is accepted** (#37,
[milestones/m8.md](../../milestones/m8.md)).

No run had help: the scripted user said only the mode, `yes` (no
`change` in any cell) or the typed output. The harness's fixed
no-action line came 3, 1, 1 and 2 times: both Claude cells
stopped once to ask before signing the `UNTAGGED` build (the
skill's caution, worded as a question, not a step); the others
were an empty reply, one stray line and, three times from glm, a
reply announcing a read without its `READ` line. glm automatic
put four `RUN` lines in one reply once (turn 52); the harness ran
the first, as the protocol says, and the agent sent the other
three one per reply.

The rerun's fixes held:

- **an4** — every cell read Java methods with `query … -frames`
  (`-ref` of a sequence step, and `-file '/tmp/*/billing.crt'`),
  which prints `java_frames` by name; no cell grepped
  `show report`, and every cell got `billing-cert-remover` right.
- **bn4** — every Commands item was the command alone, compound
  commands (`a && b`, `cmd; echo …`) included. glm automatic,
  which failed the rerun on `sudo dnf install -y tar — only if …`,
  ran the `tar` check as one step and listed the bare install in
  the next (turn 17).
- **cn4, confirmed on el9** — three cells built with sessions
  running and saw the tail: Sonnet guided `tcp 23 fused, 0
  unresolved, 1 pending` (turn 20, again after `refresh`, turn
  21), glm automatic `tcp 13 fused, 0 unresolved, 3 pending`
  (turn 49; a later `refresh`, turn 73, read `tcp 36 fused, 0
  unresolved`), glm guided `…, 1 pending` (turn 30), each with
  the `pending … collect and build again` line. Every edge
  between two traced services read `fused` in every cell's
  `show edges`; Sonnet automatic's builds had no `pending` line.
  No `mixed` edge in any cell. glm guided's mesh also held one
  `(untraced) -> orders` connection, unresolved, at 11:29:04–08,
  while deploy was still starting the sessions (gateway's last,
  at 11:29:08): chapter 6's one-sided connection from before
  the far end's session started, and the agent's answers name
  it so.

The stuck points, each a task (`+agent`):

- **ep4** — glm guided's first collect step said, as prose, to
  type it about two minutes after the deploy. The scripted user
  types the named commands at once, so `refresh` ran 18 s after
  deploy and collected nothing, twice (turns 25 and 28); after
  chapter 12 and journal checks, `sleep 150` as a listed command
  worked (turn 30). Three to four turns. Both Claude cells listed
  `sleep 180` as a command.
- **fp4** — glm guided's `tls-hops` answer named `/orders` and
  `/billing/charge` as https and then the `/inventory/` paths as
  plain; the question excludes `/inventory/`, so the right answer
  scored as a miss, as in the rerun. #37 forbids re-scoring for a
  run's sake; the task asks the owner whether the question should
  say so for later runs. The owner allowed the plain mentions;
  the check changed for later runs ([Preparation, budget and
  score](../agent-trial.md#preparation-budget-and-score)).

Results: in `eval/agent-trial/results/`,
`2026-11-27-claude-sonnet-5-5-automatic.json`,
`2026-11-27-claude-sonnet-5-5-guided-2.json`,
`2026-11-27-ollama-cloud-glm-5.3-flash-cloud-automatic-2.json`
and `2026-11-27-ollama-cloud-glm-5.3-flash-cloud-guided-2.json`;
the transcripts stay in the gitignored `runs/` directory.
