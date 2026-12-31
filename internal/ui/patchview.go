package ui

import (
	"bytes"
	"fmt"
	"path"
	"strings"
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"ramus/internal/git/diff"
	"ramus/internal/git/redact"
	"ramus/internal/session"
	"ramus/locales"
)

// diffOptions are how every patch shows: the layouts and wrapping are
// kept in the settings, white space for the session. The review has a
// layout of its own (reviewSplit): it has the window's width, where a
// patch beside a list may not.
type diffOptions struct {
	split, reviewSplit int // 0 unified, 1 side by side
	// noWrap keeps each line of a patch on one line; they wrap unless
	// the user asks.
	noWrap bool
	ws     int // a diff.Whitespace
	// picture is how a picture's sides compare; svg is 1 where a picture
	// git diffs as text, as SVG, shows as one, 0 where as its text. swipe
	// and onion are where their sliders stand, from 0, the before side,
	// to 1, the after one.
	picture, svg int
	swipe, onion float64
}

// layout is the layout of the review's patches, or of the others.
func (o *diffOptions) layout(review bool) *int {
	if review {
		return &o.reviewSplit
	}
	return &o.split
}

func (a *App) diffOpts() *diffOptions {
	o := &a.diff
	if !o.loaded {
		o.loaded = true
		if a.Settings.DiffSplit {
			o.split = 1
		}
		if !a.Settings.ReviewUnified {
			o.reviewSplit = 1
		}
		o.noWrap = a.Settings.DiffNoWrap
		o.picture = min(max(a.Settings.PictureCompare, pictureSideBySide), pictureDifference)
		if a.Settings.SVGAsPicture {
			o.svg = 1
		}
		o.swipe, o.onion = 0.5, 0.5
	}
	return &o.diffOptions
}

// diffBar is a row of the options of the patch shown: white space,
// wrapping and layout, the review's or the others', then what more
// makes. A change of layout or wrapping is saved in the settings.
func (a *App) diffBar(review bool, more func()) {
	a.patchBar(review, nil, more)
}

// patchBar is diffBar, with the options of text left out while text
// reports false: a binary file's patch has no lines for them to change.
// A nil text is always true.
func (a *App) patchBar(review bool, text func() bool, more func()) {
	c := ui.Current()
	o := a.diffOpts()
	if text == nil {
		text = func() bool { return true }
	}
	// A toolbar: what does not fit a narrow patch goes into its menu. Its
	// buttons pad their text by the theme's 2.5 steps, so that the first
	// one's text starts at insetX, under the file's name above it.
	ui.Toolbar(func() {
		ui.Show(a.when(text), func() {
			ws := []string{locales.DiffAllWhiteSpace(), locales.DiffIgnoreSpaceChanges(), locales.DiffIgnoreAllSpace()}
			// The button's label is the choice: made again as it changes.
			ui.DynamicOn(live(a, func() int { return o.ws }), func(chosen int) {
				ui.PopoverMenuButton(ws[chosen], func(m *ui.Menu) {
					for i, label := range ws {
						m.Item(label).Checked(o.ws == i).OnClick(a.on(func() { o.ws = i }))
					}
				})
			})
			wrap := field(a, &o.noWrap)
			layout := field(a, o.layout(review))
			// What the user chose, not what another window set, is saved.
			save := a.on(func() {
				o.noWrap, *o.layout(review) = wrap.Peek(), layout.Peek()
				a.Settings.DiffSplit, a.Settings.ReviewUnified, a.Settings.DiffNoWrap = o.split == 1, o.reviewSplit == 0, o.noWrap
				a.keepSettingsOr(locales.DiffSettingsNotSaved)
			})
			ui.Checkbox(wrap, locales.DiffNoWrap()).OnChange(save)
			ui.Segmented(layout, locales.DiffUnified(), locales.DiffSplit()).OnChange(save)
			ui.Spacer()
			if more != nil {
				more()
			}
		}, func() {
			ui.Spacer()
			if more != nil {
				more()
			}
		})
	}).Label(locales.DiffOptions()).Style(s.Padding(func() s.Edges {
		return s.Pad(0, insetX, spaceS, insetX-c.Theme().Space(2.5))
	}))
}

// patchView is one file's patch in mygo's diff viewer, with what maps the
// viewer's lines and changes back to the parsed patch.
type patchView struct {
	gen int
	// stale is set once the patch of gen is replaced, for the work off
	// the main thread on it to stop; nil for none.
	stale *staleness
	// life ends with the repository the view shows the patch of, for the
	// work waiting on its behalf to stop waiting; nil for none.
	life <-chan struct{}
	// d is nil until the viewer is built, off the main thread.
	d     *editor.DiffState
	p     *diff.Parsed
	whole bool // the viewer has the whole files, numbered as they are
	runs  []diff.Span
	// oldAt and newAt are the line in p of each line of the viewer's
	// sides, -1 for none.
	oldAt, newAt []int32
	// endings says a change of line endings, "" for none.
	endings string
	// failed is a patch the viewer could not take.
	failed bool
	// scrollTo is where the viewer it replaced was scrolled, for the same
	// file read again, which the viewer takes once it has laid out its
	// lines; -1 for none.
	scrollTo float64
	// pics is the file's sides as pictures, for a picture.
	pics pictureState
	// sub is a submodule's change, shown as the commits it moves over.
	sub *subChange
	// picked is selectedLines as of the viewer's selection it was worked
	// out for: what the header shows asks for it at each change of the
	// state, and a selection can hold a whole patch's lines.
	picked pickedLines
}

// staleness says that a patch was replaced: Load reports it, and Done is
// closed then, for work waiting on something else to stop waiting. A nil
// staleness is never set.
type staleness struct {
	once sync.Once
	done chan struct{}
}

func newStaleness() *staleness { return &staleness{done: make(chan struct{})} }

// set marks the patch replaced.
func (s *staleness) set() {
	if s != nil {
		s.once.Do(func() { close(s.done) })
	}
}

// Load reports whether the patch was replaced.
func (s *staleness) Load() bool {
	select {
	case <-s.Done():
		return true
	default:
		return false
	}
}

// Done is closed once the patch is replaced; nil, never closed, for a
// nil staleness.
func (s *staleness) Done() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.done
}

// pickedLines is selectedLines of a viewer's selection.
type pickedLines struct {
	d      *editor.DiffState
	r      editor.DiffLineRange
	chosen func(int) bool
	n      int
}

// subChange is a submodule's change: its commits before and after, and
// the commits between them once read.
type subChange struct {
	path     string
	old, new []byte
	dirty    bool
	asked    bool
	rng      *session.SubmoduleRange
}

// setPatch builds the viewer of res off the main thread: with the whole
// files when res has them and the patch makes one from the other, so the
// lines around its hunks unfold, else of the patch alone.
func (a *App) setPatch(pv *patchView, res session.PatchResult) {
	if res.Parsed != nil && res.Parsed == pv.p {
		// A refresh that left the file as it was hands back the patch
		// kept; the viewer, its scroll and its selection stay.
		return
	}
	pv.gen++
	pv.stale.set()
	stale := newStaleness()
	pv.stale = stale
	gen, update := pv.gen, a.Update
	scroll := -1.0
	if pv.d != nil && pv.p != nil && res.Parsed != nil && len(pv.p.Files) > 0 && len(res.Parsed.Files) > 0 &&
		pv.p.Path(0) == res.Parsed.Path(0) {
		scroll = pv.d.ScrollY()
	}
	pv.d, pv.p, pv.failed, pv.pics, pv.sub, pv.picked = nil, res.Parsed, false, pictureState{}, nil, pickedLines{}
	p := res.Parsed
	if p == nil || len(p.Files) == 0 {
		return
	}
	if old, new, dirty, ok := p.Submodule(0); ok {
		pv.sub = &subChange{path: p.Path(0), old: old, new: new, dirty: dirty}
		return
	}
	picture := res.HasSides && isPicture(p.Path(0))
	if picture {
		pv.pics.sides, pv.pics.notFetched = [2][]byte{res.Old, res.New}, res.NotFetched
	}
	// git diffs a picture in LFS as its pointers, as text.
	// The view decodes the pictures it shows, where it knows the
	// repository whose closing ends the wait for their turn.
	if p.Files[0].Binary || res.LFS && picture {
		pv.pics.lfs = res.LFS && picture
		pv.pics.binary = picture
		return
	}
	if picture {
		pv.pics.text = true
	}
	a.goWork(nil, func() {
		if stale.Load() {
			// Another file shown since: its viewer is built instead.
			return
		}
		next := patchView{p: p, d: &editor.DiffState{Indicators: editor.DiffClassic}, scrollTo: scroll, stale: stale}
		fps, err := editor.ParsePatch(string(p.Text))
		if err != nil || len(fps) == 0 {
			update(func() {
				if pv.gen == gen {
					pv.failed = true
				}
			})
			return
		}
		if stale.Load() {
			return
		}
		// The sides of a file in LFS are its content, not the pointers
		// the patch is of.
		if res.HasSides && !res.LFS {
			next.whole = next.d.SetPatchFiles(fps[0], string(res.Old), string(res.New)) == nil
		}
		if !next.whole {
			next.d.SetPatch(fps[0])
		}
		highlightMetal(next.d, fps[0])
		next.runs = p.Runs(0)
		next.oldAt, next.newAt = p.SideLines(0, next.whole)
		next.endings = p.LineEndings(0)
		update(func() {
			if pv.gen == gen {
				// The pictures may have decoded first.
				next.gen, next.pics = gen, pv.pics
				*pv = next
			}
		})
	})
}

// highlightMetal highlights d, which shows p, as C++ when p is of a Metal
// shader: mygo knows no language for .metal. Delete it, its call and its
// test once the pinned mygo has https://github.com/egoist/mygo/pull/5091,
// which adds the extension to C++.
func highlightMetal(d *editor.DiffState, p editor.FilePatch) {
	name := p.NewName
	if name == "" {
		name = p.OldName
	}
	if !strings.EqualFold(path.Ext(name), ".metal") {
		return
	}
	l := editor.LanguageNamed("C++")
	d.Old.SetLanguage(l)
	d.New.SetLanguage(l)
}

// changeLines is the lines of the viewer's change i, as Select takes
// them.
func (pv *patchView) changeLines(i int) func(int) bool {
	if i < 0 || i >= len(pv.runs) {
		return func(int) bool { return false }
	}
	r := pv.runs[i]
	return func(l int) bool { return uint32(l) >= r.Start && uint32(l) < r.End }
}

// selectedLines is the changed lines of the lines selected in the
// viewer, and how many.
func (pv *patchView) selectedLines() (func(int) bool, int) {
	if pv.d == nil {
		return nil, 0
	}
	r, ok := pv.d.SelectedLines()
	if !ok {
		return nil, 0
	}
	if c := &pv.picked; c.d == pv.d && c.r == r && c.chosen != nil {
		return c.chosen, c.n
	}
	side, kind := pv.newAt, byte('+')
	if r.Side == editor.DiffOld {
		side, kind = pv.oldAt, '-'
	}
	set := map[int]bool{}
	for l := max(r.Start, 0); l <= r.End && l < len(side); l++ {
		if k := side[l]; k >= 0 && pv.p.Lines[k].Kind == kind {
			set[int(k)] = true
		}
	}
	chosen := func(i int) bool { return set[i] }
	pv.picked = pickedLines{d: pv.d, r: r, chosen: chosen, n: len(set)}
	return chosen, len(set)
}

func (pv *patchView) clearSelection() {
	if pv.d != nil {
		pv.d.SetSelectedLines(editor.DiffLineRange{}, false)
	}
}

// patchBody shows the viewer of the patch res gives, or why there is
// none, following it. actions, when set, makes the buttons on the change
// under the pointer, and lets lines be selected.
func (a *App) patchBody(t *tab, pv *patchView, res func() session.PatchResult, actions func(change int)) {
	a.patchBodyWith(t, pv, res, actions, nil)
}

// bodyKey is what patchBodyWith shows, and what it is made of.
type bodyKey struct {
	shows bodyShows
	// text is the error or the message shown.
	text string
	// gen is the patch's whose pictures show; d its viewer, and sub its
	// submodule's change.
	gen int
	d   *editor.DiffState
	sub *subChange
	// textPicture offers to show the picture git diffs as text as one;
	// endings is the change of line endings said above the viewer.
	textPicture bool
	endings     string
}

type bodyShows int

const (
	bodyLoading bodyShows = iota
	bodyError
	bodyEmpty
	bodySubmodule
	bodyPictures
	bodyNotPicture
	bodyFailed
	bodyViewer
)

// patchBodyWith is patchBody with decorate, when set, given the viewer
// before it is made, and again at each change of the state, to add what
// a review shows on its lines. It returns the element of the body, as
// wide as the viewer it holds.
func (a *App) patchBodyWith(t *tab, pv *patchView, res func() session.PatchResult, actions func(change int),
	decorate func(d *editor.DiffState)) ui.Element {
	// A picture git diffs as text shows as its text or as a picture, as
	// the user chooses; not in a review, whose threads are on its lines.
	textPicture := func() bool { return pv.pics.text && decorate == nil }
	a.keep(func() {
		pv.life = nil
		if t != nil {
			pv.life = t.s.Done()
		}
		if pv.pics.binary || textPicture() && a.diffOpts().svg == 1 {
			a.decodePictures(pv)
		}
	})
	body := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill))
	body.Children(func() {
		ui.DynamicOn(live(a, func() bodyKey { return a.patchShows(t, pv, res(), textPicture()) }), func(k bodyKey) {
			switch k.shows {
			case bodyLoading:
				if k.textPicture {
					a.textOrPictureRow()
				}
				loading("")
			case bodyError:
				errorMessage(k.text)
			case bodyEmpty:
				emptyState(k.text)
			case bodySubmodule:
				a.submoduleChange(t, k.sub)
			case bodyPictures:
				var lead func()
				if k.textPicture {
					lead = a.textOrPicture
				}
				a.pictures(pv, lead)
			case bodyNotPicture:
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					a.textOrPicture()
					emptyState(locales.PatchNotAPicture())
				})
			case bodyFailed:
				if k.textPicture {
					a.textOrPictureRow()
				}
				emptyState(locales.PatchCannotShow())
			default:
				if k.textPicture {
					a.textOrPictureRow()
				}
				a.patchViewer(pv, k, actions, decorate)
			}
		})
	})
	return body
}

// patchShows is what patchBodyWith shows of res, whose viewer is pv's.
func (a *App) patchShows(t *tab, pv *patchView, res session.PatchResult, textPicture bool) bodyKey {
	p := res.Parsed
	switch {
	case res.Err != nil:
		return bodyKey{shows: bodyError, text: errText(res.Err)}
	case p == nil:
		return bodyKey{shows: bodyLoading}
	case len(p.Files) == 0 || len(p.Hunks) == 0 && !p.Files[0].Binary:
		return bodyKey{shows: bodyEmpty, text: locales.PatchNoDifferences()}
	case pv.sub != nil && t != nil:
		return bodyKey{shows: bodySubmodule, sub: pv.sub}
	case p.Files[0].Binary && (pv.pics.images[0] != nil || pv.pics.images[1] != nil), pv.pics.lfs && pv.pics.pictured:
		return bodyKey{shows: bodyPictures, gen: pv.gen}
	case pv.pics.lfs:
		return bodyKey{shows: bodyLoading}
	case p.Files[0].Binary:
		return bodyKey{shows: bodyEmpty, text: binarySizes(res)}
	}
	if textPicture && a.diffOpts().svg == 1 {
		switch ps := &pv.pics; {
		case !ps.pictured:
			return bodyKey{shows: bodyLoading}
		case ps.images[0] == nil && ps.images[1] == nil:
			return bodyKey{shows: bodyNotPicture}
		}
		return bodyKey{shows: bodyPictures, gen: pv.gen, textPicture: true}
	}
	switch {
	case pv.failed:
		return bodyKey{shows: bodyFailed, textPicture: textPicture}
	case pv.d == nil:
		return bodyKey{shows: bodyLoading, textPicture: textPicture}
	}
	return bodyKey{shows: bodyViewer, d: pv.d, textPicture: textPicture, endings: pv.endings}
}

// viewerOptions are what the viewer of a patch is set to from the
// state: the layout and wrapping chosen, and the theme's colors.
type viewerOptions struct {
	split  int
	noWrap bool
	theme  *editor.Theme
}

// patchViewer shows k.d, pv's viewer, set to the options chosen and to
// what decorate adds, followed as they change.
func (a *App) patchViewer(pv *patchView, k bodyKey, actions func(change int), decorate func(d *editor.DiffState)) {
	if k.endings != "" {
		// The engine names the change as "CRLF to LF" or "LF to CRLF".
		msg := locales.PatchEndingsToCRLF()
		if k.endings == "CRLF to LF" {
			msg = locales.PatchEndingsToLF()
		}
		ui.Text(msg).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning), s.Padding(rowPadY, insetX))
	}
	d := k.d
	set := func() {
		a.setDiffView(d, false, actions)
		if wholeFile(pv.p) {
			d.Layout, d.Connectors = editor.DiffUnified, false
		}
		d.Annotations, d.RenderAnnotation, d.OnGutterButton = nil, nil, nil
		if decorate != nil {
			decorate(d)
		}
		d.Refresh()
	}
	// The viewer is set again as the options change; what decorate adds
	// as its own state changes is the caller's to follow.
	o := a.diffOpts()
	ui.Watch(live(a, func() viewerOptions { return viewerOptions{o.split, o.noWrap, a.themes.code} }),
		func(viewerOptions, viewerOptions) { set() })
	a.diffViewer(d, false, func() bool { return wholeFile(pv.p) }, func(el ui.Element) {
		el.Style(s.Width(s.Fill), s.Height(s.Fill))
		if pv.scrollTo >= 0 {
			// The viewer takes where the one it replaced was scrolled once
			// it has laid out its lines.
			size := el.Size()
			ui.Watch(func() bool { return size.Get().Height > 0 }, func(laid, _ bool) {
				if laid && pv.d == d && pv.scrollTo >= 0 {
					d.SetScrollY(pv.scrollTo)
					pv.scrollTo = -1
				}
			})
		}
	})
}

// diffViewer makes d's viewer, and makes it again as the layout chosen
// or the Split Diffs setting changes, a file shown whole always
// unified: a viewer reads its layout only as it is made, and one told of
// another later keeps the sides it was made with. made styles the
// viewer.
func (a *App) diffViewer(d *editor.DiffState, review bool, whole func() bool, made func(el ui.Element)) {
	type shape struct {
		layout     editor.DiffLayout
		connectors bool
	}
	ui.DynamicOn(live(a, func() shape {
		l := editor.DiffUnified
		if !whole() {
			l = a.diffLayout(review)
		}
		return shape{l, l == editor.DiffSplit && a.Settings.DiffConnectors}
	}), func(sh shape) {
		d.Layout, d.Connectors = sh.layout, sh.connectors
		made(editor.DiffView(d))
	})
}

// diffLayout is the layout chosen for the review's patches or the
// others'.
func (a *App) diffLayout(review bool) editor.DiffLayout {
	if *a.diffOpts().layout(review) == 1 {
		return editor.DiffSplit
	}
	return editor.DiffUnified
}

// setDiffView sets the viewer to the options chosen, the review's or
// the others', with actions, when set, on the change under the pointer
// and lines that can be selected. It does not refresh the viewer: the
// caller does, once it set what more it sets, and only when what it set
// changed, as a refresh lays out every line again.
func (a *App) setDiffView(d *editor.DiffState, review bool, actions func(change int)) {
	o := a.diffOpts()
	d.Theme = a.themes.code
	d.Layout = a.diffLayout(review)
	d.Connectors = d.Layout == editor.DiffSplit && a.Settings.DiffConnectors
	d.Wrap = !o.noWrap
	d.LineSelection = actions != nil
	d.HunkActions = actions != nil
	d.RenderHunkActions = nil
	d.OnLineSelection = nil
	if actions != nil {
		d.RenderHunkActions = func(bar ui.Element, h *editor.DiffHunkActions) {
			bar.Style(s.Direction(s.Horizontal), s.Gap(spaceXS))
			i := h.Index
			bar.Children(func() { actions(i) })
		}
		// What acts on the lines selected shows beside the viewer.
		d.OnLineSelection = func(editor.DiffLineRange) { a.changed() }
	}
}

// binarySizes says a binary file's patch is one, with the sizes of its
// sides when they were read.
func binarySizes(res session.PatchResult) string {
	old, new := len(res.Old), len(res.New)
	switch {
	case !res.HasSides || old == 0 && new == 0:
		return locales.PatchBinary()
	case old == 0:
		return locales.PatchBinarySize(byteSize(int64(new)))
	case new == 0:
		return locales.PatchBinarySize(byteSize(int64(old)))
	}
	return locales.PatchBinarySizes(byteSize(int64(old)), byteSize(int64(new)))
}

// wholeFile reports whether p adds or removes a file's every line, which
// split would show beside an empty half: it is shown unified.
func wholeFile(p *diff.Parsed) bool {
	return p != nil && len(p.Hunks) == 1 && (p.Hunks[0].OldCount == 0 || p.Hunks[0].NewCount == 0)
}

// textOrPicture switches a picture git diffs as text between the two,
// for every such picture.
func (a *App) textOrPicture() {
	o := a.diffOpts()
	svg := field(a, &o.svg)
	ui.Segmented(svg, locales.PictureAsText(), locales.PictureAsPicture()).Label(locales.PictureShowAs()).OnChange(a.on(func() {
		o.svg = svg.Peek()
		a.Settings.SVGAsPicture = o.svg == 1
		a.keepSettingsOr(locales.DiffSettingsNotSaved)
	}))
}

// textOrPictureRow is textOrPicture on a row of its own, above the text.
func (a *App) textOrPictureRow() {
	ui.Row().Style(s.Padding(spaceM, insetX, rowPadY, insetX)).Children(func() { a.textOrPicture() })
}

// submoduleChange shows a submodule's change as a range of its commits,
// read from its repository in the work tree.
func (a *App) submoduleChange(t *tab, sc *subChange) {
	short := func(id []byte) string { return fmt.Sprintf("%.7x", id) }
	what := ""
	switch {
	case sc.old == nil:
		what = locales.PatchSubmoduleAdded(short(sc.new))
	case sc.new == nil:
		what = locales.PatchSubmoduleRemoved(short(sc.old))
	case bytes.Equal(sc.old, sc.new):
		what = locales.PatchSubmoduleAt(short(sc.new))
	default:
		what = locales.PatchSubmoduleMoves(short(sc.old), short(sc.new))
	}
	a.keep(func() {
		if sc.old != nil && sc.new != nil && !bytes.Equal(sc.old, sc.new) && !sc.asked {
			sc.asked = true
			t.s.LoadSubmoduleRange(sc.path, sc.old, sc.new, func(r session.SubmoduleRange) {
				if reopened(r.Err) {
					sc.asked = false // asked again as shown next
					return
				}
				sc.rng = &r
			})
		}
	})
	type shows struct {
		asked bool
		rng   *session.SubmoduleRange
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(spaceM), s.Padding(spaceL)).Children(func() {
		ui.Text(what).Style(s.FontWeight(s.Bold)).Selectable()
		if sc.dirty {
			ui.Text(locales.PatchSubmoduleDirty()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning))
		}
		ui.DynamicOn(live(a, func() shows { return shows{sc.asked, sc.rng} }), func(k shows) {
			r := k.rng
			switch {
			case k.asked && r == nil:
				ui.Spinner().Label(locales.CommonLoading())
				return
			case r == nil:
				return
			case r.Err != nil:
				ui.Text(errText(r.Err)).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted)).Selectable()
				return
			}
			submoduleCommits(r)
		})
	})
}

// submoduleCommits lists the commits a submodule's change adds and
// removes, as r says.
func submoduleCommits(r *session.SubmoduleRange) {
	type row struct {
		c       session.RangeCommit
		removed bool
	}
	var rows []row
	for _, rc := range r.Added {
		rows = append(rows, row{rc, false})
	}
	for _, rc := range r.Removed {
		rows = append(rows, row{rc, true})
	}
	added, removed := len(r.Added), len(r.Removed)
	var summary string
	switch {
	case removed > 0 && r.More:
		summary = locales.PatchSubmoduleSummaryRemovedMore(added, removed)
	case removed > 0:
		summary = locales.PatchSubmoduleSummaryRemoved(added, removed)
	case r.More:
		summary = locales.PatchSubmoduleSummaryMore(added)
	default:
		summary = locales.PatchSubmoduleSummary(added)
	}
	ui.Text(summary).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
	ui.List(rows, func(rc row) row { return rc }, func(rc row, _ ui.ListRow) {
		ui.Row().Style(s.Padding(rowPadY, insetX), s.Gap(spaceM), s.Width(s.Fill)).Children(func() {
			sign, col := "+", s.Palette.Success
			if rc.removed {
				sign, col = "-", s.Palette.Danger
			}
			ui.Text(sign).Style(s.Font("monospace"), s.FontSize(textSmall), s.TextColor(col), s.Width(12))
			ui.Text(rc.c.ID[:min(10, len(rc.c.ID))]).Style(s.Font("monospace"), s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
			ui.Text(redact.Control(rc.c.Subject)).Style(s.SingleLine(true), s.Grow(1))
		})
	}).RowLabel(func(rc row) string {
		subject := redact.Control(rc.c.Subject)
		if rc.removed {
			return locales.PatchSubmoduleCommitRemoved(subject)
		}
		return locales.PatchSubmoduleCommitAdded(subject)
	}).Label(locales.PatchSubmoduleCommits()).Style(s.Grow(1))
}

// fileLine is the line of the file, from 1, that line i of the viewer's
// side shows; 0 for none, as a hunk's header or a side's padding.
func (pv *patchView) fileLine(side editor.DiffSide, i int) int {
	if i < 0 {
		return 0
	}
	if pv.whole {
		return i + 1
	}
	at := pv.newAt
	if side == editor.DiffOld {
		at = pv.oldAt
	}
	if pv.p == nil || i >= len(at) || at[i] < 0 || int(at[i]) >= len(pv.p.Lines) {
		return 0
	}
	l := pv.p.Lines[at[i]]
	if side == editor.DiffOld {
		return int(l.Old)
	}
	return int(l.New)
}

// across is the line of the other side that line n of the file, from
// 1, on side faces when it is unchanged in the patch; 0 for a line added
// or removed, or none of the patch's.
func (pv *patchView) across(side editor.DiffSide, n int) int {
	if pv.p == nil || n <= 0 {
		return 0
	}
	for _, l := range pv.p.Lines {
		at, other := l.New, l.Old
		if side == editor.DiffOld {
			at, other = l.Old, l.New
		}
		if int(at) == n {
			if l.Kind != ' ' {
				return 0
			}
			return int(other)
		}
	}
	return 0
}

// viewLine is the line of the viewer's side that shows line n of the
// file, from 1; -1 when it shows none.
func (pv *patchView) viewLine(side editor.DiffSide, n int) int {
	if n <= 0 {
		return -1
	}
	if pv.whole {
		return n - 1
	}
	at := pv.newAt
	if side == editor.DiffOld {
		at = pv.oldAt
	}
	for i := range at {
		if pv.fileLine(side, i) == n {
			return i
		}
	}
	return -1
}

// inHunk reports whether line n of the file, from 1, on side is among
// the patch's hunks, context lines included: where a host takes a
// comment on a pull request's diff.
func (pv *patchView) inHunk(side editor.DiffSide, n int) bool {
	if pv.p == nil {
		return false
	}
	for _, h := range pv.p.Hunks {
		start, count := h.NewStart, h.NewCount
		if side == editor.DiffOld {
			start, count = h.OldStart, h.OldCount
		}
		if int32(n) >= start && int32(n) < start+count {
			return true
		}
	}
	return false
}
