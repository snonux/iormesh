package ctl

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"aead.dev/minisign"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/hostlayout"
	"git.buetow.org/iormesh/internal/release"
)

// `iormeshctl bootstrap [-apply] HOST` (docs/decisions.md #1, task
// qh4): the first install of the tracer on a registered host — the one step
// deploy cannot take, since deploy only upgrades an installed tracer.
//
// Without -apply it contacts nothing and prints the exact steps for the
// arch -arch names, to read or to run by hand. With -apply it runs the same
// steps (bootstrapSteps, one list for both) over the Transport. iormesh
// assumes the SSH user becomes root with sudo without a password, and
// creates, changes and removes no sudoers file on any host (decision #78):
// -apply runs every privileged step as `sudo -n` and refuses a host whose
// sudo wants a password, since ssh runs without a TTY (BatchMode, decision
// #12).
//
// Trust: the controller verifies dist/iormesh-linux-<arch> against its
// pinned key exactly as deploy does (release.ReadVerified) and stages the
// very bytes it verified. Root installs each file under a temporary name
// in its target directory, checks that root-owned copy's SHA-256 against
// the controller's and only then renames it into place, so the binary never
// runs before the check. The installed tracer's own `upgrade` of the staged
// build then re-verifies it against the root-owned key and checks the
// layout (/opt and the tree root's, nothing writable by others). The
// tmpfiles lines are the last file installed, so their presence says the
// host is bootstrapped: such a host is refused, and deploy upgrades it.

const (
	// hashCheck runs as `sh -c hashCheck sh FILE SUM` under sudo: it
	// fails unless FILE's SHA-256 is SUM. sha256sum reads stdin, so its
	// output is "SUM  -" whatever FILE is called.
	hashCheck = `test "$(sha256sum < "$1")" = "$2  -"`
	// stagedKey is the pinned key's staged name, next to the build in the
	// staging directory.
	stagedKey = "minisign.pub"
	// stagedTmpfiles is the staged systemd-tmpfiles lines that make the
	// claims' lock file at boot (decision #55).
	stagedTmpfiles = "iormesh.tmpfiles"
	// defaultBootstrapArch is the printed steps' arch without -arch.
	defaultBootstrapArch = "amd64"
	// printedStaging is the staging directory as the printed steps name
	// it on the host: the shell expands ~ before sudo sees the path.
	printedStaging = "~/" + stagingRel
)

// bootstrapFlags are bootstrap's parsed command line.
type bootstrapFlags struct {
	regPath, dist, keyPath, arch, host string
	apply                              bool
}

// bootstrapCommand parses bootstrap's flags, refuses an unregistered
// host before anything else (the registry is the deploy boundary), then
// prints the steps or, with -apply, runs them under the host's deadline.
func bootstrapCommand(args []string, e env) error {
	f, err := parseBootstrapFlags(args, e)
	if err != nil {
		return err
	}
	r, err := loadRegistry(f.regPath, e)
	if err != nil {
		return err
	}
	if _, err := r.Lookup(f.host); err != nil {
		return fmt.Errorf("%w (iormeshctl add it first)", err)
	}
	key, err := pinnedKey(f.keyPath, e)
	if err != nil {
		return err
	}
	if !f.apply {
		return printBootstrap(e, f, key)
	}
	return e.onHost(e.root(), func(ctx context.Context) error {
		if err := applyBootstrap(ctx, e, f, key); err != nil {
			return fmt.Errorf("%s: %w", f.host, err)
		}
		return nil
	})
}

func parseBootstrapFlags(args []string, e env) (bootstrapFlags, error) {
	var f bootstrapFlags
	fs := newFlagSet("bootstrap", e.stderr)
	fs.StringVar(&f.regPath, "registry", "", "registry file (default ~/.config/iormesh/servers.yaml)")
	fs.StringVar(&f.dist, "dist", defaultDist, "directory holding iormesh-linux-<arch> and its "+release.SigSuffix)
	fs.StringVar(&f.keyPath, "key", "", "pinned minisign public key (default ~/.config/iormesh/"+keyFileName+")")
	fs.StringVar(&f.arch, "arch", "", "the host's arch, amd64 or arm64 (default: amd64; -apply reads it from the host)")
	fs.BoolVar(&f.apply, "apply", false, "run the steps over SSH with sudo -n instead of printing them")
	if err := fs.Parse(args); err != nil {
		return f, fmt.Errorf("%w: %w", errUsage, err)
	}
	switch {
	case fs.NArg() != 1:
		return f, fmt.Errorf("%w: bootstrap takes exactly one HOST", errUsage)
	case f.arch != "" && f.arch != "amd64" && f.arch != "arm64":
		return f, fmt.Errorf("%w: -arch %q: want amd64 or arm64", errUsage, f.arch)
	}
	f.host = fs.Arg(0)
	return f, nil
}

// bootstrapBundle is what bootstrap installs: the verified build and its
// signature, the pinned key and the tmpfiles lines, each as the bytes
// staged.
type bootstrapBundle struct {
	// path is the build's local path, name its release name.
	path, name string
	meta       release.Meta
	binary     []byte
	sig        []byte
	key        []byte
	tmpfiles   []byte
}

// loadBundle verifies arch's build in dist against the pinned key, read
// once, and pairs it with the key as a minisign key file.
func loadBundle(dist, arch string, key minisign.PublicKey) (bootstrapBundle, error) {
	p := filepath.Join(dist, release.TracerFile(arch))
	data, sig, m, err := release.ReadVerified(key, p)
	if err != nil {
		return bootstrapBundle{}, fmt.Errorf("local build, nothing pushed: %w", err)
	}
	keyText, err := key.MarshalText()
	if err != nil {
		return bootstrapBundle{}, err
	}
	return bootstrapBundle{path: p, name: release.TracerFile(arch), meta: m, binary: data, sig: sig,
		key: append(keyText, '\n'), tmpfiles: []byte(hostlayout.TmpfilesContent())}, nil
}

// bootstrapStep is one step on the host, from the login user's home.
type bootstrapStep struct {
	what string
	argv []string
	// asRoot runs argv under the SSH user's sudo: `sudo -n` when applied
	// (no TTY), plain `sudo` when printed.
	asRoot bool
}

// bootstrapSteps are the host's steps, printed or applied, for b staged
// in dir.
func bootstrapSteps(b bootstrapBundle, dir string) []bootstrapStep {
	bin := dir + "/" + b.name
	steps := []bootstrapStep{{what: "create " + hostlayout.Root + ", bin/ and etc/, root's 0755", asRoot: true,
		argv: []string{"install", "-d", "-o", "root", "-g", "root", "-m", "0755", hostlayout.Root,
			path.Dir(hostlayout.Binary), path.Dir(hostlayout.Key)}}}
	steps = append(steps, placeSteps("tracer", bin, hostlayout.Binary, "0755", b.binary)...)
	steps = append(steps, placeSteps("pinned key", dir+"/"+stagedKey, hostlayout.Key, "0644", b.key)...)
	steps = append(steps, bootstrapStep{what: "the installed tracer re-verifies the build against its " +
		"root-owned key and checks the layout (same bytes: a no-op)", asRoot: true,
		argv: []string{hostlayout.Binary, "upgrade", bin}})
	// The claims' lock file (decision #55): made at every boot, before any
	// user can fill /run, and now.
	steps = append(steps, placeSteps("tmpfiles lines", dir+"/"+stagedTmpfiles, hostlayout.TmpfilesFile, "0644",
		b.tmpfiles)...)
	return append(steps,
		bootstrapStep{what: "make the following sessions' lock file now", asRoot: true,
			argv: []string{"systemd-tmpfiles", "--create", hostlayout.TmpfilesFile}},
		bootstrapStep{what: "sudo runs the installed tracer without a password", argv: sudoTracer("status")})
}

// placeSteps install staged at dest through a temporary name next to it
// (its .new suffix keeps systemd-tmpfiles from reading it): install root's
// with mode, check the root-owned copy's SHA-256 against data's, then rename it
// into place.
func placeSteps(what, staged, dest, mode string, data []byte) []bootstrapStep {
	tmp := path.Dir(dest) + "/." + path.Base(dest) + ".new"
	sum := sha256.Sum256(data)
	return []bootstrapStep{
		{what: "install the " + what + " as " + tmp + ", root's " + mode, asRoot: true,
			argv: []string{"install", "-o", "root", "-g", "root", "-m", mode, staged, tmp}},
		{what: "check the installed " + what + "'s SHA-256 against the controller's", asRoot: true,
			argv: []string{"sh", "-c", hashCheck, "sh", tmp, hex.EncodeToString(sum[:])}},
		{what: "move the " + what + " into place at " + dest, asRoot: true,
			argv: []string{"mv", "-f", "-T", tmp, dest}},
	}
}

// applyBootstrap runs the steps on the host: preflight, verify, stage,
// then each step in order. A failed step stops it; nothing is undone,
// and until the tmpfiles lines are in place a rerun starts over.
func applyBootstrap(ctx context.Context, e env, f bootstrapFlags, key minisign.PublicKey) error {
	t, err := e.transport(f.host)
	if err != nil {
		return err
	}
	arch, err := bootstrapPreflight(ctx, t, f)
	if err != nil {
		return err
	}
	b, err := loadBundle(f.dist, arch, key)
	if err != nil {
		return err
	}
	printVerified(e.stdout, b.path, b.meta)
	dir, err := stagingDir(ctx, t)
	if err != nil {
		return err
	}
	if err := pushBundle(ctx, t, dir, b); err != nil {
		return err
	}
	for _, s := range bootstrapSteps(b, dir) {
		argv := s.argv
		if s.asRoot {
			argv = append([]string{"sudo", "-n"}, argv...)
		}
		_, _ = fmt.Fprintf(e.stdout, "%s: %s\n", safe(f.host), safe(s.what))
		out, err := t.Run(ctx, argv...)
		relay(e.stdout, f.host, out)
		if err != nil {
			return fmt.Errorf("%s: %w; stopped here, nothing undone", s.what, err)
		}
	}
	_, _ = fmt.Fprintf(e.stdout, "%s: bootstrapped; iormeshctl deploy %s starts its projects\n", safe(f.host),
		safe(f.host))
	return nil
}

// bootstrapPreflight checks the host before anything is pushed and
// returns its arch: the tools deploy needs, sudo without a password, and
// no finished bootstrap there yet. A flag naming another arch is refused.
func bootstrapPreflight(ctx context.Context, t federate.Transport, f bootstrapFlags) (string, error) {
	arch, err := hostArch(ctx, t)
	if err != nil {
		return "", err
	}
	if f.arch != "" && f.arch != arch {
		return "", fmt.Errorf("-arch %s: the host is %s", f.arch, arch)
	}
	if err := checkTools(ctx, t); err != nil {
		return "", err
	}
	if _, err := t.Run(ctx, "sudo", "-n", "true"); err != nil {
		return "", fmt.Errorf("sudo -n failed (%w): iormesh needs the SSH user to have sudo without a password "+
			"and changes no sudoers file itself; have the host's administrator allow it", err)
	}
	exists, err := remoteTest(ctx, t, "test", "-e", hostlayout.TmpfilesFile)
	if err != nil {
		return "", err
	}
	if exists {
		return "", fmt.Errorf("%s already exists: the host is bootstrapped, iormeshctl deploy upgrades it",
			hostlayout.TmpfilesFile)
	}
	return arch, nil
}

// pushBundle writes b's files into a private temporary directory
// and pushes them into dir, in one push. The temporary copies go again.
func pushBundle(ctx context.Context, t federate.Transport, dir string, b bootstrapBundle) error {
	tmp, err := os.MkdirTemp("", "iormeshctl-bootstrap-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	var files []string
	for _, f := range []struct {
		name string
		data []byte
	}{{b.name, b.binary}, {b.name + release.SigSuffix, b.sig}, {stagedKey, b.key}, {stagedTmpfiles, b.tmpfiles}} {
		p := filepath.Join(tmp, f.name)
		if err := os.WriteFile(p, f.data, 0o600); err != nil {
			return err
		}
		files = append(files, p)
	}
	return t.Push(ctx, dir, files...)
}

// printBootstrap prints the steps for the host to run by hand, for -arch
// or its default, with the verified build's hashes.
func printBootstrap(e env, f bootstrapFlags, key minisign.PublicKey) error {
	arch := f.arch
	if arch == "" {
		arch = defaultBootstrapArch
	}
	b, err := loadBundle(f.dist, arch, key)
	if err != nil {
		return err
	}
	for _, l := range bootstrapScript(f.host, b) {
		_, _ = fmt.Fprintln(e.stdout, safe(l))
	}
	return nil
}

// bootstrapScript is the printed steps: a header naming what was
// verified, the controller's copy, then the host's steps.
func bootstrapScript(host string, b bootstrapBundle) []string {
	sum := sha256.Sum256(b.binary)
	remote := host + ":" + stagingRel + "/"
	lines := []string{
		"# iormeshctl bootstrap " + host + ": the first install of the tracer (decision #1 in docs/decisions.md).",
		"# Verified " + b.path + ": " + b.meta.File + " " + b.meta.Version + " against the pinned key, sha256 " +
			hex.EncodeToString(sum[:]) + ".",
		"# The build is for " + b.name + " (-arch).",
		"#",
		"# On the controller:",
		shellLine("ssh", host, "mkdir", "-p", "-m", "0700", stagingRel),
		shellLine("scp", b.path, b.path+release.SigSuffix, remote),
		"#",
		"# On " + host + ", as the SSH user, not in a root shell (sudo must need no password):",
		printfLine(b.key, printedStaging+"/"+stagedKey),
		printfLine(b.tmpfiles, printedStaging+"/"+stagedTmpfiles),
	}
	for _, s := range bootstrapSteps(b, printedStaging) {
		argv := s.argv
		if s.asRoot {
			argv = append([]string{"sudo"}, argv...)
		}
		lines = append(lines, "# "+s.what, shellLine(argv...))
	}
	return lines
}

// printfLine is the shell line writing content (whole lines) to file.
func printfLine(content []byte, file string) string {
	args := []string{"printf", `%s\n`}
	args = append(args, strings.Split(strings.TrimSuffix(string(content), "\n"), "\n")...)
	return shellLine(args...) + " > " + file
}

var (
	// shellPlain is an argument the shell takes as it is.
	shellPlain = regexp.MustCompile(`^[A-Za-z0-9_./=:@%+,-]+$`)
	// shellHome is a path under ~ the shell is to expand.
	shellHome = regexp.MustCompile(`^~/[A-Za-z0-9_./-]*$`)
)

// shellLine joins argv into a POSIX shell line, single-quoting every
// argument that is not plain.
func shellLine(argv ...string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		if shellPlain.MatchString(a) || shellHome.MatchString(a) {
			q[i] = a
		} else {
			q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(q, " ")
}
