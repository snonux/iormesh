package ctl

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"aead.dev/minisign"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/hostlayout"
	"git.buetow.org/iormesh/internal/k8s"
	"git.buetow.org/iormesh/internal/release"
	"git.buetow.org/iormesh/internal/termsafe"
)

// `iormeshctl deploy [-project P] HOST...` (docs/milestones.md M4 "Deploy"):
// put the signed tracer build on each registered host and start its projects.
// Per host, every step an argv through the Transport (docs/implementation.md
// M4 "Controller side"):
//
//  1. preflight: uname -m picks the build (amd64/arm64); rsync and
//     systemd-run must be there (decision #12: fail fast), and so must the
//     installed tracer — deploy only upgrades: the first install is
//     iormeshctl bootstrap's (bootstrap.go) or configuration
//     management (decision #1), and deploy says so instead
//     of pretending otherwise;
//  2. verify dist/iormesh-linux-<arch> and its .minisig against the pinned
//     key (decision #28) — before anything is pushed; when a project of
//     the host uses the Java agent (-spool or -agent), verify
//     dist/iormesh-agent.jar the same way, signed at the tracer's version
//     (deploy_agent.go, task kf4);
//  3. stage them with their signatures in HOME/staging, a directory of the
//     login user's own (stagingDir) in the tracer's home on that host
//     (federate.Server.TracerHome, decision #79): the user can only hand
//     files to the tracer, which re-verifies them;
//  4. sudo -n HOME/bin/iormesh upgrade STAGED — the same build
//     again is a no-op there, and a refusal (bad signature, older build)
//     is reported verbatim and nothing is started; then, with the new
//     tracer, the same upgrade of the staged jar, which lands at
//     HOME/lib/iormesh-agent.jar — a refusal there starts nothing
//     either;
//  5. per project: start it, or stop and start a live session whose flags
//     or build changed (decision #19; see deployedRecord), then print its
//     status.
//
// Only the installed binary ever runs under sudo (the SSH user's, without a
// password: decision #78), and only with the subcommands it lets through
// (upgrade, start, stop, status); never -allow-downgrade, which is root's alone.

// defaultDist is where the container builds and `mage sign` leave the
// builds; an unpacked, `iormeshctl sign`ed release is named by -dist.
const defaultDist = "dist"

// unameArch maps `uname -m` to the Go arch of the builds iormesh ships.
var unameArch = map[string]string{
	"x86_64": "amd64", "amd64": "amd64",
	"aarch64": "arm64", "arm64": "arm64",
}

// refusedFlags are run flags a session started through sudo
// may not carry at all (internal/cli confine.go): each creates, truncates
// or removes whatever file it names.
var refusedFlags = map[string]bool{"out": true, "cpuprofile": true, "ready": true}

// deployer is one deploy run over several hosts.
type deployer struct {
	e       env
	key     minisign.PublicKey
	dist    string
	restart bool
	record  deployedRecord
}

// deployCommand parses deploy's flags, checks every host and pod entry
// against the registry before contacting any, and deploys to the hosts,
// several at once (env.eachHost), then pod by pod (pods_deploy.go). A
// failed host or pod is reported and the others still deployed; the
// command then fails. The signed build
// and the pinned key are needed only for hosts: a pod's tracer is the
// image's, pinned by digest. Before the first host is deployed to, the
// registered hosts are identified by machine-id and hostname
// (machineids.go, decision #77): clones get a host_id of their own,
// recorded, and a host without one (one machine under two names, a
// recorded id its machine no longer gives) is refused with nothing
// started, pods included.
func deployCommand(args []string, e env) error {
	fs := newFlagSet("deploy", e.stderr)
	name := fs.String("project", "", "deploy only this project (default: every project of the host)")
	path := fs.String("registry", "", "registry file (default ~/.iormesh/servers.yaml)")
	dist := fs.String("dist", defaultDist, "directory holding iormesh-linux-<arch> and its "+release.SigSuffix)
	keyPath := fs.String("key", "", "pinned minisign public key (default ~/.iormesh/"+keyFileName+")")
	all := fs.Bool("all", false, "deploy to every registered host and pod entry (with -project: that has it)")
	atOnce := fs.Int("at-once", hostsAtOnce, "how many hosts to deploy to at a time")
	restart := fs.Bool("restart", false, "restart a running session even if its flags and build are unchanged")
	attach := fs.Duration("attach-timeout", k8s.DefaultAttachTimeout,
		"how long to wait for each pod's debug tracer to attach its probes")
	kf := addK8sFlags(fs, true)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if *all == (fs.NArg() > 0) {
		return fmt.Errorf("%w: deploy needs one or more HOSTs or pod entries, or -all", errUsage)
	}
	if *atOnce < 1 {
		return fmt.Errorf("%w: -at-once %d: want at least 1", errUsage, *atOnce)
	}
	if *attach <= 0 {
		return fmt.Errorf("%w: -attach-timeout %s: want a positive duration", errUsage, *attach)
	}
	r, err := loadRegistry(*path, e)
	if err != nil {
		return err
	}
	targets := fs.Args()
	if *all {
		if targets, err = deployEverywhere(r, *name, kf); err != nil {
			return err
		}
	}
	hosts, refs := splitTargets(targets)
	servers, err := deployTargets(r, hosts, *name)
	if err != nil {
		return err
	}
	pods, err := podDeployTargets(&r, refs, *name, kf)
	if err != nil {
		return err
	}
	if e.hosts > 0 {
		e.hosts = *atOnce
	}
	ctx := e.root()
	var hostErr error
	if len(servers) > 0 {
		d, recPath, err := newDeployer(e, *dist, *keyPath, *restart)
		if err != nil {
			return err
		}
		if err := e.identifyServers(ctx, r, *path, servers); err != nil {
			return err
		}
		hostErr = d.all(ctx, servers, recPath, func(ctx context.Context, d deployer, srv federate.Server) error {
			return d.host(ctx, srv)
		})
		if hostErr == nil {
			printHostsDeployed(e, servers)
		}
	}
	return errors.Join(hostErr, deployPods(ctx, e, pods, *attach))
}

// deployEverywhere is deploy -all's targets: every registered host and
// pod entry, or the ones carrying project when set. As for a collect of
// every target, K8S flags would apply to entries of any cluster and are
// refused (principle #3).
func deployEverywhere(r federate.Registry, project string, kf *k8sFlags) ([]string, error) {
	var projects []string
	if project != "" {
		projects = []string{project}
	}
	if err := kf.refuse("deploy -all"); err != nil {
		return nil, err
	}
	targets, err := collectTargets(r, nil, projects, kf)
	if err != nil {
		return nil, err
	}
	if len(targets) == 0 {
		return nil, errors.New("no hosts or pods registered (iormeshctl add)")
	}
	names := make([]string, len(targets))
	for i, tg := range targets {
		names[i] = tg.host
	}
	return names, nil
}

// identifyServers is deploy's use of the host identities (machineids.go,
// decision #77): it fails, with nothing started and the registry
// unchanged, when a host in servers has no identity of its own; else it
// records the ids it assigned in the registry at path and sets each
// server's HostID to the -host-id its sessions start with ("" for none).
func (e env) identifyServers(ctx context.Context, r federate.Registry, path string,
	servers []federate.Server) error {
	ids, err := e.hostIdentities(ctx, r, serverNames(servers))
	if err != nil {
		return err
	}
	if len(ids.refused) > 0 {
		return errIdentity(ids.problems, "nothing started, registry unchanged")
	}
	if err := e.recordHostIDs(path, ids); err != nil {
		return err
	}
	for i := range servers {
		servers[i].HostID = ids.ids[servers[i].Host]
	}
	return nil
}

// serverNames are the hosts of servers.
func serverNames(servers []federate.Server) []string {
	names := make([]string, len(servers))
	for i, s := range servers {
		names[i] = s.Host
	}
	return names
}

// newDeployer reads the pinned key and the deploy record, and returns a
// deployer over them with the record's path. expand -apply builds its
// deploy the same way, so an expanded host gets exactly deploy's steps.
func newDeployer(e env, dist, keyPath string, restart bool) (deployer, string, error) {
	key, err := pinnedKey(keyPath, e)
	if err != nil {
		return deployer{}, "", err
	}
	recPath, err := e.deployed()
	if err != nil {
		return deployer{}, "", err
	}
	record, err := loadDeployed(recPath)
	if err != nil {
		return deployer{}, "", err
	}
	return deployer{e: e, key: key, dist: dist, restart: restart, record: record}, recPath, nil
}

// all runs each server through one (deploy's host, or expand -apply's
// checked variant), several at once (env.eachHost), and saves the record
// of what started, failed hosts or not. Each server runs under its own
// deadline (env.onHost) derived from ctx, so a stalled one is reported
// and the others deployed. The deployer one gets is that server's: its
// output, and the record's entry of that host only, so the hosts share
// nothing they write; the entries are put back once all are done.
func (d deployer) all(ctx context.Context, servers []federate.Server, recPath string,
	one func(context.Context, deployer, federate.Server) error) error {
	records, errs := make([]deployedRecord, len(servers)), make([]error, len(servers))
	for i, srv := range servers {
		records[i] = d.record.ofHost(srv.Host)
	}
	d.e.eachHost(len(servers), func(i int, e env) {
		hd, srv := d, servers[i]
		hd.e, hd.record = e, records[i]
		errs[i] = e.onHost(ctx, func(ctx context.Context) error { return one(ctx, hd, srv) })
		if errs[i] != nil {
			_, _ = fmt.Fprintf(e.stderr, "iormeshctl: %s: %s\n", safe(srv.Host), errLines(errs[i]))
		}
	})
	var failed []string
	for i, srv := range servers {
		maps.Copy(d.record, records[i])
		if errs[i] != nil {
			failed = append(failed, srv.Host)
		}
	}
	if err := d.record.save(recPath); err != nil {
		return err
	}
	if len(failed) > 0 {
		return fmt.Errorf("deploy failed on %d of %d hosts: %s", len(failed), len(servers),
			strings.Join(failed, " "))
	}
	return nil
}

// printHostsDeployed closes a deploy that failed nowhere: what now traces, and
// the step that shows it, which each host's lines above say nothing of.
func printHostsDeployed(e env, servers []federate.Server) {
	sessions := 0
	for _, s := range servers {
		sessions += len(s.Projects)
	}
	_, _ = fmt.Fprintf(e.stdout, "deployed %s on %s; after some traffic: iormeshctl refresh\n",
		safe(counted(sessions, "session")), safe(counted(len(servers), "host")))
}

// counted is n with its noun, in the plural unless n is 1.
func counted(n int, noun string) string {
	if n != 1 {
		noun += "s"
	}
	return strconv.Itoa(n) + " " + noun
}

// deployTargets resolves hosts in the registry, narrowed to project when
// set. Any unregistered host, unknown project or entry whose flags the
// tracer would refuse fails the whole command before a single host is
// contacted (principle #3). A host named twice is deployed once.
func deployTargets(r federate.Registry, hosts []string, project string) ([]federate.Server, error) {
	var servers []federate.Server
	for _, host := range hosts {
		if slices.ContainsFunc(servers, func(s federate.Server) bool { return s.Host == host }) {
			continue
		}
		srv, err := selectProjects(r, host, project)
		if err != nil {
			return nil, err
		}
		servers = append(servers, srv)
	}
	return servers, nil
}

// selectProjects is host's registry entry, narrowed to project when set,
// with every remaining project's flags checked.
func selectProjects(r federate.Registry, host, project string) (federate.Server, error) {
	srv, err := r.Lookup(host)
	if err != nil {
		return federate.Server{}, fmt.Errorf("%w (iormeshctl add it first)", err)
	}
	if project != "" {
		i := slices.IndexFunc(srv.Projects, func(p federate.Project) bool { return p.Name == project })
		if i < 0 {
			return federate.Server{}, fmt.Errorf("%w: %q on %s", federate.ErrUnknownProject, project, host)
		}
		srv.Projects = []federate.Project{srv.Projects[i]}
	}
	for _, p := range srv.Projects {
		if err := checkDeployFlags(p, srv.TracerHome()); err != nil {
			return federate.Server{}, fmt.Errorf("registry entry %s project %s: %w", host, p.Name, err)
		}
	}
	return srv, nil
}

// checkDeployFlags refuses, up front, pass-through flags the start would
// refuse on the server: the ones the entry itself owns (ownedFlags; a
// hand-edited registry may carry them), the ones a confined session may
// not use at all, following local peers (followsLocal), and
// -trace-dir/-spool/-agent naming any but the path the tracer pins in the
// host's home (internal/cli confine.go). Failing here names the registry
// entry and contacts no host.
func checkDeployFlags(p federate.Project, home hostlayout.Home) error {
	if f := firstOwnedFlag(p.Flags); f != "" {
		return fmt.Errorf("flag %s: the entry sets it itself (iormeshctl add)", f)
	}
	pinned := map[string]string{"trace-dir": home.TraceDir(), "spool": home.Spool(p.Name), "agent": home.Agent(), "identity-rules": path.Join(path.Dir(home.Agent()), p.Name+".identity")}
	for i := 0; i < len(p.Flags); i++ {
		f := p.Flags[i]
		if !strings.HasPrefix(f, "-") {
			continue
		}
		key, val, hasVal := strings.Cut(strings.TrimLeft(f, "-"), "=")
		if refusedFlags[key] {
			return fmt.Errorf("flag %s: not allowed through sudo", f)
		}
		if followsLocal(key, val, hasVal) {
			return fmt.Errorf("flag %s: %w", f, errFollowDeployed)
		}
		want, ok := pinned[key]
		if !ok {
			continue
		}
		if !hasVal && i+1 < len(p.Flags) {
			i++
			val = p.Flags[i]
		}
		if key == "spool" && path.Clean(val) == hostlayout.OldSpoolRoot+"/"+p.Name {
			return fmt.Errorf("flag -spool %s: the spools moved (decision #79): use -spool %s, here and in the "+
				"-javaagent option of JVMs that name the old one, and restart those", val, want)
		}
		if path.Clean(val) != want {
			return fmt.Errorf("flag -%s %s: a deployed session may only use %s", key, val, want)
		}
	}
	return nil
}

// errFollowDeployed refuses following flags on a host and in a pod alike
// (decision #45). A server's root may let its deployed sessions follow
// with the default limits (decision #59), but the controller cannot know
// that setting, and a flag a server refuses would fail its start there;
// a pod never follows.
var errFollowDeployed = errors.New("a deployed session follows local peers only where the server's root " +
	"allows it (decision #59), never in a pod; only -follow-local=false is allowed")

// followsLocal reports whether the flag key, with value val if hasVal,
// asks for following local peers, which a confined start refuses unless
// its server's root allows following (decisions #45 and #59,
// internal/cli confine.go) and a pod's run would not (checkPodFlags):
// anything of it but the opt-out, which only restricts the session.
func followsLocal(key, val string, hasVal bool) bool {
	switch key {
	case "follow-local-hops", "follow-local-max":
		return true
	case "follow-local":
		on, err := strconv.ParseBool(val)
		return !hasVal || err != nil || on
	}
	return false
}

// host runs the deploy steps on one server. An upgrade failure ends it
// before any start: the host keeps what it ran. Projects are independent,
// so one that fails to start does not keep the others from starting.
func (d deployer) host(ctx context.Context, srv federate.Server) error {
	t, err := d.e.transport(srv.Host)
	if err != nil {
		return err
	}
	arch, err := preflight(ctx, t, srv.TracerHome())
	if err != nil {
		return err
	}
	files, version, err := d.verifyAll(arch, srv.Projects)
	if err != nil {
		return err
	}
	staged, err := stage(ctx, t, srv.TracerHome(), files...)
	if err != nil {
		return err
	}
	// The tracer first: the jar's upgrade then runs the new binary, whose
	// version the jar's must equal.
	for _, s := range staged {
		out, err := t.Run(ctx, sudoTracer(srv.TracerHome(), "upgrade", s)...)
		d.relay(srv.Host, out)
		if err != nil {
			return fmt.Errorf("upgrade of %s refused, nothing started: %w", path.Base(s), err)
		}
	}
	var errs []error
	for _, p := range srv.Projects {
		if err := d.project(ctx, t, srv, p, version); err != nil {
			errs = append(errs, fmt.Errorf("project %s: %w", p.Name, err))
		}
	}
	return errors.Join(errs...)
}

// preflight returns the server's Go arch and checks the tools deploy and
// collect need and the installed tracer are there.
func preflight(ctx context.Context, t federate.Transport, home hostlayout.Home) (string, error) {
	arch, err := hostArch(ctx, t)
	if err != nil {
		return "", err
	}
	if err := checkTools(ctx, t); err != nil {
		return "", err
	}
	if _, err := t.Run(ctx, "test", "-x", home.Binary()); err != nil {
		return "", fmt.Errorf("%s is not installed: deploy only upgrades an installed tracer; "+
			"the first install is iormeshctl bootstrap's or configuration "+
			"management (decision #1 in docs/decisions.md, docs/security.md): %w", home.Binary(), err)
	}
	return arch, nil
}

// hostArch maps the server's `uname -m` to the Go arch of its build.
func hostArch(ctx context.Context, t federate.Transport) (string, error) {
	out, err := t.Run(ctx, "uname", "-m")
	if err != nil {
		return "", err
	}
	machine := strings.TrimSpace(string(out))
	arch, ok := unameArch[machine]
	if !ok {
		return "", fmt.Errorf("unsupported architecture %q: iormesh ships linux amd64 and arm64", machine)
	}
	return arch, nil
}

// checkTools fails fast when a tool deploy and collect need is missing
// (decision #12); bootstrap runs it too, so a host it installs can be
// deployed to.
func checkTools(ctx context.Context, t federate.Transport) error {
	// command is a shell builtin; Run's quoting leaves it one.
	for _, tool := range []string{"rsync", "systemd-run"} {
		if _, err := t.Run(ctx, "command", "-v", tool); err != nil {
			return fmt.Errorf("%s not found on the server, deploy and collect need it: %w", tool, err)
		}
	}
	return nil
}

// verify checks the local build for arch against the pinned key and
// returns its path and signed version. It runs for every host, right
// before that host's push, so a file replaced in dist/ during a long
// multi-host deploy is caught at the next host, not trusted from the
// first check. VerifyFile also requires the signed name to be the file's
// own, so another arch's build renamed into place fails here. The server
// verifies the bytes it receives again, so a file changed between this
// check and the push is refused there.
func (d deployer) verify(arch string) (string, string, error) {
	path := filepath.Join(d.dist, release.TracerFile(arch))
	m, err := release.VerifyFile(d.key, path)
	if err != nil {
		return "", "", fmt.Errorf("local build, nothing pushed: %w", err)
	}
	printVerified(d.e.stdout, path, m)
	return path, m.Version, nil
}

// printVerified reports a local build that passed verification. The path
// and the signed name and version go through termsafe.String: the -dist
// path is the operator's, but a directory name is whatever bytes the
// file system holds, and none may reach the terminal as a control
// sequence.
func printVerified(w io.Writer, path string, m release.Meta) {
	_, _ = fmt.Fprintf(w, "verified %s: %s %s\n", termsafe.String(path), termsafe.String(m.File),
		termsafe.String(m.Version))
}

// stage pushes the release files and their signatures into the staging
// directory in one push and returns each staged file's absolute path, in
// order. Absolute, because the paths are handed to sudo: a relative one
// would depend on sudo keeping the working directory, which a `Defaults
// runcwd` in sudoers changes.
func stage(ctx context.Context, t federate.Transport, home hostlayout.Home, files ...string) ([]string, error) {
	dir, err := stagingDir(ctx, t, home)
	if err != nil {
		return nil, err
	}
	var push, staged []string
	for _, f := range files {
		push = append(push, f, f+release.SigSuffix)
		staged = append(staged, dir+"/"+filepath.Base(f))
	}
	if err := t.Push(ctx, dir, push...); err != nil {
		return nil, err
	}
	return staged, nil
}

// stagingDir creates the staging directory in the tracer's home on the
// server and returns its path (deploy's stage, bootstrap). The home is
// root's, so sudo makes it: the login user's, whose files the tracer's
// upgrade takes and no others, and closed to everyone else. The uid is
// asked for without sudo, whose `id` would be root's.
func stagingDir(ctx context.Context, t federate.Transport, home hostlayout.Home) (string, error) {
	out, err := t.Run(ctx, "id", "-u")
	if err != nil {
		return "", err
	}
	uid := strings.TrimSpace(string(out))
	if _, err := strconv.ParseUint(uid, 10, 32); err != nil {
		return "", fmt.Errorf("id -u printed %q, not a uid", uid)
	}
	dir := home.Staging()
	if _, err := t.Run(ctx, append([]string{"sudo", "-n"}, stagingArgv(home, uid)...)...); err != nil {
		return "", fmt.Errorf("make %s: %w", dir, err)
	}
	return dir, nil
}

// stagingArgv makes the staging directory for uid, as root.
func stagingArgv(home hostlayout.Home, uid string) []string {
	return []string{"install", "-d", "-o", uid, "-g", "root", "-m", "0700", home.Staging()}
}

// project starts one project's session. A live session deploy started
// with this very argv on this very build is left alone (re-deploy is a
// no-op) unless -restart; any other live session is stopped first, since
// flags change only by stop and start (decision #19), start refuses a
// live unit, and a running session keeps the binary it was started from —
// after a fixed build is deployed, the old one must not keep running.
// srv.HostID, when set, is the host identity the session stamps
// (decision #77); it is part of the argv the record compares.
func (d deployer) project(ctx context.Context, t federate.Transport, srv federate.Server, p federate.Project,
	version string) error {
	host := srv.Host
	argv := startArgs(p, srv.HostID)
	live, err := unitLive(ctx, t, p.Name)
	if err != nil {
		return err
	}
	if live && !d.restart && d.record.same(host, srv.TracerHome(), p.Name, argv, version) {
		_, _ = fmt.Fprintf(d.e.stdout, "%s: project %s already running this build with these flags, "+
			"left alone (-restart restarts it)\n", termsafe.String(host), termsafe.String(p.Name))
	} else {
		if err := d.awaitAttach(ctx, t, srv, p.Name, d.start(ctx, t, srv, argv, live)); err != nil {
			return err
		}
		d.record.set(host, srv.TracerHome(), p.Name, argv, version)
	}
	if err := d.sudo(ctx, t, srv, "status", "-project", p.Name); err != nil {
		return fmt.Errorf("status: %w", err)
	}
	return nil
}

// start starts the session argv describes, stopping the live one first.
// A start that fails after a successful stop says so: the project then
// has no session at all, which the operator must know. The record's entry
// is cleared before the start (deployedRecord.unknown); the caller sets it
// once the start succeeded.
func (d deployer) start(ctx context.Context, t federate.Transport, srv federate.Server, argv []string, live bool) error {
	project := argv[2]
	if live {
		if err := d.sudo(ctx, t, srv, "stop", "-project", project); err != nil {
			return fmt.Errorf("stop for restart failed, nothing started: %w", err)
		}
	}
	d.record.unknown(srv.Host, project)
	if err := d.sudo(ctx, t, srv, argv...); err != nil {
		if live {
			return fmt.Errorf("the old session is stopped, the new one's start failed: %w", err)
		}
		return fmt.Errorf("start: %w", err)
	}
	return nil
}

// The tracer's start gives up waiting for its probes after two minutes
// and leaves the session loading them: a busy or small host needs longer.
// deploy then looks every defaultSlowPoll, for at most slowAttach more.
const (
	slowAttach      = 5 * time.Minute
	defaultSlowPoll = 5 * time.Second
)

// keepsRunning is what the tracer's start says of a unit it leaves
// attaching (internal/cli waitAttached), the installed tracer being the
// one this deploy just upgraded.
const keepsRunning = "it keeps running"

// awaitAttach turns the failed start err of a session that is merely slow
// into a success once it runs: as long as the unit is live and has not
// written its state (starting) it is attaching, whatever start's exit said, and calling that
// a failed deploy would have the operator restart what is about to work.
// Any other failure, or one that outlasts slowAttach, is returned as it
// is; so is one whose status cannot be read.
func (d deployer) awaitAttach(ctx context.Context, t federate.Transport, srv federate.Server, project string,
	err error) error {
	if err == nil || !strings.Contains(err.Error(), keepsRunning) {
		return err
	}
	every := cmp.Or(d.e.slowPoll, defaultSlowPoll)
	for waited := time.Duration(0); waited < slowAttach; waited += every {
		reports, rerr := hostReports(ctx, t, srv.TracerHome())
		r := reportOf(reports, project)
		switch {
		case rerr != nil || r == nil || r.Error != "" || !liveState(unitActive(*r)):
			return err
		case r.State == k8s.AttachRunning:
			return nil
		case !starting(*r):
			return err
		}
		if waited == 0 {
			_, _ = fmt.Fprintf(d.e.stdout, "%s: project %s: slow to attach its probes, waiting up to %s more\n",
				safe(srv.Host), safe(project), safe(slowAttach.String()))
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(every):
		}
	}
	return err
}

// sudo runs the subcommand of srv's installed tracer through sudo and
// relays its output.
func (d deployer) sudo(ctx context.Context, t federate.Transport, srv federate.Server, args ...string) error {
	out, err := t.Run(ctx, sudoTracer(srv.TracerHome(), args...)...)
	d.relay(srv.Host, out)
	return err
}

// relay prints a remote command's stdout on deploy's stdout.
func (d deployer) relay(host string, out []byte) {
	relay(d.e.stdout, host, out)
}

// relay prints a remote command's stdout to w, each line prefixed by the
// host so output from several hosts stays attributable, and every line
// ended by a newline. The host may be compromised (or just enrolled by
// expand -apply), so each line goes through termsafe.String like errors
// do (errText): an escape sequence prints Go-quoted instead of clearing
// the screen, setting the title or overwriting another host's lines. The
// host prefix is quoted the same way: registry hosts are validated
// (federate.ValidServer) and expand enrolls only addresses, so this is
// defence in depth should either ever let a control byte through.
func relay(w io.Writer, host string, out []byte) {
	for line := range strings.Lines(string(out)) {
		_, _ = fmt.Fprintf(w, "%s: %s\n", safe(host), termsafe.String(strings.TrimSuffix(line, "\n")))
	}
}

// sudoTracer is the argv running the installed tracer under sudo. -n:
// a sudo that wants a password fails at once instead of prompting. A home
// that is not /opt/iormesh is passed on by env, since sudo drops the
// caller's variables; the default one is not, so its argv is what an
// administrator's sudoers rule for the binary already allows.
func sudoTracer(home hostlayout.Home, args ...string) []string {
	argv := []string{"sudo", "-n"}
	if home != hostlayout.Default {
		argv = append(argv, "env", hostlayout.Env+"="+string(home))
	}
	return append(append(argv, home.Binary()), args...)
}

// startArgs is the tracer's start argv for a registry project: its label
// (always argv[2], start relies on it), its target, the host identity a
// clone stamps (-host-id, decision #77; none when hostID is ""), then its
// pass-through flags. The target and the id are one -name=value element
// each, so a pattern starting with "-" is never taken for a flag.
func startArgs(p federate.Project, hostID string) []string {
	args := []string{"start", "-project", p.Name}
	if p.Target.Pattern != "" {
		args = append(args, "-pattern="+p.Target.Pattern)
	} else {
		args = append(args, "-listen-port="+strconv.Itoa(int(p.Target.ListenPort)))
	}
	if hostID != "" {
		args = append(args, "-host-id="+hostID)
	}
	return append(args, p.Flags...)
}

// unitLive asks systemd, unprivileged, whether project's unit is live:
// deploy restarts a live session, rm stops it before the last sync.
func unitLive(ctx context.Context, t federate.Transport, project string) (bool, error) {
	out, err := t.Run(ctx, "systemctl", "show", "--property=ActiveState", "--value", "--",
		"iormesh-"+project+".service")
	if err != nil {
		return false, err
	}
	return liveState(strings.TrimSpace(string(out))), nil
}

// liveState mirrors the tracer's unitState.live: a unit running or on its
// way up or down, which start would refuse.
func liveState(active string) bool {
	switch active {
	case "active", "activating", "deactivating", "reloading", "refreshing":
		return true
	}
	return false
}
