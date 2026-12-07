package ui

import (
	"encoding/hex"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/repo"
	"ramus/internal/session"
	"ramus/locales"
)

// dashState is the worktree dashboard of a tab.
type dashState struct {
	table  tableState
	chosen int
	// boxes are the Compare boxes, by path.
	boxes map[string]*bool
	// sums are the summaries read, by path, for the worktrees in readFor;
	// stop ends the reading.
	sums    map[string]session.WorktreeSummary
	readFor []repo.Worktree
	stop    func()
}

// read summarizes the worktrees again when the list changed.
func (d *dashState) read(t *tab) {
	wts := t.s.State.Worktrees
	if d.sums != nil && slices.Equal(d.readFor, wts) {
		return
	}
	if d.stop != nil {
		d.stop()
	}
	d.readFor, d.sums = wts, map[string]session.WorktreeSummary{}
	sums := d.sums
	d.stop = t.s.SummarizeWorktrees(wts, func(s session.WorktreeSummary) {
		if reopened(s.Err) {
			d.reload() // read again as shown next
			return
		}
		sums[s.Path] = s
	})
}

// Reload reads the dashboard again, as Cmd+R does.
func (d *dashState) reload() { d.sums = nil }

func (a *App) worktreeDashboard(t *tab) {
	d := &t.dash
	d.read(t)
	wts := t.s.State.Worktrees
	branches := map[string]session.BranchInfo{}
	if info := t.refs.info; info != nil {
		for _, b := range info.Branches {
			branches[b.Name] = b
		}
	} else {
		a.loadRefs(t)
	}
	now := a.Now()
	cols := []ui.TableColumn{
		{Title: locales.WorktreeColumnWorktree(), ID: "worktree", MinWidth: 120},
		{Title: locales.WorktreeColumnBranch(), ID: "branch", Width: 200, MinWidth: 60},
		{Title: locales.WorktreeColumnChanges(), ID: "changes", Width: 90, MinWidth: 50, Align: style.End},
		{Title: locales.WorktreeColumnAheadBehind(), ID: "aheadBehind", Width: 120, MinWidth: 60, Align: style.End},
		{Title: locales.WorktreeColumnLastActive(), ID: "lastActive", Width: 110, MinWidth: 60, Align: style.End},
		// The Open button, which stays at the end.
		{ID: "open", Width: 80, Align: style.End, Fixed: true},
	}
	d.table.Selected = &d.chosen
	d.table.Key = func(i int) any { return wts[i].Path }
	keepTop(&d.table.ListState)
	d.table.Label = func(i int) string { return worktreeLabel(wts[i]) }
	var act func()
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(barPadY, insetX), style.MinHeight(barHeight), style.Gap(spaceM), style.Align(style.Center)).Children(func() {
			ui.Text(locales.WorktreeCount(len(wts))).Style(style.FontWeight(style.Bold), style.Grow(1))
			picked := d.pickedTwo(wts)
			// TODO(mygo 1.0): this handler changes act, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.WorktreeCompareFolders()).Disabled(picked == nil).OnClick(func() {
				act = func() { a.Compare(picked[0].Path, picked[1].Path, nil) }
			})
			ui.Button(locales.WorktreeCompareBranches()).Disabled(picked == nil || picked[0].Head == "" || picked[1].Head == "").OnClick(func() {
				act = func() { a.compareWorktrees(t, picked[0], picked[1]) }
			})
		})
		// Each row names the worktree over its path, or what reading it
		// failed with.
		d.table.RowHeight = rowTallHeight
		tbl := a.savedTable("worktrees", &d.table, cols, len(wts), func(i, col int) {
			w := wts[i]
			sum, read := d.sums[w.Path]
			k := d.table.ink(i)
			switch col {
			case 0:
				ui.Row().Style(style.Gap(spaceM), style.Align(style.Center)).Children(func() {
					ui.Checkbox(d.pickedRef(w.Path), "").Label(locales.WorktreeCompareBox(redact.Control(filepath.Base(w.Path))))
					ui.Column().Style(style.Grow(1)).Children(func() {
						name := ui.Text(redact.Control(filepath.Base(w.Path))).Style(style.SingleLine(true))
						if w.Current {
							// TODO(mygo 1.0): .Bold is an attribute now: put s.Bold(…) in the element's Style, given a signal or a function of the state
							name.Bold()
						}
						// One line under the name, which the row has room for:
						// the path, or what reading the worktree failed with,
						// the path then in its tooltip.
						// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
						switch {
						case w.Prunable:
							// TODO(mygo 1.0): .TextColor(k.Warning) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(redact.Control(w.Path)).Style(style.FontSize(textCaption), style.TextColor(k.Warning), style.SingleLine(true))
						case read && sum.Err != nil:
							// TODO(mygo 1.0): .TextColor(k.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(errText(sum.Err)).Style(style.FontSize(textCaption), style.TextColor(k.Danger), style.SingleLine(true)).Tooltip(redact.Control(w.Path) + "\n" + errText(sum.Err))
						default:
							// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
							ui.Text(redact.Control(w.Path)).Style(style.FontSize(textCaption), style.TextColor(k.Muted), style.SingleLine(true))
						}
					})
				})
			case 1:
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case w.Prunable:
					// TODO(mygo 1.0): .TextColor(k.Warning) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.WorktreeFolderMissing()).Style(style.TextColor(k.Warning))
				case w.Branch != "":
					ui.Text(redact.Control(strings.TrimPrefix(w.Branch, "refs/heads/"))).Style(style.SingleLine(true))
				case w.Head != "":
					// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.WorktreeDetachedAt(w.Head[:min(10, len(w.Head))])).Style(style.TextColor(k.Muted), style.SingleLine(true))
				}
			case 2:
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case w.Prunable || w.Bare:
				case !read:
					ui.Spinner().Size(12, 12).Label(locales.CommonLoading())
				case sum.Err == nil:
					ui.Text(strconv.Itoa(sum.Changes))
				}
			case 3:
				if b, ok := branches[w.Branch]; ok && b.Upstream != "" && !b.Gone {
					aheadBehind(k, b.Ahead, b.Behind, redact.Control(strings.TrimPrefix(b.Upstream, "refs/remotes/")))
				}
			case 4:
				active := sum.Active
				if b, ok := branches[w.Branch]; ok && time.Unix(b.Time, 0).After(active) {
					active = time.Unix(b.Time, 0)
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !active.IsZero() {
					// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(ago(now, active)).Style(style.TextColor(k.Muted))
				}
			case 5:
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !w.Current && ui.Button(locales.WorktreeOpen()).Label(locales.WorktreeOpenLabel(redact.Control(filepath.Base(w.Path)))).Style(style.Padding(0, spaceM)).Clicked() {
					act = func() { a.openWorktree(t, w) }
				}
			}
		}).Label(locales.WorktreeTableLabel()).Style(style.Grow(1))
		// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
		if tbl.Submitted() && d.chosen >= 0 && d.chosen < len(wts) {
			w := wts[d.chosen]
			act = func() { a.openWorktree(t, w) }
		}
	})
	if act != nil {
		act()
	}
}

// openWorktree opens a worktree in its tab, or offers to prune one whose
// folder is gone. A worktree another program works in, as a coding
// agent, opens view-only (HoldWrites), so that nothing the app does
// there races it; one already open stays as it is.
func (a *App) openWorktree(t *tab, w repo.Worktree) {
	switch {
	case w.Current:
		t.sel = "changes"
	case w.Prunable:
		a.askPrune(t, w)
	case a.Has(w.Path):
		a.Open(w.Path)
	default:
		// The live panel knows; anything else may be minutes old.
		if sum, ok := t.wtp.sums[w.Path]; ok && t.wtp.stop != nil {
			a.openHeld(w.Path, sum.InUse || sum.Err != nil)
			return
		}
		path := w.Path
		t.s.SummarizeWorktrees([]repo.Worktree{w}, func(sum session.WorktreeSummary) {
			if reopened(sum.Err) {
				// Asked again of the repository open now: whether git
				// works there is not known.
				a.askAgain(t, func() { a.openWorktree(t, w) })
				return
			}
			a.openHeld(path, sum.InUse || sum.Err != nil)
		})
	}
}

// openHeld opens the repository at path in a tab of its own, holding its
// writes when hold is set and the tab is new.
func (a *App) openHeld(path string, hold bool) {
	known := a.Has(path)
	a.Open(path)
	if !hold || known {
		return
	}
	path = cleanPath(path)
	for _, t := range a.tabs {
		if t.is(path) {
			t.s.HoldWrites()
		}
	}
}

// pickedRef is the Compare box of the worktree at path.
func (d *dashState) pickedRef(path string) *bool {
	if d.boxes == nil {
		d.boxes = map[string]*bool{}
	}
	b, ok := d.boxes[path]
	if !ok {
		b = new(bool)
		d.boxes[path] = b
	}
	return b
}

// pickedTwo is the two worktrees picked to compare, nil unless exactly
// two are.
func (d *dashState) pickedTwo(wts []repo.Worktree) []repo.Worktree {
	var out []repo.Worktree
	for _, w := range wts {
		if b, ok := d.boxes[w.Path]; ok && *b && !w.Prunable {
			out = append(out, w)
		}
	}
	if len(out) != 2 {
		return nil
	}
	return out
}

// compareWorktrees compares what the second worktree's HEAD has with
// the first's.
func (a *App) compareWorktrees(t *tab, x, y repo.Worktree) {
	from, err1 := hex.DecodeString(x.Head)
	to, err2 := hex.DecodeString(y.Head)
	if err1 != nil || err2 != nil {
		return
	}
	a.compareCommits(t, from, to, worktreeLabel(x), worktreeLabel(y))
}
