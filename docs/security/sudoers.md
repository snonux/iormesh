# Signed tracer binary and sudo

Part of [Security & scope](../security.md).

- **iormesh handles no sudoers file** (decision #78). It assumes
  that the SSH user of every traced host becomes root with `sudo
  -n`, and creates, changes and removes no sudoers file anywhere;
  the host's administrator grants that access. So whoever can log
  in as that user, by the operator's SSH key say, is root on the
  host: guard the key and the account as root's.
- **Signed tracer binary.** The controller verifies the build's
  signature before pushing it. After the first install every
  privileged action on the server is a subcommand of the one
  binary, which must be root-owned and not writable by the
  deploying user, and upgrades verify the signature against a
  root-owned key. Signing and upgrade are built with #28's default
  (task bb4), the first install with `iormeshctl bootstrap`
  (decisions.md #1, task qh4):
  - **`iormeshctl bootstrap HOST`** is the one step that runs
    other commands than the tracer as root. Without `-apply` it
    contacts nothing and prints the steps; with `-apply` it runs
    the same steps over SSH as `sudo -n`, because ssh runs
    without a TTY (`BatchMode`): a host whose sudo asks for a
    password is refused, never prompted. What it trusts:
    - *the controller's pinned key and `dist/`*: the build for
      the host's arch is verified against
      `~/.iormesh/minisign.pub` exactly as deploy
      verifies it (signed name, version), read once, and those
      very bytes are staged — the key it pins on the host is
      that same key, so whoever holds the operator's signing
      key (decisions.md #32) holds the host from then on;
    - *the registry and known_hosts*: only a registered host,
      reached under deploy's SSH rules, is ever contacted;
    - *the SSH login account and its sudo*: the files sit in the
      user's private `/opt/iormesh/staging` (0700, made by root
      for that user's uid) before root installs them, and that
      account has full sudo anyway. Root still installs each file
      under a temporary name next to its place, checks the
      root-owned copy's SHA-256 against the controller's, and only
      then renames it into place, so the binary never runs
      unchecked; corruption or a swap in staging stops it there;
    - *the host's root and its coreutils* (`install`,
      `sha256sum`, `mv`): a host whose root is not trusted
      cannot be made safe by any install.

    The installed tracer's own `upgrade` of the staged build then
    re-verifies it against the root-owned key and checks the
    layout below, `/opt` included, and a `sudo -n iormesh
    status` proves the install. The key is placed first and the
    tracer last: a host that already has the tracer is
    bootstrapped and refused, and `iormeshctl deploy` upgrades
    it. A failed `-apply` step stops there, undoes nothing, and
    is rerun from the start until the tracer is in place. Nothing
    is installed outside `/opt/iormesh` (decision #79). Up to
    0.5.0 bootstrap also installed
    `/etc/tmpfiles.d/iormesh.conf`; `iormesh uninstall` (the last
    step of `iormeshctl rm`) still removes one, only when it is a
    regular file starting with that bootstrap's marker line.
  - **Who signs**: the operator, with their own key
    (decisions.md #32): release archives ship unsigned, with a
    `SHA256SUMS` that only catches corruption, and the project
    holds no key operators must trust. `iormeshctl sign` signs
    an unpacked release, `mage sign` a `dist/` built from
    source (minisign via `aead.dev/minisign`, one
    implementation). The secret key is minisign's
    scrypt-encrypted file, refused when it is a symlink,
    someone else's, or open to group or other; `mage sign`
    also refuses one inside the repository. Its password comes
    from the terminal without echo or from
    `$IORMESH_MINISIGN_PASSWORD`, and is never printed. A
    signature is written to a fresh temporary file
    (`O_EXCL|O_NOFOLLOW`) renamed over `NAME.minisig`, so a
    `.minisig` symlink planted in an untrusted archive is
    replaced, never written through. No
    private key is ever committed — tests generate throwaway
    keys per run.
  - **What is signed**: each binary, with a trusted comment
    `file:<name> version:<x.y.z>` that the signature covers. A
    file renamed to another artifact's name, the arm64 tracer
    staged on amd64, iormeshctl staged as the tracer, or an
    older build fail on that comment, not just on the bytes.
  - **Where the key is pinned**: the controller's
    `~/.iormesh/minisign.pub` (the operator's own file,
    writable by nobody else; `iormeshctl verify`), and on each
    server the root-owned copy `/opt/iormesh/etc/minisign.pub`,
    laid down with the binary at bootstrap. Neither path is a
    flag of the tracer.
  - **`iormesh upgrade FILE`**, through sudo: the staged
    file and `FILE.minisig` are first opened `O_PATH|O_NOFOLLOW`
    and checked by `fstat` — regular files, not symlinks, owned
    by the sudo caller (not by root or anyone else, so a sudo
    caller never has root read others' files; root directly may stage
    its own) — and only then reopened for reading through
    `/proc/self/fd`, so root never opens a device or FIFO a
    caller names. They are at most 256 MiB and 4 KiB; both are
    read once into memory, and exactly the verified bytes are
    installed — changing the staged file after the check
    changes nothing. Before any read, the layout is checked:
    `/opt` (followed), `/opt/iormesh`, `bin/` and `etc/` are
    root-owned directories nobody else may write, the
    installed binary and the key root-owned regular files —
    a symlinked install is refused, not replaced. The new
    binary is a fresh file in `bin/`, chowned root:root on its
    descriptor before it is made 0755, fsynced and renamed
    over the old one (then `bin/` fsynced), so a crash leaves
    one or the other. A signed version older than the
    installed binary's is refused, checked under an exclusive
    lock on `bin/` that is held through the rename: through
    sudo the installed binary must still be the very file
    (device and inode) the running process was started from,
    so an upgrade stopped with ^Z, or racing another, cannot
    put an older build over one installed meanwhile — it is
    told to rerun. `-allow-downgrade` is root's alone and
    refused through sudo, since an older signed build may
    carry a fixed hole. The same version with the same bytes
    is a no-op (deploy re-pushes); through sudo the same
    version with other bytes is refused, so every release
    bumps the version. Running
    sessions keep the old binary; the next `start` runs the
    new one.
  - **The Java agent jar takes the same path** (task kf4,
    decisions.md #28): `mage agentBuild` copies it to
    `dist/iormesh-agent.jar`, `mage sign` signs it at the
    release version (only if its manifest's
    `Implementation-Version` is that version, task uf4;
    [build.md](../build.md) "Signing"), and `iormesh upgrade FILE` installs a
    file whose *signed* name is `iormesh-agent.jar` as
    `/opt/iormesh/lib/iormesh-agent.jar` — the same staged-file,
    pinned-key and read-once checks as for the tracer. Its
    signed version must equal the installed tracer's (the two
    speak one ring format, and an older signed jar may carry a
    fixed hole); through sudo the same version with other
    bytes is refused, as for the tracer, and `-allow-downgrade`
    does not apply. `lib/` is created by the first install,
    root:root 0755 (set explicitly, whatever root's umask), so
    a bootstrap made before the jar shipped needs nothing new;
    an existing `lib/` or jar that is a symlink, not root's, or
    group- or other-writable is refused, never repaired. The
    jar is a fresh root:root 0644 file renamed into place:
    readable by every JVM user it is loaded into, changeable by
    root alone. Root loads it into every user's JVM (and the
    JVM user loads it with `-javaagent`), so it gets the
    tracer's rule: never run unverified code.
    The installed jar carries no version of its own, so its
    match with the tracer is kept by the upgrades: an upgrade of
    the tracer to another version removes the jar under the
    same lock (it was checked against the old tracer), and the
    next deploy with an agent project installs the matching one.
    Until then a session's `-agent` and a JVM's `-javaagent`
    fail — closed, never an old jar under a new tracer (task
    kf4's review). An installed jar must be exactly 0644 and
    root's; anything else is refused, not repaired.
  - **`iormeshctl deploy`** (task db4) verifies the build and its
    signature on the controller before each host's push, stages
    both in `/opt/iormesh/staging`, 0700 and the deploying user's
    own (not `/tmp`, where another user could pre-create the
    name), and runs under `sudo -n` only an `install -d` that
    makes that directory and the installed binary's `upgrade`,
    `start`, `stop` and `status` — never `-allow-downgrade`. The
    controller's check is not the one that counts: the server's
    `upgrade` verifies the pushed bytes again against its own
    root-owned key, so a file swapped between the two checks is
    refused there. The staged path is passed absolute, so it does
    not rely on sudo keeping the working directory (a `Defaults
    runcwd` would change it). Registry values reach the server
    only as single-quoted argv elements, and an entry carrying a
    flag the confined start refuses fails the deploy before any
    host is contacted. A new build restarts the live sessions, so
    a fixed hole does not keep running in the old binary. A host
    without the installed tracer is reported, not bootstrapped
    (decisions.md #1; that is `iormeshctl bootstrap`'s job). A
    host with a project that uses the Java agent (`-spool` or
    `-agent`) also gets `dist/iormesh-agent.jar`, verified on the
    controller (signed by the pinned key, as itself, at the
    tracer's version) before anything is pushed, staged with the
    tracer and installed by a second `upgrade` after the tracer's;
    any refusal starts nothing (task kf4).
  - **`iormeshctl status`** (task ph4) runs only `sudo -n
    /opt/iormesh/bin/iormesh status -json` on a host — a
    read-only subcommand — and in a pod `iormesh ready -project P -status`,
    which reads that project's `state.json` and counts its
    `ready/` segments, nothing else. Every answer is the
    server's text: it reaches the terminal through `termsafe`
    like everything iormeshctl prints. `iormeshctl list` reads
    the registry only. `state.json` (0644) holds the tracer's
    own argv, unredacted — never a traced process's: that argv
    is the registry entry's flags as deploy passed them, which
    the deploying user chose and which any local user already
    sees in the tracer's `/proc/<pid>/cmdline`.
  - **`iormeshctl ensure`** (task zh4) runs only `status
    -json` and `start` with deploy's argv for the registry
    entry with sudo, plus collect's unprivileged calls
    and, first, an unprivileged `cat /etc/machine-id
    /proc/sys/kernel/hostname` on every registered host, the
    ones it was not asked to ensure included (decisions #73 and
    #77): nothing is widened, and it never
    pushes or upgrades. In a pod entry (task pk4) it makes only
    deploy's and collect's
    kubectl calls (`get`, `debug` with the pinned image,
    `exec … iormesh ready`), so a cluster grants it nothing
    deploy does not already need.
    `iormesh stop` now also rewrites the project's
    `state.json` to record `operator_stop` — through sudo
    only under the confined trace root (root's), never into a
    `-trace-dir` the caller chose, which stop otherwise only
    reads.
  - **What `upgrade` installs through sudo**: a build the
    signing key signed, for this arch, not older, and the
    agent jar signed at that build's version — nothing
    else. Whoever holds the signing key holds every server
    that pins it.
- **Through sudo, the tracer writes only to its own paths.** The
  SSH user has full sudo (decision #78), so this is no boundary
  against that user. It keeps a wrong or hostile registry entry
  or flag from turning a session into a root write, and it bounds
  a user whose administrator allows them this binary only. It is
  only as strong as
  the install: `/opt/iormesh`, `/opt/iormesh/bin` and
  `/opt/iormesh/etc` must be root-owned and not writable by
  group or others, and `/opt/iormesh/bin/iormesh` and
  `/opt/iormesh/etc/minisign.pub` root-owned regular files, not
  symlinks (`upgrade` checks exactly this). Under sudo
  every argument is the caller's and runs as root, so the
  binary gates itself
  (`internal/cli/confine.go`, task 9b4): when `SUDO_UID` is set
  and its resolved path lies under `/opt/iormesh` — or
  `/opt/iormesh/bin/iormesh` is a symlink, or its own path is
  unknown (fail closed) — only `run`, `start`, `stop`, `status`,
  `upgrade` and `uninstall` run. Every other subcommand
  (`normalize`, `attach`, `version`, any added later) is
  refused: "not allowed through sudo; run it
  without sudo or as root directly".
  Sessions are confined: `start` always (its unit runs as
  root), `run` under the same gate (a build run with the
  operator's own full sudo, `sudo bin/iormesh run -out DIR`, is
  not), and the unit's own run again: `start` launches it with
  `IORMESH_CONFINED_UNIT=1` (`systemd-run --setenv`), which only
  ever adds confinement, so the unit re-checks what `start`
  checked. `start` forwards to the unit the values it checked,
  not the caller's spelling of them: `-agent` as the jar's
  resolved real path, whose every directory is root's, `-spool`
  and `-trace-dir` cleaned and absolute — a symlink the caller
  re-points between the check and the unit's start changes
  nothing (task kf4's review). Confined:
  - `-out`, `-cpuprofile` and `-ready` are refused — each
    creates, truncates or removes whatever file it names;
  - `-trace-dir` must be `/opt/iormesh/traces` (after cleaning;
    nothing else, not even a subdirectory), the default;
  - `-spool` must be `/opt/iormesh/spool/<project>`, under a
    root-created 0755 `/opt/iormesh/spool`, since the tracer
    makes its spool world-writable (1733). `/opt/iormesh/spool` is
    a tmpfs of its own (`nosuid`, `nodev`, `noexec`, at most 20%
    of the memory), which the first such session mounts under a
    lock in the root-only `run/`, so users fill that and not the
    disk;
  - `-ready-owner` may only name the sudo caller
    (`SUDO_UID:SUDO_GID`), which `start` passes by default;
  - `-duration` is at most 7 days (everywhere), so the unit's
    `RuntimeMaxSec` stays bounded;
  - `-agent` must be `/opt/iormesh/lib/iormesh-agent.jar` (its
    path, or its real path where `/opt` is a symlink): the jar
    `upgrade` verified and installed (task kf4). Everywhere,
    `-agent` needs a jar that root owns: the jar and each
    directory above it must belong to root or the caller (the
    euid, root under sudo) and not be group- or other-writable,
    sticky directories excepted — so a sudoer cannot have root
    load a jar they could rewrite, nor one the signing key
    never signed. Since `start` is always confined, root's own
    `start` too takes only the installed jar; a jar of root's
    choice goes through `run` directly.
  - `-host-id` (a cloned host's identity, decision #77) is
    accepted only when the host's own `/etc/machine-id` and
    hostname derive it, everywhere, so a sudo caller can only
    choose between the
    machine-id and that one id, never another machine's.
  - following local peers (`-follow-local`, its limits and its
    default, decision #45) is off unless the server's root allows
    it (decision #59). Off, turning it on is refused, and
    `-follow-local=false` is accepted, since it only restricts.
    A site may allow its user this binary for one `-pattern` only,
    and following would reach past that; the binary cannot tell
    what let it run. Root allows it by writing `on` into
    `/opt/iormesh/etc/confined-follow-local`:

    ```
    echo on | sudo tee /opt/iormesh/etc/confined-follow-local >/dev/null
    ```

    Then a confined session follows as a plain run does (on by
    default on a host, off in a container), and
    `-follow-local=false`, as a registry entry's flag too, still
    opts a project out. With `-agent` that lets a deployed
    session load the agent into any user's JVMs that talk to its
    targets, also past such a limit: that is what root allows.
    The file counts only if it says `on` and it and every
    directory of its path are root's and no symlink, the file and
    its `etc/` writable by their owner alone (a directory above
    may be writable by others only if sticky); a missing,
    unreadable, empty or longer file, one
    not root:root or group- or other-writable, a symlink anywhere
    in the path, or a directory a user owns or may write is off.
    It is opened without following a link and must be the file
    checked. No flag or environment variable of a production
    session names another file; `iormesh uninstall` removes it with
    the rest, and no subcommand run through sudo writes it. The
    path up to 0.5.0, `/etc/iormesh/confined-follow-local`, is not
    read any more.
    `start`'s line says whether following is on and why, naming
    the check that failed; the unit's run reads the file again,
    and its line in the journal says what it found. A confined
    session that follows opens the following sessions' lock file,
    `/opt/iormesh/run/follow.lock`, like any other; one that does not
    never opens it. The file is 0600 in `run/`, which is root's,
    0700 and on disk, made by the first session that needs it: no
    user can open, lock, plant or replace it. The claims' test variables
    (`IORMESH_TEST_FOLLOW_LOCK`, `IORMESH_TEST_NO_CLAIMS`, decision
    #55) and the setting's (`IORMESH_TEST_CONFINED_FOLLOW`, which
    names another setting file, checked the same way, and is
    announced by a `TEST ONLY` line) are refused by a run through
    sudo, and `start` refuses the setting's and forwards none
    of them to its unit. Setting `IORMESH_CONFINED_UNIT=1` by hand
    on a run of one's own gains nothing: it is a run as oneself,
    and the setting file still has to be root's.
  - the test-only clock skew `IORMESH_TEST_CLOCK_SKEW`
    ([testing.md](../testing.md)) is refused, by `start` always —
    so a sudoer cannot have a root session record falsified
    timestamps (sudo's `env_reset` normally drops it anyway).
  - the test-only forced loss `IORMESH_TEST_LOSE_FORKS` (decision
    #57: the reader drops every fork record of a new process) is
    refused the same way, so a sudoer cannot make a root session
    lose records.

  Every directory the tracer creates is set 0755; one that
  already exists is never chmod'ed. `start`, `stop`, `status`
  and `uninstall` call `systemd-run` and `systemctl` with an
  argv, never a shell string; the unit name is built only from
  a project label `internal/project` accepts; start's cgroup
  caps are checked against their documented forms; every
  forwarded run flag is one `-name=value` element, and a value
  with `$` is refused (systemd 254+ expands `$VAR` in a unit's
  command line; `--expand-environment=no` is unknown to older
  systemd). `uninstall` has no path flag, which would delete any
  tree as root. Once every `iormesh-<project>` unit stopped, it
  removes from the home's `spool/`, `traces/`, `staging/`,
  `lib/`, `run/`, `bin/` and `etc/`, and from the projects'
  directories in them, only files with the names iormesh gives
  them, through descriptors that cannot leave the home and never
  in what is mounted below those seven. Then it removes each
  directory and the home if empty, and names what it left. It also removes the
  marked `/etc/tmpfiles.d/iormesh.conf` of an older bootstrap. `state.json` is
  written by the run in its checked, locked project directory
  (atomic rename of a file opened without following symlinks);
  `status` and `stop` read it only as a regular file, not
  through a symlink, at most 64 KiB. A `start` whose
  `systemd-run` fails, or whose unit exits before its run
  attached (task zk4), returns with its error the journal of
  that one unit since the launch — `journalctl
  --unit=iormesh-<project>`, read as root; where that is empty,
  the unit's `systemctl status --lines=0` header — and, after a
  failed `systemd-run` only, a hint naming the binary's SELinux
  label (`internal/cli/startdiag.go`: `unitLog`,
  `boundedLines`, `selinuxHint`). So the sudo caller reads what
  the session's own run and systemd logged for its unit — the
  tracer's messages, which name pids, ports and refused
  attaches — never another unit's lines and never the whole
  journal: at most 20 lines, each made terminal-safe and cut to
  300 bytes, 1536 bytes in all, which keeps it inside the
  2048 bytes of stderr `iormeshctl deploy` and `ensure` relay
  (`internal/federate` `cutStderr`). The window starts at the
  launch's whole second (`--since=@<seconds>`), so a line an
  earlier session of the same project logged within that
  second can come along. By design, `-pid`,
  `-pattern`, `-listen-port` and `-agent` reach other users'
  processes — that is what a tracer is for — so the sudoer gets
  their I/O metadata in segments they own; give that account only
  to whoever may see that. A `-listen-port` session that follows
  its port across a restart (task mh4) adopts only a process of
  the same executable and uid as its start owner — or, after an
  upgrade into a new path, the same executable base name, uid
  and cgroup (systemd unit or login session scope; task kk4),
  never a base name alone; no escalation, as the uid must match —
  and never
  systemd holding a socket-activated listener: another user's
  program binding the released port is not traced. A session
  that starts while only systemd holds the port (task lk4)
  adopts only a process holding that very listening socket in a
  `.service` unit of the holding manager — not a login shell or
  another unit that obtained a copy of the fd. Under a user
  manager the process must also run as the manager's uid, and the
  manager must sit in its own `user@UID.service/init.scope` (task
  el4): a setuid program or another user's process is refused.

## Another home

A host's home may be another directory than `/opt/iormesh`
(`iormeshctl add -home DIR`, decision #79). Read it for
`/opt/iormesh` everywhere above; the gate, the pinned paths and the
checks follow it.

- **Which home.** The installed binary works on the home it is
  installed in, `DIR/bin/iormesh` beside `DIR/etc/minisign.pub`.
  sudo drops `IORMESH_HOME`, so iormeshctl passes it on sudo's
  command line (`sudo -n env IORMESH_HOME=DIR DIR/bin/iormesh …`);
  through sudo, a value that names another home than the binary's
  own is refused. `start` passes the home on to its unit.
- **What the checks still give.** Under `/opt/iormesh` every
  directory of the path is root's. Another home may lie in the SSH
  user's own directory: then the home and the directories above it
  may be root's or that user's, and still not writable by anyone
  else, while `bin/`, `etc/`, `lib/`, `run/` and what is in them
  must be root's. So no *other* user can swap the tracer, the key,
  the jar, the lock or the setting. The SSH user can: whoever owns
  the directory above can rename the whole home and put another in
  its place, between any check and the next use. That user has all
  of sudo anyway (decision #78), so they gain nothing.
- **An account that may run only the tracer** does not fit such a
  home, for the same reason: it would be root. Keep `/opt/iormesh`
  there. A sudo rule for the binary alone does not allow the `sudo
  env` form either, and not deploy's `sudo install -d` for the
  staging directory, on any home.
- **Nobody's home directory is opened up.** Home directories are
  0700 on Rocky 9. iormesh never changes such a mode; a session
  whose Java agent a JVM's user could not reach is refused, naming
  the directory ([java-attach](../java-attach/live-attach.md#caveats)).
