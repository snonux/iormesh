# One directory, IORMESH_HOME, on el9 (task w55, decision #79)

Part of [el9 runbook and record layout](../el9.md), in [Testing
strategy](../../testing.md).

Decision [#79](../../decisions/decided/storage-transport.md) puts
everything iormesh has on a host into one directory. This is its run
on el9 over real ssh, 2026-12-17, before 0.6.0: **the upgrade from
0.5.0, a fresh bootstrap, a home in the SSH user's 0700 directory and
the uninstalls all did what the decision says, with SELinux enforcing
and no AVC logged where it was looked for.**

**The guest**: one temporary QEMU/KVM guest on the laptop (the
owner's yes for this task): 2 CPUs, 4 GiB, Rocky 9.9, kernel
5.14.0-741.22.1.el9_9.x86_64, SELinux enforcing, user-mode
networking, the image `Rocky-9-GenericCloud-Base-9.9-20261112.0`
(equal to Rocky's CHECKSUM file; its signature was not checked). The
SSH user `ops` had sudo without a password. A small Java program, run
by another user, `app`, on OpenJDK 21.0.13.1, wrote and read a file
and called a loopback socket five times a second. The controller ran
on the laptop in a scratch home. 0.5.0 was the published archive,
0.6.0 the output of `mage releaseUntagged podman` at be99b47, both
signed with a throwaway key. Guest, disk and key were removed
afterwards.

| Step | Result |
|---|---|
| 0.6.0 controller over 0.5.0's files | stops and prints `mkdir` and `mv` lines; run as printed, `list` shows the host |
| `deploy` with the old `-spool` | refused, with the new value |
| `deploy` of 0.6.0 over a live 0.5.0 session | upgraded, the session restarted, its 11 waiting segments collected |
| The JVM that had 0.5.0's agent | not restarted; its ring in `/run/iormesh/spool` joined again (41 natives) |
| `deploy` once more | session left alone |
| Reboot, then `deploy` | spool mounted again, the new JVM's ring in `/opt/iormesh/spool/shop` |
| `rm` with a volume and a bind mount below `traces/` and a foreign file in `staging/` | each kept and named, the bind mount's source untouched; everything of iormesh's gone |
| `bootstrap -apply` over those leftovers, then again | installed; the second is refused, the host is bootstrapped |
| `rm` of a clean default home | `/opt/iormesh` gone, no file in `/etc` |
| `add -home /home/ops/iormesh`, `bootstrap`, `deploy` | the tracer labelled `bin_t`, run by systemd as `unconfined_service_t`; nothing in `/opt` |
| There, a JVM of `app` with the agent | refused: `uid 1001 is shut out by /home/ops (mode 0700)` |
| There, a JVM of `ops` with the agent | joined; its stacks are in the collected trace |
| `rm` of that home | the directory gone, the rest of `/home/ops` untouched |

After the upgrade and its `rm` the host still had what 0.5.0 had
made elsewhere and [chapter 9](../../guide/09-tracing-for-days.md)
names as the operator's: the sudoers rule and the SSH user's
`~/.iormesh/staging`. `/run/iormesh` stayed too; it is in memory, so a reboot ends
it.

**Not tested**: two hosts (the M4 acceptance), arm64, `restorecon`
on a home with the label, an upgrade of a tracer in another home, and
a confined SELinux domain for the JVM.
