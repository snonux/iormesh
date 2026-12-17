# 4. Register hosts and bootstrap them

`add` writes a host and a project into the registry; it contacts
nothing. `bootstrap` installs the tracer on a registered host,
once, with the SSH user's sudo. After this chapter each host has
`/opt/iormesh/bin/iormesh` and its pinned key.

## Register the hosts

Flags of iormeshctl go **before** HOST; flags after HOST are the
tracer's and are stored with the entry:

```sh
iormeshctl add -project shop -pattern 'java -jar */shop.jar*' app1 -duration 8h
iormeshctl add -project billing -listen-port 8443 app2 -duration 8h
iormeshctl list
```

Run for this guide (scratch registry):

```text
$ iormeshctl add -project shop -pattern 'java -jar */shop.jar*' app1 -duration 8h
added app1 project shop (/home/you/.config/iormesh/servers.yaml)
$ iormeshctl add -project billing -listen-port 8443 app2 -duration 8h
added app2 project billing (/home/you/.config/iormesh/servers.yaml)
$ iormeshctl list
KIND  TARGET  PROJECT  TRACES                         FLAGS         NOTE
host  app1    shop     pattern java -jar */shop.jar*  -duration 8h  -
host  app2    billing  listen-port 8443               -duration 8h  -
```

The registry is plain YAML, written 0600; a directory iormeshctl
creates is 0700, and one that already exists is refused if others
may write to it:

```yaml
servers:
  - host: app1
    projects:
      - name: shop
        target:
          pattern: java -jar */shop.jar*
        flags:
          - -duration
          - 8h
  - host: app2
    projects:
      - name: billing
        target:
          listen_port: 8443
        flags:
          - -duration
          - 8h
```

An entry may also carry `host_id:`, which `deploy` writes for a
machine cloned from the image of another registered host
([chapter 5](05-deploy-status.md#deploy), decision #77). Leave
it as it is; deleting it is a fix for a renamed clone
([troubleshooting.md](../troubleshooting.md#deploy-and-sudo)).

### Choosing the target

- **`-pattern GLOB`** is matched against the whole command line
  (as `ps -eo args` shows it) or the executable path, at every
  exec and against the processes already running when the
  session starts. It usually needs `*` at both ends. It never
  matches the 15-character process name.
- **`-listen-port N`** traces whoever owns that listening socket
  when the session starts, so the server must be up before
  `deploy`. When the server restarts, the session follows the
  port to the new owner if it is the same program under the same
  uid, within `-listen-grace` (2m by default; put e.g.
  `-listen-grace 5m` after HOST for a slow restart).
- **A pattern beats a port** for a service that restarts, or that
  does work before it listens. A `-listen-port` session sees its
  server only from the moment the session finds the socket: a
  deploy that lands in a restart's gap fails (`target spec:
  nothing listens on TCP port 8443`), and the config and
  certificate reads a server makes before it listens are never
  traced. A `-pattern` session takes up every matching process at
  its exec, the restarted one and its start-up included. Use
  `-listen-port` for a long-running server whose command line you
  cannot match.
- **`-duration`** bounds every session (4h by default, 7 days at
  most). [Chapter 9](09-tracing-for-days.md) keeps sessions
  going past it.
- **Local peers are not followed** by a deployed session, unless
  the server's root allows it. Root does that once per server, on
  the server itself, not through iormeshctl:

  ```
  sudo install -d -m 0755 -o root -g root /etc/iormesh
  echo on | sudo tee /etc/iormesh/confined-follow-local >/dev/null
  ```

  From the next deploy on, its sessions follow as a plain run
  does, and `iormesh start` says `following local peers (root
  allows it under start or sudo:
  /etc/iormesh/confined-follow-local; -follow-local=false turns it
  off)`. That lets a deployed session trace any user's processes
  that talk to its targets and, with `-agent`, load the agent into
  their JVMs. `sudo rm /etc/iormesh/confined-follow-local` turns it
  off again. The file must be root's alone, as must the directories
  above it; anything else counts as off, and the start line says
  why ([sudoers](../security/sudoers.md)). To keep a project from
  following whatever root allows or a later release does, add
  `-follow-local=false` after HOST; `list` shows it, and every
  deploy and `ensure` passes it on
  ([trace-scope.md](../trace-scope.md#following-local-peers)).
  Without root's file, `sudo iormesh run -follow-local` is
  refused, as every confined session refuses it, and so is the
  installed binary run from a `sudo -i` shell, which still carries
  sudo's environment. A run with no sudo behind it, from root's
  own login or `su -`, follows them by default, and
  `-follow-local=false` turns that off (a build binary run with
  your own full sudo is not confined either:
  [sudoers](../security/sudoers.md)). In a pod or another
  container only `-follow-local` makes it follow
  ([trace-scope.md](../trace-scope.md#following-local-peers)).
  A following session loads more slowly and a local user decides,
  by connecting, which processes it traces
  ([what it costs](../trace-scope.md#what-following-costs),
  [what a local user can cause](../security/following.md)).
- **Network I/O only**: add `-no-trace-families=file` after HOST
  (decision #72). The session then traces the project's sockets
  and drops its file I/O in the kernel: connections, byte sums,
  Java stacks and the mesh are as in a default session, and the
  trace holds no file's path, no file node and no `opened` edge.
  Use it when only the mesh matters or when file I/O is most of
  a target's volume; the default traces both. Run for this guide
  (scratch registry, 2026-12-09):

  ```text
  $ iormeshctl add -project edge -pattern '*/edge-proxy*' app1 -duration 8h -no-trace-families=file
  added app1 project edge (/home/you/.config/iormesh/servers.yaml)
  $ iormeshctl list
  KIND  TARGET  PROJECT  TRACES                 FLAGS                                 NOTE
  host  app1    edge     pattern */edge-proxy*  -duration 8h -no-trace-families=file  -
  ```

  It is set per project, so one host can trace one project whole
  and another network only. `file` is the only family that can be
  left out; `-trace-families ipc` and the other opt-in families
  still add. A host that `expand` enrolls inherits it from the
  project that revealed it ([chapter 10](10-expand.md)). What such
  a trace holds and lacks:
  [trace-scope.md](../trace-scope.md#network-only-runs).
- For Java stacks, add `-spool` and `-agent` after HOST now
  ([chapter 8](08-java-query.md)); a project is registered once
  per host, and `add` refuses it again
  (`registry: already registered: project "shop" on app1`).

**If not:** a flag in the wrong place is refused with the usage
text (exit 2), for example
`iormeshctl: usage: -pattern after HOST: iormeshctl flags go before HOST, and the registry entry sets the tracer's`;
a project without a target with
`target spec: give exactly one of PIDs, a pattern or a listening port (0 given)`.
A tracer flag a deployed session may not use (`-out`,
`-cpuprofile`, `-ready`, a `-trace-dir` off its path) is refused
here too.

Reference: [trace-scope.md](../trace-scope.md) (what a target
traces), decision #23 in [decisions.md](../decisions.md) (following
a port across restarts).

## Bootstrap: the one-time install

`deploy` only upgrades a tracer that is already installed;
`bootstrap` is the first install, once per host. It verifies
`dist/iormesh-linux-<arch>` against the pinned key before anything
leaves the laptop, then prints the exact steps (default) or runs
them (`-apply`). It needs the SSH user to have sudo without a
password ([chapter 2](02-prerequisites.md)) and touches no sudoers
file (decision #78 in [decisions.md](../decisions.md)).

### Read the steps

```sh
iormeshctl bootstrap app1     # prints the steps, contacts nothing
```

Run for this guide (2026-12-17, scratch key and registry; key and
hashes cut; for an arm64 host add `-arch arm64`):

```text
# iormeshctl bootstrap app1: the first install of the tracer (decision #1 in docs/decisions.md).
# Verified dist/iormesh-linux-amd64: iormesh-linux-amd64 0.5.0 against the pinned key, sha256 1509a48f….
# The build is for iormesh-linux-amd64 (-arch).
#
# On the controller:
ssh app1 mkdir -p -m 0700 .iormesh/staging
scp dist/iormesh-linux-amd64 dist/iormesh-linux-amd64.minisig app1:.iormesh/staging/
#
# On app1, as the SSH user, not in a root shell (sudo must need no password):
printf '%s\n' 'untrusted comment: minisign public key: …' … > ~/.iormesh/staging/minisign.pub
…
# create /opt/iormesh, bin/ and etc/, root's 0755
sudo install -d -o root -g root -m 0755 /opt/iormesh /opt/iormesh/bin /opt/iormesh/etc
…
# the installed tracer re-verifies the build against its root-owned key and checks the layout (same bytes: a no-op)
sudo /opt/iormesh/bin/iormesh upgrade ~/.iormesh/staging/iormesh-linux-amd64
…
# make the following sessions' lock file now
sudo systemd-tmpfiles --create /etc/tmpfiles.d/iormesh.conf
# sudo runs the installed tracer without a password
sudo -n /opt/iormesh/bin/iormesh status
```

The cut part installs the tracer, the key and
`/etc/tmpfiles.d/iormesh.conf`, each through a temporary name and a
SHA-256 check against the laptop's. The tmpfiles lines make the
lock file of sessions that follow local peers at every boot
([decisions #55](../decisions/decided/following/claims.md)).

These are the whole install. You can run them by hand instead of
`-apply`: the controller lines from the directory you ran bootstrap
in, the rest on the host as `ops`, not in a root shell (`sudo -i`).
There `~` is root's home, and the `upgrade` step refuses the staged
build (`unsafe file: … is owned by uid 1000, not by the caller`).

### Run them over SSH

```sh
iormeshctl bootstrap -apply app2
```

It reads the arch from the host. Run on Rocky 9.9 (task 4k4; the
host `iom2`; the sudoers steps that version still had are left out,
and the line before the status is today's wording):

```text
$ iormeshctl bootstrap -apply iom2
verified dist/iormesh-linux-amd64: iormesh-linux-amd64 0.1.0
iom2: create /opt/iormesh, bin/ and etc/, root's 0755
iom2: install the tracer as /opt/iormesh/bin/.iormesh.new, root's 0755
…
iom2: the installed tracer re-verifies the build against its root-owned key and checks the layout (same bytes: a no-op)
iom2: iormesh: iormesh-linux-amd64 0.1.0 is already installed
…
iom2: sudo runs the installed tracer without a password
iom2: iormesh: no sessions
iom2: bootstrapped; iormeshctl deploy iom2 starts its projects
```

> **Human step.** `-apply` changes a production host. An agent asks
> first.

**Checkpoint:** the last step, `sudo -n /opt/iormesh/bin/iormesh
status`, ran without a password prompt and, with no session yet,
printed `iormesh: no sessions`.

A failed step ends with `…; stopped here, nothing undone`; until
`/etc/tmpfiles.d/iormesh.conf`, the last file installed, is in
place a rerun starts over.

**If not:**

| You see | Do |
|---|---|
| `registry: host not registered: app9 (iormeshctl add it first)` | `add` the host, or check the spelling against `list` |
| `pinned key: open …/minisign.pub: no such file or directory` | make or copy the key ([chapter 3](03-release.md)) |
| `local build, nothing pushed: … signature verification failed: …` | sign the `-dist` directory again with the pinned key's secret half ([chapter 3](03-release.md)) |
| `sudo -n failed (…): iormesh needs the SSH user to have sudo without a password …` | the host owner grants it; iormesh changes no sudoers file |
| `/etc/tmpfiles.d/iormesh.conf already exists: …` | the host is bootstrapped: go on with `deploy` |
| `upgrade: unsafe file: … is owned by uid 1000, not by the caller` | the printed steps ran in a root shell: run them as `ops` |
| `transport: control socket path under … would be N bytes, over the 104 a unix socket allows` | your home (or `$XDG_CACHE_HOME`) path is too long for ssh's control socket: point `XDG_CACHE_HOME` at a shorter directory |

The rest are in [troubleshooting.md](../troubleshooting.md#bootstrap).

Reference: [decisions.md](../decisions.md) #1 (how the install is
checked) and #78 (no sudoers file), [security.md](../security.md)
(what the tracer does under sudo).

---

← [3. Get and sign a release](03-release.md) · [Contents](README.md) · Next: [5. Deploy and check status](05-deploy-status.md) →
