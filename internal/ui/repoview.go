package ui

import (
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/pathsafe"
	"ramus/internal/git/redact"
	"ramus/internal/git/repo"
	"ramus/internal/git/watch"
	"ramus/internal/session"
	"ramus/internal/ui/fileicon"
	"ramus/locales"
)

// repoPhase is how far tab t's repository is: opening, failed to open
// (err), or open.
type repoPhase struct {
	opening bool
	err     error
}

// phaseOf is the phase of tab t's repository as its session has it.
func phaseOf(t *tab) repoPhase {
	return repoPhase{opening: t.s.State.Opening, err: t.s.State.Err}
}

// repoView shows one open repository: the sidebar, the changes, and the
// detail of what is chosen.
func (a *App) repoView(t *tab) {
	if t.phase == nil {
		t.phase = ui.NewSignal(phaseOf(t))
	}
	ui.DynamicOn(t.phase.Get, func(p repoPhase) {
		switch {
		case p.opening:
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(spaceL)).Children(func() {
				ui.Spinner().Label(locales.RepoOpening(t.s.Path))
				ui.Text(locales.RepoOpening(t.s.Path)).Style(s.TextColor(s.Palette.TextMuted))
			})
		case p.err != nil:
			a.openFailed(t, p.err)
		default:
			a.openRepoView(t)
		}
	})
}

// openFailed says why tab t's repository did not open, and offers to try
// again.
func (a *App) openFailed(t *tab, err error) {
	var own *repo.OwnershipError
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(spaceL)).Children(func() {
		ui.Text(locales.RepoCannotOpen(t.s.Path)).Style(s.FontWeight(s.Bold))
		if errors.As(err, &own) && own.Fix != "" {
			ui.Text(locales.RepoNotOwned()).Style(s.TextColor(s.Palette.TextMuted), s.MaxWidth(560))
			ui.Row().Style(s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				ui.Text(own.Fix).Style(s.Font("monospace"), s.FontSize(textSmall), s.MaxWidth(560)).Selectable()
				ui.Button(locales.RepoCopyCommand()).OnClick(a.on(func() { a.clip = own.Fix }))
			})
		} else {
			ui.Text(errText(err)).Style(s.TextColor(s.Palette.TextMuted), s.MaxWidth(560)).Selectable()
		}
		ui.Row().Style(s.Gap(spaceM)).Children(func() {
			// A drive mounted again, a folder put back, a command run in a
			// terminal: the same repository may open now.
			ui.PrimaryButton(locales.RepoTryAgain()).OnClick(a.on(func() { a.reopen(t) }))
			ui.Button(locales.CommonClose()).OnClick(a.on(func() { a.Close(a.active) }))
		})
	})
}

// splitPaneMin is the width mygo's Split keeps each pane at
// (ui/split.go splitMinPane).
const splitPaneMin = 40

// openRepoView shows tab t's repository once it is open.
func (a *App) openRepoView(t *tab) {
	a.keep(func() {
		a.resolvePending(t)
		a.runAgain(t)
		if !t.expired && t.s.Queue != nil {
			t.expired = true
			t.s.ExpireSnapshots(time.Duration(a.Settings.WithDefaults().SnapshotDays) * 24 * time.Hour)
		}
		if a.Settings.NoSidebar && t.sideOut > 0 {
			// The hidden sidebar's divider, at the window's edge, was
			// dragged out.
			t.sideW, t.sideOut = t.sideOut, 0
			a.setSidebar(true)
		}
		// Only for the tab shown: a tab left keeps its view until the
		// change that left it is told, and would mark itself shown.
		if a.current() != t {
			return
		}
		// After the sidebar, which may have chosen another view, and
		// before syncNav, whose page starts its reads in it; again after,
		// as Back and Forward change the view there.
		a.showView(t)
		a.syncNav(t)
		a.showView(t)
	})
	// Back and Forward move the router, which the tab then follows: once
	// the flush that moved it is done, the page left gone with it.
	moved := false
	ui.Watch(t.nav.router.Location, func(string, string) {
		if moved {
			a.ctx.Post(a.changed)
		}
		moved = true
	})
	ui.Column().Style(s.Grow(1), s.Overflow(s.Clip)).Children(func() {
		ui.Show(a.when(func() bool { return t.s.Panic != nil }), func() { a.panicBanner(t) })
		ui.Show(a.when(func() bool { return t.s.State.Restricted }), func() { a.trustBanner(t) })
		ui.Show(a.when(func() bool { return t.s.State.Held }), func() { a.heldBanner(t) })
		a.operationBar(t)
		a.forcePushOffer(t)
		// The split stays as the sidebar hides, its pane closed: the
		// panes beside it, made in another place, would start over,
		// losing what they measured and where they scrolled. Hidden, its
		// size is sideOut, which a drag of its divider sets.
		hidden := a.when(func() bool { return a.Settings.NoSidebar })
		size := ui.NewSignal(t.sideW)
		ui.Watch(live(a, func() float32 {
			if a.Settings.NoSidebar {
				return t.sideOut
			}
			return t.sideW
		}), func(v, _ float32) { size.Set(v) })
		ui.Watch(size.Get, func(v, _ float32) {
			if ui.Untrack(hidden) {
				if v > 0 && t.sideOut == 0 {
					t.sideOut = v
					a.changed()
				}
				return
			}
			t.sideW = v
		})
		ui.Split(size, func() {
			ui.Show(func() bool { return !hidden() }, func() { a.sidebar(t) })
		}, func() {
			t.nav.router.View(func(r *ui.Route) {
				// The router keeps the pages near the one shown, hidden;
				// what is in one goes as it hides, its reads, dialogs and
				// timers with it, and is made again as it shows, as each
				// frame made only the page shown before.
				path, entry := r.Path(), ui.Untrack(func() string { return r.Query(entryKey) })
				ui.Show(func() bool { return t.nav.router.Query(entryKey) == entry }, func() { a.page(t, path) })
				r.Title(a.text(func() string { return a.pageTitle(t) }))
			})
		}).Reset(220).Style(s.Grow(1), s.MarginLeft(func() float32 {
			// mygo's Split keeps a pane 40 DIPs wide however small its
			// size: the hidden sidebar's empty pane goes past the window's
			// edge, its divider at it, as 0.11 laid it out. Until a pane
			// can collapse (egoist/mygo#3559): then this margin goes.
			if hidden() {
				return -splitPaneMin
			}
			return 0
		}))
		a.errorBar(t)
		a.warningBar(t)
	})
}

// page makes the page of tab t at path, its sidebar item: as it shows.
// What changes in it follows the state.
func (a *App) page(t *tab, path string) {
	sel, err := url.PathUnescape(strings.TrimPrefix(path, "/"))
	if err != nil {
		sel = t.sel
	}
	switch sel {
	case "log":
		a.logView(t)
	case "snapshots":
		a.snapshotsView(t)
	case "history":
		a.historyView(t)
	case "reflog":
		a.reflogView(t)
	case "stats":
		a.statsView(t)
	case "refs":
		a.refsView(t)
	case "stashes":
		a.stashView(t)
	case sideLocks:
		a.lfsLocksView(t)
	case sidePulls:
		a.pullsView(t)
	case "worktrees":
		a.worktreeDashboard(t)
	case "file":
		a.fileView(t)
	case "compare":
		a.commitCompareView(t)
	default:
		if strings.HasPrefix(sel, "refs/heads/") || strings.HasPrefix(sel, "refs/tags/") {
			t.refs.showRef(sel)
			a.refsView(t)
			return
		}
		a.changesPage(t)
	}
}

// changesPage is the page of the changes: the list beside what is chosen
// in it, or the review with the commit box under it.
func (a *App) changesPage(t *tab) {
	ui.Show(a.when(func() bool { return t.cv.mode == modeReview }), func() {
		// The commit box under the review, as under the list: what is
		// kept is committed without leaving it.
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Grow(1)).Children(func() { a.reviewView(t) })
			// As wide as under the list, not across the window.
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(live(a, func() float32 { return max(t.listW, leastListW) }))).
				Children(func() { a.commitBox(t) })
		})
	}, func() {
		a.keptSplit(&t.listW, leastListW, leastPatchW, func() { a.changesPane(t) }, func() { a.detail(t) }).
			Reset(420).Style(s.Width(s.Fill), s.Height(s.Fill))
	})
}

// bannerLead is a banner's text, which text builds, after g in col: it
// says at a glance what kind of banner it is. It takes the room the
// banner's buttons leave.
func bannerLead(g *ui.SVG, col s.Color, text func()) {
	ui.Row().Style(s.Gap(spaceS), s.Align(s.Center), s.Grow(1), s.Shrink(1)).Children(func() {
		ui.Icon(g).Style(s.FontSize(iconMedium), s.TextColor(col), s.NoShrink(true))
		text()
	})
}

func (a *App) trustBanner(t *tab) {
	ui.Row().Style(s.Padding(bannerPadY, insetX), s.Gap(spaceL), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
		bannerLead(glyphs().warning, s.Palette.Warning, func() { ui.Text(locales.RepoTrustBanner()).Style(s.Grow(1)) })
		ui.Button(locales.RepoTrust()).OnClick(a.on(func() {
			if err := t.s.Trust(); err != nil {
				a.notice = errText(err)
			}
		}))
	})
}

// heldBanner says the tab writes nothing while another program works
// in its worktree, and lets the user take it over.
func (a *App) heldBanner(t *tab) {
	ui.Row().Style(s.Padding(bannerPadY, insetX), s.Gap(spaceL), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
		bannerLead(glyphs().warning, s.Palette.Warning, func() { ui.Text(locales.RepoHeldBanner()).Style(s.Grow(1)) })
		ui.Button(locales.RepoTakeOver()).OnClick(a.on(t.s.TakeOver))
	})
}

// panicBanner says the repository's work stopped on a bug, and offers to
// open it again.
func (a *App) panicBanner(t *tab) {
	p := t.s.Panic
	ui.Row().Style(s.Padding(bannerPadY, insetX), s.Gap(spaceL), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
		bannerLead(glyphs().error, s.Palette.Danger, func() {
			ui.Text(locales.RepoPanic(p.Value)).Style(s.TextColor(s.Palette.Danger), s.Grow(1)).Selectable()
		})
		ui.Button(locales.RepoCopyDetails()).OnClick(a.on(func() {
			a.clip = p.Value + "\n\n" + p.Stack
		}))
		ui.Button(locales.RepoReopen()).OnClick(a.on(func() { a.reopen(t) }))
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

// sideRef is a ref a sidebar section lists, as its row shows it: a row
// is made anew only when what it shows changes, not as the refs are read
// again under it.
type sideRef struct {
	name, label, shown string
	current, hidden    bool
}

// sideWorktreeRow is a worktree the sidebar lists, and whether it is
// the main one.
type sideWorktreeRow struct {
	w    repo.Worktree
	main bool
}

func (a *App) sidebar(t *tab) {
	a.keep(func() {
		a.loadRefPrefs(t)
		// Where the branch checked out stands with its upstream, which
		// its row in an open Branches says, needs the refs read.
		if !a.shown("branches") || !t.open["branches"] {
			return
		}
		if head := t.s.State.Head; !head.Detached {
			heads := t.sideRefs.build(t).heads
			// Only the rows listed count: the search stops there.
			if slices.Contains(heads[:min(len(heads), sideLimit)], head.Target) {
				a.refIndex(t)
			}
		}
	})
	// The sections' open state is the tab's, which outlasts the sidebar:
	// a signal of it for each, made here so that a section made anew, as
	// its count changes, keeps it.
	openOf := func(key string) *ui.Signal[bool] {
		sig := ui.NewSignal(t.open[key])
		ui.Watch(sig.Get, func(v, _ bool) {
			if t.open[key] != v {
				t.open[key] = v
				a.changed()
			}
		})
		return sig
	}
	// A section's title holds its count, which mygo's section takes once:
	// a new count makes the section anew, its rows keyed by ref.
	section := func(key, heading string, open *ui.Signal[bool], refsOf func(*sideRefs) []string, prefix string) {
		if heading == "" {
			return
		}
		a.hideMenu(ui.SidebarSection(heading, open, func() {
			rows := live(a, func() []sideRef {
				st := t.s.State
				sr := t.sideRefs.build(t)
				refs := refsOf(sr)
				out := make([]sideRef, 0, min(len(refs), sideLimit))
				for _, r := range refs[:min(len(refs), sideLimit)] {
					label := redact.Control(strings.TrimPrefix(r, prefix))
					shown := label
					current := r == st.Head.Target && !st.Head.Detached
					if rs := &t.refs; current && prefix == "refs/heads/" && rs.info != nil && rs.byNameFor == rs.info {
						// Where the branch stands with its upstream,
						// where it is listed.
						if i, ok := rs.byName[r]; ok {
							b := rs.info.Branches[i]
							shown = locales.RepoSideBranch(label, b.Ahead, b.Behind)
						}
					}
					out = append(out, sideRef{name: r, label: label, shown: shown, current: current, hidden: sr.hidden[r]})
				}
				return out
			})
			ui.For(rows, func(r sideRef) string { return r.name }, func(r sideRef) {
				// The item cuts a long name at its end: the pointer
				// resting on it shows it whole.
				it := ui.SidebarItem(r.name, nil, r.shown).Tooltip(r.label)
				if r.current {
					it.Style(s.FontWeight(s.Bold))
				}
				if r.hidden {
					it.Style(s.TextColor(s.Palette.TextMuted)).Tooltip(locales.RepoHiddenRef(r.label))
				}
				a.sidebarRefMenu(it, t, r.name)
				it.OnPointer(func(ev ui.PointerEvent) {
					if ev.Kind == ui.PointerPress && ev.Clicks == 2 {
						a.sidebarSwitch(t, r.name)
						a.changed()
					}
				})
			})
			more := live(a, func() int { return len(refsOf(t.sideRefs.build(t))) - sideLimit })
			ui.Show(func() bool { return more() > 0 }, func() {
				ui.Text(func() string { return locales.RepoMore(more()) }).Style(s.Padding(rowPadY, insetX), s.TextColor(s.Palette.TextMuted))
			})
		}), key)
	}
	// heading is the title of section key, which has the refs refsOf
	// gives: "" while it is hidden or has none, which leaves it out.
	heading := func(key string, title func(int) string, refsOf func(*sideRefs) []string) string {
		if !a.shown(key) {
			return ""
		}
		if n := len(refsOf(t.sideRefs.build(t))); n > 0 {
			return title(n)
		}
		return ""
	}
	heads := func(sr *sideRefs) []string { return sr.heads }
	remotes := func(sr *sideRefs) []string { return sr.remotes }
	tags := func(sr *sideRefs) []string { return sr.tags }
	item := func(key, label string) {
		ui.Show(a.when(func() bool { return a.shown(key) }), func() {
			a.hideMenu(ui.SidebarItem(key, nil, label), key)
		})
	}
	// An item whose label changes, as a count: made anew with it, and
	// left out while label says "".
	itemOf := func(key string, label func() string) {
		ui.DynamicOn(live(a, func() string {
			if !a.shown(key) {
				return ""
			}
			return label()
		}), func(l string) {
			if l != "" {
				a.hideMenu(ui.SidebarItem(key, nil, l), key)
			}
		})
	}
	// The sidebar's item chosen is the tab's page, t.sel: what the user
	// chooses in it acts (chooseSidebar), and it follows the page as the
	// app changes it.
	sel := ui.NewSignal(t.sel)
	ui.Watch(live(a, func() string { return t.sel }), func(v, _ string) { sel.Set(v) })
	ui.Watch(sel.Get, func(v, _ string) {
		if v == t.sel {
			return
		}
		was := t.sel
		t.sel = v
		a.chooseSidebar(t, was)
		a.changed()
	})
	branchesOpen, remotesOpen, tagsOpen := openOf("branches"), openOf("remotes"), openOf("tags")
	worktreesOpen, submodulesOpen := openOf("worktrees"), openOf("submodules")
	// The sidebar holds what is used now and then; Changes and History,
	// used all day, are in the bar (viewSwitch). It runs from the views of
	// the refs to what else the repository holds, then the tools, under a
	// line between each.
	ui.Sidebar(sel, func() {
		item("refs", locales.RepoSectionRefs())
		itemOf(sidePulls, func() string {
			if a.hasPulls(t) {
				return a.pullsSection(t)
			}
			return ""
		})
		ui.Show(a.when(t.cmp.shown), func() {
			ui.SidebarItem(sideCompare, nil, locales.RepoSectionComparison())
		})
		// What the repository holds, made anew as a count in a title
		// changes: in one piece, after the line above it, as mygo spaces
		// a section from what comes before it in its own piece only.
		ui.DynamicOn(live(a, func() sideHeads {
			k := sideHeads{
				branches: heading("branches", locales.RepoSectionBranchesCount, heads),
				remotes:  heading("remotes", locales.RepoSectionRemotesCount, remotes),
				tags:     heading("tags", locales.RepoSectionTagsCount, tags),
			}
			if st := t.s.State.Status; st != nil && st.Branch.Stashes > 0 && a.shown(sideStashes) {
				k.stashes = locales.RepoSectionStashesCount(st.Branch.Stashes)
			}
			if n := len(t.s.State.Worktrees); n > 1 && a.shown("worktrees") {
				k.worktrees = n
			}
			if a.shown("submodules") {
				k.submodules = len(t.s.State.Submodules)
			}
			return k
		}), func(k sideHeads) {
			sideDivider()
			section("branches", k.branches, branchesOpen, heads, "refs/heads/")
			section("remotes", k.remotes, remotesOpen, remotes, "refs/remotes/")
			section("tags", k.tags, tagsOpen, tags, "refs/tags/")
			if k.stashes != "" {
				a.hideMenu(ui.SidebarItem(sideStashes, nil, k.stashes), sideStashes)
			}
			if n := k.worktrees; n > 0 {
				a.hideMenu(ui.SidebarSection(locales.RepoSectionWorktreesCount(n), worktreesOpen, func() {
					ui.SidebarItem(sideWorktrees, nil, locales.RepoAllWorktrees())
					ui.SidebarItem(sideNewWorktree, nil, locales.PaletteNewWorktree())
					rows := live(a, func() []sideWorktreeRow {
						ws := t.s.State.Worktrees
						out := make([]sideWorktreeRow, len(ws))
						for i, w := range ws {
							out[i] = sideWorktreeRow{w, i == 0}
						}
						return out
					})
					ui.For(rows, func(r sideWorktreeRow) string { return r.w.Path }, func(r sideWorktreeRow) {
						w := r.w
						it := ui.SidebarItem(sideWorktree+w.Path, nil, redact.Control(worktreeLabel(w)))
						switch {
						case w.Current:
							it.Style(s.FontWeight(s.Bold))
						case w.Prunable:
							it.Style(s.TextColor(s.Palette.Warning))
						}
						a.worktreeMenu(it, t, w, r.main)
					})
				}), "worktrees")
			}
			if n := k.submodules; n > 0 {
				a.partMenu(ui.SidebarSection(locales.RepoSectionSubmodulesCount(n), submodulesOpen, func() {
					ui.For(live(a, func() []repo.Submodule { return t.s.State.Submodules }), func(m repo.Submodule) string { return m.Path }, func(m repo.Submodule) {
						it := ui.SidebarItem(sideSubmodule+m.Path, nil, redact.Control(submoduleLabel(m)))
						if !m.Present {
							it.Style(s.TextColor(s.Palette.TextMuted))
						}
						a.submoduleMenu(it, t, m)
					})
				}), "submodules", a.submodulesMenu(t))
			}
		})
		ui.Show(a.when(func() bool { return slices.ContainsFunc(sideTools, a.shown) }), func() {
			sideDivider()
			// A few items, always open: nothing to fold away.
			ui.SidebarSection(locales.RepoSectionTools(), nil, func() {
				ui.Show(a.when(func() bool { return t.s.State.LFS }), func() {
					item(sideLocks, locales.RepoSectionLocks())
				})
				item("snapshots", locales.RepoSectionSnapshots())
				item("reflog", locales.RepoSectionReflog())
				item("log", locales.RepoSectionLog())
				item("stats", locales.RepoSectionStats())
			})
		})
	}).Label(locales.RepoSections()).Style(s.Height(s.Fill))
}

// sideHeads is what the sidebar's middle piece shows of the repository:
// the titles of its sections of refs and its stashes' item, "" for none,
// and how many worktrees and submodules it lists, 0 for none.
type sideHeads struct {
	branches, remotes, tags, stashes string
	worktrees, submodules            int
}

// sideTools are the keys of the sidebar's tools, at its end.
var sideTools = []string{sideLocks, "snapshots", "reflog", "log", "stats"}

// sideDivider is the line between the sidebar's groups.
func sideDivider() {
	ui.Divider().Style(s.Margin(spaceS, 0))
}

// The ids of sidebar items the sidebar makes itself; the others are the
// keys of its parts (sidebarParts) and ref names. A worktree's or a
// submodule's id is the prefix and its path.
const (
	sideChanges   = "changes"
	sideCompare   = "compare"
	sideWorktrees = "worktrees"
	// sideStashes is both the stashes item and its part.
	sideStashes   = "stashes"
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
	op := func() bool { return t.s.State.Operation == repo.Bisect }
	ui.Show(a.when(func() bool {
		st := t.s.State
		return op() || a.gitWarning != "" || st.WatchErr != nil || st.RefreshErr != nil || t.s.FetchStopped() != nil
	}), func() {
		ui.Row().Style(s.Padding(bannerPadY, insetX), s.Gap(spaceXL), s.Background(s.Palette.Surface)).Children(func() {
			ui.Show(a.when(op), func() {
				ui.Text(a.text(func() string { return locales.RepoOperationInProgress(string(t.s.State.Operation)) })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning))
			})
			ui.Show(a.when(func() bool { return a.gitWarning != "" }), func() {
				ui.Text(a.text(func() string { return a.gitWarning })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning), s.SingleLine(true))
			})
			ui.Show(a.when(func() bool { return t.s.State.WatchErr != nil }), func() {
				ui.Text(a.text(func() string {
					err := t.s.State.WatchErr
					if err == nil {
						return ""
					}
					if errors.Is(err, watch.ErrLimit) {
						return locales.RepoTooManyFolders()
					}
					return locales.RepoNotWatching(errText(err))
				})).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning), s.SingleLine(true), s.MaxWidth(560))
			})
			ui.Show(a.when(func() bool { return t.s.State.RefreshErr != nil }), func() {
				ui.Row().Style(s.Gap(spaceM), s.Align(s.Center), s.Shrink(1)).Children(func() {
					why := a.text(func() string {
						if err := t.s.State.RefreshErr; err != nil {
							return errText(err)
						}
						return ""
					})
					ui.Text(func() string { return locales.RepoRefreshFailed(oneLine(why())) }).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger), s.SingleLine(true), s.Shrink(1), s.MaxWidth(480)).Tooltip(why)
					// The folder moved, deleted or unmounted and back: opening
					// it again reads it whole.
					ui.Button(locales.RepoReopen()).OnClick(a.on(func() {
						a.reopen(t)
					}))
				})
			})
			ui.Show(a.when(func() bool { return t.s.FetchStopped() != nil }), func() {
				ui.Row().Style(s.Gap(spaceM), s.Align(s.Center), s.Shrink(1)).Children(func() {
					why := a.text(func() string {
						if err := t.s.FetchStopped(); err != nil {
							return failure(err)
						}
						return ""
					})
					ui.Text(func() string { return locales.RepoFetchStopped(oneLine(why())) }).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning), s.SingleLine(true), s.Shrink(1), s.MaxWidth(560)).Tooltip(why)
					ui.Button(locales.RepoResumeFetch()).OnClick(a.on(func() {
						t.s.ResumeFetch()
					}))
				})
			})
		})
	})
}

// activity shows the write running, in the tab bar, with what git
// printed last and a button that cancels it.
func (a *App) activity(t *tab) {
	ui.DynamicOn(live(a, func() *session.LogEntry { return runningWrite(t.s.Log) }), func(e *session.LogEntry) {
		if e == nil {
			return
		}
		ui.Row().Style(s.Gap(spaceS), s.Align(s.Center), s.Shrink(1)).Children(func() {
			ui.Spinner().Style(s.FontSize(textSmall)).Label(e.Name)
			ui.Text(a.text(func() string { return locales.RepoRunning(e.Name, e.Progress) })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MaxWidth(320), s.Shrink(1))
			closeButton(locales.RepoCancelRunning(e.Name)).OnClick(a.on(func() {
				e.Cancel()
			}))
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
// not read. On a row shown in the accent (k.accented), it is drawn in the
// row's text colour: its own colours can be the accent's and vanish on
// it.
func fileIcon(path string, k ink) {
	svg := fileicon.For(path)
	if svg == nil {
		ui.Box().Style(s.Width(iconLarge))
		return
	}
	own := func() {
		ui.Image(svg).Style(s.Width(iconLarge), s.Height(iconLarge)).Role(ui.RoleNone)
	}
	if k.on == nil {
		own()
		return
	}
	ui.Show(k.accented, func() {
		ui.Icon(svg).Style(s.FontSize(iconLarge), s.Width(iconLarge), s.Height(iconLarge), s.TextColor(k.Muted))
	}, own)
}

// pathLabel shows path shown, from showPath, in a list's row on one line.
// Cut, it loses its start and keeps its end, the file's name and the
// folders nearest it, and the pointer resting on it shows it whole. A
// path flagged comes after a warning glyph.
func pathLabel(shown string) ui.Element {
	if !flaggedShown(shown) {
		return ui.Text(shown).Style(s.SingleLine(true)).TruncateStart().Tooltip(shown)
	}
	// A warning before the quoted path, in the colour the caller gives
	// the text, which the row passes down to both.
	return ui.Row().Style(s.Gap(spaceXS), s.Align(s.Center), s.Shrink(1)).Tooltip(shown).Children(func() {
		ui.Icon(glyphs().warning).Style(s.FontSize(iconMedium), s.NoShrink(true))
		ui.Text(shown).Style(s.SingleLine(true), s.Shrink(1)).TruncateStart()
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
