package ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/repo"
	"ramus/internal/git/run"
	"ramus/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// gitLogState is the command log's view of every git command the app ran
// in the repository, reads included, as the runner's journal keeps them.
type gitLogState struct {
	// mode is which log shows: 0 actions and writes, 1 every git command.
	mode    int
	recs    []run.Record // oldest first
	version uint64
	loading bool
	// from is the repository the read loading was asked of: one closed
	// since, as on Trust, never answers it.
	from   *repo.Repository
	list   ui.ListState
	chosen int // newest first; -1 none
	out    ui.ListState
	// lines are the output of the record shown, split once.
	lines []string
	shown run.Record
}

// loadGitLog reads the journal again when it has moved on.
func (a *App) loadGitLog(t *tab) {
	gl := &t.gitLog
	v, r := t.s.CommandsVersion(), t.s.Repo
	if r == nil || gl.loading && gl.from == r || v == gl.version && gl.recs != nil {
		return
	}
	gl.loading, gl.from = true, r
	t.s.GitCommands(func(recs []run.Record) {
		if gl.from != r {
			return // a later read was asked
		}
		gl.loading, gl.version = false, v
		// Keep the same record chosen as newer ones come in above it.
		var was *run.Record
		if k := len(gl.recs) - 1 - gl.chosen; gl.chosen >= 0 && k >= 0 && k < len(gl.recs) {
			was = &gl.recs[k]
		}
		gl.chosen = -1
		for k := range recs {
			if was != nil && sameRecord(&recs[k], was) {
				gl.chosen = len(recs) - 1 - k
			}
		}
		gl.recs = recs
	})
}

func (a *App) gitLogView(t *tab) {
	c := ui.Current()
	th := c.Theme()
	gl := &t.gitLog
	a.loadGitLog(t)
	recs := gl.recs
	n := len(recs)
	gl.list.Selected = &gl.chosen
	gl.list.Label = func(i int) string { r := &recs[n-1-i]; return locales.GitLogRowLabel(r.Short, recordStatus(r)) }
	// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep t.listW in a *ui.Signal and pass it
	ui.Split(&t.listW, func() {
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		// TODO(mygo 1.0): .Rows is not in 1.0: see docs/ui/migration.md
		ui.List(&gl.list, n).Rows(func(row ui.ListRow) {
			r, k := &recs[n-1-row.Index], rowInk(row)
			ui.Column().Style(style.Padding(rowTallPadY, insetX)).Children(func() {
				ui.Row().Style(style.Gap(spaceM)).Children(func() {
					ui.Text(r.Short).Style(style.Font("monospace"), style.FontSize(textSmall), style.SingleLine(true), style.Grow(1))
					// TODO(mygo 1.0): .TextColor(recordColor(k, r)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(recordStatus(r)).Style(style.FontSize(textSmall), style.TextColor(recordColor(k, r)))
				})
				// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(r.Started.Format(time.TimeOnly)).Style(style.FontSize(textSmall), style.TextColor(k.Muted))
			})
		}).Label(locales.GitLogCommandsRun()).Style(style.Width(style.Fill), style.Height(style.Fill))
	}, func() {
		k := n - 1 - gl.chosen
		if gl.chosen < 0 || k < 0 || k >= n {
			return
		}
		r := &recs[k]
		if !sameRecord(r, &gl.shown) {
			gl.shown = *r
			gl.lines = strings.Split(strings.TrimSuffix(r.Stdout, "\n"), "\n")
			if r.Stdout == "" {
				gl.lines = nil
			}
		}
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(spaceL), style.Gap(spaceM)).Children(func() {
			ui.Text(r.Line).Style(style.Font("monospace"), style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted)).Selectable()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if r.Err != "" {
				// TODO(mygo 1.0): .TextColor(recordColor(plainInk(th), r)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(r.Err).Style(style.TextColor(recordColor(plainInk(th), r))).Selectable()
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if r.Stderr != "" {
				ui.Text(strings.TrimSpace(r.Stderr)).Style(style.Font("monospace"), style.FontSize(textSmall)).Selectable()
			}
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			ui.List(&gl.out, len(gl.lines), func(i int) {
				ui.Text(gl.lines[i]).Style(style.Font("monospace"), style.FontSize(textSmall)).Selectable()
			}).Label(locales.GitLogOutput()).Style(style.Grow(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if more := r.StdoutLen - len(r.Stdout); r.StdoutLen > 0 && more > 0 {
				ui.Text(locales.GitLogBytesDropped(more)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
			}
		})
	}).Style(style.Width(style.Fill), style.Height(style.Fill))
}

// recordStatus is how a command ended, for the log.
func recordStatus(r *run.Record) string {
	switch {
	case r.Long:
		return locales.GitLogStarted()
	case r.Stopped:
		return locales.GitLogStopped()
	case r.Err != "" && r.Exit > 0:
		return locales.GitLogExit(r.Exit)
	case r.Err != "":
		return locales.GitLogFailed()
	}
	return r.Duration.Round(time.Millisecond).String()
}

func recordColor(k ink, r *run.Record) style.Color {
	// Exit 1 is how config --get, merge-base --is-ancestor and diff
	// --quiet answer no, which the engine asks all the time.
	if r.Err != "" && !r.Stopped && r.Exit != 1 {
		return k.Danger
	}
	return k.Muted
}

func sameRecord(a, b *run.Record) bool { return a.Started.Equal(b.Started) && a.Line == b.Line }
