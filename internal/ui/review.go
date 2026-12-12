package ui

import (
	"os"
	"path/filepath"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"ramus/internal/git/diff"
	"ramus/internal/git/status"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// Bounds on the review: the patch and whole sides read for one file, the
// bytes and files of patches kept for files scrolled past, and the files
// whose times are read for "changed since seen".
const (
	reviewPatchMax = 1 << 20
	reviewSideMax  = 4 << 20
	reviewKeepMax  = 64 << 20
	reviewKeepN    = 128
	reviewStampMax = 50000
)

// reviewState is the review of every change not staged yet: one list of
// the files' patches, each kept (staged) or discarded by the change or
// whole. A file kept leaves the list.
type reviewState struct {
	// files are the entries of filesOf listed, and rows the list's rows
	// of them, a header and a body each, of the listing rowsGen. They are
	// made off the main thread, for builtFor, builtOnly and builtGen; gen
	// counts the changes to seen and stamps.
	files     []int32
	rows      []reviewRow
	rowsGen   uint32
	filesOf   *status.Status
	building  bool
	builtFor  *status.Status
	builtOnly bool
	builtGen  int
	gen       int
	// items are the patches read, by path; shown counts the bodies
	// showing each, and tick the times a body showed or left, which an
	// item's used is set to then.
	items   map[string]*reviewItem
	shown   map[*reviewItem]int
	tick    uint64
	loading *reviewItem
	slot    session.PatchSlot
	confirm confirmState
	// seen are the files as they were when marked seen; stamps as they
	// are, read for stampedFor. onlyNew lists the files changed since.
	seen       map[string]fileStamp
	stamps     map[string]fileStamp
	stampedFor *status.Status
	stamping   bool
	onlyNew    bool
	// scrolled is where the list is scrolled, kept here as the list is
	// made again each time its page shows; made with the first list.
	scrolled *ui.ScrollState
}

// reviewRow is a row of the review's list: the header or the body of
// entry e, of the listing gen, as a row of another listing shows another
// status.
type reviewRow struct {
	e    int32
	body bool
	gen  uint32
}

// reviewKey is a row's key: a file's path, and whether it is its body.
type reviewKey struct {
	path string
	body bool
}

// reviewItem is one file's patch in the review.
type reviewItem struct {
	key  diffKey
	res  session.PatchResult
	pv   patchView
	used uint64
}

// reviewWant is a file shown whose patch is not read for what it is now.
type reviewWant struct {
	it    *reviewItem
	key   diffKey
	sides session.Sides
}

// fileStamp is what a file's change is told by without reading it.
type fileStamp struct {
	size, mtime int64
	mode        os.FileMode
	missing     bool
}

func (rv *reviewState) item(path string) *reviewItem {
	if rv.items == nil {
		rv.items = map[string]*reviewItem{}
	}
	it := rv.items[path]
	if it == nil {
		it = &reviewItem{}
		rv.items[path] = it
	}
	return it
}

// leave drops the patch being read, which the session cancels as the
// view is left.
func (rv *reviewState) leave() {
	if it := rv.loading; it != nil {
		it.key = diffKey{}
		rv.loading = nil
	}
	rv.stamping, rv.building = false, false
}

// What the review shows under its bars.
const (
	reviewLoading = iota
	reviewNothingSince
	reviewNothing
	reviewList
)

func (a *App) reviewView(t *tab) {
	rv := &t.rev
	a.keep(func() {
		st := t.s.State.Status
		if st == nil {
			return
		}
		a.stampReview(t, st)
		a.rebuildReview(t, st)
		t.cv.countLines(t)
		rv.trim()
	})
	ui.Show(a.when(func() bool { return t.s.State.Status == nil || rv.filesOf == nil }), func() { loading("") }, func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				a.changesModes(&t.cv)
				ui.Text(a.text(func() string {
					if rv.onlyNew {
						return locales.ReviewChangedSinceSeenCount(len(rv.files))
					}
					return locales.ReviewToReview(len(rv.files))
				})).Style(s.FontWeight(s.Bold), s.Grow(1))
				ui.Checkbox(field(a, &rv.onlyNew), locales.ReviewChangedSinceSeen()).Disabled(a.when(func() bool { return rv.seen == nil }))
				ui.Button(locales.ReviewMarkAllSeen()).
					Disabled(a.when(func() bool { return rv.stampedFor != t.s.State.Status || rv.stamps == nil })).
					OnClick(a.on(func() {
						rv.seen = rv.stamps
						rv.gen++
					}))
			})
			a.diffBar(true, nil)
			ui.DynamicOn(live(a, func() int {
				switch {
				case rv.onlyNew && rv.stampedFor != t.s.State.Status, rv.builtOnly != rv.onlyNew:
					return reviewLoading
				case len(rv.files) == 0 && rv.onlyNew:
					return reviewNothingSince
				case len(rv.files) == 0:
					return reviewNothing
				}
				return reviewList
			}), func(show int) {
				switch show {
				case reviewLoading:
					loading("")
				case reviewNothingSince:
					emptyState(locales.ReviewNothingSinceSeen())
				case reviewNothing:
					emptyState(locales.ReviewNothing())
				default:
					a.reviewPatches(t)
				}
			})
		})
	})
	a.confirmView(&rv.confirm)
}

// reviewPatches is the list of the files to review, a header and a patch
// each.
func (a *App) reviewPatches(t *tab) {
	rv := &t.rev
	if rv.scrolled == nil {
		rv.scrolled = ui.NewScrollState()
	}
	listed := ui.NewMemo(live(a, func() uint32 { return rv.rowsGen }))
	// st is the status the list's rows are of, which its keys read: set
	// with them.
	var st *status.Status
	rows := func() []reviewRow {
		listed.Get()
		st = rv.filesOf
		return rv.rows
	}
	ui.List(rows, func(r reviewRow) reviewKey { return reviewKey{string(st.Path(int(r.e))), r.body} }, func(r reviewRow, _ ui.ListRow) {
		if r.body {
			a.reviewBody(t, st, int(r.e))
		} else {
			a.reviewHeader(t, st, int(r.e))
		}
	}).Header(func(r reviewRow) bool { return !r.body }).Label(locales.ReviewChanges()).Style(s.Grow(1)).TrackScroll(rv.scrolled)
}

// rebuildReview lists the files to review again, off the main thread,
// when the status, the choice of only new files, or what was seen
// changed. Main thread only.
func (a *App) rebuildReview(t *tab, st *status.Status) {
	rv := &t.rev
	if rv.building || rv.builtFor == st && rv.builtOnly == rv.onlyNew && rv.builtGen == rv.gen {
		return
	}
	rv.building = true
	onlyNew, gen := rv.onlyNew, rv.gen
	listing := rv.rowsGen + 1
	// seen and stamps are replaced, never changed in place, so the
	// goroutine may read them.
	seen, stamps, update := rv.seen, rv.stamps, a.Update
	a.goWork(t, func() {
		files := reviewFiles(st, onlyNew, seen, stamps)
		rows := make([]reviewRow, 0, 2*len(files))
		for _, e := range files {
			rows = append(rows, reviewRow{e: e, gen: listing}, reviewRow{e: e, body: true, gen: listing})
		}
		update(func() {
			if !rv.building {
				return
			}
			rv.building = false
			rv.files, rv.rows, rv.rowsGen, rv.filesOf = files, rows, listing, st
			rv.builtFor, rv.builtOnly, rv.builtGen = st, onlyNew, gen
		})
	})
}

// reviewFiles are the entries of st with changes not staged, and with
// onlyNew those changed since they were marked seen.
func reviewFiles(st *status.Status, onlyNew bool, seen, stamps map[string]fileStamp) []int32 {
	var out []int32
	for i := range st.Len() {
		if !inSection(st, i, secUnstaged) {
			continue
		}
		if onlyNew && seen != nil {
			p := string(st.Path(i))
			if s, ok := seen[p]; ok && s == stamps[p] {
				continue
			}
		}
		out = append(out, int32(i))
	}
	return out
}

// stampReview reads, off the main thread, the size and time of each file
// to review, for st, unless there are more than reviewStampMax.
func (a *App) stampReview(t *tab, st *status.Status) {
	rv := &t.rev
	if rv.stampedFor == st || rv.stamping {
		return
	}
	rv.stamping = true
	root, update := t.s.Where().WorkTree, a.Update
	a.goWork(t, func() {
		n := 0
		for i := range st.Len() {
			if inSection(st, i, secUnstaged) {
				n++
			}
		}
		var stamps map[string]fileStamp
		if n <= reviewStampMax {
			stamps = stampFiles(root, st, n)
		}
		update(func() {
			if !rv.stamping {
				return
			}
			rv.stamping = false
			if t.s.State.Status == st {
				rv.stamps, rv.stampedFor = stamps, st
				rv.gen++
			}
		})
	})
}

// stampFiles reads the size and time of the n files of st to review.
func stampFiles(root string, st *status.Status, n int) map[string]fileStamp {
	stamps := make(map[string]fileStamp, n)
	for i := range st.Len() {
		if !inSection(st, i, secUnstaged) {
			continue
		}
		p := string(st.Path(i))
		fi, err := os.Lstat(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			stamps[p] = fileStamp{missing: true}
			continue
		}
		stamps[p] = fileStamp{size: fi.Size(), mtime: fi.ModTime().UnixNano(), mode: fi.Mode()}
	}
	return stamps
}

// reviewButtons are the buttons on the lines selected of a file's patch:
// how many there are, and whether they can be discarded and kept.
type reviewButtons struct {
	n             int
	discard, keep bool
}

func (a *App) reviewHeader(t *tab, st *status.Status, e int) {
	rv := &t.rev
	path := string(st.Path(e))
	ro := a.when(func() bool { return t.s.Queue == nil })
	// target is the lines selected of the file's patch, and its patch:
	// its body's item, which goes while the body is scrolled away.
	target := func() (lineTarget, func(int) bool, int) {
		it := rv.items[path]
		if it == nil {
			return lineTarget{}, nil, 0
		}
		picked, n := it.pv.selectedLines()
		return lineTarget{p: it.res.Parsed, path: path, pv: &it.pv}, picked, n
	}
	ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
		shown, _ := showPath(path)
		pathLabel(shown).Style(s.FontWeight(s.Bold), s.Grow(1))
		ui.Text(entryWords(st, e, secUnstaged)).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
		ui.DynamicOn(live(a, func() diff.Lines { return t.cv.entryLines(st, e, secUnstaged) }), fileLines)
		ui.DynamicOn(live(a, func() reviewButtons {
			it := rv.items[path]
			if it == nil {
				return reviewButtons{}
			}
			if _, _, n := target(); partialOK(it.res, it.key) && n > 0 {
				return reviewButtons{n, linesOK(it.res, true), linesOK(it.res, false)}
			}
			return reviewButtons{}
		}), func(b reviewButtons) {
			if b.discard {
				ui.Button(locales.ReviewDiscardLines(b.n)).Disabled(ro).OnClick(a.on(func() {
					if lt, picked, n := target(); n > 0 {
						a.askDiscardLinesOf(t, lt, &rv.confirm, picked)
					}
				}))
			}
			if b.keep {
				ui.Button(locales.ReviewKeepLines(b.n)).Disabled(ro).OnClick(a.on(func() {
					if lt, picked, n := target(); n > 0 {
						a.applyLinesOf(t, lt, picked, true, false)
					}
				}))
			}
		})
		ui.Button(locales.ReviewDiscardFile()).Label(locales.ReviewDiscardPath(shown)).Disabled(ro).OnClick(a.on(func() {
			switch {
			case st.Kind(e) == status.Untracked:
				a.askDiscardPaths(t, &rv.confirm, discardSet{untracked: []string{path}})
			case intentToAdd(st, e):
				a.askDiscardPaths(t, &rv.confirm, discardSet{intent: []string{path}})
			default:
				a.askDiscardPaths(t, &rv.confirm, discardSet{tracked: []string{path}})
			}
		}))
		ui.Button(locales.ReviewKeepFile()).Label(locales.ReviewKeepPath(shown)).Disabled(ro).OnClick(a.on(func() {
			if _, err := t.s.Submit(write.Stage(t.s.Where(), paths(st, []int32{int32(e)}))); err != nil {
				a.notice = errText(err)
			}
		}))
	})
}

// What a file's body shows of its patch.
const (
	reviewShowsError = iota
	reviewShowsReading
	reviewShowsTooLarge
	reviewShowsNoDifferences
	reviewShowsSubmodule
	reviewShowsBinary
	reviewShowsCannot
	reviewShowsBuilding
	reviewShowsPatch
)

// reviewLook is what a file's body shows, made anew as it changes: the
// viewer of the patch p as d, with actions on its changes when partial.
type reviewLook struct {
	shows   int
	err     string
	endings string
	p       *diff.Parsed
	d       *editor.DiffState
	partial bool
	whole   bool
}

func (a *App) reviewBody(t *tab, st *status.Status, e int) {
	rv := &t.rev
	path := string(st.Path(e))
	it := rv.item(path)
	rv.show(it)
	ro := a.when(func() bool { return t.s.Queue == nil })
	// The patch is wanted for the status and the whitespace option as
	// they are: read, one file at a time, for the bodies shown.
	a.keep(func() {
		key := diffKey{path: path, src: diff.Unstaged, st: st, ws: diff.Whitespace(a.diffOpts().ws)}
		if st.Kind(e) == status.Untracked {
			key.src = diff.Untracked
		}
		key.orig = renamedFrom(st, e, key.src)
		if it.key != key && rv.loading == nil {
			sides := patchSides(st, e, key.src)
			sides.Max = reviewSideMax
			a.loadReview(t, reviewWant{it: it, key: key, sides: sides})
		}
	})
	note := func(text string) {
		ui.Text(text).Style(s.TextColor(s.Palette.TextMuted), s.Padding(spaceL, insetX))
	}
	ui.DynamicOn(live(a, func() reviewLook {
		res, p, pv := it.res, it.res.Parsed, &it.pv
		switch {
		case res.Err != nil:
			return reviewLook{shows: reviewShowsError, err: errText(res.Err)}
		case p == nil:
			return reviewLook{shows: reviewShowsReading}
		case res.Truncated:
			return reviewLook{shows: reviewShowsTooLarge}
		case len(p.Files) == 0 || len(p.Hunks) == 0 && !p.Files[0].Binary:
			return reviewLook{shows: reviewShowsNoDifferences}
		case pv.sub != nil:
			return reviewLook{shows: reviewShowsSubmodule}
		case p.Files[0].Binary:
			return reviewLook{shows: reviewShowsBinary}
		case pv.failed:
			return reviewLook{shows: reviewShowsCannot}
		case pv.d == nil:
			return reviewLook{shows: reviewShowsBuilding}
		}
		return reviewLook{shows: reviewShowsPatch, endings: pv.endings, p: p, d: pv.d, partial: partialOK(res, it.key), whole: wholeFile(p)}
	}), func(look reviewLook) {
		switch look.shows {
		case reviewShowsError:
			errorMessage(look.err)
		case reviewShowsReading, reviewShowsBuilding:
			ui.Row().Style(s.Padding(spaceL, insetX)).Children(func() { ui.Spinner().Label(locales.CommonLoading()) })
		case reviewShowsTooLarge:
			ui.Row().Style(s.Padding(spaceM, insetX), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				ui.Text(locales.ReviewTooLarge()).Style(s.TextColor(s.Palette.TextMuted))
				ui.Button(locales.ReviewShowInChanges()).Label(locales.ReviewShowPathInChanges(path)).OnClick(a.on(func() {
					t.sel, t.cv.want = "changes", path
					t.cv.findWanted()
				}))
			})
		case reviewShowsNoDifferences:
			note(locales.ReviewNoDifferences())
		case reviewShowsSubmodule:
			note(locales.ReviewSubmoduleChange())
		case reviewShowsBinary:
			note(locales.ReviewBinary())
		case reviewShowsCannot:
			note(locales.ReviewCannotShow())
		default:
			a.reviewPatch(t, it, path, look, ro)
		}
	})
}

// reviewPatch is the viewer of a file's patch in the review, as look
// says, with actions on its changes.
func (a *App) reviewPatch(t *tab, it *reviewItem, path string, look reviewLook, ro func() bool) {
	rv := &t.rev
	pv, d := &it.pv, look.d
	if look.endings != "" {
		ui.Text(locales.ReviewLineEndings(look.endings)).
			Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning), s.Padding(rowPadY, insetX))
	}
	var actions func(change int)
	if look.partial {
		lt := lineTarget{p: look.p, path: path, pv: pv}
		actions = func(change int) {
			lines := pv.changeLines(change)
			ui.Button(locales.ReviewDiscardChange()).Disabled(ro).OnClick(a.on(func() {
				a.askDiscardLinesOf(t, lt, &rv.confirm, lines)
			}))
			ui.Button(locales.ReviewKeep()).Disabled(ro).OnClick(a.on(func() {
				a.applyLinesOf(t, lt, lines, true, false)
			}))
		}
	}
	// The viewer follows the options as they change, and the lines
	// selected show their buttons on the file's header.
	a.keep(func() {
		was := diffLookOf(d)
		a.setDiffView(d, true, actions)
		if look.whole {
			d.Layout, d.Connectors = editor.DiffUnified, false
		}
		d.FitContent = true
		if d.OnLineSelection == nil {
			d.OnLineSelection = func(editor.DiffLineRange) { a.changed() }
		}
		if diffLookOf(d) != was {
			d.Refresh()
		}
	})
	a.diffViewer(d, true, func() bool { return look.whole }, func(el ui.Element) { el.Style(s.Width(s.Fill)) })
}

// diffLook is what the review sets of a viewer, to refresh it as it
// changes.
type diffLook struct {
	layout                              editor.DiffLayout
	wrap, fit, lines, hunks, connectors bool
	theme                               *editor.Theme
}

func diffLookOf(d *editor.DiffState) diffLook {
	return diffLook{d.Layout, d.Wrap, d.FitContent, d.LineSelection, d.HunkActions, d.Connectors, d.Theme}
}

// loadReview reads the patch a file shown wants, one at a time.
func (a *App) loadReview(t *tab, w reviewWant) {
	rv := &t.rev
	it, key := w.it, w.key
	rv.loading, it.key = it, key
	req := diff.PatchRequest{Source: key.src, Paths: key.paths(), Context: -1, MaxBytes: reviewPatchMax, Whitespace: key.ws, Renames: key.orig != ""}
	t.s.PatchIn(&rv.slot, req, w.sides, func(res session.PatchResult) {
		if rv.loading == it {
			rv.loading = nil
		}
		if it.key != key {
			return
		}
		if reopened(res.Err) {
			// Wanted again as shown next, the patch shown staying.
			it.key = diffKey{}
			return
		}
		it.res = res
		a.setPatch(&it.pv, res)
	})
}

// show counts it shown by a body, while the body making it shows.
func (rv *reviewState) show(it *reviewItem) {
	if rv.shown == nil {
		rv.shown = map[*reviewItem]int{}
	}
	rv.tick++
	it.used = rv.tick
	rv.shown[it]++
	ui.OnCleanup(func() {
		rv.tick++
		it.used = rv.tick
		if rv.shown[it]--; rv.shown[it] <= 0 {
			delete(rv.shown, it)
		}
	})
}

// trim lets go of the patches of files not shown, the least recently
// shown first, past the bounds.
func (rv *reviewState) trim() {
	size := func(it *reviewItem) int {
		n := len(it.res.Old) + len(it.res.New)
		if p := it.res.Parsed; p != nil {
			n += len(p.Text)
		}
		return n
	}
	total := 0
	for _, it := range rv.items {
		total += size(it)
	}
	if total <= reviewKeepMax && len(rv.items) <= reviewKeepN {
		return
	}
	type aged struct {
		path string
		used uint64
	}
	var old []aged
	for p, it := range rv.items {
		if rv.shown[it] == 0 && it != rv.loading {
			old = append(old, aged{p, it.used})
		}
	}
	slices.SortFunc(old, func(x, y aged) int {
		switch {
		case x.used < y.used:
			return -1
		case x.used > y.used:
			return 1
		}
		return 0
	})
	for _, o := range old {
		if total <= reviewKeepMax && len(rv.items) <= reviewKeepN {
			break
		}
		total -= size(rv.items[o.path])
		delete(rv.items, o.path)
	}
}
