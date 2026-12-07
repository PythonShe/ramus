package ui

import (
	"encoding/hex"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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

// dashRow is a row of the worktree dashboard: a worktree and what its
// row shows of it, so that the row is made again as that changes.
type dashRow struct {
	w repo.Worktree
	// read is set once the worktree's summary is; err is why it was not.
	read    bool
	err     string
	changes int
	// b is the branch checked out there, ok when it is known.
	b  session.BranchInfo
	ok bool
	// active is when the worktree was last used, or its branch moved.
	active time.Time
}

func (a *App) worktreeDashboard(t *tab) {
	d := &t.dash
	a.keep(func() {
		// The router keeps a page left in its history: it reads only
		// while it shows.
		if t.shown != sideWorktrees {
			return
		}
		d.read(t)
		if t.refs.info == nil {
			a.loadRefs(t)
		}
	})
	rows := ui.NewMemoFunc(live(a, func() []dashRow {
		wts := t.s.State.Worktrees
		branches := map[string]session.BranchInfo{}
		if info := t.refs.info; info != nil {
			for _, b := range info.Branches {
				branches[b.Name] = b
			}
		}
		out := make([]dashRow, len(wts))
		for i, w := range wts {
			sum, read := d.sums[w.Path]
			r := dashRow{w: w, read: read, changes: sum.Changes, active: sum.Active}
			if read && sum.Err != nil {
				r.err = errText(sum.Err)
			}
			if r.b, r.ok = branches[w.Branch]; r.ok && time.Unix(r.b.Time, 0).After(r.active) {
				r.active = time.Unix(r.b.Time, 0)
			}
			out[i] = r
		}
		return out
	}), slices.Equal[[]dashRow]).Get
	key := func(r dashRow) string { return r.w.Path }
	cols := []ui.TableColumn{
		{Title: locales.WorktreeColumnWorktree(), ID: "worktree", MinWidth: 120},
		{Title: locales.WorktreeColumnBranch(), ID: "branch", Width: 200, MinWidth: 60},
		{Title: locales.WorktreeColumnChanges(), ID: "changes", Width: 90, MinWidth: 50, Align: s.End},
		{Title: locales.WorktreeColumnAheadBehind(), ID: "aheadBehind", Width: 120, MinWidth: 60, Align: s.End},
		{Title: locales.WorktreeColumnLastActive(), ID: "lastActive", Width: 110, MinWidth: 60, Align: s.End},
		// The Open button, which stays at the end.
		{ID: "open", Width: 80, Align: s.End, Fixed: true},
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
			ui.Text(a.text(func() string { return locales.WorktreeCount(len(t.s.State.Worktrees)) })).Style(s.FontWeight(s.Bold), s.Grow(1))
			picked := func() []repo.Worktree { return d.pickedTwo(t.s.State.Worktrees) }
			ui.Button(locales.WorktreeCompareFolders()).Disabled(a.when(func() bool { return picked() == nil })).OnClick(a.on(func() {
				if p := picked(); p != nil {
					a.Compare(p[0].Path, p[1].Path, nil)
				}
			}))
			ui.Button(locales.WorktreeCompareBranches()).Disabled(a.when(func() bool {
				p := picked()
				return p == nil || p[0].Head == "" || p[1].Head == ""
			})).OnClick(a.on(func() {
				if p := picked(); p != nil && p[0].Head != "" && p[1].Head != "" {
					a.compareWorktrees(t, p[0], p[1])
				}
			}))
		})
		sel := chosenKey(a, &d.chosen, live(a, func() []string {
			wts := t.s.State.Worktrees
			keys := make([]string, len(wts))
			for i, w := range wts {
				keys[i] = w.Path
			}
			return keys
		}))
		// Each row names the worktree over its path, or what reading it
		// failed with.
		tbl := savedTable(a, "worktrees", &d.table, rows, key, cols, func(r dashRow, col int) {
			w := r.w
			k := d.table.ink(func() bool { return sel.Get() == w.Path })
			switch col {
			case 0:
				ui.Row().Style(s.Gap(spaceM), s.Align(s.Center)).Children(func() {
					ui.Checkbox(field(a, d.pickedRef(w.Path)), "").Label(locales.WorktreeCompareBox(redact.Control(filepath.Base(w.Path))))
					ui.Column().Style(s.Grow(1)).Children(func() {
						name := ui.Text(redact.Control(filepath.Base(w.Path))).Style(s.SingleLine(true))
						if w.Current {
							name.Style(s.FontWeight(s.Bold))
						}
						// One line under the name, which the row has room for:
						// the path, or what reading the worktree failed with,
						// the path then in its tooltip.
						switch {
						case w.Prunable:
							ui.Text(redact.Control(w.Path)).Style(s.FontSize(textCaption), s.TextColor(k.Warning), s.SingleLine(true))
						case r.err != "":
							ui.Text(r.err).Style(s.FontSize(textCaption), s.TextColor(k.Danger), s.SingleLine(true)).Tooltip(redact.Control(w.Path) + "\n" + r.err)
						default:
							ui.Text(redact.Control(w.Path)).Style(s.FontSize(textCaption), s.TextColor(k.Muted), s.SingleLine(true))
						}
					})
				})
			case 1:
				switch {
				case w.Prunable:
					ui.Text(locales.WorktreeFolderMissing()).Style(s.TextColor(k.Warning))
				case w.Branch != "":
					ui.Text(redact.Control(strings.TrimPrefix(w.Branch, "refs/heads/"))).Style(s.SingleLine(true))
				case w.Head != "":
					ui.Text(locales.WorktreeDetachedAt(w.Head[:min(10, len(w.Head))])).Style(s.TextColor(k.Muted), s.SingleLine(true))
				}
			case 2:
				switch {
				case w.Prunable || w.Bare:
				case !r.read:
					ui.Spinner().Label(locales.CommonLoading()).Style(s.Width(12), s.Height(12))
				case r.err == "":
					ui.Text(strconv.Itoa(r.changes))
				}
			case 3:
				if b := r.b; r.ok && b.Upstream != "" && !b.Gone {
					aheadBehind(k, b.Ahead, b.Behind, redact.Control(strings.TrimPrefix(b.Upstream, "refs/remotes/")))
				}
			case 4:
				if !r.active.IsZero() {
					ui.Text(func() string { return ago(a.clock(), r.active) }).Style(s.TextColor(k.Muted))
				}
			case 5:
				if !w.Current {
					ui.Button(locales.WorktreeOpen()).Label(locales.WorktreeOpenLabel(redact.Control(filepath.Base(w.Path)))).Style(s.Padding(0, spaceM)).
						OnClick(a.on(func() { a.openWorktree(t, w) }))
				}
			}
		}).RowHeight(rowTallHeight).Select(sel).
			RowLabel(func(r dashRow) string { return worktreeLabel(r.w) }).
			OnActivate(func(r dashRow) {
				a.openWorktree(t, r.w)
				a.changed()
			}).
			Label(locales.WorktreeTableLabel()).Style(s.Grow(1))
		keepTop(tbl.Rows, rows, key)
	})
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
