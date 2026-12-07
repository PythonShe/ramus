package ui

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/conflict"
	"ramus/internal/git/redact"
	"ramus/internal/git/repo"
	"ramus/internal/git/status"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// mergeState is the merge editor of a tab: one conflicted file, and how
// each of its conflicts is resolved so far.
type mergeState struct {
	path    string
	readW   int
	loading bool
	// cancel stops the read in flight, once the file is left.
	cancel  func()
	cf      session.ConflictFile
	choices []conflict.Choice
	custom  []string
	err     string
	// shown is the text each segment shows, built off the main thread
	// for the load numbered gen: a generated file's conflict can hold
	// tens of thousands of lines.
	shown []shownSegment
	gen   int
	// index numbers each conflict segment among the conflicts.
	index []int
	// opened are the runs of unchanged text shown whole, by segment, as
	// they show: made once, as one is opened.
	opened map[int]string
	// results are what each conflict's choice keeps, as shown, made
	// for resultOf, once resultMade.
	results    []string
	resultOf   []conflict.Choice
	resultMade []bool
	// checkedFor is the status read after which the file was last
	// looked at on disk, checking set meanwhile; stale is the file
	// found changed there, to be read again.
	checkedFor *status.Status
	checking   bool
	stale      bool
}

// shownSegment is the text a segment shows: unchanged text shortened, or
// each side of a conflict cut to maxShownLines.
type shownSegment struct {
	// text is a run of unchanged text whole, or, when hidden lines of
	// it are left out, its first lines, and tail its last.
	text   string
	tail   string
	hidden int
	sides  [3]string // ours, base, theirs
	// lines is the longest side's line count, to keep Edit off past
	// maxEditLines.
	lines int
}

const (
	// maxShownLines bounds the lines a side of a conflict shows; the
	// choices still take the whole side.
	maxShownLines = 200
	// maxEditLines bounds a conflict edited in place.
	maxEditLines = 5000
	// maxOpenedLines bounds a run of unchanged text opened whole.
	maxOpenedLines = 2000
)

// showSegments builds what each segment shows.
func showSegments(segs []conflict.Segment) []shownSegment {
	out := make([]shownSegment, len(segs))
	for i, s := range segs {
		if s.Conflict == nil {
			out[i].text, out[i].hidden, out[i].tail = compact(s.Text)
			continue
		}
		cc := s.Conflict
		for k, side := range [][]byte{cc.Ours, cc.Base, cc.Theirs} {
			var n int
			out[i].sides[k], n = headLines(side, maxShownLines)
			out[i].lines = max(out[i].lines, n)
		}
	}
	return out
}

// headLines is text's first n lines, with how many follow, and its line
// count.
func headLines(text []byte, n int) (string, int) {
	total := bytes.Count(text, []byte{'\n'})
	if len(text) > 0 && text[len(text)-1] != '\n' {
		total++
	}
	cut := text
	if total > n {
		end := 0
		for range n {
			end += bytes.IndexByte(text[end:], '\n') + 1
		}
		cut = text[:end]
	}
	s := strings.TrimSuffix(redact.Control(string(cut)), "\n")
	if total > n {
		s += "\n" + locales.MergeMoreLines(total-n)
	}
	return s, total
}

// mergeChoices are the choices offered for a conflict, in order.
var mergeChoices = []struct {
	label  func() string
	choice conflict.Choice
}{
	{locales.MergeOurs, conflict.Ours},
	{locales.MergeTheirs, conflict.Theirs},
	{locales.MergeBoth, conflict.OursThenTheirs},
	{locales.MergeBothTheirsFirst, conflict.TheirsThenOurs},
	{locales.MergeBase, conflict.Base},
	{locales.MergeEdit, conflict.Custom},
}

func (a *App) loadMerge(t *tab, path string) {
	ms := &t.merge
	if ms.loading {
		if ms.path == path {
			return
		}
		// Another file chosen: the read of the one left stops, its
		// processes with it.
		ms.stopLoad()
	}
	if ms.path == path && ms.readW == t.s.Writes && !ms.stale {
		a.watchMerge(t)
		return
	}
	if ms.path != path {
		ms.err = ""
	}
	ms.path, ms.readW, ms.loading, ms.stale = path, t.s.Writes, true, false
	ms.cancel = t.s.LoadConflict(path, func(cf session.ConflictFile) {
		if ms.path != path {
			ms.loading = false
			return
		}
		ms.loading, ms.cancel = false, nil
		if reopened(cf.Err) {
			// Read again as shown next, a reopen counting as a write; the
			// file and the choices made on it stay till then.
			return
		}
		n := conflict.Count(cf.Segments)
		if cf.Err == nil && ms.err != locales.MergeChangedOnDisk() {
			// A save that failed said why; the file read well since.
			ms.err = ""
		}
		if sameConflict(ms.cf, cf) && n == len(ms.choices) {
			// Any write ending reads the file again, a background fetch
			// included: the choices made on the file as it is stay.
			ms.cf = cf
			return
		}
		if sameConflicts(ms.cf, cf) && n == len(ms.choices) {
			// Edited elsewhere around its conflicts only: what shows is
			// the file now, with the choices made on the same conflicts.
			ms.cf = cf
			ms.results, ms.resultOf, ms.resultMade, ms.opened = nil, nil, nil, nil
			a.showConflicts(ms)
			return
		}
		worked := ms.cf.Path == cf.Path && slices.ContainsFunc(ms.choices, func(ch conflict.Choice) bool { return ch != conflict.Unresolved })
		ms.cf = cf
		if worked {
			ms.err = locales.MergeChangedOnDisk()
		}
		ms.choices, ms.custom = make([]conflict.Choice, n), make([]string, n)
		ms.results, ms.resultOf, ms.resultMade, ms.opened = nil, nil, nil, nil
		a.showConflicts(ms)
	})
}

// watchMerge looks, each time status is read again, off the main thread,
// whether the file the editor shows changed on disk since it was read,
// as one edited in another editor does, and has it read again when it
// did: no write of the app's comes to read it.
func (a *App) watchMerge(t *tab) {
	ms := &t.merge
	st := t.s.State.Status
	if ms.checking || st == nil || st == ms.checkedFor || ms.cf.Path != ms.path || t.s.Repo == nil {
		return
	}
	ms.checkedFor, ms.checking = st, true
	root, path, seen, update := t.s.Where().WorkTree, ms.path, ms.cf.Seen, a.Update
	a.goWork(t, func() {
		now, err := write.Observe(root, []string{path})
		update(func() {
			ms.checking = false
			if err == nil && len(now) == 1 && ms.path == path && ms.cf.Seen == seen && !sameSeen(now[0], seen) {
				ms.stale = true
			}
		})
	})
}

// sameConflict reports whether b, read again, is the file a was read as,
// byte for byte: its size and time alone miss an edit of the same size
// within one tick of the file system's clock.
func sameConflict(a, b session.ConflictFile) bool {
	return sameConflicts(a, b) && slices.EqualFunc(a.Segments, b.Segments, func(x, y conflict.Segment) bool {
		if !bytes.Equal(x.Text, y.Text) || (x.Conflict == nil) != (y.Conflict == nil) {
			return false
		}
		cx, cy := x.Conflict, y.Conflict
		return cx == nil || cx.OursLabel == cy.OursLabel && cx.BaseLabel == cy.BaseLabel && cx.TheirsLabel == cy.TheirsLabel
	})
}

// sameSeen reports whether a file seen as a and as b is unchanged.
func sameSeen(a, b write.FileState) bool {
	return a.Exists == b.Exists && a.Size == b.Size && a.Mode == b.Mode && a.ModTime.Equal(b.ModTime)
}

// sameConflicts reports whether b, read again, holds a's conflicts, in
// order and side for side, whatever changed around them.
func sameConflicts(a, b session.ConflictFile) bool {
	if a.Path != b.Path || a.Err != nil || b.Err != nil || a.Binary || b.Binary || a.Segments == nil || b.Segments == nil ||
		a.Ours != b.Ours || a.Theirs != b.Theirs {
		return false
	}
	var ca, cb []*conflict.Conflict
	for _, s := range a.Segments {
		if s.Conflict != nil {
			ca = append(ca, s.Conflict)
		}
	}
	for _, s := range b.Segments {
		if s.Conflict != nil {
			cb = append(cb, s.Conflict)
		}
	}
	return slices.EqualFunc(ca, cb, func(x, y *conflict.Conflict) bool {
		return bytes.Equal(x.Ours, y.Ours) && bytes.Equal(x.Base, y.Base) && bytes.Equal(x.Theirs, y.Theirs) && x.HasBase == y.HasBase
	})
}

// drop empties ms. gen moves on, so a build still running for what it
// held lands nowhere rather than keep its text.
func (ms *mergeState) drop() {
	ms.stopLoad()
	*ms = mergeState{gen: ms.gen + 1}
}

// stopLoad stops the read in flight, if any: it answers nothing, and the
// file is read again when shown.
func (ms *mergeState) stopLoad() {
	if ms.cancel != nil {
		ms.cancel()
		ms.cancel = nil
	}
	if ms.loading {
		ms.path, ms.loading = "", false
	}
}

// showConflicts numbers ms's conflicts and builds what its segments show
// off the main thread.
func (a *App) showConflicts(ms *mergeState) {
	ms.gen++
	gen, segs, update := ms.gen, ms.cf.Segments, a.Update
	ms.shown, ms.index = nil, make([]int, len(segs))
	k := 0
	for i, s := range segs {
		ms.index[i] = k
		if s.Conflict != nil {
			k++
		}
	}
	a.goWork(nil, func() {
		shown := showSegments(segs)
		update(func() {
			if ms.gen == gen {
				ms.shown = shown
			}
		})
	})
}

// mergeEditor resolves a conflicted file: each conflict by a side, both,
// the base or text of the user's own, or a binary file by a side.
func (a *App) mergeEditor(t *tab, path string) {
	ms := &t.merge
	a.keepShown(t, "changes", func() { a.loadMerge(t, path) })
	ro := func() bool { return t.s.Queue == nil }
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
			shown, _ := showPath(path)
			pathLabel(shown).Style(s.FontWeight(s.Bold), s.Grow(1))
			ui.Show(a.when(func() bool {
				cf := ms.cf
				return cf.Path == path && !(ms.loading && cf.Segments == nil) && len(ms.choices) > 0
			}), func() {
				ui.Text(a.text(func() string {
					return locales.MergeResolvedCount(resolvedCount(ms.choices), len(ms.choices))
				})).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
				ui.Button(locales.MergeAllOurs()).OnClick(a.on(func() {
					fill(ms.choices, conflict.Ours)
				}))
				ui.Button(locales.MergeAllTheirs()).OnClick(a.on(func() {
					fill(ms.choices, conflict.Theirs)
				}))
				ui.PrimaryButton(locales.MergeSaveAndMarkResolved()).
					Disabled(a.when(func() bool { return ro() || resolvedCount(ms.choices) < len(ms.choices) })).
					OnClick(a.on(func() {
						a.saveMerge(t)
					}))
			})
		})
		ui.Show(a.when(func() bool { return ms.err != "" }), func() {
			ui.Text(a.text(func() string { return ms.err })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger), s.Padding(0, insetX)).Selectable()
		})
		ui.DynamicOn(live(a, func() mergeShows {
			cf := ms.cf
			switch {
			case cf.Path != path:
				return mergeShows{what: mergeLoading}
			case cf.Err != nil:
				// Before the sides: a file that failed to load has none.
				return mergeShows{what: mergeFailed}
			case !cf.Staged:
				// Resolved outside the app since the status was read, which
				// a new status read soon says.
				return mergeShows{what: mergeLoading}
			case !cf.Ours || !cf.Theirs || cf.Binary || cf.Whole:
				return mergeShows{what: mergeSides, ours: cf.Ours, theirs: cf.Theirs, binary: cf.Binary, whole: cf.Whole}
			case len(ms.choices) == 0:
				return mergeShows{what: mergeNoMarkers}
			}
			return mergeShows{what: mergeConflicts}
		}), func(m mergeShows) {
			switch m.what {
			case mergeLoading:
				loading("")
			case mergeFailed:
				errorMessage(a.text(func() string {
					if err := ms.cf.Err; err != nil {
						return errText(err)
					}
					return ""
				}))
			case mergeSides:
				a.sidesOnly(t, ms.cf)
			case mergeNoMarkers:
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(spaceL)).Children(func() {
					ui.Text(locales.MergeNoMarkersLeft()).Style(s.TextColor(s.Palette.TextMuted))
					ui.Button(locales.MergeMarkResolved()).Disabled(a.when(ro)).OnClick(a.on(func() {
						a.submit(t, write.Stage(t.s.Where(), []string{path}), nil)
					}))
				})
			case mergeConflicts:
				// git marks our side HEAD: the branch checked out says more.
				a.conflictListAs(ms, func() string {
					if head := t.s.State.Head; !head.Detached && strings.HasPrefix(head.Target, "refs/heads/") {
						return strings.TrimPrefix(head.Target, "refs/heads/")
					}
					return ""
				})
			}
		})
	})
}

// mergeShows is what the merge editor shows under its bar, made anew as
// it changes: the sides of a file merged whole by what they hold.
type mergeShows struct {
	what                        int
	ours, theirs, binary, whole bool
}

// What the merge editor shows under its bar.
const (
	mergeLoading = iota
	mergeFailed
	mergeSides
	mergeNoMarkers
	mergeConflicts
)

// resolvedCount is how many of a file's conflicts are resolved.
func resolvedCount(cs []conflict.Choice) int {
	n := 0
	for _, ch := range cs {
		if ch != conflict.Unresolved {
			n++
		}
	}
	return n
}

// conflictList is the segments of a conflicted file: the text the sides
// agree on, shortened, and each conflict with its choices.
func (a *App) conflictList(ms *mergeState) {
	a.conflictListAs(ms, func() string { return "" })
}

// segmentRow is segment i of a conflicted file in the list, as built for
// the load numbered gen: a file read again is listed anew.
type segmentRow struct{ i, gen int }

// conflictListAs is conflictList with head naming the branch checked
// out, for our side's label HEAD; "" for none.
func (a *App) conflictListAs(ms *mergeState, head func() string) {
	ui.Show(a.when(func() bool { return ms.shown == nil }), func() {
		loading("")
	}, func() {
		rows := func() []segmentRow {
			out := make([]segmentRow, len(ms.cf.Segments))
			for i := range out {
				out[i] = segmentRow{i, ms.gen}
			}
			return out
		}
		ui.List(live(a, rows), func(r segmentRow) segmentRow { return r }, func(r segmentRow, _ ui.ListRow) {
			if r.gen != ms.gen || r.i >= len(ms.shown) {
				return
			}
			s := ms.cf.Segments[r.i]
			if s.Conflict == nil {
				a.unchanged(ms, r.i, s.Text)
				return
			}
			a.conflictBlock(ms, ms.index[r.i], s.Conflict, ms.shown[r.i], head)
		}).RowLabel(func(r segmentRow) string {
			if r.gen == ms.gen && r.i < len(ms.cf.Segments) && ms.cf.Segments[r.i].Conflict != nil {
				return locales.MergeConflictNumber(ms.index[r.i] + 1)
			}
			return locales.MergeUnchangedText()
		}).Label(locales.MergeConflictsLabel()).Style(s.Grow(1))
	})
}

// unchanged shows segment i, a run of text the sides agree on: whole, or
// by its first and last lines with what it leaves out between, which a
// click shows.
func (a *App) unchanged(ms *mergeState, i int, text []byte) {
	sh := ms.shown[i]
	mono := func(t func() string) ui.Element {
		return ui.Text(t).Style(s.Font("monospace"), s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Width(s.Fill))
	}
	opened := func() bool {
		_, ok := ms.opened[i]
		return ok
	}
	ui.Show(a.when(func() bool { return sh.hidden == 0 || opened() }), func() {
		mono(a.text(func() string {
			if whole, ok := ms.opened[i]; ok {
				return whole
			}
			return sh.text
		})).Style(s.Padding(rowPadY, insetX))
	}, func() {
		ui.Column().Style(s.Padding(rowPadY, insetX), s.Width(s.Fill)).Children(func() {
			mono(func() string { return sh.text })
			clickable(mono(func() string { return locales.MergeUnchangedLines(sh.hidden) })).OnClick(a.on(func() {
				if ms.opened == nil {
					ms.opened = map[int]string{}
				}
				ms.opened[i] = openedText(text)
			}))
			mono(func() string { return sh.tail })
		})
	})
}

// result is what conflict k's choice keeps, as shown, made again only
// as the choice changes.
func (ms *mergeState) result(k int, cc *conflict.Conflict) string {
	if len(ms.results) != len(ms.choices) {
		n := len(ms.choices)
		ms.results, ms.resultOf, ms.resultMade = make([]string, n), make([]conflict.Choice, n), make([]bool, n)
	}
	if ch := ms.choices[k]; ms.resultOf[k] != ch || !ms.resultMade[k] {
		ms.resultOf[k], ms.resultMade[k] = ch, true
		ms.results[k], _ = headLines(resolvedText(cc, ch), maxShownLines)
	}
	return ms.results[k]
}

func fill(cs []conflict.Choice, ch conflict.Choice) {
	for i := range cs {
		cs[i] = ch
	}
}

func (a *App) conflictBlock(ms *mergeState, k int, cc *conflict.Conflict, shown shownSegment, head func() string) {
	// The choice of conflict k, Unresolved once the file it was made on
	// is gone.
	choiceOf := func() conflict.Choice {
		if k < len(ms.choices) {
			return ms.choices[k]
		}
		return conflict.Unresolved
	}
	ui.Column().Style(s.Padding(spaceM, insetX), s.Gap(spaceM), s.Width(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
		ui.Text(locales.MergeConflictNumber(k + 1)).Style(s.FontWeight(s.Bold))
		ui.Row().Style(s.Gap(spaceS), s.Align(s.Center)).Children(func() {
			for _, mc := range mergeChoices {
				if mc.choice == conflict.Base && !cc.HasBase {
					continue
				}
				// The choice made shows as the primary button.
				ui.DynamicOn(live(a, func() bool { return choiceOf() == mc.choice }), func(chosen bool) {
					var b ui.Element
					if chosen {
						b = ui.PrimaryButton(mc.label())
					} else {
						b = ui.Button(mc.label())
					}
					if mc.choice == conflict.Custom && shown.lines > maxEditLines {
						b.Disabled(true).Tooltip(locales.MergeEditTooLong(maxEditLines))
					}
					b.OnClick(a.on(func() {
						if k >= len(ms.choices) {
							return
						}
						if mc.choice == conflict.Custom && ms.choices[k] != conflict.Custom {
							ms.custom[k] = string(resolvedText(cc, ms.choices[k]))
						}
						ms.choices[k] = mc.choice
					}))
				})
			}
		})
		side := func(title func() string, text string) {
			ui.Column().Style(s.Grow(1), s.Basis(0), s.Gap(spaceXS)).Children(func() {
				ui.Text(title).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				ui.Text(text).Style(s.Font("monospace"), s.FontSize(textSmall)).Selectable()
			})
		}
		ui.DynamicOn(live(a, choiceOf), func(ch conflict.Choice) {
			switch ch {
			case conflict.Unresolved:
				// From the top: a side of fewer lines starts level with the others.
				ui.Row().Style(s.Gap(spaceM), s.Width(s.Fill), s.Align(s.Start)).Children(func() {
					side(a.text(func() string {
						ours := cc.OursLabel
						if h := head(); ours == "HEAD" && h != "" {
							ours = h
						}
						return locales.MergeOursSide(redact.Control(ours))
					}), shown.sides[0])
					if cc.HasBase {
						side(func() string { return locales.MergeBaseSide(redact.Control(cc.BaseLabel)) }, shown.sides[1])
					}
					side(func() string { return locales.MergeTheirsSide(redact.Control(cc.TheirsLabel)) }, shown.sides[2])
				})
			case conflict.Custom:
				ui.TextArea(field(a, &ms.custom[k])).Lines(3, 20).Style(s.Font("monospace"), s.FontSize(textSmall)).Label(locales.MergeResultOfConflict(k + 1))
			default:
				// Once chosen, the sides give way to what the choice keeps;
				// the buttons above still change it.
				side(func() string { return locales.MergeResultOfConflict(k + 1) }, ms.result(k, cc))
			}
		})
	})
}

// resolvedText is what choice keeps of a conflict; the ours side when
// nothing is chosen yet, as a start to edit.
func resolvedText(cc *conflict.Conflict, ch conflict.Choice) []byte {
	if ch == conflict.Unresolved || ch == conflict.Custom {
		ch = conflict.Ours
	}
	out, _ := conflict.Resolve([]conflict.Segment{{Conflict: cc}}, []conflict.Choice{ch}, nil)
	return out
}

// compact shows unchanged text around conflicts: a short run whole, a long
// one by its first and last lines, with how many it leaves out between.
func compact(text []byte) (head string, hidden int, tail string) {
	return compactTo(text, 3, 7)
}

// compactTo is text whole up to limit lines; past it, its first and
// last keep lines and how many it leaves out between.
func compactTo(text []byte, keep, limit int) (head string, hidden int, tail string) {
	lines := bytes.SplitAfter(text, []byte{'\n'})
	if len(lines) > 0 && len(lines[len(lines)-1]) == 0 {
		lines = lines[:len(lines)-1]
	}
	if len(lines) <= limit {
		return strings.TrimSuffix(redact.Control(string(text)), "\n"), 0, ""
	}
	first := bytes.Join(lines[:keep], nil)
	last := bytes.Join(lines[len(lines)-keep:], nil)
	return strings.TrimSuffix(redact.Control(string(first)), "\n"), len(lines) - 2*keep, strings.TrimSuffix(redact.Control(string(last)), "\n")
}

// openedText is a run of unchanged text opened whole, up to
// maxOpenedLines; past it, its first and last lines with the count of
// those left out, which keeps in view the lines by the conflicts.
func openedText(text []byte) string {
	head, hidden, tail := compactTo(text, maxOpenedLines/2, maxOpenedLines)
	if hidden == 0 {
		return head
	}
	return head + "\n" + locales.MergeMoreLines(hidden) + "\n" + tail
}

func (a *App) saveMerge(t *tab) {
	ms := &t.merge
	custom := make([][]byte, len(ms.custom))
	for i, s := range ms.custom {
		custom[i] = []byte(s)
	}
	data, err := conflict.Resolve(ms.cf.Segments, ms.choices, custom)
	if err == nil {
		var op write.Op
		op, err = write.Resolve(t.s.Where(), ms.path, data, ms.cf.Seen)
		if err == nil {
			t.cv.keepChosen()
			_, err = t.s.Submit(op)
		}
	}
	ms.err = ""
	if err != nil {
		ms.err = errText(err)
	}
}

// sidesOnly resolves a file that cannot be merged line by line: binary,
// or deleted on one side.
func (a *App) sidesOnly(t *tab, cf session.ConflictFile) {
	ro := a.when(func() bool { return t.s.Queue == nil })
	paths := []string{cf.Path}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(spaceL)).Children(func() {
		var what string
		switch {
		case !cf.Ours:
			what = locales.MergeDeletedHere()
		case !cf.Theirs:
			what = locales.MergeDeletedThere()
		case cf.Whole:
			what = locales.MergeWholeBothSides()
		default:
			what = locales.MergeBinaryBothSides()
		}
		ui.Text(what).Style(s.TextColor(s.Palette.TextMuted))
		ui.Row().Style(s.Gap(spaceM)).Children(func() {
			for _, sd := range []struct {
				label  func() string
				side   write.Side
				exists bool
			}{{locales.MergeTakeOurs, write.OurSide, cf.Ours}, {locales.MergeTakeTheirs, write.TheirSide, cf.Theirs}} {
				label := sd.label()
				if !sd.exists {
					label = locales.MergeDeleteIt()
				}
				ui.Button(label).Disabled(ro).OnClick(a.on(func() {
					t.cv.keepChosen()
					w := t.s.Where()
					if sd.exists {
						op, err := write.TakeSide(w, paths, sd.side)
						a.submit(t, op, err)
					} else {
						op, err := write.RemoveConflicted(w, paths)
						a.submit(t, op, err)
					}
				}))
			}
		})
	})
}

// takeBoth resolves every conflict in path keeping both sides, ours
// first.
func (a *App) takeBoth(t *tab, path string) {
	t.s.LoadConflict(path, func(cf session.ConflictFile) {
		err := cf.Err
		if err == nil && (cf.Binary || cf.Segments == nil) {
			err = errors.New(locales.MergeNotLineByLine(path))
		}
		if err == nil {
			cs := make([]conflict.Choice, conflict.Count(cf.Segments))
			fill(cs, conflict.OursThenTheirs)
			var data []byte
			if data, err = conflict.Resolve(cf.Segments, cs, nil); err == nil {
				var op write.Op
				op, err = write.Resolve(t.s.Where(), path, data, cf.Seen)
				a.submit(t, op, err)
				return
			}
		}
		a.notice = errText(err)
	})
}

// operationBar shows an operation that stopped part way, and what can be
// done about it.
func (a *App) operationBar(t *tab) {
	a.keep(func() {
		t.seq.settle(t)
		if st := t.s.State.Status; st != nil && st.Unmerged() == 0 && t.merge.path != "" && t.cv.model != nil && t.cv.model.st == st {
			// Nothing left to resolve, as the list, built off the main thread,
			// shows too: the conflict last shown, which can be tens of
			// megabytes, goes.
			t.merge.drop()
		}
	})
	ui.DynamicOn(live(a, func() repo.Operation {
		switch op := t.s.State.Operation; op {
		case repo.Merge, repo.Rebase, repo.CherryPick, repo.Revert, repo.Am:
			return op
		}
		return ""
	}), func(op repo.Operation) {
		if op != "" {
			a.operationRow(t, op)
		}
	})
}

// operationRow is the bar of operation op, stopped part way.
func (a *App) operationRow(t *tab, op repo.Operation) {
	ro := func() bool { return t.s.Queue == nil || t.seq.busy() }
	conflicts := func() int {
		if st := t.s.State.Status; st != nil {
			return st.Unmerged()
		}
		return 0
	}
	name := string(op)
	// The catalog selects on the operation, and a select case is a word.
	opKey := name
	if op == repo.CherryPick {
		opKey = "cherryPick"
	}
	ui.Row().Style(s.Padding(barPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
		ui.Text(a.text(func() string {
			if n := conflicts(); n > 0 {
				return locales.MergeStoppedConflicts(opKey, n)
			}
			return locales.MergeStopped(opKey)
		})).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.Grow(1))
		ui.Button(locales.MergeContinue()).Disabled(a.when(func() bool { return ro() || conflicts() > 0 })).OnClick(a.on(func() {
			o, err := write.Sequence(t.s.Where(), name, write.Continue)
			a.submitSequence(t, o, err, false)
		}))
		if op != repo.Merge {
			ui.Button(locales.MergeSkip()).Disabled(a.when(ro)).OnClick(a.on(func() {
				o, err := write.Sequence(t.s.Where(), name, write.Skip)
				a.submitSequence(t, o, err, false)
			}))
		}
		ui.Button(locales.MergeAbortEllipsis()).Disabled(a.when(ro)).OnClick(a.on(func() {
			o, err := write.Sequence(t.s.Where(), name, write.Abort)
			if err != nil {
				a.notice = errText(err)
				return
			}
			a.confirm = confirmState{open: true, title: locales.MergeAbortTitle(opKey),
				message: locales.MergeAbortMessage(),
				button:  locales.MergeAbort(), run: func() {
					// Ended meanwhile, in a terminal: nothing is left to
					// abort, and the bar has gone.
					if t.s.State.Operation == op {
						a.submitSequence(t, o, nil, true)
					}
				}}
		}))
	})
}

// seqState is the continue, skip or abort of a stopped operation asked
// last: until it ends and the status is read again, the bar asks no
// other, or a second click would skip the next commit too. A step that
// failed is waited for as well: git exits 1 when the next commit
// conflicts, which is how a rebase usually stops again.
type seqState struct {
	// entry logs it; nil when there is none to wait for.
	entry *session.LogEntry
	// op is the operation it was asked of; abort marks an abort.
	op    repo.Operation
	abort bool
}

// busy reports whether the bar waits for the step asked last: it runs,
// or it ended and the state was not read since (settle).
func (s *seqState) busy() bool {
	return s.entry != nil
}

// settle lets the step asked last go once the state was read after it
// ended, which a status read after then says: the state read after a
// write ends may be handed over before or after the write's own end is,
// so neither the order of the two nor the status changing tells. An
// abort git refused because the operation had ended elsewhere meanwhile
// is no failure to tell of: the bar sees it is over.
func (s *seqState) settle(t *tab) {
	e := s.entry
	if e == nil || e.Running || t.s.State.Refreshed.Before(e.Ended) {
		return
	}
	if e.Err != nil && s.abort && t.s.State.Operation != s.op {
		t.failSeen = e
	}
	*s = seqState{}
}

// unread is an abort that failed, the state not read since: whether it
// failed for want of an operation to abort is not known yet.
func (s *seqState) unread(t *tab) *session.LogEntry {
	if e := s.entry; e != nil && s.abort && !e.Running && e.Err != nil && t.s.State.Refreshed.Before(e.Ended) {
		return e
	}
	return nil
}

// submitSequence submits a continue, skip or abort, one at a time.
func (a *App) submitSequence(t *tab, op write.Op, err error, abort bool) {
	if err != nil {
		a.notice = errText(err)
		return
	}
	if _, err := t.s.Submit(op); err != nil {
		a.notice = errText(err)
		return
	}
	t.seq = seqState{entry: lastEntry(t), op: t.s.State.Operation, abort: abort}
}

// mergeDialog asks how to merge a branch, after showing what it would
// do.
type mergeDialog struct {
	open    bool
	t       *tab
	what    string
	mode    int
	preview *session.MergePreview
	err     string
}

func (a *App) openMerge(t *tab, what string) {
	a.mergeUI = mergeDialog{open: true, t: t, what: what}
	d := &a.mergeUI
	t.s.PreviewMerge(what, func(p session.MergePreview, err error) {
		if d.t != t || d.what != what {
			return
		}
		d.preview = &p
		if err != nil {
			d.err = errText(err)
		}
	})
}

var mergeModes = []write.MergeMode{write.MergeDefault, write.MergeFFOnly, write.MergeNoFF, write.MergeSquash}

// mergeModeNames name mergeModes, in their order.
var mergeModeNames = []func() string{locales.MergeModeFastForward, locales.MergeModeFastForwardOnly, locales.MergeModeMergeCommit, locales.MergeModeSquash}

// mergeFileRows are the files of a merge preview shown before the list
// scrolls.
const mergeFileRows = 10

func (a *App) mergeDialogView() {
	d := &a.mergeUI
	a.modal(&d.open, func(ui.Element) {
		t := d.t
		if t == nil {
			return
		}
		into := func() string {
			if head := t.s.State.Head; !head.Detached {
				return strings.TrimPrefix(head.Target, "refs/heads/")
			}
			return "HEAD"
		}
		dialogBox().Style(s.Width(dialogMedium)).Children(func() {
			ui.Text(a.text(func() string {
				return locales.MergeDialogTitle(redact.Control(strings.TrimPrefix(d.what, "refs/heads/")), redact.Control(into()))
			})).Style(s.FontWeight(s.Bold))
			ui.Row().Style(s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				name := ui.Text(locales.MergeMode())
				a.choice(&d.mode, []int{0, 1, 2, 3}, func(i int) string { return mergeModeNames[i]() }).LabelledBy(name)
			})
			const (
				previewFailed = iota
				previewWorking
				previewUpToDate
				previewClean
				previewConflicts
			)
			ui.DynamicOn(live(a, func() int {
				switch p := d.preview; {
				case d.err != "":
					return previewFailed
				case p == nil:
					return previewWorking
				case p.UpToDate:
					return previewUpToDate
				case len(p.Conflicts) == 0:
					return previewClean
				}
				return previewConflicts
			}), func(what int) {
				switch what {
				case previewFailed:
					ui.Text(a.text(func() string { return d.err })).Style(s.TextColor(s.Palette.Danger)).Selectable()
				case previewWorking:
					ui.Row().Style(s.Gap(spaceM), s.Align(s.Center)).Children(func() {
						ui.Spinner().Label(locales.MergeWorkingOut())
						ui.Text(locales.MergeWorkingOut()).Style(s.TextColor(s.Palette.TextMuted))
					})
				case previewUpToDate:
					ui.Text(locales.MergeUpToDate()).Style(s.TextColor(s.Palette.TextMuted))
				case previewClean:
					ui.Text(a.text(func() string { return locales.MergeCleanly(len(d.preview.BothChanged)) })).Style(s.TextColor(s.Palette.TextMuted))
				default:
					ui.Text(a.text(func() string { return locales.MergeWillConflict(len(d.preview.Conflicts)) })).Style(s.TextColor(s.Palette.Warning))
				}
			})
			files := func() []string {
				if p := d.preview; p != nil {
					return p.BothChanged
				}
				return nil
			}
			ui.Show(a.when(func() bool { return len(files()) > 0 }), func() {
				ui.List(live(a, files), func(f string) string { return f }, func(f string, _ ui.ListRow) {
					conflicts := d.preview != nil && slices.Contains(d.preview.Conflicts, f)
					ui.Row().Style(s.Padding(rowPadY, insetX), s.Gap(spaceM), s.Width(s.Fill)).Children(func() {
						fileIcon(f, plainInk())
						shown, _ := showPath(f)
						pathLabel(shown).Style(s.Font("monospace"), s.FontSize(textSmall), s.Grow(1))
						if conflicts {
							ui.Text(locales.MergeFileConflicts()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning))
						} else {
							ui.Text(locales.MergeFileMerges()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
						}
					})
				}).RowLabel(func(f string) string { return f }).
					Label(locales.MergeFilesLabel()).
					Style(s.Width(s.Fill), s.Height(live(a, func() float32 { return float32(min(len(files()), mergeFileRows) * rowHeight) })))
			})
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() {
					d.open = false
				}))
				ui.PrimaryButton(locales.MergeMerge()).Disabled(a.when(func() bool {
					p := d.preview
					return t.s.Queue == nil || p != nil && p.UpToDate
				})).OnClick(a.on(func() {
					op, err := write.Merge(t.s.Where(), d.what, mergeModes[d.mode], t.s.Seen())
					a.submit(t, op, err)
					d.open = false
				}))
			})
		})
	})
}

// conflictMenu adds what resolves conflicted files whole to their menu.
func (a *App) conflictMenu(menu *ui.Menu, t *tab, m *changeModel, es []int32) {
	ro := t.s.Queue == nil || len(es) == 0
	w := t.s.Where()
	// A side that deleted a file is taken by deleting it.
	split := func(side write.Side) (take, remove []string) {
		for _, e := range es {
			x, y := m.st.XY(int(e))
			gone := x == 'D'
			if side == write.TheirSide {
				gone = y == 'D'
			}
			p := string(m.st.Path(int(e)))
			if gone {
				remove = append(remove, p)
			} else {
				take = append(take, p)
			}
		}
		return take, remove
	}
	for _, sd := range []struct {
		label func(count int) string
		side  write.Side
	}{{locales.MergeTakeOursFor, write.OurSide}, {locales.MergeTakeTheirsFor, write.TheirSide}} {
		menu.Item(sd.label(len(es))).Disabled(ro).OnClick(a.on(func() {
			take, remove := split(sd.side)
			if len(take) > 0 {
				op, err := write.TakeSide(w, take, sd.side)
				a.submit(t, op, err)
			}
			if len(remove) > 0 {
				op, err := write.RemoveConflicted(w, remove)
				a.submit(t, op, err)
			}
		}))
	}
	if len(es) == 1 {
		p := string(m.st.Path(int(es[0])))
		menu.Item(locales.MergeTakeBoth()).Disabled(ro).OnClick(a.on(func() { a.takeBoth(t, p) }))
	}
	tool, toolCmd, toolPath := "", "", ""
	if r := t.s.Repo; r != nil {
		tool, _ = r.Config().Get("merge.guitool")
		if tool == "" {
			tool, _ = r.Config().Get("merge.tool")
		}
		toolCmd, _ = r.Config().Get("mergetool." + tool + ".cmd")
		toolPath, _ = r.Config().Get("mergetool." + tool + ".path")
	}
	menu.Item(locales.MergeOpenInTool()).Disabled(ro || tool == "").OnClick(a.on(func() {
		if write.TerminalTool(tool, toolCmd, toolPath) {
			a.notice = locales.MergeTerminalTool(tool)
			return
		}
		var paths []string
		for _, e := range es {
			paths = append(paths, string(m.st.Path(int(e))))
		}
		op, err := write.MergeTool(w, paths, tool)
		a.submit(t, op, err)
	}))
	menu.Separator()
}
