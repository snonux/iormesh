# Troubleshooting

Common failures of a host deployment and what to do about them,
keyed by the text the tools print. The messages are quoted from
the error strings in `internal/ctl`, `internal/cli` and the
packages they call; `…` stands for the part that varies (a host,
a path, a number). Pods have their own table in
[kubernetes.md](kubernetes.md#troubleshooting). The first run is
walked through in [the guide](guide/README.md), whose
[12. When things go wrong](guide/12-troubleshooting.md) is the
order to look in and the short fix for each symptom that path
meets; this page is the depth behind it.

The messages come from the source, not from a failing run on real
hosts; a few (`host not registered`, `pinned key`, the `add` usage
refusals, `nothing listens on TCP port`, the `build`, `show` and
`open` "nothing yet" answers, the `prune` and window refusals)
were reproduced locally. A message that reads differently in your
version: grep for its fixed part.

## Reading an error

- `iormeshctl` prints `iormeshctl: <error>` — for a wrong flag
  or argument `iormeshctl: usage: <error>`, the usage text and
  exit 2; deploy, collect
  and ensure name the host first
  (`iormeshctl: app1: <error>`) and then try the next host, and
  the command exits 1 at the end (`deploy failed on 1 of 2
  hosts: app1`).
- `iormeshctl status` reports a host it could not ask in that
  host's rows instead: `STATE error`, the reason in the `NOTE`
  column. It still asks the other hosts and ends with
  `status failed on N of M targets`.
- A remote command that failed reads
  `ssh <host> <command>: exit status N: <its stderr>`. The part
  after `exit status N:` is what ssh, sudo or the tracer said —
  that is the part to look up below.
- The tracer prints `iormesh: <error>`. A session `deploy`
  started runs as the systemd unit `iormesh-<project>.service`;
  its log is on the host:
  `sudo journalctl -u iormesh-<project>.service`, or without sudo
  as a member of `wheel`, `adm` or `systemd-journal`.
- `iormeshctl status` shows each session's state and end reason
  without changing anything, and in its NOTE column whether an
  ended or dead session was stopped by the operator, which
  `iormeshctl ensure` leaves stopped ([Tracing for
  days](architecture.md#tracing-for-days)); `iormeshctl show
  health` shows what a build saw (loss, session ends, clock
  bounds).

## SSH, rsync and the registry

| Message contains | Meaning and fix |
|---|---|
| `Host key verification failed.` | The host's key is not in `~/.ssh/known_hosts`, or it changed. iormeshctl runs ssh with `StrictHostKeyChecking=yes` and never trusts on first use: log in once by hand, compare the fingerprint out of band, accept it. |
| `Permission denied (publickey…)` | ssh runs with `BatchMode=yes`: no password or passphrase prompt. Load the key into your agent (`ssh-add`) and check `ssh <host> true` works without a prompt. |
| `(gave up on the host after 1h0m0s)` | A command on that host hung past the per-host hour; the other hosts were still handled. Look for a stuck sudo or a dead mount on the host. |
| `controller rsync 2.6.9 (/usr/bin/rsync) is too old: collect needs rsync 3.2.4 or newer, first in PATH, for --fsync` | `collect`, `refresh`, `ensure` and `rm` ask the rsync first in `PATH` on the controller for its version before their first fetch. `collect`, `refresh` and `ensure`: no host was contacted, and registered pod entries were not handled either, though they need no rsync. `rm`: after the probe, nothing stopped, and only when there is something to fetch (a live session or a `ready/` folder). macOS ships 2.6.9 or openrsync. Install a current one and put it first in `PATH`: [guide ch. 2](guide/02-prerequisites.md). Up to 0.2.0 the same cause showed once per host, as rsync's `unrecognized option` or `unknown option` naming `--fsync`. |
| `controller rsync: cannot read a version from "…"` or `controller rsync: no rsync in PATH` | The same check could not tell the version: the quoted text is the first line `rsync --version` printed. Check `command -v rsync` and `rsync --version` by hand; it must be rsync 3.2.4 or newer ([guide ch. 2](guide/02-prerequisites.md)). |
| `controller rsync: <path> --version failed: exit status N` (or `context deadline exceeded`) | The same check ran the rsync first in `PATH` and it exited non-zero, or did not answer within 10 s. Run `rsync --version` by hand; a wrapper script or a broken install is the usual cause. |
| `rsync not found on the server, deploy and collect need it` | `sudo dnf install -y rsync` on the host. |
| `systemd-run not found on the server` | The host has no systemd; iormesh needs it for its sessions. |
| `registry: host not registered: … (iormeshctl add it first)` | `bootstrap`, `deploy`, `collect` and `status` act only on registered hosts. `iormeshctl add` it, or check the spelling against `iormeshctl list`. |
| `registry: file or directory not private to its owner: … has mode … (no … bits allowed)` | The registry or its directory is writable by others, or owned by another user: `chmod go-w` it. iormeshctl refuses rather than repairs it, since the registry decides where your key goes. |
| `iormeshctl: usage: -pattern after HOST: iormeshctl flags go before HOST, and the registry entry sets the tracer's` | `add -project … -pattern … HOST [TRACER-FLAG...]`: `-project`, `-pattern`, `-listen-port` and `-registry` belong before HOST. |
| `trace store: … has mode …, writable by others (chmod go-w)` | The local store (`~/.iormesh/store`) must be yours alone. |

## Bootstrap

| Message contains | Meaning and fix |
|---|---|
| `sudo -n failed (…): iormesh needs the SSH user to have sudo without a password and changes no sudoers file itself; …` | `ops` needs a password for sudo, and ssh runs without a terminal to type it in. The host's administrator allows `ops` sudo without one; iormesh assumes it and never writes a sudoers file (decision #78). Check with `ssh HOST sudo -n true`. |
| `/opt/iormesh/bin/iormesh already exists: the host is bootstrapped, iormeshctl deploy upgrades it` | The tracer is the last file bootstrap installs. Deploy instead; to start over, `iormeshctl rm HOST` (it uninstalls) and add the host again. |
| a step fails at `check that bin/ and etc/ are root's alone` | The home's `bin/` or `etc/` was there already and is another user's, writable by others or a symlink. Fix its owner and mode, or name another directory (`add -home`, decision #79). |
| `-arch …: the host is …` | `-apply` reads the arch from the host; drop the flag or fix it. |
| `flag provided but not defined: -user` | Up to 0.5.0 `-user` named the user of a sudoers rule. There is no rule any more (decision #78): drop the flag. |
| `pinned key: open …: no such file or directory` | No pinned key at `~/.iormesh/minisign.pub` (or at `-key`). Make or copy it ([build.md](build/signing-releases.md#signing)). |
| a printed step fails with `upgrade: unsafe file: …/staging/iormesh-linux-… is owned by uid N, not by the caller` | The steps ran in a root shell (`sudo -i`, `su -`), so sudo was called by root while the staged build belongs to the SSH user. Run them as the SSH user; the steps before it are safe to repeat. |
| `transport: control socket path under … would be N bytes, over the 104 a unix socket allows` | Not bootstrap's own: every ssh iormeshctl runs shares a control socket in `~/.iormesh/ssh` (`$IORMESH_HOME/ssh`) or, where that path is too long for a unix socket, in `$XDG_CACHE_HOME/iormesh/ssh` (default `~/.cache`). Both are too long: point one of the two variables at a shorter directory. |
| a printed step fails with `install layout: …` | The tracer's own `upgrade` check refused the layout: `/opt` or `/opt/iormesh` is not root's or is writable by others. Fix the ownership; nothing after that step ran. |

With `-apply`, a failed step ends in `…; stopped here, nothing
undone`. Until the tracer, the last file, is in place a rerun starts
over; after that, `iormeshctl deploy` goes on.

## One directory: IORMESH_HOME

Everything of the tracer is in `/opt/iormesh`, everything of
iormeshctl in `~/.iormesh` (decision #79; up to 0.5.0 they used
other places as well).

| Message contains | Meaning and fix |
|---|---|
| `the controller's files are still where releases up to 0.5.0 kept them; move them, then run the command again: …` | Files are missing in `~/.iormesh` (or `$IORMESH_HOME`) that are still in `~/.config/iormesh` or `~/.local/share/iormesh`. Stop an `ensure` timer, then run the `mkdir` and `mv` commands printed; iormeshctl moves nothing itself. |
| `flag -spool /run/iormesh/spool/…: the spools moved (decision #79): use -spool …` | The registry entry names the old spool. Put the printed value into its `flags:` in `servers.yaml`. A JVM whose `-javaagent` option (a `JAVA_TOOL_OPTIONS` drop-in) says `spool=/run/iormesh/spool/…` needs the new path there too, and a restart; until then it runs without the agent. |
| `home "…": is a system directory; …`, `want an absolute path of …` | `add -home` and `IORMESH_HOME` take a directory of iormesh's own, e.g. `/srv/iormesh`. |
| `registry: … has its home in …` | `add -home` named another home than the host has. To move it, `iormeshctl rm HOST`, then `add -home` and `bootstrap`. |
| `IORMESH_HOME is …, but … is the tracer installed in …` | Through sudo an installed tracer works only on its own home. Run the one the message names. |
| `label … bin_t, without which SELinux keeps systemd from running it: …` | The host's home is not `/opt/iormesh` and SELinux is on; `upgrade` could not label the tracer. Run the `chcon` it prints as root, then deploy again. If a `restorecon` keeps undoing it, name the path in the policy: `semanage fcontext -a -t bin_t 'DIR/bin/iormesh'`. |
| `the JVM's user cannot reach the agent's files: uid N is shut out by … (mode 0700)` | The host's home lies in a directory the JVM's user may not enter, so it could not load the jar or write its ring. Set the host's home to `/opt/iormesh` (`rm`, `add` without `-home`, `bootstrap`), or trace without `-spool` and `-agent`. iormesh does not change that directory's mode. |
| `warning: a JVM of another user gets no Java stacks: …` | The same, said at `start` before any JVM is known. |
| `iormesh: left …: it holds files that are not iormesh's` | `uninstall` removes only what iormesh made. Look at the rest and delete it yourself. |
| `iormesh: left …: something is mounted there` | A volume or bind mount of yours. `uninstall` empties the home and the directories directly in it of iormesh's files, and does not look into mounts further below. Unmount it, then remove the directory. |

## Signatures and pinned keys

| Message contains | Meaning and fix |
|---|---|
| `local build, nothing pushed: signature verification failed: signed by key …, the pinned key is …` | The `-dist` directory was signed with another key than the pinned one. Re-sign with your key (`iormeshctl sign`, or `mage sign` for `dist/`), or pin the right public key. Nothing left the laptop. |
| `signature verification failed: the file does not match its signature` | The file changed after signing (a rebuild, or a new release unpacked over a signed one). Sign again. |
| `signature verification failed: … was signed as …` | A file renamed into place, e.g. one arch's tracer as another's. Use the file as built. |
| `artifact is not stamped with the version being signed: … rebuild it` (from `mage sign` or `iormeshctl sign`) | A tracer, controller or jar is from another version than the one signed. For `dist/`, rebuild it from the current commit, then sign; for an unpacked release, pass its version with `iormeshctl sign -version`. |
| `upgrade of iormesh-linux-… refused, nothing started: …` | The host's tracer refused the staged build; the reason follows (the rest of this table and the next). The host keeps what it ran. |
| `upgrade: refusing to downgrade from … to … (root may pass -allow-downgrade)` | `dist/` is older than the installed tracer. Build and sign the current version. |
| `upgrade: … is installed with other bytes; through sudo a new build must carry a new version` | A rebuild at the same version. Bump `internal/version.Version` for a release ([build.md](build/signing-releases.md#signing)), or reinstall as root on a test host. |
| `upgrade: iormesh-agent.jar … does not match the installed tracer …; upgrade the tracer first` | The jar in `dist/` is from another version than the tracer. Sign one release's jar and tracer together (`iormeshctl sign`), or run `mage agentBuild` and `mage sign` with the tracer build. |

## Deploy and sudo

| Message contains | Meaning and fix |
|---|---|
| `/opt/iormesh/bin/iormesh is not installed: deploy only upgrades an installed tracer` | The host was never bootstrapped (or `rm` uninstalled it — `rm -project` of the host's last project does too): run `iormeshctl bootstrap` first. |
| `sudo: a password is required` | The SSH user deploy logs in as has no sudo without a password on the host. Its administrator allows it; iormesh changes no sudoers file (decision #78). |
| `… is not allowed through sudo (only run, start, stop, status, upgrade and uninstall are)` | Only the lifecycle subcommands run through sudo; run others as root directly. |
| `flag …: not allowed through sudo` / `flag -… …: a deployed session may only use …` | A tracer flag a confined session may not use (`-out`, `-cpuprofile`, `-ready`), or `-trace-dir`, `-spool` or `-agent` off its pinned path. `add` refuses these up front (`iormeshctl: usage: flag -cpuprofile: …`); at deploy they come from a hand-edited or older registry. Drop them from the project's `flags:` in the registry and deploy again (changed flags restart the session), or remove the project (`iormeshctl rm -project P HOST`) and add it again without them — when it is the host's last project, rm uninstalls the host and it needs bootstrap again. |
| `the old session is stopped, the new one's start failed: …` | Deploy stopped a running session to restart it and the new start failed. If the rest reads `… has not attached after 2m0s; it keeps running`, the host needed over seven minutes: `iormeshctl status` shows it `starting`, and `running` once it attached; with several virtual machines on one busy machine, `deploy -at-once 1` starts them one by one. Otherwise the project has no session now: fix the cause and deploy again; `ensure` will not restart it. |
| `project … already running this build with these flags, left alone (-restart restarts it)` | Not an error: re-deploying the same build changes nothing. |
| `<host>: host_id <machine-id>-<16 hex digits> assigned: machine-id shared with <host>, hostname …` (`deploy`, `ensure`) | Not an error: machines cloned from one image share `/etc/machine-id`, and each clone with a hostname of its own gets a `host_id` of its own, recorded in its registry entry and passed to its tracer as `-host-id` (decision #77). Nothing to fix; their segments build together. |
| `iormeshctl: <host> and <host> are one machine under two names (machine-id …, hostname …): iormeshctl rm the second name`, then `registered hosts have no host identity of their own (N listed above) and iormeshctl build would reject their segments; nothing started, registry unchanged` (`deploy`) | Before it starts anything, `deploy` reads `/etc/machine-id` and the hostname of every registered host (unprivileged, also of hosts the command does not name). Two registry names answering the same id and the same hostname are one machine: the build would reject the segments of both ([Damaged segments](#damaged-segments)). Nothing was started or upgraded, on any host. `iormeshctl rm` the second name, then run the command again. Should they really be two machines cloned without renaming, give one another hostname. A registered host with an id of its own is not held back by two others. |
| `iormeshctl: <host>: its recorded host_id … is not what its machine-id … and hostname … give (…)`, then the same `no host identity of their own` line | The clone was renamed, reinstalled, or its machine-id regenerated since its `host_id` was recorded; the identity is never changed silently, because a build pinned it. Restore the hostname and run the command again. Or delete the `host_id:` line from the host's entry in `servers.yaml` and run it again: a new id is assigned, and the host's old segments are those of the `host_id … / …, but <host> is pinned` row under [Damaged segments](#damaged-segments). |
| `… share machine-id … under hostnames of their own, but it is not machine-id(5)'s 32 lowercase hex digits, so no host_id is derived` | The clones' shared id is not of the systemd form, so no identity is made from it. Give each machine its own id (on el9: `sudo rm /etc/machine-id && sudo systemd-machine-id-setup`, then reboot), then run the command again. |
| one of the lines above, `<host>: project …: no host identity of its own (above), not restarted, only collected`, then `… no session restarted on <host> <host>, their segments still collected` (`ensure`, exit 1) | `ensure` makes the same reads but skips only the hosts concerned: their sessions are not restarted (a new one would only write more segments the build rejects), their segments are still collected, and every other host is ensured as before, clones with their ids included. The run exits 1 until the cause is fixed as in the rows above; a session of such a host that ended stays ended until then (`deploy` refuses it too). |
| `iormeshctl: <host>: machine-id and hostname not read, not compared: …` | Not an error by itself: a registered host the command does not work on could not be asked (unreachable, a file missing, or an empty machine-id), so it was left out of the comparison and the command went on. A clone whose twin is not read, and that has no recorded `host_id` yet, is started under the plain machine-id; once both are read it gets its own id, and its earlier segments are those of the pinned rows under [Damaged segments](#damaged-segments). |
| `-host-id … is not this host's: its machine-id … and hostname … give …` (from the tracer, at a start) | The recorded `host_id` reached a host whose machine-id or hostname changed and that `deploy` could not read first. Fix it as in the recorded-`host_id` row above. |

## A session that does not start

| Message contains | Meaning and fix |
|---|---|
| `target spec: nothing listens on TCP port …` | A `-listen-port` session needs a listener at start. Start the server first, then deploy again. A restart of the server later in the session is followed ([next section](#a-port-session-after-a-restart)). |
| `target spec: only the service manager holds the listener (pid […]) on TCP port … (socket activation; the service is not running)` | systemd holds the socket of an idle socket-activated service and the session runs with `-listen-grace 0`, or the listener could not be pinned (a user manager whose cgroup is unreadable; the second error says so). systemd itself is never traced: it would follow every service it spawns (decision #23, [trace-scope.md](trace-scope.md)). With a grace (the default 2m) the session waits for the service instead; otherwise start the service (`systemctl start`, or a connection to the port), then deploy again. |
| `iormesh: port …: no socket-activated service started within …` (stderr, the session ends `targets_exited`) | The session started on a port only systemd held and no service holding that socket appeared within `-listen-grace`. Wake the service (one request) while the session waits, raise `-listen-grace`, or enroll it by `-pattern`. |
| `iormesh: port …: pid … holds it but is not the socket-activated service …` (stderr) | A process holds systemd's listener but does not run in a `.service` unit of that manager (a login shell, another manager's unit): it is not traced. The session keeps waiting for the real service. |
| `target spec: no visible process owns the listener on TCP port …` | The listener's owner is not visible in the tracer's `/proc` (another PID namespace, e.g. a container on the host network), or it exited between the reads. Trace it where it runs ([kubernetes.md](kubernetes.md)), or deploy again. |
| `usage: -listen-grace …: want 0 to 168h0m0s` | `-listen-grace` takes a duration up to 7 days; 0 ends the session as soon as the port's owners are gone. |
| `iormesh-….service exited before the tracer attached; see journalctl -u iormesh-….service` | The run failed before it attached. The unit's journal since the start is appended to the error when it can be read (at most 20 lines and 1536 bytes, the newest kept: the cause is logged last, e.g. `nothing listens on TCP port …`); `iormeshctl deploy` and `ensure` print it too, one indented line per journal line under the error, each escaped on its own (task dm4). |
| `iormesh-….service ended at once (…)` | The run attached and ended immediately; the reason is in parentheses (`disk_limit`: the disk is already over the limit, see below). |
| `iormesh-….service has not attached after …; it keeps running` | Attaching is slow (many processes, a large `-agent` load). Check `iormeshctl status` again shortly. |
| `iormesh-….service is already …; stop it first (flags change by stop and start)` | A standalone `iormesh start` over a live session of the same project. `sudo iormesh stop -project P` first. |
| `SELinux is enforcing and … is labelled …: systemd may not exec a binary outside a bin_t or usr_t path` | A standalone `start` of a binary under `/root` or a home directory. Install it under `/usr/local/bin` or `/opt` and `restorecon` it. Deployed tracers live in `/opt/iormesh/bin` and are not affected; in another home, `upgrade` labels the binary `bin_t` (see [One directory](#one-directory-iormesh_home)). |

## A port session after a restart

A `-listen-port` session follows the port when its owners exit
and a new process takes it (decision #23,
[trace-scope.md](trace-scope.md)). The tracer prints these on its
log (`journalctl -u iormesh-<project>.service`):

| Message contains | Meaning and fix |
|---|---|
| `iormesh: port …: following new owner pid …` | Not an error: the restarted server was recognised and is traced from now on; it shows as a new process in the build. The line comes once its open connections were looked for; `…, but connections it had open may be missing` comes after a failed look, whose error comes first, or at once when an error at its take-on ends the session: then nothing was looked for, and that error comes after it (decisions.md #54). |
| `iormesh: port …: no new owner within …` | Nothing of the same program took the port within `-listen-grace` (2m by default): the session ends `targets_exited`, which `ensure` restarts — and that start fails with `nothing listens on TCP port …` until the server is back. For a slow restart give the registry entry a longer `-listen-grace` (`rm -project P HOST`, `add` again, `deploy`). |
| `iormesh: port …: pid … holds it but is not the traced program (executable, uid or cgroup differs); not following` | Another program, user or cgroup holds the port now, or an upgraded executable runs in another cgroup; it is left alone and named once. Across a container restart only the exact executable path is followed ([kubernetes.md](kubernetes.md)). If it is the program you want, `deploy -restart` traces it from a fresh start. |
| `iormesh: port …: the owner's executable was unreadable at start; not following the port` | The session could not record what its owner runs, so it cannot recognise a restart and ends with the owners. |
| `iormesh: port …: not following its new owners: this kernel's BTF has no exact process start, …` | The kernel's BTF lacks the fields of a process's exact start (`task_struct.group_leader`, `start_boottime`), so the kernel could not tell a new owner from a later process of its pid (decisions.md #51); the session takes no running process on and ends with its owners. `-pid` targets are traced as before. The BTF of Rocky 9.9's 5.14.0-741.22.1.el9_9 kernel has the fields. The same holds for local peers (`not following local peers: this kernel's BTF has no exact process start`). |

## BPF load and the el9 kernel

Rocky 9.9's 5.14.0-…el9_9 kernel runs the tracer, the root BPF
suites and the integration suite (milestones.md M4, task nf4;
[testing.md](testing/m4-acceptance/root-suites.md#root-suites-on-rocky-99-task-nf4-2026-11-21)).
The kernel version floors quoted for upstream kernels (6.2 for
the clock bound, 6.10 for the Java uprobes) do not describe el9,
which has backported what they name. A load failure on el9 is a
defect to report, not an expected gap (milestones.md M4).

| Message contains | Meaning and fix |
|---|---|
| `iormesh needs Linux … or later on … (BPF compare-and-exchange, decision #50); this kernel is …` | The kernel is older than iormesh's floor (decisions.md #50: 5.12 on x86_64), or, on arm64, its JIT refused a compare-and-exchange probe (upstream has it from 5.18), so nothing was loaded. Run the tracer on a newer kernel; el9's 5.14 on x86_64 is one. |
| `iormesh needs a high-resolution clocksource (decision #51); this host's is …` | The kernel's clock ticks in jiffies (`/sys/devices/system/clocksource/clocksource0/current_clocksource`), which cannot tell a process taken on from a later one of its pid (decisions.md #51). Use the hardware's clocksource (`tsc`, `kvm-clock`, `hpet`, `arch_sys_counter`): `cat …/available_clocksource`, and see the kernel log for why it switched. |
| `load BPF object: …; BPF load refused; SELinux is enforcing and this process runs as …` | The tracer runs in a confined SELinux domain (`container_t` in a pod). See [kubernetes.md](kubernetes.md#selinux) and [security.md](security.md); the denial (`avc … tclass=bpf`) is in the raw `audit.log`, not always in `ausearch -m avc`. |
| `BPF load refused; active LSMs that can refuse BPF: …` | AppArmor, a BPF LSM program or kernel lockdown refused the load. Check `/sys/kernel/security/lsm` and the LSM's policy. |
| `BPF load refused; no LSM is confining it, check the capabilities (CAP_BPF and CAP_PERFMON, or CAP_SYS_ADMIN)` | The tracer did not run as root (or lacks the capabilities). Through sudo it does; a standalone run needs `sudo`. libbpf's own `RLIMIT_MEMLOCK` hint does not apply on 5.11+ and el9 kernels. |
| `load BPF object:` after libbpf's `BPF program load failed` and a verifier log | The verifier rejected a program. On el9 that is a defect: report it with the verifier log, `uname -r` and the tracer version (the last ones were tasks gf4 and hf4, [testing.md](testing/m4-acceptance/first-runs.md#run-on-rocky-99-2026-11-21)). |
| the load fails without `/sys/kernel/btf/vmlinux` | The kernel has no BTF, which CO-RE needs. Every Rocky 9 kernel has it; a custom kernel needs `CONFIG_DEBUG_INFO_BTF=y`. |

A tracepoint missing on a host's kernel is skipped at runtime,
not a failure ([build.md](build.md)).

## Java agent

The tracer prints these on its log (`journalctl -u
iormesh-<project>.service`) and traces the process on without
Java attribution (decision #2, [java-attach.md](java-attach.md)).
A JVM running at start is tried once; one that starts later in
the session — a later `-pattern` match, a traced process that
execs `java`, a restarted `-listen-port` owner — is tried every
250 ms for up to 30 s from its exec (late attach,
[java-attach.md](java-attach/live-attach.md#live-attach)) and named once.

| Message contains | Meaning and fix |
|---|---|
| `no Java attribution for pid …: … dynamic agent loading is disabled in the target JVM (start it with -XX:+EnableDynamicAgentLoading, or use -javaagent)` | The JVM was started with `-XX:-EnableDynamicAgentLoading`. Start it with `-javaagent:/opt/iormesh/lib/iormesh-agent.jar=spool=/opt/iormesh/spool/<project>` instead ([java-attach.md](java-attach/deploy.md#on-hosts-iormeshctl-deploys-to)). |
| `the JVM runs with -XX:+DisableAttachMechanism` | No live attach possible: use `-javaagent`. |
| `the JVM is still starting` | The JVM did not finish its start within the attach's time limit, on a very slow host: use `-javaagent`. |
| `the JVM has no SIGQUIT handler (still starting, or -Xrs)` | Started with `-Xrs`, or attached too early: use `-javaagent`. |
| `the JVM is in another PID namespace than the tracer` | A containerised JVM seen from the host. Trace it from inside the pod ([kubernetes.md](kubernetes.md)). |
| `pid … is not a JVM, no agent loaded` | The target is not a HotSpot JVM: nothing to attach; its syscalls are traced as usual. |
| `no Java attribution for pid …: … (start it with -javaagent instead)` | The agent could not be staged in the JVM's `/tmp` (owned by another user, or not sticky). Use `-javaagent`. |
| `no Java attribution for pid …: its JVM did not accept the agent within 30s (…)` | A late JVM did not get its SIGQUIT handler ready in time (a very slow start, or `-Xrs`). Use `-javaagent`. |
| `no Java attribution for pid …: it exited before its JVM accepted the agent` | A short-lived JVM; nothing to fix. |
| `pid …: its JVM exited while the agent was loading (its events from before the exit may still carry Java attribution)` | The JVM ended while the load ran (the attach socket closed without a reply, and the process is gone). Nothing to fix; events it sent earlier keep their attribution. |
| `64 processes wait for the agent already; pid … gets no agent, nor does any other process exec'd before one of them is done (start them with -javaagent)` | An exec storm filled the late-attach queue. The processes exec'd until a slot frees get no agent; later ones are tried again. Start such JVMs with `-javaagent`. |
| `agent loaded into pid …; its I/O before now stays unattributed` | Not an error: live attach never sees what happened before it — for a late JVM, its start-up, up to 30 s after its exec. An accepted limit iormesh does not close for you: give a JVM whose start matters `-javaagent`, e.g. a systemd drop-in setting `JAVA_TOOL_OPTIONS` that you add to the app's unit ([java-attach.md](java-attach/deploy.md#a-late-jvms-start-up)). |
| `iormesh-agent: disabled: …` (the JVM's own stderr, e.g. its unit's journal) | A JVM started with `-javaagent` found no usable spool — typically no session of the project has run since boot, so `/opt/iormesh/spool/<project>` does not exist yet, or a hardened unit cannot write it. It runs on without the agent; the next session's `-agent` loads it live. See [java-attach.md](java-attach/deploy.md#a-late-jvms-start-up). |
| `agent loaded into pid …, but it wrote no ring …: either the JVM had the agent already, with another spool, whose ring is looked for among its mappings, or no Java attribution (its reason, iormesh-agent: …, is on the JVM's stderr)` | Either another session (or a `-javaagent` with another `spool=`) loaded the agent first: then `java agent of pid … joined` follows once its ring is found ([java-attach/sessions.md](java-attach/sessions.md#another-sessions-ring)). Or the agent loaded but did not start (an unsupported JDK, an unwritable spool): the JVM's own stderr says why. |
| `java ring, pid … (tried again at each poll): … another session reads the ring` | Another session reads this JVM's ring: this one waits, without Java attribution, until that session ends or, if it only follows the JVM, hands it over within a tick (decision #58). |
| `java ring of pid … handed over to the session that traces it as a target (decision #58)` | Not an error: this session only follows the JVM, and another session targets it, so that one reads the ring. This session's later events of the JVM are unattributed, counted as `handed over N` in its summary. |
| `java ring of pid … read again: no other session targets it` | Not an error: the session that targeted the JVM is gone; this one reads its ring again, after the agent's resync. |
| `java rings of followed processes kept for now: … (decision #58)` | The session cannot see the other sessions' maps (#55's reasons), so it keeps reading its followed JVMs' rings; a session that targets one of them waits. Said once, and once when it works again. |
| `java ring of pid … not looked for: 1024 processes wait for a lookup already (named once)` | A burst of adoptions: that process's ring is looked for only in the session's own spool. |
| `skipped agent ring of pid …: …` | A ring the process maps failed a check (another owner, a header naming another pid, two rings mapped): not read. A JVM in another PID namespace is not looked up and not named. |
| `agent loaded into pid …, but its ring could not be verified: the JVM is in another mount namespace …` | An `iormesh attach` into a containerised JVM; the line names the ways that work ([java-attach.md](java-attach.md)). |
| `warning: time namespace monotonic offset … is not converted` or `… boottime offset … is no multiple of 10 ms` at the session's start; or, with no message, a JVM's events without `java` (summary: `unbracketed`) or with another call's stack, or its first HTTP and DNS records left out as `before the session` | The tracer, or the JVM (which the session does not look at), runs in a time namespace (`unshare -T`, a restored checkpoint) whose clocks iormesh does not convert: a monotonic offset breaks the Java join, a boottime offset of a fraction of 10 ms the matching of a process with its exit and exec records. A whole-tick boottime offset alone is handled. Kept limits (decision #68): run the tracer and the JVM in the host's time namespace, or in one without a monotonic offset. |

## Ensure and stopped sessions

`iormeshctl ensure` prints one line per project,
`<host>: project <p>: <what it did>` (for a pod,
`<ref> pod <name>: project <p>: …`)
([architecture.md](architecture.md#tracing-for-days) has the
rules). The lines that leave a session down:

| Line ends in | Meaning and fix |
|---|---|
| `stopped by the operator, left stopped` | Someone ran `iormesh stop` on the host (the `status` NOTE reads `stopped by operator: ensure leaves it`). Intended: ensure never undoes a stop. `iormeshctl deploy` starts it again. |
| `ended (stop) on a tracer that cannot tell an operator stop from a reboot's, left stopped (deploy upgrades it)` | The host runs a tracer from before `operator_stop` (`status` NOTE: `stop origin unknown (tracer predates operator_stop): ensure leaves it`). `deploy` upgrades and starts it; from then on a reboot's end is restarted. |
| `no session here: deploy starts it, ensure only restarts` | The project is registered but was never deployed on the host. Run `deploy`. |
| `running outside its unit, left alone` | A run outside the systemd unit (an `iormesh run` by hand) holds the project. Stop it on the host if the unit should run instead. |
| `…, restart failed` | The start failed; the error printed for the host names the cause, with the unit's journal tail ([above](#a-session-that-does-not-start)). |
| `ended (disk_limit): collecting first` | Not an error: the restart waits for the collect ([next section](#disk-limit)). |
| `ERROR: ended (disk_limit): collect failed, not restarted` | A `disk_limit` end whose collect failed; the collect's error follows. |
| `no readable status after the collect, not restarted` / `status after collect, disk_limit ends not restarted: …` | The status read after the collect failed; run `ensure` again. |
| `tracer container "…" terminated (…, exit code 0), stopped on purpose, left stopped` | A pod's debug tracer was ended with a signal; its collect is skipped (`collect skipped: …`). `deploy` starts the next tracer, which serves what it published. |
| `…: a running debug tracer cannot be restarted, restart the pod for a new session` | A pod's debug session ended after its `-duration` or at its disk cap and lingers; restart the pod, then `deploy`. |
| `no tracer container: deploy starts it, ensure only restarts` | A pod never deployed, or restarted since. Run `deploy`. |
| `…, restart failed` for a pod, with `debug tracer "iormesh-8" ended and the pod has had 8, the most deploy starts in one pod` | Each ensure tick restarted a debug tracer that died again (a crash right after its start, an app container in a restart loop), using up the pod's 8 ephemeral containers, which are never removed. Read `kubectl logs <pod> --container=iormesh-8`, fix the cause, then restart the pod (or move it to sidecar mode). |
| `pod terminating, nothing restarted (deploy starts a tracer in its replacement)` | A `pod:` entry's pod is being deleted. Once its replacement runs, `deploy` it. |
| `… (nothing restarted or collected: deploy starts a tracer in a pod that replaces it)` | The pod entry's pod is gone, or its selector matches no running pod. |

A deploy restart whose start failed (`session stopped, not
restarted: start: …`) leaves the project marked stopped, so
ensure leaves it too; the next `deploy` starts it.

## Disk limit

iormesh writes no trace to a drive that is 95% used (decision
#85). The disk watchdog ends a session there, or under 256 MiB
free. `-disk-limit`, `-disk-min-free` and `-disk-max-bytes` on
`iormesh run` can stop it earlier; none lifts the 95%. On the
controller, `collect` and `build` stop at 95% as well.

| Where | What you see |
|---|---|
| `iormeshctl status` | `STATE ended`, `END-REASON disk_limit`, a NOTE starting `ERROR: tracing stopped: disk limit reached: …`, and exit status 1. `ERROR: no trace is written: …` means that the drive is at 95% right now, whatever the session's state. |
| `iormeshctl collect` / `build` / `refresh` | `ERROR: disk limit reached: … on this machine`: the controller's own drive is at 95%. Segments not fetched stay on the server. Free space, for example with `iormeshctl prune`. |
| the unit's journal | `ERROR: disk limit reached: the drive of … is …% used (limit 95%)`, or `… has … bytes free (floor …)` |
| `iormeshctl build` / `show` | `session    <project>/<host> <id>: ended disk_limit (ERROR: the disk watchdog stopped the tracer)` |
| `iormeshctl ensure` | `ERROR: ended (disk_limit): N segments still in ready/ after the collect, not restarted`, `ERROR: ended (disk_limit): restart after collecting failed`, or `ended (disk_limit), restarted after collecting` |

Fix: collect (the collected segments leave the host), free space
on the partition holding `/opt/iormesh`, or adjust a lower limit on
the registry entry, then `deploy` (or let `ensure` restart it
once `ready/` is empty). A restart while the disk is still over
the limit is refused by the new run's own watchdog at its start,
so a timer never loops on a full disk
([architecture.md](architecture.md#tracing-for-days)).

## No events, nothing to see

| Message contains | Meaning and fix |
|---|---|
| `<host>: project …: no /opt/iormesh/traces/…/ready yet, nothing to collect` | No minute has completed yet, or the session never started. Wait a minute, check `iormeshctl status`. |
| `trace store: stat …/traces: no such file or directory` (build) or `trace store: open …/traces: no such file or directory` (show, open) | A fresh controller: nothing was ever collected, so the store does not exist yet. Run `iormeshctl collect` first. |
| `build: nothing collected in … yet (iormeshctl collect)` | The local store is empty: collect first. `show` and `open` without `-project` answer an empty store with this same build error. |
| `show: no build of … yet (iormeshctl build…)` / `open: no site of … yet (iormeshctl build)` | Build first; `show -project` and `open -project` read the build made with the same `-project` set. |
| a running session whose build shows no events of the app | The `-pattern` matches nothing. It is a glob over the whole command line as `ps -eo args` shows it (or the executable path), so it usually needs `*` at both ends; it never matches the 15-character comm. A process outside the pattern is not traced. |
| a `-pattern` session on a busy host that never takes on a process its pattern matches, with `lost records N (kernel N)` above 0 in the summary | The targets' room is full. A pattern session keeps one entry for every process that exec'd since it began and still lives, whatever the verdict on it, and there are 16384 entries (a fixed limit, decisions.md #51). Past it an exec gets no entry: it is counted as a lost record, a matching process is not traced, and neither is a target's new child. Entries free as processes exit. Restart the session to start from an empty room, or trace by `-pid` or `-listen-port`, which hold only what they take on: one specific process plus the ones it interacts with is the use iormesh is for, and it does not meet this limit. |
| a running session whose build shows events of the app but `0 services, 0 edges` | Before task cm4 the tracer made no connection of a socket already open when the session started (a pooled or keep-alive client), and a tracer of that age still does: upgrade it (deploy does), or restart the client under the running session. A current tracer seeds such sockets at the start (decision #35); if stderr says `connections opened before the session stay unseen`, its kernel refused the seeding — the tracer refuses kernels before its floor (decision #50), so on a newer one report it with `uname -r`. Otherwise the app moved no TCP bytes yet, or its peer half is in no trace (`unresolved` edges, `no_match`). |
| a build with connections and edges but no file node and no `opened` edge; `show health` ends the session's line with `families: socket (file I/O not traced)` | The project runs with `-no-trace-families file` (decision #72): the tracer drops file I/O in the kernel, so the trace says nothing about files. `iormeshctl list` shows the flag in FLAGS. To trace files again, register the project without it (`iormeshctl rm -project NAME HOST`, then `add` again) and deploy ([trace-scope.md](trace-scope.md#network-only-runs)). |
| `normalize: no begin marker for scenario "…": the trace has no file events, its session traced only the families socket …` | A scenario's markers are opens, and a network-only trace has none: normalize it without `-bracket`. |
| `iormesh: usage: -trace-families, -no-trace-families: cannot leave out trace family "socket": only file can be left out` | Only the file family can be left out (decision #72); the opt-in families are left out by not naming them. `-trace-families file -no-trace-families file` is refused too. |
| `show: no such conversation: the build holds none (no http events)` | Conversations come from http events, which the Java agent records; a project without `-spool`/`-agent` has fused edges but no conversations ([guide chapter 8](guide/08-java-query.md)). |
| `services name` with a host-name glob names nothing | The glob matches the name the client asked for (its DNS lookup or HTTP host) or the IP address, never the registry's host name. A client that dials an IP leaves only the address: name it by an IP glob. `iormeshctl services` lists the endpoints as a rule sees them. |
| `STATE none`, `no session: never started here` | The project is registered but deploy never started it on that host. |
| `the tracer died without its end: its active minute was not published` | The tracer was killed (OOM at `MemoryMax`, a crash, power loss). `ensure` starts it again. |
| `not following local peers: inside a container (… is set` or `… exists) unless -follow-local asks for it` | The run saw a sign of a container (`KUBERNETES_SERVICE_HOST`, the variable `container`, `/.dockerenv`, `/run/.containerenv`), where following is off by default (decision #45). Add `-follow-local` to follow there ([trace-scope.md](trace-scope.md#following-local-peers)). In a pod the line says `not in a pod`, or names `IORMESH_FOLLOW_LOCAL`. |
| `not following local peers: under start or sudo only if root allows it in /opt/iormesh/etc/confined-follow-local (…)` | A deployed (confined) session follows only where the server's root wrote `on` into that file (decision #59); the parenthesis names what is missing or wrong (`the file is missing`, `… is writable by group or others`, `the file is a symlink`, …). Root fixes or writes the file, then deploy again ([security/sudoers.md](security/sudoers.md)). `-follow-local is not allowed under start or sudo` is the same refusal for a flag that turns following on. |
| `not following pid N: another iormesh session traces it` | Another live session on the host traces that process, as a target or a followed one; this session leaves it to that one (decision #55). Its connections to your targets stay `unresolved` in this trace and are in the other's. |
| `not following pid N: still waiting after 5s for its fork record or exec verdict` | The kernel already had an entry for the peer, so the session waited for the record that tells it what the process is; it never came within 25 ticks (a lost record, or a busy ring), and the session stopped trying to take that peer on. A loss on the ring has its own `drop` event. |
| `not following UDP flow A - B of pid N: … no connect ties the two UDP sockets` | Neither socket of the flow is connected to the other, so nothing in the kernel names the peer (decision #56): connect the client's socket (`connect(2)`, Go's `net.Dial("udp", …)`) to have it followed. Other reasons on such a line are TCP's: a second process the kernel may pick, or NAT not ruled out. |
| `following no new local peer for now: cannot see what other iormesh sessions trace: …` | The session cannot tell what other sessions trace, so it takes no new peer on; its targets are traced as always, and `following local peers again` says when it can look again (decision #55). The reason follows: an unsafe `/opt/iormesh/run/follow.lock` (not a regular file of root's with mode 0600 in a directory only root can write: remove it, the next session makes it), `follows without this session's lock file` (a session in another mount namespace, of another home, or of a release up to 0.5.0, whose lock was in `/run/iormesh`, follows on the host: stop one), or `no tracer it can see holds map …` (a session in a PID namespace above this one, or one still exiting). |

## Loss and ring drops

The tracer never blocks the traced process: when its ring buffer
is full, records are dropped and counted, and every drop is an
explicit `drop` event in the trace ([schema.md](schema.md)).

| Where | What you see |
|---|---|
| the unit's journal, at the end | `iormesh: stopped (…); lost records N (kernel N), skipped runs N, unpaired exits N, calls begun before tracing N, unreadable paths N, unattributed aggregates N, activations refused N, bounds not taken N, words withdrawn N`; a following session has `children of followed processes refused N (follow_limit)` before `activations refused` and `local peers followed N` after the activation figures, and the figures of [processes taken on](#processes-taken-on) and of a `-spool` run follow when they apply; `; fuse windows cut short N` (decision #66) appears when a connection to an untraced peer held so many events that the oldest left unresolved, none lost |
| `iormeshctl show` | `health     N lost, N skipped runs, N unattributed, N attach gap; …` |
| `iormeshctl show health` | `loss       …`, then per session its segments, events and end |

- **sampled** is not lost: `busy: sampling …` in `status` and
  `calls summed by sampling` in the journal are the event budget at
  work, and the totals stay exact ([sampling.md](sampling.md)).
  `iormeshctl build` slow? Its time grows with the events: build
  a window (`-last 1h`) or lower `-sample-budget`.
- **lost**: records dropped because the ring was full. Trace
  fewer processes (a narrower `-pattern`), keep `-aggregate` on
  (the default), and leave out `-native-stacks` and
  `-trace-families all` unless needed. When the volume is the
  target's file I/O and only its network I/O matters, register
  the project with `-no-trace-families=file`
  ([network-only runs](trace-scope.md#network-only-runs)). Spike S3 measured the
  budget ([s3-overhead.md](spikes/s3-overhead.md)).
- **stacks without names**: `no python stacks, its native ones
  instead: …` in the journal names a program whose interpreter iormesh
  cannot read, `skipped while busy N` the calls that went without a
  stack so that no event is lost, and `stacks table left out` a build
  with over 2 million of them: build a window (`-last 1h`). What each
  language needs is in [code-stacks](code-stacks.md).
- **skipped runs**: program runs the kernel skipped because a
  kprobe or tracepoint program was running on that CPU, or a `bpf()`
  map call was under way there; for the TCP state program
  (`handle_inet_sock_set_state`, a raw tracepoint program since
  decision #71) because another run of it was under way on that CPU.
  On a kernel that can preempt such a run (Linux 7.3 does; el9's
  does not) that run may be one that lost its CPU, so on a host whose
  CPUs are all busy this program is skipped often: up to 7 % of a
  target's closes were missing on Linux 7.3 with four busy threads
  per CPU, none to 0.01 % with CPUs to spare (decision #71, task
  8v4).
  Host-wide and only possible loss —
  the count includes untraced processes.
  Small hosts with many tracers or other BPF tools see more.
  Each skipped program is named (`; skipped program NAME: N runs,
  …` in the unit's journal, a `skipped` line per program in
  `iormeshctl show`), with what can be missing: for
  `handle_inet_sock_set_state`, closes (`CLOSE`) and `FIN_WAIT2`
  records of connections it traced, so a connection that shows no
  close may have been skipped, not left open. A dispatcher
  (`handle_raw_sys_enter`, `handle_raw_sys_exit`) counts every
  syscall on its CPU, so its skips say little about the target.
  Two sessions on one host show the same figure for the same
  skip of a dispatcher or of the exec, exit or fork program: their
  guard is one per CPU for the whole host, and both
  sessions' programs on that tracepoint count it (one loss counted
  twice); the TCP state program's is each session's own. It comes
  in short bursts, also with one session alone,
  and cannot be configured away. To judge a run, rerun it;
  see [several sessions and the recursion
  guard](trace-scope.md#several-sessions-and-the-recursion-guard)
  and decision #67. A kernel that does not count these skips (upstream
  v5.14 does not for classic tracepoints) shows 0 beside real skips.
- **attach gap**: what a pattern-matched process did between its
  exec and the tracer attaching to it. Expected once per match.
- **unpaired exits**: syscall exits whose enter record is missing
  on a thread that had already made a call in the session — a
  symptom of lost records. They make no event.
- **calls begun before tracing**: exits that were their thread's
  first record — calls it was in when it became traced, such as
  a server blocked in `accept` or `read` at the session's start.
  No loss, and no event (decision #63). With lost records, some
  may be lost enters too.
- **unattributed**: folded reads or writes no single descriptor
  explains.
- **before the session** (a `-spool` run's line, after `dns N`):
  HTTP requests and DNS lookups a JVM's agent recorded before the
  session traced that JVM — while no session ran, or before the
  first one. Left out on purpose, not lost
  ([java-attach.md](java-attach/sessions.md#only-the-sessions-own-requests)).

A drop on a host can leave a connection without its handshake
or its data messages, so it may stay unresolved or give a
one-sided clock bound (next section).

### Processes taken on

The kernel traces a process the session takes on, or a traced
process's new child, only after it has checked the process's
exact start against the bound of its entry (decision #51). What
that refuses or loses is on stderr and in the summary line, never
in the trace.

| Message contains | Meaning and fix |
|---|---|
| `pid N not traced: it started Nns after the bound of its target entry (decision #51): …` (or `followed entry`) | The process at that pid started after its entry was written: a later process of a reused pid, which is right, or a traced process's child whose start the kernel's two clocks put after its bound, which then goes untraced. The kernel cannot tell the two apart. The first ten get a line each. Many of them on a host that does not reuse pids quickly are worth a report with `uname -r`. |
| `more processes refused; the summary counts them` | After ten refusal lines; the summary has them all. |
| `pid N, which the session follows, counts as a target: its creator is younger than the session and untraced, or a target's descendant whose fork went unseen, …` | Once per session. A followed peer's creator started after the session and is not traced, which the kernel cannot tell from a target's descendant whose fork hook was skipped, so the peer counts as a target and its children are traced as targets: more trace, nothing lost (#51's known limit). |
| `not following local peers: this kernel's BTF has no exact process start, …` or `port N: not following its new owners: …` | The kernel's BTF lacks the fields of a process's exact start, so no running process is taken on: a peer or a port's new owner stays untraced. The start targets are traced as before. |
| `activation pass: …` | Once per session: the pass that activates a process making no event of its own failed. A held fork record then waits for the child's own first event, so its fd table appears later; nothing is lost. Every `-pid` or `-listen-port` session also runs the pass when its last target is gone, before it ends or its grace begins (decisions.md #57); if it fails there, the check of the kernel's maps after it still runs. |
| `pid N, a target's descendant whose fork record was lost, joins the session at its activation record (decision #57); …` | Once per session. The ring had no room for a target's fork record, so the session learned of the child only at its activation record, its first traced record or the end check's pass. It is traced and keeps the session going; the trace has a `drop` for the lost record and the process has no `fork` event, so the graph shows no parent for it. The summary counts these processes. |
| `pid N is in the kernel's targets (traced) but unknown to the session: …` (or `not traced yet`) | At a session's end the kernel still had a target word for a running process the session never placed: three rounds of the end check (pass, mark, look at the maps) did not bring its activation record, mostly as the ring stayed full. The session ends without it rather than wait on evidence it cannot check (decisions.md #57); its records may be missing, and the trace has `drop` events. The first ten get a line each, then one line that more follow. |
| `the end check was cut off after 30s: its mark did not come, …` | The end check waits at most 30 s for its mark behind the queued records; then it gives up as the drain does, with a `drop` event. Records of a target's descendant whose fork record was lost may be missing. |
| `the followed processes could not be stopped exactly (…), so records of followed processes may be missing` | At a following session's end the kernel's drain switch, or the wait for the programs that saw it open, failed (decisions.md #53). The followed processes may still be traced, so some of their records can come after the end and be lost; the trace has a drop event for it. Targets are not affected. Worth a report with the error. |
| `pid N, a target's descendant, could not be moved to the targets: …; it stays followed in the kernel, …` | Once per session. A followed process became a target (its exec matched `-pattern`, or it is a port's new owner), and the kernel did not take this descendant of it into the targets' room, mostly as that room is full (decisions.md #52). The session still counts it a target and goes on; its new children use the followed processes' room and can be refused there (`follow_limit`). The summary counts them all. |
| `words of processes that ended while they were taken on stay: …` | Once per session: the sweep failed. Words that never activate keep their map entries until the pid's next process exits. |

The summary's figures:

- **activations refused**: entries the kernel refused at their
  activation, a fork's child's, an exec's or a take-on's (the
  lines above), with those whose line a full ring lost.
- **bounds not taken**: entries the kernel wrote no word for, as it
  found no unique bound: their processes are untraced, and each is
  counted. More than a few mean a clock that hardly moves.
- **words withdrawn**: words the sweep withdrew after they waited
  10 s without an activation: of a process that ended while it
  was taken on (its pid has no process), or of one whose pid a
  later process, a stranger, has now (its `/proc` start is after
  the word's bound). Expected now and then.
- **followed processes raised for an unknown creator**, **running
  processes not taken on without exact starts**: the two lines
  above, counted; shown only when not zero.
- **descendants not moved to the targets**: the targets'
  descendants the kernel kept followed (the line above, decision
  #52), counted; shown only when not zero.
- **targets found without their fork record**, **targets not
  known at the end**, **followed processes not known at the
  end** (decision #57): targets the session learned of only at
  their activation record, and running processes whose word the
  kernel's maps still held at the end without the session knowing
  them (a followed one is not named, and does not keep a session
  open). Each shown only when not zero.
- **local peers followed** (a session that follows, always
  shown): every local peer the session took on, each once,
  also one that became a port's owner later; a port's new owner
  is a target and not counted; in
  brackets, when not zero, those whose line says that
  connections it had open may be missing. stderr names the first
  256, then says `further followed processes are not named; the
  summary counts them` (task uq4).
- **peer lookups lost** (shown only when not zero, after `local
  peers followed`): connections of a traced process whose local
  peer was not looked up, or was found and not confirmed, because
  the process, and every traced ancestor in its network
  namespace, exited while the lookup ran: during a read of the
  kernel's tables or between its two reads, as a `curl` forked
  for one call does. A process already gone when the lookup began
  is not counted. The peer behind such a connection, and the
  processes behind it, may be missing from the followed set;
  stderr names the first as `lost the peer of …`. No trace event
  or drop carries it (decision #45, tasks 2u4 and iu4). Nothing
  to fix: trace the client's
  long-lived parent (a traced ancestor in the same namespace
  saves the lookup).

## Too many calls involving Unknown

**Unknown** means a missing app name. **Unresolved** means the two
ends of a connection could not be matched. A name can help you read
the map while the connection stays unresolved (decisions #81, #93,
#94, #103). Track both counts.

In the live browser, press `E` for recorded peers and DNS retry.
See the [live runbook](skills/iormesh/references/live.md).

### Start with the busiest direction

Press `p` to expand unknowns. Check busy hosts and destination ports.
Press `s` and select **Unknown**. **Calls in** go to unknown servers.
Its **Calls out** are calls *from* unknown clients. Start with the
largest line. To compare builds, use the same projects and time
range. Record the counts before changing any rules. With `jq` and
the `model.json` path printed by `build` (0.7.0 or later):

```sh
jq '[.app_edges[]?] | {
  total: (map(.conns) | add // 0),
  unknown: (map(select(.external or .from == "(untraced)") | .conns)
            | add // 0),
  unresolved: (map(.unresolved) | add // 0)
}' /path/to/model.json
```

Check the same build first. Repeat its `-project` flags and add
`-windowed` to both `show` commands if you opened a window.

```sh
iormeshctl show health
iormeshctl show edges -unresolved
```

If the reason says a session started late or was down, compare a
window while both sessions ran. Check lost events and skipped runs
before assuming a missing peer. For pending connections, collect
again after a minute. Include both projects in the same build.

### App to Unknown

Choose **View addresses**. **Unidentified destinations** ranks IPs by
connections across all callers and ports. Select the busiest IP and
then a port to see the hosts and original service edges. For example,
three calls to port 80 and two to 443 put that IP at five calls.
Check each port separately. The controller looks up [peer
names](visualization/view-model.md#reverse-dns-labels) by default.
Press `D` to see the IPs. A reverse lookup alone cannot establish
who served the connection.

- **Local or link-local**. Check the host under the port. Verify the
  listener in that host's deployment configuration. Check [local
  following](guide/04-register-bootstrap.md#choosing-the-target) or
  trace the listener there. A shared loopback rule cannot establish
  which host's process accepted a call.
- **Remote service you operate**. Run `iormeshctl expand` for the
  local plan and skip reasons. It uses the store and may cover more
  than the window. Verify ownership and scope before following
  [chapter 10](guide/10-expand.md). A proxy, VIP or NAT address can
  hide multiple backends. Leave ambiguous peers under Unknown.
- **Verified external service**. Check the endpoint against the
  service owner's configuration. If only the name is missing, use a
  narrow rule. For example, after verifying the HTTPS endpoint:

```sh
iormeshctl services rules
iormeshctl services name -port 443 '192.0.2.1' payments
iormeshctl build
```

Use the original database and build flags. A rule applies across the
database, including to history when rebuilt. Two calls now go to
**payments**, marked **named by rule**. The three on port 80 stay
unidentified. All five can still be unresolved. To undo, find the
ID with `services rules`, run `iormeshctl services unname ID` and
rebuild. The app view's rule fallback and ranking require
0.8.0 or later.

### Unknown to app

Use the caller host and the called port shown on the incoming line.
Check the client deployments expected to use it and their session
times. A server observation alone cannot identify the client process.
Trace the known client alongside the server. An `inbound` skip in
`expand` is expected. Leave outside clients anonymous.

After changing coverage, let fresh traffic flow, collect and build
again. Compare similarly busy
[windows](guide/09-tracing-for-days.md#build-a-window) with both
ends running. Check the unknown and unresolved shares of total
connections. For persistent gaps, see [Unresolved
edges](#unresolved-edges-and-missing-clock-bounds). Historical
one-sided calls may remain.

## Unresolved edges and missing clock bounds

| Where | What you see and what to do |
|---|---|
| `show`, `show edges` | `unresolved <from> -> <to> (N of M connections)`: the other end was not traced, or not built together. Trace the peer (add a project on its host) and `build` both projects in one run (no `-project`, or both); `iormeshctl expand` lists untraced peers. |
| `expand` | `family_conflict` beside a peer: the hosts that revealed it register the project with different family flags (one with `-no-trace-families=file`, one without), and expand does not choose for you (decision #74). Register the peer by hand with the flags it should have, as the line says (`iormeshctl add -project P -listen-port N ADDR FLAGS`), then deploy; or give the revealing entries the same family flags and plan again ([guide chapter 10](guide/10-expand.md#apply-one-round)). |
| `build`, `show` | `tcp …, N pending` and `pending    N connections in the build's last minute: …`: not an error. Their far end may be in a segment a running session has not published or you have not collected yet; they are kept out of `show edges` (`graph.json` marks them `unresolved`) and `expand` skips their peers. Collect and build again after a minute; they fuse, or turn unresolved once older than the build's last minute. Any other running session counts — an idle one, or one that died without its end — so a call to an untraced peer can be pending too. A windowed build with a past `-to` keeps its pending ones however often it is rebuilt: widen the window (decision #43). |
| `show edges` | `mixed` between two services you trace: some connections were seen from one end only — the far end's session was not tracing then (before it started, or while it was down). Every expected cross-service edge must read `fused` (decision #37): check `status`, and if the one-sided connections predate the sessions, see [guide chapter 6](guide/06-collect-build.md#name-your-services). |
| `show` | `no clock bounds`, `no two-sided clock bound`, or `… N pairs without a bound`: no fused connection between those hosts carried traffic in both directions in any window. The bound comes from traffic between traced processes on both hosts; a one-way exchange, or loss on one host, leaves it one-sided. |
| `query` output | `"bytes_partial":true` on a `sendmmsg` or `recvmmsg`: the tracer could not read every message's length, so `bytes` is a lower bound and the event carries no `tcp_seq`. That direction of the connection fails its stream check and gives no bound ([schema.md](schema.md)); other connections between the hosts still can. |
| `show health` | `clock      A ~ B: N windows, width …, N one-sided, N EMPTY (contradicting)`: an empty window means the edges contradict each other — a clock was stepped or slewed harder than the assumed 1 ppm drift. Check NTP on both hosts. |

Hosts skewed beyond the fusion window get neither a fused edge
nor a bound (milestones.md M4).

## Windowed builds and prune

| Message contains | Meaning and fix |
|---|---|
| `usage: -last is a window of its own: give it or -from/-to, not both` | `build -last DUR` or `-from`/`-to`, not both. |
| `usage: -last …: want a positive duration (90m, 2h)` | `-last` takes a Go duration: `90m`, `2h`, `48h` (no `d`). |
| `usage: the window -from … -to … is empty` | `-from` is not before `-to` (`-to` is exclusive). A bare `HH:MM:SS` is UTC on the store's one date; a window across midnight needs dates (`2025-11-21T09:00:00` or RFC 3339). |
| `usage: -from … is a time of day, but the store's segments start on D1 .. D2 (UTC): give its date, e.g. …` | The store (`build` and `query` alike) spans more than one UTC day, so a bare `HH:MM:SS` could mean any of them, and would change meaning when `prune` deletes the oldest day. Give the date: `YYYY-MM-DDTHH:MM:SS` (UTC) or RFC 3339. A segment that does not read still counts with its name's date. |
| `build: no readable segment for … in the window … in … (0 bad)` | No collected segment overlaps the window: collect first, or check the window (UTC). |
| `federate: no segment collected in … yet` | A bare time of day in `-from` or `-to` needs a collected segment to fix its date: collect first, or give a date. |
| `show: no build of …~window yet (iormeshctl build -from T\|-to T\|-last DUR)` / `open: no site of …~window yet (…)` | `-windowed` reads the last windowed build of the same `-project` set (and `-namespace`): make one with `build -last` or `-from`/`-to`. |
| `usage: prune needs -older-than DUR, a positive duration (720h)` | `prune` has no default age. |
| `prune: nothing collected for project … in …` | That `-project` has no directory in the store: check the spelling against the store's directories. |
| `… segment files ended before …; prune again with -apply to delete them (the service database forgets them too)` | Not an error: without `-apply` prune only lists. |
| `prune: service database: …; nothing deleted` | `-apply` could not make the service database forget the files, so it deleted none. Fix the database error and run again; `-db` names the database if `build` used another one. |
| `prune: removeat …` after `deleted N segment files that ended before …` | The database forgot that file, but it could not be deleted; the next build imports it again. Fix its permissions and prune again. |

## Damaged segments

| Message contains | Meaning and fix |
|---|---|
| `… bad segments left out of the build (listed above)` and `bad <segment>: <error>` lines | Some collected files could not be read; the build used the rest and exits 1. A segment cut off by a crash is expected; repeated ones are worth a report. |
| `… bad segments left out of the build (listed above); N sessions left out whole: <project>/<host>/<fqdn>-<session>, …` | No segment of those sessions is in the build, so the `built` line counts fewer hosts and sessions than the store holds. The `bad` lines above say why, per segment. |
| `iormeshctl: build: left out <segment>: <error>` lines, then `build: no readable segment for … in … (N bad, listed above)` (`query` prints the same) | No segment of that project could be used, and nothing was built. Each `left out` line gives one segment's reason; the rows below explain the common one. |
| `host_id … appears under <host> and <host> (one machine under two names, or machines cloned with one /etc/machine-id: …)` on every segment | Several registered hosts stamp the same `host_id`, which is `/etc/machine-id`. Machines cloned from one image share it. The build ties each host identity to one store directory ([security.md](security/access.md)) and cannot tell a clone from a forged segment, so it uses none of them. `deploy` and `ensure` now give clones with hostnames of their own a `host_id` each and refuse one machine under two names before any tracer starts ([Deploy and sudo](#deploy-and-sudo), decision #77), so this row is for segments traced before that, or by tracers started another way. Compare `ssh <host> cat /etc/machine-id /proc/sys/kernel/hostname` across the hosts. Clones: deploy again, and each gets its own id; or give each machine its own machine-id (on el9: `sudo rm /etc/machine-id && sudo systemd-machine-id-setup`, then reboot). Before the new sessions can build, move the old segments out of the store (every file under `<store>/<project>/<host>/` of each cloned host; keep them elsewhere if wanted) then trace and collect again. A host that was already built under the old id is pinned to it: for that one see the last row. The old segments cannot be merged with the new ones or with each other; each host's old directory still builds alone, copied into a store, `-db` and `-builds` of its own. |
| `<host> holds sessions of N different hosts` on every segment of that host | One store directory holds sessions stamped with different host identities: usually old segments from before the machine's id or FQDN changed, beside new ones. The build uses none of them. Move the old segments out of `<store>/<project>/<host>/`, then build. |
| `FQDN … appears under <host> and <host>` on every segment | Two registered hosts report the same fully qualified name, with different machine-ids. Give each machine its own host name (or `iormeshctl rm` a duplicate registration), move the old segments out of the store as above, trace and collect again. |
| `host_id … is pinned to <host>, not <other>` | The same, found after `<host>` was built once: that build pinned the id to its directory (`hosts.json` beside the service database), so `<host>` builds and every other host with that id is left out. Deploy the clones again (each gets its own id), or fix the machine-ids, as above; `<host>` then changes identity too, see the next row. If instead one machine was registered under a second name, `iormeshctl rm` the second. |
| `host_id … / …, but <host> is pinned to host_id … / …` | The host under that registry name changed its machine-id or FQDN (reinstalled, or its id regenerated as above), or it is a clone built under the shared machine-id that now has a `host_id` of its own (decision #77). Move the segments stamped with the old identity out of `<store>/<project>/<host>/` (with both kinds in one directory none builds, row above), remove the host's entry from `hosts.json` by hand, then build. |
