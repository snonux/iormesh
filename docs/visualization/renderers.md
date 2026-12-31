# The local site, the terminal UI and plain text

Part of [Visualization — exploring a consolidated mesh](../visualization.md).

## The local site

A folder of static files, written at the end of every `build`
(as built by task nb4, `internal/site`):

```
~/.iormesh/builds/<projects>/sites/
  latest -> 20261118T120731Z-3f9c0a1b2c4d/
  20261118T120731Z-3f9c0a1b2c4d/
    index.html          # the explorer: CSS, script and model inline
    graph.svg           # deterministic overview (also standalone)
    sequence/<ID>.svg   # deterministic sequence diagrams (newest 100)
```

Design decisions:

- **No server, opens from `file://`, loads nothing.** That rules
  out `fetch()`, and from `file://` a script or stylesheet file
  next to the page is not reliably "same origin" either (Chrome
  treats `file:` as an opaque origin, so CSP `'self'` would not
  match it). So `index.html` is one self-contained file: the
  stylesheet and the script inline, the model as an inert
  `<script type="application/json">` block the script reads with
  `textContent` and `JSON.parse`. The earlier sketch's
  `data/*.js` chunks loaded on demand were dropped; the page has
  its chunks inside ([Large runs](#large-runs)).
- **No dependencies, no network.** Hand-written JavaScript and
  CSS (`internal/site/assets`), embedded in the `iormeshctl`
  binary with `go:embed`; no CDN, no build step, no npm, nothing
  vendored. A `Content-Security-Policy` meta tag says
  `default-src 'none'` and allows only the page's own inline
  script and stylesheet, by their sha256: no remote origin, no
  `'self'`, no `'unsafe-inline'`, no image, font, frame or
  connection. The site contains production metadata and must not
  be able to leak it.
- **Trace text is data, never markup.** Every string in the model
  came from a traced server (docs/security.md). The JSON block
  cannot close early — `encoding/json` writes `<`, `>`, `&`,
  U+2028 and U+2029 as `\u` escapes, and the page is refused if
  one slipped through — and the script puts strings on the page
  only through `textContent`, text nodes and SVG attributes it
  chooses, never `innerHTML` or string-built markup; control and
  bidi characters are shown as `\uXXXX`; a route built from an
  ID is `#/…` with each part URI-encoded; the `query -ref`
  command offered for copying is shell-quoted.
- **Deterministic.** Same model, same bytes: the folder is named
  after the run's last traced instant (`Run.Last`, a trace time —
  never the build machine's clock) and a hash of its files, so a
  rebuild over the same store rewrites the same folder byte for
  byte and new data makes a new one.
- **Kept, not overwritten.** Each run gets its own folder, so two
  runs can be opened side by side; `latest` points at the newest
  (swapped by rename, so it always names a whole run). Like the
  traces, old sites stay until the operator deletes them; a
  build never removes one. `iormeshctl open` prints the newest
  page's path and hands it to `xdg-open` (`open` on macOS); with
  no opener — over SSH, a browser-less host — the path is the
  answer.
- **Deep links.** The URL hash holds the view
  (`#/conv/0042/step/7`, `#/mesh/edge/3`, `#/svc/4`,
  `#/thread/5`, `#/proc/2`, `#/health`, `#/code/2/7`, `#/source/9`), so a link to a specific step can be
  pasted to a colleague who has the same folder. The filter is
  not in the hash.

Screens:

1. **Mesh** — the [app edges](view-model.md#app-edges) weighted by
   connections. The list gives the exact counts, including how many
   are unresolved on each line. Amber marks partial or complete loss
   of the far end. The Health link sits beside the counts of lost
   events and skipped probe runs. **Unknown** collects all untraced
   callers and unowned destinations. Use **View addresses** there to
   separate them. The address view ranks unidentified destinations
   by connections across callers and ports. A line says how many
   connections have only a rule for the destination name (#94).
   Press `r` for the separate route map edges.
2. **Detail panel** — an app lists the TCP ports it serves and their
   callers. A line lists the destination ports for that pair. Each
   port shows matched and unresolved counts and opens on hosts and
   addresses. Follow an original edge to its request hops, or a
   service to its processes, sockets, paths and conversations.
3. **Sequence** — one conversation as a sequence diagram:
   lifelines per service, arrows per request and response, each
   thread's file operations as notes on its lifeline.
   Time-ordered (non-causal) arrows are drawn dashed. Click
   anything for the detail panel: Java stack, thread, sizes,
   latency, OTEL ids, the `query` command for the raw events.
4. **Process** — one process: threads, open files, sockets,
   restarts (PID incarnations).
5. **Health** — what the run could not see: ring-buffer drops,
   attach gaps, unattributed and carrier-flagged I/O, clock
   bounds per host pair, how each tracer session ended.
6. **Code** — per process the tree of calls its I/O was made from,
   each function with its source, its callers and what it called;
   and a source file whole, its traced lines marked
   ([browse-code.md](../browse-code.md), decision #92).

Everywhere: a filter bar (service, host, thread, path, time
range) and text search.

The static `graph.svg` keeps service labels, as do the terminal UI and
plain text. The interactive mesh starts with apps (decision #93).
The `sequence/*.svg` files show the same steps as the sequence screen.

### Full screen and direct connections

The layout controls work on every tab (decision #95). The arrows show
which way a pane moves. A dashed **Show** control brings a hidden pane
back. On the mesh, **Hide tools** clears the toolbar. On narrow screens
the filters start folded. When a build covers more than four projects,
use **Show names** beside the project count for the full list. Hide the
filters without clearing them. A highlighted Filters button indicates
an active filter. Where there are two panes, hide either to enlarge
the other. Full screen gives the view the window, or the details
if those were already enlarged. When the browser denies full screen
the site fills the tab. The same button restores the previous layout.
Use **fit** after zooming or panning to centre the drawing again.

Select a node or line and choose **Direct connections** (#96).

- A node starts with all its callers and callees. A line starts
  with just its two endpoints and the direct calls between them in
  either direction. A self-call stays a loop. For a group of
  services, select a member first.
- **+** on a node adds one hop in both directions. **−** folds
  that branch. A node reached by another open path stays visible.
  Select a line for its usual details. **Whole mesh** ends the walk.
- The heading counts the nodes and edges in focus. Health counts
  still cover the run. Node totals and details can include other
  connections. The drawing limits below still apply. The route map
  returns with the whole mesh. Unknown stays combined in app view.
- Width shows connection count, including unresolved connections.
  The scale uses the square root of the count relative to the
  busiest visible line, with a minimum scale of 12 connections so
  a lone call stays thin. Crowded drawings use a narrower range.
  Compare exact counts across views. Width does not measure bytes
  per second.

### Going in and out

A click selects, a click on what is selected goes into it (`e`),
and the trail above a screen leads back out (`x`). The levels are
app or line → port → host and service, and conversation → step. The way back
finds the drawing's zoom and the list's place as they were left.

Escape retraces up to 100 local changes per tab (#102). It backs out
of editors and dialogs first. A filter edit or wheel gesture counts
once. An older build can reopen read-only while available. Reloading
clears history. Commands, saved records and shared settings stay put.

Use `z` to fold one item and `Z` for all.

| Where | What closes |
|-------|-------------|
| mesh grouped by name or host | a group of services |
| conversation | a call, over the steps up to its answer; a run of three or more file steps. A conversation of more than 60 steps opens with its file runs closed. |
| lists | a group of rows (conversations by request, threads by service, processes by host); `b` turns grouping off |
| call tree | the calls below a function |
| details, process and health screens | a section |

Above the conversations, a timeline shows when they started. A click
on a bar goes into its time; `[` `]` move on, `}` `{` narrow and
widen, `a` shows all again. It sets the filter's from and to.

### Large runs

What the page holds and draws does not grow with the run
(decision #90):

- **The model comes in parts** (`internal/site/parts.go`,
  `assets/store.js`). The first block is the model without the
  steps of its conversations, the entries of its threads and the
  insides of its processes. Those follow the script in blocks of
  about 256 KiB, each parsed when something in it is shown or
  searched; 24 stay parsed. The page works while they still
  arrive, and the header says how far that is.
- **The mesh starts by app** (`assets/apps.js`). The `b` key cycles
  through addresses (when Unknown is present), service groups by
  name prefix or network, groups by host, all services separately,
  then apps again. The drawing keeps 48 boxes,
  giving priority to the selection, matches and busy apps. One box
  stands for the others and draws 48 more. The 150 busiest lines
  are drawn. The screen says how many are not.
- **Lists have only the rows near the window** in the page. The
  filter tests rows in slices of 12 ms, so the page stays alive
  while it reads the parts.
- **Conversations are sampled**: the newest 100 are all there, and
  up to 400 of the older ones, marked `failed`, `slow` or `spread`.
  The tracer's own [sampling](../sampling.md) is another matter: it
  thins the events before they are written.

Measured with 4,000 services, 10,000 edges, 2,000 processes and 4,000
threads, a page of 89 MB, in headless Chromium 0.2 s to the first
drawing, under 5,000 elements on any screen.

### Keys of the site

Everything a click does has a key (decision #87), the terminal UI's
where both do the same. A control shows its key on a cap, the bar at
the bottom names the keys that matter where the focus is, and `?`
(or the `keys` button) shows them all. Start typing to filter help by
section, action or key. Abbreviate words by leaving out letters, as
in `drct cnn` for direct connections. A single shortcut such as `F`
matches its exact case. Escape closes help.

| Key | Also | Does |
|-----|------|------|
| `1`–`6` | | the screens, in the tabs' order |
| `7` | | `graph.svg` |
| `m` | | toggle full screen |
| `Q` | | hide or show the mesh toolbar |
| `F` | | hide or show filters |
| `V` | | hide or show the main view alongside details |
| `d` | | hide or show details |
| `c` | | direct connections of a selected node or pair, then whole mesh |
| `z` | | in direct connections, expand or collapse the selected node |
| `j` `k` | `↓` `↑` | next, previous: a service, then an edge, then a routed edge of the mesh; a step; a table's row |
| `g` `G` | `home`, `end` | first, last |
| `ctrl+d` `ctrl+u` | `pgdn`, `pgup` | ten down, up |
| `l` | `enter` `→` | open the row, or go into the details of what is selected |
| `esc` | | undo the last navigation or local view change |
| `h` | `⌫` `←` | back: out of the details, then as the browser's back, never off the page |
| `w` | | to the details and back |
| `/` `o` `f` `t` | | the filter's text, host, from and to; `enter` keeps the edit, `esc` restores the previous value |
| `n` `N` | | next, previous one the filter kept, around the ends |
| `+` `-` `0` | `=` | zoom in, out, fit |
| `shift+arrows` | | pan |
| `e` | | go into what is selected; from a process its call tree, from a function its whole file |
| `i` | | call tree: show or hide the language's own code |
| `p` | | call tree: the process |
| `n` `N` | | source file: next, previous traced line |
| `{` `}` | | source: more lines above, below |
| `x` | | one level up |
| `z` `Z` | | open or close what the cursor is on, all |
| `D` | | switch between DNS names and IPs when names are available |
| `b` | | how the mesh or the list is grouped |
| `r` | | show or fold routed edges in the app mesh |
| `[` `]` `}` `{` `a` | | conversations: earlier, later, closer, wider, all times |
| `v` | | the conversation's static SVG |
| `y` `Y` | | copy the step's `query` command, the one for every call of a folded run |

In the details `j` and `k` walk the links and buttons, `l` follows
one, and `ctrl+d` and `ctrl+u` scroll. A mesh service or edge the
filter dims is passed over. The URL follows a selection made by keys
once they rest, and such steps leave no trail in the browser's
history. A touch screen without a keyboard shows no caps.


## Live controller

`iormeshctl live` opens the explorer on a private loopback URL
(decision #99). Use `-no-open` to print the URL without launching the
browser. Keep the command running. Closing a tab leaves the controller
active. Ctrl+C ends the live view and its schedule. A saved build
opened with `iormeshctl open` remains offline.

`iormeshctl tui -web` serves the same page while the terminal stays
usable (decision #100). The project set stays fixed for the session.
Use `-no-open` to skip automatic launch. In the TUI press `W` for the
private URL, recent jobs and their output. Use `j` and `k` to select
a job, Ctrl+D and Ctrl+U to scroll, `B` to open a browser, Escape to
return. Quit with `q`. See [keeping it running in
tmux](../guide/09-tracing-for-days.md#leave-the-live-controller-running).

On startup and every minute by default the controller asks for status,
then runs `refresh`. This **moves finished segments** from the targets
to the local store and rebuilds the mesh, including reverse DNS unless
you pass `-resolve-dns=false`. Repeat `-project NAME` to restrict the
checks, collection, build and deployment choices. The default checks
the whole registry and builds all projects in the store.

The bar shows the current operation, running sessions, errors, time of
the last check and next scheduled check. The server streams state to
all tabs. Reconnecting gets the current state. The terminal and
browser share a queue with one active job. A tick during a job is
skipped. A failed collection can still produce a partial build from the
store. If no replacement is available the last mesh stays visible.
**Disconnected** means the browser has lost contact with the controller.
Host states are observations as of the displayed check.

| Key | Action |
|-----|--------|
| `H` | Open Hosts, filter by host or project and inspect command output |
| `I` | In Hosts, review deployment after leaving the filter with Enter |
| `C` | In Hosts, collect one host and project and rebuild the mesh |
| `O` | Send a host selection to the other screen |
| `S` | Link or unlink host selections across the TUI and browser |
| Escape | Return to the previous host selection or close Hosts |
| `P` | Pause or resume automatic checks and collection across all tabs |
| `R` | Check and refresh now, even while paused |
| `U` | Open the new mesh at its overview when an update is waiting |
| `Ctrl+K` | Search commands and actions on the selected node |
| `X` | Open node actions, also available on right-click |
| `E` | Investigate destinations in this build |
| `M` | Change line width metric |
| `u` | Restore hidden nodes |
| `T` | Browse or compare saved builds |
| `W` | Save, restore or reset a browser workspace |
| `A` | Show or hide Activity |
| `B` | Show or hide live controls |
| `L` | Change the interval for all tabs, from 15 to 3600 seconds |
| `J` | Check tracer status without collecting |
| `K` | Rebuild from the local store |

The idle overview updates automatically. When exploring a connection,
filtering, zooming or using full screen, choose **New mesh** when ready.
A static diagram link from an older tab expires when a new build takes
its place. The original build folder still has its diagrams.

Select a host in the port details or in Health, or open **Hosts** to
find a registration that has never reported. Inspect each project's
tracer state, version, ready segments at check time and any end reason.
Direct deployment needs a registered, bootstrapped host. Prepare
`add`, `bootstrap` and pod deployments for terminal review.

**Deploy tracer** asks for confirmation and runs the normal
`deploy -project NAME HOST` with the signed builds in `-dist` (default
`./dist`) and the pinned public key (override with `-key`). Deployment
can check identities across the registry, upgrade the host's tracer
and restart the selected session if its build or settings changed.
The controller checks status again after deployment. See
[Access and trust boundaries](../security/access.md) before use.

### Controller commands and vi navigation

In a live view use `:` for all command forms (decision #101) or
**Host commands** for forms filled with the selected host and project.
Type to filter. Exact command names come first. Review the quoted line
and its scope. **Run now** uses the shared queue. Scoped reads include
`show`, `query` and service reports. **Send for terminal review** queues
one draft. In the TUI use `W` then `v` to open it or `x` to dismiss.
Review all options before running it. Use **Copy command** with a
standalone controller or for a new session. Keep passwords in the TUI.

In the browser press `;` to visit page controls and Escape to return.
Dialogs have their own cursor. Use `j/k` to move, `g/G` for the ends,
Ctrl+D/U for half pages, Ctrl+F/B for pages, `l` to open and `h` to
go back. Use `h/l` for choices and sliders. Use `/` to search.
From a search box use Down to enter results. Press `i` to edit the
selected input, Escape to leave editing. In terminal forms Ctrl+N
switches to normal mode. Web drafts start in normal mode.

### Working across screens

Start with `Ctrl+K` or **Control center**. Type parts of a command or a
project name. Use the arrows and Enter to choose. Collect all selected
projects with `R`, one project from the palette, or one host and
project with **Collect now**. **Activity** retains the last 24 jobs
in this process, including their source, status, duration and the
last 16 KiB of web or scheduled output. Select a failed job to review
it. A deployment retry opens the host for review. Commands typed in
the TUI keep their detailed arguments and output in terminal screen
`9`. When a build is ready, `U` brings a busy reader to its overview.

Host selection starts independent. In the browser's **Hosts**, send
a selection with **Open in TUI**. From the terminal select a row on
screen `8` and press `O`. With `S` the selections follow each other.
The terminal also supports `P` and `R` for the shared schedule. A
browser tab can close and reopen without restarting collection.

### Exploring live connections

Right-click a node or select it and open **Node actions**. Choose
incoming, outgoing or both directions. Each expanded branch follows
that direction. Pin nodes to keep their slots or hide them until you
restore them with `u`. Surviving nodes keep their positions across
builds. **Reset node positions** recomputes the layout.

Dots indicate running (green), deploying (gold), failed (pink), or
inactive or unchecked (gray) hosts. Hover for the state and host
names. Blue outlines mark new services, blue lines changed totals.
Recent links animate for traffic in the last minute, subject to the
browser's reduced motion preference. Quiet links fade.

Widths start at connection count. `M` cycles through average bytes
per second and HTTP request events on client sockets in the process
rollup. The rate sums sent and received bytes over the trace span.
Missing sockets, truncated process lists and a missing time span
can limit coverage. A dash means unavailable. Inspect the wire's
tooltip for the measured value. The collection interval and trace
span can differ by hours.

Open **Discover peers** to filter recorded destinations by caller,
name, IP or port. Selecting **Unknown** narrows this to unidentified
destinations. An observed host ID or registered IP can lead to
**Manage**. DNS alone never selects a deployment. Retry a missed
lookup or review an exact, persistent service naming rule for a
remote IP and port. The rule affects the shared service database.
The controller rechecks the endpoint against the current build.

### Workspaces and history

App assignment, hiding, pins and marking a peer external or ignored
change the current browser view. **Workspace** saves those choices,
positions, grouping, filters and layout under a name. Save up to
20 workspaces per project set in the controller's build directory.
Reset clears the on-screen choices. Remove deletes the named copy.

**Timeline** lists up to 100 saved builds for the selected project
set by last event time and build identifier. Drag the slider or pick
a build. **Explore read-only** loads that build without changing the
controller's schedule. **Compare** uses the chosen build as baseline
for service, link and event differences. Recorded counts cover the
entire build. Renaming a service or pruning traces can also change
them. Select **Return to live** before running a command.

## The terminal UI

`iormeshctl tui` — Bubble Tea, with the same libraries and
versions ior uses (`charm.land/bubbletea/v2` and `lipgloss/v2`;
`bubbles/v2` turned out unneeded, see below), all pure Go, so
the controller stays cgo-free.
ior's TUI rules apply as written in its AGENTS.md: all-pointer
model methods, side-effect-free `Init`, never render wider or
taller than the terminal, tests through `teatest`.

```
 iormesh · shop · 12:00:00–12:07:31 · 4 services · 7 edges        ? help
┌ Services ─────────────┐┌ gateway → orders ──────────────────────────┐
│ ▸ gateway        3 ▸  ││ fused · TLS · http/1.1                     │
│   orders         2 ▸  ││ 1 204 requests · p50 3.1ms · p99 41ms      │
│   inventory      1 ▸  ││                                            │
│   billing        0    ││ GET  /orders/{id}            1 010         │
│   10.20.3.7:5432 ?    ││ POST /orders                   194         │
│                       ││                                            │
│                       ││ Conversations (newest first)               │
│                       ││ ▸ 12:07:29.114  GET /checkout   4 hops     │
│                       ││   12:07:28.902  GET /checkout   4 hops     │
└───────────────────────┘└────────────────────────────────────────────┘
 ↑↓ move · ⏎ open · tab pane · / filter · s sequence · h health · q quit
```

The sequence screen draws lifelines in text; a thread's file work
sits on its own lifeline:

```
 gateway            orders             inventory
 http-1             worker-3           worker-1
   │── GET /orders/42 ─▶│                  │
   │                  │ read orders.conf   │
   │                  │── GET /stock/7 ───▶│
   │                  │◀── 200 · 1.2ms ────│
   │                  │ create order-42.json.tmp
   │                  │ rename → order-42.json
   │◀── 200 · 9.8ms ──│                    │
   ┆┄┄ async ┄┄┄┄┄┄┄┄▶┆   (time-ordered, not causal)
```

Screens mirror the site: Mesh (as the table above — a graph does
not fit a terminal well), Edge, Sequence, Process, Health.
`⏎` on a step opens the detail pane with the Java stack; `e`
writes the current view as text to a file.

V4 as built (task ob4; files in [implementation.md](../implementation.md),
M5 "Terminal UI"): `iormeshctl tui [-project NAME]... [-builds
DIR]` reads the build's `model.json` through the loader `show`
uses — no second reading of the data — and needs a terminal on
stdin and stdout; without one it exits 1 and points at `show`.
Eight screens show the build, each a list and a detail pane (side by side from
100 columns, stacked below):

| Key | Screen | List | Detail |
|-----|--------|------|--------|
| `1` | services | the mesh as a table: conns, requests, TLS, unresolved | endpoints, top paths, edges in and out, newest conversations |
| `2` | edges | client -> server, state, conns | counts, first/last, conversations along it |
| `3` | conversations | ID, start, entry, request, hops | `show sequence`'s text |
| `4`/`s` | sequence | one step per row (`show sequence`'s step line) | the step: lifelines, ordering explained, hop, sizes, the whole Java stack, its ref and `iormeshctl query -ref REF` |
| `5` | threads | lifelines (a carrier's marked `virtual`) | `show thread`'s story |
| `6` | processes | host, comm[pid], service, restarts | `show processes`' block |
| `7` | health | — | the build summary, then `show health` |
| `0` | code | the call tree of the process, or the stack of the step, it was opened from | the function's callers and source |

`⏎` walks down: a service or an edge opens the conversations
scoped to it, a conversation its sequence, a step its thread's
story, a story its newest step's conversation; `esc` walks back
and drops the scope. `/` filters the current list by a
case-insensitive substring. Differences from the sketch: the sequence is the
numbered step list `show sequence` prints, not a lifeline
drawing (it fits any width, and the arrows' names are the
lifelines'); the raw event is one `query -ref` away (the TUI
reads only the model, never the store); `e` is not built —
`iormeshctl show VIEW` writes any view as text; `bubbles` is not
needed (the list and the filter are a few lines each). The whole model
goes through `viewmodel.Safe` (termsafe) once on load, so a
server's escape sequence prints Go-quoted on every screen (a
reflection test fills every string of the model with one and
checks `Safe` left none). From the 20×6 minimum up a frame is
exactly the terminal's size — each line cut to its width (ANSI-
and wide-rune-aware) and padded, exactly its height in lines;
below the minimum it is one line saying the terminal is too
small. Frames are a pure function of model, size, keys and the
backend's answers. When
`⏎` has nothing to open (a step whose thread has no story, a
story whose conversation the model's cap dropped) the footer
says why until the next key.

### Keys

The keys are vi's (decision #84), with the usual ones beside them:

| Key | Also | Does |
|-----|------|------|
| `j` `k` | `↓` `↑` | a row down, up |
| `l` | `⏎` `→` | open: one step down the walk |
| `h` | `esc` `⌫` `←` | back: from the detail to the list, then up the walk |
| `gg` `G` | `g` `home`, `end` | first, last row |
| `:N` `:$` | | row N (on the sequence screen step N), last row |
| `H` `M` `L` | | first, middle, last row in view |
| `ctrl+d` `ctrl+u` | `pgdn` `space`, `pgup` | about half a page down, up |
| `ctrl+f` `ctrl+b` | | a page down, up, two rows kept in sight |
| `/` | | filter the rows; `⏎` keeps the filter, `esc` clears it |
| `n` `N` | | next, previous row the filter kept, around the ends |
| `ctrl+w h` `ctrl+w l` | `tab` | focus the list, the detail (`k` and `j` too); `ctrl+w w` and `tab` the other one |
| `1`–`9` `0` | `s` | the screens; `s` the sequence |
| `c` | | the code behind the process or the sequence step (`⏎` on a process too) |
| `e` `E` `i` | | on the code screen: open the function in `$EDITOR` at its line, at its start; show or hide the language's own code |
| `a` | | what can be done: with the selected row first, then every command |
| `D` | | switch between DNS names and IPs in services and edges |
| `r` | | collect and rebuild the mesh; on the hosts screen, ask the hosts again |
| `:COMMAND` | | any `iormeshctl` command as the shell takes it; `tab` completes its name |
| `e` `w` `x` | | on the output screen: change and run again, save the output, stop it |
| `?` | `:help` | the keys |
| `q` | `:q` `ctrl+c` | quit |

While the detail has the focus, and on the health screen, the
movement keys scroll its text and `:N` goes to its line N; `H`, `M`
and `L` do nothing there. There are no counts (`5j`), because the
digits pick screens. While a filter or a `:` line is typed, `⌫` or
`ctrl+h` deletes a character, `ctrl+w` a word and `ctrl+u` the line.

### The control center

Every other `iormeshctl` command is run from the same screens
(decision #89), so nobody has to know its flags:

| Key | Screen | List | Detail |
|-----|--------|------|--------|
| `8` | hosts | the registered hosts and projects, what each tracer answers, segments to collect | the registry entry, the state and the step that comes next |
| `9` | output | the commands run, newest first, and how each ended | the command line and what it printed |

- **`a`, the actions menu.** What fits the selected row comes first,
  its form filled in from the row: a host is started, collected
  from or removed, a step's raw event read, a service named. On a
  host, `⏎` opens the menu too, the next step on top. Then every
  command, grouped as `iormeshctl help` groups them; `/` finds one.
- **Forms.** One row per flag or argument, in plain words. `⏎` goes
  on, opens a list to pick hosts or projects from, or on `Run` runs.
  Rare flags are folded under "more options". The line under the
  form is the command it amounts to, ready for a script. The
  build's `-store`, `-db`, `-builds`, `-registry` and `-project` are
  filled in from the flags the TUI shows it with.
- **A yes first.** `rm` asks before it runs. `bootstrap`, `expand`
  and `prune` list what they would do; `⏎` on that list goes ahead,
  after a question. A command typed after `:` asks the same.
- **One at a time.** Commands run in the background, one after the
  other, and the screens stay usable; the title says what runs. `q`
  asks before it stops a running one. A build is opened in place
  when it is done, and the hosts are asked again after a command
  that changes them.
- **Without a build** the TUI opens on the hosts screen, which
  names the steps to a first mesh.

The hosts are contacted when their screen is open: first when it
opens, then after each command that changes them and on `r`. `keygen`
and `sign` take the key's password in a field that is never shown and
never part of the command line.

As built: `internal/tui` draws and holds the state (`control.go`,
`menu.go`, `form.go`, `jobs.go`, `hosts.go`); it reaches the world
only through `tui.Backend`, which `internal/ctl/tui.go` implements
with the very functions the shell runs. The forms are the table in
`internal/ctl/tuiforms.go`. `TestFormsCoverEveryFlag` fails when a
subcommand or a flag has no place in it.

## Plain text

`iormeshctl show` prints one view and exits. It is what `build`
prints, what gets piped, and what the LLM eval feeds on.

```
iormeshctl show                       # the summary build prints
iormeshctl show services
iormeshctl show edges [--unresolved]
iormeshctl show sequence [CONV-ID]    # the text diagram above
iormeshctl show thread SERVICE/THREAD # one thread's story, one line
iormeshctl show processes             # per host: threads, files, sockets
iormeshctl show code [FUNCTION]       # call trees, or a function's source
iormeshctl show health
iormeshctl show report                # the summary, then the rollup
```

- As built the text is always plain ASCII (`->` for arrows),
  terminal or pipe. Colors and box characters on a terminal,
  and an `--ascii` switch, were sketched but are not built.
- `--json` prints the view model's JSON for the same view.
- The output is deterministic, so text goldens work.
