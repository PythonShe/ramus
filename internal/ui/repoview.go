package ui

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/pathsafe"
	"ramus/internal/git/redact"
	"ramus/internal/git/repo"
	"ramus/internal/git/watch"
	"ramus/internal/session"
	"ramus/internal/ui/fileicon"
	"ramus/locales"
)

// repoView shows one open repository: the sidebar, the changes, and the
// detail of what is chosen.
func (a *App) repoView(t *tab) {
	st := t.s.State
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case st.Opening:
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(spaceL)).Children(func() {
			ui.Spinner().Label(locales.RepoOpening(t.s.Path))
			ui.Text(locales.RepoOpening(t.s.Path)).Style(style.TextColor(style.Palette.TextMuted))
		})
		return
	case st.Err != nil:
		var own *repo.OwnershipError
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(spaceL)).Children(func() {
			ui.Text(locales.RepoCannotOpen(t.s.Path)).Style(style.FontWeight(style.Bold))
			if errors.As(st.Err, &own) && own.Fix != "" {
				ui.Text(locales.RepoNotOwned()).Style(style.TextColor(style.Palette.TextMuted), style.MaxWidth(560))
				ui.Row().Style(style.Gap(spaceM), style.Align(style.Center)).Children(func() {
					ui.Text(own.Fix).Style(style.Font("monospace"), style.FontSize(textSmall), style.MaxWidth(560)).Selectable()
					// TODO(mygo 1.0): this handler changes a.clip, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(locales.RepoCopyCommand()).OnClick(func() {
						a.clip = own.Fix
					})
				})
			} else {
				ui.Text(errText(st.Err)).Style(style.TextColor(style.Palette.TextMuted), style.MaxWidth(560)).Selectable()
			}
			ui.Row().Style(style.Gap(spaceM)).Children(func() {
				// A drive mounted again, a folder put back, a command run
				// in a terminal: the same repository may open now.
				ui.PrimaryButton(locales.RepoTryAgain()).OnClick(func() {
					a.reopen(t)
				})
				ui.Button(locales.CommonClose()).OnClick(func() {
					a.Close(a.active)
				})
			})
		})
		return
	}
	a.resolvePending(t)
	a.runAgain(t)
	if !t.expired && t.s.Queue != nil {
		t.expired = true
		t.s.ExpireSnapshots(time.Duration(a.Settings.WithDefaults().SnapshotDays) * 24 * time.Hour)
	}
	ui.Column().Style(style.Grow(1)).Children(func() {
		if t.s.Panic != nil {
			a.panicBanner(t)
		}
		if st.Restricted {
			a.trustBanner(t)
		}
		if st.Held {
			a.heldBanner(t)
		}
		a.operationBar(t)
		a.forcePushOffer(t)
		main := func() {
			// After the sidebar, which may have chosen another view.
			a.syncNav(t)
			t.nav.router.View(func(r *ui.Route) {
				a.page(t)
				r.Title(a.pageTitle(t))
			})
		}
		// The split stays as the sidebar hides, its pane closed: the
		// panes beside it, built in another place, would start over,
		// losing what they measured and where they scrolled.
		hidden := a.Settings.NoSidebar
		if hidden && t.sideOut > 0 {
			// Its divider, at the window's edge, was dragged out.
			t.sideW, t.sideOut, hidden = t.sideOut, 0, false
			a.setSidebar(true)
		}
		size := &t.sideW
		if hidden {
			size = &t.sideOut
		}
		// TODO(mygo 1.0): SplitReset is a split's .Reset in 1.0, called before Style
		ui.Split(size, func() {
			if !hidden {
				a.sidebar(t)
			}
		}, main).SplitReset(220).Style(style.Grow(1))
		a.errorBar(t)
		a.warningBar(t)
	})
}

// page shows the page of tab t that its sidebar item chooses.
func (a *App) page(t *tab) {
	a.showView(t)
	switch t.sel {
	case "log":
		a.logView(t)
		return
	case "snapshots":
		a.snapshotsView(t)
		return
	case "history":
		a.historyView(t)
		return
	case "reflog":
		a.reflogView(t)
		return
	case "stats":
		a.statsView(t)
		return
	case "refs":
		a.refsView(t)
		return
	case "stashes":
		a.stashView(t)
		return
	case sideLocks:
		a.lfsLocksView(t)
		return
	case sidePulls:
		a.pullsView(t)
		return
	case "worktrees":
		a.worktreeDashboard(t)
		return
	case "file":
		a.fileView(t)
		return
	case "compare":
		a.commitCompareView(t)
		return
	}
	if strings.HasPrefix(t.sel, "refs/heads/") || strings.HasPrefix(t.sel, "refs/tags/") {
		t.refs.showRef(t.sel)
		a.refsView(t)
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if t.cv.mode == modeReview {
		// The commit box under the review, as under the list: what is kept
		// is committed without leaving it.
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Column().Style(style.Grow(1)).Children(func() { a.reviewView(t) })
			// As wide as under the list, not across the window.
			// TODO(mygo 1.0): .MaxWidth(max(t.listW, leastListW)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.MaxWidth(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Column().Style(style.Width(style.Fill), style.MaxWidth(max(t.listW, leastListW))).Children(func() { a.commitBox(t) })
		})
		return
	}
	// TODO(mygo 1.0): SplitReset is a split's .Reset in 1.0, called before Style
	keptSplit(&t.listW, &t.listRoom, leastListW, leastPatchW, func() { a.changesPane(t) }, func() { a.detail(t) }).SplitReset(420).Style(style.Width(style.Fill), style.Height(style.Fill))
}

// bannerLead is a banner's text, which text builds, after g in col: it
// says at a glance what kind of banner it is. It takes the room the
// banner's buttons leave.
func bannerLead(g *ui.SVG, col style.Color, text func()) {
	ui.Row().Style(style.Gap(spaceS), style.Align(style.Center), style.Grow(1), style.Shrink(1)).Children(func() {
		ui.Icon(g).Style(style.FontSize(iconMedium), style.TextColor(col), style.NoShrink(true))
		text()
	})
}

func (a *App) trustBanner(t *tab) {
	ui.Row().Style(style.Padding(bannerPadY, insetX), style.Gap(spaceL), style.Align(style.Center), style.Background(style.Palette.Surface)).Children(func() {
		bannerLead(glyphs().warning, style.Palette.Warning, func() { ui.Text(locales.RepoTrustBanner()).Style(style.Grow(1)) })
		// TODO(mygo 1.0): this handler changes a.notice, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Button(locales.RepoTrust()).OnClick(func() {
			if err := t.s.Trust(); err != nil {
				a.notice = errText(err)
			}
		})
	})
}

// heldBanner says the tab writes nothing while another program works
// in its worktree, and lets the user take it over.
func (a *App) heldBanner(t *tab) {
	ui.Row().Style(style.Padding(bannerPadY, insetX), style.Gap(spaceL), style.Align(style.Center), style.Background(style.Palette.Surface)).Children(func() {
		bannerLead(glyphs().warning, style.Palette.Warning, func() { ui.Text(locales.RepoHeldBanner()).Style(style.Grow(1)) })
		ui.Button(locales.RepoTakeOver()).OnClick(func() {
			t.s.TakeOver()
		})
	})
}

// panicBanner says the repository's work stopped on a bug, and offers to
// open it again.
func (a *App) panicBanner(t *tab) {
	p := t.s.Panic
	ui.Row().Style(style.Padding(bannerPadY, insetX), style.Gap(spaceL), style.Align(style.Center), style.Background(style.Palette.Surface)).Children(func() {
		bannerLead(glyphs().error, style.Palette.Danger, func() {
			ui.Text(locales.RepoPanic(p.Value)).Style(style.TextColor(style.Palette.Danger), style.Grow(1)).Selectable()
		})
		// TODO(mygo 1.0): this handler changes a.clip, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Button(locales.RepoCopyDetails()).OnClick(func() {
			a.clip = p.Value + "\n\n" + p.Stack
		})
		ui.Button(locales.RepoReopen()).OnClick(func() {
			a.reopen(t)
		})
	})
}

// reopen closes the repository of tab t and opens it again in its place,
// first asking, as closing the tab does, whether to stop the write
// running there.
func (a *App) reopen(t *tab) {
	a.askToDrop(t, func() {
		i := slices.Index(a.tabs, t)
		if i < 0 {
			return
		}
		path, sel, n := t.s.Path, t.sel, len(a.tabs)
		a.Close(i)
		a.Open(path)
		if len(a.tabs) != n {
			return // shown in another window instead
		}
		a.tabs[n-1].sel = sel
		a.Move(n-1, i)
		a.active = i
	})
}

// sideLimit bounds the refs a sidebar section lists; the branch and tag
// views list them all.
const sideLimit = 500

func (a *App) sidebar(t *tab) {
	st := t.s.State
	a.loadRefPrefs(t)
	sr := t.sideRefs.build(t)
	heads, remotes, tags := sr.heads, sr.remotes, sr.tags

	// A section with no refs is left out until it has one.
	section := func(key string, title func(int) string, refs []string, prefix string) {
		if !a.shown(key) || len(refs) == 0 {
			return
		}
		open := t.open[key]
		// TODO(mygo 1.0): ui.SidebarSection takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
		a.hideMenu(ui.SidebarSection(title(len(refs)), &open, func() {
			for i, r := range refs {
				if i == sideLimit {
					ui.Text(locales.RepoMore(len(refs)-sideLimit)).Style(style.Padding(rowPadY, insetX), style.TextColor(style.Palette.TextMuted))
					break
				}
				label := redact.Control(strings.TrimPrefix(r, prefix))
				shown := label
				current := r == st.Head.Target && !st.Head.Detached
				if current && prefix == "refs/heads/" && a.refIndex(t) {
					// Where the branch stands with its upstream, where it is
					// listed.
					if i, ok := t.refs.byName[r]; ok {
						b := t.refs.info.Branches[i]
						shown = locales.RepoSideBranch(label, b.Ahead, b.Behind)
					}
				}
				// The item cuts a long name at its end: the pointer
				// resting on it shows it whole.
				it := ui.SidebarItem(r, nil, shown).Tooltip(label)
				if current {
					// TODO(mygo 1.0): .Bold is an attribute now: put s.Bold(…) in the element's Style, given a signal or a function of the state
					it.Bold()
				}
				if sr.hidden[r] {
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					it.TextColor(style.Palette.TextMuted).Tooltip(locales.RepoHiddenRef(label))
				}
				a.sidebarRefMenu(it, t, r)
				// TODO(mygo 1.0): DoubleClicked() is gone: use .OnPointer and the event's click count
				if it.DoubleClicked() {
					a.sidebarSwitch(t, r)
				}
			}
		}), key)
		t.open[key] = open
	}
	item := func(key, label string) {
		if a.shown(key) {
			a.hideMenu(ui.SidebarItem(key, nil, label), key)
		}
	}
	// The sidebar holds what is used now and then; Changes and History,
	// used all day, are in the bar (viewSwitch). It runs from the views of
	// the refs to what else the repository holds, then the tools, under a
	// line between each.
	was := t.sel
	// TODO(mygo 1.0): ui.Sidebar takes a signal in 1.0, not a pointer: keep t.sel in a *ui.Signal and pass it
	side := ui.Sidebar(&t.sel, func() {
		item("refs", locales.RepoSectionRefs())
		if a.hasPulls(t) {
			item(sidePulls, a.pullsSection(t))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if t.cmp.shown() {
			ui.SidebarItem(sideCompare, nil, locales.RepoSectionComparison())
		}
		sideDivider()
		section("branches", locales.RepoSectionBranchesCount, heads, "refs/heads/")
		section("remotes", locales.RepoSectionRemotesCount, remotes, "refs/remotes/")
		section("tags", locales.RepoSectionTagsCount, tags, "refs/tags/")
		if st.Status != nil && st.Status.Branch.Stashes > 0 {
			item("stashes", locales.RepoSectionStashesCount(st.Status.Branch.Stashes))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(st.Worktrees) > 1 && a.shown("worktrees") {
			open := t.open["worktrees"]
			// TODO(mygo 1.0): ui.SidebarSection takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
			a.hideMenu(ui.SidebarSection(locales.RepoSectionWorktreesCount(len(st.Worktrees)), &open, func() {
				ui.SidebarItem(sideWorktrees, nil, locales.RepoAllWorktrees())
				ui.SidebarItem(sideNewWorktree, nil, locales.PaletteNewWorktree())
				for i, w := range st.Worktrees {
					it := ui.SidebarItem(sideWorktree+w.Path, nil, redact.Control(worktreeLabel(w)))
					switch {
					case w.Current:
						// TODO(mygo 1.0): .Bold is an attribute now: put s.Bold(…) in the element's Style, given a signal or a function of the state
						it.Bold()
					case w.Prunable:
						// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
						it.TextColor(style.Palette.Warning)
					}
					a.worktreeMenu(it, t, w, i == 0)
				}
			}), "worktrees")
			t.open["worktrees"] = open
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(st.Submodules) > 0 && a.shown("submodules") {
			open := t.open["submodules"]
			// TODO(mygo 1.0): ui.SidebarSection takes a signal in 1.0, not a pointer: keep open in a *ui.Signal and pass it
			a.partMenu(ui.SidebarSection(locales.RepoSectionSubmodulesCount(len(st.Submodules)), &open, func() {
				for _, m := range st.Submodules {
					it := ui.SidebarItem(sideSubmodule+m.Path, nil, redact.Control(submoduleLabel(m)))
					if !m.Present {
						// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
						it.TextColor(style.Palette.TextMuted)
					}
					a.submoduleMenu(it, t, m)
				}
			}), "submodules", a.submodulesMenu(t))
			t.open["submodules"] = open
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if slices.ContainsFunc(sideTools, a.shown) {
			sideDivider()
			// A few items, always open: nothing to fold away.
			ui.SidebarSection(locales.RepoSectionTools(), nil, func() {
				if st.LFS {
					item(sideLocks, locales.RepoSectionLocks())
				}
				item("snapshots", locales.RepoSectionSnapshots())
				item("reflog", locales.RepoSectionReflog())
				item("log", locales.RepoSectionLog())
				item("stats", locales.RepoSectionStats())
			})
		}
	}).Label(locales.RepoSections())
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	if side.Changed() {
		a.chooseSidebar(t, was)
	}
	// TODO(mygo 1.0): .FillHeight is an attribute now: put s.FillHeight(…) in the element's Style, given a signal or a function of the state
	side.FillHeight()
}

// sideTools are the keys of the sidebar's tools, at its end.
var sideTools = []string{sideLocks, "snapshots", "reflog", "log", "stats"}

// sideDivider is the line between the sidebar's groups.
func sideDivider() {
	ui.Divider().Style(style.Margin(spaceS, 0))
}

// The ids of sidebar items the sidebar makes itself; the others are the
// keys of its parts (sidebarParts) and ref names. A worktree's or a
// submodule's id is the prefix and its path.
const (
	sideChanges   = "changes"
	sideCompare   = "compare"
	sideWorktrees = "worktrees"
	sideWorktree  = "worktree:"
	sideSubmodule = "submodule:"
	// sideNewWorktree is an item that acts and leaves the page as it was.
	sideNewWorktree = "newworktree:"
)

// chooseSidebar acts on a sidebar item chosen: a worktree or submodule
// opens in its own tab. was is the page shown before, which New Worktree
// leaves as it was.
func (a *App) chooseSidebar(t *tab, was string) {
	kind, path, ok := strings.Cut(t.sel, ":")
	if !ok {
		return
	}
	switch kind {
	case "worktree":
		for _, w := range t.s.State.Worktrees {
			switch {
			case w.Path != path || w.Current:
			case w.Prunable:
				a.askPrune(t, w)
			default:
				a.Open(path)
			}
		}
	case "submodule":
		a.chooseSubmodule(t, path)
	case "newworktree":
		a.openNewWorktree(t)
		if !strings.Contains(was, ":") {
			t.sel = was
			return
		}
	}
	t.sel = "changes"
}

func changesLabel(st session.State) string {
	if n := changedFiles(st); n > 0 {
		return locales.RepoSectionChangesCount(n)
	}
	return locales.RepoSectionChanges()
}

// warningBar says what keeps the repository from working as it should:
// git too old, changes not watched, a refresh that failed, an operation
// stopped that the operation bar does not cover. It is not there while
// all is well.
func (a *App) warningBar(t *tab) {
	st := t.s.State
	op := st.Operation == repo.Bisect
	fetch := t.s.FetchStopped()
	if !op && a.gitWarning == "" && st.WatchErr == nil && st.RefreshErr == nil && fetch == nil {
		return
	}
	ui.Row().Style(style.Padding(bannerPadY, insetX), style.Gap(spaceXL), style.Background(style.Palette.Surface)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if op {
			ui.Text(locales.RepoOperationInProgress(string(st.Operation))).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Warning))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if a.gitWarning != "" {
			ui.Text(a.gitWarning).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Warning), style.SingleLine(true))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.WatchErr != nil {
			what := locales.RepoNotWatching(errText(st.WatchErr))
			if errors.Is(st.WatchErr, watch.ErrLimit) {
				what = locales.RepoTooManyFolders()
			}
			ui.Text(what).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Warning), style.SingleLine(true), style.MaxWidth(560))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if st.RefreshErr != nil {
			ui.Row().Style(style.Gap(spaceM), style.Align(style.Center), style.Shrink(1)).Children(func() {
				why := errText(st.RefreshErr)
				ui.Text(locales.RepoRefreshFailed(oneLine(why))).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger), style.SingleLine(true), style.Shrink(1), style.MaxWidth(480)).Tooltip(why)
				// The folder moved, deleted or unmounted and back: opening
				// it again reads it whole.
				ui.Button(locales.RepoReopen()).OnClick(func() {
					a.reopen(t)
				})
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if fetch != nil {
			ui.Row().Style(style.Gap(spaceM), style.Align(style.Center), style.Shrink(1)).Children(func() {
				why := failure(fetch)
				ui.Text(locales.RepoFetchStopped(oneLine(why))).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Warning), style.SingleLine(true), style.Shrink(1), style.MaxWidth(560)).Tooltip(why)
				ui.Button(locales.RepoResumeFetch()).OnClick(func() {
					t.s.ResumeFetch()
				})
			})
		}
	})
}

// activity shows the write running, in the tab bar, with what git
// printed last and a button that cancels it.
func (a *App) activity(t *tab) {
	e := runningWrite(t.s.Log)
	if e == nil {
		return
	}

	ui.Row().Style(style.Gap(spaceS), style.Align(style.Center), style.Shrink(1)).Children(func() {
		ui.Spinner().Style(style.FontSize(textSmall)).Label(e.Name)
		ui.Text(locales.RepoRunning(e.Name, e.Progress)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MaxWidth(320), style.Shrink(1))
		closeButton(locales.RepoCancelRunning(e.Name)).OnClick(func() {
			e.Cancel()
		})
	})
}

// runningWrite is the last write still running that Cancel stops and
// that printed something, nil none: the queue runs one at a time, and a
// quick write that prints nothing would only flash by.
func runningWrite(log []*session.LogEntry) *session.LogEntry {
	for i := len(log) - 1; i >= 0; i-- {
		if log[i].Cancellable() && log[i].Progress != "" {
			return log[i]
		}
	}
	return nil
}

// fileIcon shows the icon of the file at path, as a code editor's list
// does, in its own colors: a decoration, which assistive technology does
// not read. On a chosen row, k being chosenInk, it is drawn in the row's
// text colour: its own colours can be the accent's and vanish on it.
func fileIcon(path string, k ink) {
	c := ui.Current()
	if s := fileicon.For(path); s != nil {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if k == chosenInk(c.Theme()) {
			// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Icon(s).Style(style.FontSize(iconLarge), style.Width(iconLarge), style.Height(iconLarge), style.TextColor(k.Muted))
			return
		}
		ui.Image(s).Style(style.Width(iconLarge), style.Height(iconLarge)).Role(ui.RoleNone)
		return
	}
	ui.Box().Style(style.Width(iconLarge))
}

// pathLabel shows path shown, from showPath, in a list's row on one line.
// Cut, it loses its start and keeps its end, the file's name and the
// folders nearest it, and the pointer resting on it shows it whole. A
// path flagged comes after a warning glyph.
func pathLabel(shown string) ui.Element {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !flaggedShown(shown) {
		return ui.Text(shown).Style(style.SingleLine(true)).TruncateStart().Tooltip(shown)
	}
	// A warning before the quoted path, in the colour the caller gives
	// the text, which the row passes down to both.
	return ui.Row().Style(style.Gap(spaceXS), style.Align(style.Center), style.Shrink(1)).Tooltip(shown).Children(func() {
		ui.Icon(glyphs().warning).Style(style.FontSize(iconMedium), style.NoShrink(true))
		ui.Text(shown).Style(style.SingleLine(true), style.Shrink(1)).TruncateStart()
	})
}

// showPath is how a path from git is shown: as it is, unless it holds
// what could hide or fake another path (line breaks, control characters,
// a .git lookalike, ..), when it is quoted and flagged with why. It is
// never hidden.
func showPath(p string) (shown, why string) {
	f := pathsafe.Check(p)
	valid := utf8.ValidString(p)
	if valid && redact.Control(p) != p {
		f |= pathsafe.LineBreak
	}
	if f == 0 && valid {
		return p, ""
	}
	var reasons []string
	if !valid {
		reasons = append(reasons, locales.RepoPathNotUTF8())
	}
	if f&pathsafe.DotGit != 0 {
		reasons = append(reasons, locales.RepoPathDotGit())
	}
	if f&pathsafe.DotDot != 0 {
		reasons = append(reasons, locales.RepoPathDotDot())
	}
	if f&pathsafe.LineBreak != 0 {
		reasons = append(reasons, locales.RepoPathLineBreak())
	}
	if f&pathsafe.Absolute != 0 {
		reasons = append(reasons, locales.RepoPathAbsolute())
	}
	if f&pathsafe.Reserved != 0 {
		reasons = append(reasons, locales.RepoPathReserved())
	}
	return strconv.Quote(p), locales.RepoPathFlagged(strings.Join(reasons, ", "))
}

// flaggedShown reports whether shown is a path showPath quoted and
// flagged: a path whose own name starts with a quote is not.
func flaggedShown(shown string) bool {
	if !strings.HasPrefix(shown, `"`) {
		return false
	}
	p, err := strconv.Unquote(shown)
	if err != nil {
		return false
	}
	again, why := showPath(p)
	return why != "" && again == shown
}
