package ui

import (
	"cmp"
	"context"
	"encoding/hex"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/refs"
	"ramus/internal/session"
	"ramus/locales"
)

// branchPick is the branch picker of a tab: the button in the tab bar
// naming the branch checked out, and the panel below it that switches.
type branchPick struct {
	// shown is what its list last showed.
	shown shownRows
	open  bool
	query string
	// hi is the row the arrows and the pointer are on, which Enter
	// chooses.
	hi int
	// hover is the row under the pointer, -1 none: the pointer moving
	// onto a row takes hi there, but resting on one leaves hi to the
	// arrows.
	hover int
	// reveal asks for the row hi to be brought into view.
	reveal bool
	// fetchErr is why the fetch the picker started failed, "" when it
	// did not.
	fetchErr string
	// rows are those matching query, rebuilt as it or the refs change.
	rows []pickRow
	// rowsFor is the refs they were built from, and their pins.
	rowsFor  *refs.List
	rowsGen  int
	rowsWith string
	rowsInfo *session.RefInfo
	// info indexes the local branches of infoFor by full name, for the
	// state each row shows.
	info    map[string]session.BranchInfo
	infoFor *session.RefInfo
	// heads are the local branches in the order listed, for the refs,
	// pins and state of headsFor: sorted once, not as each key is typed.
	heads    []string
	headsFor headsKey
}

type headsKey struct {
	refs *refs.List
	gen  int
	info *session.RefInfo
}

// pickRow is a branch in the picker, or the heading of the remote ones.
type pickRow struct {
	ref     string
	heading string
}

const (
	// pickFresh is how long a fetch keeps the picker from starting
	// another.
	pickFresh = time.Minute
	pickWidth = 400
	pickRows  = 10 // shown before the list scrolls
)

// branchButton names the branch checked out and opens the picker.
func (a *App) branchButton(t *tab) {
	p := &t.pick
	name := a.text(func() string {
		head := t.s.State.Head
		if head.Detached {
			return locales.BranchPickerDetached()
		}
		return redact.Control(strings.TrimPrefix(head.Target, "refs/heads/"))
	})
	label := a.text(func() string { return locales.BranchPickerLabel(name()) })
	var b ui.Element
	ui.Toolbar(func() {
		b = ui.Button("").Label(label).Tooltip(locales.BranchPickerTooltip())
		b.Children(func() {
			ui.Row().Style(s.Gap(spaceS), s.Align(s.Center)).Children(func() {
				ui.Icon(glyphs().branch).Style(s.FontSize(iconMedium), s.TextColor(s.Palette.TextMuted))
				ui.Text(name).Style(s.SingleLine(true), s.MaxWidth(220)).TruncateMiddle()
				ui.Icon(glyphs().chevronDown).Style(s.FontSize(iconSmall), s.TextColor(s.Palette.TextMuted))
			})
		})
		b.OnClick(a.on(func() {
			if p.open {
				p.open = false
			} else {
				a.openPicker(t)
			}
		}))
	}).Label(label)
	ui.Popover(b, field(a, &p.open), func(ui.Element) { a.pickerPanel(t) })
}

// pickerPanel is what the branch picker of tab t shows while open: the
// query, and the branches matching it.
func (a *App) pickerPanel(t *tab) {
	p := &t.pick
	// The branches' state read again as the refs change, as the fetch
	// the picker started lands: their counts against their upstreams.
	a.keep(func() {
		if p.open {
			a.loadRefs(t)
			p.build(t)
		}
	})
	var list *ui.ListElement[pickRow, pickRow]
	canCreate := func() bool { return !t.s.State.Head.Unborn && len(t.s.State.Head.OID) > 0 }
	choose := func(r pickRow) {
		p.open = false
		a.switchTo(t, r.ref)
	}
	newBranch := func() {
		p.open = false
		a.branchUI = branchDialog{open: true, t: t, commit: hex.EncodeToString(t.s.State.Head.OID), name: strings.TrimSpace(p.query), checkout: true}
	}
	move := func(d int) {
		for i := p.hi + d; i >= 0 && i < len(p.rows); i += d {
			if p.rows[i].heading == "" {
				p.hi = i
				if list != nil {
					list.ScrollTo(i, 0)
				}
				return
			}
		}
	}
	// What a branch's menu does, which closes the picker first.
	closing := func(fn func()) func() {
		return a.on(func() {
			p.open = false
			fn()
		})
	}
	hover := s.Hover(s.Background(s.Palette.SurfaceHover))
	ui.Column().Style(s.Width(pickWidth), s.Gap(spaceS)).Children(func() {
		ui.Row().Style(s.Gap(spaceS), s.Align(s.Center)).Children(func() {
			f := ui.SearchField(field(a, &p.query)).Placeholder(locales.BranchPickerSearch()).OnSubmit(a.on(func() {
				switch {
				case p.hi >= 0 && p.hi < len(p.rows):
					choose(p.rows[p.hi])
				case len(p.rows) == 0 && strings.TrimSpace(p.query) != "" && canCreate():
					// A name no branch has: make it, as New Branch would.
					newBranch()
				}
			}))
			f.Label(locales.BranchPickerSearch()).AutoFocus().Style(s.Grow(1)).
				OnShortcut(0, ui.KeyDown, a.on(func() { move(1) })).
				OnShortcut(0, ui.KeyUp, a.on(func() { move(-1) }))
			ui.Show(a.when(t.s.Fetching), func() {
				ui.Spinner().Style(s.FontSize(textSmall)).Label(locales.BranchPickerFetching())
			})
		})
		ui.Show(a.when(func() bool { return len(p.rows) == 0 }), func() {
			query := func() string { return strings.TrimSpace(p.query) }
			ui.Show(a.when(func() bool { return query() != "" && canCreate() }), func() {
				// What Enter does with a name no branch has, in view.
				create := a.text(func() string { return locales.BranchPickerCreate(query()) })
				nb := ui.ButtonBase().Style(s.Padding(rowPadY, spaceS), s.Radius(radiusControl), s.Width(s.Fill), s.Justify(s.Start), hover).Label(create)
				nb.Children(func() { ui.Text(create).Style(s.SingleLine(true)).TruncateMiddle() })
				nb.OnClick(a.on(newBranch))
			}, func() {
				ui.Text(locales.BranchPickerNone()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Padding(spaceM, spaceS))
			})
		}, func() {
			rows := live(a, func() []pickRow { return p.rows })
			// A branch is known by its row: a menu opened on it acts on it,
			// by then perhaps at another index as the fetch landed or the
			// branches were sorted.
			list = ui.List(rows, func(r pickRow) pickRow { return r }, func(r pickRow, lr ui.ListRow) {
				row := a.pickRowView(t, p, r, func() bool { a.track(); return p.hi == lr.Index() })
				if r.heading != "" {
					return
				}
				ref := r.ref
				row.ContextMenu(func(m *ui.Menu) {
					if strings.HasPrefix(ref, "refs/remotes/") {
						a.remoteBranchMenu(m, t, ref, closing)
					} else if b, ok := p.info[ref]; ok {
						a.branchMenu(m, t, b, closing)
					}
				})
				row.OnClick(a.on(func() { choose(r) }))
				// The pointer moving onto a row takes the arrows' row there;
				// resting on one leaves it to the arrows.
				row.OnHover(func(in bool) {
					i := lr.Index()
					switch {
					case in:
						p.hover = i
						if i != p.hi {
							p.hi = i
							a.changed()
						}
					case p.hover == i:
						p.hover = -1
					}
				})
			}).RowHeight(rowHeight).Label(locales.BranchPickerList()).
				Style(s.Width(s.Fill), s.Height(func() float32 { return float32(min(len(rows()), pickRows) * rowHeight) }))
			p.shown = rowsShown(list, func() []pickRow { return p.rows }, func(r pickRow) pickRow { return r })
			// The rows are filtered as the user types and sorted again as
			// their state comes: the list stays where it is scrolled, by
			// rows, not with the row at its top, and brings the row Enter
			// takes into view when a query moved it. Built anew, each set
			// of rows starts an array of its own.
			ui.Watch(live(a, func() *pickRow {
				if len(p.rows) == 0 {
					return nil
				}
				return &p.rows[0]
			}), func(v, prev *pickRow) {
				reveal := p.reveal && p.hi >= 0
				p.reveal = false
				if prev == nil || v == nil {
					// Made with these rows, at their top.
					if reveal {
						list.ScrollTo(p.hi, 0)
					}
					return
				}
				// As the last frame showed it, before the rows came.
				first, last := list.Visible()
				switch {
				case reveal && p.hi < first:
					list.ScrollTo(p.hi, s.Start)
				case reveal && p.hi >= last:
					list.ScrollTo(p.hi, s.End)
				default:
					list.ScrollTo(max(first, 0), s.Start)
				}
			})
		})
		ui.Show(a.when(func() bool { return p.fetchErr != "" }), func() {
			ui.Row().Style(s.Gap(spaceM), s.Align(s.Center), s.Padding(0, spaceS)).Children(func() {
				ui.Text(a.text(func() string { return p.fetchErr })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger), s.Grow(1), s.Shrink(1))
				ui.Button(locales.BranchPickerRetry()).Style(s.FontSize(textSmall)).OnClick(a.on(func() {
					a.fetchForPicker(t)
				}))
			})
		})
		ui.Show(a.when(canCreate), func() {
			ui.Divider()
			// Its text starts where the branches' names do, past the check.
			nb := ui.ButtonBase().Style(s.Padding(rowPadY, spaceS, rowPadY, spaceS+markW+spaceS), s.Radius(radiusControl), s.Width(s.Fill), s.Justify(s.Start), hover)
			nb.Children(func() { ui.Text(locales.KeysNewBranch()) })
			nb.OnClick(a.on(newBranch))
		})
	})
}

// openPicker opens the branch picker of tab t, empty of a query.
func (a *App) openPicker(t *tab) {
	p := &t.pick
	p.open, p.query, p.hi, p.hover, p.rowsFor, p.fetchErr = true, "", -1, -1, nil, ""
	a.loadRefs(t)
	// The remote branches are as the last fetch left them: fetch, unless
	// one just ran or the user stopped this repository fetching.
	a.loadRefPrefs(t)
	if !t.prefs.fetchOff {
		a.fetchFor(t, pickFresh)
	}
}

// fetchForPicker fetches again for the picker, whatever just ran.
func (a *App) fetchForPicker(t *tab) {
	t.pick.fetchErr = ""
	a.fetchFor(t, 0)
}

func (a *App) fetchFor(t *tab, fresh time.Duration) {
	p := &t.pick
	t.s.FetchFresh(fresh, func(err error) {
		if err != nil && !errors.Is(err, context.Canceled) {
			p.fetchErr = locales.BranchPickerFetchFailed(oneLine(failure(err)))
		}
	})
}

// indexInfo keeps the local branches' state by name, read with the
// branches view's refs.
func (p *branchPick) indexInfo(t *tab) {
	info := t.refs.info
	if info == p.infoFor {
		return
	}
	p.infoFor, p.info = info, nil
	if info == nil {
		return
	}
	p.info = make(map[string]session.BranchInfo, len(info.Branches))
	for _, b := range info.Branches {
		p.info[b.Name] = b
	}
}

// pickRowView builds a row of the picker: a heading, or a branch with a
// check by the one checked out, in the accent while hi reports so.
func (a *App) pickRowView(t *tab, p *branchPick, r pickRow, hi func() bool) ui.Element {
	if r.heading != "" {
		return ui.Text(r.heading).Style(s.FontSize(textCaption), s.TextColor(s.Palette.TextMuted), s.Height(rowHeight), s.Padding(spaceS+2, spaceS, 0, spaceS))
	}
	k := pickInk(hi)
	fg := func() s.Color {
		if hi() {
			return s.Palette.AccentText
		}
		return s.Palette.Text
	}
	current := func() bool {
		head := t.s.State.Head
		return r.ref == head.Target && !head.Detached
	}
	type state struct {
		b  session.BranchInfo
		ok bool
	}
	info := live(a, func() state {
		b, ok := p.info[r.ref]
		return state{b, ok}
	})
	row := ui.Row().Style(s.Height(rowHeight), s.Padding(0, spaceS), s.Gap(spaceS), s.Align(s.Center), s.Radius(radiusControl), s.Cursor(s.CursorPointer),
		s.Background(func() s.Color {
			if hi() {
				return s.Palette.Accent
			}
			return s.Transparent
		})).Role(ui.RoleButton).Label(redact.Control(shortRef(r.ref)))
	// Whether it is checked out, and the commits to push and to pull that
	// the row draws, each said in a line of its own.
	row.Description(func() string {
		a.track()
		var says []string
		if current() {
			says = append(says, locales.BranchPickerCurrent())
		}
		if st := info(); st.ok && st.b.Upstream != "" && !st.b.Gone {
			if st.b.Ahead > 0 {
				says = append(says, locales.RepoPickerAheadLabel(st.b.Ahead))
			}
			if st.b.Behind > 0 {
				says = append(says, locales.RepoPickerBehindLabel(st.b.Behind))
			}
		}
		return strings.Join(says, "\n")
	})
	row.Children(func() {
		ui.Show(a.when(current), func() {
			ui.Icon(glyphs().check).Style(s.FontSize(iconMedium), s.Width(markW), s.TextColor(fg))
		}, func() {
			ui.Box().Style(s.Width(markW))
		})
		ui.Text(redact.Control(shortRef(r.ref))).Style(s.SingleLine(true), s.Shrink(1), s.Grow(1), s.TextColor(fg)).TruncateMiddle()
		ui.DynamicOn(info, func(st state) {
			if !st.ok {
				return
			}
			b := st.b
			if b.Worktree != "" {
				ui.Text(locales.RefsInWorktree(redact.Control(filepath.Base(b.Worktree)))).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true)).Description(locales.RefsCheckedOutIn(redact.Control(b.Worktree)))
			}
			if b.Upstream != "" && !b.Gone {
				aheadBehind(k, b.Ahead, b.Behind, "")
			}
			// When it last moved, which the local branches are listed by.
			if b.Time > 0 {
				when := time.Unix(b.Time, 0)
				ui.Text(func() string { return shortAgo(a.clock(), when) }).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true)).
					Description(func() string { return since(a.clock(), when) })
			}
		})
	})
	return row
}

// build is the rows matching the query: the local branches, pinned
// first, then the remote ones under their heading.
func (p *branchPick) build(t *tab) []pickRow {
	sr := t.sideRefs.build(t)
	p.indexInfo(t)
	if p.rowsFor == sr.refs && p.rowsFor != nil && p.rowsGen == sr.gen && p.rowsWith == p.query && p.rowsInfo == p.infoFor {
		return p.rows
	}
	// A fetch landing while the picker is open keeps the arrows on the
	// branch they were on.
	keep := ""
	queried := p.rowsWith != p.query
	if !queried && p.hi >= 0 && p.hi < len(p.rows) {
		keep = p.rows[p.hi].ref
	}
	p.rowsFor, p.rowsGen, p.rowsWith, p.rowsInfo, p.rows = sr.refs, sr.gen, p.query, p.infoFor, nil
	words := strings.Fields(strings.ToLower(p.query))
	matches := func(ref string) bool {
		s := strings.ToLower(shortRef(ref))
		for _, w := range words {
			if !strings.Contains(s, w) {
				return false
			}
		}
		return true
	}
	for _, r := range p.orderHeads(t, sr) {
		if matches(r) {
			p.rows = append(p.rows, pickRow{ref: r})
		}
	}
	heading := false
	local := make(map[string]bool, len(sr.heads))
	for _, r := range sr.heads {
		local[r] = true
	}
	// stands reports whether a local branch shown stands for remote
	// branch r: one of its name that tracks it, or, until the upstreams
	// are read, one of its name. Its menu and the sidebar still reach r.
	stands := func(r string) bool {
		l := "refs/heads/" + localName(r)
		if !local[l] || !matches(l) {
			return false
		}
		if p.info == nil {
			return true
		}
		return p.info[l].Upstream == r
	}
	for _, r := range sr.remotes {
		if !matches(r) || stands(r) {
			continue
		}
		if !heading {
			p.rows = append(p.rows, pickRow{heading: locales.BranchPickerRemote()})
			heading = true
		}
		p.rows = append(p.rows, pickRow{ref: r})
	}
	// The arrows start on the first branch: the current one, when there
	// is no query, is first only if it is pinned, so start past it.
	p.hi = -1
	if keep != "" {
		for i, r := range p.rows {
			if r.ref == keep {
				p.hi = i
				return p.rows
			}
		}
	}
	for i, r := range p.rows {
		// Enter on a fresh picker takes a local branch, never a remote
		// one the user has not looked at.
		remote := strings.HasPrefix(r.ref, "refs/remotes/")
		if r.heading == "" && (len(words) > 0 || !remote && r.ref != t.s.State.Head.Target) {
			p.hi = i
			break
		}
	}
	if queried && p.hi >= 0 {
		// The list stays where it is scrolled as a query filters it: the
		// row Enter takes is brought into view.
		p.reveal = true
	}
	return p.rows
}

// orderHeads is the local branches as the picker lists them: the pinned
// first, as the sidebar has them, then the others by their last commit,
// the newest first, once the branches' state is read (indexInfo); by
// name until then.
func (p *branchPick) orderHeads(t *tab, sr *sideRefs) []string {
	key := headsKey{sr.refs, sr.gen, p.infoFor}
	if key == p.headsFor && p.heads != nil {
		return p.heads
	}
	p.headsFor, p.heads = key, slices.Clone(sr.heads)
	if p.info == nil {
		return p.heads
	}
	pinned := 0
	for pinned < len(p.heads) && slices.Contains(t.prefs.pinned, p.heads[pinned]) {
		pinned++
	}
	slices.SortStableFunc(p.heads[pinned:], func(x, y string) int {
		return cmp.Compare(p.info[y].Time, p.info[x].Time)
	})
	return p.heads
}

// shortAgo is how long before now t was in a few letters, for a narrow
// place: 5m, 3h, 2d, 4w, 3mo, 2y.
func shortAgo(now, t time.Time) string {
	const day = 24 * time.Hour
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return locales.TimeShortNow()
	case d < time.Hour:
		return locales.TimeShortMinutes(int(d / time.Minute))
	case d < day:
		return locales.TimeShortHours(int(d / time.Hour))
	case d < 7*day:
		return locales.TimeShortDays(int(d / day))
	case d < 30*day:
		return locales.TimeShortWeeks(int(d / (7 * day)))
	case d < 365*day:
		return locales.TimeShortMonths(int(d / (30 * day)))
	}
	return locales.TimeShortYears(int(d / (365 * day)))
}

// switchTo checks out ref: a local branch, or a remote one as a local
// branch of its name.
func (a *App) switchTo(t *tab, ref string) {
	if t.s.Queue == nil {
		return
	}
	if strings.HasPrefix(ref, "refs/remotes/") {
		a.checkOutRemote(t, ref)
		return
	}
	if ref == t.s.State.Head.Target && !t.s.State.Head.Detached {
		return
	}
	b := session.BranchInfo{Name: ref}
	if info := t.refs.info; info != nil {
		for _, x := range info.Branches {
			if x.Name == ref {
				b = x
			}
		}
	}
	a.checkOut(t, b)
}
