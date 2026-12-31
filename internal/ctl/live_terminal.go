package ctl

import (
	"context"
	"errors"
	"io"

	"git.buetow.org/iormesh/internal/tui"
	"git.buetow.org/iormesh/internal/viewmodel"
)

// The live session keeps the project set chosen at startup. A second
// build opened by a form must never silently change the browser's scope.
type sharedTerminal struct {
	*tuiBackend
	live *liveController
}

func (b *sharedTerminal) Run(ctx context.Context, args []string, pw string, out, errOut io.Writer) int {
	return b.live.Run(ctx, args, pw, out, errOut)
}

func (b *sharedTerminal) Load(args []string) (viewmodel.Model, error) {
	f, err := parseTUIFlags(args, b.e)
	if err != nil {
		return viewmodel.Model{}, err
	}
	c := b.live.cfg
	if f.registry != c.registry || f.build.projects.String() != c.projects.String() || f.build.store != c.store || f.build.builds != c.builds || f.build.namespace != "" || f.build.windowed {
		return viewmodel.Model{}, errors.New("start a separate TUI to change the live project set")
	}
	return loadModel(b.e, c.buildFlags)
}

func (l *liveController) Watch() (tui.LiveState, <-chan struct{}) {
	s, ch := l.watch()
	v := tui.LiveState{Draft: s.Draft, DraftID: s.DraftID, URL: l.url, Hosts: s.Hosts, States: s.States, Job: s.Job,
		Paused: s.Paused, Sync: s.Sync, Revision: s.Revision, Checked: s.Checked, Error: s.StatusError,
		BuildError: s.BuildError, Interval: s.Interval, Selection: s.Selection,
		Focus: s.Focus, Project: s.FocusProject, Origin: s.Origin}
	for _, j := range s.Activity {
		v.Log = append(v.Log, tui.LiveJob{Title: j.Title, State: j.State, Source: j.Source, Output: j.Output})
	}
	return v, ch
}

func (l *liveController) Control(ctx context.Context, op, host, project string) error {
	if op == "browser" {
		if l.backend.e.opener == nil {
			return errNoOpener
		}
		return l.backend.e.opener(l.url)
	}
	return l.perform(ctx, liveAction{Action: op, Target: host, Project: project}, "Terminal")
}
