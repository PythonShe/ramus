package ui

import (
	"bytes"
	"encoding/hex"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/history"
	"ramus/internal/git/lanes"
	"ramus/internal/git/redact"
	"ramus/internal/git/refs"
	"ramus/internal/session"
	"ramus/internal/ui/graph"
	"ramus/locales"
)

const (
	historyRowHeight = rowHeight
	// maxGraphWidth bounds the graph column; lanes past it are cut off.
	maxGraphWidth = 160
	// historyTextBudget bounds the row text kept for rows scrolled past.
	historyTextBudget = 8 << 20
	// textReads bounds the chunk reads in flight while scrolling fast.
	textReads = 4
	// historyFollow is as many rows as the list looks around for a row's
	// key; it holds on to the place and the choice past it by hand.
	historyFollow = 1000
)

// historySlide is how the list slides down to the commits that land on
// its top, and how its rows glide to their places as rows go.
var historySlide = ui.Animation{Duration: 200 * time.Millisecond}

// historyState is a tab's history list and the commit chosen in it.
type historyState struct {
	// list is the history list while it shows, nil otherwise. Its items
	// are its rows' commits, by their numbers in the snapshot (itemsOf):
	// a list of millions costs a uint32 a row, and its rows read what
	// they show from the snapshot.
	list *ui.ListElement[uint32, string]
	// items are the list's items, of itemsSnap, of the load itemsLoad,
	// whose commits itemsOID names.
	items     []uint32
	itemsSnap *lanes.Snapshot
	itemsLoad histLoad
	itemsOID  func(uint32) []byte
	// rowsMade counts the rows the list made, a row a commit while it
	// stays in view: a test tells by it a row kept from one made anew.
	rowsMade int
	chosen   int
	// loadFor is the load of history shown, snapFor its snapshot.
	loadFor histLoad
	snapFor *lanes.Snapshot
	// text is the commits' text, by object id; textLoad the
	// Session.History.Load it was read after.
	text     historyText
	textLoad int
	// textBudget, when set, replaces historyTextBudget.
	textBudget int
	// asked are the chunks of rows of snapFor whose text was asked for.
	asked    map[int]bool
	inflight int
	frame    uint64

	// labels are built for the refs, the history (its stashes and tags)
	// and HEAD they were built from.
	labelsFor, labelsHist *refs.List
	labelsHead            headOf
	labels                map[string][]refLabel

	// want is a commit to choose once it is found in the list: the one
	// chosen before history reloaded, or one jumped to.
	want    []byte
	wantFor *lanes.Snapshot
	// wantFrom is, for the commit the history chose by itself as it
	// came, one past the first row shown then: the list is scrolled to it
	// only if the user has not scrolled since. 0 scrolls to it anyway.
	wantFrom int
	jump     string
	jumpErr  string
	// countRoom is the width the bar's count of commits can have, as
	// last laid out, once countLaid.
	countRoom float32
	countLaid bool
	// find is the go-to field while it shows; focusFind asks it for the
	// focus, and listFocus the list, once they are built.
	find                 *ui.TextInputElement
	focusFind, listFocus bool
	// toRow, when above 0, is one past the row to scroll the list to
	// once it is built, at toAlign.
	toRow   int
	toAlign s.Alignment
	// started is set once the history chose its first commit by itself.
	started bool
	// jumpN numbers the go-to requests; only the latest is answered.
	jumpN int
	buf   []lanes.Edge
	// picked are the commits chosen together, by object id; pickedN is
	// how many of them the history shows and merges how many of those
	// are merges, as counted for mergesFor.
	picked    *ui.Set[string]
	pickedN   int
	merges    int
	mergesFor pickedKey
	path      ui.Path
	detail    commitView
	detailW   float32
	// rowW is the list's width as last laid out, 0 before, which room
	// follows; colRoom is the width the columns were last laid out for.
	rowW, colRoom float32
	room          *ui.Signal[float32]
	// cols are the columns as last laid out; drag a divider being
	// dragged.
	cols histLayout
	drag *ui.Signal[colDrag]
	// msgWant is the room the message would like: its widest subject
	// shown since history loaded, with its labels, up to
	// historyMessageWant. measured are the commits whose subjects it
	// took in, read again as the labels change.
	msgWant  float32
	measured map[string]bool
	chosenID []byte
	// inView are the commits of the rows the list showed, first to last,
	// of viewSnap's rows viewFirst to viewLast, in one buffer: a history
	// laid out anew keeps the first of them still in it where it was.
	inView              [][]byte
	inViewBuf           []byte
	viewSnap            *lanes.Snapshot
	viewFirst, viewLast int
	keep                [][]byte
	// scroll is where the list shows its rows, which slides it to its
	// top as commits land there. A slide on its way stops first, at
	// slideY, where the rows it showed went (slideStop); slider starts
	// the next once the list shows them there.
	scroll    *ui.ScrollState
	slider    *ui.FrameLoop
	slideStop bool
	slideY    float32
	filter    historyFilter
}

// histLoad names one load of history: the refs, the view and the reload
// it was for.
type histLoad struct {
	refs       *refs.List
	view, load int
}

func loadOf(h session.HistoryState) histLoad { return histLoad{h.For, h.View, h.Load} }

func newHistoryState() historyState {
	return historyState{chosen: -1, detailW: 640, detail: commitView{}, asked: map[int]bool{},
		picked: ui.NewSet[string](), room: ui.NewSignal[float32](0), drag: ui.NewSignal(colDrag{}), scroll: ui.NewScrollState()}
}

type labelKind uint8

const (
	labelBranch labelKind = iota
	labelCurrent
	labelRemote
	labelTag
	labelHead
	labelStash
	labelBisectBad
	labelBisectGood
	labelBisectSkip
)

// refLabel is a ref at a commit: text is its name, "" for a bisect mark,
// which name says in the language shown.
type refLabel struct {
	text string
	kind labelKind
}

func (l refLabel) name() string {
	switch l.kind {
	case labelBisectBad:
		return locales.HistoryBisectBad()
	case labelBisectGood:
		return locales.HistoryBisectGood()
	case labelBisectSkip:
		return locales.HistoryBisectSkipped()
	}
	// A ref's name is the repository's to choose: a bidi override in it
	// could make one branch read as another.
	return redact.Control(l.text)
}

// historyShows is what history shows in place of the list: nothing yet,
// why it shows no commits, or the list.
type historyShows struct {
	what     uint8
	err      string
	failed   bool
	filtered bool
}

const (
	historyLoading uint8 = iota
	historyNone
	historyRows
)

func showsOf(h session.HistoryState) historyShows {
	switch {
	case h.Snap == nil && h.Err == nil:
		return historyShows{what: historyLoading}
	case h.Snap == nil || h.Snap.Len() == 0:
		k := historyShows{what: historyNone, filtered: h.Filtered}
		if h.Err != nil {
			k.err, k.failed = errText(h.Err), true
		}
		return k
	}
	return historyShows{what: historyRows}
}

// historyView is the history list beside the chosen commit.
func (a *App) historyView(t *tab) {
	hv := &t.hist
	a.keepShown(t, "history", func() { a.keepHistory(t) })
	chosen := a.when(func() bool { return hv.chosenID != nil })
	a.listBesideCommit(&hv.detailW, 640, &hv.detail, chosen, func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			a.bisectBar(t)
			a.historyBar(t)
			ui.DynamicOn(live(a, func() historyShows { return showsOf(t.s.History) }), func(k historyShows) {
				switch k.what {
				case historyLoading:
					loading("")
				case historyNone:
					a.historyEmpty(t, k)
				default:
					a.historyList(t)
					// Under the list: above it, its coming would move the rows
					// away from the pointer that picked them.
					a.pickedBar(t, live(a, func() session.HistoryState { return t.s.History }))
				}
			})
		})
	}, func() { a.commitDetail(t, live(a, func() []byte { return hv.chosenID }), &hv.detail) }).Style(s.Width(s.Fill), s.Height(s.Fill))
}

// keepHistory keeps the history in step with the state: it loads it,
// follows it as it loads again, chooses the commit wanted once it is
// found, and keeps the commit chosen in step with its row.
func (a *App) keepHistory(t *tab) {
	hv := &t.hist
	a.loadRefPrefs(t)
	a.keepInView(t, t.s.History)
	t.s.LoadHistory()
	h := t.s.History
	hv.frame++
	// The pictures of the authors of the rows in view.
	a.syncAuthors(t)
	a.followHistory(t, h)
	a.startAtHead(t, h)
	a.findWanted(t, h)
	a.buildLabels(hv, t.s.State, h)
	a.measureShown(t, h)
	hv.syncChosen(h)
}

// syncChosen keeps chosenID on the commit of the row chosen.
func (hv *historyState) syncChosen(h session.HistoryState) {
	if hv.chosen < 0 || h.Snap == nil || hv.chosen >= h.Snap.Len() {
		return
	}
	id := h.OID(h.Snap.Commit(hv.chosen))
	if string(id) != string(hv.chosenID) {
		// A row chosen by hand outranks a go-to still resolving, and a
		// commit still looked for in the list. A copy: id may point
		// into the commit-graph's mapping, which goes when the
		// repository reopens.
		hv.chosenID = slices.Clone(id)
		hv.jumpN++
		hv.jumpErr = ""
		hv.want, hv.wantFor, hv.wantFrom = nil, nil, 0
	}
}

// syncAuthors asks for the pictures of the authors of the rows in view,
// while their column shows.
func (a *App) syncAuthors(t *tab) {
	var ids [][]byte
	if t.hist.cols.shown[colAuthor] {
		ids = t.hist.inView
	}
	a.syncAvatars(t, ids)
}

// historyEmpty says why history shows no commits, with the way out where
// there is one: the filter cleared, or the load tried again.
func (a *App) historyEmpty(t *tab, k historyShows) {
	msg, action := locales.HistoryNoCommits(), ""
	var act func()
	switch {
	case k.failed:
		msg, action, act = k.err, locales.RepoTryAgain(), func() { a.reload(t) }
	case k.filtered:
		msg, action, act = locales.HistoryNoMatch(), locales.HistoryFilterClearAll(), func() { a.clearHistoryFilter(t) }
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(spaceL)).Children(func() {
		ui.Text(msg).Style(s.TextColor(s.Palette.TextMuted)).Selectable()
		if act != nil {
			ui.Button(action).OnClick(a.on(act))
		}
	})
}

func (a *App) historyBar(t *tab) {
	hv := &t.hist
	ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
		jump := field(a, &hv.jump)
		in := ui.SearchField(jump).Placeholder(locales.HistoryGoTo())
		in.Label(locales.HistoryGoTo()).Style(s.Grow(1), s.MinWidth(leastFieldW))
		hv.find = in
		ui.OnCleanup(func() {
			if hv.find == in {
				hv.find = nil
			}
		})
		if hv.focusFind {
			hv.focusFind = false
			in.AutoFocus()
			in.SetTextSelection(0, math.MaxInt)
		}
		// What it said was of the text before.
		in.OnChange(a.on(func() { hv.jumpErr = "" }))
		in.OnSubmit(a.on(func() {
			if rev := strings.TrimSpace(jump.Peek()); rev != "" {
				a.jumpTo(t, rev)
			}
		}))
		ui.Show(a.when(func() bool { return hv.jumpErr != "" }), func() {
			ui.Text(a.text(func() string { return hv.jumpErr })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		})
		// The count gives way before the field does: whole while the field
		// keeps its least width, else the number alone, said whole to the
		// pointer and to a screen reader, and cut only past that.
		status := ui.NewMemo(a.text(func() string { return historyStatus(t.s.History) }))
		short := ui.NewMemo(a.text(func() string { return historyStatusShort(t.s.History) }))
		statusW := ui.NewMemo(func() float32 { return ui.ShapeText(status.Get(), s.FontSize(textSmall), 0).Width })
		cut := ui.NewSignal(false)
		var count ui.Element
		ui.Row().Style(s.Gap(spaceS), s.Align(s.Center), s.Shrink(1), s.MinWidth(0)).Children(func() {
			ui.Show(a.when(func() bool { h := t.s.History; return h.Snap != nil && !h.Done }), func() {
				ui.Spinner().Style(s.FontSize(textSmall)).Label(status.Get)
			})
			count = ui.Text(func() string {
				if cut.Get() {
					return short.Get()
				}
				return status.Get()
			}).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).
				Label(status.Get).Tooltip(func() string {
				if cut.Get() && short.Get() != status.Get() {
					return status.Get()
				}
				return ""
			})
		})
		a.filterButton(t)
		// The room the count has: its own and what the field has past its
		// least width, as last laid out, -1 before. The count takes it in
		// the next frame.
		inSize, countSize := in.Size(), count.Size()
		room := ui.NewMemo(func() float32 {
			fw := inSize.Get().Width
			if fw <= 0 {
				return -1
			}
			return max(0, fw-leastFieldW) + countSize.Get().Width
		})
		ui.Watch(room.Get, func(r, _ float32) {
			if r >= 0 {
				hv.countRoom, hv.countLaid = r, true
			}
		})
		ui.Watch(func() bool { r := room.Get(); return r >= 0 && statusW.Get() > r }, func(c, _ bool) { cut.Set(c) })
	})
	a.filterBar(t)
}

// focusHistoryFind puts the keyboard focus in history's go-to field, its
// text chosen, at once or once History shows.
func (a *App) focusHistoryFind(t *tab) {
	hv := &t.hist
	if in := hv.find; in != nil && in.Valid() {
		hv.focusFind = false
		in.Focus()
		in.SetTextSelection(0, math.MaxInt)
		return
	}
	hv.focusFind = true
}

// focusList gives the history list the keyboard focus, at once or once
// it is built.
func (hv *historyState) focusList() {
	if hv.list != nil && hv.list.Valid() {
		hv.list.Focus()
		return
	}
	hv.listFocus = true
}

// shown returns the first and last rows the list showed in its last
// frame; last is below first for none.
func (hv *historyState) shown() (first, last int) {
	if hv.list == nil || !hv.list.Valid() {
		return 0, -1
	}
	first, end := hv.list.Visible()
	return first, end - 1
}

// scrollList scrolls the list to row i at align, once it is built.
func (hv *historyState) scrollList(i int, align s.Alignment) {
	if hv.list != nil && hv.list.Valid() {
		hv.list.ScrollTo(i, align)
		return
	}
	hv.toRow, hv.toAlign = i+1, align
}

// followHistory keeps the place and the choice on their commits as
// history loads again. Commits laid on top of the history shown move its
// rows down by as many, which the list follows on its own by the rows'
// keys, as far as it looks; history laid out anew comes with the rows of
// the commits kept in view (Session.KeepInView): the first commit shown
// that it still holds stays where it showed, whatever went above it. A
// list showing its top slides down to the commits that land there
// instead, or shows its new top; the choice still stays with its commit.
// A load of another view chooses the commit chosen once it finds it, as
// one jumped to.
func (a *App) followHistory(t *tab, h session.HistoryState) {
	hv := &t.hist
	if h.Load != hv.textLoad {
		// Asked to reload: the text is read again as it shows.
		hv.textLoad = h.Load
		hv.text.stale()
		clear(hv.asked)
	}
	prev, prevLoad := hv.snapFor, hv.loadFor
	hv.loadFor = loadOf(h)
	if h.Snap == prev {
		return
	}
	hv.snapFor = h.Snap
	clear(hv.asked)
	hv.prunePicked(h)
	if h.Text != nil && h.Names >= hv.text.names {
		// Before the rows: one landing on top shows with its text, never
		// a frame without it.
		a.gotText(t, hv.text.gen, nil, h.Text, h.Names, nil)
	}
	first, last := hv.shown()
	// A list on its way to its top, rows that came above it sliding in,
	// shows its top.
	atTop := last >= first && hv.atTop(first)
	shown := last - first + 1
	switch {
	case prev == nil || h.Snap == nil || prevLoad == hv.loadFor:
		// The first rows, or more of the same load.
	case h.Base == prev:
		if hv.chosen >= 0 {
			// Its row went down by as many; the list finds it by its key.
			hv.chosen += h.Added
		}
		switch {
		case atTop:
			// From where the rows shown went, mid-slide or not.
			hv.slideDown(first+h.Added, first+h.Added, shown)
		case h.Added > historyFollow && last >= first:
			// Past where the list looks for the rows' keys.
			hv.scrollList(first+h.Added, s.Start)
		}
	case h.Found != nil:
		row, ok := h.Found[string(hv.chosenID)]
		if !ok {
			row = -1
		}
		hv.chosen = row
		k, at := hv.survivor(h.Found)
		switch {
		case atTop && k >= 0:
			hv.slideDown(at-k, at-k, shown)
		case atTop:
			hv.toTop()
		case k >= 0:
			hv.scrollList(max(0, at-k), s.Start)
		}
	default:
		hv.chosen = -1
		if hv.chosenID != nil {
			hv.want, hv.wantFor = hv.chosenID, nil
		}
	}
}

// atTop reports whether the list, first row first, shows its top or
// slides to it.
func (hv *historyState) atTop(first int) bool {
	return first == 0 || hv.scroll.Scrolling() || hv.slideStop
}

// slideDown shows the top of the list, which n rows came above, row top
// now where the rows it showed went: the list keeps them where they
// showed, by their keys, and slides from there to its top once it laid
// them out. Rows that went (n below 0), and more than it shows, it shows
// at once.
func (hv *historyState) slideDown(n, top, shown int) {
	if n <= 0 || n > shown || top <= 0 || hv.slider == nil {
		hv.toTop()
		return
	}
	if !hv.scroll.Scrolling() && !hv.slideStop {
		hv.scroll.ScrollTo(0, 0, historySlide)
		return
	}
	// A slide on its way moves the list by points, not by rows: the rows
	// moved under it. It stops where they went, and the next starts from
	// there.
	y := hv.scroll.Y()
	if hv.slideStop {
		y = hv.slideY
	}
	in := y - float32(math.Floor(float64(y/historyRowHeight)))*historyRowHeight
	hv.slideY, hv.slideStop = float32(top)*historyRowHeight+in, true
	hv.scroll.ScrollTo(0, hv.slideY)
	hv.slider.Start()
}

// toTop shows the top of the list at once, a slide on its way stopped.
func (hv *historyState) toTop() {
	hv.slideStop = false
	hv.scroll.ScrollTo(0, 0)
}

// survivor returns the first commit in view that a history laid out
// anew still holds: how far down the view it was, and its row now; -1
// for none.
func (hv *historyState) survivor(found map[string]int) (k, row int) {
	for k, id := range hv.inView {
		if row, ok := found[string(id)]; ok && row >= 0 {
			return k, row
		}
	}
	return -1, -1
}

func historyStatus(h session.HistoryState) string {
	if h.Snap == nil {
		return ""
	}
	n := h.Snap.Len()
	switch {
	case !h.Done && h.Filtered:
		return locales.HistorySearching(n)
	case !h.Done:
		return locales.HistoryCommitsSoFar(n)
	}
	return locales.HistoryCommitCount(n)
}

// historyStatusShort is historyStatus for a bar with no room for it: the
// number of commits alone. A search says what it does whole.
func historyStatusShort(h session.HistoryState) string {
	if h.Snap == nil || h.Filtered && !h.Done {
		return historyStatus(h)
	}
	return locales.HistoryCommitNumber(h.Snap.Len())
}

// jumpTo chooses the commit rev names: in the list when history reaches
// it, and in the detail either way.
func (a *App) jumpTo(t *tab, rev string) {
	hv := &t.hist
	hv.jumpErr = ""
	hv.jumpN++
	n := hv.jumpN
	t.s.ResolveCommit(rev, func(id []byte, err error) {
		if n != hv.jumpN {
			return // a newer request, or the user chose a commit meanwhile
		}
		if reopened(err) {
			// Asked again of the repository opened again, unless the user
			// asked for another or chose a commit meanwhile.
			a.askAgain(t, func() {
				if n == hv.jumpN {
					a.jumpTo(t, rev)
				}
			})
			return
		}
		typed := strings.TrimSpace(hv.jump) == rev
		switch {
		case err != nil && typed && !hexish(rev):
			// No commit by that name: words typed here are mostly
			// looked for in the messages.
			hv.jump = ""
			a.findInMessages(t, rev)
		case err != nil:
			hv.jumpErr = errText(err)
		default:
			if typed {
				// Gone to; left in the field, it would read as a search
				// the list stays narrowed by.
				hv.jump = ""
			}
			a.chooseCommit(t, id)
		}
	})
}

// hexish reports whether s looks like an abbreviated hash, which is
// looked up by name alone. Shorter than git's own abbreviations, it is
// as likely a word, as "added" or "decade", searched for in the messages
// once it names no commit.
func hexish(s string) bool {
	if len(s) < 7 {
		return false
	}
	for _, r := range s {
		if !('0' <= r && r <= '9' || 'a' <= r && r <= 'f' || 'A' <= r && r <= 'F') {
			return false
		}
	}
	return true
}

// chooseCommit goes to commit id: a page of its own, which Back returns
// from.
func (a *App) chooseCommit(t *tab, id []byte) {
	t.nav.jump = true
	a.showCommit(t, id)
}

// showCommit shows commit id in the detail and chooses its row once it
// is found.
func (a *App) showCommit(t *tab, id []byte) {
	hv := &t.hist
	hv.jumpN++
	hv.want, hv.wantFor, hv.wantFrom = id, nil, 0
	hv.chosenID = id
	hv.chosen = -1
}

// startAtHead chooses the checked-out commit as history first comes,
// unless one is chosen already, so that its detail shows rather than an
// empty pane.
func (a *App) startAtHead(t *tab, h session.HistoryState) {
	hv := &t.hist
	if hv.started || h.Snap == nil || h.Snap.Len() == 0 {
		return
	}
	hv.started = true
	if hv.chosenID != nil || hv.want != nil {
		return
	}
	top := h.OID(h.Snap.Commit(0))
	id := t.s.State.Head.OID
	if id != nil && !bytes.Equal(id, top) {
		// Found further down, it is scrolled to, unless the user
		// scrolled the list meanwhile.
		a.showCommit(t, bytes.Clone(id))
		first, _ := hv.shown()
		hv.wantFrom = first + 1
		return
	}
	// At the top, where the list is: chosen as a click chooses it, with
	// nothing to look for, which would scroll the list back there once
	// found. A copy: the id may point into the commit-graph's mapping.
	hv.chosenID = bytes.Clone(top)
	hv.chosen = 0
	hv.picked.Replace(string(top))
}

// findWanted looks for the wanted commit in each new snapshot, so a
// commit chosen before history reloaded, or not yet loaded, is chosen
// when it shows up.
func (a *App) findWanted(t *tab, h session.HistoryState) {
	hv := &t.hist
	if hv.want == nil || h.Snap == nil || hv.wantFor == h.Snap {
		return
	}
	want, snap := hv.want, h.Snap
	hv.wantFor = snap
	t.s.FindRow(h, want, func(row int) {
		if row < 0 || string(hv.want) != string(want) {
			if t.s.History.Done && t.s.History.Snap == snap && string(hv.want) == string(want) {
				hv.want = nil
			}
			return
		}
		if loadOf(t.s.History) != hv.loadFor {
			return
		}
		from := hv.wantFrom
		hv.want, hv.wantFrom, hv.chosenID = nil, 0, want
		hv.chosen = row
		// Picked as a click picks it, for the choice to follow the commit
		// as commits land above it: the list keeps the app's choice on its
		// item while the item is picked.
		hv.picked.Replace(string(want))
		if first, _ := hv.shown(); from == 0 || first == from-1 {
			hv.scrollList(row, s.Center)
		}
	})
}

// headOf is what the labels show of HEAD: the branch checked out, or
// the commit it is detached at.
type headOf struct {
	target, oid string
	detached    bool
}

func headKey(h refs.Head) headOf { return headOf{h.Target, string(h.OID), h.Detached} }

// buildLabels maps commits to the refs that point at them, when the refs
// or HEAD change: a checkout of a branch moves no ref.
//
// They are built off the main thread: tens of thousands of refs take
// milliseconds. The labels shown stay until the new ones come.
func (a *App) buildLabels(hv *historyState, st session.State, h session.HistoryState) {
	head := headKey(st.Head)
	if st.Refs == hv.labelsFor && h.For == hv.labelsHist && head == hv.labelsHead {
		return
	}
	hv.labelsFor, hv.labelsHist, hv.labelsHead = st.Refs, h.For, head
	refs, hist, update := st.Refs, h.For, a.Update
	a.goWork(nil, func() {
		labels := labelMap(st, h)
		update(func() {
			if hv.labelsFor == refs && hv.labelsHist == hist && hv.labelsHead == head {
				hv.labels = labels
				// The subjects are measured again with their labels.
				hv.measured = nil
			}
		})
	})
}

// labelMap maps each commit to the labels of the refs at it.
func labelMap(st session.State, h session.HistoryState) map[string][]refLabel {
	labels := map[string][]refLabel{}
	add := func(id []byte, l refLabel) {
		if len(id) > 0 {
			labels[string(id)] = append(labels[string(id)], l)
		}
	}
	if st.Head.Detached {
		add(st.Head.OID, refLabel{"HEAD", labelHead})
	}
	if list := st.Refs; list != nil {
		for i := range list.Len() {
			name := list.Name(i)
			switch {
			case strings.HasPrefix(name, "refs/heads/"):
				kind := labelBranch
				if name == st.Head.Target && !st.Head.Detached {
					kind = labelCurrent
				}
				add(list.OID(i), refLabel{strings.TrimPrefix(name, "refs/heads/"), kind})
			case strings.HasPrefix(name, "refs/remotes/"):
				if list.Symbolic(i) == "" {
					add(list.OID(i), refLabel{strings.TrimPrefix(name, "refs/remotes/"), labelRemote})
				}
			case strings.HasPrefix(name, "refs/tags/"):
				id := list.Peeled(i)
				if id == nil {
					id = h.TagCommits[string(list.OID(i))]
				}
				if id == nil {
					id = list.OID(i)
				}
				add(id, refLabel{strings.TrimPrefix(name, "refs/tags/"), labelTag})
			case name == "refs/bisect/bad":
				add(list.OID(i), refLabel{"", labelBisectBad})
			case strings.HasPrefix(name, "refs/bisect/good-"):
				add(list.OID(i), refLabel{"", labelBisectGood})
			case strings.HasPrefix(name, "refs/bisect/skip-"):
				add(list.OID(i), refLabel{"", labelBisectSkip})
			}
		}
	}
	for i, s := range h.Stashes {
		add(s.Base, refLabel{"stash@{" + strconv.Itoa(i) + "}", labelStash})
	}
	// A row shows the first few: the current branch leads, whatever its
	// name, and remote branches, which mostly repeat a local one, go to
	// the count of the rest first.
	for _, l := range labels {
		slices.SortStableFunc(l, func(x, y refLabel) int { return labelRank(x.kind) - labelRank(y.kind) })
	}
	return labels
}

// labelRank orders the labels at a commit as its row shows them.
func labelRank(k labelKind) int {
	switch k {
	case labelHead:
		return 0
	case labelCurrent:
		return 1
	case labelBranch:
		return 2
	case labelTag:
		return 3
	case labelRemote:
		return 4
	}
	return 5
}

// historyRow returns the text of row i, asking for the text of its chunk
// of rows when it is not read yet.
func (a *App) historyRow(t *tab, h session.HistoryState, i int) (subject, author, email string, when time.Time, ok bool) {
	hv := &t.hist
	id := h.OID(h.Snap.Commit(i))
	ch, k, ok := hv.text.lookup(id)
	if !ok {
		a.askText(t, h, i/history.TextChunkRows)
		return "", "", "", time.Time{}, false
	}
	hv.text.use(id, hv.frame)
	if hv.text.wanted(id) {
		// Stale: shown until read again.
		a.askText(t, h, i/history.TextChunkRows)
	}
	// In the viewer's zone, not each author's, so that the times of rows
	// compare.
	s, au, w := ch.Row(k)
	return s, au, ch.Email(k), w.Local(), true
}

// askText reads the text of the commits of chunk k of h's rows that is
// neither read nor being read. Only these: of a chunk of rows that a
// commit on top moved, it reads the text of that commit alone.
func (a *App) askText(t *tab, h session.HistoryState, k int) {
	hv := &t.hist
	if hv.asked[k] || hv.inflight >= textReads {
		return
	}
	hv.asked[k] = true
	first := k * history.TextChunkRows
	last := min(first+history.TextChunkRows, h.Snap.Len())
	var ids [][]byte
	var buf []byte
	for r := first; r < last; r++ {
		if id := h.OID(h.Snap.Commit(r)); hv.text.wanted(id) {
			if buf == nil {
				buf = make([]byte, 0, (last-r)*len(id))
			}
			// Copied: id may point into the commit-graph's mapping, which
			// goes when nothing holds the graph.
			buf = append(buf, id...)
			ids = append(ids, buf[len(buf)-len(id):])
		}
	}
	if len(ids) == 0 {
		return
	}
	hv.text.ask(ids)
	hv.inflight++
	gen := hv.text.gen
	t.s.HistoryText(ids, func(ch *history.TextChunk, names int, err error) {
		hv.inflight--
		a.gotText(t, gen, ids, ch, names, err)
	})
}

// gotText keeps the text ch of the commits ids, read in gen through the
// mailmap names numbers.
func (a *App) gotText(t *tab, gen int, ids [][]byte, ch *history.TextChunk, names int, err error) {
	hv := &t.hist
	if names > hv.text.names {
		// The mailmap changed: the names read before are stale.
		hv.text.names = names
		hv.text.stale()
		gen = hv.text.gen
		clear(hv.asked)
	}
	if err != nil {
		hv.text.add(gen, ids, nil, hv.frame, 0)
		// A read of a repository opened again under it: the rows are read
		// again from the one open now as they show, nothing went wrong.
		if errors.Is(err, session.ErrReopened) {
			clear(hv.asked)
			return
		}
		a.tell(t, errText(err))
		return
	}
	budget := historyTextBudget
	if hv.textBudget > 0 {
		budget = hv.textBudget
	}
	if hv.text.add(gen, ids, ch, hv.frame, budget) {
		// Rows whose text went are asked for again when shown.
		clear(hv.asked)
	}
}

// loaded is the chunk holding the text of row i's commit and its place
// in it, nil until it is read.
func (hv *historyState) loaded(h session.HistoryState, i int) (*history.TextChunk, int) {
	ch, k, ok := hv.text.lookup(h.OID(h.Snap.Commit(i)))
	if !ok {
		return nil, 0
	}
	return ch, k
}

// historyMerged is the abbreviated parents of row i when it is a merge
// and its text is loaded, else "".
func (hv *historyState) historyMerged(h session.HistoryState, i int) string {
	if ch, k := hv.loaded(h, i); ch != nil {
		return ch.Merged(k)
	}
	return ""
}

// rowRefs is how many of the refs at a commit its row shows by name.
const rowRefs = 3

// historyKey is the key of row i of h: its commit's object id, "" past
// its rows.
func historyKey(h session.HistoryState, i int) string {
	if h.Snap == nil || i < 0 || i >= h.Snap.Len() {
		return ""
	}
	return string(h.OID(h.Snap.Commit(i)))
}

// itemsOf are the list's items for h: its rows' commits, by their
// numbers in its snapshot. A commit keeps its item as rows come above it
// or go, for the list to keep its row, and glide it to its new place,
// rather than make it anew. The items are one slice, written over from
// one snapshot to the next, which the list is given at once.
func (hv *historyState) itemsOf(h session.HistoryState) []uint32 {
	sn := h.Snap
	if sn == nil {
		hv.items, hv.itemsSnap, hv.itemsOID = hv.items[:0], nil, nil
		return nil
	}
	if sn == hv.itemsSnap {
		return hv.items
	}
	n, had := sn.Len(), len(hv.items)
	from := 0
	switch {
	case hv.itemsSnap != nil && h.Base == hv.itemsSnap && h.Added+had == n:
		// Commits on top of the rows before, which move down under them.
		hv.items = slices.Grow(hv.items, h.Added)[:n]
		copy(hv.items[h.Added:], hv.items[:had])
		for i := range h.Added {
			hv.items[i] = sn.Commit(i)
		}
		from = n
	case hv.itemsSnap != nil && loadOf(h) == hv.itemsLoad && n >= had && (had == 0 || sn.Commit(had-1) == hv.items[had-1]):
		// More rows of the same load, under those before.
		from = had
	}
	hv.items = hv.items[:from]
	for i := from; i < n; i++ {
		hv.items = append(hv.items, sn.Commit(i))
	}
	hv.itemsSnap, hv.itemsLoad, hv.itemsOID = sn, loadOf(h), h.OID
	return hv.items
}

// rowOf is the row of the commit of key k in h, -1 for none: looked for
// where it is likely first, before the whole history: the row chosen,
// the rows in view, the rows around the one chosen, where the keys step
// to, and the first and the last rows, where Home and End go.
func (hv *historyState) rowOf(h session.HistoryState, k string) int {
	if k == "" || h.Snap == nil {
		return -1
	}
	n := h.Snap.Len()
	at := func(i int) bool { return i >= 0 && i < n && string(h.OID(h.Snap.Commit(i))) == k }
	if at(hv.chosen) {
		return hv.chosen
	}
	first, last := hv.shown()
	for i := first; i <= last; i++ {
		if at(i) {
			return i
		}
	}
	for d := 1; d <= historyFollow; d++ {
		if at(hv.chosen + d) {
			return hv.chosen + d
		}
		if at(hv.chosen - d) {
			return hv.chosen - d
		}
	}
	for d := range min(n, historyFollow) {
		if at(d) {
			return d
		}
		if at(n - 1 - d) {
			return n - 1 - d
		}
	}
	for i := range n {
		if at(i) {
			return i
		}
	}
	return -1
}

// historyChoice is the key of the row chosen, for the list's Select,
// kept in step with hv.chosen: a row chosen sets it, and the key follows
// it as the history changes.
func (a *App) historyChoice(t *tab) *ui.Signal[string] {
	hv := &t.hist
	keyAt := func() string { return historyKey(t.s.History, hv.chosen) }
	sig := ui.NewSignal(ui.Untrack(keyAt))
	ui.Watch(sig.Get, func(k, _ string) {
		n := hv.rowOf(t.s.History, k)
		if n != hv.chosen && (n >= 0 || keyAt() != k) {
			hv.chosen = n
			a.changed()
		}
	})
	ui.Watch(live(a, keyAt), func(k, _ string) { sig.Set(k) })
	return sig
}

func (a *App) historyList(t *tab) {
	hv := &t.hist
	snap := ui.NewMemo(live(a, func() *lanes.Snapshot { return t.s.History.Snap }))
	lay := a.historyHeader(t, snap.Get, hv.room)
	var el ui.Element
	// Keyed by object id, for the place and the choice to follow their
	// commits from one load to the next.
	l := ui.List(func() []uint32 { snap.Get(); return hv.itemsOf(t.s.History) }, func(c uint32) string { return string(hv.itemsOID(c)) },
		func(_ uint32, r ui.ListRow) { a.historyRowView(t, r, &el, lay) }).
		RowHeight(historyRowHeight).
		// Rows glide to their places as commits come or go, as a reset or a
		// forced update takes them, rather than jump there.
		MoveAnimation(historySlide).
		SelectMany(hv.picked).Select(a.historyChoice(t)).
		DragRows(func(rows []int) any {
			h := t.s.History
			if t.s.Queue == nil || h.Snap == nil {
				return nil
			}
			ids := make(draggedCommits, len(rows))
			for k, r := range rows {
				ids[k] = hex.EncodeToString(h.OID(h.Snap.Commit(r)))
			}
			return ids
		}).
		OnWidth(func(w float32) {
			hv.rowW = w
			hv.room.Set(w)
		}).
		Label(locales.HistoryCommits())
	l.Style(s.Grow(1))
	l.TrackScroll(hv.scroll)
	el = l.Element
	hv.list = l
	// Given back the focus as a commit is chosen in it or none is.
	pointWhileMade(&hv.detail.list, l.Element)
	var tries int
	hv.slider = ui.OnFrame(func(ui.Frame) bool {
		if !hv.slideStop {
			return false
		}
		// The next slide starts once the list shows the rows where the
		// last stopped.
		if tries++; tries < 4 && abs(hv.scroll.Y()-hv.slideY) > 0.5 {
			return true
		}
		tries, hv.slideStop = 0, false
		hv.scroll.ScrollTo(0, 0, historySlide)
		return false
	})
	ui.OnCleanup(func() {
		if hv.list == l {
			hv.list, hv.slider, hv.slideStop = nil, nil, false
		}
	})
	if hv.toRow > 0 {
		l.ScrollTo(hv.toRow-1, hv.toAlign)
		hv.toRow = 0
	}
	// Keys for the chosen commit while the list has the focus: Copy
	// copies its hash, and Option with Up and Down goes to its child and
	// its parent, as the arrows go to the rows above and below.
	l.OnShortcut(ui.Cmd, ui.KeyC, a.on(func() { a.copyChosen(t, t.s.History) }))
	l.OnShortcut(ui.Alt, ui.KeyDown, a.on(func() { a.chooseRelative(t, false) }))
	l.OnShortcut(ui.Alt, ui.KeyUp, a.on(func() { a.chooseRelative(t, true) }))
	// Escape lets go of the commits picked with the chosen one; with
	// none, it is left to what else takes it, as a patch open beside.
	l.OnKey(func(k ui.KeyEvent) bool {
		if k.Key != ui.KeyEscape || k.Mods != 0 || hv.picked.PeekLen() < 2 {
			return false
		}
		hv.unpick()
		a.changed()
		return true
	})
	if hv.listFocus {
		hv.listFocus = false
		l.AutoFocus()
	}
	// The rows in view, as the list scrolls or is resized: the commits to
	// keep in view, their authors' pictures and the room their subjects
	// would like.
	ui.Watch(func() [2]int {
		hv.scroll.Y()
		hv.scroll.MaxY()
		first, end := l.Visible()
		return [2]int{first, end}
	}, func([2]int, [2]int) {
		h := t.s.History
		a.keepInView(t, h)
		a.syncAuthors(t)
		if a.measureShown(t, h) {
			a.changed()
		}
	})
}

// historyRowLabel is what a history row reads as to a screen reader: its
// commit's text rt, and the refs at it, labels.
func historyRowLabel(rt rowText, labels []refLabel) string {
	if !rt.ok {
		return locales.HistoryRowLoading()
	}
	date := rt.when.Format("2006-01-02 15:04")
	out := locales.HistoryRow(rt.subject, rt.author, date)
	if rt.merged != "" {
		out = locales.HistoryRowMerge(rt.merged, rt.subject, rt.author, date)
	}
	if len(labels) > 0 {
		// The refs the row shows, named, as the row draws them: a
		// commit can have tens of thousands, too many to read out.
		names := make([]string, 0, min(len(labels), rowRefs))
		for _, l := range labels[:min(len(labels), rowRefs)] {
			names = append(names, locales.HistoryRefNamed(l.kind.word(), l.name()))
		}
		refs := strings.Join(names, ", ")
		if len(labels) > rowRefs {
			refs = locales.HistoryRefsMore(refs, len(labels)-rowRefs)
		}
		out = locales.HistoryRowAt(out, refs)
	}
	return out
}

// unpick lets go of the commits picked, the chosen one kept.
func (hv *historyState) unpick() {
	hv.picked.Clear()
	if hv.chosenID != nil {
		hv.picked.Add(string(hv.chosenID))
	}
}

// copyChosen copies the hash of the commit chosen, or of every commit
// picked with it, a line each, oldest first, as they would be picked
// onto another branch.
func (a *App) copyChosen(t *tab, h session.HistoryState) {
	hv := &t.hist
	if hv.chosenID == nil {
		return
	}
	if hv.chosen < 0 || h.Snap == nil || hv.chosen >= h.Snap.Len() {
		a.clip = hex.EncodeToString(hv.chosenID)
		return
	}
	all, n := a.historyIDs(t, h, hv.chosen)
	if n > 1 {
		// As the menu's Copy Hashes copies them.
		ids := all()
		slices.Reverse(ids)
		a.clip = strings.Join(ids, "\n") + "\n"
		return
	}
	a.clip = all()[0]
}

// chooseRelative goes to the chosen commit's first child, or its first
// parent, once its detail has read them.
func (a *App) chooseRelative(t *tab, child bool) {
	hv := &t.hist
	cv := &hv.detail
	var to []byte
	switch {
	case !bytes.Equal(cv.id, hv.chosenID):
	case child && cv.rel != nil && len(cv.rel.Children) > 0:
		to = cv.rel.Children[0]
	case !child && cv.d != nil && len(cv.d.Parents) > 0:
		to = cv.d.Parents[0]
	}
	if to != nil {
		a.chooseCommit(t, bytes.Clone(to))
	}
}

// keepInView tells the session the commits to find again in a history
// laid out anew: the ones in view and the one chosen.
func (a *App) keepInView(t *tab, h session.HistoryState) {
	hv := &t.hist
	if h.Snap == nil {
		return
	}
	// Only of the rows the list laid out: a history just come is not.
	first, last := hv.shown()
	if h.Snap == hv.snapFor && last >= first && last < h.Snap.Len() &&
		(h.Snap != hv.viewSnap || first != hv.viewFirst || last != hv.viewLast) {
		hv.viewSnap, hv.viewFirst, hv.viewLast = h.Snap, first, last
		// Copied: the ids may point into the commit-graph's mapping,
		// which goes when the repository reopens.
		hv.inViewBuf = hv.inViewBuf[:0]
		for i := first; i <= last; i++ {
			hv.inViewBuf = append(hv.inViewBuf, h.OID(h.Snap.Commit(i))...)
		}
		hv.inView = hv.inView[:0]
		for at, i := 0, first; i <= last; i++ {
			n := len(h.OID(h.Snap.Commit(i)))
			hv.inView = append(hv.inView, hv.inViewBuf[at:at+n:at+n])
			at += n
		}
	}
	hv.keep = append(append(hv.keep[:0], hv.chosenID), hv.inView...)
	t.s.KeepInView(hv.keep...)
	t.s.ShowsTop(last < first || hv.atTop(first))
}

// rowText is what a history row shows of its commit's text: none until
// it is read (ok).
type rowText struct {
	subject, author, email, merged string
	when                           time.Time
	ok, odd                        bool
}

func (a *App) historyRowText(t *tab, h session.HistoryState, i int) rowText {
	subject, author, email, when, ok := a.historyRow(t, h, i)
	if !ok {
		return rowText{}
	}
	rt := rowText{subject: subject, author: author, email: email, when: when, ok: true}
	if ch, j := t.hist.loaded(h, i); ch != nil {
		rt.odd, rt.merged = ch.Odd(j), ch.Merged(j)
	}
	return rt
}

// laneRow is the graph's row i of h, as the graph column draws it.
func (hv *historyState) laneRow(h session.HistoryState, i int, l histLayout) lanes.Row {
	var r lanes.Row
	r, hv.buf = h.Snap.Row(i, l.graphStyle().Columns(l.w[colGraph]), hv.buf)
	return r
}

// steady is fn's value while it is ok, else the one it last had: what
// a history row shows of its commit while the list has yet to give it
// its new index.
func steady[T any](fn func() (T, bool)) func() T {
	var last T
	return func() T {
		if v, ok := fn(); ok {
			last = v
		}
		return last
	}
}

// rowAt is the history and a history row's index in it, ok while that
// is the row of the row's commit.
type rowAt struct {
	h  session.HistoryState
	i  int
	ok bool
}

// chipsShown is which chips a row shows: those of the labels starting at
// first, len of them, n by name.
type chipsShown struct {
	first  *refLabel
	len, n int
}

// graphPaint is what a row's graph is painted from.
type graphPaint struct {
	snap   *lanes.Snapshot
	row    int
	w      float32
	lanes  int
	chosen bool
}

func (a *App) historyRowView(t *tab, lr ui.ListRow, list *ui.Element, lay func() histLayout) {
	hv := &t.hist
	k := rowInk(lr, list)
	h0, i0 := t.s.History, ui.Untrack(lr.Index)
	if h0.Snap == nil || i0 >= h0.Snap.Len() {
		return
	}
	hv.rowsMade++
	// A copy: the id may be in the commit-graph's mapping, which can go
	// before the row does.
	id := string(h0.OID(h0.Snap.Commit(i0)))
	// cur is the history and the row's index in it, ok while that is
	// its commit's row: the list keeps the row as rows come above it or
	// go, and gives it its new index once it lays out the history that
	// moved it. Until then what the row shows stays (steady).
	// Of one snapshot, an index is always the same commit: the row's
	// bindings, run again as the app changes, compare it once.
	var seen *lanes.Snapshot
	var seenI int
	var seenOK bool
	cur := func() rowAt {
		h, i := t.s.History, lr.Index()
		if h.Snap != seen || i != seenI {
			seen, seenI, seenOK = h.Snap, i, historyKey(h, i) == id
		}
		return rowAt{h, i, seenOK}
	}
	txt := ui.NewMemo(live(a, steady(func() (rowText, bool) {
		if c := cur(); c.ok {
			return a.historyRowText(t, c.h, c.i), true
		}
		return rowText{}, false
	})))
	ok := func() bool { return txt.Get().ok }
	labels := ui.NewMemoFunc(live(a, func() []refLabel { return hv.labels[id] }), slices.Equal)
	widths := ui.NewMemoFunc(func() []float32 {
		ls := labels.Get()
		w := make([]float32, min(len(ls), rowRefs))
		for j := range w {
			w[j] = chipWidth(ls[j])
		}
		return w
	}, slices.Equal)
	lr.Element().Label(func() string { return historyRowLabel(txt.Get(), labels.Get()) })
	// No gap: the one after each column opens and closes with it, as the
	// header's divider; the free room at the end follows.
	row := ui.Row().Style(s.Height(historyRowHeight), s.Padding(0, insetX), s.PaddingEnd(func() float32 { return insetX + lay().end }),
		s.Align(s.Center), s.Width(s.Fill))
	// gap stands for the divider after column k, shown or kept as the
	// column shut: after the graph always, after the others once the
	// row's text is read, as they are.
	gap := func(col histColumn) {
		ui.Box().Style(s.Width(func() float32 {
			if col != colGraph && !ok() {
				return 0
			}
			return lay().cellGap(col)
		}))
	}
	row.Children(func() {
		g := ui.Box().Style(s.Width(func() float32 { return lay().w[colGraph] }), s.Height(historyRowHeight), s.Overflow(s.Clip),
			ui.LiveOpacity(func() float32 { return lay().fade(colGraph) })).
			Hidden(func() bool { return !lay().shown[colGraph] }).
			Role(ui.RoleImage).Label(live(a, steady(func() (string, bool) {
			if c := cur(); c.ok {
				return describeRow(hv.laneRow(c.h, c.i, lay()), txt.Get().merged), true
			}
			return "", false
		})))
		g.Draw(func(p *ui.Painter, rect ui.Rect) {
			c := ui.Untrack(cur)
			if !c.ok {
				return
			}
			// Read again here: the edges are in a buffer every row reuses.
			l := hv.cols
			gk := graph.Ink{Dark: p.Theme().Dark, Cut: s.Palette.TextMuted, Chosen: ui.Untrack(k.accented), Solid: s.Palette.AccentText}
			graph.Paint(p, rect, hv.laneRow(c.h, c.i, l), l.graphStyle(), gk, &hv.path)
		})
		ui.Watch(live(a, func() graphPaint {
			l := lay()
			return graphPaint{t.s.History.Snap, lr.Index(), l.w[colGraph], l.lanes, k.accented()}
		}), func(graphPaint, graphPaint) { g.Repaint() })
		gap(colGraph)
		ui.Row().Style(s.Gap(spaceM), s.Align(s.Center), s.Grow(1), s.Shrink(1), s.MarginEnd(spaceM)).Children(func() {
			// The refs give way to the subject, which the row is read by:
			// as many as leave it its least, the rest counted.
			ui.DynamicOn(func() chipsShown {
				ls := labels.Get()
				c := chipsShown{len: len(ls)}
				if len(ls) > 0 {
					c.first = &ls[0]
					c.n = rowChips(ls, widths.Get(), lay().messageW(hv.room.Get())-historySubjectMin)
				}
				return c
			}, func(c chipsShown) {
				ls := ui.Untrack(labels.Get)
				for _, l := range ls[:c.n] {
					rowChip(l, k.accented).Style(s.Shrink(1))
				}
				if more := len(ls) - c.n; more > 0 {
					ui.Text("+"+strconv.Itoa(more)).Style(s.FontSize(textCaption), s.TextColor(k.Muted), s.SingleLine(true)).
						Tooltip(hiddenRefs(ls[c.n:]))
				}
			})
			ui.Show(ok, func() {
				subject := func() string { return txt.Get().subject }
				odd := func() bool { return txt.Get().odd }
				// The column cuts a long subject short. One that did not
				// decode is in the warning colour, which a state style
				// cannot give: the row's ink changes with its focus.
				text := func() ui.Element {
					return ui.Text(subject).Style(s.SingleLine(true), s.Grow(1), s.Shrink(1)).Tooltip(subject)
				}
				ui.Show(odd, func() {
					text().Style(s.TextColor(k.Warning)).Description(locales.HistoryBadEncoding())
				}, func() { text() })
			}, func() {
				ui.Text("…").Style(s.TextColor(k.Muted), s.Grow(1))
			})
		})
		for col := colAuthor; col < histColumns; col++ {
			var e ui.Element
			switch col {
			case colAuthor:
				e = ui.Row().Style(s.Gap(spaceXS), s.Align(s.Center), s.Overflow(s.Clip)).Children(func() {
					ui.DynamicOn(func() [2]string { rt := txt.Get(); return [2]string{rt.author, rt.email} }, func(who [2]string) {
						// The name beside it says who it is.
						a.avatar(t, who[0], who[1], avatarRow).Role(ui.RoleNone).Label("")
						ui.Text(who[0]).Style(s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
					})
				})
			case colDate:
				e = ui.Text(func() string { return txt.Get().when.Format("2006-01-02 15:04") }).Tooltip(func() string {
					if rt := txt.Get(); rt.ok {
						return since(a.clock(), rt.when)
					}
					return ""
				})
			default:
				e = ui.Text(hex.EncodeToString([]byte(id))[:8]).Style(s.Font("monospace"), s.FontSize(textSmall))
			}
			e.Style(s.SingleLine(true), s.Width(func() float32 { return lay().w[col] }), ui.LiveOpacity(func() float32 { return lay().fade(col) }), s.TextColor(k.Muted)).
				Hidden(func() bool { return !ok() || !lay().shown[col] })
			gap(col)
		}
	})
	row.ContextMenu(func(m *ui.Menu) {
		if c := ui.Untrack(cur); c.ok {
			a.commitMenu(m, t, c.h, c.i, hv.laneRow(c.h, c.i, hv.cols).Merges)
		}
	})
	over := ui.NewSignal(false)
	row.Style(s.Background(func() s.Color {
		if over.Get() {
			return s.Palette.Accent.Alpha(0.16)
		}
		return s.Transparent
	}))
	row.OnDragOver(func(_ draggedCommits, in bool) { over.Set(in && t.s.Queue != nil) })
	row.OnDrop(func(v draggedCommits, _ ui.Point) {
		if c := ui.Untrack(cur); c.ok && t.s.Queue != nil {
			a.dropOnCommit(t, c.h, hex.EncodeToString([]byte(id)), v)
			a.changed()
		}
	})
}

// measuredMax bounds the commits whose subjects msgWant took in that it
// keeps, past which it measures them again.
const measuredMax = 4096

// measureShown widens the room the message would like to fit the
// subjects of the rows in view, as read, and reports whether it did.
func (a *App) measureShown(t *tab, h session.HistoryState) bool {
	hv := &t.hist
	first, last := hv.shown()
	if hv.msgWant >= historyMessageWant || h.Snap == nil || last >= h.Snap.Len() {
		return false
	}
	if hv.measured == nil || len(hv.measured) > measuredMax {
		hv.measured = map[string]bool{}
	}
	body := a.bodyText()
	grew := false
	for i := first; i <= last; i++ {
		id := h.OID(h.Snap.Commit(i))
		ch, k := hv.loaded(h, i)
		if ch == nil || hv.measured[string(id)] {
			continue
		}
		hv.measured[string(id)] = true
		subject, _, _ := ch.Row(k)
		grew = hv.wantMessage(subject, hv.labels[string(id)], body) || grew
	}
	return grew
}

// bodyText is the style of the rows' text, as measured.
func (a *App) bodyText() s.Attr {
	if c := a.ctx; c != nil {
		return s.FontSize(c.Theme().FontSize)
	}
	return s.Of()
}

// wantMessage widens the room the message would like to fit a subject
// shown with its labels, and reports whether it did. It measures the
// text, never the cell, whose width the columns decide: the columns
// follow it, not it them.
func (hv *historyState) wantMessage(subject string, labels []refLabel, body s.Attr) bool {
	if hv.msgWant >= historyMessageWant {
		return false
	}
	w := ui.ShapeText(subject, body, 0).Width
	for _, l := range labels[:min(len(labels), rowRefs)] {
		w += chipWidth(l) + spaceM
	}
	// In steps, for a few subjects a point apart not to lay out again.
	w = min(historyMessageWant, float32(math.Ceil(float64(w)/spaceM))*spaceM)
	if w > hv.msgWant {
		hv.msgWant = w
		return true
	}
	return false
}

// graphWidth fits the graph column to the lanes the history uses.
func graphWidth(snap *lanes.Snapshot) float32 {
	return min(maxGraphWidth, float32(max(1, snap.Width()))*graph.DefaultStyle.LaneWidth)
}

// describeRow is what a graph row reads as: a merge names the commits it
// merges once its text is loaded.
func describeRow(r lanes.Row, merged string) string {
	what := locales.HistoryGraphCommit()
	switch {
	case merged != "":
		what = locales.HistoryGraphMergeOf(merged)
	case r.Merges > 0:
		what = locales.HistoryGraphMergeParents(r.Merges + 1)
	}
	if r.Hidden > 0 {
		what = locales.HistoryGraphHidden(what, r.Hidden)
	}
	return what
}

// refChipMax is the widest a ref's chip grows; a longer name is cut in
// its middle.
const refChipMax = 160

// historySubjectMin is the least of the message's room that a row's refs
// leave its subject.
const historySubjectMin = 120

// chipWidth is how wide refChip draws l.
func chipWidth(l refLabel) float32 {
	return min(ui.ShapeText(l.name(), s.FontSize(textCaption), 0).Width, refChipMax) + 2*spaceS
}

// rowChips is how many of labels a row shows by name in room: up to
// rowRefs, as many as fit beside the count of the rest. widths are the
// chips' of the first of them (chipWidth).
func rowChips(labels []refLabel, widths []float32, room float32) int {
	for n := min(len(labels), rowRefs, len(widths)); n > 0; n-- {
		var w float32
		for _, cw := range widths[:n] {
			w += cw + spaceM
		}
		if rest := len(labels) - n; rest > 0 {
			w += ui.ShapeText("+"+strconv.Itoa(rest), s.FontSize(textCaption), 0).Width + spaceM
		}
		if w <= room {
			return n
		}
	}
	return 0
}

// hiddenRefs lists the refs labels name, as the tooltip of the count of
// those a row leaves out: up to refsNamed of them.
func hiddenRefs(labels []refLabel) string {
	const refsNamed = 20
	names := make([]string, 0, min(len(labels), refsNamed))
	for _, l := range labels[:min(len(labels), refsNamed)] {
		names = append(names, l.name())
	}
	out := strings.Join(names, ", ")
	if len(labels) > refsNamed {
		out = locales.HistoryRefsMore(out, len(labels)-refsNamed)
	}
	return out
}

func refChip(l refLabel) { rowChip(l, nil) }

// rowChip is the chip of ref l; on a row shown in the accent while chosen
// reports so (nil never), drawn on the accent, in AccentText, as the
// theme's colours there are lost.
func rowChip(l refLabel, chosen func() bool) ui.Element {
	col := s.Palette.Accent
	switch l.kind {
	case labelRemote:
		col = s.Palette.TextMuted
	case labelTag:
		col = s.Palette.Warning
	case labelHead:
		col = s.Palette.Danger
	case labelStash, labelBisectGood:
		col = s.Palette.Success
	case labelBisectBad:
		col = s.Palette.Danger
	case labelBisectSkip:
		col = s.Palette.TextMuted
	}
	on := func() bool { return chosen != nil && chosen() }
	pick := func(plain, accent s.Color) func() s.Color {
		return func() s.Color {
			if on() {
				return accent
			}
			return plain
		}
	}
	attrs := []s.Attr{s.FontSize(textCaption), s.SingleLine(true), s.MaxWidth(refChipMax), s.Padding(1, spaceS), s.Radius(radiusSmall),
		s.When(on, s.TextColor(s.Palette.AccentText))}
	fill := pick(col.Alpha(0.16), s.Palette.AccentText.Alpha(0.2))
	switch l.kind {
	case labelTag:
		// Outlined, so a tag is told from a branch of the same name by
		// more than its colour.
		attrs = append(attrs, s.BorderWidth(1), s.BorderColor(pick(col, s.Palette.AccentText.Alpha(0.7))))
	case labelCurrent:
		attrs = append(attrs, s.FontWeight(s.Bold), s.Background(fill))
	default:
		attrs = append(attrs, s.Background(fill))
	}
	return ui.Text(l.name()).Style(attrs...).TruncateMiddle().Description(l.kind.word()).Tooltip(l.name())
}

// word names what a label is, for screen readers.
func (k labelKind) word() string {
	switch k {
	case labelCurrent:
		return locales.HistoryKindCurrentBranch()
	case labelRemote:
		return locales.HistoryKindRemoteBranch()
	case labelTag:
		return locales.HistoryKindTag()
	case labelStash:
		return locales.HistoryKindStash()
	case labelBisectBad, labelBisectGood, labelBisectSkip:
		return locales.HistoryKindBisectMark()
	case labelHead:
		return locales.HistoryKindDetachedHead()
	}
	return locales.HistoryKindBranch()
}

// commitMenu is the context menu of history row i, a commit of merges
// parents past the first: copying its hash, message or patch, showing
// its author's commits, and what acts on it or, when several are picked,
// on them all.
func (a *App) commitMenu(m *ui.Menu, t *tab, h session.HistoryState, i, merges int) {
	// A copy: the id may be in the commit-graph's mapping, which can go
	// before the menu's choice is made.
	id := bytes.Clone(h.OID(h.Snap.Commit(i)))
	ids, n := a.historyIDs(t, h, i)
	if n > 1 {
		a.copyMany(m, t, ids, n)
		m.Separator()
		_, pickedMerges := pickedCount(t, h)
		a.pickOps(m, t, ids, n, pickedMerges)
		a.rewriteMany(m, t, ids, n)
		m.Separator()
		a.commitOps(m, t, ids, n)
		return
	}
	merge := merges > 0
	m.Item(locales.CommonCopyHash()).OnClick(a.on(func() { a.clip = hex.EncodeToString(id) }))
	m.Item(locales.HistoryCopyMessage()).OnClick(a.on(func() { a.copyMessage(t, id) }))
	m.Item(locales.HistoryCopyPatch()).Disabled(merge).OnClick(a.on(func() { a.copyPatch(t, id) }))
	if _, author, email, _, ok := a.historyRow(t, h, i); ok && email != "" {
		m.Separator()
		m.Item(locales.HistoryShowAuthorCommits(redact.Control(author))).OnClick(a.on(func() {
			a.showPersonHistory(t, redact.Control(author), email)
		}))
	}
	m.Separator()
	a.commitItems(m, t, id, merges)
}

// copyMessage puts commit id's message on the clipboard once read, asked
// again of the repository opened again under the read.
func (a *App) copyMessage(t *tab, id []byte) {
	t.s.LoadCommit(id, func(d session.CommitDetail) {
		switch {
		case reopened(d.Err):
			a.askAgain(t, func() { a.copyMessage(t, id) })
		case d.Err != nil:
			a.tell(t, errText(d.Err))
		case d.Done:
			a.clip = copiedMessage(d.Commit.Message)
		}
	})
}

// copyMany adds to a menu what copies the hashes and the subjects of
// commits picked (hex, newest first), one a line, oldest first, as
// git log --reverse lists them.
func (a *App) copyMany(m *ui.Menu, t *tab, ids func() []string, n int) {
	m.Item(locales.HistoryCopyHashes(n)).OnClick(a.on(func() {
		list := ids()
		slices.Reverse(list)
		a.clip = strings.Join(list, "\n") + "\n"
	}))
	m.Item(locales.HistoryCopySubjects(n)).OnClick(a.on(func() {
		var oids [][]byte
		for _, id := range ids() {
			if b, err := hex.DecodeString(id); err == nil {
				oids = append(oids, b)
			}
		}
		slices.Reverse(oids)
		a.copySubjects(t, oids)
	}))
}

// copySubjects puts the subjects of commits oids on the clipboard, one a
// line, once read: asked again of the repository opened again under the
// read (Trust), and said in the notice when they cannot be read.
func (a *App) copySubjects(t *tab, oids [][]byte) {
	t.s.ReadSubjects(oids, func(subjects []string, err error) {
		switch {
		case reopened(err):
			a.askAgain(t, func() { a.copySubjects(t, oids) })
		case err != nil:
			a.tell(t, errText(err))
		case len(subjects) > 0:
			a.clip = redact.Control(strings.Join(subjects, "\n")) + "\n"
		}
	})
}

// copiedMessage is a commit message as Copy Message puts it on the
// clipboard: its lines and tabs kept, without the escapes and controls
// that a terminal it is pasted into would act on.
func copiedMessage(msg []byte) string { return redact.Control(string(msg)) }

func (a *App) copyPatch(t *tab, id []byte) {
	t.s.FormatPatch(id, func(text string, err error) {
		if reopened(err) {
			// The copy asked for is made of the repository opened again.
			a.askAgain(t, func() { a.copyPatch(t, id) })
			return
		}
		if err != nil {
			a.tell(t, errText(err))
			return
		}
		a.clip = text
	})
}
