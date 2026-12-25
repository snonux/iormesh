# Using the controller

Part of [Decided](../decided.md), in [Decisions](../../decisions.md).

What a person at `iormeshctl` types and reads. #80 to #83 come from one
exercise on 2026-12-23: a shop of eight services (nginx, two JVMs, two
Python services, PostgreSQL, Redis, a load generator) on five Rocky 9.9
machines, registered, deployed, traced and read as an operator would.

- **#80 A server without a naming rule is named after the project that
  traces it.** Named by its address, one traced process was two
  services in the mesh: the server side `10.77.0.12:8081`, and the
  client side `app:orders/*orders.jar*`. Eight services showed as 13,
  no path through the mesh could be followed, and the guide asked for
  one `services name` per port before the first look. But the operator
  had named each of them already, with `add -project`.
  - *The default.* The project's name when the project has one
    pattern; `project/pattern` when it has several, since they are
    several programs. A `-listen-port` session gives its project's
    name if that is all the project traces. A program with several
    ports, or one that calls itself, keeps `name:port` on its
    endpoints, so that no edge hides which port was called.
  - *Client and server alike.* One program has one name whichever end
    it is at. That is the point: `orders -> billing -> db` is a path.
  - *A rule still wins*, and `show services` says which it was: `NAMED`
    reads `yes` (a rule), `project` or `no`.
  - *No default where it would lie.* An endpoint that several programs
    served keeps its address, and so does a loopback or link-local
    endpoint of a program that is local on several hosts: those are
    as many services, not one. Nothing tells the processes of a
    `-pid` or `-listen-port` session apart, so a rule for a port of
    theirs names the processes too only when the session looks like
    one service: a gateway traced beside the inventory it calls is
    not called `inventory`.
  - *Names are computed when a build is read*, not stored. The service
    database keeps addresses, so a rule made later renames the past
    too, and an old database needs no migration.

  Rejected: the process name (four of the eight were `java` or
  `python3`); the host's name (two services on one host); asking for
  the name in a new flag of `add` (it has `-project`).

- **#81 An edge says why connections of it are unresolved.** After a
  staggered deploy eight of eleven edges were `mixed`, and the guide's
  answer was to compare `FIRST` with the deploy's output by hand. The
  build knows when each session began and what it traces, so the view
  model carries the reason (`why`), and every surface prints it:
  - `no session traces the server` (or the client): what
    [`expand`](../../guide/10-expand.md) is for;
  - `all before P/HOST was traced (since T)`: connections older than
    the far end's session, explained, and gone after a `prune`;
  - `newest T, while the server was traced`: none of the above, so a
    fault to look into.

  For the same reason the summary puts all sessions without a recorded
  end in one line, since while tracing goes on that is every session,
  and `expand` folds three or more ports of one address that are
  skipped for one reason into `ADDR:* (N ports)`: the clients'
  ephemeral ports filled 1,554 lines around the handful that mattered.
  Its JSON is unfolded.

- **#82 A command works on eight hosts at once.** `deploy`, `ensure`,
  `collect`, `refresh`, `status` and `bootstrap -apply` took one host
  after the other. That made the first session of a deploy trace nine
  minutes before the last, and every connection opened in between is
  seen from one end only (#81's second reason).
  - *Eight*, because sshd's `MaxStartups` starts dropping connections
    at ten, and all of them may pass one jump host. `deploy -at-once N`
    sets another number: attaching costs a host tens of CPU seconds,
    and virtual machines that share one busy machine start slower
    together. `-at-once 1` is the old behaviour. On the five test
    machines, emulated on four cores under load, that took five of
    eight sessions past the two minutes the tracer's start waits, and
    deploy called five working hosts failed. It now watches a session
    that is still attaching for five minutes more, and `status` calls
    it `starting`, not `unknown` or the last session's `ended`.
  - *The output is what one host after the other would print.* The
    first host not done prints live, the ones after it wait for their
    turn.
  - *Still one at a time:* the projects of one host, pod entries (two
    may reach one pod), and `rm`, which removes things while an
    operator reads along.
  - *Many hosts are named with less typing:* `bootstrap` takes several
    HOSTs and `deploy -all` every registered one. `deploy` alone stays
    a usage error: other commands without a HOST read, this one starts
    root sessions, so "everywhere" is said, not assumed (principle #3).

- **#83 Help comes in three sizes.** Every mistake printed its message
  and then the whole usage text, 130 lines, so the message had scrolled
  away; `-h` was the same wall.
  - A usage error prints the message and that subcommand's synopsis.
  - `iormeshctl`, `-h` and `help` print the subcommands by task, one
    line each, and a first run.
  - `SUBCMD -h` and `help SUBCMD` print its synopsis and flags; `help
    all` everything, the text the tests hold to the flag sets.

  With it `add -java` adds the `-spool` and `-agent` of a Java project.
  A deployed session may use only one path for each, so typing them
  could only go wrong. The entry stores them spelled out.

- **#84 The terminal UI's keys are vi's.** Only `j`, `k`, `g` and `G`
  were, and the footer named the arrows alone. Now the footer names the
  vi keys, and the arrows, `⏎` and `esc` work beside them. The keys are
  listed in [the terminal UI](../../visualization/renderers.md#keys).
  - *`l` opens and `h` goes back.* The screens are a walk from the mesh
    down to a step, so left and right are up and down that walk, as in
    vi-like file managers. `h` therefore no longer shows the health
    screen; `7` does.
  - *No counts.* `1`–`7` pick a screen, which is used far more often
    than `5j`. A row is reached by its number with `:N` instead: on the
    sequence screen that is the step's number.
  - *`g` jumps at once*, as before, so vi's `gg` works too, and nothing
    waits for a second key but `ctrl+w`.
  - *`/` still filters.* The rows left are the matches, so `n` and `N`
    walk those, around the ends as vi does.

- **#87 The local site works by keys, and shows them.** Everything a
  click does has a key, and the key is on the page: a cap on each
  control, a bar with the keys of the moment, and `?` for all of
  them. The keys are listed in [the local
  site](../../visualization/renderers.md#keys-of-the-site).
  - *The terminal UI's keys (#84) where both do the same*, so one
    set is to be learned. The digits follow the site's tabs, which
    are not the terminal's screens.
  - *The cap is the binding.* The script finds the control for a key
    by the key it shows, so a cap cannot name a dead key.
  - *The browser keeps its own keys*, `tab` and `ctrl+f` among them.
    `ctrl+w` would close the tab, so `w` alone moves between a view
    and its details. `ctrl+d` and `ctrl+u` are taken, as vi's.

- **#88 The shells complete every command.** `iormeshctl completion
  SHELL` prints a script for bash, zsh, fish or PowerShell, and so do
  `iormesh`, `iormesheval` and `iormeshtrial`. TAB completes subcommands,
  verbs, flags and the values that are known: registered hosts and pods,
  projects, event kinds, errno names, files. Paul asked for it on
  2026-12-25, with cobra or a library like it.
  - *cobra for the shells, the flag package for the flags.* cobra's
    generated scripts and its `__complete` request are the hard, shell
    specific part. Its own flags are pflag's, `--project`, where
    `-project` reads as seven one-letter flags: moving to them would
    break every command line, timer, unit and registry entry there is.
    So cobra sees one command, and `internal/shellcomp` answers for it.
  - *Nothing is listed twice.* A command hands over the flag set it
    parses with, and tests hold the rest to the command tables and to
    every flag that takes a value.
  - *TAB contacts no host.* It reads the registry, the names in the
    store and, for the tracer, in the trace directory. What it cannot
    read it leaves out, without a message in the prompt.
  - *Not through sudo.* `completion` is no lifecycle subcommand
    (decision #19); a shell completing `sudo iormesh …` asks as its own
    user.
  - *After the first host there are no flags to offer*, because the
    flag package takes none there: `deploy app1 -restart` names a host
    `-restart`.

- **#89 The terminal UI runs every command.** It only showed a finished
  build, so everything before one needed the shell and its flags. Now
  `iormeshctl tui` is the control center: a hosts screen, an actions
  menu, a form for every subcommand and a screen with their output
  ([how it works](../../visualization/renderers.md#the-control-center)).
  - *Forms, not flags.* A person picks hosts from a list and reads what
    a field means and what leaving it empty does. The form shows the
    command it runs, so the shell stays one copy away.
  - *One implementation.* A form's values become a command line, and
    ctl's own `run` runs it. A test holds the forms to every subcommand
    and flag, both ways, so a new flag cannot be forgotten.
  - *A question before what cannot be taken back.* `rm`, and going
    ahead with what `bootstrap`, `expand` or `prune` listed, need a `y`;
    `⏎` is no answer, being pressed too easily. In the shell the
    command line itself is the decision, so nothing changes there.
  - *One command at a time.* Most of them write the same files. The
    others wait; the screens do not.
  - *Hosts are contacted only while their screen is open*, so looking
    at a mesh still contacts nobody.
  - *It opens without a build*, where it exited 1 before: making the
    first one is what a control center is for.
