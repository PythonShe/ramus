package ui

import (
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/diff"
	"ramus/internal/git/redact"
	"ramus/internal/git/snapshot"
	"ramus/internal/session"
	"ramus/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// TODO(mygo 1.0): ui.Selection is gone: a multiple selection is a *ui.Set[K] (ui.NewSet[K]()) given to the collection's .SelectMany, one row a *ui.Signal[K] given to .Select
// snapState is a tab's recovery view: its snapshots, and the files of
// the one chosen.
type snapState struct {
	// listed is the session's Writes count the list was read at; -1 when
	// it has not been read.
	listed   int
	loading  bool
	list     []snapshot.Snapshot
	err      string
	snapList ui.ListState
	chosen   int

	filesOf string // ref the files were read for
	// filesRead says the files of filesOf came back, as none when the
	// snapshot holds what HEAD does; filesErr is why they did not.
	filesRead bool
	filesErr  string
	files     []snapshot.File
	fileList  ui.ListState
	picked    ui.Selection[string]
	// fileAt is the file last clicked, whose patch shows beside the
	// snapshot, as a commit's does, -1 for none; infoW is the snapshot's
	// width then.
	fileAt       int
	infoW        float32
	patchFor     string
	patch        session.PatchResult
	pv           patchView
	pager        patchPager
	patchLoading bool
	loadPatch    func()

	ignored bool
	// name is what the next snapshot taken by hand is called; blank, it
	// is named by where it is taken.
	name string
	// ask confirms deleting a snapshot.
	ask confirmState
}

func newSnapState() snapState { return snapState{listed: -1, fileAt: -1, infoW: commitInfoW} }

// snapshotsView lists the snapshots kept in the repository and restores
// all or some of the files of one.
func (a *App) snapshotsView(t *tab) {
	ss := &t.snaps
	a.loadSnapshots(t)
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(barPadY, insetX), style.MinHeight(barHeight), style.Gap(spaceL), style.Align(style.Center)).Children(func() {
			// The sidebar names the page, as it does the others.
			ui.Spacer()
			ro := t.s.Queue == nil
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep ss.name in a *ui.Signal and pass it
			name := ui.TextInput(&ss.name).Placeholder(locales.SnapshotsNamePlaceholder()).Label(locales.SnapshotsName()).Style(style.Width(fieldMedium)).Disabled(ro)
			// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep ss.ignored in a *ui.Signal and pass it
			ui.Checkbox(&ss.ignored, locales.OpsIncludeIgnoredFiles()).Disabled(ro)
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Button(locales.SnapshotsNow()).Disabled(ro).Clicked() || name.Submitted() && !ro {
				if _, err := t.s.SnapshotNow(ss.name, ss.ignored); err != nil {
					a.notice = errText(err)
				} else {
					ss.name = ""
				}
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ss.err != "" {
			ui.Text(ss.err).Style(style.TextColor(style.Palette.Danger), style.Padding(0, insetX))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(ss.list) == 0 {
			ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				msg := locales.SnapshotsNone()
				if ss.loading {
					msg = locales.SnapshotsReading()
				}
				ui.Text(msg).Style(style.TextColor(style.Palette.TextMuted))
			})
			return
		}
		list := ss.list
		ss.snapList.Selected = &ss.chosen
		ss.snapList.Key = func(i int) any { return list[i].Ref }
		ss.snapList.Label = func(i int) string { return list[i].Reason }
		// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep t.listW in a *ui.Signal and pass it
		// TODO(mygo 1.0): SplitReset is a split's .Reset in 1.0, called before Style
		ui.Split(&t.listW, func() {
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			// TODO(mygo 1.0): .Rows is not in 1.0: see docs/ui/migration.md
			ui.List(&ss.snapList, len(list)).Rows(func(r ui.ListRow) {
				s := list[r.Index]
				ui.Column().Style(style.Padding(rowTallPadY, insetX)).Children(func() {
					ui.Text(s.Reason).Style(style.SingleLine(true))
					// TODO(mygo 1.0): .TextColor(rowInk(r).Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(s.Time.Format(time.DateTime)).Style(style.FontSize(textSmall), style.TextColor(rowInk(r).Muted))
				})
			}).Label(locales.SnapshotsSaved()).Style(style.Width(style.Fill), style.Height(style.Fill))
		}, func() {
			if ss.chosen < 0 || ss.chosen >= len(list) {
				return
			}
			a.snapshotFiles(t, list[ss.chosen])
		}).SplitReset(420).Style(style.Grow(1))
	})
}

// loadSnapshots reads the list again when a write may have changed it.
func (a *App) loadSnapshots(t *tab) {
	ss := &t.snaps
	if ss.loading || ss.listed == t.s.Writes || t.s.Repo == nil {
		return
	}
	ss.loading = true
	at := t.s.Writes
	t.s.Snapshots(func(list []snapshot.Snapshot, err error) {
		if reopened(err) {
			// Read again as shown next, a reopen counting as a write.
			ss.loading = false
			return
		}
		ss.loading, ss.listed = false, at
		ss.err = ""
		if err != nil {
			ss.err = errText(err)
		}
		var keep string
		if ss.chosen >= 0 && ss.chosen < len(ss.list) {
			keep = ss.list[ss.chosen].Ref
		}
		ss.list = list
		ss.chosen = max(0, slices.IndexFunc(list, func(s snapshot.Snapshot) bool { return s.Ref == keep }))
	})
}

// snapshotFiles shows what one snapshot holds and restores it.
func (a *App) snapshotFiles(t *tab, s snapshot.Snapshot) {
	c := ui.Current()
	th := c.Theme()
	ss := &t.snaps
	if ss.filesOf != s.Ref {
		ss.filesOf, ss.files, ss.filesRead, ss.filesErr = s.Ref, nil, false, ""
		ss.picked.Clear()
		// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
		ss.fileList = ui.ListState{}
		ss.fileAt, ss.patchFor = -1, ""
		ref := s.Ref
		var ask func()
		ask = func() {
			if ss.filesOf != ref {
				return // another snapshot is shown
			}
			t.s.SnapshotFiles(s, func(files []snapshot.File, err error) {
				if ss.filesOf != ref {
					return
				}
				if reopened(err) {
					a.askAgain(t, ask)
					return
				}
				ss.filesRead = true
				if err != nil {
					ss.filesErr = errText(err)
				}
				ss.files = files
			})
		}
		ask()
	}
	files := ss.files
	info := func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(spaceL), style.Gap(spaceM)).Children(func() {
			ui.Row().Style(style.Gap(spaceM), style.Align(style.Center)).Children(func() {
				ui.Text(s.Reason).Style(style.FontWeight(style.Bold), style.Grow(1))
				a.deleteSnapshotButton(t, s)
			})
			var parts string
			switch head := s.Head[:min(len(s.Head), 12)]; {
			case head != "" && s.Ignored:
				parts = locales.SnapshotsTakenOnIgnored(head)
			case head != "":
				parts = locales.SnapshotsTakenOn(head)
			case s.Ignored:
				parts = locales.SnapshotsIgnoredIncluded()
			}
			if parts != "" {
				ui.Text(parts).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
			}
			if !ss.filesRead {
				ui.Spinner().Label(locales.CommonLoading())
				return
			}
			if ss.filesErr != "" {
				ui.Text(ss.filesErr).Style(style.TextColor(style.Palette.Danger))
				return
			}
			if len(files) == 0 {
				ui.Text(locales.SnapshotsNothingDiffers()).Style(style.TextColor(style.Palette.TextMuted))
				return
			}
			ss.fileList.Key = func(i int) any { return files[i].Path }
			ss.fileList.Selection = &ss.picked
			ss.fileList.Selected = &ss.fileAt
			ss.fileList.Label = func(i int) string { return files[i].Path }
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			ui.List(&ss.fileList, len(files), func(i int) {
				f := files[i]
				shown, flagged := showPath(f.Path)
				ui.Row().Style(style.Padding(rowPadY, insetX), style.Gap(spaceM)).Children(func() {
					// TODO(mygo 1.0): .TextColor(fileStatusColor(plainInk(th), byte(f.Status))) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(string(rune(f.Status))).Style(style.Font("monospace"), style.TextColor(fileStatusColor(plainInk(th), byte(f.Status))), style.Width(statusLetterW))
					fileIcon(f.Path, plainInk(th))
					name := pathLabel(shown).Style(style.Grow(1))
					if flagged != "" {
						// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
						name.TextColor(style.Palette.Warning).Description(flagged)
					}
				})
			}).Label(locales.SnapshotsFiles()).Style(style.Grow(1))
			ui.Row().Style(style.Gap(spaceM), style.Justify(style.End)).Children(func() {
				ro := t.s.Queue == nil
				n := ss.picked.Len()
				// Restore Selected is there once something is selected: until
				// then it would be a button that cannot be pressed beside the
				// one that can.
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				if n > 0 && ui.Button(locales.SnapshotsRestoreSelected(n)).Disabled(ro).Clicked() {
					var paths []string
					for _, f := range files {
						if ss.picked.Has(f.Path) {
							paths = append(paths, f.Path)
						}
					}
					a.restore(t, s, paths)
				}
				ui.Button(locales.SnapshotsRestoreAll()).Disabled(ro).OnClick(func() {
					paths := make([]string, len(files))
					for i, f := range files {
						paths[i] = f.Path
					}
					a.restore(t, s, paths)
				})
			})
		})
	}
	// Until a file is chosen the snapshot takes the column; the file's
	// patch opens in a column of its own beside it, as a commit's does.
	if ss.fileAt < 0 || ss.fileAt >= len(files) {
		info()
		return
	}
	f := files[ss.fileAt]
	// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep ss.infoW in a *ui.Signal and pass it
	// TODO(mygo 1.0): SplitReset is a split's .Reset in 1.0, called before Style
	ui.Split(&ss.infoW, info, func() { a.snapshotPatch(t, s, f) }).SplitReset(commitInfoW).Style(style.Width(style.Fill), style.Height(style.Fill))
}

// snapshotPatch shows what snapshot s holds of file f, against the commit
// it was taken on, as its list of files says how f differs.
func (a *App) snapshotPatch(t *tab, s snapshot.Snapshot, f snapshot.File) {
	ss := &t.snaps
	ws := diff.Whitespace(a.diffOpts().ws)
	key := fmt.Sprintf("%s\x00%s\x00%d", s.Ref, f.Path, ws)
	if ss.patchFor != key {
		ss.patchFor, ss.patch, ss.pager = key, session.PatchResult{}, patchPager{}
		var detail session.CommitDetail
		detail.OID, _ = hex.DecodeString(s.Commit)
		if head, err := hex.DecodeString(s.Head); err == nil && len(head) > 0 {
			detail.Parents = [][]byte{head}
		}
		paths := []string{f.Path}
		var load func()
		load = func() {
			ss.patchLoading = true
			t.s.CommitPatch(detail, paths, ss.pager.max(), ws, session.Sides{}, func(res session.PatchResult) {
				if ss.patchFor != key {
					return
				}
				if reopened(res.Err) {
					// Read again as the view is shown next.
					ss.patchFor, ss.patchLoading = "", false
					return
				}
				ss.patch = res
				a.setPatch(&ss.pv, res)
				if ss.pager.more(res) {
					load()
					return
				}
				ss.patchLoading = false
			})
		}
		ss.loadPatch = load
		load()
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(barPadY, insetX), style.MinHeight(barHeight), style.Gap(spaceM), style.Align(style.Center)).Children(func() {
			shown, _ := showPath(f.Path)
			pathLabel(shown).Style(style.FontWeight(style.Bold), style.Grow(1))
			// TODO(mygo 1.0): this handler changes ss.fileAt, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			closeButton(locales.CommitClosePatch(shown)).OnClick(func() {
				ss.fileAt = -1
			})
		})
		a.diffBar(false, nil)
		a.pagerNotice(&ss.pager, ss.patch, ss.patchLoading, "", ss.loadPatch)
		a.patchBody(t, &ss.pv, ss.patch, nil)
	})
}

// deleteSnapshotButton deletes snapshot s once the user confirms: it is
// the last copy of what it holds.
func (a *App) deleteSnapshotButton(t *tab, s snapshot.Snapshot) {
	ss := &t.snaps
	// TODO(mygo 1.0): this handler changes ss.ask, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	ui.Button(locales.SnapshotsDelete()).Disabled(t.s.Queue == nil).OnClick(func() {
		ss.ask = confirmState{open: true, title: locales.SnapshotsDeleteTitle(redact.Control(s.Reason)), message: locales.SnapshotsDeleteMessage(),
			button: locales.CommonDelete(), run: func() {
				if _, err := t.s.DeleteSnapshot(s); err != nil {
					a.notice = errText(err)
				}
			}}
	})
	a.confirmView(&ss.ask)
}

// restore writes files back; what they are now is kept first, so a
// restore is itself undone from this view.
func (a *App) restore(t *tab, s snapshot.Snapshot, paths []string) {
	if _, err := t.s.Restore(s, paths); err != nil {
		a.notice = errText(err)
	}
}

// undo and redo act on the current tab's last write.
func (a *App) undo(t *tab, redo bool) {
	var err error
	if redo {
		_, err = t.s.Redo()
	} else {
		_, err = t.s.Undo()
	}
	if err != nil {
		a.notice = errText(err)
	}
}
