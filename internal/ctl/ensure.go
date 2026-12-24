package ctl

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/k8s"
	"git.buetow.org/iormesh/internal/schema"
)

// `iormeshctl ensure [-project P]... [HOST|POD...]` (docs/milestones.md M4 "No
// management plane", task zh4): keep tracing over days. A session ends
// after its -duration (4h by default, 7 days at most), and its transient
// unit has no Restart=, so a reboot, an OOM kill or a disk-limit trip
// ends it for good. After identifying the registered hosts as deploy
// does (machineids.go, decision #77: a clone restarts with its host_id,
// assigned and recorded if new; a host without an identity of its own
// is only collected, never restarted, and the run exits 1), per host,
// ensure
//
//  1. reads the installed tracer's `status -json` (hostReports, as
//     status does);
//  2. starts again, with deploy's start argv and deploy's start path
//     (deployer.start), every registered project whose session ended
//     on its own — duration, targets_exited, error, a stop that was not
//     the operator's (a reboot's SIGTERM), or a run that died;
//  3. collects every selected project of the host (collector.host);
//  4. restarts a disk_limit end only now, and only when the collect
//     emptied its ready/ (a second status read): restarting it before
//     would end it again at once, tick after tick. If the partition is
//     still over the limit for another reason, the new run's watchdog
//     refuses at its start, before it writes anything.
//
// It leaves alone a session the operator stopped (`iormesh stop` marks
// state.json, operator_stop), a live unit, and a project the host never
// ran: starting a new project is deploy's, which also upgrades; ensure
// never pushes or upgrades. A tracer from before operator_stop cannot
// tell an operator stop from a reboot's, so its "stop" ends are left
// stopped too; a dead run of such a tracer is restarted. Run again, it
// finds the sessions it started running and only collects, so it is
// safe from a timer (docs/architecture.md "Tracing for days"). A pod
// entry (task pk4) is decided by its pods' tracer containers instead
// and restarted through deploy's pod path (ensure_pods.go).

// ensureAction is what ensure does with one project's session.
type ensureAction int

const (
	ensureLeave        ensureAction = iota // nothing: running, stopped, or not ensure's to start
	ensureRestart                          // start it again now
	ensureAfterCollect                     // a disk_limit end: collect, then maybe start
	ensureFail                             // the tracer's report for it carries an error
	ensureAsk                              // a pod's running debug tracer: ask its session (ensure_pods.go)
)

// ensurer is one ensure run: the registry it resolved the targets in
// (and its path, "" for the default, where assigned host ids are
// recorded), the collector that syncs them, the -host-id each host
// restarts with (machineids.go; set by all, absent for none), and the
// lock on deploy's record, which hosts ensured at once all edit (start).
type ensurer struct {
	e        env
	r        federate.Registry
	regPath  string
	c        collector
	hostIDs  map[string]string
	recordMu *sync.Mutex
}

// ensureCommand parses ensure's flags, resolves the targets as collect
// does (every registered host and pod entry carrying the projects by
// default; a project none carries is refused) before contacting any,
// and ensures target by target.
func ensureCommand(args []string, e env) error {
	fs := newFlagSet("ensure", e.stderr)
	var projects projectList
	fs.Var(&projects, "project", "ensure only this project (repeatable; default: every project)")
	regPath := fs.String("registry", "", "registry file (default ~/.iormesh/servers.yaml)")
	store := fs.String("store", "", "local trace store (default ~/.iormesh/store)")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	r, err := loadRegistry(*regPath, e)
	if err != nil {
		return err
	}
	// ensure takes no K8S flags: a pod entry is reached as the registry
	// says, as a collect of every target reaches it.
	targets, err := collectTargets(r, fs.Args(), projects, &k8sFlags{})
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		_, err := fmt.Fprintln(e.stdout, "no hosts or pods registered")
		return err
	}
	if err := checkEnsurePods(targets); err != nil {
		return err
	}
	c, err := newCollector(e, *store)
	if err != nil {
		return err
	}
	return ensurer{e: e, r: r, regPath: *regPath, c: c, recordMu: new(sync.Mutex)}.all(e.root(), targets)
}

// all ensures every target, several hosts at once (eachTarget) — a host (host) or a pod entry
// (podEntry, ensure_pods.go) — each under its own deadline
// (env.onHost), so a target that stalls is reported and the others still
// ensured; the command then fails naming the failed targets. Ensure
// collects from every host it handles, so the controller's rsync is
// checked first (fetchReady), before a tracer is started or restarted;
// so are the registered hosts' identities (machineids.go, decisions #73
// and #77), and the ids assigned to clones are recorded before any
// restart. Unlike deploy, ensure does not refuse the whole run for hosts
// without an identity of their own: it runs from a timer over days, and
// the other hosts must keep being restarted and collected. Such a host
// is only collected (collectOnly), and the run fails at its end.
func (en ensurer) all(ctx context.Context, targets []collectTarget) error {
	if err := en.e.fetchReady(ctx, targets); err != nil {
		return err
	}
	ids, err := en.e.hostIdentities(ctx, en.r, hostTargets(targets))
	if err != nil {
		return err
	}
	if err := en.e.recordHostIDs(en.regPath, ids); err != nil {
		return err
	}
	en.hostIDs = ids.ids
	failed := eachTarget(en.e, targets, func(e env, tg collectTarget) bool {
		he := en
		he.e, he.c.e = e, e
		err := e.onHost(ctx, func(ctx context.Context) error {
			switch {
			case tg.pod != nil:
				return he.podEntry(ctx, tg)
			case slices.Contains(ids.refused, tg.host):
				return he.collectOnly(ctx, tg)
			}
			return he.host(ctx, tg)
		})
		if err != nil {
			_, _ = fmt.Fprintf(e.stderr, "iormeshctl: %s: %s\n", safe(tg.host), errLines(err))
		}
		return err == nil
	})
	return ensureOutcome(failed, ids, len(targets))
}

// ensureOutcome is the run's error: the targets that failed, and the
// hosts left without a restart for want of an identity of their own, in
// one line (the command's error prints as one).
func ensureOutcome(failed []string, ids identities, targets int) error {
	var err error
	if len(failed) > 0 {
		err = fmt.Errorf("ensure failed on %d of %d targets: %s", len(failed), targets, strings.Join(failed, " "))
	}
	if len(ids.refused) == 0 {
		return err
	}
	idErr := errIdentity(ids.problems, "no session restarted on "+strings.Join(ids.refused, " ")+
		", their segments still collected")
	if err != nil {
		return fmt.Errorf("%w; %w", idErr, err)
	}
	return idErr
}

// collectOnly is ensure for a host without an identity of its own (one
// machine under two names, a recorded host_id its machine no longer
// gives): no status read and no restart — a new session would only write
// more segments the build rejects — but its projects are still
// collected. Collecting starts nothing, it keeps a running session's
// ready/ from filling the host's disk, and the operator may want the
// segments to build that host alone.
func (en ensurer) collectOnly(ctx context.Context, tg collectTarget) error {
	for _, p := range tg.projects {
		en.say(tg.host, p, "no host identity of its own (above), not restarted, only collected")
	}
	return en.c.host(ctx, tg)
}

// host runs ensure's steps on one host. A status that cannot be read
// fails the host before anything is started or collected: ensure acts
// only on what the tracer said. Projects are independent: a failed start
// or a report error is that project's, and the host is still collected.
func (en ensurer) host(ctx context.Context, tg collectTarget) error {
	t, err := en.e.transport(tg.host)
	if err != nil {
		return err
	}
	reports, err := hostReports(ctx, t, tg.home)
	if err != nil {
		return err
	}
	errs, full, err := en.projects(ctx, t, tg, reports)
	if err != nil {
		return err
	}
	if err := en.c.host(ctx, tg); err != nil {
		for _, p := range full {
			en.say(tg.host, p.Name, "ERROR: ended (disk_limit): collect failed, not restarted")
		}
		return errors.Join(append(errs, err)...)
	}
	return errors.Join(append(errs, en.afterCollect(ctx, t, tg, full))...)
}

// projects acts on each of tg's projects by its report: restarts the
// ones that ended on their own and returns the disk_limit ends, which
// wait for the collect, with the projects' failures.
func (en ensurer) projects(ctx context.Context, t federate.Transport, tg collectTarget,
	reports []remoteStatus) (errs []error, full []federate.Project, err error) {
	srv, err := en.r.Lookup(tg.host)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range srv.Projects {
		if !slices.Contains(tg.projects, p.Name) {
			continue
		}
		act, note := ensureDecide(reportOf(reports, p.Name))
		switch act {
		case ensureRestart:
			if err := en.start(ctx, t, srv, p); err != nil {
				note += ", restart failed"
				errs = append(errs, fmt.Errorf("project %s: %w", p.Name, err))
			} else {
				note += ", restarted"
			}
		case ensureAfterCollect:
			full = append(full, p)
		case ensureFail:
			errs = append(errs, fmt.Errorf("project %s: %s", p.Name, note))
		}
		en.say(tg.host, p.Name, note)
	}
	return errs, full, nil
}

// afterCollect restarts the disk_limit ends in full whose ready/ the
// collect emptied, from a second status read.
func (en ensurer) afterCollect(ctx context.Context, t federate.Transport, tg collectTarget,
	full []federate.Project) error {
	if len(full) == 0 {
		return nil
	}
	host, srv := tg.host, federate.Server{Host: tg.host, Home: string(tg.home)}
	reports, err := hostReports(ctx, t, tg.home)
	if err != nil {
		return fmt.Errorf("status after collect, disk_limit ends not restarted: %w", err)
	}
	var errs []error
	for _, p := range full {
		r := reportOf(reports, p.Name)
		switch {
		case r == nil || r.Error != "":
			en.say(host, p.Name, "no readable status after the collect, not restarted")
			continue
		case r.ReadySegments > 0:
			en.say(host, p.Name, fmt.Sprintf("ERROR: ended (disk_limit): %d segments still in ready/ after the "+
				"collect, not restarted", r.ReadySegments))
			continue
		}
		if err := en.start(ctx, t, srv, p); err != nil {
			en.say(host, p.Name, "ERROR: ended (disk_limit): restart after collecting failed")
			errs = append(errs, fmt.Errorf("project %s: %w", p.Name, err))
			continue
		}
		en.say(host, p.Name, "ended (disk_limit), restarted after collecting")
	}
	return errors.Join(errs...)
}

// start starts p on srv through deploy's start path, with deploy's
// argv for the registry entry and the host's identity (hostIDs); the
// unit is not live (ensureDecide), so nothing is stopped first. ensure
// does not know the installed build, so it never records a start as
// deploy's; but when the registry entry was edited since the last deploy,
// the record's entry is cleared before the start (outdate): it would name
// flags the session no longer runs, and a deploy after the edit is
// reverted would leave the session alone.
func (en ensurer) start(ctx context.Context, t federate.Transport, srv federate.Server, p federate.Project) error {
	argv := startArgs(p, en.hostIDs[srv.Host])
	if err := en.outdate(srv, p.Name, argv); err != nil {
		return err
	}
	return deployer{e: en.e}.start(ctx, t, srv, argv, false)
}

// outdate clears project's entry in deploy's record unless it names argv.
// The edit loads, changes and saves the whole file, so hosts restarting
// sessions at once take turns: one's save would undo another's.
func (en ensurer) outdate(srv federate.Server, project string, argv []string) error {
	en.recordMu.Lock()
	defer en.recordMu.Unlock()
	return editDeployed(en.e, func(r deployedRecord) bool {
		return r.outdate(srv.Host, srv.TracerHome(), project, argv)
	})
}

// say prints one project's outcome.
func (en ensurer) say(host, project, note string) {
	_, _ = fmt.Fprintf(en.e.stdout, "%s: project %s: %s\n", safe(host), safe(project), safe(note))
}

// reportOf is project's report among reports, nil when the host has
// none: no unit and no state.json, never started there.
func reportOf(reports []remoteStatus, project string) *remoteStatus {
	i := slices.IndexFunc(reports, func(r remoteStatus) bool { return r.Project == project })
	if i < 0 {
		return nil
	}
	return &reports[i]
}

// ensureDecide is what ensure does with a project's report, and the note
// it prints for it. Only an unlive unit is ever restarted: start refuses
// a live one, and a live one is tracing (or attaching).
func ensureDecide(r *remoteStatus) (ensureAction, string) {
	switch {
	case r == nil:
		return ensureLeave, "no session here: deploy starts it, ensure only restarts"
	case r.Error != "":
		return ensureFail, r.Error
	case liveState(unitActive(*r)):
		return ensureLeave, "running, nothing to do"
	}
	operator := r.Session != nil && r.Session.OperatorStop != nil && *r.Session.OperatorStop
	switch r.State {
	case "":
		return ensureRestart, "unit " + r.UnitState + " without a session"
	case k8s.AttachRunning:
		return ensureLeave, "running outside its unit, left alone"
	case k8s.AttachDead:
		if operator {
			return ensureLeave, "stopped by the operator, left stopped"
		}
		return ensureRestart, "dead (the tracer died without its end)"
	case k8s.AttachEnded:
		return endedDecide(r.Session, operator)
	}
	return ensureLeave, "state " + r.State + " unknown to this iormeshctl, left alone"
}

// endedDecide is ensureDecide for an ended session.
func endedDecide(s *remoteSession, operator bool) (ensureAction, string) {
	if s == nil {
		s = &remoteSession{}
	}
	switch {
	case operator:
		return ensureLeave, "stopped by the operator, left stopped"
	case s.EndReason == schema.EndStop && s.OperatorStop == nil:
		return ensureLeave, "ended (stop) on a tracer that cannot tell an operator stop from a " +
			"reboot's, left stopped (deploy upgrades it)"
	case s.EndReason == schema.EndDiskLimit:
		return ensureAfterCollect, "ended (disk_limit): collecting first"
	}
	return ensureRestart, "ended (" + s.EndReason + ")"
}
