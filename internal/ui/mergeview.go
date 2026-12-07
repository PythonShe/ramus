package ui

import (
	"bytes"
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/conflict"
	"ramus/internal/git/redact"
	"ramus/internal/git/repo"
	"ramus/internal/git/status"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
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
	list    ui.ListState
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
	a.loadMerge(t, path)
	cf := ms.cf
	ro := t.s.Queue == nil
	w := t.s.Where()
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(barPadY, insetX), style.MinHeight(barHeight), style.Gap(spaceM), style.Align(style.Center)).Children(func() {
			shown, _ := showPath(path)
			pathLabel(shown).Style(style.FontWeight(style.Bold), style.Grow(1))
			if cf.Path != path || ms.loading && cf.Segments == nil {
				return
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if n := len(ms.choices); n > 0 {
				done := 0
				for _, ch := range ms.choices {
					if ch != conflict.Unresolved {
						done++
					}
				}
				ui.Text(locales.MergeResolvedCount(done, n)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
				ui.Button(locales.MergeAllOurs()).OnClick(func() {
					fill(ms.choices, conflict.Ours)
				})
				ui.Button(locales.MergeAllTheirs()).OnClick(func() {
					fill(ms.choices, conflict.Theirs)
				})
				ui.PrimaryButton(locales.MergeSaveAndMarkResolved()).Disabled(ro || done < n).OnClick(func() {
					a.saveMerge(t)
				})
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ms.err != "" {
			ui.Text(ms.err).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger), style.Padding(0, insetX)).Selectable()
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case cf.Path != path:
			loading("")
			return
		case cf.Err != nil:
			// Before the sides: a file that failed to load has none.
			errorMessage(errText(cf.Err))
			return
		case !cf.Staged:
			// Resolved outside the app since the status was read, which
			// a new status read soon says.
			loading("")
			return
		case !cf.Ours || !cf.Theirs || cf.Binary || cf.Whole:
			a.sidesOnly(t, cf)
			return
		case len(ms.choices) == 0:
			ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(spaceL)).Children(func() {
				ui.Text(locales.MergeNoMarkersLeft()).Style(style.TextColor(style.Palette.TextMuted))
				ui.Button(locales.MergeMarkResolved()).Disabled(ro).OnClick(func() {
					a.submit(t, write.Stage(w, []string{path}), nil)
				})
			})
			return
		}
		// git marks our side HEAD: the branch checked out says more.
		ours := ""
		if head := t.s.State.Head; !head.Detached && strings.HasPrefix(head.Target, "refs/heads/") {
			ours = strings.TrimPrefix(head.Target, "refs/heads/")
		}
		a.conflictListAs(ms, ours)
	})
}

// conflictList is the segments of a conflicted file: the text the sides
// agree on, shortened, and each conflict with its choices.
func (a *App) conflictList(ms *mergeState) { a.conflictListAs(ms, "") }

// conflictListAs is conflictList with head naming the branch checked
// out, for our side's label HEAD; "" for none.
func (a *App) conflictListAs(ms *mergeState, head string) {
	segs := ms.cf.Segments
	if ms.shown == nil {
		loading("")
		return
	}
	ms.list.Label = func(i int) string {
		if segs[i].Conflict != nil {
			return locales.MergeConflictNumber(ms.index[i] + 1)
		}
		return locales.MergeUnchangedText()
	}
	// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
	ui.List(&ms.list, len(segs), func(i int) {
		s := segs[i]
		if s.Conflict == nil {
			unchanged(ms, i, s.Text)
			return
		}
		a.conflictBlock(ms, ms.index[i], s.Conflict, ms.shown[i], head)
	}).Label(locales.MergeConflictsLabel()).Style(style.Grow(1))
}

// unchanged shows segment i, a run of text the sides agree on: whole, or
// by its first and last lines with what it leaves out between, which a
// click shows.
func unchanged(ms *mergeState, i int, text []byte) {
	sh := ms.shown[i]
	mono := func(s string) ui.Element {
		return ui.Text(s).Style(style.Font("monospace"), style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Width(style.Fill))
	}
	whole, opened := ms.opened[i]
	if sh.hidden == 0 || opened {
		if !opened {
			whole = sh.text
		}
		mono(whole).Padding(rowPadY, insetX)
		return
	}
	ui.Column().Style(style.Padding(rowPadY, insetX), style.Width(style.Fill)).Children(func() {
		mono(sh.text)
		// TODO(mygo 1.0): this handler changes ms.opened, ms.opened[i], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		clickable(mono(locales.MergeUnchangedLines(sh.hidden))).OnClick(func() {
			if ms.opened == nil {
				ms.opened = map[int]string{}
			}
			ms.opened[i] = openedText(text)
		})
		mono(sh.tail)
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

func (a *App) conflictBlock(ms *mergeState, k int, cc *conflict.Conflict, shown shownSegment, head string) {
	ui.Column().Style(style.Padding(spaceM, insetX), style.Gap(spaceM), style.Width(style.Fill), style.Background(style.Palette.Surface)).Children(func() {
		ui.Text(locales.MergeConflictNumber(k + 1)).Style(style.FontWeight(style.Bold))
		ui.Row().Style(style.Gap(spaceS), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, mc := range mergeChoices {
				if mc.choice == conflict.Base && !cc.HasBase {
					continue
				}
				var b ui.Element
				if ms.choices[k] == mc.choice {
					b = ui.PrimaryButton(mc.label())
				} else {
					b = ui.Button(mc.label())
				}
				if mc.choice == conflict.Custom && shown.lines > maxEditLines {
					b.Disabled(true).Tooltip(locales.MergeEditTooLong(maxEditLines))
				}
				if b.Clicked() {
					if mc.choice == conflict.Custom && ms.choices[k] != conflict.Custom {
						ms.custom[k] = string(resolvedText(cc, ms.choices[k]))
					}
					ms.choices[k] = mc.choice
				}
			}
		})
		side := func(title string, text string) {
			ui.Column().Style(style.Grow(1), style.Basis(0), style.Gap(spaceXS)).Children(func() {
				ui.Text(title).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				ui.Text(text).Style(style.Font("monospace"), style.FontSize(textSmall)).Selectable()
			})
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch ms.choices[k] {
		case conflict.Unresolved:
			ours := cc.OursLabel
			if ours == "HEAD" && head != "" {
				ours = head
			}
			// From the top: a side of fewer lines starts level with the others.
			ui.Row().Style(style.Gap(spaceM), style.Width(style.Fill), style.Align(style.Start)).Children(func() {
				side(locales.MergeOursSide(redact.Control(ours)), shown.sides[0])
				if cc.HasBase {
					side(locales.MergeBaseSide(redact.Control(cc.BaseLabel)), shown.sides[1])
				}
				side(locales.MergeTheirsSide(redact.Control(cc.TheirsLabel)), shown.sides[2])
			})
		case conflict.Custom:
			// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep ms.custom[k] in a *ui.Signal and pass it
			ui.TextArea(&ms.custom[k]).Lines(3, 20).Style(style.Font("monospace"), style.FontSize(textSmall)).Label(locales.MergeResultOfConflict(k + 1))
		default:
			// Once chosen, the sides give way to what the choice keeps;
			// the buttons above still change it.
			side(locales.MergeResultOfConflict(k+1), ms.result(k, cc))
		}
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
	ro := t.s.Queue == nil
	w := t.s.Where()
	paths := []string{cf.Path}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(spaceL)).Children(func() {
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
		ui.Text(what).Style(style.TextColor(style.Palette.TextMuted))
		ui.Row().Style(style.Gap(spaceM)).Children(func() {
			for _, s := range []struct {
				label  func() string
				side   write.Side
				exists bool
			}{{locales.MergeTakeOurs, write.OurSide, cf.Ours}, {locales.MergeTakeTheirs, write.TheirSide, cf.Theirs}} {
				label := s.label()
				if !s.exists {
					label = locales.MergeDeleteIt()
				}
				ui.Button(label).Disabled(ro).OnClick(func() {
					t.cv.keepChosen()
					if s.exists {
						op, err := write.TakeSide(w, paths, s.side)
						a.submit(t, op, err)
					} else {
						op, err := write.RemoveConflicted(w, paths)
						a.submit(t, op, err)
					}
				})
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
	t.seq.settle(t)
	if st := t.s.State.Status; st != nil && st.Unmerged() == 0 && t.merge.path != "" && t.cv.model != nil && t.cv.model.st == st {
		// Nothing left to resolve, as the list, built off the main thread,
		// shows too: the conflict last shown, which can be tens of
		// megabytes, goes.
		t.merge.drop()
	}
	op := t.s.State.Operation
	switch op {
	case repo.Merge, repo.Rebase, repo.CherryPick, repo.Revert, repo.Am:
	default:
		return
	}

	ro := t.s.Queue == nil
	conflicts := 0
	if st := t.s.State.Status; st != nil {
		conflicts = st.Unmerged()
	}
	w := t.s.Where()
	name := string(op)
	// The catalog selects on the operation, and a select case is a word.
	opKey := name
	if op == repo.CherryPick {
		opKey = "cherryPick"
	}
	ro = ro || t.seq.busy()
	ui.Row().Style(style.Padding(barPadY, insetX), style.Gap(spaceM), style.Align(style.Center), style.Background(style.Palette.Surface)).Children(func() {
		what := locales.MergeStopped(opKey)
		if conflicts > 0 {
			what = locales.MergeStoppedConflicts(opKey, conflicts)
		}
		ui.Text(what).Style(style.FontWeight(style.Bold), style.SingleLine(true), style.Grow(1))
		ui.Button(locales.MergeContinue()).Disabled(ro || conflicts > 0).OnClick(func() {
			o, err := write.Sequence(w, name, write.Continue)
			a.submitSequence(t, o, err, false)
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if op != repo.Merge {
			ui.Button(locales.MergeSkip()).Disabled(ro).OnClick(func() {
				o, err := write.Sequence(w, name, write.Skip)
				a.submitSequence(t, o, err, false)
			})
		}
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ui.Button(locales.MergeAbortEllipsis()).Disabled(ro).Clicked() {
			o, err := write.Sequence(w, name, write.Abort)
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
		}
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

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// mergeDialog asks how to merge a branch, after showing what it would
// do.
type mergeDialog struct {
	open    bool
	t       *tab
	what    string
	mode    int
	preview *session.MergePreview
	err     string
	list    ui.ListState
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
	c := ui.Current()
	d := &a.mergeUI
	if !d.open || d.t == nil {
		return
	}
	th := c.Theme()
	t := d.t
	head := t.s.State.Head
	into := "HEAD"
	if !head.Detached {
		into = strings.TrimPrefix(head.Target, "refs/heads/")
	}
	a.modal(&d.open, func() {
		dialogBox().Style(style.Width(dialogMedium)).Children(func() {
			ui.Text(locales.MergeDialogTitle(redact.Control(strings.TrimPrefix(d.what, "refs/heads/")), redact.Control(into))).Style(style.FontWeight(style.Bold))
			ui.Row().Style(style.Gap(spaceM), style.Align(style.Center)).Children(func() {
				name := ui.Text(locales.MergeMode())
				choice(&d.mode, []int{0, 1, 2, 3}, func(i int) string { return mergeModeNames[i]() }).LabelledBy(name)
			})
			p := d.preview
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case d.err != "":
				ui.Text(d.err).Style(style.TextColor(style.Palette.Danger)).Selectable()
			case p == nil:
				ui.Row().Style(style.Gap(spaceM), style.Align(style.Center)).Children(func() {
					ui.Spinner().Label(locales.MergeWorkingOut())
					ui.Text(locales.MergeWorkingOut()).Style(style.TextColor(style.Palette.TextMuted))
				})
			case p.UpToDate:
				ui.Text(locales.MergeUpToDate()).Style(style.TextColor(style.Palette.TextMuted))
			case len(p.Conflicts) == 0:
				ui.Text(locales.MergeCleanly(len(p.BothChanged))).Style(style.TextColor(style.Palette.TextMuted))
			default:
				ui.Text(locales.MergeWillConflict(len(p.Conflicts))).Style(style.TextColor(style.Palette.Warning))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p != nil && len(p.BothChanged) > 0 {
				conflicts := map[string]bool{}
				for _, f := range p.Conflicts {
					conflicts[f] = true
				}
				files := p.BothChanged
				d.list.Label = func(i int) string { return files[i] }
				// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
				// TODO(mygo 1.0): .Height(float32(min(len(files), mergeFileRows) * rowHeight)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.List(&d.list, len(files), func(i int) {
					ui.Row().Style(style.Padding(rowPadY, insetX), style.Gap(spaceM), style.Width(style.Fill)).Children(func() {
						fileIcon(files[i], plainInk(th))
						shown, _ := showPath(files[i])
						pathLabel(shown).Style(style.Font("monospace"), style.FontSize(textSmall), style.Grow(1))
						if conflicts[files[i]] {
							ui.Text(locales.MergeFileConflicts()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Warning))
						} else {
							ui.Text(locales.MergeFileMerges()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
						}
					})
				}).Label(locales.MergeFilesLabel()).Style(style.Width(style.Fill), style.Height(float32(min(len(files), mergeFileRows)*rowHeight)))
			}
			ui.Row().Style(style.Gap(spaceM)).Children(func() {
				ui.Spacer()
				// TODO(mygo 1.0): this handler changes d.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.CommonCancel()).OnClick(func() {
					d.open = false
				})
				ui.PrimaryButton(locales.MergeMerge()).Disabled(t.s.Queue == nil || p != nil && p.UpToDate).OnClick(func() {
					op, err := write.Merge(t.s.Where(), d.what, mergeModes[d.mode], t.s.Seen())
					a.submit(t, op, err)
					d.open = false
				})
			})
		})
	})
}

// conflictMenu adds what resolves conflicted files whole to their menu.
func (a *App) conflictMenu(menu *ui.Menu, t *tab, m *changeModel, es []int32, act *func()) {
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
	for _, s := range []struct {
		label func(count int) string
		side  write.Side
	}{{locales.MergeTakeOursFor, write.OurSide}, {locales.MergeTakeTheirsFor, write.TheirSide}} {
		if menu.Item(s.label(len(es))).Disabled(ro).Chosen() {
			*act = func() {
				take, remove := split(s.side)
				if len(take) > 0 {
					op, err := write.TakeSide(w, take, s.side)
					a.submit(t, op, err)
				}
				if len(remove) > 0 {
					op, err := write.RemoveConflicted(w, remove)
					a.submit(t, op, err)
				}
			}
		}
	}
	if len(es) == 1 {
		p := string(m.st.Path(int(es[0])))
		if menu.Item(locales.MergeTakeBoth()).Disabled(ro).Chosen() {
			*act = func() { a.takeBoth(t, p) }
		}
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
	if menu.Item(locales.MergeOpenInTool()).Disabled(ro || tool == "").Chosen() {
		*act = func() {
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
		}
	}
	menu.Separator()
}
