package ui

import (
	"encoding/hex"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/cli"
	"ramus/internal/git/diff"
	"ramus/internal/git/pathsafe"
	"ramus/internal/git/redact"
	"ramus/internal/git/status"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/internal/tools"
	"ramus/locales"
)

// diffKey is what a shown patch was read for; a new status reads it again.
type diffKey struct {
	path string
	// orig is the path a renamed file had, "" when it was not renamed in
	// the section shown.
	orig string
	src  diff.Source
	st   *status.Status
	ws   diff.Whitespace
}

// diffState is the patch of the file chosen in the changes list.
type diffState struct {
	key     diffKey
	loading bool
	res     session.PatchResult
	// resKey is what res was read for: res stays shown while the patch
	// of key is read, and lines are applied only to the file they are of.
	resKey diffKey
	pv     patchView
	pager  patchPager
	// load reads the patch again for the pager's next step.
	load func()
}

func newDiffState() diffState { return diffState{} }

// chosenFile is the file row chosen in the changes list, if any: an
// entry's, or a file's in an untracked folder.
func (cv *changesState) chosenFile() (changeRow, bool) {
	m := cv.model
	if m == nil || cv.chosen < 0 || cv.chosen >= len(m.rows) || !fileRow(m.rows[cv.chosen]) {
		return changeRow{}, false
	}
	return m.rows[cv.chosen], true
}

// paneKind is what the patch's pane shows for the row chosen.
type paneKind int

const (
	paneNone paneKind = iota
	// paneClean is the clean work tree's pane.
	paneClean
	paneConflict
	paneFolder
	paneFile
)

// paneKey is what the patch's pane is made for: the panes of another
// file, or of the same file in another section, are made anew.
type paneKey struct {
	kind   paneKind
	path   string
	staged bool
}

// paneShown is what the patch's pane shows of the changes view's
// state.
func (t *tab) paneShown() paneKey {
	cv := &t.cv
	r, ok := cv.chosenFile()
	if !ok {
		if m := cv.model; m != nil && len(m.rows) == 0 && m.filter == "" {
			return paneKey{kind: paneClean}
		}
		return paneKey{}
	}
	m := cv.model
	if r.sec == secConflicts {
		return paneKey{kind: paneConflict, path: string(m.st.Path(int(r.idx)))}
	}
	p := m.path(r)
	if strings.HasSuffix(p, "/") {
		// git diffs no folder: a patch of it would say there is no
		// difference. Its files are listed under it instead.
		return paneKey{kind: paneFolder, path: p}
	}
	return paneKey{kind: paneFile, path: p, staged: r.sec == secStaged}
}

func (a *App) detail(t *tab) {
	cv := &t.cv
	a.keep(func() {
		k := t.paneShown()
		if k.kind != paneConflict {
			// The conflicted file left for another: its read stops.
			t.merge.stopLoad()
		}
		if k.kind != paneFile {
			return
		}
		r, _ := cv.chosenFile()
		m := cv.model
		i := int(r.idx)
		key := diffKey{path: k.path, src: diff.Unstaged, st: m.st, ws: diff.Whitespace(a.diffOpts().ws)}
		sides := session.Sides{WorkTreePath: k.path}
		if r.kind == rowFile {
			switch {
			case r.sec == secStaged:
				key.src = diff.Staged
			case m.st.Kind(i) == status.Untracked:
				key.src = diff.Untracked
			}
			key.orig = renamedFrom(m.st, i, key.src)
			sides = patchSides(m.st, i, key.src)
		} else {
			key.src = diff.Untracked
		}
		a.readPatch(t, key, sides)
	})
	ui.DynamicOn(live(a, t.paneShown), func(k paneKey) {
		switch k.kind {
		case paneNone:
			emptyPane()
		case paneClean:
			a.cleanTree(t)
		case paneConflict:
			a.mergeEditor(t, k.path)
		case paneFolder:
			a.folderPane(t)
		default:
			a.fileDetail(t, k.staged)
		}
	})
}

// fileDetail is the patch's pane of the file chosen, staged or not.
func (a *App) fileDetail(t *tab, staged bool) {
	d := &t.cv.diff
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		a.diffHeader(t, staged)
		a.pagerNotice(&d.pager, func() session.PatchResult { return d.res }, func() bool { return d.loading },
			func() string { return locales.PatchShownInPartNoStaging(sizeText(d.pager.max())) }, func() { d.load() })
		a.whitespaceNotice(d)
		res := func() session.PatchResult {
			if d.loading && d.res.Parsed == nil {
				return session.PatchResult{}
			}
			return d.res
		}
		ui.DynamicOn(live(a, d.partialOK), func(ok bool) {
			var actions func(change int)
			if ok {
				actions = func(change int) { a.changeActions(t, staged, change) }
			}
			a.patchBody(t, &d.pv, res, actions)
		})
	})
}

// readPatch reads the patch of key, whose whole files sides names, into
// the changes view's, unless that is the one it holds.
func (a *App) readPatch(t *tab, key diffKey, sides session.Sides) {
	d := &t.cv.diff
	if d.key == key {
		return
	}
	if d.key.path != key.path || d.key.src != key.src {
		d.pager = patchPager{}
	}
	if d.resKey.path != key.path || d.resKey.src != key.src {
		// The lines picked are of the file shown, not of the one chosen.
		d.pv.clearSelection()
	}
	d.key = key
	var load func()
	load = func() {
		d.loading = true
		req := diff.PatchRequest{Source: key.src, Paths: key.paths(), Context: -1, MaxBytes: d.pager.max(), Whitespace: key.ws, Renames: key.orig != ""}
		sides.Max = d.pager.sides()
		t.s.Patch(req, sides, func(res session.PatchResult) {
			if d.key != key {
				return
			}
			if reopened(res.Err) {
				// Read again as shown next, the patch shown staying.
				d.key, d.loading = diffKey{}, false
				return
			}
			d.res, d.resKey = res, key
			a.setPatch(&d.pv, res)
			if d.pager.more(res) {
				load()
				return
			}
			d.loading = false
		})
	}
	d.load = load
	load()
}

// renamedFrom is the old path of entry i when status found it renamed in
// the part src shows: staged, or in the work tree for a file added with
// intent to add.
func renamedFrom(st *status.Status, i int, src diff.Source) string {
	if st.Kind(i) != status.Renamed {
		return ""
	}
	x, y := st.XY(i)
	if (src == diff.Staged && x == 'R') || (src == diff.Unstaged && y == 'R') {
		return string(st.OrigPath(i))
	}
	return ""
}

// paths are what the patch is read for: the old path first for a rename.
func (k diffKey) paths() []string {
	if k.orig != "" {
		return []string{k.orig, k.path}
	}
	return []string{k.path}
}

// patchSides names the whole files of a work-tree change: what the index
// or HEAD holds, and the work tree's file or the index's.
func patchSides(st *status.Status, i int, src diff.Source) session.Sides {
	path := string(st.Path(i))
	modes := st.Modes(i)
	switch src {
	case diff.Untracked:
		return session.Sides{WorkTreePath: path}
	case diff.Staged:
		if ids := st.OIDs(i); len(ids) == 2 {
			return session.Sides{Old: ids[0], New: ids[1], Modes: [2]uint32{modes[0], modes[1]}}
		}
	default:
		if ids := st.OIDs(i); len(ids) == 2 {
			return session.Sides{Old: ids[1], WorkTreePath: path, Modes: [2]uint32{modes[1], modes[2]}}
		}
	}
	return session.Sides{}
}

// changeActions are the buttons on a change of the patch shown, staged
// or not.
func (a *App) changeActions(t *tab, staged bool, change int) {
	d := &t.cv.diff
	if !d.partialOK() {
		return
	}
	ro := a.when(func() bool { return t.s.Queue == nil })
	if staged {
		ui.Button(locales.DiffUnstage()).Disabled(ro).OnClick(a.on(func() {
			a.applyLines(t, d.pv.changeLines(change), true, true)
		}))
		return
	}
	ui.Button(locales.DiffDiscardChange()).Disabled(ro).OnClick(a.on(func() {
		a.askDiscardLines(t, d.pv.changeLines(change))
	}))
	ui.Button(locales.DiffStage()).Disabled(ro).OnClick(a.on(func() {
		a.applyLines(t, d.pv.changeLines(change), true, false)
	}))
}

// partialOK reports whether lines of this patch can be staged, unstaged
// or discarded one by one: not while the patch shown is another file's
// or section's, kept until the one chosen is read. A newer status of the
// same file may differ; git apply's context refuses a stale patch.
func (d *diffState) partialOK() bool {
	k, rk := d.key, d.resKey
	return k.path == rk.path && k.orig == rk.orig && k.src == rk.src && k.ws == rk.ws && partialOK(d.res, rk)
}

func partialOK(res session.PatchResult, key diffKey) bool {
	p := res.Parsed
	// Lines of a rename applied back would undo the rename with them. A
	// file in LFS shows its content, but its patch is of the pointers,
	// which a part of would break.
	return p != nil && len(p.Files) == 1 && !p.Files[0].Binary && !p.Files[0].Quoted &&
		!res.Truncated && !p.Cut && !res.LFS && key.src != diff.Untracked && key.ws == diff.AllWhitespace &&
		key.orig == ""
}

// linesOK reports whether lines chosen of a patch partialOK allows can be
// taken in the direction reverse says: not those of a new file to take
// back, nor of a deleted one to take, which git applies only whole.
func linesOK(res session.PatchResult, reverse bool) bool {
	return res.Parsed.Partial(0, reverse) == nil
}

// diffHeader is the header of the patch of the file chosen, staged or
// not: its path, its state and what can be done with it, or with the
// lines selected of it.
func (a *App) diffHeader(t *tab, staged bool) {
	cv, d := &t.cv, &t.cv.diff
	ro := a.when(func() bool { return t.s.Queue == nil })
	// The row chosen is read as the buttons are pressed: a new status
	// makes another of the same file.
	row := func() (*changeModel, changeRow, bool) {
		r, ok := cv.chosenFile()
		return cv.model, r, ok
	}
	picked := func() int {
		if !d.partialOK() {
			return 0
		}
		_, n := d.pv.selectedLines()
		return n
	}
	ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
		ui.DynamicOn(live(a, func() string {
			shown, _ := showPath(d.key.path)
			if d.key.orig != "" {
				// A rename names where the file came from, which a patch
				// of no differences in content would not show.
				from, _ := showPath(d.key.orig)
				shown = locales.DiffRenamedPath(from, shown)
			}
			return shown
		}), func(shown string) {
			pathLabel(shown).Style(s.FontWeight(s.Bold), s.Grow(1))
		})
		ui.Text(a.text(func() string {
			if m, r, ok := row(); ok {
				return cv.rowWords(m, r)
			}
			return ""
		})).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
		ui.DynamicOn(live(a, func() diff.Lines {
			if m, r, ok := row(); ok {
				return cv.rowLines(m, r)
			}
			return diff.Lines{}
		}), fileLines)
		// The file's own actions, which lines picked take the place of.
		ui.Show(a.when(func() bool { return picked() == 0 }), func() {
			if !staged {
				ui.Button(locales.DiffDiscardChange()).Label(locales.ChangesDiscardFiles(1)).Disabled(ro).OnClick(a.on(func() {
					if m, r, ok := row(); ok {
						a.discardRows(t, m, r.sec, []changeRow{r})
					}
				}))
			}
			label := locales.ChangesStageFiles(1)
			if staged {
				label = locales.ChangesUnstageFiles(1)
			}
			ui.Button(label).Disabled(ro).OnClick(a.on(func() {
				if m, r, ok := row(); ok {
					a.toggleStage(t, m, []changeRow{r})
				}
			}))
		})
		lines := func(reverse bool) func() bool {
			return func() bool { return picked() > 0 && linesOK(d.res, reverse) }
		}
		apply := func(reverse bool) func() {
			return a.on(func() {
				if chosen, n := d.pv.selectedLines(); n > 0 && d.partialOK() {
					a.applyLines(t, chosen, true, reverse)
				}
			})
		}
		if staged {
			ui.Show(a.when(lines(true)), func() {
				ui.Button(a.text(func() string { return locales.DiffUnstageLines(picked()) })).Disabled(ro).OnClick(apply(true))
			})
			return
		}
		ui.Show(a.when(lines(true)), func() {
			ui.Button(a.text(func() string { return locales.DiffDiscardLines(picked()) })).Disabled(ro).OnClick(a.on(func() {
				if chosen, n := d.pv.selectedLines(); n > 0 && d.partialOK() {
					a.askDiscardLines(t, chosen)
				}
			}))
		})
		ui.Show(a.when(lines(false)), func() {
			ui.Button(a.text(func() string { return locales.DiffStageLines(picked()) })).Disabled(ro).OnClick(apply(false))
		})
	})
	a.patchBar(false, func() bool { return a.showsText(d.res, &d.pv) }, func() {
		ui.Button(locales.ActionsOpenInEditor()).Disabled(a.when(func() bool { return !a.canOpenInEditor(t) })).OnClick(a.on(func() {
			a.openInEditor(t, d.key.path)
		}))
		ui.Button(locales.DiffOpenInTool()).Disabled(a.when(func() bool { return t.s.Queue == nil || d.key.src == diff.Untracked })).OnClick(a.on(func() {
			old, new := locales.CompareSideIndex(), locales.CompareSideWorkTree()
			if d.key.src == diff.Staged {
				old, new = locales.CompareSideHead(), locales.CompareSideIndex()
			}
			t.s.OpenDiffTool(session.DiffToolRequest{Paths: d.key.paths(), Cached: d.key.src == diff.Staged, Own: a.ownDiffTool(old, new)}, a.toolDone)
		}))
	})
}

// whitespaceNotice says why lines cannot be staged while white space is
// ignored, which the viewer otherwise drops without a word, and offers to
// show it all.
func (a *App) whitespaceNotice(d *diffState) {
	ui.Show(a.when(func() bool {
		all := d.key
		all.ws = diff.AllWhitespace
		return d.key.ws != diff.AllWhitespace && partialOK(d.res, all)
	}), func() {
		ui.Row().Style(s.Padding(rowPadY, insetX), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
			ui.Text(locales.DiffWhitespaceNoStaging()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Grow(1))
			ui.Button(locales.DiffAllWhiteSpace()).OnClick(a.on(func() {
				a.diffOpts().ws = int(diff.AllWhitespace)
			}))
		})
	})
}

// binaryPatch reports whether res is a binary file's patch, which the
// options of text do nothing to.
func binaryPatch(res session.PatchResult) bool {
	p := res.Parsed
	return p != nil && len(p.Files) > 0 && p.Files[0].Binary
}

// showsText reports whether a patch shows lines, which the options of
// text change: not a binary file's, nor a picture's shown as one.
func (a *App) showsText(res session.PatchResult, pv *patchView) bool {
	return !binaryPatch(res) && !(pv.pics.text && a.diffOpts().svg == 1)
}

// canOpenInEditor reports whether openInEditor can open a file of t: an
// editor is chosen and the repository, whose work tree it is in, open.
func (a *App) canOpenInEditor(t *tab) bool {
	_, ok := a.editor(t)
	return ok && t.s.Repo != nil
}

// openInEditor opens the file at rel, of the work tree, in the editor
// chosen; the caller offers it as canOpenInEditor says.
func (a *App) openInEditor(t *tab, rel string) {
	ed, ok := a.editor(t)
	r := t.s.Repo
	if !ok || r == nil {
		return
	}
	root, update := r.WorkTree, a.Update
	a.goWork(t, func() {
		abs, err := pathsafe.Target(root, rel)
		if err == nil {
			err = ed.Open(abs, 0)
		}
		if err != nil {
			update(func() { a.tell(t, errText(err)) })
		}
	})
}

// cleanTree fills the patch's pane when nothing is changed with what
// there is to do next: send or take the commits the branch is ahead or
// behind by, or open the repository.
func (a *App) cleanTree(t *tab) {
	// What the pane offers, as the sync button read it for the branch
	// checked out.
	type offer struct {
		upstream, pushTo string
		behind, ahead    int
		editor           bool
	}
	ro := a.when(func() bool { return t.s.Queue == nil || t.s.Fetching() })
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(spaceL)).Children(func() {
		ui.Text(locales.ChangesNoLocal()).Style(s.TextColor(s.Palette.TextMuted))
		ui.DynamicOn(live(a, func() offer {
			head := t.s.State.Head
			_, ed := a.editor(t)
			o := offer{editor: ed}
			if t.sync.trackOf != head.Target {
				return o
			}
			if tr := t.sync.track; tr.Upstream != "" && !tr.Gone && !head.Detached {
				o.upstream = redact.Control(strings.TrimPrefix(tr.Upstream, "refs/remotes/"))
				o.behind = tr.Behind
				o.pushTo, o.ahead = pushTarget(tr)
			}
			return o
		}), func(o offer) {
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				if o.behind > 0 {
					nameButton(locales.SyncPullLabel(o.behind, o.upstream)).Disabled(ro).OnClick(a.on(func() {
						a.syncPull(t, "")
					}))
				}
				if o.ahead > 0 {
					nameButton(locales.SyncPushLabel(o.ahead, o.pushTo)).Disabled(ro).OnClick(a.on(func() {
						if head := t.s.State.Head; !head.Detached {
							a.submit(t, write.Push(t.s.Where(), write.PushOptions{Branch: head.Target}), nil)
						}
					}))
				}
				dir, update := t.s.Path, a.Update
				if o.editor {
					ui.Button(locales.ActionsOpenInEditor()).OnClick(a.on(func() {
						if ed, ok := a.editor(t); ok {
							a.goWork(t, func() {
								if err := ed.Open(dir, 0); err != nil {
									update(func() { a.tell(t, errText(err)) })
								}
							})
						}
					}))
				}
				ui.Button(locales.ActionsReveal()).OnClick(a.on(func() {
					a.goOpen(t, tools.Reveal, dir)
				}))
			})
		})
	})
}

// ownDiffTool is the command git runs for the app's own compare window
// as its difftool, for a repository whose config names no diff tool,
// with the sides named old and new; "" when the app does not know its
// own path.
func (a *App) ownDiffTool(old, new string) string {
	if a.Program == "" {
		return ""
	}
	return cli.LabeledDiffCommand(a.Program, old, new)
}

// toolDone shows why an external tool did not run.
func (a *App) toolDone(err error) {
	if err != nil {
		a.notice = errText(err)
	}
}

// lineTarget is a file's patch that lines are staged, unstaged or
// discarded from, and the viewer that selects them.
type lineTarget struct {
	p    *diff.Parsed
	path string
	pv   *patchView
}

// shownLines is the target of the file shown in the changes view.
func (t *tab) shownLines() lineTarget {
	d := &t.cv.diff
	return lineTarget{p: d.res.Parsed, path: d.resKey.path, pv: &d.pv}
}

// applyLines stages (cached, not reverse), unstages (cached, reverse) or
// discards (reverse) the chosen lines of the file shown.
func (a *App) applyLines(t *tab, chosen func(int) bool, cached, reverse bool) {
	a.applyLinesOf(t, t.shownLines(), chosen, cached, reverse)
}

func (a *App) applyLinesOf(t *tab, lt lineTarget, chosen func(int) bool, cached, reverse bool) {
	op, err := linesOp(t, lt, chosen, cached, reverse)
	if err == nil {
		_, err = t.s.Submit(op)
	}
	if err != nil {
		a.notice = errText(err)
	}
	lt.pv.clearSelection()
}

func linesOp(t *tab, lt lineTarget, chosen func(int) bool, cached, reverse bool) (write.Op, error) {
	patch, err := lt.p.Select(0, reverse, chosen)
	if err != nil {
		return write.Op{}, err
	}
	return write.Apply(t.s.Where(), write.Partial{Path: lt.path, Patch: patch, Cached: cached, Reverse: reverse}), nil
}

// askDiscardLines asks before discarding lines of the file shown from
// the work tree.
func (a *App) askDiscardLines(t *tab, chosen func(int) bool) {
	a.askDiscardLinesOf(t, t.shownLines(), &t.cv.confirm, chosen)
}

func (a *App) askDiscardLinesOf(t *tab, lt lineTarget, confirm *confirmState, chosen func(int) bool) {
	n := 0
	for i, l := range lt.p.Lines {
		if (l.Kind == '+' || l.Kind == '-') && chosen(i) {
			n++
		}
	}
	op, err := linesOp(t, lt, chosen, false, true)
	if err != nil {
		a.notice = errText(err)
		return
	}
	path := lt.path
	w := t.s.Where()
	head := t.s.State.Head
	update := a.Update
	a.goWork(t, func() {
		files, err := write.Observe(w.WorkTree, []string{path})
		update(func() {
			if err != nil {
				a.tell(t, errText(err))
				return
			}
			op.Expect = &write.Expect{Head: hex.EncodeToString(head.OID), Files: files}
			if !head.Detached {
				op.Expect.Branch = head.Target
			}
			shown, _ := showPath(path)
			*confirm = confirmState{
				open:    true,
				title:   locales.DiffDiscardLinesTitle(n),
				message: locales.DiffDiscardLinesMessage(n, shown),
				button:  locales.ChangesDiscard(),
				run: func() {
					if _, err := t.s.Submit(op); err != nil {
						a.notice = errText(err)
					}
					lt.pv.clearSelection()
				},
			}
		})
	})
}
