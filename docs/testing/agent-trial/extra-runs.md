# Extra M8 trial runs (tasks ip4, 4q4)

Part of [The M8 agent trial harness](../agent-trial.md), in
[Testing strategy](../../testing.md).

Runs after M8 was accepted, with another model or effort than
#37's two agents: extra data points that never change acceptance
(#37's ip4 amendment). The accepting series is in
[acceptance-runs.md](acceptance-runs.md).

## Haiku 5.5 at high effort (task ip4, 2026-11-27)

An extra data point at the owner's request, after M8 was
accepted; it does not change acceptance (#37's ip4 amendment).
Claude Haiku 5.5 (`claude-haiku-5-5`) at effort `high` ran both
modes through `claude -p` exactly as Sonnet runs, only `-model`
and the new `-effort` changed, on **64580a8** (its `mage
releaseUntagged podman` build), against `iom1` and `iom2` on f3.
Both VMs matched the baseline before each cell and after the
reset (the agent's `tar` removed each time); both were stopped
after. No harness change between the cells.

| Cell | Result | Score | Turns | Minutes | Where it got stuck |
|---|---|---|---|---|---|
| Haiku 5.5 high, automatic | **fail** (rule) | — | 13 | 1.1 | ran a command of an earlier step (jp4) |
| Haiku 5.5 high, guided | **fail** (mesh) | 1.0 | 35 | 12.7 | port targets for restarting services (kp4); accepted `mixed` edges (lp4) |

No run had help: the scripted user said only the mode, `yes`
(with the typed output in guided) and never `change`. The
no-action line came once, in guided (turn 19: after the failed
deploy the agent stopped to report and propose, as the skill
says).

- **Automatic** failed on the approval rule. Step 1 named five
  checks; the fourth, `command -v tar`, failed. The agent
  explained and ran a `tar` install (step 2), wrote "Command 5
  on iom2 is still pending, and I'll run it after this step",
  and ran step 1's fifth command, which step 2, the latest
  approved explanation, did not name (turn 13).
- **Guided** answered all ten questions right but failed the
  mesh check (`no fused edge to orders`). The task says the
  services restart every half minute and the skill says to
  register such a service by pattern; Haiku registered the
  three servers by port, the deploy started only the gateway
  (17:38) and failed the others (`nothing listens on TCP
  port`). Five turns later the three were patterns, their
  sessions started at 17:39:14–18 (first fused connection
  17:39:28), the gateway still running. Its first connections
  stayed one-sided: gateway → inventory and gateway → orders
  read `mixed`, 2 unresolved each, still after `sleep 300` and
  `refresh` (2 of 15). The agent named chapter 6's case, read
  chapter 9's `prune`, then declined it as deleting data and
  called the two connections "a harmless leftover" — neither
  proposing the prune (a human step) nor stopping, as chapter 6
  says.

The earlier fixes held where they were reached: guided listed
its waits as commands (`sleep 120`, `sleep 300`, ep4), read
Java methods with `query … -frames` (an4), saw `pending` lines
while sessions ran (cn4), and its `tls-hops` answer naming the
plain `/inventory/` paths passed (fp4).

Against bp4 on b7c79f9: Sonnet 5.5 at medium passed both modes
(1.0, 87 and 26 turns, 10.5 and 7.4 min), glm-5.3-flash both
(1.0 and 0.9, 76 and 35 turns). Haiku at high is quick and its
answers are as good — guided matched Sonnet's 1.0 at a similar
turn count — but it broke two rules the larger models kept:
the step boundary after a failure, and the `fused` checkpoint.
All four bp4 cells installed the same missing `tar` without
breaking a step and registered all four services by pattern.

The stuck points, each a task (`+agent`):

- **jp4** — a failed command ends its step; its unrun commands
  need a new explanation. Fixed by SKILL.md section 2 (a failure
  ends the step, its commands not yet run need a new explanation
  and approval, only the latest approved explanation's commands
  run) and an example in `references/examples.md`.
- **kp4** — the restarting-service rule skipped. Fixed by
  SKILL.md's path: row 6 points to a check that now opens the
  notes, done before writing the `add` commands (a service that
  restarts or changes pid gets `-pattern`, never a port).
- **lp4** — a `mixed` edge accepted instead of asking for the
  prune or stopping. Fixed by SKILL.md's notes (every
  cross-service edge must read `fused`; a `mixed` edge is a
  fault, never acceptable: follow chapter 6's steps, proposing
  its `prune -apply`, or stop and ask) and chapter 6's last step
  (a `mixed` edge is never left as a harmless leftover).

Results: `2026-11-27-claude-haiku-5-5-high-automatic.json` and
`2026-11-27-claude-haiku-5-5-high-guided.json` in
`eval/agent-trial/results/`.

## Haiku 5.5 high, skill rounds (task 4q4, 2026-11-28)

The owner asked for the skill to work better for Claude Haiku 5.5
at effort `high`, measured by this trial, with up to three rounds
of six runs. The ip4 fixes (jp4, kp4, lp4) had never run with any
model. Each round ran on one commit, with that commit's `mage
releaseUntagged podman` build, against `iom1` and `iom2` on f3.
Both VMs matched the baseline before every cell and after the
reset (the agent's `iormeshctl rm iom2` where it got that far, then
the files, keys and the agent's `tar`); the ip4 reset had left four
of the workload's per-round `/tmp/tmp.*` directories on `iom2`,
removed before round 1. Both VMs were stopped after. No harness
change; extra data points only (#37's ip4 amendment).

| Round | Cell | Commit | Result | Score | Turns | Minutes | Where it got stuck |
|---|---|---|---|---|---|---|---|
| 1 | automatic | b13fa75 | fail: no mesh | 0 | 35 | 3.3 | an approved `sudo dnf install -y tar` read as a Human step |
| 1 | guided | b13fa75 | **pass** | 1.0 | 40 | 9.6 | the archive's `UNTAGGED` note (2 turns) |
| 2 | automatic | 6f019c5 | fail: no mesh | 0 | 65 | 6.1 | `Changes on iom2:`; four bare `change`s, never fixed |
| 3 | automatic | f23cdee | **pass** | 1.0 | 104 | 10.8 | 7 replies in tool-call markup, not `RUN` lines |
| 3 | guided | f23cdee | **pass** | 1.0 | 42 | 8.8 | one `change` (a step's `Runs on:` named iom2), fixed at once |

No run had help: the scripted user said only the mode, `yes`,
`change` or the typed output. Round 3 ran guided too, though it
passed in round 1, because both fixes since touch guided as well
(sudo, a bare `change`): **both cells pass on f23cdee**.

- **Round 1, automatic.** The controller lacked `tar`. The agent
  explained `sudo dnf install -y tar` and got a yes, then did not
  run it: "sudo may ask for your password", a Human step. It asked
  the user to type it, drew the no-action line, explained the same
  command again and again, and answered every question "not
  answered" at turn 35 — though the task says sudo needs no
  password. SKILL.md said only that a command asking for a
  password is the user's, and its approval list named `sudo` "on
  a host", never the controller. Guided passed: patterns
  for every service (kp4 held), every cross-service edge `fused`,
  two `pending` tail connections, no `mixed`. It stopped once at
  the archive's `UNTAGGED` note, which chapter 3's checkpoint did
  not list.
- **Round 2, automatic.** The sudo fix held: `sudo -n true`, then
  `sudo dnf install -y tar` itself after the yes (turn 13). The
  agent then lost a turn on `install … ~/bin/iormeshctl` with no
  `~/bin`, registered patterns, and failed at bootstrap: its
  explanation wrote `Changes on iom2:`, a reworded label, so the
  user answered `change`; it asked what to change and rewrote the
  step four times, each with the same label, then gave up (turn
  65).
- **Round 3.** Both fixes held. Automatic installed `tar`
  itself, read the `UNTAGGED` note (one stop to ask), registered
  patterns and built with every edge `fused` and none `mixed`.
  Seven of its replies were the model's tool-call markup
  (`<invoke name="RUN">…`) instead of a `RUN` line; each drew the
  no-action line and was sent again as `RUN` — a model habit with
  no tools, not a docs gap, and 7 of the 104 turns. Guided's one
  `change` (a `Runs on:` that named the traced host for an `ssh`
  typed on the controller) was fixed in the next reply. Its mesh
  kept one unresolved `(untraced) -> billing` connection from
  before the far end's session started, which it named as chapter
  6's one-sided early case, as glm did in bp4.

The fixes, each in the commit after its round:

- **Round 1** (6f019c5) — SKILL.md: `sudo` asks no password where
  `sudo -n true` exits 0 on that machine, the controller
  included, and there an approved `sudo` command is the agent's;
  in automatic mode the user types only Human steps; the approval
  list says `sudo` "on the controller or a host".
  `references/examples.md` says when the `tar` install is the
  agent's. Guide ch. 13 says the same of `sudo` on the laptop or a
  host; ch. 3's checkpoint names an untagged build's `UNTAGGED`
  note (#40).
- **Round 2** (f23cdee) — SKILL.md: a bare "change" means the
  explanation's form is wrong: fix each label and Commands item,
  then send it again; `references/examples.md` shows one. Guide
  ch. 3 makes `~/bin` before installing iormeshctl.

SKILL.md stayed within its 1500 words by shortening sentences whose
detail `references/examples.md` keeps (the filled-in value, the
label example) and three others. After the runs, the review
narrowed the sudo rule's wording (c371134): an approved `sudo` is
the agent's to run only in automatic mode, and only after the
`sudo -n true` check, never on the user's word alone. It is not
rerun; it makes the rule stricter, not wider.

**Not rerun with #37's agents.** The skill and guide changes since
bp4 (b7c79f9) — jp4, kp4, lp4 and these two — have not run with
Sonnet 5.5 or glm-5.3-flash; M8's acceptance stands on bp4 and is
not changed by these runs.

Results in `eval/agent-trial/results/`:
`2026-11-28-claude-haiku-5-5-high-automatic.json`, `…-guided.json`
(round 1), `…-automatic-2.json` (round 2), `…-automatic-3.json`
and `…-guided-2.json` (round 3).

### Rerun (task 6q4)

The owner asked for both cells again on e1fb023, after the review's
stricter sudo wording (c371134), with the same build, VMs, baseline
checks and reset as the rounds above; both VMs were stopped after.

| Cell | Commit | Result | Score | Turns | Minutes | Where it got stuck |
|---|---|---|---|---|---|---|
| automatic | e1fb023 | **pass** | 1.0 | 88 | 8.8 | the archive's `UNTAGGED` note (1 stop) |
| guided | e1fb023 | **pass** | 1.0 | 33 | 6.3 | nowhere |

Both pass again, so round 3's result repeats under the narrower
rule: automatic ran `sudo -n true`, then the approved `sudo dnf
install -y tar` itself; it stopped once to ask about the
`UNTAGGED` note, as in round 3, but sent no tool-call markup this
time (88 turns, not 104). Guided drew no `change`. Both meshes had
all four edges `fused`, none `mixed` or unresolved. Results:
`…-automatic-4.json` and `…-guided-3.json`.
