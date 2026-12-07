package ui

import (
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/diff"
	"ramus/internal/git/redact"
	"ramus/internal/git/repo"
	"ramus/internal/session"
	"ramus/locales"
)

// wtPanel is the worktree panel of a tab: the button beside the branch
// picker, and below it, live, what changed in each worktree against its
// HEAD, for watching what agents working there do. It only reads.
type wtPanel struct {
	// shown is what its list last showed.
	shown shownRows
	open  bool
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

// wtRow is a row of the panel: a worktree, or one of its files, with
// what the row shows of it, so that the row is made again as that
// changes.
type wtRow struct {
	w repo.Worktree
	// main is the first worktree, the main one.
	main bool
	file int // -1 for the worktree itself
	f    session.WorktreeFile
	// key names the row in the list: the worktree's path, and the file's.
	key [2]string
	// The worktree's summary: read once it is, err why it was not.
	read                    bool
	err                     string
	changes, added, removed int
	active                  time.Time
	busy, expanded          bool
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
	p := &t.wtp
	ui.Show(a.when(func() bool { return len(t.s.State.Worktrees) > 0 }), func() {
		label := locales.WorktreePanel()
		var b ui.Element
		ui.Toolbar(func() {
			b = iconButton(glyphs().worktrees, label).OnClick(a.on(func() { p.open = !p.open }))
		}).Label(label)
		ui.Popover(b, field(a, &p.open), func(ui.Element) {
			a.keep(func() {
				if p.open {
					p.watch(a, t)
				}
			})
			ui.Column().Style(s.Width(wtPanelWidth), s.Gap(spaceS)).Children(func() {
				ui.DynamicOn(live(a, func() *wtFile { return p.file }), func(f *wtFile) {
					if f != nil {
						a.wtPatchView(p, f)
						return
					}
					a.wtList(t, p)
					ui.Divider()
					// As the branch picker's New Branch: a row of the panel, its
					// text where the worktrees' names start.
					nw := ui.ButtonBase().Style(s.Padding(rowPadY, spaceS, rowPadY, spaceS+markW+spaceS), s.Radius(radiusControl), s.Width(s.Fill), s.Justify(s.Start),
						s.Hover(s.Background(s.Palette.SurfaceHover)), s.Disabled(s.Background(s.Transparent))).
						Disabled(a.when(func() bool { return t.s.Queue == nil }))
					nw.Children(func() { ui.Text(locales.PaletteNewWorktree()) })
					nw.OnClick(a.on(func() {
						p.open = false
						a.openNewWorktree(t)
					}))
				})
			})
		})
	})
}

// wtRows are the rows of the panel: each worktree with what changed
// there, and the files of those expanded.
func (p *wtPanel) wtRows(t *tab) []wtRow {
	var rows []wtRow
	for i, w := range t.s.State.Worktrees {
		if w.Bare {
			continue
		}
		sum, read := p.sums[w.Path]
		r := wtRow{w: w, main: i == 0, file: -1, key: [2]string{w.Path}, read: read, changes: sum.Changes,
			added: sum.Added, removed: sum.Removed, active: sum.Active, busy: sum.Busy, expanded: p.expanded[w.Path]}
		if sum.Err != nil {
			r.err = errText(sum.Err)
		}
		rows = append(rows, r)
		if p.expanded[w.Path] {
			for j, f := range sum.Files {
				rows = append(rows, wtRow{w: w, file: j, f: f, key: [2]string{w.Path, f.Path}})
			}
		}
	}
	return rows
}

// wtList is the panel's list: each worktree with what changed there,
// and the files of those expanded.
func (a *App) wtList(t *tab, p *wtPanel) {
	rows := ui.NewMemoFunc(live(a, func() []wtRow { return p.wtRows(t) }), slices.Equal[[]wtRow])
	// A menu opened on a worktree acts on it, by then perhaps at another
	// index as files came and went above it.
	key := func(r wtRow) [2]string { return r.key }
	// What the sidebar's menu of a worktree does, which closes the panel
	// for what it opens.
	closing := func(fn func()) func() {
		return a.on(func() {
			p.open = false
			fn()
		})
	}
	list := ui.List(rows, key, func(r wtRow, _ ui.ListRow) {
		w := r.w
		if r.file >= 0 {
			f := r.f
			wtFileRow(f).OnClick(a.on(func() { p.show(a, t, w, f) }))
			return
		}
		row := a.wtWorktreeRow(r, a.on(func() { a.openWorktree(t, w) }))
		row.ContextMenu(func(m *ui.Menu) { a.worktreeItems(m, t, w, r.main, closing) })
		row.OnClick(a.on(func() {
			if p.expanded == nil {
				p.expanded = map[string]bool{}
			}
			p.expanded[w.Path] = !p.expanded[w.Path]
		}))
	}).RowHeight(rowHeight).Label(locales.WorktreePanelList()).
		Style(s.Width(s.Fill), s.Height(func() float32 { return float32(min(len(rows.Get()), wtPanelRows) * rowHeight) }))
	keepTop(list, rows.Get, key)
	p.shown = rowsShown(list, rows.Peek, key)
}

// wtWorktreeRow is a worktree in the panel: its name and branch, how
// many files and lines changed there, and when; open is what its Open
// button does.
func (a *App) wtWorktreeRow(r wtRow, open func()) ui.Element {
	w := r.w
	name := redact.Control(filepath.Base(w.Path))
	row := ui.Row().Style(s.Height(rowHeight), s.Padding(0, spaceS), s.Gap(spaceS), s.Align(s.Center), s.Radius(radiusControl), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover))).Role(ui.RoleButton).Label(locales.WorktreePanelShowFiles(name))
	row.Children(func() {
		ui.Icon(disclosure(r.expanded)).Style(s.FontSize(iconSmall), s.TextColor(s.Palette.TextMuted), s.Width(markW))
		n := ui.Text(name).Style(s.SingleLine(true), s.Shrink(1)).TruncateMiddle()
		if w.Current {
			n.Style(s.FontWeight(s.Bold))
		}
		branch := ""
		switch {
		case w.Branch != "":
			branch = redact.Control(strings.TrimPrefix(w.Branch, "refs/heads/"))
		case w.Head != "":
			branch = locales.WorktreeDetachedAt(w.Head[:min(10, len(w.Head))])
		}
		ui.Text(branch).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Shrink(2)).TruncateMiddle()
		ui.Spacer()
		switch {
		case w.Prunable:
			ui.Text(locales.WorktreeFolderMissing()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning))
		case !r.read:
			ui.Spinner().Label(locales.CommonLoading()).Style(s.Width(12), s.Height(12))
		case r.err != "":
			ui.Text(r.err).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger), s.SingleLine(true), s.MaxWidth(160)).Tooltip(r.err)
		default:
			if r.changes > 0 {
				ui.Text(locales.WorktreePanelFiles(r.changes)).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
				lineCounts(r.added, r.removed)
			}
			when := func() string { return ago(a.clock(), r.active) }
			col := s.Palette.TextMuted
			if r.busy {
				when, col = locales.WorktreePanelChangingNow, s.Palette.Accent
			}
			ui.Text(when).Style(s.FontSize(textSmall), s.TextColor(col), s.SingleLine(true))
		}
		if !w.Current && !w.Prunable {
			// In a toolbar: no face until the pointer is on it.
			ui.Toolbar(func() {
				b := ui.Button("").Label(locales.WorktreePanelOpenLabel(name)).Tooltip(locales.WorktreePanelOpenInTab()).Style(s.Padding(0, spaceXS))
				b.Children(func() {
					ui.Icon(glyphs().external).Style(s.FontSize(iconMedium), s.TextColor(s.Palette.TextMuted))
				})
				b.OnClick(open)
			}).Label(locales.WorktreePanelOpenLabel(name))
		}
	})
	return row
}

// wtFileRow is a file changed in a worktree, under it in the panel.
func wtFileRow(f session.WorktreeFile) ui.Element {
	shown, _ := showPath(f.Path)
	st := byte('M')
	switch {
	case f.Untracked:
		st = 'A'
	case f.Deleted:
		st = 'D'
	}
	lines := diff.Lines{Added: uint32(f.Added), Deleted: uint32(f.Removed), Binary: f.Binary, Known: true}
	row := ui.Row().Style(s.Height(rowHeight), s.Padding(0, spaceS, 0, spaceS+markW+spaceS), s.Gap(spaceS), s.Align(s.Center), s.Radius(radiusControl), s.Cursor(s.CursorPointer),
		s.Hover(s.Background(s.Palette.SurfaceHover))).Role(ui.RoleButton).Label(fileLabel(fileStatusWord(st), shown, lines))
	row.Children(func() {
		ui.Text(string(st)).Style(s.Font("monospace"), s.FontSize(textSmall), s.Width(statusLetterSmallW), s.TextColor(fileStatusColor(plainInk(), st)))
		pathLabel(shown).Style(s.Shrink(1))
		ui.Spacer()
		fileLines(lines)
	})
	return row
}

// wtPatchView shows the patch of file f, chosen in the panel, read only,
// with the way back to the list.
func (a *App) wtPatchView(p *wtPanel, f *wtFile) {
	ui.Row().Style(s.Gap(spaceS), s.Align(s.Center)).Children(func() {
		ui.Toolbar(func() {
			b := ui.Button("").Label(locales.WorktreePanelBack()).Tooltip(locales.WorktreePanelBack()).Style(s.Padding(0, spaceXS))
			b.Children(func() {
				ui.Icon(glyphs().chevronLeft).Style(s.FontSize(iconMedium), s.TextColor(s.Palette.TextMuted))
			})
			b.OnClick(a.on(func() {
				if p.stopPatch != nil {
					p.stopPatch()
					p.stopPatch = nil
				}
				p.file = nil
				p.pv.stale.set()
			}))
		}).Label(locales.WorktreePanelBack())
		shown, _ := showPath(f.f.Path)
		pathLabel(shown).Style(s.Shrink(1))
		ui.Spacer()
		ui.Text(f.name).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Shrink(2)).TruncateMiddle()
	})
	ui.Column().Style(s.Width(s.Fill), s.Height(wtPatchHeight)).Children(func() {
		a.patchBody(nil, &p.pv, live(a, func() session.PatchResult { return p.patch }), nil)
	})
}
