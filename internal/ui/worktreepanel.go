package ui

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/diff"
	"ramus/internal/git/redact"
	"ramus/internal/git/repo"
	"ramus/internal/session"
	"ramus/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// wtPanel is the worktree panel of a tab: the button beside the branch
// picker, and below it, live, what changed in each worktree against its
// HEAD, for watching what agents working there do. It only reads.
type wtPanel struct {
	open bool
	list ui.ListState
	// sums are the latest summaries by path of the worktrees watching
	// lists; stop ends the watch. A new list keeps those it still has,
	// so nothing blinks out as a worktree is added.
	sums     map[string]session.WorktreeSummary
	watching []repo.Worktree
	stop     func()
	expanded map[string]bool
	// file is the file whose patch shows in place of the list, nil none.
	file      *wtFile
	patch     session.PatchResult
	pv        patchView
	stopPatch func()
}

// wtFile is a file changed in a worktree, as the panel shows its patch.
type wtFile struct {
	worktree, name string
	f              session.WorktreeFile
}

// wtRow is a row of the panel: a worktree, or one of its files.
type wtRow struct {
	w    int
	file int // -1 for the worktree itself
	// key names the row in the list: the worktree's path, and the file's.
	key [2]string
}

const (
	wtPanelWidth  = 480
	wtPanelRows   = 14 // shown before the list scrolls
	wtPatchHeight = 440
)

// watch reads the worktrees again and again while the panel is open,
// starting over as the list of them changes.
func (p *wtPanel) watch(a *App, t *tab) {
	wts := t.s.State.Worktrees
	if p.stop != nil && slices.Equal(p.watching, wts) {
		return
	}
	if p.stop != nil {
		p.stop()
	}
	if p.sums == nil {
		p.sums = map[string]session.WorktreeSummary{}
	}
	for path := range p.sums {
		if !slices.ContainsFunc(wts, func(w repo.Worktree) bool { return w.Path == path }) {
			delete(p.sums, path)
		}
	}
	p.watching = wts
	p.stop = t.s.WatchWorktrees(wts, func(sum session.WorktreeSummary) {
		if reopened(sum.Err) {
			// The watch ended with the repository: watched again as shown
			// next, what it read before not taken for what is now.
			if p.stop != nil {
				p.stop()
				p.stop, p.watching = nil, nil
			}
			return
		}
		p.sums[sum.Path] = sum
		p.follow(a, t, sum)
	})
}

// follow reads the patch shown again when its file changed.
func (p *wtPanel) follow(a *App, t *tab, sum session.WorktreeSummary) {
	f := p.file
	if f == nil || f.worktree != sum.Path {
		return
	}
	for _, g := range sum.Files {
		if g.Path == f.f.Path {
			if !g.Changed.Equal(f.f.Changed) || g.Added != f.f.Added || g.Removed != f.f.Removed {
				f.f = g
				p.readPatch(a, t)
			}
			return
		}
	}
}

// halt stops reading: the panel closed, or its tab is not shown.
func (p *wtPanel) halt() {
	if p.stop != nil {
		p.stop()
		p.stop, p.watching = nil, nil
	}
	if p.stopPatch != nil {
		p.stopPatch()
		p.stopPatch = nil
	}
	p.file = nil
	p.pv.stale.set()
}

// show shows the patch of a file in place of the list.
func (p *wtPanel) show(a *App, t *tab, w repo.Worktree, f session.WorktreeFile) {
	p.file = &wtFile{worktree: w.Path, name: redact.Control(filepath.Base(w.Path)), f: f}
	// The patch shown goes: its pictures need not take their turn.
	p.pv.stale.set()
	p.patch, p.pv = session.PatchResult{}, patchView{}
	p.readPatch(a, t)
}

func (p *wtPanel) readPatch(a *App, t *tab) {
	if p.stopPatch != nil {
		p.stopPatch()
	}
	f := p.file
	p.stopPatch = t.s.WorktreePatch(f.worktree, f.f.Path, f.f.Untracked, func(res session.PatchResult) {
		if p.file == f && reopened(res.Err) {
			// Read again once open, the patch shown staying till then.
			a.askAgain(t, func() {
				if p.file == f {
					p.readPatch(a, t)
				}
			})
			return
		}
		if p.file == f {
			p.patch = res
			a.setPatch(&p.pv, res)
		}
	})
}

// keepPanel stops the panel of tab t reading once it is closed or its
// tab is not the one shown. While Trust opens the repository again, which
// ends the watch, and until it reads the worktrees again (with the
// status), the panel stays open, to watch again once it has.
func (a *App) keepPanel(t *tab) {
	p := &t.wtp
	gone := len(t.s.State.Worktrees) == 0 && t.s.State.Status != nil
	if (p.stop != nil || p.open) && (!p.open || a.current() != t || gone) {
		p.open = false
		p.halt()
	}
}

// worktreeButton opens the worktree panel, beside the branch picker,
// once the worktrees are read: with one, the panel is where a second is
// made.
func (a *App) worktreeButton(t *tab) {
	c := ui.Current()
	p := &t.wtp
	if len(t.s.State.Worktrees) == 0 {
		return
	}
	label := locales.WorktreePanel()
	var b ui.Element
	ui.Toolbar(func() {
		b = iconButton(glyphs().worktrees, label)
		if b.Clicked() {
			p.open = !p.open
		}
	}).Label(label)
	if !p.open {
		return
	}
	p.watch(a, t)
	var act func()
	// TODO(mygo 1.0): ui.Popover takes a signal in 1.0, not a pointer: keep p.open in a *ui.Signal and pass it
	ui.Popover(b, &p.open, func() {
		ui.Column().Style(style.Width(wtPanelWidth), style.Gap(spaceS)).Children(func() {
			if p.file != nil {
				a.wtPatchView(p)
				return
			}
			act = a.wtList(t, p)
			ui.Divider()
			// As the branch picker's New Branch: a row of the panel, its
			// text where the worktrees' names start.
			th := c.Theme()
			nw := ui.ButtonBase().Style(style.Padding(rowPadY, spaceS, rowPadY, spaceS+markW+spaceS), style.Radius(th.Radius), style.Width(style.Fill), style.Justify(style.Start)).
				Disabled(t.s.Queue == nil)
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if nw.Hovered() && t.s.Queue != nil {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				nw.Background(style.Palette.SurfaceHover)
			}
			nw.Children(func() { ui.Text(locales.PaletteNewWorktree()) })
			// TODO(mygo 1.0): this handler changes act, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			nw.OnClick(func() {
				act = func() {
					p.open = false
					a.openNewWorktree(t)
				}
			})
		})
	})
	if act != nil {
		act()
	}
}

// wtList is the panel's list: each worktree with what changed there,
// and the files of those expanded. It returns what was clicked, to run
// once the panel is built.
func (a *App) wtList(t *tab, p *wtPanel) (act func()) {
	wts := t.s.State.Worktrees
	var rows []wtRow
	for i, w := range wts {
		if w.Bare {
			continue
		}
		rows = append(rows, wtRow{i, -1, [2]string{w.Path}})
		if p.expanded[w.Path] {
			for j, f := range p.sums[w.Path].Files {
				rows = append(rows, wtRow{i, j, [2]string{w.Path, f.Path}})
			}
		}
	}
	now := a.Now()
	// A menu opened on a worktree is built again for the item chosen, by
	// then perhaps at another index as files came and went above it.
	p.list.Key = func(i int) any { return rows[i].key }
	keepTop(&p.list)
	// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
	// TODO(mygo 1.0): .Height(float32(min(len(rows), wtPanelRows) * rowHeight)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.List(&p.list, len(rows), func(i int) {
		r := rows[i]
		w := wts[r.w]
		sum, read := p.sums[w.Path]
		if r.file >= 0 {
			f := sum.Files[r.file]
			// TODO(mygo 1.0): this handler changes act, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			wtFileRow(f).OnClick(func() {
				act = func() { p.show(a, t, w, f) }
			})
			return
		}
		row, open := wtWorktreeRow(w, sum, read, p.expanded[w.Path], now)
		// The sidebar's menu of a worktree, which closes the panel for
		// what it opens.
		row.ContextMenu(func(m *ui.Menu) {
			var pick func()
			a.worktreeItems(m, t, w, r.w == 0, &pick)
			if pick != nil {
				act = func() {
					p.open = false
					pick()
				}
			}
		})
		switch {
		case open:
			act = func() { a.openWorktree(t, w) }
		case row.Clicked():
			act = func() {
				if p.expanded == nil {
					p.expanded = map[string]bool{}
				}
				p.expanded[w.Path] = !p.expanded[w.Path]
			}
		}
	}).Label(locales.WorktreePanelList()).Style(style.Width(style.Fill), style.Height(float32(min(len(rows), wtPanelRows)*rowHeight)))
	return act
}

// wtWorktreeRow is a worktree in the panel: its name and branch, how
// many files and lines changed there, and when; open reports its Open
// button clicked.
func wtWorktreeRow(w repo.Worktree, sum session.WorktreeSummary, read, expanded bool, now time.Time) (row ui.Element, open bool) {
	c := ui.Current()
	th := c.Theme()
	name := redact.Control(filepath.Base(w.Path))
	row = ui.Row().Style(style.Height(rowHeight), style.Padding(0, spaceS), style.Gap(spaceS), style.Align(style.Center), style.Radius(th.Radius), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(locales.WorktreePanelShowFiles(name))
	if row.Hovered() {
		row.Background(style.Palette.SurfaceHover)
	}
	row.Children(func() {
		ui.Icon(disclosure(expanded)).Style(style.FontSize(iconSmall), style.TextColor(style.Palette.TextMuted), style.Width(markW))
		n := ui.Text(name).Style(style.SingleLine(true), style.Shrink(1)).TruncateMiddle()
		if w.Current {
			// TODO(mygo 1.0): .Bold is an attribute now: put s.Bold(…) in the element's Style, given a signal or a function of the state
			n.Bold()
		}
		branch := ""
		switch {
		case w.Branch != "":
			branch = redact.Control(strings.TrimPrefix(w.Branch, "refs/heads/"))
		case w.Head != "":
			branch = locales.WorktreeDetachedAt(w.Head[:min(10, len(w.Head))])
		}
		ui.Text(branch).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Shrink(2)).TruncateMiddle()
		ui.Spacer()
		switch {
		case w.Prunable:
			ui.Text(locales.WorktreeFolderMissing()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Warning))
		case !read:
			ui.Spinner().Size(12, 12).Label(locales.CommonLoading())
		case sum.Err != nil:
			ui.Text(errText(sum.Err)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger), style.SingleLine(true), style.MaxWidth(160)).Tooltip(errText(sum.Err))
		default:
			if sum.Changes > 0 {
				ui.Text(locales.WorktreePanelFiles(sum.Changes)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
				lineCounts(sum.Added, sum.Removed)
			}
			when := ago(now, sum.Active)
			col := style.Palette.TextMuted
			if sum.Busy {
				when, col = locales.WorktreePanelChangingNow(), style.Palette.Accent
			}
			ui.Text(when).Style(style.FontSize(textSmall), style.TextColor(col), style.SingleLine(true))
		}
		if !w.Current && !w.Prunable {
			// In a toolbar: no face until the pointer is on it.
			ui.Toolbar(func() {
				b := ui.Button("").Label(locales.WorktreePanelOpenLabel(name)).Tooltip(locales.WorktreePanelOpenInTab()).Style(style.Padding(0, spaceXS))
				b.Children(func() {
					ui.Icon(glyphs().external).Style(style.FontSize(iconMedium), style.TextColor(style.Palette.TextMuted))
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				open = b.Clicked()
			}).Label(locales.WorktreePanelOpenLabel(name))
		}
	})
	return row, open
}

// wtFileRow is a file changed in a worktree, under it in the panel.
func wtFileRow(f session.WorktreeFile) ui.Element {
	c := ui.Current()
	th := c.Theme()
	shown, _ := showPath(f.Path)
	st := byte('M')
	switch {
	case f.Untracked:
		st = 'A'
	case f.Deleted:
		st = 'D'
	}
	lines := diff.Lines{Added: uint32(f.Added), Deleted: uint32(f.Removed), Binary: f.Binary, Known: true}
	row := ui.Row().Style(style.Height(rowHeight), style.Padding(0, spaceS, 0, spaceS+markW+spaceS), style.Gap(spaceS), style.Align(style.Center), style.Radius(th.Radius), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(fileLabel(fileStatusWord(st), shown, lines))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if row.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(style.Palette.SurfaceHover)
	}
	row.Children(func() {
		ui.Text(string(st)).Style(style.Font("monospace"), style.FontSize(textSmall), style.Width(statusLetterSmallW), style.TextColor(fileStatusColor(plainInk(th), st)))
		pathLabel(shown).Style(style.Shrink(1))
		ui.Spacer()
		fileLines(lines)
	})
	return row
}

// wtPatchView shows the patch of the file chosen in the panel, read only,
// with the way back to the list.
func (a *App) wtPatchView(p *wtPanel) {
	f := p.file
	ui.Row().Style(style.Gap(spaceS), style.Align(style.Center)).Children(func() {
		back := false
		ui.Toolbar(func() {
			b := ui.Button("").Label(locales.WorktreePanelBack()).Tooltip(locales.WorktreePanelBack()).Style(style.Padding(0, spaceXS))
			b.Children(func() {
				ui.Icon(glyphs().chevronLeft).Style(style.FontSize(iconMedium), style.TextColor(style.Palette.TextMuted))
			})
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			back = b.Clicked()
		}).Label(locales.WorktreePanelBack())
		if back {
			if p.stopPatch != nil {
				p.stopPatch()
				p.stopPatch = nil
			}
			p.file = nil
			p.pv.stale.set()
		}
		shown, _ := showPath(f.f.Path)
		pathLabel(shown).Style(style.Shrink(1))
		ui.Spacer()
		ui.Text(f.name).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Shrink(2)).TruncateMiddle()
	})
	ui.Column().Style(style.Width(style.Fill), style.Height(wtPatchHeight)).Children(func() {
		a.patchBody(nil, &p.pv, p.patch, nil)
	})
}
