package ui

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/library"
	"ramus/internal/session"
	"ramus/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// repoPick is the repository picker: the button in the bar naming the
// repository shown, and the panel below it that finds a known one,
// switches to it when open or opens it, and adds another.
type repoPick struct {
	open  bool
	query string
	// hi is the key of the row the arrows and the pointer are on, which
	// Enter chooses; rows move as briefs come in, the key stays.
	hi string
	// ptr is where the pointer was on the last frame: the pointer moving
	// onto a row takes hi there, but resting while the rows under it
	// change, as a query filters them or the picker opens, leaves hi to
	// the arrows.
	ptr  pointerAt
	list ui.ListState
	// hiWith is the query the list last brought hi into view for.
	hiWith string
	// briefs are what was read of each repository, by path; stop ends
	// the reading under way, and reading waits for it, for a test to
	// before the repositories' folders go.
	briefs  map[string]briefAt
	stop    context.CancelFunc
	reading sync.WaitGroup
}

type briefAt struct {
	session.RepoBrief
	at time.Time
}

// repoRow is a repository in the picker, or a heading. key tells apart
// a repository listed twice, as recent and under its owner.
type repoRow struct {
	key, path, name, heading string
}

const (
	repoPickWidth = 340
	repoPickRows  = 14 // shown before the list scrolls
	// repoPickRecent is how many recent repositories head the list.
	repoPickRecent = 3
	// briefFresh is how long a brief stands before the picker opening
	// reads it again; briefWorkers how many repositories are read at
	// once, and maxBriefs how many in all, the most recent.
	briefFresh   = time.Minute
	briefWorkers = 2
	maxBriefs    = 200
)

// repoButton names the repository shown and opens the picker.
func (a *App) repoButton(t *tab) {
	c := ui.Current()
	p := &a.repoPick
	name, icon := "", glyphs().repo
	if t != nil {
		name = a.title(t)
		if p.briefs[t.key()].Fork {
			icon = glyphs().fork
		}
	}
	label := locales.RepoPickerLabel(name)
	var b ui.Element
	ui.Toolbar(func() {
		b = ui.Button("").Label(label).Tooltip(locales.RepoPickerTooltip())
		b.Children(func() {
			ui.Row().Style(style.Gap(spaceS), style.Align(style.Center)).Children(func() {
				ui.Icon(icon).Style(style.FontSize(iconMedium), style.TextColor(style.Palette.TextMuted))
				ui.Text(name).Style(style.FontWeight(style.Bold), style.SingleLine(true), style.MaxWidth(220)).TruncateMiddle()
				ui.Icon(glyphs().chevronDown).Style(style.FontSize(iconSmall), style.TextColor(style.Palette.TextMuted))
			})
		})
		if b.Clicked() {
			if p.open {
				p.open = false
			} else {
				a.openRepoPicker()
			}
		}
	}).Label(label)
	if !p.open {
		a.stopBriefs()
		return
	}
	open, add := "", ""
	closing, moving := -1, -1
	var act func()
	// TODO(mygo 1.0): ui.Popover takes a signal in 1.0, not a pointer: keep p.open in a *ui.Signal and pass it
	ui.Popover(b, &p.open, func() {
		ui.Column().Style(style.Width(repoPickWidth), style.Gap(spaceS)).Children(func() {
			var f ui.Element
			ui.Row().Style(style.Gap(spaceS), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep p.query in a *ui.Signal and pass it
				f = ui.SearchField(&p.query).Placeholder(locales.RepoPickerSearch()).Label(locales.RepoPickerSearch()).AutoFocus().Style(style.Grow(1))
				ui.PopoverMenuButton(locales.RepoPickerAdd(), func(m *ui.Menu) {
					for _, it := range []struct{ id, label string }{
						{"open", locales.KeysOpen()}, {"clone", locales.KeysClone()}, {"new", locales.KeysNew()}, {"", ""},
						{"repositories", locales.KeysRepositories()},
					} {
						if it.id == "" {
							m.Separator()
						} else if m.Item(it.label).Chosen() {
							add = it.id
						}
					}
				})
			})
			rows := a.repoRows()
			at := slices.IndexFunc(rows, func(r repoRow) bool { return r.heading == "" && r.key == p.hi })
			if at < 0 {
				// Enter starts on a repository other than the one shown,
				// where it would do nothing; the shown one, when alone.
				cur := a.current()
				at = slices.IndexFunc(rows, func(r repoRow) bool { return r.heading == "" && (cur == nil || !cur.is(r.path)) })
				if at < 0 {
					at = slices.IndexFunc(rows, func(r repoRow) bool { return r.heading == "" })
				}
				if at >= 0 {
					p.hi = rows[at].key
				}
			}
			if p.hiWith != p.query && at >= 0 {
				// The list stays where it is scrolled as a query filters
				// it: the row Enter takes is brought into view.
				p.hiWith = p.query
				p.list.ScrollIntoView(at)
			}
			move := func(d int) {
				for i := at + d; i >= 0 && i < len(rows); i += d {
					if rows[i].heading == "" {
						p.hi = rows[i].key
						p.list.ScrollIntoView(i)
						return
					}
				}
			}
			switch {
			case f.Shortcut(0, ui.KeyDown):
				move(1)
			case f.Shortcut(0, ui.KeyUp):
				move(-1)
			}
			if f.Submitted() && at >= 0 {
				open = rows[at].path
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(rows) == 0 {
				ui.Text(locales.RepoPickerNone()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Padding(spaceM, spaceS))
				return
			}
			hover := ""
			// Rows come in above as repositories are opened: the list stays
			// where it is scrolled.
			p.list.Key, p.list.KeepOffset = func(i int) any { return rows[i].key }, true
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			// TODO(mygo 1.0): .Height(float32(min(len(rows), repoPickRows) * rowHeight)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			list := ui.List(&p.list, len(rows), func(i int) {
				r := a.repoRowView(rows[i], rows[i].heading == "" && rows[i].key == p.hi)
				if rows[i].heading != "" {
					return
				}
				// An open repository closes, and moves to a window of its
				// own, from its menu, as a tab did.
				if at := slices.IndexFunc(a.tabs, func(t *tab) bool { return t.is(rows[i].path) }); at >= 0 {
					ot := a.tabs[at]
					r.ContextMenu(func(m *ui.Menu) {
						if a.NewWindow != nil && m.Item(locales.TabsMoveToNewWindow()).Disabled(len(a.tabs) < 2 || busyWrite(ot) != nil).Chosen() {
							moving = at
						}
						a.editorMenu(m, ot, &act)
						m.Separator()
						if m.Item(locales.RepoPickerClose()).Chosen() {
							closing = at
						}
					})
				}
				// TODO(mygo 1.0): this handler changes open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				r.OnClick(func() {
					open = rows[i].path
				})
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if r.Hovered() {
					hover = rows[i].key
				}
			}).Label(locales.RepoPickerList()).Style(style.Width(style.Fill), style.Height(float32(min(len(rows), repoPickRows)*rowHeight)))
			// Where the pointer is in the window, known once the list was
			// laid out: the list drawn under a pointer at rest is no move.
			// TODO(mygo 1.0): PointerPosition is gone: .OnPointerMove(func(x, y float32) { … }), or X and Y of .OnPointer's ui.PointerEvent
			x, y, _ := list.PointerPosition()
			b := list.Bounds()
			ptr := pointerAt{x: b.X + x, y: b.Y + y, known: b.W > 0 && b.H > 0}
			moved := p.ptr.known && ptr.known && ptr != p.ptr
			p.ptr = ptr
			if moved && hover != "" && hover != p.hi {
				// The rows are drawn: draw them again with the highlight
				// under the pointer, or it shows a move late.
				p.hi = hover
				// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
				c.AnimationFrame()
			}
		})
	})
	if act != nil {
		act()
	}
	switch {
	case closing >= 0:
		a.closeTab(closing)
	case moving >= 0:
		p.open = false
		a.moveToNewWindow(moving)
	case open != "":
		p.open = false
		a.Open(open)
	case add != "":
		p.open = false
		switch add {
		case "open":
			a.pickAndOpen()
		case "clone":
			a.clone.open = true
		case "new":
			a.initAndOpen()
		case "repositories":
			a.openManager()
		}
	}
	if !p.open {
		a.stopBriefs()
	}
}

// pointerAt is where the pointer is in the window, and whether that is
// known.
type pointerAt struct {
	x, y  float32
	known bool
}

// openRepoPicker opens the repository picker, empty of a query, and
// reads again the briefs gone stale.
func (a *App) openRepoPicker() {
	p := &a.repoPick
	p.open, p.query, p.hi, p.ptr, p.hiWith = true, "", "", pointerAt{}, ""
	a.readBriefs()
}

// readBriefs reads, a few at a time off the main thread, the briefs of
// the repositories open and of the most recent the library knows that
// are missing or stale, and forgets those of repositories it no longer
// knows.
func (a *App) readBriefs() {
	p := &a.repoPick
	if a.Library == nil || a.Runner == nil {
		return
	}
	a.stopBriefs()
	known := a.pickerRepos()
	keep := make(map[string]briefAt, len(known))
	now := a.Now()
	var stale []string
	for _, r := range known {
		b, ok := p.briefs[r.Path]
		if ok {
			keep[r.Path] = b
		}
		if !ok || now.Sub(b.at) >= briefFresh {
			stale = append(stale, r.Path)
		}
	}
	p.briefs = keep
	if len(stale) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.stop = cancel
	runner, update := a.Runner, a.Update
	var trusted func(string) bool
	if ts := a.Trust; ts != nil {
		trusted = ts.Trusted
	}
	jobs := make(chan string, len(stale))
	for _, path := range stale {
		jobs <- path
	}
	close(jobs)
	for range min(briefWorkers, len(stale)) {
		p.reading.Add(1)
		a.goWork(nil, func() {
			defer p.reading.Done()
			for path := range jobs {
				if ctx.Err() != nil {
					return
				}
				b := session.ReadBrief(ctx, runner, trusted, path)
				if ctx.Err() != nil {
					return
				}
				update(func() {
					if ctx.Err() == nil {
						p.briefs[path] = briefAt{b, a.Now()}
					}
				})
			}
		})
	}
}

// stopBriefs ends the reading of briefs under way; what is read stays.
func (a *App) stopBriefs() {
	if p := &a.repoPick; p.stop != nil {
		p.stop()
		p.stop = nil
	}
}

// pickerRepos are the most recent repositories the library knows, and
// those open that it does not: one is always there to switch to, even
// before the library has it written, or when it is a worktree, which the
// library does not keep.
func (a *App) pickerRepos() []library.Repo {
	all := a.Library.Recent(maxBriefs)
	for _, t := range a.tabs {
		if !slices.ContainsFunc(all, func(r library.Repo) bool { return t.is(r.Path) }) {
			all = append(all, library.Repo{Path: t.key(), Name: a.title(t)})
		}
	}
	return all
}

// unlisted reports a repository the picker leaves out while it is not
// open: a worktree, which its repository lists, as a library written
// before worktrees were kept out of it may hold, and a folder gone.
func (a *App) unlisted(path string) bool {
	b := a.repoPick.briefs[path]
	return (b.Worktree || b.Gone) && !a.Has(path)
}

// repoRows are the picker's rows. A query lists the repositories it
// finds, best first. Without one: those open in the window, the few
// opened last of the others, the favourites,
// then every repository under the group the user put it in, or else
// under the owner of its remote, as GitHub Desktop has them; one with
// no owner known goes under Other. Worktrees and folders gone are left
// out (unlisted), but of the favourites and the groups, where the user
// put them.
func (a *App) repoRows() []repoRow {
	p := &a.repoPick
	if a.Library == nil {
		return nil
	}
	// Each row's key is its own: a section's names its kind, as a group
	// or an owner may have the name of another section, and a library
	// edited by hand may list a repository twice.
	var rows []repoRow
	seen := map[string]bool{}
	add := func(r repoRow) {
		if !seen[r.key] {
			seen[r.key] = true
			rows = append(rows, r)
		}
	}
	row := func(under string, r library.Repo) repoRow {
		return repoRow{key: under + "\x00" + r.Path, path: r.Path, name: r.Name}
	}
	if q := strings.TrimSpace(p.query); q != "" {
		for _, r := range a.Library.Search(q) {
			if !a.unlisted(r.Path) {
				add(row("", r))
			}
		}
		return rows
	}
	section := func(kind, heading string, repos []library.Repo) {
		if len(repos) == 0 {
			return
		}
		under := kind + "\x00" + heading
		add(repoRow{key: under, heading: heading})
		for _, r := range repos {
			add(row(under, r))
		}
	}
	current := ""
	if t := a.current(); t != nil {
		current = t.s.Path
	}
	all := slices.DeleteFunc(a.pickerRepos(), func(r library.Repo) bool { return a.unlisted(r.Path) })
	// The repositories open in the window are its tabs, and the button
	// names the one shown: the recent ones are those not open, and the
	// open ones are listed with the others, under their group or owner.
	var recent []library.Repo
	for _, r := range all {
		if len(recent) == repoPickRecent {
			break
		}
		if r.Path != current && !a.Has(r.Path) {
			recent = append(recent, r)
		}
	}
	section("recent", locales.RepoPickerRecent(), recent)
	section("favourites", locales.RepoPickerFavourites(), a.Library.Favourites())

	byPath := make(map[string]library.Repo, len(all))
	for _, r := range all {
		byPath[r.Path] = r
	}
	byName := func(rs []library.Repo) []library.Repo {
		slices.SortFunc(rs, func(x, y library.Repo) int {
			return cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		})
		return rs
	}
	grouped := map[string]bool{}
	for _, g := range a.Library.Groups() {
		var in []library.Repo
		for _, path := range g.Paths {
			r, ok := byPath[path]
			if !ok {
				r = library.Repo{Path: path, Name: filepath.Base(path)}
			}
			grouped[path] = true
			in = append(in, r)
		}
		section("group", g.Name, byName(in))
	}
	owners := map[string][]library.Repo{}
	var other []library.Repo
	for _, r := range all {
		if grouped[r.Path] {
			continue
		}
		if o := p.briefs[r.Path].Owner; o != "" {
			owners[o] = append(owners[o], r)
		} else {
			other = append(other, r)
		}
	}
	names := make([]string, 0, len(owners))
	for o := range owners {
		names = append(names, o)
	}
	slices.SortFunc(names, func(x, y string) int { return cmp.Compare(strings.ToLower(x), strings.ToLower(y)) })
	for _, o := range names {
		section("owner", o, byName(owners[o]))
	}
	section("other", locales.RepoPickerOther(), byName(other))
	return rows
}

// repoRowView builds a row of the picker: a heading, or a repository
// with a check by the one shown, its icon, for one open its branch and a
// dot while it has changes, and the commits its branch has to push and
// to pull.
func (a *App) repoRowView(r repoRow, hi bool) ui.Element {
	c := ui.Current()
	th := c.Theme()
	if r.heading != "" {
		return ui.Text(r.heading).Style(style.FontSize(textCaption), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Height(rowHeight), style.Padding(spaceS+2, spaceS, 0, spaceS))
	}
	b := a.repoPick.briefs[r.path]
	row := ui.Row().Style(style.Height(rowHeight), style.Padding(0, spaceS), style.Gap(spaceS), style.Align(style.Center), style.Radius(th.Radius), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(r.name).Tooltip(r.path)
	fg, k := style.Palette.Text, pickInk(th, hi)
	if hi {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(style.Palette.Accent)
		fg = style.Palette.AccentText
	}
	var open *tab
	if at := slices.IndexFunc(a.tabs, func(t *tab) bool { return t.is(r.path) }); at >= 0 {
		open = a.tabs[at]
	}
	row.Children(func() {
		// A check by the repository shown; the others open are in their
		// own group.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if cur := a.current(); cur != nil && cur.is(r.path) {
			row.Description(locales.RepoPickerShown())
			ui.Icon(glyphs().check).Style(style.FontSize(iconMedium), style.Width(markW), style.TextColor(fg))
		} else {
			if open != nil {
				row.Description(locales.RepoPickerOpen())
			}
			ui.Box().Style(style.Width(markW))
		}
		icon := glyphs().repo
		if b.Fork {
			icon = glyphs().fork
		}
		// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Icon(icon).Style(style.FontSize(iconMedium), style.TextColor(k.Muted))
		ui.Text(r.name).Style(style.SingleLine(true), style.Shrink(1), style.Grow(1), style.TextColor(fg)).TruncateMiddle()
		if open != nil {
			// Its branch, and a dot while it has changes, as its tab has.
			head := open.s.State.Head
			branch := strings.TrimPrefix(head.Target, "refs/heads/")
			if head.Detached {
				branch = locales.BranchPickerDetached()
			}
			// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(redact.Control(branch)).Style(style.FontSize(textSmall), style.TextColor(k.Muted), style.SingleLine(true), style.Shrink(2)).TruncateMiddle()
			state, write := tabState(open)
			switch state {
			case "running":
				row.Description(locales.RepoPickerRunning(write))
			case "changed":
				row.Description(locales.RepoPickerChanged())
			}
			tabMark(state, write, k.Muted)
		}
		describeAheadBehind(row, b.Ahead, b.Behind)
		aheadBehind(k, b.Ahead, b.Behind, "")
	})
	return row
}
