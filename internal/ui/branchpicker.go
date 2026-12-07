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

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/refs"
	"ramus/internal/session"
	"ramus/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// branchPick is the branch picker of a tab: the button in the tab bar
// naming the branch checked out, and the panel below it that switches.
type branchPick struct {
	open  bool
	query string
	// hi is the row the arrows and the pointer are on, which Enter
	// chooses.
	hi int
	// hover is the row under the pointer, -1 none: the pointer moving
	// onto a row takes hi there, but resting on one leaves hi to the
	// arrows.
	hover int
	list  ui.ListState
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
	c := ui.Current()
	th := c.Theme()
	head := t.s.State.Head
	name := redact.Control(strings.TrimPrefix(head.Target, "refs/heads/"))
	if head.Detached {
		name = locales.BranchPickerDetached()
	}
	p := &t.pick
	label := locales.BranchPickerLabel(name)
	var b ui.Element
	ui.Toolbar(func() {
		b = ui.Button("").Label(label).Tooltip(locales.BranchPickerTooltip())
		b.Children(func() {
			ui.Row().Style(style.Gap(spaceS), style.Align(style.Center)).Children(func() {
				ui.Icon(glyphs().branch).Style(style.FontSize(iconMedium), style.TextColor(style.Palette.TextMuted))
				ui.Text(name).Style(style.SingleLine(true), style.MaxWidth(220)).TruncateMiddle()
				ui.Icon(glyphs().chevronDown).Style(style.FontSize(iconSmall), style.TextColor(style.Palette.TextMuted))
			})
		})
		if b.Clicked() {
			if p.open {
				p.open = false
			} else {
				a.openPicker(t)
			}
		}
	}).Label(label)
	if !p.open {
		return
	}
	// The branches' state read again as the refs change, as the fetch
	// the picker started lands: their counts against their upstreams.
	a.loadRefs(t)
	var chosen *pickRow
	var act func()
	newBranch := false
	// TODO(mygo 1.0): ui.Popover takes a signal in 1.0, not a pointer: keep p.open in a *ui.Signal and pass it
	ui.Popover(b, &p.open, func() {
		ui.Column().Style(style.Width(pickWidth), style.Gap(spaceS)).Children(func() {
			var f ui.Element
			ui.Row().Style(style.Gap(spaceS), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep p.query in a *ui.Signal and pass it
				f = ui.SearchField(&p.query).Placeholder(locales.BranchPickerSearch()).Label(locales.BranchPickerSearch()).AutoFocus().Style(style.Grow(1))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if t.s.Fetching() {
					ui.Spinner().Style(style.FontSize(textSmall)).Label(locales.BranchPickerFetching())
				}
			})
			rows := p.build(t)
			move := func(d int) {
				for i := p.hi + d; i >= 0 && i < len(rows); i += d {
					if rows[i].heading == "" {
						p.hi = i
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
			canCreate := !t.s.State.Head.Unborn && len(t.s.State.Head.OID) > 0
			switch {
			case f.Submitted() && p.hi >= 0 && p.hi < len(rows):
				chosen = &rows[p.hi]
			case f.Submitted() && len(rows) == 0 && strings.TrimSpace(p.query) != "" && canCreate:
				// A name no branch has: make it, as New Branch would.
				newBranch = true
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(rows) == 0 {
				if q := strings.TrimSpace(p.query); q != "" && canCreate {
					// What Enter does with a name no branch has, in view.
					nb := ui.ButtonBase().Style(style.Padding(rowPadY, spaceS), style.Radius(th.Radius), style.Width(style.Fill), style.Justify(style.Start)).Label(locales.BranchPickerCreate(q))
					// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
					if nb.Hovered() {
						// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
						nb.Background(style.Palette.SurfaceHover)
					}
					nb.Children(func() { ui.Text(locales.BranchPickerCreate(q)).Style(style.SingleLine(true)).TruncateMiddle() })
					// TODO(mygo 1.0): this handler changes newBranch, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					nb.OnClick(func() {
						newBranch = true
					})
				} else {
					ui.Text(locales.BranchPickerNone()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Padding(spaceM, spaceS))
				}
			} else {
				now := a.Now()
				hover := -1
				// A menu opened on a branch is built again for the item
				// chosen, by then perhaps at another index as the fetch
				// landed or the branches were sorted.
				p.list.Key = func(i int) any { return rows[i] }
				// The rows are sorted again as the branches' state lands,
				// and filtered as the user types: the list stays where it
				// is scrolled, not with the branch at its top.
				p.list.KeepOffset = true
				// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
				// TODO(mygo 1.0): .Height(float32(min(len(rows), pickRows) * rowHeight)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.List(&p.list, len(rows), func(i int) {
					r := pickRowView(t, p, rows[i], i == p.hi, now)
					if rows[i].heading != "" {
						return
					}
					ref := rows[i].ref
					r.ContextMenu(func(m *ui.Menu) {
						var pick func()
						if strings.HasPrefix(ref, "refs/remotes/") {
							a.remoteBranchMenu(m, t, ref, &pick)
						} else if b, ok := p.info[ref]; ok {
							a.branchMenu(m, t, b, &pick)
						}
						if pick != nil {
							act = pick
						}
					})
					// TODO(mygo 1.0): this handler changes chosen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					r.OnClick(func() {
						chosen = &rows[i]
					})
					// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
					if r.Hovered() {
						hover = i
					}
				}).Label(locales.BranchPickerList()).Style(style.Width(style.Fill), style.Height(float32(min(len(rows), pickRows)*rowHeight)))
				if hover != p.hover {
					p.hover = hover
					if hover >= 0 && hover != p.hi {
						// The rows are drawn: draw them again with the
						// highlight under the pointer, or it shows a move late.
						p.hi = hover
						// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
						c.AnimationFrame()
					}
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p.fetchErr != "" {
				ui.Row().Style(style.Gap(spaceM), style.Align(style.Center), style.Padding(0, spaceS)).Children(func() {
					ui.Text(p.fetchErr).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger), style.Grow(1), style.Shrink(1))
					ui.Button(locales.BranchPickerRetry()).Style(style.FontSize(textSmall)).OnClick(func() {
						a.fetchForPicker(t)
					})
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if canCreate {
				ui.Divider()
				// Its text starts where the branches' names do, past the check.
				nb := ui.ButtonBase().Style(style.Padding(rowPadY, spaceS, rowPadY, spaceS+markW+spaceS), style.Radius(th.Radius), style.Width(style.Fill), style.Justify(style.Start))
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if nb.Hovered() {
					// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
					nb.Background(style.Palette.SurfaceHover)
				}
				nb.Children(func() { ui.Text(locales.KeysNewBranch()) })
				nb.OnClick(func() {
					newBranch = true
				})
			}
		})
	})
	if act != nil {
		p.open = false
		act()
		return
	}
	switch {
	case chosen != nil:
		p.open = false
		a.switchTo(t, chosen.ref)
	case newBranch:
		p.open = false
		a.branchUI = branchDialog{open: true, t: t, commit: hex.EncodeToString(t.s.State.Head.OID), name: strings.TrimSpace(p.query), checkout: true}
	}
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
// check by the one checked out.
func pickRowView(t *tab, p *branchPick, r pickRow, hi bool, now time.Time) ui.Element {
	c := ui.Current()
	th := c.Theme()
	if r.heading != "" {
		return ui.Text(r.heading).Style(style.FontSize(textCaption), style.TextColor(style.Palette.TextMuted), style.Height(rowHeight), style.Padding(spaceS+2, spaceS, 0, spaceS))
	}
	row := ui.Row().Style(style.Height(rowHeight), style.Padding(0, spaceS), style.Gap(spaceS), style.Align(style.Center), style.Radius(th.Radius), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(redact.Control(shortRef(r.ref)))
	fg, k := style.Palette.Text, pickInk(th, hi)
	if hi {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(style.Palette.Accent)
		fg = style.Palette.AccentText
	}
	row.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if r.ref == t.s.State.Head.Target && !t.s.State.Head.Detached {
			row.Description(locales.BranchPickerCurrent())
			ui.Icon(glyphs().check).Style(style.FontSize(iconMedium), style.Width(markW), style.TextColor(fg))
		} else {
			ui.Box().Style(style.Width(markW))
		}
		ui.Text(redact.Control(shortRef(r.ref))).Style(style.SingleLine(true), style.Shrink(1), style.Grow(1), style.TextColor(fg)).TruncateMiddle()
		b, ok := p.info[r.ref]
		if !ok {
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if b.Worktree != "" {
			// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(locales.RefsInWorktree(redact.Control(filepath.Base(b.Worktree)))).Style(style.FontSize(textSmall), style.TextColor(k.Muted), style.SingleLine(true)).Description(locales.RefsCheckedOutIn(redact.Control(b.Worktree)))
		}
		if b.Upstream != "" && !b.Gone {
			describeAheadBehind(row, b.Ahead, b.Behind)
			aheadBehind(k, b.Ahead, b.Behind, "")
		}
		// When it last moved, which the local branches are listed by.
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if b.Time > 0 {
			when := time.Unix(b.Time, 0)
			// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(shortAgo(now, when)).Style(style.FontSize(textSmall), style.TextColor(k.Muted), style.SingleLine(true)).Description(since(now, when))
		}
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
		p.list.ScrollIntoView(p.hi)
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
