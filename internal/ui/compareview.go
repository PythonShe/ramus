package ui

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/diff"
	"ramus/internal/git/redact"
	"ramus/internal/session"
	"ramus/locales"
)

// maxCompareSide bounds a file read whole to unfold the lines around the
// changes of a comparison.
const maxCompareSide = 4 << 20

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// compareState is a comparison of two files or folders outside any
// repository, as ramus diff asks for.
type compareState struct {
	open     bool
	old, new string
	// name is the file git's copies old and new are of, and labels name
	// their sides, when git difftool asked; see CompareNamed.
	name   string
	labels []string
	// dir is set once both sides are known to be folders.
	dir     bool
	loading bool
	// pending waits for git to be found.
	pending bool
	err     string
	list    *diff.Compared
	rows    ui.ListState
	chosen  int
	split   float32
	key     compareKey
	patch   session.PatchResult
	pv      patchView
	pager   patchPager
	// patchLoading is set while the pager's next step is read.
	patchLoading bool
	// ctx is the comparison's, which cancel ends as it closes; patchCtx
	// is the reading of key's patch, which patchCancel ends as another
	// file is shown.
	ctx         context.Context
	cancel      context.CancelFunc
	patchCtx    context.Context
	patchCancel context.CancelFunc
	// closed runs once the comparison is closed, for a tool that waits.
	closed func()
}

// compareKey is the patch shown, to read it again when it changes.
type compareKey struct {
	old, new string
	ws       diff.Whitespace
}

// Compare shows what differs between old and new, absolute paths to two
// files or two folders. closed, when set, runs once it is closed.
func (a *App) Compare(old, new string, closed func()) {
	a.CompareNamed(old, new, "", nil, closed)
}

// CompareNamed is Compare of git's copies of the file named name, whose
// paths say nothing to the user: the file's name and labels, its two
// sides' names when there are two, are shown in their place.
func (a *App) CompareNamed(old, new, name string, labels []string, closed func()) {
	a.stopCompare()
	if len(labels) != 2 {
		labels = nil
	}
	a.compareUI = compareState{open: true, old: old, new: new, name: name, labels: labels, chosen: -1, split: 320, loading: true, closed: closed}
	if a.Runner == nil {
		a.compareUI.pending = true
		return
	}
	a.startCompare()
}

func (a *App) startCompare() {
	cs := &a.compareUI
	cs.pending = false
	ctx, cancel := context.WithCancel(context.Background())
	cs.ctx, cs.cancel = ctx, cancel
	old, new, r, update := cs.old, cs.new, a.Runner, a.Update
	a.goWork(nil, func() {
		oi, err1 := os.Stat(old)
		ni, err2 := os.Stat(new)
		var list *diff.Compared
		var err error
		switch {
		case err1 != nil:
			err = err1
		case err2 != nil:
			err = err2
		case oi.IsDir() != ni.IsDir():
			err = errors.New(locales.CompareNotSameKind(filepath.Base(old), filepath.Base(new)))
		case oi.IsDir():
			list, err = diff.CompareFolders(ctx, r, old, new, 0)
		}
		update(func() {
			if ctx.Err() != nil {
				return
			}
			cs.loading, cs.list = false, list
			cs.dir = list != nil
			if err != nil {
				cs.err = errText(err)
			}
			if list != nil && list.Len() > 0 {
				cs.chosen = 0
			}
		})
	})
}

func (a *App) stopCompare() {
	cs := &a.compareUI
	if cs.cancel != nil {
		cs.cancel()
		cs.cancel = nil
	}
	if cs.closed != nil {
		done := cs.closed
		cs.closed = nil
		done()
	}
}

// comparedFiles is the pair of files the comparison shows now, "" for a
// side that does not exist.
func (cs *compareState) comparedFiles() (string, string, bool) {
	if !cs.dir {
		return cs.old, cs.new, cs.err == "" && !cs.loading
	}
	if cs.list == nil || cs.chosen < 0 || cs.chosen >= cs.list.Len() {
		return "", "", false
	}
	side := func(root, rel string) string {
		if rel == "" {
			return ""
		}
		return filepath.Join(root, filepath.FromSlash(rel))
	}
	return side(cs.old, cs.list.Old(cs.chosen)), side(cs.new, cs.list.New(cs.chosen)), true
}

func (a *App) loadComparePatch(cs *compareState) {
	old, new, ok := cs.comparedFiles()
	key := compareKey{old, new, diff.Whitespace(a.diffOpts().ws)}
	if !ok || cs.key == key || a.Runner == nil {
		return
	}
	if cs.key.old != key.old || cs.key.new != key.new {
		cs.pager = patchPager{}
	}
	cs.key, cs.patch = key, session.PatchResult{}
	if cs.patchCancel != nil {
		cs.patchCancel()
	}
	parent := cs.ctx
	if parent == nil {
		parent = context.Background()
	}
	cs.patchCtx, cs.patchCancel = context.WithCancel(parent)
	a.readComparePatch(cs, key)
}

// readComparePatch reads the pager's next step of the patch for key.
func (a *App) readComparePatch(cs *compareState, key compareKey) {
	r, update := a.Runner, a.Update
	max, sideMax := cs.pager.max(), cs.pager.sides()
	if sideMax == 0 {
		sideMax = maxCompareSide
	}
	cs.patchLoading = true
	ctx := cs.patchCtx
	a.goWork(nil, func() {
		res := session.PatchResult{}
		p, err := diff.ComparePatch(ctx, r, key.old, key.new, key.ws, max)
		res.Truncated, res.Err = p.Truncated, err
		if err == nil {
			res.Parsed, res.Err = diff.Parse(p.Text)
		}
		if res.Err == nil && !p.Truncated {
			o, ok1 := readSide(key.old, sideMax)
			n, ok2 := readSide(key.new, sideMax)
			res.Old, res.New, res.HasSides = o, n, ok1 && ok2
			res.SidesTooLarge = !res.HasSides && (o == nil && key.old != "" || n == nil && key.new != "")
		}
		update(func() {
			// A read stopped as another file was chosen may hand back its
			// error once this one is chosen again: its context, made for
			// each read of a key, tells it from the read now wanted.
			if cs.key != key || cs.patchCtx != ctx {
				return
			}
			cs.patch = res
			a.setPatch(&cs.pv, res)
			if cs.pager.more(res) {
				a.readComparePatch(cs, key)
				return
			}
			cs.patchLoading = false
		})
	})
}

// readSide is a file read whole, when it is at most max bytes; none for
// "".
func readSide(path string, max int) ([]byte, bool) {
	if path == "" {
		return nil, true
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, int64(max)+1))
	if err != nil || len(data) > max {
		return nil, false
	}
	return data, true
}

func (a *App) compareView() {
	cs := &a.compareUI
	if !cs.open {
		if cs.cancel != nil || cs.closed != nil {
			a.stopCompare()
		}
		return
	}

	a.loadComparePatch(cs)
	a.toolFrame(&cs.open, func(box ui.Element) {
		box.Gap(spaceL).Padding(dialogPad, 0).Children(func() {
			ui.Column().Style(s.Padding(0, dialogPad), s.Gap(space2XS)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if cs.name != "" {
					ui.Text(redact.Control(cs.name)).Style(s.FontWeight(s.Bold), s.SingleLine(true)).Selectable()
					if cs.labels != nil {
						ui.Text(locales.CompareSides(redact.Control(cs.labels[0]), redact.Control(cs.labels[1]))).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
					}
					return
				}
				ui.Text(locales.CompareTitle()).Style(s.FontWeight(s.Bold))
				// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				for _, p := range []string{cs.old, cs.new} {
					ui.Text(redact.Control(p)).Style(s.Font("monospace"), s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Selectable()
				}
			})
			a.diffBar(false, func() {
				// TODO(mygo 1.0): this handler changes cs.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.PrimaryButton(locales.CommonClose()).OnClick(func() {
					cs.open = false
				})
			})
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case cs.err != "":
				ui.Text(cs.err).Style(s.TextColor(s.Palette.Danger), s.Padding(spaceL, dialogPad)).Selectable()
			case cs.loading:
				loading("")
			case cs.dir:
				// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep cs.split in a *ui.Signal and pass it
				// TODO(mygo 1.0): SplitReset is a split's .Reset in 1.0, called before Style
				ui.Split(&cs.split, func() { a.comparedList(cs) }, func() { a.comparedPatch(cs) }).SplitReset(320).Style(s.Width(s.Fill), s.Height(s.Fill))
			default:
				a.comparedPatch(cs)
			}
		})
	})
}

func (a *App) comparedList(cs *compareState) {
	l := cs.list
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		if l.Len() == 0 {
			emptyState(locales.CompareNoDifferences())
			return
		}
		count := locales.CompareFilesDiffer(l.Len())
		if l.Truncated {
			count = locales.CompareFirstFilesDiffer(l.Len())
		}
		ui.Text(count).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Padding(rowPadY, insetX))
		name := func(i int) string {
			switch {
			case l.Old(i) == "":
				return l.New(i)
			case l.New(i) == "" || l.Old(i) == l.New(i):
				return l.Old(i)
			}
			return l.Old(i) + " → " + l.New(i)
		}
		cs.rows.Selected = &cs.chosen
		cs.rows.Label = func(i int) string { return locales.CompareFileLabel(fileStatusWord(l.Status(i)), name(i)) }
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		// TODO(mygo 1.0): .Rows is not in 1.0: see docs/ui/migration.md
		ui.List(&cs.rows, l.Len()).Rows(func(r ui.ListRow) {
			i, k := r.Index, rowInk(r)
			ui.Row().Style(s.Padding(rowPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				// TODO(mygo 1.0): .TextColor(fileStatusColor(k, l.Status(i))) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(string(l.Status(i))).Style(s.Font("monospace"), s.FontSize(textSmall), s.Width(statusLetterSmallW), s.TextColor(fileStatusColor(k, l.Status(i))))
				p := l.New(i)
				if p == "" {
					p = l.Old(i)
				}
				fileIcon(p, k)
				shown, why := showPath(name(i))
				txt := pathLabel(shown).Style(s.Grow(1))
				if why != "" {
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					txt.TextColor(k.Warning).Tooltip(why)
				}
			})
		}).Label(locales.CompareDifferingFiles()).Style(s.Grow(1))
	})
}

func (a *App) comparedPatch(cs *compareState) {
	if _, _, ok := cs.comparedFiles(); !ok {
		emptyPane()
		return
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.pagerNotice(&cs.pager, cs.patch, cs.patchLoading, "", func() { a.readComparePatch(cs, cs.key) })
		a.patchBody(nil, &cs.pv, cs.patch, nil)
	})
}
