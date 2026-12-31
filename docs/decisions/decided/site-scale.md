# The local site on a large run

Part of [Decided](../decided.md), an index of [Open decisions](../../decisions.md).

- **#90 The local site draws a bounded part of a run, reads the rest
  when it is asked for, and its conversations are a sample of the
  whole run.** A run of thousands of services must not overload the
  browser, and must not look like its last second only. How it is
  built is in [the local
  site](../../visualization/renderers.md#large-runs).
  - *The page stays one file.* A page from `file://` can load nothing
    (#11), so "progressive" means: the model's head first, then the
    script, then the insides of the conversations, threads and
    processes in inert blocks. The page works while the blocks still
    come in, parses one when a screen needs it, and keeps the last 24.
    Compressed blocks were left out: they can only be read
    asynchronously, and nobody could search the file for a string.
  - *What is not drawn is said, and can be reached.* The mesh groups
    its services from 40 on, draws the 48 busiest boxes and 150 lines,
    and counts the others. Lists hold the rows near the window. The
    filter always searches everything, in slices, and what it finds
    is drawn first.
  - *The newest 100 conversations stay whole.* Of the older ones at
    most 400 are kept: up to 100 that failed, up to 100 that were
    slowest, the rest evenly spread. That is #86's rule, errors and
    slow calls first. Each says why it was taken (`sampled`), and all
    three surfaces show the same 500. A larger number would grow
    `model.json` and the site, which every build writes and none
    removes.
  - *A sampled conversation has no static SVG*, which would be 400
    more files a run.
  - *Motion shows where things went*: boxes glide out of the group
    that opened, a screen gone into grows. It is off when the system
    asks for reduced motion.

- **#93 The local mesh opens on apps and unfolds by TCP port.**
  Amends #80 for the interactive site. See #103 for the updated
  grouping and caller storage. Two programs on three hosts
  can fill the drawing with dozens of addresses and ports. Start
  with one node per traced program name and one line per ordered
  pair, including a loop for calls to oneself. Count connections,
  since even a call without HTTP has one. Keep #80's names across
  projects and patterns, including the operator's naming rules.
  - *Ownership comes from the accepting end.* A local address belongs
    to its own host. Use a unique owner for a one-sided call, never a
    port match on another machine. One Unknown node collects untraced
    callers and unowned destinations, keeping both directions visible.
    Only the address view separates callers and remote addresses.
  - *Keep the evidence.* The shared view model retains the counts by
    server host and address before service labels combine them. An
    app or line opens by destination port, then host and address,
    linking back to the original services, edges and process detail.
    Keep unresolved counts and reasons (#81), lost events and skipped
    probes visible. Opening one item leaves the rest folded (#90).
  - *Keep the service view.* The site's other groupings, static graph,
    terminal UI and plain text keep #80's endpoint labels. The service
    database and stored builds need no migration. A summary lacking a
    breakdown cannot be apportioned by guessing.

- **#94 A naming rule can label an untraced remote destination in
  the app view.** Extends #93. An operator may know which managed
  service an address reaches and have no way to trace it. Use the
  existing service rule for such a destination. Mark the connections
  named this way and keep their unresolved counts and reasons (#81).
  A label supplies no evidence that the two ends were matched.
  - A traced owner takes precedence. Leave conflicting observations
    alone. A rule has no host ID, so it cannot identify an unowned
    loopback or link-local address on one particular host. Naming
    a listener cannot identify its clients either.
  - Rank unowned addresses by connections across callers and ports
    only in the address view. Keep the app view folded. The page
    can explain what to check, but never probes, deploys or writes
    a rule. No DNS or port guess identifies a program.

- **#95 Make room for a view and scale lines by connection count.**
  In the site, let the operator show or hide filters and either pane,
  keeping at least one populated pane. Full screen gives the current
  view the available space. Keep the controls to restore the layout
  within reach, including on touch screens and by key (#87). Resizing
  the drawing must still let the operator fit it to its new space.
  - The help dialog searches shortcuts, section names and actions
    as the operator types, accepting letters in order with gaps.
    This keeps the growing list of keys (#87) usable.
  - The old line width hit its ceiling at 15 connections. Scale the
    width above a visible minimum with the square root of the count
    relative to the busiest line in the drawing. This keeps small
    edges visible and large ones distinct. Keep exact counts and the
    marks of unresolved connections. The service edges have no
    complete byte totals from which to compute throughput.

- **#96 Walk the mesh one hop at a time.** On busy runs, selecting
  one service should let the operator remove unrelated traffic from
  the drawing. Start on its incoming and outgoing edges or on just
  the direct links between the two ends of a selected line. Keep
  each direction, self-calls and the app view's Unknown node (#93).
  - Open another node to add its incident edges. Closing a branch
    drops only what can no longer be reached from the starting
    selection through open nodes. Shared paths and cycles must work.
  - Apply this to apps, addresses and individual services before
    layout limits (#90). Omit inferred routes while walking. Keep
    detail available, the full run's quality counts visible, and
    one action to return to the whole mesh.

- **#97 Optional reverse DNS labels for both interactive views.**
  An operator may recognize a peer by its hostname alone. A lookup
  discloses an address to the resolver and may change between builds.
  Originally opt-in (default changed by #98). With DNS, build and
  refresh ask the controller's resolver for unscoped unicast peers
  and save display names in the model. Both viewers stay offline.
  - A name can be stale or shared. Preserve addresses, ports, trace
    evidence, service names, identity and counts (#93, #94). Let the
    operator switch back to numeric addresses in either viewer.
  - Cache positive and negative answers locally across builds. Pace
    requests, retry transient failures with backoff and cap total
    waiting time. Prefer busy peers. A failed lookup or cache write
    must leave a usable mesh.

- **#98 Look up peer names by default.** Amends #97 at the owner's
  request. Operators should see familiar hostnames after an ordinary
  build or refresh, including from the TUI. Keep the cache, rate limit,
  retry budget and IP fallback. Explain that the controller's resolver
  can receive peer addresses. With `-resolve-dns=false`, skip lookups
  and ignore cached names so the build stays offline and repeatable.
  The viewers still read only the saved model.

- **#99 A live browser view runs on the controller.** The site of a
  saved build is a snapshot. Running tracers and pending segments need
  fresh answers. Offer `iormeshctl live` for the duration of a working
  session. Keep `open` and every saved page offline (#11).
  - Share the TUI's status checks and command implementations (#89).
    Ask for status and refresh the mesh every minute. Show the last
    check, failures and activity. Serialize jobs and keep the last
    usable view while a job runs. Let the operator pause updates.
  - Let the operator review a registered host's project and confirm
    deployment of the signed tracer. Limit the browser to the chosen
    projects. Keep registration, first install and pod deployment in
    the existing tools. A trace label never authorizes an action.
  - Listen only on controller loopback with an unpredictable URL
    for this process. Check the host and the origin of actions.
    Accept only fixed operations, never shell commands, paths or
    arbitrary flags. No new listener or privilege on traced hosts.
  - Include the live controller tests in the race gate. The listener,
    background jobs and browser tabs share state, while running all
    controller tests under the detector remains expensive.

- **#100 One live controller for terminal and browser.** Extend #99.
  Operators should be able to leave the controller running and work
  from either surface, with one schedule and one queue for commands.
  - Offer `tui -web` alongside `live`. Stream changes, keep the last
    good mesh and show job progress, results and the origin of work.
    Share host selection only by request. Keep terminal-only command
    arguments, secrets and output out of the web channel.
  - Let operators explore observed peers and match them to the registry,
    collect selectively, retry cached DNS and name an observed endpoint.
    DNS labels are hints. Require review for changes. Preserve #99's
    deployment boundary. Never contact a new host from a graph label.
  - Preserve context while investigating. Offer explicit panel controls,
    keyboard and pointer actions, named workspaces, traffic weights and
    comparison of saved builds. Historical views are read-only. Expose
    only data from the selected build set, never executable saved HTML.
  - Keep #11's offline viewer. A controller can outlive browser tabs or
    run under a supervisor without a desktop. No public listener.

- **#101 Browser command forms and vi navigation.** Extend #89 and
  #100. The browser should offer every controller command without
  keeping a second list of flags or teaching two ways to navigate.
  - Share the terminal's form definitions and argument builder. Show
    the exact command before submission. Run scoped reads and existing
    live actions through the controller queue. Keep #99's trust boundary.
    Other operations can be prepared in the browser and opened for
    local review in the TUI. A draft can never start a job or answer
    a prompt. Keep passwords in the terminal. Offer a quoted command
    for use from the shell, including for a new controller session.
  - Support vi movement through dialogs, controls and output as well
    as the explorer. Distinguish navigation from typing. Preserve
    native inputs, pointer access and the offline viewer.

- **#102 Escape retraces web views and local settings.** Extend #95,
  #100 and #101. A URL alone loses grouping, open branches, filters
  and drawing position. Keep a bounded, per-tab history of the user's
  local view changes in both the saved and live explorer. Group a
  filter edit or a continuous zoom into one step. Escape unwinds the
  active dialog or editor first, then restores one change at a time.
  Keep browser navigation and the vi back key available independently.
  - Restore presentation state without executing commands or replaying
    clicks. Never save credentials, command arguments or trace data in
    the history. Shared controller settings and saved records stay put.
    Only restore a build's numeric selections against that build.

- **#103 Show busy unknown peers in the app mesh.** Amend #93. A
  single Unknown hides which peer matters, but drawing every address
  swamps the apps. Show the busiest destinations up to 90% of their
  connections or ten groups, whichever comes first. Offer a remainder,
  all destinations and the original combined view. Count by destination
  and called port. Use hostnames when available. Group at least five
  unnamed IPs sharing a port in the summary, and show loopback as
  local to the hosts listed in details. Names and grouping do not
  resolve an edge. Keep observed owners and #94 rules ahead of hints.
  - For untraced callers keep the accepting side's peer IP alone in
    service database version 5 and the derived model. Never group by a
    client port. Show callers by host and label lines with destination
    ports. Older records without a caller address stay unattributed.
    The trace schema and the terminal's service-level tables stay as
    they are. Preserve exact connection totals and #102 navigation.
