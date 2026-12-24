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
	"slices"
	"strings"

	"aead.dev/minisign"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/hostlayout"
	"git.buetow.org/iormesh/internal/release"
)

// `iormeshctl bootstrap [-apply] HOST...` (docs/decisions.md #1, task
// qh4): the first install of the tracer on registered hosts — the one step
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
// layout (the home and what is above it, nothing writable by others). The
// binary is the last file installed, so its presence says the host is
// bootstrapped: such a host is refused, and deploy upgrades it, whose own
// upgrade reports a layout that is still wrong. Everything goes into the
// tracer's home on that host (federate.Server.TracerHome, decision #79)
// and nothing anywhere else.

const (
	// hashCheck runs as `sh -c hashCheck sh FILE SUM` under sudo: it
	// fails unless FILE's SHA-256 is SUM. sha256sum reads stdin, so its
	// output is "SUM  -" whatever FILE is called.
	hashCheck = `test "$(sha256sum < "$1")" = "$2  -"`
	// stagedKey is the pinned key's staged name, next to the build in the
	// staging directory.
	stagedKey = "minisign.pub"
	// rootsAlone runs as `sh -c rootsAlone sh DIR...` under sudo: it fails
	// unless every DIR is a real directory of root's that nobody else may
	// write. mkdir -p leaves one that was there as it was, and a home that
	// is a user's directory may have a bin/ of theirs.
	rootsAlone = `test "$(find "$@" -maxdepth 0 -type d -uid 0 ! -perm /022 | wc -l)" -eq $#`
	// defaultBootstrapArch is the printed steps' arch without -arch.
	defaultBootstrapArch = "amd64"
)

// bootstrapFlags are bootstrap's parsed command line.
type bootstrapFlags struct {
	regPath, dist, keyPath, arch string
	apply                        bool
	// hosts are the ones named; host is the one being worked on.
	hosts []string
	host  string
	// home is the tracer's on the host, from the registry.
	home hostlayout.Home
}

// bootstrapCommand parses bootstrap's flags, refuses an unregistered
// host before anything else (the registry is the deploy boundary), then
// prints each host's steps or, with -apply, runs them on several hosts at
// once, each under its own deadline. A host that fails is reported and
// the others still bootstrapped.
func bootstrapCommand(args []string, e env) error {
	f, err := parseBootstrapFlags(args, e)
	if err != nil {
		return err
	}
	r, err := loadRegistry(f.regPath, e)
	if err != nil {
		return err
	}
	of := make([]bootstrapFlags, len(f.hosts))
	for i, host := range f.hosts {
		srv, err := r.Lookup(host)
		if err != nil {
			return fmt.Errorf("%w (iormeshctl add it first)", err)
		}
		of[i] = f
		of[i].host, of[i].home = host, srv.TracerHome()
	}
	key, err := pinnedKey(f.keyPath, e)
	if err != nil {
		return err
	}
	if !f.apply {
		for _, hf := range of {
			if err := printBootstrap(e, hf, key); err != nil {
				return err
			}
		}
		return nil
	}
	errs := make([]error, len(of))
	e.eachHost(len(of), func(i int, e env) {
		errs[i] = e.onHost(e.root(), func(ctx context.Context) error { return applyBootstrap(ctx, e, of[i], key) })
		if errs[i] != nil && len(of) > 1 {
			_, _ = fmt.Fprintf(e.stderr, "iormeshctl: %s: %s\n", safe(of[i].host), errLines(errs[i]))
		}
	})
	return bootstrapOutcome(f.hosts, errs)
}

// bootstrapOutcome is the command's error: a single host's own, else the
// hosts that failed, whose errors were printed as they came.
func bootstrapOutcome(hosts []string, errs []error) error {
	if len(hosts) == 1 && errs[0] != nil {
		return fmt.Errorf("%s: %w", hosts[0], errs[0])
	}
	var failed []string
	for i, h := range hosts {
		if errs[i] != nil {
			failed = append(failed, h)
		}
	}
	if len(failed) == 0 {
		return nil
	}
	return fmt.Errorf("bootstrap failed on %d of %d hosts: %s", len(failed), len(hosts), strings.Join(failed, " "))
}

func parseBootstrapFlags(args []string, e env) (bootstrapFlags, error) {
	var f bootstrapFlags
	fs := newFlagSet("bootstrap", e.stderr)
	fs.StringVar(&f.regPath, "registry", "", "registry file (default ~/.iormesh/servers.yaml)")
	fs.StringVar(&f.dist, "dist", defaultDist, "directory holding iormesh-linux-<arch> and its "+release.SigSuffix)
	fs.StringVar(&f.keyPath, "key", "", "pinned minisign public key (default ~/.iormesh/"+keyFileName+")")
	fs.StringVar(&f.arch, "arch", "", "the host's arch, amd64 or arm64 (default: amd64; -apply reads it from the host)")
	fs.BoolVar(&f.apply, "apply", false, "run the steps over SSH with sudo -n instead of printing them")
	if err := parseFlags(fs, args); err != nil {
		return f, err
	}
	switch {
	case fs.NArg() == 0:
		return f, fmt.Errorf("%w: bootstrap needs one or more HOSTs", errUsage)
	case f.arch != "" && f.arch != "amd64" && f.arch != "arm64":
		return f, fmt.Errorf("%w: -arch %q: want amd64 or arm64", errUsage, f.arch)
	}
	for _, h := range fs.Args() {
		if !slices.Contains(f.hosts, h) {
			f.hosts = append(f.hosts, h)
		}
	}
	return f, nil
}

// bootstrapBundle is what bootstrap installs: the verified build and its
// signature and the pinned key, each as the bytes staged.
type bootstrapBundle struct {
	// path is the build's local path, name its release name.
	path, name string
	meta       release.Meta
	binary     []byte
	sig        []byte
	key        []byte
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
		key: append(keyText, '\n')}, nil
}

// bootstrapStep is one step on the host.
type bootstrapStep struct {
	what string
	argv []string
	// asRoot runs argv under the SSH user's sudo: `sudo -n` when applied
	// (no TTY), plain `sudo` when printed.
	asRoot bool
}

// homeStep makes the home and its root-owned directories, before the
// staging directory in it can be made and anything is pushed. One that is
// there keeps its owner and mode: a home may be a user's directory.
func homeStep(home hostlayout.Home) bootstrapStep {
	return bootstrapStep{what: "create " + string(home) + " with bin/ and etc/", asRoot: true,
		argv: []string{"mkdir", "-p", "-m", "0755", string(home), path.Dir(home.Binary()), path.Dir(home.Key())}}
}

// bootstrapSteps are the host's steps, printed or applied, once b is staged
// in the home's staging directory.
func bootstrapSteps(b bootstrapBundle, home hostlayout.Home) []bootstrapStep {
	dir := home.Staging()
	bin := dir + "/" + b.name
	steps := []bootstrapStep{{what: "check that bin/ and etc/ are root's alone", asRoot: true,
		argv: []string{"sh", "-c", rootsAlone, "sh", path.Dir(home.Binary()), path.Dir(home.Key())}}}
	steps = append(steps, placeSteps("pinned key", dir+"/"+stagedKey, home.Key(), "0644", b.key)...)
	steps = append(steps, placeSteps("tracer", bin, home.Binary(), "0755", b.binary)...)
	return append(steps,
		bootstrapStep{what: "the installed tracer re-verifies the build against its root-owned key and " +
			"checks the layout (same bytes: a no-op)", argv: sudoTracer(home, "upgrade", bin)},
		bootstrapStep{what: "sudo runs the installed tracer without a password", argv: sudoTracer(home, "status")})
}

// placeSteps install staged at dest through a temporary name next to it
// (uninstall knows it, should a step fail): install root's with mode, check
// the root-owned copy's SHA-256 against data's, then rename it into place.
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

// applyBootstrap runs the steps on the host: preflight, verify, make the
// home, stage, then each step in order. A failed step stops it; nothing is
// undone, and until the binary is in place a rerun starts over.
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
	if err := runSteps(ctx, e, t, f.host, homeStep(f.home)); err != nil {
		return err
	}
	dir, err := stagingDir(ctx, t, f.home)
	if err != nil {
		return err
	}
	if err := pushBundle(ctx, t, dir, b); err != nil {
		return err
	}
	if err := runSteps(ctx, e, t, f.host, bootstrapSteps(b, f.home)...); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(e.stdout, "%s: bootstrapped; iormeshctl deploy %s starts its projects\n", safe(f.host),
		safe(f.host))
	return nil
}

// runSteps runs steps on host in order, naming each, until one fails.
func runSteps(ctx context.Context, e env, t federate.Transport, host string, steps ...bootstrapStep) error {
	for _, s := range steps {
		argv := s.argv
		if s.asRoot {
			argv = append([]string{"sudo", "-n"}, argv...)
		}
		_, _ = fmt.Fprintf(e.stdout, "%s: %s\n", safe(host), safe(s.what))
		out, err := t.Run(ctx, argv...)
		relay(e.stdout, host, out)
		if err != nil {
			return fmt.Errorf("%s: %w; stopped here, nothing undone", s.what, err)
		}
	}
	return nil
}

// bootstrapPreflight checks the host before anything is pushed and
// returns its arch: the tools deploy needs, sudo without a password, and
// no tracer installed there yet. A flag naming another arch is refused.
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
	exists, err := remoteTest(ctx, t, "test", "-e", f.home.Binary())
	if err != nil {
		return "", err
	}
	if exists {
		return "", fmt.Errorf("%s already exists: the host is bootstrapped, iormeshctl deploy upgrades it",
			f.home.Binary())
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
	}{{b.name, b.binary}, {b.name + release.SigSuffix, b.sig}, {stagedKey, b.key}} {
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
	for _, l := range bootstrapScript(f.host, f.home, b) {
		_, _ = fmt.Fprintln(e.stdout, safe(l))
	}
	return nil
}

// bootstrapScript is the printed steps: a header naming what was
// verified, the home and the controller's copy into its staging directory,
// then the host's steps.
func bootstrapScript(host string, home hostlayout.Home, b bootstrapBundle) []string {
	sum := sha256.Sum256(b.binary)
	// The remote shell expands $(id -u), the SSH user's uid, before sudo.
	uid := `"$(id -u)"`
	prepare := shellLine(append([]string{"sudo"}, homeStep(home).argv...)...) + " && " +
		strings.Replace(shellLine(append([]string{"sudo"}, stagingArgv(home, "UID")...)...), "UID", uid, 1)
	lines := []string{
		"# iormeshctl bootstrap " + host + ": the first install of the tracer (decision #1 in docs/decisions.md).",
		"# Verified " + b.path + ": " + b.meta.File + " " + b.meta.Version + " against the pinned key, sha256 " +
			hex.EncodeToString(sum[:]) + ".",
		"# The build is for " + b.name + " (-arch).",
		"#",
		"# On the controller (sudo on " + host + " must need no password):",
		"# " + homeStep(home).what + ", and staging/, the SSH user's 0700",
		shellLine("ssh", host, prepare),
		shellLine("scp", b.path, b.path+release.SigSuffix, host+":"+home.Staging()+"/"),
		"#",
		"# On " + host + ", as the SSH user, not in a root shell:",
		printfLine(b.key, home.Staging()+"/"+stagedKey),
	}
	for _, s := range bootstrapSteps(b, home) {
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

// shellPlain is an argument the shell takes as it is.
var shellPlain = regexp.MustCompile(`^[A-Za-z0-9_./=:@%+,-]+$`)

// shellLine joins argv into a POSIX shell line, single-quoting every
// argument that is not plain.
func shellLine(argv ...string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		if shellPlain.MatchString(a) {
			q[i] = a
		} else {
			q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(q, " ")
}
