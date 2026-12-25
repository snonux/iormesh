package ctl

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"git.buetow.org/iormesh/internal/federate"
	"git.buetow.org/iormesh/internal/hostlayout"
	"git.buetow.org/iormesh/internal/k8s"
	"git.buetow.org/iormesh/internal/schema"
)

// `iormeshctl status [-project NAME]... [-registry FILE] [K8S]
// [HOST|POD...]` (docs/milestones.md M4 "No management plane", task ph4): one
// table row per target and project with the tracer's state, end reason,
// ends-by, tracer version and the segments in ready/ awaiting collection, the
// NOTE saying when ensure leaves an end stopped (stopNote, task 0l4). It
// composes what the tracers already report and changes nothing:
//
//   - a host answers `sudo -n HOME/bin/iormesh status -json`
//     through sudo, which already lets status through
//     (internal/cli confine.go) — one call per host, every session it
//     knows of, a registered project it does not know being "none" and a
//     session the registry does not list shown too (a dropped project
//     still running is worth seeing);
//   - a pod answers `iormesh ready -project P -status` per project in its
//     newest tracer container through the kubectl transport, since the
//     container has no systemd for `iormesh status`; an image from before
//     -status answers the attach state `ready -state` instead, its
//     version then unknown.
//
// A target that fails is a row saying why, never an abort: the others are
// still asked, and the command then exits 1. Everything a server or a
// cluster answers reaches the terminal through safe or errText.

// remoteStatus is the part of the tracer's status report (internal/cli
// statusReport, sessionState) the table shows. internal/ctl cannot import
// internal/cli (cgo), so it decodes its own copy; a field an older tracer
// does not write decodes empty and shows as unknown.
type remoteStatus struct {
	Project       string         `json:"project"`
	UnitState     string         `json:"unit_state"`
	State         string         `json:"state"`
	Session       *remoteSession `json:"session"`
	ReadySegments int            `json:"ready_segments"`
	DiskError     string         `json:"disk_error"`
	Error         string         `json:"error"`
}

// remoteSession is the part of state.json the table shows. OperatorStop,
// which ensure decides by (task zh4), shows only in the NOTE (stopNote,
// task 0l4): true when `iormesh stop` ended the session, false when
// anything else did, nil from a tracer that predates the field.
type remoteSession struct {
	EndsBy       time.Time `json:"ends_by"`
	EndReason    string    `json:"end_reason"`
	EndDetail    string    `json:"end_detail"`
	Version      string    `json:"version"`
	OperatorStop *bool     `json:"operator_stop"`
	// Sampling is nil from a tracer that does not sample (decision #86).
	Sampling *remoteSampling `json:"sampling"`
}

// remoteSampling is state.json's sampling: whether the event budget holds
// the shares of plain traffic recorded call by call down, and to what
// percentages.
type remoteSampling struct {
	NetShare  float64 `json:"net_share"`
	FileShare float64 `json:"file_share"`
	Limited   bool    `json:"limited"`
}

// statusRow is one line of the table. failed marks a row whose target or
// project could not be asked; note says why, or what else to know.
type statusRow struct {
	target, project string
	st              remoteStatus
	note            string
	failed          bool
}

// statusCommand parses status's flags, resolves the targets as collect
// does (every registered one by default; an unregistered one fails before
// any is contacted) and prints the table.
func statusCommand(args []string, e env) error {
	fs := newFlagSet("status", e.stderr)
	var projects projectList
	fs.Var(&projects, "project", "report only this project (repeatable; default: every project)")
	regPath := fs.String("registry", "", "registry file (default ~/.iormesh/servers.yaml)")
	kf := addK8sFlags(fs, false)
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	r, err := loadRegistry(*regPath, e)
	if err != nil {
		return err
	}
	targets, err := collectTargets(r, fs.Args(), projects, kf)
	if err != nil {
		return err
	}
	if len(targets) == 0 {
		_, err := fmt.Fprintln(e.stdout, "no hosts or pods registered")
		return err
	}
	asked := askTargets(e, targets, len(projects) == 0)
	var rows []statusRow
	failed := 0
	for _, tr := range asked {
		if slices.ContainsFunc(tr, func(r statusRow) bool { return r.failed }) {
			failed++
		}
		rows = append(rows, tr...)
	}
	if err := printStatusTable(e.stdout, rows); err != nil {
		return err
	}
	var errs []error
	if failed > 0 {
		errs = append(errs, fmt.Errorf("status failed on %d of %d targets", failed, len(targets)))
	}
	return errors.Join(append(errs, diskErrors(rows))...)
}

// diskErrors is status's error for the rows whose tracing the disk limit
// stopped (diskNote), naming them: it makes the command exit 1, so a cron
// job or a script sees it too (decision #85). nil when there is none.
func diskErrors(rows []statusRow) error {
	var full []string
	for _, r := range rows {
		if r.diskNote() != "" {
			full = append(full, safe(r.target)+"/"+safe(r.project))
		}
	}
	if len(full) == 0 {
		return nil
	}
	return fmt.Errorf("ERROR: disk limit reached, no trace is written for %s (docs/troubleshooting.md, "+
		"\"Disk limit\")", strings.Join(full, ", "))
}

// askTargets asks every target, several at once, and returns each one's
// rows; with unlisted also the sessions the registry does not have.
func askTargets(e env, targets []collectTarget, unlisted bool) [][]statusRow {
	asked := make([][]statusRow, len(targets))
	e.eachHost(len(targets), func(i int, e env) { asked[i] = targetStatus(e, targets[i], unlisted) })
	return asked
}

// targetStatus asks one target under its own deadline (env.onHost). A
// failure of the whole target (unreachable, the API server refusing) is
// one failed row per project it carries.
func targetStatus(e env, tg collectTarget, unlisted bool) []statusRow {
	var rows []statusRow
	err := e.onHost(e.root(), func(ctx context.Context) error {
		var err error
		if tg.pod != nil {
			rows, err = podEntryStatus(ctx, *tg.pod, tg.projects)
		} else {
			rows, err = hostStatus(ctx, e, tg, unlisted)
		}
		return err
	})
	if err != nil {
		rows = nil
		for _, p := range tg.projects {
			rows = append(rows, statusRow{target: tg.host, project: p, note: errText(err), failed: true})
		}
	}
	return rows
}

// hostStatus runs the installed tracer's `status -json` on the host and
// turns its reports into rows: one per registered project, in the
// registry's order, then (when unlisted) every session the host reports
// that the registry does not list. status exits 1 when a project's
// report carries an error but still prints every report, so the output
// is read whatever the exit; only output that is no report list fails.
func hostStatus(ctx context.Context, e env, tg collectTarget, unlisted bool) ([]statusRow, error) {
	t, err := e.transport(tg.host)
	if err != nil {
		return nil, err
	}
	reports, err := hostReports(ctx, t, tg.home)
	if err != nil {
		return nil, err
	}
	byProject := map[string]remoteStatus{}
	for _, r := range reports {
		byProject[r.Project] = r
	}
	var rows []statusRow
	for _, p := range tg.projects {
		r, ok := byProject[p]
		delete(byProject, p)
		if !ok {
			rows = append(rows, statusRow{target: tg.host, project: p, st: remoteStatus{State: "none"},
				note: "no session: never started here"})
			continue
		}
		rows = append(rows, reportRow(tg.host, r, ""))
	}
	for _, r := range reports {
		if _, extra := byProject[r.Project]; extra && unlisted {
			rows = append(rows, reportRow(tg.host, r, "not in the registry"))
		}
	}
	return rows, nil
}

// hostReports runs the installed tracer's `status -json` on the host
// and decodes its reports, whatever its exit (see hostStatus). ensure
// reads the same reports to decide what to restart (ensure.go).
func hostReports(ctx context.Context, t federate.Transport, home hostlayout.Home) ([]remoteStatus, error) {
	out, runErr := t.Run(ctx, sudoTracer(home, "status", "-json")...)
	var reports []remoteStatus
	if err := json.Unmarshal(out, &reports); err != nil {
		if runErr != nil {
			return nil, runErr
		}
		return nil, fmt.Errorf("status -json: unreadable answer: %w", err)
	}
	return reports, nil
}

// stateStarting is how the table shows a session whose unit runs and
// whose tracer has written no state yet: it is loading its probes, which
// takes seconds, or minutes on a busy host.
const stateStarting = "starting"

// unitActive is the ActiveState of r's unit ("active" of
// "active/running").
func unitActive(r remoteStatus) string {
	active, _, _ := strings.Cut(r.UnitState, "/")
	return active
}

// starting reports a session whose unit runs while its tracer has not
// written its state: there is none, or the last session's end is still
// what the state says.
func starting(r remoteStatus) bool {
	switch unitActive(r) {
	case "active", "activating":
		return r.State == "" || r.State == k8s.AttachEnded || r.State == k8s.AttachDead
	}
	return false
}

// reportRow is the row of one tracer report; a report carrying an error
// (a corrupt state.json, systemctl failing) is a failed row.
func reportRow(target string, r remoteStatus, note string) statusRow {
	row := statusRow{target: target, project: r.Project, st: r, note: note}
	switch {
	case r.Error != "":
		row.note, row.failed = r.Error, true
	case starting(r):
		row.st.State = stateStarting
		row.note = strings.TrimPrefix(note+"; attaching its probes", "; ")
	case r.State == "" && r.UnitState != "":
		row.note = "unit " + r.UnitState + ", no state yet"
	case r.State == k8s.AttachDead && note == "":
		row.note = "the tracer died without its end: its active minute was not published"
	}
	return row
}

// podEntryStatus asks every pod the entry is now. No running pod is a
// failure, as for collect: there is no tracer to ask.
func podEntryStatus(ctx context.Context, pe podEntry, projects []string) ([]statusRow, error) {
	pods, err := pe.pods(ctx)
	if err != nil {
		return nil, err
	}
	if len(pods) == 0 {
		return nil, errors.New("no running pod")
	}
	var rows []statusRow
	for _, st := range pods {
		rows = append(rows, podStatus(ctx, pe, st, projects)...)
	}
	return rows, nil
}

// podStatus is one pod's rows. A pod without a tracer container, or whose
// tracer container stopped (kubectl exec cannot enter it), says so in its
// rows without an exec; neither is a failure of status.
func podStatus(ctx context.Context, pe podEntry, st k8s.PodState, projects []string) []statusRow {
	label := pe.label(st.Name)
	row := func(p string) statusRow { return statusRow{target: label, project: p} }
	var rows []statusRow
	if !st.Tracer || st.Stopped != "" {
		for _, p := range projects {
			r := row(p)
			r.st.State, r.note = "stopped", "tracer container "+st.Container+" "+st.Stopped
			if !st.Tracer {
				r.st.State, r.note = "none", "no "+k8s.TracerContainer+" tracer container"
			}
			rows = append(rows, r)
		}
		return rows
	}
	t, err := pe.transport(st.Name, st.Container)
	for _, p := range projects {
		if err != nil {
			r := row(p)
			r.note, r.failed = errText(err), true
			rows = append(rows, r)
			continue
		}
		rows = append(rows, podProjectStatus(ctx, t, label, p))
	}
	return rows
}

// oldImageRefusal is what Go's flag package says about a flag it does not
// know, on the tracer's stderr, which the kubectl transport's error
// carries (internal/k8s explain).
const oldImageRefusal = "flag provided but not defined"

// podProjectStatus asks one pod's tracer for one project's report. An
// image from before -status refuses the flag (a remote exit status with
// oldImageRefusal; any other failure is the row's error); it
// is then asked `ready -state`, whose answer has the state and an end
// reason but no version, ends-by or ready/ count.
func podProjectStatus(ctx context.Context, t federate.Transport, label, p string) statusRow {
	row := statusRow{target: label, project: p}
	out, err := t.Run(ctx, k8s.TracerBinary, "ready", "-project", p, k8s.ReadyStatusFlag)
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		if jerr := json.Unmarshal(out, &row.st); jerr != nil {
			row.note, row.failed = "ready -status: unreadable answer: "+errText(jerr), true
		}
		row.st.Project = p
		if row.st.State == "" && !row.failed {
			row.st.State = k8s.AttachPending // no state.json yet: not attached
		}
		return row
	case !errors.As(err, &exitErr) || !strings.Contains(err.Error(), oldImageRefusal):
		// kubectl's own failure, or -status failing for another reason
		// (a corrupt state.json): asking -state would only hide it.
		row.note, row.failed = errText(err), true
		return row
	}
	out, err = t.Run(ctx, k8s.TracerBinary, "ready", "-project", p, k8s.ReadyStateFlag)
	if err != nil {
		row.note, row.failed = errText(err), true
		return row
	}
	words := strings.Fields(string(out))
	row.st.ReadySegments = -1
	row.note = "an image from before " + k8s.ReadyStatusFlag
	if len(words) == 0 || words[0] == k8s.AttachPending {
		row.st.State = k8s.AttachPending
		return row
	}
	row.st.State, row.st.Session = words[0], &remoteSession{}
	if len(words) > 1 && row.st.State == k8s.AttachEnded && !strings.HasPrefix(words[1], k8s.AttachStartedKey) {
		row.st.Session.EndReason = words[1]
	}
	return row
}

// printStatusTable prints rows as an aligned table. Every value passes
// through safe: states, reasons, versions and notes are the servers'.
func printStatusTable(w io.Writer, rows []statusRow) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(tw, "TARGET\tPROJECT\tSTATE\tEND-REASON\tENDS-BY\tVERSION\tUNCOLLECTED\tNOTE")
	for _, r := range rows {
		state, reason, endsBy, ver, ready := r.cells()
		_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", safe(r.target), safe(r.project),
			safe(state), safe(reason), safe(endsBy), safe(ver), safe(ready), safe(r.noteCell()))
	}
	return tw.Flush()
}

// noteCell is the row's diskNote, note, stopNote and sampleNote, "; "
// apart: the ERROR comes first.
func (r statusRow) noteCell() string {
	notes := slices.DeleteFunc([]string{r.diskNote(), r.note, r.stopNote(), r.sampleNote()},
		func(n string) bool { return n == "" })
	return strings.Join(notes, "; ")
}

// diskNote is the ERROR of a row whose tracing the disk limit stopped
// (decision #85), "" for any other: the drive is at the ceiling now, or it
// is not and the session is still ended for it. A tracer from before
// end_detail says no numbers.
func (r statusRow) diskNote() string {
	s := r.st.Session
	ended := s != nil && r.st.State == k8s.AttachEnded && s.EndReason == schema.EndDiskLimit
	switch {
	case r.st.DiskError != "":
		return "ERROR: no trace is written: " + r.st.DiskError
	case ended && s.EndDetail != "":
		return "ERROR: tracing stopped: " + s.EndDetail
	case ended:
		return "ERROR: tracing stopped: disk limit reached"
	}
	return ""
}

// sampleNote says that a running session is too busy to record every read
// and write (decision #86); the rest it records as sums. A session within
// its budget gets no note.
func (r statusRow) sampleNote() string {
	s := r.st.Session
	if r.failed || r.st.State != k8s.AttachRunning || s == nil || s.Sampling == nil || !s.Sampling.Limited {
		return ""
	}
	return fmt.Sprintf("busy: sampling %.3g%% of connections, %.3g%% of file calls", s.Sampling.NetShare,
		s.Sampling.FileShare)
}

// stopNote says, for an ended or dead session, what ensure reads beyond
// the state and end reason (task 0l4): a reboot's SIGTERM and the
// operator's `iormesh stop` both end a run "stop", yet ensure restarts
// only the former (ensureDecide). It names the operator's stop, and an
// ended "stop" from a tracer that predates operator_stop, which ensure
// leaves too since it cannot tell; every other end, which ensure
// restarts, gets nothing, so the NOTE column stays narrow. -json already
// carries the field itself.
func (r statusRow) stopNote() string {
	s := r.st.Session
	if r.failed || s == nil || r.st.State != k8s.AttachEnded && r.st.State != k8s.AttachDead {
		return ""
	}
	switch {
	case s.OperatorStop != nil && *s.OperatorStop:
		return "stopped by operator: ensure leaves it"
	case s.OperatorStop == nil && r.st.State == k8s.AttachEnded && s.EndReason == schema.EndStop:
		return "stop origin unknown (tracer predates operator_stop): ensure leaves it"
	}
	return ""
}

// cells are a row's state, end reason, ends-by, version and ready/ count
// as the table shows them: "-" where the column does not apply, "unknown"
// where the tracer did not say (a state.json from before the version
// field, an image from before -status).
func (r statusRow) cells() (state, reason, endsBy, ver, ready string) {
	state, reason, endsBy, ver, ready = r.st.State, "-", "-", "-", "-"
	if r.failed {
		return "error", reason, endsBy, ver, ready
	}
	if state == "" {
		state = "unknown"
	}
	if s := r.st.Session; s != nil {
		ver = "unknown"
		if s.Version != "" {
			ver = s.Version
		}
		if state == k8s.AttachEnded && s.EndReason != "" {
			reason = s.EndReason
		}
		if state == k8s.AttachRunning && !s.EndsBy.IsZero() {
			endsBy = s.EndsBy.UTC().Format(time.RFC3339)
		}
	}
	if r.st.ReadySegments < 0 {
		ready = "unknown"
	} else if state != "none" {
		ready = strconv.Itoa(r.st.ReadySegments)
	}
	return state, reason, endsBy, ver, ready
}
