package ui

import (
	"cmp"
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/library"
	"ramus/internal/session"
	"ramus/locales"
)

// repoPick is the repository picker: the button in the bar naming the
// repository shown, and the panel below it that finds a known one,
// switches to it when open or opens it, and adds another.
type repoPick struct {
	// shown is what its list last showed.
	shown shownRows
	open  bool
	query string
	// hi is the key of the row the arrows and the pointer are on, which
	// Enter chooses; rows move as briefs come in, the key stays.
	hi string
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
func (a *App) repoButton() {
	p := &a.repoPick
	a.keep(func() {
		if !p.open {
			a.stopBriefs()
		}
	})
	name := a.text(func() string {
		if t := a.current(); t != nil {
			return a.title(t)
		}
		return ""
	})
	icon := live(a, func() *ui.SVG {
		if t := a.current(); t != nil && p.briefs[t.key()].Fork {
			return glyphs().fork
		}
		return glyphs().repo
	})
	label := func() string { return locales.RepoPickerLabel(name()) }
	var b ui.Element
	ui.Toolbar(func() {
		b = ui.Button("").Label(label).Tooltip(locales.RepoPickerTooltip())
		b.Children(func() {
			ui.Row().Style(s.Gap(spaceS), s.Align(s.Center)).Children(func() {
				ui.Icon(icon).Style(s.FontSize(iconMedium), s.TextColor(s.Palette.TextMuted))
				ui.Text(name).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.MaxWidth(220)).TruncateMiddle()
				ui.Icon(glyphs().chevronDown).Style(s.FontSize(iconSmall), s.TextColor(s.Palette.TextMuted))
			})
		})
		b.OnClick(a.on(func() {
			if p.open {
				p.open = false
			} else {
				a.openRepoPicker()
			}
		}))
	}).Label(label)
	ui.Popover(b, field(a, &p.open), func(ui.Element) { a.repoPickPanel() })
}

// pickAt is the index in rows of the repository keyed key, -1 none.
func pickAt(rows []repoRow, key string) int {
	return slices.IndexFunc(rows, func(r repoRow) bool { return r.heading == "" && r.key == key })
}

// repoPickPanel is the picker's panel: made as it opens, it finds a
// repository as the query is typed, the arrows and the pointer move
// among them, and Enter or a click takes one.
func (a *App) repoPickPanel() {
	p := &a.repoPick
	rows := ui.NewMemoFunc(live(a, a.repoRows), slices.Equal[[]repoRow])
	open := func(path string) {
		p.open = false
		a.Open(path)
		a.changed()
	}
	var list *ui.ListElement[repoRow, string]
	// move takes the highlight to the next repository by d, bringing it
	// into view.
	move := func(d int) {
		rs := rows.Peek()
		for i := pickAt(rs, p.hi) + d; i >= 0 && i < len(rs); i += d {
			if rs[i].heading == "" {
				p.hi = rs[i].key
				if list != nil {
					list.ScrollTo(i, 0)
				}
				a.changed()
				return
			}
		}
	}
	ui.Column().Style(s.Width(repoPickWidth), s.Gap(spaceS)).Children(func() {
		ui.Row().Style(s.Gap(spaceS), s.Align(s.Center)).Children(func() {
			ui.SearchField(field(a, &p.query)).Placeholder(locales.RepoPickerSearch()).
				OnTextKey(func(k ui.TextKey) bool {
					if k.Mods != 0 {
						return false
					}
					switch k.Key {
					case ui.KeyDown:
						move(1)
					case ui.KeyUp:
						move(-1)
					default:
						return false
					}
					return true
				}).
				OnSubmit(func() {
					rs := rows.Peek()
					if at := pickAt(rs, p.hi); at >= 0 {
						open(rs[at].path)
					}
				}).
				Label(locales.RepoPickerSearch()).AutoFocus().Style(s.Grow(1))
			ui.PopoverMenuButton(locales.RepoPickerAdd(), func(m *ui.Menu) {
				for _, it := range []struct {
					label string
					run   func()
				}{
					{locales.KeysOpen(), a.pickAndOpen}, {locales.KeysClone(), func() { a.clone.open = true }}, {locales.KeysNew(), a.initAndOpen}, {"", nil},
					{locales.KeysRepositories(), a.openManager},
				} {
					if it.run == nil {
						m.Separator()
						continue
					}
					m.Item(it.label).OnClick(a.on(func() {
						p.open = false
						it.run()
					}))
				}
			})
		})
		ui.Show(func() bool { return len(rows.Get()) > 0 }, func() {
			// The rows made now show the highlight.
			a.keepPick(rows.Peek())
			// Rows come in above as repositories are opened: the list stays
			// where it is scrolled.
			list = ui.List(rows, func(r repoRow) string { return r.key }, func(r repoRow, _ ui.ListRow) {
				row := a.repoRowView(r, a.when(func() bool { return r.heading == "" && r.key == p.hi }))
				if r.heading != "" {
					return
				}
				// An open repository closes, and moves to a window of its
				// own, from its menu, as a tab did.
				row.ContextMenu(func(m *ui.Menu) {
					at := slices.IndexFunc(a.tabs, func(t *tab) bool { return t.is(r.path) })
					if at < 0 {
						return
					}
					ot := a.tabs[at]
					if a.NewWindow != nil {
						m.Item(locales.TabsMoveToNewWindow()).Disabled(len(a.tabs) < 2 || busyWrite(ot) != nil).OnClick(a.on(func() {
							p.open = false
							a.moveToNewWindow(slices.Index(a.tabs, ot))
						}))
					}
					a.editorMenu(m, ot)
					m.Separator()
					m.Item(locales.RepoPickerClose()).OnClick(a.on(func() { a.closeTab(slices.Index(a.tabs, ot)) }))
				})
				row.OnClick(func() { open(r.path) })
				// The pointer moving onto a row takes the highlight there;
				// resting while the rows under it change, as a query
				// filters them or the picker opens, it leaves it to the
				// arrows.
				row.OnPointerMove(func(float32, float32) {
					if p.hi != r.key {
						p.hi = r.key
						a.changed()
					}
				})
			}).Label(locales.RepoPickerList()).Style(s.Width(s.Fill), s.Height(func() float32 {
				return float32(min(len(rows.Get()), repoPickRows) * rowHeight)
			}))
			keepTop(list, rows.Get, func(r repoRow) string { return r.key })
			p.shown = rowsShown(list, rows.Peek, func(r repoRow) string { return r.key })
			// The highlight stays on a repository as the rows change, and
			// the list stays where it is scrolled as a query filters it:
			// the row Enter takes is brought into view.
			ui.WatchFunc(rows.Get, func(rs, _ []repoRow) {
				at, moved := a.keepPick(rs)
				if p.hiWith != p.query && at >= 0 {
					p.hiWith = p.query
					list.ScrollTo(at, 0)
				}
				if moved {
					a.changed()
				}
			}, nil)
		}, func() {
			ui.Text(locales.RepoPickerNone()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Padding(spaceM, spaceS))
		})
	})
}

// keepPick keeps the highlight on one of rows, the picker's, and
// returns its index, -1 for none, and whether it moved there.
func (a *App) keepPick(rows []repoRow) (int, bool) {
	p := &a.repoPick
	if at := pickAt(rows, p.hi); at >= 0 {
		return at, false
	}
	// Enter starts on a repository other than the one shown, where it
	// would do nothing; the shown one, when alone.
	cur := a.current()
	at := slices.IndexFunc(rows, func(r repoRow) bool { return r.heading == "" && (cur == nil || !cur.is(r.path)) })
	if at < 0 {
		at = slices.IndexFunc(rows, func(r repoRow) bool { return r.heading == "" })
	}
	if at < 0 {
		return -1, false
	}
	p.hi = rows[at].key
	return at, true
}

// openRepoPicker opens the repository picker, empty of a query, and
// reads again the briefs gone stale.
func (a *App) openRepoPicker() {
	p := &a.repoPick
	p.open, p.query, p.hi, p.hiWith = true, "", "", ""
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
// to pull. hi reports whether the row is highlighted.
func (a *App) repoRowView(r repoRow, hi func() bool) ui.Element {
	if r.heading != "" {
		return ui.Text(r.heading).Style(s.FontSize(textCaption), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Height(rowHeight), s.Padding(spaceS+2, spaceS, 0, spaceS))
	}
	brief := live(a, func() session.RepoBrief { return a.repoPick.briefs[r.path].RepoBrief })
	// openTab is the tab that has the repository open, nil none.
	openTab := live(a, func() *tab {
		if at := slices.IndexFunc(a.tabs, func(t *tab) bool { return t.is(r.path) }); at >= 0 {
			return a.tabs[at]
		}
		return nil
	})
	shown := a.when(func() bool { cur := a.current(); return cur != nil && cur.is(r.path) })
	type mark struct{ state, write string }
	state := live(a, func() mark {
		if t := openTab(); t != nil {
			state, write := tabState(t)
			return mark{state, write}
		}
		return mark{}
	})
	row := ui.Row().Style(s.Height(rowHeight), s.Padding(0, spaceS), s.Gap(spaceS), s.Align(s.Center), s.Radius(radiusControl), s.Cursor(s.CursorPointer),
		s.When(hi, s.Background(s.Palette.Accent))).Role(ui.RoleButton).Label(r.name).Tooltip(r.path)
	fg := func() s.Color {
		if hi() {
			return s.Palette.AccentText
		}
		return s.Palette.Text
	}
	k := pickInk(hi)
	// What the row says beyond its name, as assistive technology reads
	// it, in the order it shows it.
	row.Description(func() string {
		var said []string
		switch {
		case shown():
			said = append(said, locales.RepoPickerShown())
		case openTab() != nil:
			said = append(said, locales.RepoPickerOpen())
		}
		switch m := state(); m.state {
		case "running":
			said = append(said, locales.RepoPickerRunning(m.write))
		case "changed":
			said = append(said, locales.RepoPickerChanged())
		}
		b := brief()
		if b.Ahead > 0 {
			said = append(said, locales.RepoPickerAheadLabel(b.Ahead))
		}
		if b.Behind > 0 {
			said = append(said, locales.RepoPickerBehindLabel(b.Behind))
		}
		return strings.Join(said, "\n")
	})
	row.Children(func() {
		// A check by the repository shown; the others open are in their
		// own group.
		ui.Show(shown, func() {
			ui.Icon(glyphs().check).Style(s.FontSize(iconMedium), s.Width(markW), s.TextColor(fg))
		}, func() {
			ui.Box().Style(s.Width(markW))
		})
		ui.Icon(func() *ui.SVG {
			if brief().Fork {
				return glyphs().fork
			}
			return glyphs().repo
		}).Style(s.FontSize(iconMedium), s.TextColor(k.Muted))
		ui.Text(r.name).Style(s.SingleLine(true), s.Shrink(1), s.Grow(1), s.TextColor(fg)).TruncateMiddle()
		// Its branch, and a dot while it has changes, as its tab has.
		ui.Show(func() bool { return openTab() != nil }, func() {
			ui.Text(a.text(func() string {
				t := openTab()
				if t == nil {
					return ""
				}
				head := t.s.State.Head
				if head.Detached {
					return locales.BranchPickerDetached()
				}
				return redact.Control(strings.TrimPrefix(head.Target, "refs/heads/"))
			})).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true), s.Shrink(2)).TruncateMiddle()
			ui.DynamicOn(state, func(m mark) { tabMark(m.state, m.write, k.Muted) })
		})
		type counts struct{ ahead, behind int }
		ui.DynamicOn(func() counts { b := brief(); return counts{b.Ahead, b.Behind} }, func(c counts) {
			aheadBehind(k, c.ahead, c.behind, "")
		})
	})
	return row
}
