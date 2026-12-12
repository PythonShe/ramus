package ui

import (
	"bytes"
	"strconv"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/diff"
	"ramus/internal/session"
	"ramus/locales"
)

// lineHistory is the history of a run of a file's lines, as git log -L
// follows them.
type lineHistory struct {
	// from and to are the lines asked for (1-based, inclusive) as the
	// work tree has them; 0 when none were.
	from, to int
	key      string
	// keyFor is HEAD's commit the history was read from: git log -L
	// follows the lines from HEAD only, so other refs moving, as a
	// background fetch moves them, change nothing it shows.
	keyFor  string
	loading bool
	log     *session.LineLog
	// keys are the log's commits' keys in the list, as their order.
	keys   []string
	err    string
	list   tableState
	chosen int
	shown  int // the commit whose patch res holds, -1 none
	res    session.PatchResult
	pv     patchView
	detail float32
}

// linesMode is the file view's mode that shows a line history.
const linesMode = 2

// lineRange is the run of lines a menu on blame row i acts on: the lines
// chosen, when i is one of them, else i alone; 1-based.
func (fs *fileState) lineRange(i int) (from, to int) {
	if !fs.bpicked.PeekHas(i) {
		return i + 1, i + 1
	}
	from, to = i, i
	for _, k := range fs.bpicked.PeekKeys() {
		from, to = min(from, k), max(to, k)
	}
	return from + 1, to + 1
}

// lineHistoryItem offers the history of the lines blame row i stands for.
func (a *App) lineHistoryItem(m *ui.Menu, t *tab, i int) {
	fs := &t.file
	from, to := fs.lineRange(i)
	m.Item(locales.FileHistoryLinesItem(to - from + 1)).OnClick(a.on(func() {
		fs.lines = lineHistory{from: from, to: to, chosen: -1, shown: -1, detail: 560}
		fs.blame = linesMode
	}))
}

// label names the lines a history follows.
func (lh *lineHistory) label() string {
	if lh.to == lh.from {
		return locales.FileHistoryLine(lh.from)
	}
	return locales.FileHistoryLines(lh.from, lh.to)
}

func (a *App) loadLineHistory(t *tab) {
	fs, lh := &t.file, &t.file.lines
	key := fs.path + "\x00" + strconv.Itoa(lh.from) + "\x00" + strconv.Itoa(lh.to)
	head := string(t.s.State.Head.OID)
	if lh.loading || key == lh.key && head == lh.keyFor {
		return
	}
	lh.key, lh.keyFor, lh.loading = key, head, true
	t.s.LineLog(fs.path, lh.from, lh.to, func(l *session.LineLog, err error) {
		if lh.key != key {
			return
		}
		lh.loading = false
		if reopened(err) {
			// Read again as shown next, the history shown staying.
			lh.key = ""
			return
		}
		var chosen []byte
		if lh.log != nil && lh.chosen >= 0 && lh.chosen < len(lh.log.Commits) {
			chosen = lh.log.Commits[lh.chosen].OID
		}
		lh.log, lh.keys, lh.err, lh.chosen, lh.shown = l, nil, "", -1, -1
		if err != nil {
			lh.err = errText(err)
			return
		}
		lh.keys = make([]string, len(l.Commits))
		for i, c := range l.Commits {
			lh.keys[i] = string(c.OID)
			if bytes.Equal(c.OID, chosen) {
				lh.chosen = i
			}
		}
		if lh.chosen < 0 && len(l.Commits) > 0 {
			lh.chosen = 0
		}
	})
}

// showLineChange parses the patch of the commit chosen in the line
// history, once it is another.
func (a *App) showLineChange(lh *lineHistory) {
	l := lh.log
	if l == nil || lh.chosen == lh.shown || lh.chosen < 0 || lh.chosen >= len(l.Commits) {
		return
	}
	lh.shown = lh.chosen
	p, err := diff.Parse(l.Patch(lh.chosen))
	lh.res = session.PatchResult{Parsed: p, Err: err}
	if err == nil {
		a.setPatch(&lh.pv, lh.res)
	}
}

func (a *App) lineHistoryView(t *tab) {
	lh := &t.file.lines
	a.keep(func() {
		if fileShown(t) {
			a.loadLineHistory(t)
		}
		a.showLineChange(lh)
	})
	// shown is what the view shows: why there is no history, none yet,
	// or the history read.
	// A history read again leaves the list as it is.
	type shown struct {
		err  string
		read bool
	}
	ui.DynamicOn(live(a, func() shown { return shown{lh.err, lh.log != nil} }), func(sh shown) {
		switch {
		case sh.err != "":
			errorMessage(sh.err)
		case !sh.read:
			loading("")
		default:
			a.lineCommits(t)
		}
	})
}

// lineCommits is the line history read: its commits beside the change of
// the one chosen.
func (a *App) lineCommits(t *tab) {
	lh := &t.file.lines
	a.split(&lh.detail, func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Show(a.when(func() bool { return lh.log != nil && lh.log.Limited }), func() {
				ui.Text(locales.FileHistoryLatest(session.MaxLineLog)).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Padding(0, insetX))
			})
			// A menu opened on a commit is built for the commit, at
			// whatever index the log read again has it.
			a.fileCommits(t, "lineHistory", &lh.list, &lh.chosen, func() []session.FileCommit {
				if lh.log == nil {
					return nil
				}
				return lh.log.Commits
			},
				func() []string { return lh.keys }, false).
				Label(locales.FileHistoryLineCommits()).Style(s.Grow(1))
		})
	}, func() {
		ui.Show(a.when(func() bool { return lh.shown >= 0 }), func() {
			a.patchBody(t, &lh.pv, func() session.PatchResult { return lh.res }, nil)
		})
	}).Reset(560).Style(s.Width(s.Fill), s.Height(s.Fill))
}
