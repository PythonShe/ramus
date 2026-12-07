package ui

import (
	"bytes"
	"encoding/hex"
	"strconv"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/diff"
	"ramus/internal/git/redact"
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
	err     string
	list    tableState
	chosen  int
	shown   int // the commit whose patch res holds, -1 none
	res     session.PatchResult
	pv      patchView
	detail  float32
}

// linesMode is the file view's mode that shows a line history.
const linesMode = 2

// lineRange is the run of lines a menu on blame row i acts on: the lines
// chosen, when i is one of them, else i alone; 1-based.
func (fs *fileState) lineRange(i int) (from, to int) {
	if !fs.bpicked.Has(i) {
		return i + 1, i + 1
	}
	from, to = i, i
	for k := range fs.bpicked.All() {
		from, to = min(from, k), max(to, k)
	}
	return from + 1, to + 1
}

// lineHistoryItem offers the history of the lines blame row i stands for.
func (a *App) lineHistoryItem(m *ui.Menu, t *tab, i int) {
	fs := &t.file
	from, to := fs.lineRange(i)
	if m.Item(locales.FileHistoryLinesItem(to - from + 1)).Chosen() {
		fs.lines = lineHistory{from: from, to: to, chosen: -1, shown: -1, detail: 560}
		fs.blame = linesMode
	}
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
		lh.log, lh.err, lh.chosen, lh.shown = l, "", -1, -1
		if err != nil {
			lh.err = errText(err)
			return
		}
		for i, c := range l.Commits {
			if bytes.Equal(c.OID, chosen) {
				lh.chosen = i
			}
		}
		if lh.chosen < 0 && len(l.Commits) > 0 {
			lh.chosen = 0
		}
	})
}

func (a *App) lineHistoryView(t *tab) {
	fs, lh := &t.file, &t.file.lines
	a.loadLineHistory(t)
	switch {
	case lh.err != "":
		errorMessage(lh.err)
		return
	case lh.log == nil:
		loading("")
		return
	}
	l := lh.log
	if lh.chosen != lh.shown && lh.chosen >= 0 && lh.chosen < len(l.Commits) {
		lh.shown = lh.chosen
		p, err := diff.Parse(l.Patch(lh.chosen))
		lh.res = session.PatchResult{Parsed: p, Err: err}
		if err == nil {
			a.setPatch(&lh.pv, lh.res)
		}
	}
	// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep lh.detail in a *ui.Signal and pass it
	// TODO(mygo 1.0): SplitReset is a split's .Reset in 1.0, called before Style
	ui.Split(&lh.detail, func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if l.Limited {
				ui.Text(locales.FileHistoryLatest(session.MaxLineLog)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Padding(0, insetX))
			}
			cs := l.Commits
			now := a.Now()
			lh.list.Selected = &lh.chosen
			// A menu opened on a commit is built again for the item chosen,
			// by then perhaps at another index as the log was read again.
			lh.list.Key = func(i int) any { return string(cs[i].OID) }
			keepTop(&lh.list.ListState)
			lh.list.Label = func(i int) string {
				return locales.FileHistoryCommit(redact.Control(cs[i].Subject), redact.Control(cs[i].Author), ago(now, cs[i].Time))
			}
			lh.list.CellMenu = func(m *ui.Menu, i, _ int) {
				fc := cs[i]
				if m.Item(locales.FileHistoryShowInHistory()).Chosen() {
					t.sel = "history"
					a.chooseCommit(t, fc.OID)
				}
				if m.Item(locales.CommonCopyHash()).Chosen() {
					a.clip = hex.EncodeToString(fc.OID)
				}
				a.commitItems(m, t, fc.OID, fc.Merges)
			}
			a.savedTable("lineHistory", &lh.list, commitColumns(), len(cs), func(i, col int) {
				fileCommitCell(lh.list.ink(i), cs[i], fs.path, now, col)
			}).Label(locales.FileHistoryLineCommits()).Style(style.Grow(1))
		})
	}, func() {
		if lh.shown < 0 {
			return
		}
		a.patchBody(t, &lh.pv, lh.res, nil)
	}).SplitReset(560).Style(style.Width(style.Fill), style.Height(style.Fill))
}
