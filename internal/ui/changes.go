package ui

import (
	"context"
	"encoding/hex"
	"path"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/conflict"
	"ramus/internal/git/diff"
	"ramus/internal/git/redact"
	"ramus/internal/git/repo"
	"ramus/internal/git/status"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// changesState is a tab's changes list.
type changesState struct {
	model *changeModel
	// building is set while a model is made off the main thread; built*
	// are what the last one asked for.
	building    bool
	builtFor    *status.Status
	builtFilter string
	builtTree   bool
	builtOpen   int
	// builtFolders is the foldersGen the last model was built with.
	builtFolders int
	filter       string
	mode         int // modeList, modeTree or modeReview
	// closed are the folders of the tree the user closed; the others
	// are open. openGen counts its changes.
	closed  map[openKey]bool
	openGen int
	// chosen is the index of the row chosen in the model's rows, -1 none;
	// scroll is where the list is to scroll once it shows, as a file
	// found or chosen in place of one staged asks.
	chosen int
	scroll struct {
		i     int
		align s.Alignment
		set   bool
	}
	// scrolled is where the list is scrolled, kept here as the list is
	// made again each time its page shows.
	scrolled *ui.ScrollState
	// want is the path of a file to choose once the list is built: one
	// chosen when the app last ran.
	want string
	// keep is the place of the file chosen when it was staged, unstaged
	// or resolved: once it has left its section, the file now in its
	// place there is chosen, so the next can be staged in turn.
	keep keptPlace
	// picked are the rows picked, by key: those an action from one of
	// them acts on.
	picked  *ui.Set[rowKey]
	confirm confirmState
	diff    diffState
	// lines are the lines each change adds and deletes, counted for the
	// status countFor asked, with the files of the untracked folders
	// countDirs listed, those open at openGen countGen; asked and done
	// number the counts asked for and the last handed over, and
	// foldersGen counts the listings, for the model. totals adds the
	// counts up by section, for the model and the count totalsFor names.
	lines       session.ChangeLines
	countFor    *status.Status
	countGen    int
	countDirs   []string
	asked, done int
	foldersGen  int
	totals      [sections]diff.Lines
	// sums are, per section, the running sum of the counts of its files
	// in order, a folder's total being the difference across its range.
	sums      [sections][]lineSum
	totalsFor struct {
		m  *changeModel
		st *status.Status
	}
	// marking are the files a Mark Resolved is reading, joined, and the
	// repository it reads them in: a second Enter while it reads asks
	// nothing more. A repository closed meanwhile never answers, so the
	// guard holds only while marking.in is still the session's; nor does
	// a read the view's leaving stopped, so leaving clears it.
	marking struct {
		paths string
		in    *repo.Repository
	}
}

// leaveMarking forgets a Mark Resolved whose reads the view's leaving
// stopped: they are never answered, and the files are read again on the
// next.
func (cv *changesState) leaveMarking() {
	cv.marking.paths, cv.marking.in = "", nil
}

// leaveCount forgets a count still running when its view is left, which
// stops it, so that it runs again when the view is shown.
func (cv *changesState) leaveCount() {
	if cv.done != cv.asked {
		cv.countFor = nil
	}
}

// countLines counts the lines of the changes of the status last read,
// and lists the files of its untracked folders open: once per status,
// and again when a folder not listed opens.
func (cv *changesState) countLines(t *tab) {
	st := t.s.State.Status
	if st == nil {
		return
	}
	if st == cv.countFor && cv.countGen == cv.openGen {
		return
	}
	dirs := cv.openFolders(st)
	if st == cv.countFor {
		cv.countGen = cv.openGen
		if !slices.ContainsFunc(dirs, func(d string) bool { return !slices.Contains(cv.countDirs, d) }) {
			return // a folder closed, or one listed before opened again
		}
	}
	cv.countFor, cv.countGen, cv.countDirs = st, cv.openGen, dirs
	cv.asked++
	n := cv.asked
	t.s.CountChanges(st, dirs, func(l session.ChangeLines) {
		// The model is made again with the files listed, or, for a file
		// still wanted, to look for it once more.
		if len(l.Folders) > 0 || len(cv.lines.Folders) > 0 || cv.want != "" {
			cv.foldersGen++
		}
		cv.lines, cv.done = l, n
	})
}

// openFolders are the untracked folders of st not closed.
func (cv *changesState) openFolders(st *status.Status) []string {
	var out []string
	for i := range st.Len() {
		if untrackedFolder(st, i) {
			if p := string(st.Path(i)); !cv.closed[openKey{secUnstaged, p}] {
				out = append(out, p)
			}
		}
	}
	return out
}

// entryLines is the count of entry i of st in sec: from the count of
// st, or, while that is counted, by path from the count before.
func (cv *changesState) entryLines(st *status.Status, i int, sec section) diff.Lines {
	l := &cv.lines
	if l.For == nil || sec == secConflicts {
		return diff.Lines{}
	}
	var staged, unstaged diff.Lines
	if l.For == st {
		staged, unstaged = l.Staged[i], l.Unstaged[i]
	} else {
		staged, unstaged = l.Find(st.Path(i))
	}
	if sec == secStaged {
		return staged
	}
	return unstaged
}

// lineSum is lines added and deleted, summed.
type lineSum struct{ added, deleted uint32 }

// sum adds up the counts of m's files once per model and count, for
// sectionLines and folderLines.
func (cv *changesState) sum(m *changeModel) {
	if cv.totalsFor.m == m && cv.totalsFor.st == cv.lines.For {
		return
	}
	cv.totalsFor.m, cv.totalsFor.st = m, cv.lines.For
	for s := range sections {
		cv.totals[s] = diff.Lines{}
		sums := cv.sums[s][:0]
		if m.tree {
			sums = append(sums, lineSum{})
		}
		for _, i := range m.files[s] {
			cv.totals[s].Add(cv.entryLines(m.st, int(i), s))
			if m.tree {
				sums = append(sums, lineSum{cv.totals[s].Added, cv.totals[s].Deleted})
			}
		}
		cv.sums[s] = sums
	}
}

// sectionLines adds up the counts of sec's files in m.
func (cv *changesState) sectionLines(m *changeModel, sec section) diff.Lines {
	cv.sum(m)
	return cv.totals[sec]
}

// folderLines adds up the counts of the files of sec in folder dir of
// m's tree.
func (cv *changesState) folderLines(m *changeModel, sec section, dir string) lineSum {
	cv.sum(m)
	sums := cv.sums[sec]
	lo, hi := m.folderRange(sec, dir)
	if len(sums) != len(m.files[sec])+1 {
		return lineSum{}
	}
	return lineSum{sums[hi].added - sums[lo].added, sums[hi].deleted - sums[lo].deleted}
}

// toggleFolder opens a folder of the tree closed, or closes it.
func (cv *changesState) toggleFolder(key openKey) {
	if cv.closed[key] {
		delete(cv.closed, key)
	} else {
		cv.closed[key] = true
	}
	cv.openGen++
}

// confirmState is a question asked before a write that drops work, or
// one that does more than its click says.
type confirmState struct {
	open           bool
	title, message string
	button         string
	// safe is an action that loses nothing, which is then the default
	// that Enter clicks. Otherwise Cancel is, and the action shows as one
	// that destroys.
	safe bool
	run  func()
}

func newChangesState() changesState {
	return changesState{chosen: -1, closed: map[openKey]bool{}, picked: ui.NewSet[rowKey](), diff: newDiffState(), scrolled: ui.NewScrollState()}
}

// rebuildChanges makes the model again, off the main thread, when the
// status, the filter, the mode, the folders open or the files listed of
// the untracked ones changed.
func (a *App) rebuildChanges(t *tab) {
	cv := &t.cv
	st := t.s.State.Status
	tree := cv.mode == modeTree
	if st == nil || cv.building || (cv.builtFor == st && cv.builtFilter == cv.filter && cv.builtTree == tree && cv.builtOpen == cv.openGen && cv.builtFolders == cv.foldersGen) {
		return
	}
	cv.building = true
	filter, gen, folders, listing := cv.filter, cv.openGen, cv.lines.Folders, cv.foldersGen
	closed := make(map[openKey]bool, len(cv.closed))
	for k, v := range cv.closed {
		closed[k] = v
	}
	update := a.Update
	a.goWork(t, func() {
		m := buildChanges(st, filter, tree, closed, folders)
		update(func() {
			cv.building = false
			old := cv.model
			was, chosen := rowKey{}, cv.chosen
			if old != nil && chosen >= 0 && chosen < len(old.rows) {
				was = old.key(old.rows[chosen])
			}
			cv.model, cv.builtFor, cv.builtFilter, cv.builtTree, cv.builtOpen, cv.builtFolders = m, st, filter, tree, gen, listing
			// The choice follows its row, and is gone with it, as the list
			// keeps it: while the row is picked, the user's choice, not one
			// the app made in a place. A place kept often lands on the same
			// index, the row there now another, so it is asked whether one
			// was made, not read from the index.
			placed := cv.findWanted()
			placed = cv.placeKept(old) || placed
			if !placed && cv.chosen == chosen && was != (rowKey{}) && cv.picked.PeekHas(was) {
				cv.chosen = m.find(was, chosen)
			}
		})
	})
}

// keptPlace is where a file chosen was in its section, as it left it:
// before the file next, the first after it that the write leaves where
// it is, and the nth file row there, for when next is gone too.
type keptPlace struct {
	key  rowKey
	at   int
	next string
	set  bool
}

// keepPlace remembers the place of the row chosen in m when it is among
// rows, which a write is about to move out of their section.
func (cv *changesState) keepPlace(m *changeModel, rows []changeRow) {
	cv.keep = keptPlace{}
	if cv.chosen < 0 || cv.chosen >= len(m.rows) {
		return
	}
	r := m.rows[cv.chosen]
	if !fileRow(r) || !slices.ContainsFunc(rows, func(o changeRow) bool { return m.key(o) == m.key(r) }) {
		return
	}
	at := 0
	for _, o := range m.rows[:cv.chosen] {
		if fileRow(o) && o.sec == r.sec {
			at++
		}
	}
	// The next is found by path: rows before it can go with the write, as
	// an untracked folder's does once a file of it is staged, git then
	// listing the rest of it.
	es, files := m.targets(rows)
	moved := map[string]bool{}
	for _, p := range slices.Concat(paths(m.st, es), files) {
		moved[p] = true
	}
	next := ""
	for _, o := range m.rows[cv.chosen+1:] {
		if o.sec != r.sec {
			break
		}
		if p := m.path(o); fileRow(o) && !moved[p] && !(o.kind == rowInner && moved[string(m.st.Path(int(o.idx)))]) {
			next = p
			break
		}
	}
	cv.keep = keptPlace{key: m.key(r), at: at, next: next, set: true}
}

// keepChosen remembers the place of the row chosen, which a write on it
// alone is about to move out of its section.
func (cv *changesState) keepChosen() {
	if m := cv.model; m != nil && cv.chosen >= 0 && cv.chosen < len(m.rows) {
		cv.keepPlace(m, m.rows[cv.chosen:cv.chosen+1])
	}
}

// placeKept chooses, in the model just built, the file now where the
// kept one was in its section, or, with the section empty, the kept
// file where it went. old is the model before, whose choice says
// whether the user chose something else meanwhile. It reports whether
// it chose.
func (cv *changesState) placeKept(old *changeModel) bool {
	k := &cv.keep
	m := cv.model
	if !k.set || m == nil {
		return false
	}
	if old == nil || cv.chosen < 0 || cv.chosen >= len(old.rows) || old.key(old.rows[cv.chosen]) != k.key {
		*k = keptPlace{}
		return false
	}
	var in []int
	for i, r := range m.rows {
		if !fileRow(r) || r.sec != k.key.sec {
			continue
		}
		if m.key(r) == k.key {
			return false // not moved yet: the write is still on its way
		}
		in = append(in, i)
	}
	choose := -1
	if k.next != "" {
		// The next file, or the untracked folder git now lists it in.
		for _, i := range in {
			r := m.rows[i]
			if p := m.path(r); p == k.next || r.kind == rowFile && untrackedFolder(m.st, int(r.idx)) && strings.HasPrefix(k.next, p) {
				choose = i
				break
			}
		}
	}
	if choose < 0 && len(in) > 0 {
		choose = in[min(k.at, len(in)-1)]
	}
	if choose < 0 {
		for i, r := range m.rows {
			if fileRow(r) && m.path(r) == k.key.path {
				choose = i
				break
			}
		}
	}
	*k = keptPlace{}
	if choose < 0 {
		return false
	}
	cv.chosen = choose
	cv.scrollTo(choose, 0)
	return true
}

// scrollTo has the list scroll to row i at align once it shows.
func (cv *changesState) scrollTo(i int, align s.Alignment) {
	cv.scroll.i, cv.scroll.align, cv.scroll.set = i, align, true
}

// findWanted chooses the wanted file in a model just built, if it is
// there, and reports whether it did.
func (cv *changesState) findWanted() bool {
	m := cv.model
	if cv.want == "" || m == nil {
		return false
	}
	for i, r := range m.rows {
		if fileRow(r) && m.path(r) == cv.want {
			cv.chosen = i
			cv.scrollTo(i, s.Center)
			cv.want = ""
			return true
		}
	}
	// A file in an untracked folder open is found once the count running
	// lists the folder's files.
	for _, i := range m.files[secUnstaged] {
		dir := string(m.st.Path(int(i)))
		if cv.done != cv.asked && untrackedFolder(m.st, int(i)) && strings.HasPrefix(cv.want, dir) && !cv.closed[m.folderKey(secUnstaged, i)] {
			if _, ok := m.listed(i); !ok {
				return false
			}
		}
	}
	cv.want = ""
	return false
}

// fileRow reports whether r is a file's, or an untracked folder's, which
// status lists as one.
func fileRow(r changeRow) bool { return r.kind == rowFile || r.kind == rowInner }

func (a *App) changesList(t *tab) {
	cv := &t.cv
	a.keep(func() {
		a.rebuildChanges(t)
		cv.countLines(t)
		// With nothing chosen, as on opening or once the file chosen is
		// gone, the first file is, so the patch's pane is never blank.
		if m := cv.model; m != nil && cv.chosen < 0 && cv.want == "" && !cv.keep.set {
			if i := slices.IndexFunc(m.rows, func(r changeRow) bool { return r.kind == rowFile }); i >= 0 {
				cv.chosen = i
			}
		}
	})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
			// The modes lead the bar here as in the review, so they stay
			// in place as the mode changes.
			a.changesModes(cv)
			f := ui.SearchField(field(a, &cv.filter)).Placeholder(locales.ChangesFilterPlaceholder())
			a.find.changes = f
			f.Label(locales.ChangesFilterLabel()).Style(s.Grow(1))
			iconButton(glyphs().more, locales.ChangesMore()).Menu(func(m *ui.Menu) {
				ro := t.s.Queue == nil
				// What there is to act on, the filter aside.
				st := t.s.State.Status
				var staged, unstaged []int32
				if st != nil {
					for i := range st.Len() {
						if inSection(st, i, secStaged) {
							staged = append(staged, int32(i))
						}
						if inSection(st, i, secUnstaged) {
							unstaged = append(unstaged, int32(i))
						}
					}
				}
				changed := len(staged) > 0 || len(unstaged) > 0
				m.Item(locales.ChangesStashChanges()).Disabled(ro || !changed).OnClick(a.on(func() { a.openStash(t) }))
				// Clean stays: it may delete ignored files, which status
				// does not list.
				m.Item(locales.ChangesCleanUntracked()).Disabled(ro).OnClick(a.on(func() { a.openClean(t) }))
				m.Item(locales.ChangesApplyPatchFile()).Disabled(ro || a.PickFile == nil).OnClick(a.on(func() { a.applyPatchFile(t) }))
				m.Separator()
				m.Item(locales.ChangesDiscardAll()).Disabled(ro || !changed).Danger().OnClick(a.on(func() { a.askDiscard(t, st, unstaged, staged) }))
			})
		})
		model := ui.NewMemo(live(a, func() *changeModel { return cv.model }))
		ui.Show(func() bool { return model.Get() == nil }, func() { loading("") }, func() {
			ui.Show(func() bool { m := model.Get(); return m != nil && len(m.rows) == 0 }, func() {
				// A clean tree is said so once, by the patch's pane, beside
				// what there is to do next.
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					filter := func() string {
						if m := model.Get(); m != nil {
							return m.filter
						}
						return ""
					}
					ui.Show(func() bool { return filter() != "" }, func() {
						ui.Text(func() string { return locales.ChangesNoneMatch(filter()) }).Style(s.TextColor(s.Palette.TextMuted))
					})
				})
			}, func() { a.changesRows(t, model) })
		})
	})
	a.confirmView(&cv.confirm)
}

// changesRows is the list of the rows of the model, which a status can
// make hundreds of thousands: only those in view are made.
func (a *App) changesRows(t *tab, model *ui.Memo[*changeModel]) {
	cv := &t.cv
	// shown is the model whose rows the list holds, which its keys, its
	// labels and its rows read: set with them.
	var shown *changeModel
	rows := func() []changeRow {
		if shown = model.Get(); shown == nil {
			return nil
		}
		return shown.rows
	}
	var el ui.Element
	l := ui.List(rows, func(r changeRow) rowKey { return shown.key(r) }, func(r changeRow, row ui.ListRow) {
		a.changeRow(t, shown, r, rowInk(row, &el))
		// RowLabel names a row as it is placed, for type-ahead too; its
		// line counts come after, which the row's name follows.
		// A row of an older model is about to go: it keeps its name
		// rather than read the new model at its old index.
		var name string
		row.Element().Label(a.text(func() string {
			if m := model.Get(); m != nil && m.gen == r.model {
				name = rowLabel(cv, m, r, t.s.State.Folders)
			}
			return name
		}))
	}).Select(a.chosenRow(cv)).SelectMany(cv.picked).
		Header(func(r changeRow) bool { return r.kind == rowHeader }).
		RowLabel(func(r changeRow) string { return rowLabel(cv, shown, r, t.s.State.Folders) }).
		// A folder opens and closes as a tree's does: by Right and Left,
		// and by Enter or a double click, which stage a file. Its menu
		// stages it; an untracked folder's pane does too.
		OnActivate(func(r changeRow) {
			m := shown
			switch {
			case r.kind == rowDir || m.isFolder(r):
				cv.toggleFolder(cv.openKey(m, r))
			case r.kind != rowMore:
				// Enter acts on every row picked, as Delete and the menu do.
				a.toggleStage(t, m, cv.chosenRows(m, r))
			}
			a.changed()
		}).
		Label(locales.ChangesListLabel()).Style(s.Grow(1))
	l.TrackScroll(cv.scrolled)
	el = l.Element
	l.OnKey(func(k ui.KeyEvent) bool {
		m := cv.model
		if k.Mods != 0 || m == nil || cv.chosen < 0 || cv.chosen >= len(m.rows) {
			return false
		}
		r := m.rows[cv.chosen]
		switch k.Key {
		case ui.KeyRight, ui.KeyLeft:
			if r.kind != rowDir && !m.isFolder(r) {
				return false
			}
			key := cv.openKey(m, r)
			if open := !cv.closed[key]; open != (k.Key == ui.KeyLeft) {
				return false
			}
			cv.toggleFolder(key)
		case ui.KeyDelete, ui.KeyBackspace:
			// Delete asks to discard what is chosen, as the menu's Discard
			// does, with its snapshot to undo it.
			if r.kind == rowHeader || r.kind == rowMore || r.sec == secConflicts || t.s.Queue == nil {
				return true
			}
			a.discardRows(t, m, r.sec, cv.chosenRows(m, r))
		default:
			return false
		}
		a.changed()
		return true
	})
	a.keep(func() {
		if cv.scroll.set && l.Valid() {
			cv.scroll.set = false
			l.ScrollTo(cv.scroll.i, cv.scroll.align)
		}
	})
}

// chosenRow is a signal of the key of the row chosen, for the list's
// Select, kept in step with cv.chosen as chosenKey does: a row chosen
// sets cv.chosen, and the signal follows cv.chosen as the state changes
// it. A key is looked for among the rows only as one is chosen, not
// listed for every row, as a status can list hundreds of thousands.
func (a *App) chosenRow(cv *changesState) *ui.Signal[rowKey] {
	keyAt := func() rowKey {
		if m := cv.model; m != nil && cv.chosen >= 0 && cv.chosen < len(m.rows) {
			return m.key(m.rows[cv.chosen])
		}
		return rowKey{}
	}
	sig := ui.NewSignal(ui.Untrack(keyAt))
	ui.Watch(sig.Get, func(k, _ rowKey) {
		m := cv.model
		if m == nil {
			return
		}
		// The zero key is the conflicts' header's, which is not chosen:
		// none.
		n := -1
		if k != (rowKey{}) {
			n = m.find(k, cv.chosen)
		}
		if n != cv.chosen && (n >= 0 || keyAt() != k) {
			cv.chosen = n
			a.changed()
		}
	})
	ui.Watch(live(a, keyAt), func(k, _ rowKey) { sig.Set(k) })
	return sig
}

// changesPane is the changes list with the commit editor under it.
// The ways the changes view shows the changes: the files as a list or in
// their folders, beside the patch of the one chosen, or every patch not
// staged yet one after the other, to review (review.go).
const (
	modeList = iota
	modeTree
	modeReview
)

// changesModes chooses among them, at the top of each: as glyphs, which
// leave the filter beside them room to type in a narrow pane. It draws
// mygo's Segmented with a glyph in each segment, named by its mode.
func (a *App) changesModes(cv *changesState) {
	modes := []struct {
		g    *ui.SVG
		name string
	}{{glyphs().list, locales.ChangesList()}, {glyphs().tree, locales.ChangesTree()}, {glyphs().eye, locales.ChangesReview()}}
	parts := ui.SegmentedBase(field(a, &cv.mode))
	// The theme's spacing, half a step and one, and its radius.
	parts.Group.Style(s.Align(s.Stretch), s.Padding(space2XS), s.Gap(space2XS), s.Radius(radiusControl), s.Background(s.Palette.Surface),
		s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.NoShrink(true))
	parts.Group.Children(func() {
		for _, m := range modes {
			seg := parts.Segment().Label(m.name).Tooltip(m.name).Style(s.Padding(spaceXS, spaceM), s.Radius(max(radiusControl-space2XS, 0)), s.Cursor(s.CursorPointer),
				s.Hover(s.Background(s.Palette.SurfaceHover)),
				s.Pressed(s.Background(s.Palette.SurfacePressed)),
				// Raised from the track, as mygo draws the chosen segment.
				s.Checked(s.Background(s.LightDark(s.Palette.Background, s.Palette.SurfacePressed)),
					s.Shadow(s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, 0.12)})))
			seg.Children(func() { ui.Icon(m.g).Style(s.FontSize(iconMedium)) })
		}
	})
}

func (a *App) changesPane(t *tab) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.monitorOffer(t)
		ui.Column().Style(s.Grow(1)).Children(func() { a.changesList(t) })
		a.commitBox(t)
	})
}

// rowLabel is what is read aloud for r, a header saying how many files
// its section shows by counts.
func rowLabel(cv *changesState, m *changeModel, r changeRow, counts *session.FolderCounts) string {
	switch r.kind {
	case rowHeader:
		return locales.ChangesSectionLabel(r.sec.title(), m.fileCount(r.sec, counts))
	case rowDir:
		return locales.ChangesFolderLabel(openState(!cv.closed[openKey{r.sec, m.dir(r.sec, r.idx)}]), m.name(r))
	case rowInner:
		return fileLabel(locales.ChangesState("untracked"), m.innerPath(r), m.innerLines(r))
	case rowMore:
		f, _ := m.listed(r.idx)
		return locales.ChangesFolderMore(f.More)
	}
	i := int(r.idx)
	if m.isFolder(r) {
		return locales.ChangesUntrackedFolderLabel(openState(!cv.closed[m.folderKey(r.sec, r.idx)]), string(m.st.Path(i)))
	}
	return fileLabel(entryWords(m.st, i, r.sec), string(m.st.Path(i)), cv.entryLines(m.st, i, r.sec))
}

// openKey names the folder r opens, a tree's or an untracked one.
func (cv *changesState) openKey(m *changeModel, r changeRow) openKey {
	if r.kind == rowDir {
		return openKey{r.sec, m.dir(r.sec, r.idx)}
	}
	return m.folderKey(r.sec, r.idx)
}

// innerLines is the count of r, a rowInner.
func (m *changeModel) innerLines(r changeRow) diff.Lines {
	f, _ := m.listed(r.idx)
	if int(r.sub) < len(f.Lines) {
		return f.Lines[r.sub]
	}
	return diff.Lines{}
}

// changeRow makes the row of r, of model m, as it comes into view: what
// changes while m is shown, the counts, a folder opening and the ink of
// the row chosen, it follows; a row of another model is another row.
func (a *App) changeRow(t *tab, m *changeModel, r changeRow, k ink) {
	cv := &t.cv
	ro := a.when(func() bool { return t.s.Queue == nil })
	if r.kind == rowHeader {
		ui.Row().Style(s.Padding(barPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill), s.Background(s.Palette.Surface)).Children(func() {
			n := func() int { return m.fileCount(r.sec, t.s.State.Folders) }
			ui.Text(a.text(func() string { return r.sec.header(n()) })).Style(s.FontWeight(s.Bold), s.Grow(1))
			ui.DynamicOn(live(a, func() diff.Lines { return cv.sectionLines(m, r.sec) }), func(tot diff.Lines) {
				lineCounts(int(tot.Added), int(tot.Deleted))
			})
			if r.sec == secConflicts {
				return
			}
			// With a filter typed, the files hidden are left as they are,
			// and the button says so.
			label := func() string {
				switch {
				case r.sec == secStaged && m.filter != "":
					return locales.ChangesUnstageShown(n())
				case r.sec == secStaged:
					return locales.ChangesUnstageAll()
				case m.filter != "":
					return locales.ChangesStageShown(n())
				}
				return locales.ChangesStageAll()
			}
			sec := r.sec
			ui.Button(a.text(label)).Disabled(ro).OnClick(a.on(func() {
				es, files := m.sectionTargets(sec)
				a.stagePaths(t, sec, slices.Concat(paths(m.st, es), files))
			}))
		})
		return
	}
	// lines shows the count lines gives, as it changes.
	lines := func(lines func() diff.Lines) {
		ui.DynamicOn(live(a, lines), func(l diff.Lines) { inkFileLines(k, l) })
	}
	// chevron opens and closes the folder of key.
	chevron := func(key openKey) {
		ui.Icon(live(a, func() *ui.SVG { return disclosure(!cv.closed[key]) })).
			Style(s.FontSize(iconSmall), s.Width(statusLetterW), s.TextColor(k.Muted)).
			OnClick(a.on(func() { cv.toggleFolder(key) }))
	}
	row := ui.Row().Style(s.Padding(rowPadY, insetX), s.Gap(spaceS), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
		ui.Box().Style(s.Width(float32(r.depth) * treeIndent))
		switch {
		case r.kind == rowMore:
			// Under the letters, where the names of the files start.
			ui.Box().Style(s.Width(statusLetterW))
			f, _ := m.listed(r.idx)
			ui.Text(locales.ChangesFolderMore(f.More)).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true))
			return
		case r.kind == rowInner:
			p := m.innerPath(r)
			ui.Text("U").Style(s.Font("monospace"), s.TextColor(k.Success), s.Width(statusLetterW)).Description(locales.ChangesState("untracked"))
			if strings.HasSuffix(p, "/") {
				ui.Icon(glyphs().folder).Style(s.FontSize(iconLarge), s.Width(iconLarge), s.TextColor(k.Muted))
			} else {
				fileIcon(p, k)
			}
			shown, why := showPath(m.name(r))
			name := pathLabel(shown).Style(s.Grow(1))
			if why != "" {
				name.Style(s.TextColor(k.Warning)).Description(why)
			}
			inkFileLines(k, m.innerLines(r))
			return
		case m.isFolder(r):
			// As a tree's folder, but new: its files' letters say how.
			chevron(m.folderKey(r.sec, r.idx))
			ui.Icon(glyphs().folder).Style(s.FontSize(iconLarge), s.Width(iconLarge), s.TextColor(k.Success)).Description(entryWords(m.st, int(r.idx), r.sec))
			shown, why := showPath(m.name(r))
			name := pathLabel(shown).Style(s.Grow(1))
			if why != "" {
				name.Style(s.TextColor(k.Warning)).Description(why)
			}
			lines(func() diff.Lines { return cv.entryLines(m.st, int(r.idx), r.sec) })
			return
		case r.kind == rowDir:
			// The chevron takes the status letter's column and the folder
			// the file icon's, so names line up with the files'.
			key := openKey{r.sec, m.dir(r.sec, r.idx)}
			chevron(key)
			ui.Icon(glyphs().folder).Style(s.FontSize(iconLarge), s.Width(iconLarge), s.TextColor(k.Muted))
			ui.Text(m.name(r)).Style(s.SingleLine(true), s.Grow(1))
			ui.DynamicOn(live(a, func() lineSum { return cv.folderLines(m, r.sec, key.path) }), func(tot lineSum) {
				inkLineCounts(k, int(tot.added), int(tot.deleted))
			})
			return
		}
		i := int(r.idx)
		letter := entryLetter(m.st, i, r.sec)
		ui.Text(letter).Style(s.Font("monospace"), s.TextColor(entryColor(k, m.st, i, letter)), s.Width(statusLetterW)).Description(entryWords(m.st, i, r.sec))
		if untrackedFolder(m.st, i) {
			ui.Icon(glyphs().folder).Style(s.FontSize(iconLarge), s.Width(iconLarge), s.TextColor(k.Muted))
		} else {
			fileIcon(string(m.st.Path(i)), k)
		}
		shown, flagged := showPath(m.name(r))
		if f, why := showPath(string(m.st.Path(i))); why != "" {
			shown, flagged = f, why
		}
		name := pathLabel(shown).Style(s.Grow(1))
		if flagged != "" {
			name.Style(s.TextColor(k.Warning)).Description(flagged)
		}
		if note := entryNote(m.st, i, r.sec); note != "" {
			ui.Text(note).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true))
		}
		lines(func() diff.Lines { return cv.entryLines(m.st, i, r.sec) })
	})
	if r.kind != rowMore {
		row.ContextMenu(func(menu *ui.Menu) { a.changeMenu(menu, t, m, r) })
	}
}

// openState is how a folder's label names whether it is open.
func openState(open bool) string {
	if open {
		return "open"
	}
	return "closed"
}

// entryLetter is the status letter shown for entry i in sec: git's
// own, but U for a file or folder git does not track, as most editors
// show it, and ! for a conflict, which git writes U.
func entryLetter(st *status.Status, i int, sec section) string {
	switch st.Kind(i) {
	case status.Untracked:
		return "U"
	case status.Unmerged:
		return "!"
	}
	x, y := st.XY(i)
	if sec == secStaged {
		return string(x)
	}
	return string(y)
}

// entryWords names the state, so it is never told by a letter or a
// colour alone.
func entryWords(st *status.Status, i int, sec section) string {
	switch st.Kind(i) {
	case status.Untracked:
		if untrackedFolder(st, i) {
			return locales.ChangesState("untrackedFolder")
		}
		return locales.ChangesState("untracked")
	case status.Unmerged:
		x, y := st.XY(i)
		return locales.ChangesConflictState(string([]byte{x, y}))
	}
	// The messages choose their words by the status letter.
	if sec == secStaged {
		return locales.ChangesStagedState(entryLetter(st, i, sec))
	}
	return locales.ChangesState(entryLetter(st, i, sec))
}

// Git file modes with meanings of their own.
const (
	modeSymlink = 0o120000
	modeGitlink = 0o160000
	modeExec    = 0o100755
	modeFile    = 0o100644
)

// entryNote says what a change is when it is not plain file content: a
// symlink, a submodule, an executable bit, a rename; or what kind of
// conflict a file is in, which the letter alone does not tell.
func entryNote(st *status.Status, i int, sec section) string {
	switch st.Kind(i) {
	case status.Unmerged:
		return entryWords(st, i, sec)
	case status.Changed, status.Renamed:
	default:
		return ""
	}
	m := st.Modes(i)
	from, to := m[1], m[2] // index to work tree
	if sec == secStaged {
		from, to = m[0], m[1]
	}
	var notes []string
	if st.Kind(i) == status.Renamed && sec == secStaged {
		notes = append(notes, locales.ChangesNoteFrom(string(st.OrigPath(i))))
	}
	switch {
	case to == modeGitlink || from == modeGitlink:
		notes = append(notes, submoduleNote(st.Submodule(i)))
	case to == modeSymlink || from == modeSymlink:
		if from != to && from != 0 && to != 0 {
			notes = append(notes, locales.ChangesNoteNowA(modeName(to)))
		} else {
			notes = append(notes, locales.ChangesModeSymlink())
		}
	case from != to && from != 0 && to != 0:
		notes = append(notes, locales.ChangesNoteModeChange(modeName(from), modeName(to)))
	}
	return strings.Join(notes, ", ")
}

func modeName(m uint32) string {
	switch m {
	case modeSymlink:
		return locales.ChangesModeSymlink()
	case modeGitlink:
		return locales.ChangesModeSubmodule()
	case modeExec:
		return locales.ChangesModeExecutable()
	case modeFile:
		return locales.ChangesModeFile()
	}
	return locales.ChangesModeOther(strconv.FormatUint(uint64(m), 8))
}

// submoduleNote reads porcelain v2's S<c><m><u>.
func submoduleNote(s string) string {
	if len(s) != 4 || s[0] != 'S' {
		return locales.ChangesModeSubmodule()
	}
	var what []string
	if s[1] == 'C' {
		what = append(what, locales.ChangesNoteNewCommits())
	}
	if s[2] == 'M' {
		what = append(what, locales.ChangesNoteModifiedContent())
	}
	if s[3] == 'U' {
		what = append(what, locales.ChangesNoteUntrackedContent())
	}
	if len(what) == 0 {
		return locales.ChangesModeSubmodule()
	}
	return locales.ChangesNoteSubmodule(strings.Join(what, ", "))
}

// chosenRows are the rows an action from row r acts on: the rows picked
// when r is one of them, else r alone.
func (cv *changesState) chosenRows(m *changeModel, r changeRow) []changeRow {
	if cv.picked.Len() < 2 || !cv.picked.Has(m.key(r)) {
		return []changeRow{r}
	}
	var out []changeRow
	for _, row := range m.rows {
		if row.kind != rowHeader && row.kind != rowMore && row.sec == r.sec && cv.picked.Has(m.key(row)) {
			out = append(out, row)
		}
	}
	return out
}

// targets are what a write on rows acts on: the status entries they
// cover, a folder of the tree's expanded, and files of untracked folders
// apart from them. A file of such a folder is one when the folder's own
// row is not among rows. Each row, as a section, acts on what it shows:
// an untracked folder that the filter keeps only for files of it the
// filter matches stands for those files alone, its own row included.
func (m *changeModel) targets(rows []changeRow) (es []int32, files []string) {
	t := targetSet{m: m, seen: map[int32]bool{}}
	for _, r := range rows {
		if r.kind == rowFile {
			t.entry(r.idx)
		}
	}
	for _, r := range rows {
		if r.kind == rowDir {
			for _, e := range m.under(r.sec, m.dir(r.sec, r.idx), true) {
				t.entry(e)
			}
		}
	}
	for _, r := range rows {
		if r.kind == rowInner && !t.whole(r.idx) {
			t.file(m.innerPath(r))
		}
	}
	return t.es, t.files
}

// sectionTargets are what a write on the entries of sec shown acts on,
// as a folder of the tree's in targets.
func (m *changeModel) sectionTargets(sec section) (es []int32, files []string) {
	t := targetSet{m: m, seen: map[int32]bool{}}
	for _, e := range m.files[sec] {
		t.entry(e)
	}
	return t.es, t.files
}

// targetSet gathers targets, each once.
type targetSet struct {
	m     *changeModel
	es    []int32
	files []string
	seen  map[int32]bool
	// wholes are the entries among es; taken the paths among files.
	wholes map[int32]bool
	taken  map[string]bool
}

// entry adds entry e, an untracked folder kept only for files of it
// the filter matches standing for those files.
func (t *targetSet) entry(e int32) {
	if t.seen[e] {
		return
	}
	t.seen[e] = true
	m := t.m
	if len(m.q) > 0 && untrackedFolder(m.st, int(e)) && !containsFold(m.st.Path(int(e)), m.q) {
		f, _ := m.listed(e)
		for _, p := range f.Paths {
			if containsFold([]byte(p), m.q) {
				t.file(p)
			}
		}
		return
	}
	if t.wholes == nil {
		t.wholes = map[int32]bool{}
	}
	t.wholes[e] = true
	t.es = append(t.es, e)
}

// whole reports whether untracked folder e is gathered whole.
func (t *targetSet) whole(e int32) bool { return t.wholes[e] }

func (t *targetSet) file(p string) {
	if t.taken[p] {
		return
	}
	if t.taken == nil {
		t.taken = map[string]bool{}
	}
	t.taken[p] = true
	t.files = append(t.files, p)
}

// paths are the paths a write on entries names: both of a rename.
func paths(st *status.Status, entries []int32) []string {
	var out []string
	for _, e := range entries {
		out = append(out, string(st.Path(int(e))))
		if st.Kind(int(e)) == status.Renamed {
			out = append(out, string(st.OrigPath(int(e))))
		}
	}
	return out
}

func (a *App) changeMenu(menu *ui.Menu, t *tab, m *changeModel, r changeRow) {
	rows := t.cv.chosenRows(m, r)
	es, inner := m.targets(rows)
	ro := t.s.Queue == nil
	ps := slices.Concat(paths(m.st, es), inner)
	n := len(es) + len(inner)
	switch r.sec {
	case secStaged:
		menu.Item(locales.ChangesUnstageFiles(n)).Disabled(ro || n == 0).OnClick(a.on(func() { a.stagePaths(t, r.sec, ps) }))
		menu.Item(locales.ChangesDiscardFiles(n)).Disabled(ro || n == 0).Danger().OnClick(a.on(func() { a.discardRows(t, m, r.sec, rows) }))
	case secUnstaged:
		menu.Item(locales.ChangesStageFiles(n)).Disabled(ro || n == 0).OnClick(a.on(func() { a.stagePaths(t, r.sec, ps) }))
		menu.Item(locales.ChangesDiscardFiles(n)).Disabled(ro || n == 0).Danger().OnClick(a.on(func() { a.discardRows(t, m, r.sec, rows) }))
	case secConflicts:
		a.conflictMenu(menu, t, m, es)
		menu.Item(locales.ChangesMarkResolved(n)).Disabled(ro || n == 0).OnClick(a.on(func() { a.markResolved(t, m, es) }))
	}
	if fileRow(r) && r.sec != secStaged {
		p := m.path(r)
		menu.Separator()
		menu.Item(locales.ChangesIgnorePath(redact.Control(p))).Disabled(ro).OnClick(a.on(func() { a.ignore(t, write.IgnorePattern(p)) }))
		if ext := path.Ext(p); ext != "" && !strings.ContainsAny(ext, `*?[\ `) {
			menu.Item(locales.ChangesIgnoreExt(redact.Control(ext))).Disabled(ro).OnClick(a.on(func() { a.ignore(t, "*"+ext) }))
		}
	}
	if r.sec != secConflicts && n > 0 {
		menu.Item(locales.ChangesStashFiles(n)).Disabled(ro).OnClick(a.on(func() { a.openStashPaths(t, ps) }))
		if r.sec == secStaged && canStashStaged(t) {
			menu.Item(locales.ChangesStashStaged()).Disabled(ro).OnClick(a.on(func() {
				a.openStash(t)
				a.stashUI.what = 1
			}))
		}
		// Both paths of a rename: the patch removes the old one too.
		req := session.PatchSave{Paths: ps, Cached: r.sec == secStaged}
		menu.Item(locales.ChangesSavePatch(n)).Disabled(a.SaveFile == nil).OnClick(a.on(func() { a.savePatch(t, req, "changes.patch") }))
	}
	if fileRow(r) {
		p := m.path(r)
		menu.Separator()
		if !strings.HasSuffix(p, "/") {
			a.fileLockMenu(menu, t, p)
		}
		a.fileMenu(menu, t, p)
	}
}

// toggleStage stages what is unstaged and unstages what is staged.
func (a *App) toggleStage(t *tab, m *changeModel, rows []changeRow) {
	if len(rows) == 0 || rows[0].kind == rowHeader || rows[0].kind == rowMore || t.s.Queue == nil {
		return
	}
	sec := rows[0].sec
	t.cv.keepPlace(m, rows)
	es, inner := m.targets(rows)
	if sec == secConflicts {
		a.markResolved(t, m, es)
		return
	}
	a.stagePaths(t, sec, slices.Concat(paths(m.st, es), inner))
}

// markResolved stages conflicted entries es, asking first when any still
// holds conflict markers or could not be read for them: staged so, a
// file loses its conflict's sides, which no undo brings back. The files
// are read one at a time, as the merge editor reads them.
func (a *App) markResolved(t *tab, m *changeModel, es []int32) {
	ps := paths(m.st, es)
	if len(ps) == 0 || t.s.Queue == nil || t.s.Repo == nil {
		return
	}
	key, mk := strings.Join(ps, "\x00"), &t.cv.marking
	if mk.paths == key && mk.in == t.s.Repo {
		return
	}
	mk.paths, mk.in = key, t.s.Repo
	var marked []string
	var next func(i int)
	next = func(i int) {
		if i < len(ps) {
			t.s.LoadConflict(ps[i], func(cf session.ConflictFile) {
				if cf.Err != nil || conflict.Count(cf.Segments) > 0 {
					marked = append(marked, ps[i])
				}
				next(i + 1)
			})
			return
		}
		if mk.paths == key {
			mk.paths, mk.in = "", nil
		}
		if len(marked) == 0 {
			a.stagePaths(t, secUnstaged, ps)
			return
		}
		t.cv.confirm = confirmState{
			open:    true,
			title:   locales.ChangesMarkResolvedTitle(len(marked)),
			message: locales.ChangesMarkResolvedMessage(len(marked), nameList(marked)),
			button:  locales.ChangesMarkResolvedAnyway(),
			run:     func() { a.stagePaths(t, secUnstaged, ps) },
		}
	}
	next(0)
}

// stageEntries stages entries listed under Changes or Conflicts, and
// unstages those listed under Staged.
func (a *App) stageEntries(t *tab, m *changeModel, from section, es []int32) {
	a.stagePaths(t, from, paths(m.st, es))
}

// stagePaths stages paths listed under Changes or Conflicts, and
// unstages those listed under Staged.
func (a *App) stagePaths(t *tab, from section, ps []string) {
	if len(ps) == 0 {
		return
	}
	w := t.s.Where()
	op := write.Stage(w, ps)
	if from == secStaged {
		op = write.Unstage(w, ps, len(t.s.State.Head.OID) == 0)
	}
	if _, err := t.s.Submit(op); err != nil {
		a.notice = errText(err)
	}
}

func (a *App) ignore(t *tab, pattern string) {
	op, err := write.Ignore(t.s.Where(), pattern)
	if err == nil {
		_, err = t.s.Submit(op)
	}
	if err != nil {
		a.notice = errText(err)
	}
}

// discardRows asks before discarding the changes of rows of m listed in
// sec: their entries', and the files in untracked folders among them.
func (a *App) discardRows(t *tab, m *changeModel, sec section, rows []changeRow) {
	es, inner := m.targets(rows)
	var d discardSet
	if sec == secStaged {
		d = discardOf(t, m.st, nil, es)
	} else {
		d = discardOf(t, m.st, es, nil)
	}
	d.untracked = append(d.untracked, inner...)
	a.askDiscardPaths(t, &t.cv.confirm, d)
}

// askDiscard asks before discarding changes to tracked entries and
// deleting untracked ones: those of st listed as unstaged, and those
// staged, which are unstaged first. What the user is shown is what the
// write expects to find: HEAD and the files as they are now, read off
// the main thread.
func (a *App) askDiscard(t *tab, st *status.Status, unstaged, staged []int32) {
	a.askDiscardPaths(t, &t.cv.confirm, discardOf(t, st, unstaged, staged))
}

// discardOf is what discarding entries of st does, as askDiscard says.
func discardOf(t *tab, st *status.Status, unstaged, staged []int32) discardSet {
	var d discardSet
	unborn := len(t.s.State.Head.OID) == 0
	// A file staged as new is untracked once unstaged, to be deleted,
	// not put back, whatever its unstaged change.
	gone := map[string]bool{}
	for _, e := range staged {
		p := string(st.Path(int(e)))
		x, _ := st.XY(int(e))
		d.unstage = append(d.unstage, p)
		switch {
		case unborn || x == 'A' || x == 'C':
			d.untracked = append(d.untracked, p)
			gone[p] = true
		case x == 'R':
			orig := string(st.OrigPath(int(e)))
			d.unstage = append(d.unstage, orig)
			d.untracked = append(d.untracked, p)
			d.tracked = append(d.tracked, orig)
			gone[p] = true
		default:
			d.tracked = append(d.tracked, p)
		}
	}
	seen := map[string]bool{}
	for _, p := range d.tracked {
		seen[p] = true
	}
	for _, e := range unstaged {
		p := string(st.Path(int(e)))
		switch {
		case gone[p] || seen[p]:
		case st.Kind(int(e)) == status.Untracked:
			d.untracked = append(d.untracked, p)
		case intentToAdd(st, int(e)):
			d.intent = append(d.intent, p)
		default:
			d.tracked = append(d.tracked, p)
		}
		seen[p] = true
	}
	return d
}

// discardSet is what a discard does: unstage puts paths in the index
// back as HEAD has them, first; then the changes to tracked are
// discarded and untracked deleted. intent are files added with intent to
// add, whose whole content is their change: the intent is taken back
// and the file left as it is, untracked.
type discardSet struct {
	tracked, untracked, intent, unstage []string
}

// intentToAdd reports whether entry i is a file added with intent to add
// (git add -N): the index holds none of its content, so putting it back
// as it is in the index would empty it.
func intentToAdd(st *status.Status, i int) bool {
	x, y := st.XY(i)
	return st.Kind(i) == status.Changed && x == '.' && y == 'A'
}

// askDiscardPaths is askDiscard of the paths of d, asking in confirm.
func (a *App) askDiscardPaths(t *tab, confirm *confirmState, d discardSet) {
	tracked, untracked, intent := d.tracked, d.untracked, d.intent
	unstage := slices.Concat(intent, d.unstage)
	// Files staged as new count as changed in what the user reads: they
	// are deleted as untracked, but the user knows them as changes.
	n := len(tracked) + len(untracked) + len(intent)
	news := 0
	if len(d.unstage) > 0 {
		// A set: a first import staged whole is tens of thousands of each.
		staged := make(map[string]bool, len(d.unstage))
		for _, p := range d.unstage {
			staged[p] = true
		}
		for _, p := range untracked {
			if staged[p] {
				news++
			}
		}
	}
	w := t.s.Where()
	head := t.s.State.Head
	repo := t.s.Repo
	update := a.Update
	a.goWork(t, func() {
		// What git ignores the discard leaves alone, a hidden node_modules
		// among it: not walked file by file.
		observe := func(paths []string) ([]write.FileState, error) {
			if repo == nil {
				return write.Observe(w.WorkTree, paths)
			}
			return write.ObserveIgnoring(context.Background(), repo.Runner, w, paths)
		}
		// One expectation each: the discard changes the tracked files,
		// which the delete, queued after it, must not find changed.
		trackedFiles, err := observe(tracked)
		var untrackedFiles []write.FileState
		if err == nil {
			untrackedFiles, err = observe(untracked)
		}
		update(func() {
			if err != nil {
				a.tell(t, errText(err))
				return
			}
			expect := func(files []write.FileState) *write.Expect {
				x := &write.Expect{Head: hex.EncodeToString(head.OID), Files: files}
				if !head.Detached {
					x.Branch = head.Target
				}
				return x
			}
			names := nameList(slices.Concat(tracked, intent, untracked))
			changed := len(tracked) + len(intent) + news
			others := len(untracked) - news
			message := locales.ChangesDiscardBoth(changed, others, names)
			switch {
			case others == 0:
				message = locales.ChangesDiscardTracked(changed, names)
			case changed == 0:
				message = locales.ChangesDiscardUntracked(others, names)
			}
			*confirm = confirmState{
				open:    true,
				title:   locales.ChangesDiscardTitle(n),
				message: message,
				button:  locales.ChangesDiscard(),
				run: func() {
					if len(unstage) == 0 {
						a.discardPaths(t, w, tracked, untracked, expect(trackedFiles), expect(untrackedFiles))
						return
					}
					// What is staged goes with the rest in one write, which
					// keeps it in its snapshot first and checks every file
					// before it unstages any.
					op, err := write.DiscardStaged(w, unstage, tracked, untracked, len(head.OID) == 0)
					if err == nil {
						op.Expect = expect(slices.Concat(trackedFiles, untrackedFiles))
						_, err = t.s.Submit(op)
					}
					if err != nil {
						a.notice = errText(err)
					}
				},
			}
		})
	})
}

// discardPaths discards the changes to tracked paths and then deletes
// untracked ones, each write refusing unless it finds what its
// expectation says.
func (a *App) discardPaths(t *tab, w write.Where, tracked, untracked []string, trackedX, untrackedX *write.Expect) {
	del := func() {
		if len(untracked) == 0 {
			return
		}
		op, err := write.Delete(w, untracked)
		if err == nil {
			op.Expect = untrackedX
			_, err = t.s.Submit(op)
		}
		if err != nil {
			a.notice = errText(err)
		}
	}
	if len(tracked) == 0 {
		del()
		return
	}
	op := write.Discard(w, tracked)
	op.Expect = trackedX
	j, err := t.s.Submit(op)
	if err != nil {
		a.notice = errText(err)
		return
	}
	// Only once the discard went well: a delete ending well after it
	// would clear its error from view.
	t.s.Then(j, func(err error) {
		if err == nil {
			del()
		}
	})
}

// nameList names up to five paths, and how many more.
func nameList(ps []string) string {
	const show = 5
	var b strings.Builder
	for i, p := range ps {
		if i == show {
			b.WriteString(locales.ChangesAndMore(len(ps) - show))
			break
		}
		shown, _ := showPath(p)
		b.WriteString(shown)
		b.WriteByte('\n')
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// untrackedFolder reports whether entry i is a folder git does not
// track: git lists one with nothing tracked in it whole, its path
// ending in a slash, rather than each file in it.
func untrackedFolder(st *status.Status, i int) bool {
	p := st.Path(i)
	return st.Kind(i) == status.Untracked && len(p) > 0 && p[len(p)-1] == '/'
}

// entryColor is the colour of entry i's letter: the commit lists' for
// git's letters, new for what git does not track, danger for a conflict.
func entryColor(k ink, st *status.Status, i int, letter string) func() s.Color {
	switch st.Kind(i) {
	case status.Untracked:
		return k.Success
	case status.Unmerged:
		return k.Danger
	}
	return fileStatusColor(k, letter[0])
}
