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
added app1 project shop (/home/you/.iormesh/servers.yaml)
$ iormeshctl add -project billing -listen-port 8443 app2 -duration 8h
added app2 project billing (/home/you/.iormesh/servers.yaml)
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
  matches the 15-character process name, and the commands that
  start iormesh itself (`sudo … iormesh start -pattern …`) are
  left out.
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
  echo on | sudo tee /opt/iormesh/etc/confined-follow-local >/dev/null
  ```

  From the next deploy on, its sessions follow as a plain run
  does, and `iormesh start` says `following local peers (root
  allows it under start or sudo:
  /opt/iormesh/etc/confined-follow-local; -follow-local=false turns it
  off)`. That lets a deployed session trace any user's processes
  that talk to its targets and, with `-agent`, load the agent into
  their JVMs. `sudo rm /opt/iormesh/etc/confined-follow-local` turns it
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
- **Busy targets**: nothing to add. Above 2000 events per second a
  session records plain reads and writes as exact sums and only a
  share of them one by one (decision #86). To change that, add for
  example `-sample-never=port=9090` (a metrics port) or
  `-sample=net=25%,file=1%` after HOST
  ([sampling.md](../sampling.md)).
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
  added app1 project edge (/home/you/.iormesh/servers.yaml)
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
- For Java stacks, add `-java` before HOST now
  ([chapter 8](08-java-query.md)); a project is registered once
  per host, and `add` refuses it again
  (`registry: already registered: project "shop" on app1`).

Choose the project's name with care: it names the service in the
mesh ([chapter 6](06-collect-build.md#name-your-services)). One
project per service, `-project orders`, `-project billing`, reads
best.

**If not:** a flag in the wrong place is refused with the
synopsis of `add` (exit 2), for example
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
# Verified dist/iormesh-linux-amd64: iormesh-linux-amd64 0.5.0 against the pinned key, sha256 1edb2d87….
# The build is for iormesh-linux-amd64 (-arch).
#
# On the controller (sudo on app1 must need no password):
# create /opt/iormesh with bin/ and etc/, and staging/, the SSH user's 0700
ssh app1 'sudo mkdir -p -m 0755 /opt/iormesh /opt/iormesh/bin /opt/iormesh/etc && sudo install -d -o "$(id -u)" -g root -m 0700 /opt/iormesh/staging'
scp dist/iormesh-linux-amd64 dist/iormesh-linux-amd64.minisig app1:/opt/iormesh/staging/
#
# On app1, as the SSH user, not in a root shell:
printf '%s\n' 'untrusted comment: minisign public key: …' … > /opt/iormesh/staging/minisign.pub
# check that bin/ and etc/ are root's alone
…
# move the tracer into place at /opt/iormesh/bin/iormesh
sudo mv -f -T /opt/iormesh/bin/.iormesh.new /opt/iormesh/bin/iormesh
# the installed tracer re-verifies the build against its root-owned key and checks the layout (same bytes: a no-op)
sudo -n /opt/iormesh/bin/iormesh upgrade /opt/iormesh/staging/iormesh-linux-amd64
# sudo runs the installed tracer without a password
sudo -n /opt/iormesh/bin/iormesh status
```

The cut part installs the key and then the tracer, each through a
temporary name and a SHA-256 check against the laptop's. Nothing is
installed outside `/opt/iormesh` (decision #79).

These are the whole install. You can run them by hand instead of
`-apply`: the controller lines from the directory you ran bootstrap
in, the rest on the host as `ops`, not in a root shell (`sudo -i`).
There the `upgrade` step refuses the staged build (`unsafe file: …
is owned by uid 1000, not by the caller`).

### Run them over SSH

```sh
iormeshctl bootstrap -apply app2        # or several: app1 app2 app3
```

Several hosts are bootstrapped at once, and one that fails does not
keep the others from going on. It reads the arch from the host. Run on Rocky 9.9 (task 4k4; the
host `iom2`; the steps for files outside `/opt/iormesh` that version
still had are left out, the line before the status is today's
wording, and today the key goes first and the tracer last):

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
`/opt/iormesh/bin/iormesh`, the last file installed, is in place a
rerun starts over. After that `deploy` goes on: its own `upgrade`
reports what is still wrong.

### Another directory on a host

Everything iormesh has on a host is in its **home**, `/opt/iormesh`:
the tracer, its key, the agent jar, the traces, the agents' spool,
root's setting, a lock and the staged files. Where that partition is
too small or not yours to use, name another directory **before** HOST
when you first add the host:

```sh
iormeshctl add -project billing -listen-port 8443 -home /home/ops/iormesh app2 -duration 8h
iormeshctl bootstrap -apply app2
```

`list` shows it, and every later command reads it from the registry
(`home:`). Run for this guide (scratch registry, 2026-12-17):

```text
$ iormeshctl list
KIND  TARGET  PROJECT  TRACES                         FLAGS         NOTE
host  app1    shop     pattern java -jar */shop.jar*  -duration 8h  -
host  app2    billing  listen-port 8443               -duration 8h  home /home/ops/iormesh
```

- The path is absolute, of `[A-Za-z0-9._/-]`, and no system
  directory. It may lie in a home directory.
- On the host, run the tracer by its path, `sudo
  /home/ops/iormesh/bin/iormesh status`: it knows the home it is
  installed in. (`IORMESH_HOME` says it too, but sudo drops it:
  `sudo env IORMESH_HOME=DIR DIR/bin/iormesh …`.)
- With the Java agent, keep `/opt/iormesh`: home directories are
  closed to the JVMs of other users
  ([chapter 8](08-java-query.md#turn-on-the-java-agent)).
- Under SELinux, bootstrap and deploy label the tracer `bin_t`, or
  systemd could not run it ([run on Rocky
  9.9](../testing/el9/one-home.md)). A `restorecon` on the directory
  undoes it until the next upgrade.
- Under the SSH user's own directory, root's files are safe from
  other users, not from the SSH user, who has all of sudo anyway
  ([sudoers](../security/sudoers.md#another-home)).
- One host, one home. If a host has two all the same, know that
  `uninstall` (and so `iormeshctl rm`) stops **every** iormesh
  unit on the host, also those of the other home; it removes files
  only in its own.
- To move a host that is already installed, `iormeshctl rm HOST`
  first (it collects, then uninstalls), then `add -home DIR` and
  bootstrap again. `add` refuses another home for a registered host.

**If not:**

| You see | Do |
|---|---|
| `registry: host not registered: app9 (iormeshctl add it first)` | `add` the host, or check the spelling against `list` |
| `pinned key: open …/minisign.pub: no such file or directory` | make or copy the key ([chapter 3](03-release.md)) |
| `local build, nothing pushed: … signature verification failed: …` | sign the `-dist` directory again with the pinned key's secret half ([chapter 3](03-release.md)) |
| `sudo -n failed (…): iormesh needs the SSH user to have sudo without a password …` | the host owner grants it; iormesh changes no sudoers file |
| `/opt/iormesh/bin/iormesh already exists: …` | the host is bootstrapped: go on with `deploy` |
| `upgrade: unsafe file: … is owned by uid 1000, not by the caller` | the printed steps ran in a root shell: run them as `ops` |
| `transport: control socket path under … would be N bytes, over the 104 a unix socket allows` | your home path is too long for ssh's control socket: point `IORMESH_HOME` or `XDG_CACHE_HOME` at a shorter directory |

The rest are in [troubleshooting.md](../troubleshooting.md#bootstrap).

Reference: [decisions.md](../decisions.md) #1 (how the install is
checked), #78 (no sudoers file) and #79 (one directory),
[security.md](../security.md) (what the tracer does under sudo).

---

← [3. Get and sign a release](03-release.md) · [Contents](README.md) · Next: [5. Deploy and check status](05-deploy-status.md) →
