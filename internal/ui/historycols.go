package ui

import (
	"maps"
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/lanes"
	"ramus/internal/settings"
	"ramus/internal/ui/graph"
	"ramus/locales"
)

// The history list's columns: the graph, the message, the author, the
// date and the hash. A divider in the header belongs to the column on its
// left, as in Finder: dragged right, it widens the column and pushes the
// ones after it into the free room at the end of the rows, and stops when
// there is none; dragged left, it narrows the column and draws the ones
// after it along, leaving that room free.
//
// The message fills the rows until the user gives it a width: by its own
// divider, down to its least, or by narrowing a column after it, which
// keeps it as wide as it was. It then keeps that width however wide the
// list, the rest free at the end; a double click on its divider has it
// fill the rows again, as does widening it to the end.
//
// The date and the hash always take as long, so they keep their widths:
// the hash has no divider, and the date's does not resize it.
//
// A drag resizes a column, down to its least width and no further, so
// that none shows part of its values. A click on a column's title shuts
// it; in its place stays a thin column between the divider before it and
// its own, which a click opens again, as does the header's menu.
//
// The graph does not shut but collapses to a thin form, its lanes at
// their closest, which still shows where history branches and merges: a
// click on it, or on its divider when thin, collapses or expands it.
// Narrower than its lanes need, the graph draws them closer together
// rather than cutting them off.
//
// The message is what a row is read by. It would like the room its
// subjects take, up to historyMessageWant, or the width the user gave it
// if less: when the list is too narrow for that, the free room at the end
// goes first, then the columns shut from the right, the hash, then the
// date, and then the graph goes thin; they come back as the list widens.
// Only then does the message narrow, down to historyMessageMin, short of
// which the author shuts too, and the graph is whole again if that leaves
// it room. Nor does a drag widen a column into the room the message would
// like.

type histColumn int

const (
	colGraph histColumn = iota
	colAuthor
	colDate
	colHash
	histColumns
	// colMessage names the message's divider; the message takes the
	// room the others leave.
	colMessage = histColumns
)

// histColumnKeys name the columns in the settings.
var histColumnKeys = [histColumns]string{"graph", "author", "date", "hash"}

// The columns' own widths and the least they settle at, the date's and
// the hash's showing them whole, the author's a picture and a name; the
// graph's are graphWidth and graphLeast.
var (
	histColumnWidth = [histColumns]float32{0, 120 + authorPicture, 112, 64}
	histColumnMin   = [histColumns]float32{0, 80 + authorPicture, 112, 64}
)

// authorPicture is what the author's picture takes of their column.
const authorPicture = avatarRow + spaceXS

const (
	// historyMessageMin is the least the message narrows to;
	// historyMessageWant the most room it asks before the columns give
	// way, so that one long subject does not shut them all.
	historyMessageMin  = 200
	historyMessageWant = 440
	// historyGraphMax bounds a graph widened by hand.
	historyGraphMax = 320
)

// graphThin is the width of the graph's thin form: its lanes at their
// closest, up to five of them.
func graphThin(snap *lanes.Snapshot) float32 {
	n := float32(max(2, min(5, snap.Width())))
	return n * graph.MinLaneWidth
}

// graphLeast is the least width the full graph settles at, clear of the
// thin form's.
func graphLeast(snap *lanes.Snapshot) float32 {
	return min(graphWidth(snap), 2*graphThin(snap))
}

// columnSettle is how a column comes to rest: let go, shown, shut or
// given way. It carries on at the speed the drag left it.
var columnSettle = ui.Animation{Spring: ui.SpringOptions{Duration: 350 * time.Millisecond}}

// histLayout is where the columns are in a frame.
type histLayout struct {
	shown [histColumns]bool
	w     [histColumns]float32
	// end is the free room at the end of the rows.
	end float32
	// least is each column's least width; the graph's is its thin
	// form's, under which it fades.
	least [histColumns]float32
	// lanes is how many lanes the graph has.
	lanes int
	// handle marks the columns whose divider stays as they shut: those
	// the user shut, to drag out again, and the one being dragged.
	handle [histColumns]bool
	// to is where the columns go.
	to colWant
}

// colWant is where the columns go: their widths, the message's and the
// free room at the end; subj is the room the message's subjects would
// like, and room what the message has over the room it would like.
type colWant struct {
	w                    [histColumns]float32
	msg, end, subj, room float32
	// gaveWay is set when a column shut, or the graph went thin, for
	// want of room.
	gaveWay bool
}

// graphStyle draws the graph as wide as it is.
func (l histLayout) graphStyle() graph.Style {
	return graph.DefaultStyle.Fit(l.w[colGraph], l.lanes)
}

// gap is the space after column k: its divider's, which closes with
// the column, or, shut by the user, the thin column in its place. The
// hash, the last, has no divider.
func (l histLayout) gap(k histColumn) float32 { return columnGap(k, l.w[k], l.handle[k]) }

// cellGap is the room a row keeps after column k's cell: the divider's
// while the column shows, the thin column's while the user shut it.
func (l histLayout) cellGap(k histColumn) float32 {
	if l.shown[k] || l.handle[k] {
		return l.gap(k)
	}
	return 0
}

func columnGap(k histColumn, w float32, handle bool) float32 {
	switch {
	case handle:
		return shutWidth + spaceM
	case k == colHash:
		return 0
	}
	return min(spaceM, w)
}

// messageW is the width of the message's cell in a row room wide, as the
// columns are in this frame: what they and the row's insets leave. Before
// the list was laid out, room is 0, and the message has the room it would
// like.
func (l histLayout) messageW(room float32) float32 {
	if room <= 0 {
		return historyMessageWant
	}
	w := room - 2*insetX - l.end - spaceM
	for k := range histColumns {
		if l.shown[k] {
			w -= l.w[k] + l.gap(k)
		} else if l.handle[k] {
			w -= l.gap(k)
		}
	}
	return w
}

// fade is how opaque column k is: it fades under its least width.
func (l histLayout) fade(k histColumn) float32 {
	return min(1, l.w[k]/l.least[k])
}

// colDrag is a divider of the header being dragged.
type colDrag struct {
	active bool
	col    histColumn
	// raw is the width the pointer asks for, as far as it went; w0 the
	// column's as the press began, and msg0, end0 and room0 the layout's
	// msg, end and room then (colWant).
	raw, w0, msg0, end0, room0 float32
	// moved is set once the pointer moved, for a click on the graph's
	// divider not to be taken for a drag.
	moved bool
}

// historyHeader heads the columns and lays them out for the rows of a
// list room wide, the history's snapshot snap: it returns the layout,
// which the rows follow. Its dividers drag the columns through hv.drag,
// so the divider, the titles and the rows keep up with the pointer.
func (a *App) historyHeader(t *tab, snap func() *lanes.Snapshot, room *ui.Signal[float32]) func() histLayout {
	hv := &t.hist
	lay := a.historyColumns(hv, snap, room)
	// No gap: the dividers stand in the rows' gaps.
	head := ui.Row().Key("columns").Style(s.Height(rowHeight), s.Padding(0, insetX), s.Align(s.Center), s.Width(s.Fill),
		s.PaddingEnd(func() float32 { return insetX + lay().end }))
	head.Children(func() {
		a.headTitle(t, lay, colGraph)
		a.columnDivider(t, lay, colGraph)
		columnTitle(locales.HistoryColumnMessage()).Style(s.Grow(1), s.Shrink(1))
		a.columnDivider(t, lay, colMessage)
		for k := colAuthor; k < histColumns; k++ {
			a.headTitle(t, lay, k)
			a.columnDivider(t, lay, k)
		}
	})
	head.ContextMenu(func(m *ui.Menu) {
		// The graph does not shut; it collapses, below.
		for k := colAuthor; k < histColumns; k++ {
			p := a.Settings.HistoryColumns[histColumnKeys[k]]
			m.Item(histColumnName(k)).Checked(!p.Hidden).OnClick(a.on(func() { a.showColumn(k, p.Hidden) }))
		}
		m.Separator()
		if p := a.Settings.HistoryColumns[histColumnKeys[colGraph]]; !p.Hidden {
			label := locales.HistoryGraphCollapse()
			if p.Thin {
				label = locales.HistoryGraphExpand()
			}
			m.Item(label).OnClick(a.on(a.toggleThinGraph))
		}
		m.Item(locales.HistoryColumnsReset()).Disabled(len(a.Settings.HistoryColumns) == 0 && a.Settings.HistoryMessage == 0).OnClick(a.on(func() {
			a.Settings.HistoryColumns, a.Settings.HistoryMessage = nil, 0
			a.keepSettings()
		}))
	})
	// Ruled off from the rows, as a Table's header is.
	ui.Divider()
	return lay
}

// headTitle heads column k: as wide as the column, faded with it, and
// gone while it is. A click shuts it, or collapses or expands the graph.
func (a *App) headTitle(t *tab, lay func() histLayout, k histColumn) {
	name := ""
	if k != colGraph {
		name = histColumnName(k)
	}
	// clickable is whether a click acts on the title: a column the user
	// shut has its thin column instead, and a graph thin for want of
	// room could not be widened.
	clickable := live(a, func() bool {
		l, p := lay(), a.Settings.HistoryColumns[histColumnKeys[k]]
		if k == colGraph && !p.Thin && l.to.w[k] <= l.least[k] {
			return false
		}
		return l.shown[k] && !p.Hidden
	})
	// Made anew as a click comes to act on it or stops: only then is it
	// a button, which a screen reader offers to press.
	ui.DynamicOn(clickable, func(on bool) {
		title := columnTitle(name).Style(s.Width(func() float32 { return lay().w[k] }), ui.LiveOpacity(func() float32 { return lay().fade(k) })).
			Hidden(func() bool { return !lay().shown[k] })
		if !on {
			return
		}
		title.Role(ui.RoleButton)
		if k == colGraph {
			title.Label(a.text(func() string {
				if a.Settings.HistoryColumns[histColumnKeys[colGraph]].Thin {
					return locales.HistoryGraphExpand()
				}
				return locales.HistoryGraphCollapse()
			}))
		}
		title.OnClick(func() {
			// Still opening, it takes no click: the second of a double
			// click on the thin column it opened from lands on it.
			if l := lay(); ui.Untrack(clickable) && abs(l.w[k]-l.to.w[k]) < 0.5 {
				a.collapseColumn(k)
				a.changed()
			}
		})
		var hovered bool
		title.OnHover(func(in bool) {
			hovered = in
			title.Repaint()
		})
		title.Draw(func(p *ui.Painter, r ui.Rect) {
			if !hovered {
				return
			}
			// A box behind the title, into the gaps at its sides short of
			// the dividers, says a click acts on it.
			side := float32(hoverSide)
			hoverBox(p, ui.Rect{X: r.X - side, Y: r.Y, W: r.W + 2*side, H: r.H}, s.Palette.SurfaceHover)
		})
	})
}

// historyColumns lays the columns out for the list room wide, their
// widths animated. Only what the user does to a column animates: the list
// narrowing or widening, as a file's patch opens beside the commit, the
// sidebar or the window is resized, moves the columns at once, as mygo
// has a window's resizing do; animated, each change of room had the graph
// and the message sweep across.
func (a *App) historyColumns(hv *historyState, snap func() *lanes.Snapshot, room *ui.Signal[float32]) func() histLayout {
	want := ui.NewMemo(func() colWant {
		a.track()
		sn := snap()
		if sn == nil {
			return colWant{}
		}
		return a.columnWidths(hv, sn, room.Get(), hv.drag.Get())
	})
	w0 := ui.Untrack(want.Get)
	var w [histColumns]*ui.Animated
	for k := range histColumns {
		w[k] = ui.NewAnimated(w0.w[k], columnSettle)
	}
	end := ui.NewAnimated(w0.end, columnSettle)
	hv.colRoom = ui.Untrack(room.Get)
	ui.Watch(want.Get, func(to, _ colWant) {
		r := room.Peek()
		resized := hv.colRoom != r
		hv.colRoom = r
		d := hv.drag.Peek()
		for k := range histColumns {
			if d.active && d.col == k || resized {
				w[k].Jump(to.w[k])
			} else {
				w[k].Set(to.w[k])
			}
		}
		if d.active || resized {
			end.Jump(to.end)
		} else {
			end.Set(to.end)
		}
	})
	lay := ui.NewMemo(func() histLayout {
		a.track()
		l := histLayout{least: histColumnMin, handle: a.columnHandles(hv), to: want.Get()}
		if sn := snap(); sn != nil {
			l.least[colGraph], l.lanes = graphThin(sn), sn.Width()
		}
		for k := range histColumns {
			l.w[k] = w[k].Get()
			// Under half a point a column is gone.
			l.shown[k] = l.w[k] >= 0.5
		}
		l.end = end.Get()
		return l
	})
	ui.Watch(lay.Get, func(l, _ histLayout) { hv.cols = l })
	return lay.Get
}

// hasDivider is whether column k has a divider: all but the hash, which
// has one only as it is shut, to bring it back.
func hasDivider(k histColumn, handles [histColumns]bool) bool {
	return k != colHash || handles[k]
}

// letGo settles the column dragged as the pointer lets go, where the
// pointer left it: want.
func (a *App) letGo(d *colDrag, want colWant, snap *lanes.Snapshot) {
	if !d.moved {
		return // a click, which the divider took
	}
	k := d.col
	if k == colMessage {
		if want.gaveWay && want.end >= 0.5 {
			// Too little room made for a column given way to come
			// back whole: the message takes it back.
			return
		}
		a.keepMessage(want.msg, want.end, want.subj)
		return
	}
	p := a.Settings.HistoryColumns[histColumnKeys[k]]
	if k == colGraph {
		// A thin graph, thin by the user's choice or for want of room,
		// let go nearer its thin form than the full graph's least stays
		// as it was. The message is left as it was.
		thin, least := graphThin(snap), graphLeast(snap)
		if want.w[k] < (thin+least)/2 {
			return
		}
		p.Thin, p.Width = false, max(least, want.w[k])
		a.setHistoryColumn(k, p)
		return
	}
	if k == colAuthor {
		p.Width = want.w[k]
	}
	// The message stays as wide as it was, the room the column took or
	// left free at the end.
	a.keepMessage(d.msg0, want.end, want.subj)
	a.setHistoryColumn(k, p)
}

// keepMessage keeps the message at width msg, with end free after the
// columns: none, and the message wide enough for its subjects, it fills
// the rows again.
func (a *App) keepMessage(msg, end, subj float32) {
	a.Settings.HistoryMessage = msg
	if end < 0.5 && msg >= subj {
		a.Settings.HistoryMessage = 0
	}
	a.keepSettings()
}

// columnHandles are the columns the user shut, which keep a thin column
// in their place to open them again.
func (a *App) columnHandles(hv *historyState) (handles [histColumns]bool) {
	for k := range histColumns {
		handles[k] = a.Settings.HistoryColumns[histColumnKeys[k]].Hidden
	}
	return handles
}

// columnWidths are where the columns go in a list room wide, d the
// divider dragged: the widths the user gave them or their own, those at
// the end given way where the list is too narrow for the message, and
// the dragged one's under the pointer, in the room at the end.
func (a *App) columnWidths(hv *historyState, snap *lanes.Snapshot, roomW float32, d colDrag) colWant {
	var cw colWant
	for k := range histColumns {
		p := a.Settings.HistoryColumns[histColumnKeys[k]]
		switch {
		case p.Hidden:
		case k == colGraph && p.Thin:
			cw.w[k] = graphThin(snap)
		case k == colGraph && p.Width > 0:
			cw.w[k] = min(p.Width, historyGraphMax)
		case k == colGraph:
			cw.w[k] = graphWidth(snap)
		case k == colAuthor && p.Width > 0:
			// A width kept from before the column had its least.
			cw.w[k] = max(p.Width, histColumnMin[k])
		default:
			cw.w[k] = histColumnWidth[k]
		}
	}
	cw.subj = clamp(hv.msgWant, historyMessageMin, historyMessageWant)
	// msg is the width the message keeps, 0 for it to fill the rows.
	msg := a.Settings.HistoryMessage
	dragged := histColumn(-1)
	if d.active {
		// The column dragged follows the pointer, down to its least
		// width: the graph into the
		// room the message has over the room it would like, the others
		// into the room at the end, which they leave as they narrow, the
		// message staying as wide as it was.
		dragged = d.col
		switch k := d.col; k {
		case colGraph:
			least := graphLeast(snap)
			if d.w0 < least {
				least = graphThin(snap) // thin, drawn out
			}
			cw.w[k] = clamp(d.raw, least, min(historyGraphMax, d.w0+max(0, d.room0)))
		case colMessage:
			msg = clamp(d.raw, historyMessageMin, d.w0+d.end0)
		default:
			most := d.w0 + d.end0
			if k != colAuthor {
				most = min(most, histColumnWidth[k])
			}
			cw.w[k] = clamp(d.raw, histColumnMin[k], max(histColumnMin[k], most))
			msg = d.msg0
		}
	}
	// want is the room the message would like.
	want := cw.subj
	if msg > 0 {
		want = min(want, msg)
	}
	handles := a.columnHandles(hv)
	cw.msg, cw.room = want, 1e6
	if roomW == 0 {
		return cw
	}
	room := roomW - 2*insetX - spaceM - want
	for k := range histColumns {
		room -= cw.w[k] + columnGap(k, cw.w[k], handles[k])
	}
	// Short of room, the columns give way first, each whole, from the
	// right: a column shows its values in full or not at all. The hash
	// goes first, which the commit's detail beside the list shows and
	// copies too, then the date; then the graph goes thin. The author,
	// who tells the commits apart at a glance, stays while the message
	// can narrow to keep them, down to its least.
	shut := func(k histColumn) {
		if k != dragged && cw.w[k] > 0 {
			room += cw.w[k] + columnGap(k, cw.w[k], handles[k]) - columnGap(k, 0, handles[k])
			cw.w[k] = 0
			cw.gaveWay = true
		}
	}
	for _, k := range [...]histColumn{colHash, colDate} {
		if room < 0 {
			shut(k)
		}
	}
	full, thinned := cw.w[colGraph], false
	if thin := graphThin(snap); room < 0 && dragged != colGraph && full > thin {
		room += full - thin
		cw.w[colGraph], thinned = thin, true
		cw.gaveWay = true
	}
	if room+want-historyMessageMin < 0 {
		shut(colAuthor)
		// The author gone, the graph is whole again if that leaves it
		// room.
		if back := full - cw.w[colGraph]; thinned && room >= back {
			room -= back
			cw.w[colGraph] = full
		}
	}
	// The message takes the room, up to the width it keeps; the rest is
	// free at the end. With a column given way there is no room to leave
	// free, and the message takes it all, but under the pointer.
	cw.room = room
	cw.msg = want + room
	if msg > 0 && (!cw.gaveWay || dragged == colMessage) {
		cw.msg = min(msg, cw.msg)
	}
	cw.end = want + room - cw.msg
	return cw
}

func clamp(v, lo, hi float32) float32 { return max(lo, min(v, hi)) }

func histColumnName(k histColumn) string {
	switch k {
	case colGraph:
		return locales.HistoryColumnGraph()
	case colAuthor:
		return locales.HistoryColumnAuthor()
	case colDate:
		return locales.HistoryColumnDate()
	}
	return locales.HistoryColumnCommit()
}

// columnTitle heads a column as a Table's headers do, for the history's to
// look as the other lists'.
func columnTitle(title string) ui.Element {
	return ui.Text(title).Style(s.FontSize(textSmall), s.FontWeight(600), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
}

// dividerShows is which divider column k has: none, its own, or, shut by
// the user, the thin column in its place.
type dividerShows uint8

const (
	dividerNone dividerShows = iota
	dividerOwn
	dividerShut
)

// columnDivider resizes the column on its left, k, when dragged; a thin
// graph's, clicked, expands it. The author's, double-clicked, puts it back
// at its own width, and the message's gives the message the room at the
// end. A column the user shut has instead a thin column in its place.
func (a *App) columnDivider(t *tab, lay func() histLayout, k histColumn) {
	ui.DynamicOn(live(a, func() dividerShows {
		if k == colMessage {
			return dividerOwn
		}
		handles := a.columnHandles(&t.hist)
		switch {
		case !hasDivider(k, handles):
			return dividerNone
		case handles[k]:
			return dividerShut
		}
		return dividerOwn
	}), func(shows dividerShows) {
		var g ui.Element
		switch shows {
		case dividerNone:
			return
		case dividerShut:
			g = a.shutColumn(k)
		default:
			g = a.dragDivider(t, lay, k)
		}
		if k == colMessage {
			g.Style(s.Width(spaceM))
			return
		}
		g.Style(s.Width(func() float32 { return lay().gap(k) })).
			Hidden(func() bool { l := lay(); return !l.shown[k] && !l.handle[k] })
	})
}

// dragDivider is the divider after column k that the pointer drags.
func (a *App) dragDivider(t *tab, lay func() histLayout, k histColumn) ui.Element {
	hv := &t.hist
	g := ui.Box().Style(s.Height(s.Fill), s.Cursor(s.CursorResizeEW)).Role(ui.RoleNone)
	held := func() bool { d := hv.drag.Get(); return d.active && d.col == k }
	// The pointer's place in the window as it last moved: the divider
	// moves under it as it drags.
	var lastX float32
	g.OnPointer(func(ev ui.PointerEvent) {
		d := hv.drag.Peek()
		mine := d.active && d.col == k
		switch ev.Kind {
		case ui.PointerPress:
			if ev.Button != 0 {
				return
			}
			to := hv.cols.to
			d = colDrag{active: true, col: k, msg0: to.msg, end0: to.end, room0: to.room}
			if k == colMessage {
				d.w0 = to.msg
			} else {
				d.w0 = to.w[k]
			}
			d.raw, lastX = d.w0, ev.Window.X
			hv.drag.Set(d)
			if ev.Clicks == 2 {
				a.dividerDoubleClick(k)
			}
		case ui.PointerMove:
			if !mine {
				return
			}
			d.raw += ev.Window.X - lastX
			lastX = ev.Window.X
			// A click that slips a little is still a click.
			d.moved = d.moved || abs(d.raw-d.w0) >= dragSlop
			hv.drag.Set(d)
		case ui.PointerRelease:
			if !mine {
				return
			}
			snap := t.s.History.Snap
			switch {
			case snap == nil:
			case d.moved:
				a.letGo(&d, a.columnWidths(hv, snap, hv.room.Peek(), d), snap)
			case k == colGraph && a.Settings.HistoryColumns[histColumnKeys[k]].Thin:
				// The click that ends a drag is the drag's; this one
				// expands the thin graph.
				a.toggleThinGraph()
			}
			hv.drag.Set(colDrag{})
			a.changed()
		case ui.PointerCancel:
			if mine {
				// The system took the press: the column goes back as it
				// was.
				hv.drag.Set(colDrag{})
			}
		}
	})
	var hovered bool
	g.OnHover(func(in bool) {
		hovered = in
		g.Repaint()
	})
	ui.Watch(func() [2]bool { return [2]bool{held(), lay().ruled(k)} }, func([2]bool, [2]bool) { g.Repaint() })
	g.Draw(func(p *ui.Painter, r ui.Rect) {
		col := s.Palette.Border
		switch {
		case hovered || ui.Untrack(held):
			col = s.Palette.Accent
		case !hv.cols.ruled(k):
			return
		}
		dividerLine(p, r, col)
	})
	return g
}

// dividerDoubleClick is what a double click on column k's divider does:
// the message's fills the rows again, the author's goes back to its own
// width.
func (a *App) dividerDoubleClick(k histColumn) {
	switch k {
	case colMessage:
		a.Settings.HistoryMessage = 0
		a.keepSettings()
	case colAuthor:
		p := a.Settings.HistoryColumns[histColumnKeys[k]]
		p.Width = 0
		a.setHistoryColumn(k, p)
	default:
		return
	}
	a.changed()
}

// ruled reports whether the divider after column k shows its line while
// the pointer is away: one between two titles does. The graph's, before
// a column with no title, and the last, with no column after it, would
// stand alone.
func (l histLayout) ruled(k histColumn) bool {
	from := k + 1
	switch k {
	case colGraph:
		return false
	case colMessage:
		from = colAuthor
	}
	for j := from; j < histColumns; j++ {
		if l.shown[j] || l.handle[j] {
			return true
		}
	}
	return false
}

// dragSlop is how far a divider's press moves before it is a drag.
const dragSlop = 3

// shutWidth is how wide a column the user shut stands, between the
// divider before it and its own.
const shutWidth = spaceM

// shutColumn stands for column k, shut by the user: a column folded to
// shutWidth between the divider before it and its own, that a click opens
// again. Its hover box fills the space between the two lines, as a
// title's does.
func (a *App) shutColumn(k histColumn) ui.Element {
	g := ui.Box().Style(s.Height(s.Fill)).Role(ui.RoleButton).Label(locales.HistoryColumnShow(histColumnName(k)))
	g.OnClick(a.on(func() {
		a.showColumn(k, true)
	}))
	var hovered bool
	g.OnHover(func(in bool) {
		hovered = in
		g.Repaint()
	})
	g.Draw(func(p *ui.Painter, r ui.Rect) {
		if hovered {
			side := float32(hoverSide)
			hoverBox(p, ui.Rect{X: r.X - side, Y: r.Y, W: shutWidth + 2*side, H: r.H}, s.Palette.SurfaceHover)
		}
		dividerLine(p, ui.Rect{X: r.X + shutWidth, Y: r.Y, W: spaceM, H: r.H}, s.Palette.Border)
	})
	return g
}

// dividerLine is a divider's line, down the middle of r, on whole
// pixels so that every divider is as sharp as the others.
func dividerLine(p *ui.Painter, r ui.Rect, col s.Color) {
	p.Fill(snapRect(p, ui.Rect{X: r.X + r.W/2 - 0.5, Y: r.Y + r.H/4, W: 1, H: r.H / 2}), col, 0)
}

// hoverSide is how far a hover box reaches into the gaps at its sides,
// clear of the divider lines there.
const hoverSide = 2

// hoverBox is the box behind a header's title or thin column as the
// pointer is over it, centred down r and short of the header's height.
func hoverBox(p *ui.Painter, r ui.Rect, col s.Color) {
	const h = rowHeight - spaceXS
	p.Fill(snapRect(p, ui.Rect{X: r.X, Y: r.Y + r.H/2 - h/2, W: r.W, H: h}), col, 4)
}

// snapRect moves r's edges to the display's pixels.
func snapRect(p *ui.Painter, r ui.Rect) ui.Rect {
	s := p.Scale()
	at := func(v float32) float32 { return float32(math.Round(float64(v*s))) / s }
	x, y := at(r.X), at(r.Y)
	return ui.Rect{X: x, Y: y, W: max(1/s, at(r.X+r.W)-x), H: max(1/s, at(r.Y+r.H)-y)}
}

// showColumn shows column k or shuts it, from the header's menu, its
// title or its divider. Shown, a column takes the room at the end first, then
// the message's; shut, it gives its room to the message, or to the end
// when the message keeps a width.
func (a *App) showColumn(k histColumn, show bool) {
	p := a.Settings.HistoryColumns[histColumnKeys[k]]
	p.Hidden = !show
	a.setHistoryColumn(k, p)
}

// collapseColumn shuts column k, or collapses the graph or expands it,
// as its title is clicked.
func (a *App) collapseColumn(k histColumn) {
	if k == colGraph {
		a.toggleThinGraph()
		return
	}
	a.showColumn(k, false)
}

// toggleThinGraph collapses the graph to its thin form, or expands it.
func (a *App) toggleThinGraph() {
	p := a.Settings.HistoryColumns[histColumnKeys[colGraph]]
	p.Thin = !p.Thin
	a.setHistoryColumn(colGraph, p)
}

// setHistoryColumn keeps how the user left column k.
func (a *App) setHistoryColumn(k histColumn, p settings.Column) {
	// A copy: the other windows hold the map they were given.
	cols := maps.Clone(a.Settings.HistoryColumns)
	if cols == nil {
		cols = map[string]settings.Column{}
	}
	if p == (settings.Column{}) {
		delete(cols, histColumnKeys[k])
	} else {
		cols[histColumnKeys[k]] = p
	}
	if len(cols) == 0 {
		cols = nil
	}
	a.Settings.HistoryColumns = cols
	a.keepSettings()
}

func abs(v float32) float32 { return max(v, -v) }
