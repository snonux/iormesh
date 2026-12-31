# 3. Get and sign a release

Hosts run only builds signed with your key. The laptop checks the
signature before a file leaves it, and the host's tracer checks
it again, against its own root-owned copy of the public key,
before it installs anything. Release archives ship unsigned
(checksums only; [decisions.md #32](../decisions.md)): you sign
the builds you deploy yourself. This chapter gets a release —
downloaded or built — checks it, makes your key, signs the
release and installs iormeshctl.

## Get a release

Either download the archive for your hosts' arch and
`SHA256SUMS`, or build them from the release tag with `mage
release podman` (they land in `dist/release/<version>/`;
[build.md](../build/signing-releases.md#releases)). Which file
is for which machine:

| File | Holds | For |
|---|---|---|
| `iormesh-0.10.0-amd64.tar.gz` | tracer, agent jar, controllers | x86_64 Linux hosts; an x86_64 Linux or Intel Mac laptop |
| `iormesh-0.10.0-arm64.tar.gz` | tracer, agent jar, controllers | arm64 Linux hosts; an arm64 Linux or Apple silicon laptop |
| `iormeshctl-0.10.0-<os>-<arch>` | the controller only | a laptop: `linux` or `darwin` (macOS), `amd64` or `arm64` |
| `SHA256SUMS` | checksums of all of these | |

Take the archive of your hosts' arch: this chapter signs and
deploys from it. A controller-only binary is the same bytes as
the one in the archive and cannot deploy by itself (no tracer, no
agent jar); it is for a laptop of another OS or CPU than the
archive's — an Apple silicon Mac driving x86_64 hosts takes the
amd64 archive and `iormeshctl-0.10.0-darwin-arm64`. Then check and
unpack (`tar` is a controller prerequisite,
[chapter 2](02-prerequisites.md#the-laptop-the-controller)):

```sh
sha256sum -c --ignore-missing SHA256SUMS   # the files you have
tar -xzf iormesh-0.10.0-amd64.tar.gz
```

Run for this guide on the output of `mage releaseUntagged podman`
(an untagged test build of this tree, the files a release has),
first in its directory, then in one holding only a controller
and `SHA256SUMS`:

```text
$ sha256sum -c SHA256SUMS
iormesh-0.2.0-amd64.tar.gz: OK
iormesh-0.2.0-arm64.tar.gz: OK
iormeshctl-0.2.0-darwin-amd64: OK
iormeshctl-0.2.0-darwin-arm64: OK
iormeshctl-0.2.0-linux-amd64: OK
iormeshctl-0.2.0-linux-arm64: OK
$ sha256sum -c --ignore-missing SHA256SUMS
iormeshctl-0.2.0-darwin-arm64: OK
```

(The 0.2.0 release itself was published before the controllers
joined `SHA256SUMS`: check one of its controller-only binaries
with `SHA256SUMS-iormeshctl` instead.)

`SHA256SUMS` catches a corrupt download; it is no signature.
Whether to trust the archive is your call — where it came from,
or your own `mage release` of the tag compared with it byte for
byte (build with the JDK build, version and vendor, that the
published jar's `Created-By` names, [build.md](../build/signing-releases.md#releases)) — and your
signature, next, is what deploy trusts from then on.

**Checkpoint:** `sha256sum -c` prints `OK` for the archive;
`iormesh-0.10.0-amd64/` holds `iormesh-linux-amd64`,
`iormesh-agent.jar`, `iormeshctl-{linux,darwin}-amd64`,
`CHANGELOG.md` and `LICENSE`. An untagged test build (`mage
releaseUntagged`, decisions.md #40) also holds an `UNTAGGED` note
naming its commit: read it (`cat`); such a build is for tests,
never a release.

## Make your key, once

> **Human step.** The secret key's password protects every host
> that trusts it. Choose it yourself and keep the secret key
> outside any repository (`mage sign` refuses a key path inside
> the tree). For `keygen` and `sign`, put it in
> `$IORMESH_MINISIGN_PASSWORD` yourself — `read -rs
> IORMESH_MINISIGN_PASSWORD; export IORMESH_MINISIGN_PASSWORD`,
> not on a command line the shell history keeps; an agent may
> run both once it is there, and never prints it.

With the controller you just unpacked, no terminal needed:

```sh
cd iormesh-0.10.0-amd64
./iormeshctl-linux-amd64 keygen -key ~/.minisign/iormesh.key
```

It writes the password-encrypted secret key at `-key` and its
public half at `~/.iormesh/minisign.pub`, where iormeshctl
looks for the pinned public key by default (`-pub` writes it
elsewhere; `-key` overrides the default on `verify`,
`bootstrap`, `deploy` and `expand -apply`). Both are new 0600
files and missing directories are made 0700; it refuses an
existing file rather than replace a key hosts may already pin,
an unset or empty `$IORMESH_MINISIGN_PASSWORD`, and prints only
the paths and the key id ([decisions.md #38](../decisions.md)).

Run for this guide in a scratch directory (a throwaway key,
then once more over it):

```text
$ ./iormeshctl keygen -key keys/iormesh.key -pub keys/minisign.pub
secret key: keys/iormesh.key
public key: keys/minisign.pub
key id: F5D0CA9166F0AD42
$ ./iormeshctl keygen -key keys/iormesh.key -pub keys/minisign.pub
iormeshctl: keygen: keys/iormesh.key: file already exists; keygen never replaces a key
[exit status 1]
```

### Where the laptop's files are

All of iormeshctl's files are in `~/.iormesh`: `servers.yaml` (the
registry), `minisign.pub`, `services.db`, `deployed.json`, `store/`
(the collected traces), `builds/` and a few smaller ones. It is made
0700 on the first write and needs no sudo. To keep them elsewhere,
set `IORMESH_HOME=DIR` for **every** iormeshctl command (decision
#79 in [decisions.md](../decisions.md)); it does not change where a
traced host keeps its files. A flag such as `-registry` or `-store`
wins over it.

Up to 0.5.0 they were in `~/.config/iormesh` and
`~/.local/share/iormesh`. iormeshctl moves nothing: a command that
misses a file which is still there stops and prints the commands.
Run for this guide, 2026-12-17, in a scratch home:

```text
$ iormeshctl list
iormeshctl: the controller's files are still where releases up to 0.5.0 kept them; move them, then run the command again:
  mkdir -p -m 0700 /home/you/.iormesh
  mv /home/you/.config/iormesh/servers.yaml /home/you/.iormesh/servers.yaml
  mv /home/you/.local/share/iormesh/traces /home/you/.iormesh/store
```

Stop a running `ensure` timer before you move them. Read where the
commands move them **to**: with `IORMESH_HOME` set to a scratch
directory before the move, they name that directory, and your real
registry would go there. Move the files first, with the variable
unset, and only then try anything in a scratch home.

### Make the key by hand

The `minisign` CLI from chapter 2 makes the same pair
and asks for the password twice on the terminal:

```sh
mkdir -p -m 0700 ~/.iormesh ~/.minisign
minisign -G -p ~/.iormesh/minisign.pub -s ~/.minisign/iormesh.key
chmod 600 ~/.minisign/iormesh.key
```

`-m 0700` keeps both directories yours alone; a plain `mkdir -p`
makes them 0755, and iormeshctl later writes the registry into
that directory as it finds it. Give the key a password: the
signing library reads only password-encrypted secret keys, and
both signers refuse a key file others may read.

**Checkpoint:** both files exist; `minisign.pub` starts with
`untrusted comment: minisign public key`.

## Sign it with your key

> **Human step.** `sign` asks for the key's password on the
> terminal, without echo. For unattended runs it reads
> `$IORMESH_MINISIGN_PASSWORD` instead; it never prints it.

Still in the release directory:

```sh
./iormeshctl-linux-amd64 sign -key ~/.minisign/iormesh.key .
```

Run for this guide in an unpacked release (password from the
environment; then a `-version` the builds do not carry):

```text
$ ./iormeshctl-linux-amd64 sign -key ../keys/iormesh.key .
iormesh-agent.jar: signed iormesh-agent.jar 0.1.0
iormesh-linux-amd64: signed iormesh-linux-amd64 0.1.0
iormeshctl-darwin-amd64: signed iormeshctl-darwin-amd64 0.1.0
iormeshctl-linux-amd64: signed iormeshctl-linux-amd64 0.1.0
4 files signed by key EE874382FAAF64B0
$ ./iormeshctl-linux-amd64 sign -key ../keys/iormesh.key -version 0.2.0 .
iormeshctl: sign: artifact is not stamped with the version being signed:
iormesh-agent.jar is stamped 0.1.0, signing 0.2.0; rebuild it
[exit status 1]
```

(The refusal is one line; it is wrapped here.)

It signs the release builds only, each at the controller's own
version (`-version` for another), and refuses before signing
anything when a build carries another version. A key file
others may read is refused with `chmod 600`; a wrong password
with `decryption failed`.

Building from source instead of a release? `mage buildPodman`
(or `buildDocker`) and `mage agentBuild` fill `dist/`, and
`IORMESH_MINISIGN_KEY=~/.minisign/iormesh.key mage sign` signs
it the same way ([build.md](../build/signing-releases.md#signing)); so does
`dist/iormeshctl-linux-amd64 sign -key ~/.minisign/iormesh.key
dist`. For amd64 hosts only, `mage containerBuild podman
tracer-amd64,ctl` is the lighter build (the amd64 tracer and the
four controllers). `mage build` and the other development
targets write to `bin/` instead, which hosts never take.

**Checkpoint:** every build in the directory has a `.minisig`
next to it; `LICENSE` has none.

## Install iormeshctl and verify

Install the controller for your laptop (on an Apple silicon Mac,
`iormeshctl-darwin-arm64` from the arm64 archive, or the
controller-only download `iormeshctl-0.10.0-darwin-arm64`), then
check
builds with it, still in the release directory:

```sh
mkdir -p ~/bin    # a fresh account may lack it
install -m 0755 iormeshctl-linux-amd64 ~/bin/iormeshctl
iormeshctl verify iormesh-linux-amd64 iormesh-agent.jar
```

Run for this guide, on a laptop's `dist/` (two good files, then a
stale one):

```text
$ iormeshctl verify dist/iormeshctl-linux-amd64 dist/iormesh-linux-arm64
dist/iormeshctl-linux-amd64: OK, signed iormeshctl-linux-amd64 0.1.0
dist/iormesh-linux-arm64: OK, signed iormesh-linux-arm64 0.1.0
$ iormeshctl verify dist/iormesh-linux-amd64
iormeshctl: dist/iormesh-linux-amd64: FAILED: dist/iormesh-linux-amd64: signature verification failed: the file does not match its signature
iormeshctl: 1 of 1 files failed verification
[exit status 1]
```

Success is one `OK, signed <file> <version>` line per file.
`the file does not match its signature` means the file changed
after signing: sign again. Other refusals (another key, a
renamed file) are in
[troubleshooting.md](../troubleshooting.md#signatures-and-pinned-keys).

`bootstrap`, `deploy` and `expand -apply` read `./dist` unless
`-dist` names another directory: pass `-dist` with the signed
release directory, or run them from a repository root whose
`dist/` you signed. For hosts of both arches, sign both
archives and copy the arm64 tracer and its `.minisig` next to
the amd64 files, so one directory holds both.

### Complete commands with TAB

`iormeshctl completion SHELL` prints a script that lets the shell
complete subcommands, flags, registered hosts, projects and other
known values. Turn it on once; it asks the installed iormeshctl
each time, so it stays right after an upgrade:

```sh
# fish
mkdir -p ~/.config/fish/completions
iormeshctl completion fish > ~/.config/fish/completions/iormeshctl.fish
# bash, with the bash-completion package installed
echo 'source <(iormeshctl completion bash)' >> ~/.bashrc
# zsh, after the line in ~/.zshrc that runs compinit
echo 'source <(iormeshctl completion zsh)' >> ~/.zshrc
```

macOS's own bash 3.2 is too old for that line: use zsh there, or a
newer bash. Flags come before the hosts, and are completed only
there. `-no-descriptions` leaves out the text beside each word. The
tracer has the same: `iormesh completion SHELL`, on a traced host.

Reference: [build.md](../build/signing-releases.md#signing) (the key, what is
signed, stale builds), [build.md](../build/signing-releases.md#releases) (release
archives), [security.md](../security.md) (the checks on each
side).

---

← [2. Prepare the laptop and the hosts](02-prerequisites.md) · [Contents](README.md) · Next: [4. Register hosts and bootstrap them](04-register-bootstrap.md) →
