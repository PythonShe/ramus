package ui

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/repo"
	"ramus/internal/git/run"
	"ramus/locales"
)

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
	chosen int // newest first; -1 none
	// scroll and outScroll are where the list of commands and the output
	// of the one shown were scrolled: the log is made anew as its page
	// or its mode shows again, the output for each command shown.
	scroll    *ui.ScrollState
	outScroll keptScroll[recKey]
}

// recKey names a record in the list: a command is known by when it
// started and what it ran, as sameRecord tells them.
type recKey struct {
	started int64
	line    string
}

func keyOfRecord(r run.Record) recKey { return recKey{r.Started.UnixNano(), r.Line} }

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

// gitLogPoll is how often the log looks whether git ran a command: the
// journal tells no one, and a command run with nothing else changing,
// as a read the user does not see, would show only with the next change.
const gitLogPoll = 250 * time.Millisecond

func (a *App) gitLogView(t *tab) {
	gl := &t.gitLog
	a.keep(func() { a.loadGitLog(t) })
	// An atomic read while the log shows; read again once it moved.
	c := ui.Current()
	var stop func()
	var poll func()
	poll = func() {
		if !gl.loading && t.s.CommandsVersion() != gl.version {
			a.changed()
		}
		stop = c.After(gitLogPoll, poll)
	}
	stop = c.After(gitLogPoll, poll)
	ui.OnCleanup(func() { stop() })
	if gl.scroll == nil {
		gl.scroll = ui.NewScrollState()
	}
	// The records newest first, as the list shows them, made again only
	// as the journal is read again, not on every change of the app's
	// state.
	var (
		newest []run.Record
		keys   []recKey
		of     []run.Record
	)
	read := func() {
		if len(gl.recs) == len(of) && (len(of) == 0 || &gl.recs[0] == &of[0]) {
			return
		}
		of = gl.recs
		newest, keys = make([]run.Record, len(of)), make([]recKey, len(of))
		for i, r := range of {
			newest[len(of)-1-i] = r
			keys[len(of)-1-i] = keyOfRecord(r)
		}
	}
	items := live(a, func() []run.Record { read(); return newest })
	sel := chosenKey(a, &gl.chosen, live(a, func() []recKey { read(); return keys }))
	a.split(&t.listW, func() {
		var list ui.Element
		l := ui.List(items, keyOfRecord, func(r run.Record, row ui.ListRow) {
			k := rowInk(row, &list)
			ui.Column().Style(s.Padding(rowTallPadY, insetX)).Children(func() {
				ui.Row().Style(s.Gap(spaceM)).Children(func() {
					ui.Text(r.Short).Style(s.Font("monospace"), s.FontSize(textSmall), s.SingleLine(true), s.Grow(1))
					ui.Text(recordStatus(&r)).Style(s.FontSize(textSmall), s.TextColor(recordColor(k, &r)))
				})
				ui.Text(r.Started.Format(time.TimeOnly)).Style(s.FontSize(textSmall), s.TextColor(k.Muted))
			})
		}).Select(sel).RowLabel(func(r run.Record) string { return locales.GitLogRowLabel(r.Short, recordStatus(&r)) }).
			Label(locales.GitLogCommandsRun()).Style(s.Width(s.Fill), s.Height(s.Fill))
		list = l.Element
		l.TrackScroll(gl.scroll)
		keepTop(l, items, keyOfRecord)
	}, func() {
		ui.DynamicOn(live(a, func() run.Record {
			k := len(gl.recs) - 1 - gl.chosen
			if gl.chosen < 0 || k < 0 || k >= len(gl.recs) {
				return run.Record{}
			}
			return gl.recs[k]
		}), func(r run.Record) {
			if r.Line == "" {
				return
			}
			// Split once, as the record shown is made.
			var lines []int
			text := strings.Split(strings.TrimSuffix(r.Stdout, "\n"), "\n")
			if r.Stdout != "" {
				lines = make([]int, len(text))
				for i := range lines {
					lines[i] = i
				}
			}
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(spaceL), s.Gap(spaceM)).Children(func() {
				ui.Text(r.Line).Style(s.Font("monospace"), s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted)).Selectable()
				if r.Err != "" {
					ui.Text(r.Err).Style(s.TextColor(recordColor(plainInk(), &r))).Selectable()
				}
				if r.Stderr != "" {
					ui.Text(strings.TrimSpace(r.Stderr)).Style(s.Font("monospace"), s.FontSize(textSmall)).Selectable()
				}
				ui.List(lines, func(i int) int { return i }, func(i int, _ ui.ListRow) {
					ui.Text(text[i]).Style(s.Font("monospace"), s.FontSize(textSmall)).Selectable()
				}).Label(locales.GitLogOutput()).Style(s.Grow(1)).TrackScroll(gl.outScroll.at(keyOfRecord(r)))
				if more := r.StdoutLen - len(r.Stdout); r.StdoutLen > 0 && more > 0 {
					ui.Text(locales.GitLogBytesDropped(more)).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
				}
			})
		})
	}).Style(s.Width(s.Fill), s.Height(s.Fill))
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

// recordColor is the color of how command r ended, on a row of ink k: a
// binding, for s.TextColor.
func recordColor(k ink, r *run.Record) func() s.Color {
	// Exit 1 is how config --get, merge-base --is-ancestor and diff
	// --quiet answer no, which the engine asks all the time.
	if r.Err != "" && !r.Stopped && r.Exit != 1 {
		return k.Danger
	}
	return k.Muted
}

func sameRecord(a, b *run.Record) bool { return a.Started.Equal(b.Started) && a.Line == b.Line }
