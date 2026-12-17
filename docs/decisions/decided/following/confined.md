# Decided — root lets confined sessions follow

Part of [Following local peers](../following.md), in
[Decisions](../../../decisions.md).

- **#59 Root lets confined sessions follow local peers, per
  server, through one root-owned file** — task yq4, 2026-12-05.
  Decision #45 kept following off in every confined session
  (`iormesh start`, `run` through the sudoers rule and the unit's
  run of a start), and so in every session `iormeshctl deploy`
  starts, and left open whether root should be able to allow it,
  and where that setting would live. This decision answers that
  open question; #45's confined-sessions bullet points here.
  *Amended by [#79](../storage-transport.md) (2026-12-17):* the file
  is `etc/confined-follow-local` in the tracer's home
  (`/opt/iormesh/etc/confined-follow-local`), and `uninstall`
  removes it with the rest; the old `/etc/iormesh` path is not read.
  The checks are the same, the home and the directories above it
  may belong to the sudo caller when the home is not the default
  one, and `start` also forwards the home to its unit. Read
  `/etc/iormesh` below as that `etc/`; the owner chose one directory
  over the reasons given here for `/etc`.

  **The owner's answer** (2026-11-30, task yq4): "Yes, add it
  (Recommended)" — a setting per server that only root can
  change, off by default, lets deployed (confined) sessions follow
  local processes; `-follow-local=false` still opts a project
  out; pods stay off. The owner was told that it lets a deployed
  session trace any user's processes and, with `-agent`, load the
  agent into their JVMs, also where a site's sudo rule allows only
  certain targets. Everything below is the implementer's reading
  of that answer, not the owner's text.

  - **The setting.** The file `/etc/iormesh/confined-follow-local`
    (`hostlayout.ConfinedFollow`). It allows following when its
    whole content, with white space trimmed, is `on`, and only
    when it and the path to it pass every check below. Anything
    else is off: a missing file (the default; nothing iormesh
    installs creates it), an unreadable one, another content, more
    than 64 bytes. An empty file is off too, so a stray `touch`
    allows nothing. Root writes it by hand or with configuration
    management, e.g. `echo on | sudo tee
    /etc/iormesh/confined-follow-local`, and removes it to turn
    following off again; the next start or run reads it.
  - **The checks.** Each is made with `lstat`, never following a
    link. Every directory from `/` down to `/etc/iormesh` must be
    a directory, not a symlink, owned by uid 0; the file's own
    directory must be writable by no one but its owner; a
    directory above it may be group- or other-writable only if it
    is sticky, where nobody can rename or replace root's entries
    (the rule of the claims' lock file, #55). The file must be a
    regular file, not a symlink, owned by root:root, and neither
    group- nor other-writable. It is then opened with
    `O_NOFOLLOW` (and `O_NONBLOCK`, so no FIFO can hold a start),
    and the opened file must be the one checked (same device and
    inode) and still pass the file checks. A failed check is off,
    and the start line names the check. So nobody but root can
    turn it on: a user can neither write the file, nor replace a
    directory of its path, nor point it elsewhere with a link.
  - **Who reads it.** Every confined session, where #45 turned the
    default off: `start` (before it launches the unit) and each
    `run` that is confined (through the sudoers rule, or the
    unit's own run, `IORMESH_CONFINED_UNIT=1`), so the unit's run
    checks again what start saw. No flag and no environment
    variable of a production session names another file or
    overrides the verdict; the one test variable below cannot be
    used through the rule or by start. A plain `iormesh run`
    (root's own, not through the rule) never reads it: it follows
    by #45's default anyway.
  - **What it changes.** With the setting on, a confined session
    follows as a plain `run` does (#45): on by default on a host;
    off in a pod or any other container (the run's signs; `start`
    looks only for the marker files, as the unit's environment is
    systemd's, not the caller's); `-follow-local=false` turns it
    off, also as a registry entry's tracer flag, so a project
    still opts out; `-follow-local`, `-follow-local-hops` and
    `-follow-local-max` are accepted, since root allowed what they
    ask. With it off (or missing) nothing changes from #45: the
    default is off, and turning it on, or limiting it, is refused.
    `iormeshctl` keeps refusing every following flag but
    `-follow-local=false` for a host entry and a pod entry alike:
    it cannot know a server's setting, and a deploy whose flag a
    server refuses would fail its start there. So a deployed
    session follows with #45's default limits where its server's
    root allowed it. Pods stay off: their tracers are never
    confined sessions (no sudo, no unit), and the decisions on
    pods in #45 stand unchanged.
  - **The start line.** `start`, and the run's own first lines in
    the journal, say whether following is on and why: `following
    local peers (root allows it under start or sudo:
    /etc/iormesh/confined-follow-local; -follow-local=false turns
    it off)`, or `not following local peers: under start or sudo
    only if root allows it in /etc/iormesh/confined-follow-local
    (… is missing)`, the parenthesis naming the failed check. If
    root changes the file between `start` and the unit's run, the
    unit's run decides by what it reads, and its line in the
    journal says so; start's line says what start read.
  - **The claims.** A confined session that follows opens the
    claims' lock file `/run/iormesh/follow.lock`, which bootstrap's
    tmpfiles line makes root's and 0600 at boot (#55), like any
    following session. The claims' test variables stay refused
    through the rule, and the unit never gets them: start forwards
    no environment but `IORMESH_CONFINED_UNIT=1`.
  - **The test variable.** `IORMESH_TEST_CONFINED_FOLLOW=PATH`
    makes a confined `run` read PATH instead of the real file, so
    the root tests never write `/etc`. Its safety: (1) PATH passes
    the same checks, so it allows following only through a file
    and directories root owns; an unprivileged user who sets it
    gains nothing they could not get by writing `/etc` themselves.
    (2) It is refused, with a usage error, by any run through the
    sudoers rule (whatever its value), so a sudoer cannot point a
    root session at a root-owned file of some other purpose that
    happens to say `on`. (3) `start` refuses it too, and forwards
    no environment to its unit but `IORMESH_CONFINED_UNIT=1`, so a
    unit's run sees it only if root put it into systemd's own
    environment. (4) Where it is used, the run says so on stderr
    with a line starting `iormesh: TEST ONLY:`, as for the claims'
    test lock file, so such a trace never passes for a real one.
    What is left is a confined run root starts by hand with
    `IORMESH_CONFINED_UNIT=1`, which is root's own choice.
  - **Why a file under `/etc/iormesh`, not elsewhere.** `/etc` is
    where a host's own configuration lives and what configuration
    management writes; the file is root's choice for the server,
    not part of what iormesh installs. So `iormesh uninstall`
    (which removes `/opt/iormesh`) leaves it, as it leaves a
    sudoers rule it did not write, and no subcommand the rule
    allows writes under `/etc/iormesh`: `upgrade` writes only
    under `/opt/iormesh`, `uninstall` removes only files it
    installed. A file under `/opt/iormesh/etc` would sit beside the
    pinned key in the tree `upgrade` writes into, so a bug there
    could reach it. Compared and not taken: a flag or variable
    (the deploying user sets those); a field of the registry
    (the controller's user writes it); a sudoers `Defaults`
    setting such as `env_keep` (the binary cannot tell which rule
    let it run, and an env value is the caller's); a bootstrap
    option (bootstrap runs as the deploying user's sudo, and the
    owner asked for a setting only root changes); the file's mere
    presence (a `touch` would turn it on).
  - **Tests.** Unit tests inject the `lstat` and open functions
    and never read or write the real `/etc`: every check's failure
    is off and named, a file owned by another uid, group- or
    world-writable, a symlink at the file or at any directory, a
    directory not root's or writable by others, another content,
    a file replaced between check and open are all off; the test
    variable is refused through the rule and by start. Root
    integration tests run a confined `run` (the unit's
    `IORMESH_CONFINED_UNIT=1`) with the test variable pointing at a
    root-owned file in a test directory: on, the session loads and
    says it follows; with the file made group-writable, owned by
    another uid or reached through a symlink, it says it does not,
    and why. The target is a `sleep` the test starts, which has no
    connection, so nothing of the machine is followed. A confined
    run refuses `-out` and `-ready`, which the following rig needs,
    so what a following session does once it follows stays proven
    by #45's tests of a plain run, which takes the same code path.
