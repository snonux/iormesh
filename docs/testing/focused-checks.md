# Focused checks and baselines

Part of [Testing strategy](../testing.md).

## Comm renames (task 0g4)

exec.c's `task_rename` program was compiled and loaded but never
attached, so a process renaming itself kept its old `comm` in the
trace and the graph. It is now a control probe (raw tracepoint,
every family), and the correlator applies the main thread's
rename; a worker thread's is ignored (docs/schema.md, `comm`).
`TestRenameReflected` (root, `internal/rename_root_test.go`) runs
a Go child that names a worker thread and then its main thread
with `prctl(PR_SET_NAME)` between two `fstat(-1)` calls. Both
renames must arrive as records, the first call must keep the old
comm and the second carry the new one. correlate's
`TestRenameRefreshesComm` holds the leader/worker rule.
`TestEveryHandWrittenProgramIsAttached` now lists the programs
from the compiled object's ELF symbols rather than a regex over
the C, and requires every attached program to be in the object
(task bg4).

## Long paths

An enter record holds 256 bytes of a path; a longer one is read
whole at the call's exit (`filter.c`, `ior_emit_long_name_fixup`).
`TestLongPathsAreWhole` (root, `internal/longpath_root_test.go`)
opens two files that share the first 255 bytes of their paths,
paths of 254 and 255 bytes and one near `PATH_MAX`; each open must
name its own file. correlate's `TestLongPath` and `TestLongRename`
hold that a cut path without its exit record is unknown.

## Command-line help (task vh4)

milestones.md M4 ("Command-line conventions") makes `SUBCMD -h` a
request: exit 0, only that subcommand's flags. Both binaries pin
it with `TestSubcommandHelpExitsZero` (`internal/ctl/usage_test.go`
over every subcommand, services verb and show view;
`internal/cli/cli_test.go` over every tracer subcommand), each with
the negative case that an unknown flag still exits 2 with the full
usage. `TestUsageNamesEverySubcommandAndFlag` runs `-h` on every
entry of `iormeshctl`'s dispatch tables (`commands`,
`servicesVerbs`, `showViews`) and fails when the usage text lacks an
entry, a view or a flag the flag set registers (`[K8S]` stands for
`-context` and `-namespace`). Add a subcommand or a flag and the
test asks for its usage line.


## Local site (task nb4)

`mage test` covers the generated site without a browser
(`internal/site`, `internal/ctl/open_test.go`: determinism, the
CSP, no remote URL, hostile strings escaped, runs kept). A synthetic
database also checks that the original edge counts survive grouping
by app, including host-local calls and several ports under one rule.
Enable the browser checks with

```sh
IORMESH_SITE_BROWSER=1 mage test
# or IORMESH_SITE_BROWSER=/path/to/chromium
```

It writes a site of a model full of hostile strings, loads it in
headless Chrome or Chromium from `file://` at `#/selftest` (the
page renders every route in turn, and checks that no screen shows
one key on two controls) and fails unless the DOM says
`selftest: ok` and the browser logged no console message — an
exception, or a CSP refusal, which is how a request or an
injected script would show. The selftest checks pane visibility,
full screen layout, shortcut search, line widths and direct connections
including cycles and shared branches. A second one loads a large
generated model at `#/selftest/scale` and fails when a screen has more
than 6,000 elements, or something not drawn cannot be found. A third
follows the links from an app pair to each TCP port, checks the host
and address details and checks that Unknown stays together until the
switch to the address view. The live browser check loads a private page
from a test server and verifies the counts from a simulated status
event stream. Controller tests cover signed deployment with a fake
transport, command serialization, project scope, shutdown, server-sent
events, shared command order, endpoint validation and saved workspaces.
The first passed with Chrome 144 on 2026-11-20. To check by hand, build, run
`iormeshctl open`, append `#/selftest` to the URL and see
`selftest: ok N routes` with an empty console (Firefox included).


## LLM introspection eval (task qb4)

milestones.md M5's eval is no part of `mage test` — it needs a model —
but everything around the model is: `internal/eval`'s tests run
the harness against a scripted model and a stub iormeshctl. The
eval itself is two opt-in steps:

```sh
mage evalTrace   # root: one judged TestMicroservices run -> eval/store
IORMESH_EVAL_MODEL_CMD='ollama run MODEL' \
IORMESH_EVAL_MODEL_NAME=MODEL mage eval
```

The model command reads the prompt on stdin and writes its reply
on stdout. The prompt carries the trace's rollup and query
slices, so pick a local model unless the trace is one you may
send elsewhere. The workload's trace holds the scenario's own
files and requests, and also what the JVMs touch on the recording
host: the host name, the java argv (the jars' paths under the
checkout), the JDK's files and the paths of `/etc/hosts` and
`/etc/resolv.conf` with byte counts (never file contents). The
question set and its pinned threshold (0.8) are in
`eval/questions/microservices.yaml`; results land in
`eval/results/<date>-<scenario>-<model>.json`, one file per
`IORMESH_EVAL_MODEL_NAME`, so two models run on one day keep both
(task 9k4). Rerun it on every schema change (milestones.md M5).

A model CLI must send the prompt and nothing more (task wm4).
Claude Code expands an `@<path>` in its prompt — even with
`--tools ''`, even a relative `@Override` against its working
directory — into that file's contents, attached to the request,
and the prompt carries text the harness does not control: the
rollup, query slices and workload source. So the harness escapes
every `@` that starts a word as `\@` in every prompt, and runs
every model command with `CLAUDE_CODE_DISABLE_FILE_MENTIONS=1`
and `CLAUDE_CODE_EVAL_CONFINED=1` in its environment (each was
shown to stop the expansion against a local capture server,
`internal/agenttrial`'s `TestClaudeFileMention`). Name them on a
claude command line all the same, so the command is safe when
run by hand or by another harness. The recommended Claude
command:

```sh
IORMESH_EVAL_MODEL_NAME=claude-sonnet-5-5 \
IORMESH_EVAL_MODEL_CMD="env -C / CLAUDE_CODE_DISABLE_CLAUDE_MDS=1 \
CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 CLAUDE_CODE_DISABLE_GIT_INSTRUCTIONS=1 \
CLAUDE_CODE_DISABLE_FILE_MENTIONS=1 CLAUDE_CODE_EVAL_CONFINED=1 \
claude -p --model claude-sonnet-5-5 --tools '' --strict-mcp-config \
--setting-sources '' --disable-slash-commands --no-session-persistence \
--system-prompt 'Follow the instructions in the user message and \
answer only from it.'" mage eval
```

`env -C /` runs it from `/`, so a mention that slipped through
would resolve against the root directory, not the checkout.

### First runs with real models (task 9k4, 2026-11-26)

Owner-authorised, one run per model, on one store recorded by
`mage evalTrace` on the laptop (Fedora 45, kernel 7.3.4; one
judged `TestMicroservices` run, 4 segment files, 5443 events). The
store was checked before it was sent: four services, three fused
edges, the paths listed above. Each model ran with no tools and no
context files, from `/`. These are the command lines as run; the
Claude one predates task wm4 and lacks the two file-mention
variables and `--disable-slash-commands` — use the recommended
command above, not this one:

```sh
IORMESH_EVAL_MODEL_NAME=claude-sonnet-5-5 \
IORMESH_EVAL_MODEL_CMD="env -C / CLAUDE_CODE_DISABLE_CLAUDE_MDS=1 \
CLAUDE_CODE_DISABLE_AUTO_MEMORY=1 CLAUDE_CODE_DISABLE_GIT_INSTRUCTIONS=1 \
claude -p --model claude-sonnet-5-5 --tools '' --strict-mcp-config \
--setting-sources '' --no-session-persistence --system-prompt '...'" \
mage eval
IORMESH_EVAL_MODEL_NAME=glm-5.3 \
IORMESH_EVAL_MODEL_CMD="env -C / pi -p --no-tools --no-session \
--no-context-files --no-extensions --no-skills --no-prompt-templates \
--no-themes --no-approve --model ollama-cloud/glm-5.3:cloud \
--system-prompt '...'" mage eval
```

(The system prompt was `Follow the instructions in the user
message and answer only from it.`; Claude Code still adds its own
session block — working directory `/`, OS — to every request.)

Could a mention have attached a laptop file to the Claude run
(checked in task wm4, after the store was deleted)? The prompts
were not logged; what remains says no. The question set and both
results files (answers and actions) hold no `@` at all. The
`QUERY` actions were `-file`, `-conn` and `-method` slices: NDJSON
whose paths sit inside JSON strings, after a `"`, where Claude
Code does not expand a mention (shown against the capture server,
as `{@…}` and `x@…` are not). The one `SOURCE` file read,
`scenarios/Microservices.java`, holds four word-starting
`@Override` annotations — and the CLI does treat `@Override` as a
mention, a relative path: from a directory holding a file named
`Override`, claude 2.1.332 attached it (capture server again).
The run's working directory was `/`, and no `/Override` exists, so
nothing was attached; nothing in `workload/src` starts a word
with `@/`, `@~` or `@./`, only `@Override`, `@FunctionalInterface`
and `@param`, none of which name a file in `/`. The rollup and the
slices themselves cannot be re-read. The fix escapes all of these
(`\@Override`), and the guard variables turn the expansion off.

| Question | Claude Sonnet 5.5 | GLM 5.3 (756B, ollama cloud) |
|---|---|---|
| order-file-writer | PASS (1 turn) | PASS (1) |
| orders-config-reader | PASS (2) | PASS (1) |
| gateway-chain | PASS (2) | FAIL (5) |
| orders-next-call | PASS (2) | PASS (4) |
| http-call-method | PASS (2) | PASS (3) |
| billing-cert-reader | PASS (1) | PASS (1) |
| inventory-paths | PASS (1) | PASS (1) |
| billing-record | PASS (2) | PASS (2) |
| tls-hops | PASS (1) | PASS (1) |
| gateway-cleanup | PASS (2) | PASS (1) |
| **Score** (threshold 0.80) | **1.00, passed** | **0.90, passed** |

Results: `eval/results/2026-11-26-microservices-claude-sonnet-5-5.json`
and `eval/results/2026-11-26-microservices-glm-5.3.json`. Both
models pass the pinned threshold, so the eval criterion of M5
holds (milestones.md M5).

GLM's one failure is the matcher, not the views or the query: its
chain was right (`gateway → orders → inventory → billing`), but
its explanation went on to say that orders calls inventory and
that the gateway later "re-reaches inventory", which the
question's `answer_not_regex` (written to catch a chain told out
of order) also matches. The question set was left as pinned.
GLM also once sent three `QUERY` lines glued into one line (a
model formatting slip) and went on with other queries.


## Performance baselines

S3 (decisions.md, decision #25) measures overhead against a load the
workload can state in advance: `syscall-burst`, a tight loop of
1-byte `write` + `read` pairs on per-thread temp files — the
most syscalls per unit of real work, so the tracer's per-event
cost is at its largest. Run it standalone:

```sh
mage workloadBuild
java -jar bin/workload.jar syscall-burst --ops 1000000 --threads 4
```

After the PID it prints one result line,
`syscall-burst ops=N threads=T syscalls=2N elapsed_ns=E`; E
times the loops only, not JVM startup or the file opens. Its
expect.json declares only the marker bracket: the event count
scales with `--ops` and the threads interleave freely, so the
spike asserts counts, not a golden.

`scripts/perf-baseline.sh` (lifted from ior) records and
compares baselines under `perf/`:

```sh
scripts/perf-baseline.sh record [label]   # default label: short HEAD
scripts/perf-baseline.sh compare OLD NEW  # benchstat, labels or paths
```

`record` builds the jar, runs the burst untraced `PERF_COUNT`
times (default 6, the fewest benchstat builds a confidence
interval from) at each thread count in `PERF_THREADS` (default
`1 4 16`) with `PERF_OPS` ops (default 1,000,000), and writes
`perf/burst-<label>.txt`: a provenance header (commit, kernel,
CPU, JDK, load average) and one benchstat line per sample,
`BenchmarkSyscallBurst/mode=untraced/threads=T` with ns/op and
ns/syscall. As in ior, a tree with uncommitted changes gets a
`-dirty` label, an existing baseline is never overwritten
unless `PERF_FORCE=1`, and a tree that changes while recording
writes nothing — so while other work edits the checkout, record
from a clean one (`git worktree add --detach DIR` and run DIR's
script, then copy the file into `perf/`). Record on an idle
host; the header's load average says whether it was. Baselines
are committed so a later change is judged against the numbers
that motivated it. S3's traced and bystander runs add their own
`mode=` lines.


## Independent parquet readers (task ee4)

The events segment file has its own encoder, so `mage test` alone
proves only that `parquet-go` reads it. `TestIndependentReaders`
(`internal/segment/indep_test.go`) also reads it with pyarrow and
DuckDB — every value against the NDJSON of the same events, and
DuckDB's `IS NULL` on every nullable column — when
`IORMESH_PARQUET_CHECK` names a Python venv holding both:

```sh
python3 -m venv /tmp/pq && /tmp/pq/bin/pip install pyarrow duckdb
IORMESH_PARQUET_CHECK=/tmp/pq mage test
```

Without it the test skips: neither reader is a build dependency.
Run it after any change to `internal/segment`'s events encoder.

## Skipped programs (task hs4)

Two root tests, both listed in `gatecmd.RootBPFTests`, both without a
helper program. They share one move (task 5v4): a **connecting
thread** in a private network namespace (`unshare(CLONE_NEWNET)`, its
loopback brought up) sets that loopback's receive packet steering
(`rps_cpus`) to one CPU, where another thread is pinned. A segment it
sends is then not processed on its own CPU after the send but queued
to that CPU and processed in a softirq there, started by the
steering's interrupt on top of the pinned thread. The TCP state
changes a received segment causes fire the `inet_sock_set_state`
tracepoint in that softirq.

**`TestSockStateKeptBesideGuardHolder`**
(`internal/sockkept_root_test.go`, task nu4, decision #71): the pinned
thread is a **guard holder**. It asks for a batch of an empty hash map
of 2^18 buckets, again and again (`BPF_MAP_LOOKUP_BATCH`); a task
inside a `bpf()` map call holds the host-wide recursion guard
(`bpf_prog_active`), and the batch walk gives it up only to copy a
bucket's elements out (`__htab_map_lookup_and_delete_batch`, read in
upstream v5.14 and in el9's base): there are none, so one call holds
the guard for the whole walk, with interrupts on (0.2 to 0.9 ms a
call). The connections are a traced child's, 100 of them, and the test
wants the `CLOSE` record of every socket, two per connection. As a
classic tracepoint program `handle_inet_sock_set_state` was not run in
that softirq; red first on the laptop, three runs: 6, 22 and 14 of 200
`CLOSE` records arrived, beside 672, 645 and 669 skipped runs. As a raw
tracepoint program: 200 of 200 and no skipped run, five of five, and
on el9 in every run made
([el9/raw-tcp-state.md](el9/raw-tcp-state.md)).

**`TestSkippedProgramNamed`** (`internal/skipprogram_root_test.go`,
task hs4) forces real skipped runs, reads `Losses.Skipped` and wants
the program named, its count no larger than `ProgramMisses` reads
afterwards, and the programs' counts adding up to `Losses.Missed`. The
unit tests (`TestRecordSkipsPerProgram`, `TestSkippedRunsProgram`,
`TestTallyNamesSkippedPrograms`, `TestReadProgSkips`) cover the rest
without a kernel. Until decision #71 its pinned thread was the guard
holder above and the program was skipped on the first connection
(table below). That skip is gone, so the test forces the one that is
left: the pinned thread is a **state spinner**, which takes a socket
of its own through `LISTEN` and `CLOSE` again and again, so the
program runs on that CPU in the thread's own context, twice in each
round of 1.5 to 3.4 microseconds. A raw tracepoint program has a
guard of its own in el9's kernel and current ones, and a run that
starts in the softirq on top of the spinner's run is skipped and
counted.

Why not a classic program: the ones left (the dispatchers, exec, exit,
host mode's fork program) run in their task's own context, so a skip
needs a guard holder that lost the CPU inside the guard. That is quick
on the laptop (Linux 7.3, `full (lazy)`: 60 of 60 runs with the form
before task 5v4, the first skip after 8 ms to 1.5 s, task gu4) and
rare under Rocky 9.9's voluntary preemption: 3 of 10 runs (task 4v4)
and 8 of 10 (task 5v4) saw no skip in 30 s. A softirq on top of a
raised guard is skipped in every preemption model.

What the tests touch outside themselves: the steering is a file of the
private namespace's own loopback, written through a sysfs that the
connecting thread mounts in a mount namespace of its own (a sysfs
shows the network namespace of its mounter); the thread writes 0 back
before it ends, because the kernel counts steering queues host-wide.
The spinner's socket is in a network namespace of its own. The
threads end with their goroutines and none is the process's main
thread, which `/proc/self` names: the form before task 5v4 took any
thread, and `TestSockLoopbackConnectTuple`, run after it in one
process, then read the private namespace as the process's own. The
host's `lo/queues/rx-0/rps_cpus` is not written.

The rule of `TestSkippedProgramNamed`:

- The test connects until the first skip of the program, for 30 s at
  most, and logs the time and the connections it needed.
- Without a skip it fails as `INCONCLUSIVE: the kernel skipped no run
  of handle_inet_sock_set_state in 30s over N connections …`. It never
  passes without the program named, and it is not skipped for this
  (the root gate counts a skipped test as a failure, and should). An
  INCONCLUSIVE failure says the forcing did not work on this kernel,
  not that the tracer is wrong. A kernel without the per-program guard
  on raw tracepoints (upstream v5.14) skips nothing here.
- Both tests skip without `ip`, and with fewer than two CPUs in the
  process's affinity. With exactly two the pinned thread has one and
  the connecting thread the other.

Measured with the state spinner (task nu4, 2026-12-09), ten runs in
one process on the laptop (7.3.4, `full (lazy)`, 8 CPUs): 10 with a
skip, the first after 16 to 456 ms (median 150 ms) and 4 to 49
connections; a run ends with 1 to 3 skips. On the laptop a skip can
also come from a spinner that lost the CPU inside the program (7.3
runs a tracepoint preemptibly); which it was is not read. On el9
(Rocky 9.9, voluntary preemption, 4 CPUs), 40 runs, each alone in its
process: 40 with a skip, the first after 6.4 to 519 ms (median 58 ms)
and 1 to 58 connections; a run ends with 1 to 4 skips
([el9/raw-tcp-state.md](el9/raw-tcp-state.md)). There only nesting
can skip, so Rocky's kernel has the guard.

Measured with the guard holder while the program was classic (task
5v4, 2026-12-08), each run alone in its process; the time runs from
before the namespace is made to the first skip:

| Machine | Runs | With a skip | First skip, min | median | max | Connections |
|---|---|---|---|---|---|---|
| el9 5.14, voluntary, 4-CPU guest | 30 | 30 | 2.7 ms | 20 ms | 24 ms | 1 |
| the same, held to 2 CPUs (`taskset`) | 10 | 10 | 3.4 ms | 6.4 ms | 19 ms | 1 to 6 |
| laptop 7.3.4, `full (lazy)`, 8 CPUs | 30 | 30 | 2.5 ms | 15 ms | 23 ms | 1 |

A run ended with 3 to 7 skips of the program (7 in most). The el9
record, with the control runs of the form before it in the same guest,
is [el9/skip-forcing.md](el9/skip-forcing.md). What each part added,
from variants built for the measurement (not in the repository), 10
runs each on el9:

- With the steering and a holder that updates single elements: 10 saw
  a skip, after 2.7 to 46 ms and one to four connections.
- With the batch walk and no steering, the connecting thread on the
  other CPUs: 8 saw a skip, after 0.3 to 24 s (178 to 11566
  connections), and 2 failed as INCONCLUSIVE.

So the steering brings the tracepoint to the pinned thread's CPU, and
the walk made the first connection enough.

Cost (decision #64), measured on the laptop, Linux 7.3, 2026-12-06:
one `Tracer.Losses()` poll with the default probes attached takes 9.8
microseconds on average over 2000 polls (the test logs it), almost all
of it the `BPF_OBJ_GET_INFO_BY_FD` calls one per program, which the
poll made before. Naming the skipped programs adds
`BenchmarkReadProgSkips` 0.5 microseconds and 4 allocations (360 bytes)
per poll for twelve programs, half of them skipped, against a reader
that costs nothing: at the poll's 200 ms that is 0.0003 percent of one CPU.
The BPF object is unchanged, so the programs cost the traced
processes nothing more. The trace gains up to one `skipped_runs` drop per
skipped program per poll in place of one.
