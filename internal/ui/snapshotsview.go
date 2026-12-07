package ui

import (
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/diff"
	"ramus/internal/git/redact"
	"ramus/internal/git/snapshot"
	"ramus/internal/session"
	"ramus/locales"
)

// snapState is a tab's recovery view: its snapshots, and the files of
// the one chosen.
type snapState struct {
	// listed is the session's Writes count the list was read at; -1 when
	// it has not been read.
	listed  int
	loading bool
	list    []snapshot.Snapshot
	err     string
	chosen  int

	filesOf string // ref the files were read for
	// filesRead says the files of filesOf came back, as none when the
	// snapshot holds what HEAD does; filesErr is why they did not.
	filesRead bool
	filesErr  string
	files     []snapshot.File
	// picked are the paths of the files picked, made anew for each
	// snapshot shown.
	picked *ui.Set[string]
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
	// scroll and filesScroll are where the list of snapshots and the
	// files of the one shown were scrolled: the page is made anew each
	// time it shows, the files as one is chosen among them.
	scroll      *ui.ScrollState
	filesScroll keptScroll[string]
}

func newSnapState() snapState {
	return snapState{listed: -1, fileAt: -1, infoW: commitInfoW, picked: ui.NewSet[string](), scroll: ui.NewScrollState()}
}

// snapshotsView lists the snapshots kept in the repository and restores
// all or some of the files of one.
func (a *App) snapshotsView(t *tab) {
	ss := &t.snaps
	a.keep(func() { a.loadSnapshots(t) })
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceL), s.Align(s.Center)).Children(func() {
			// The sidebar names the page, as it does the others.
			ui.Spacer()
			ro := a.when(func() bool { return t.s.Queue == nil })
			name := field(a, &ss.name)
			ignored := field(a, &ss.ignored)
			take := func() {
				if t.s.Queue == nil {
					return
				}
				if _, err := t.s.SnapshotNow(name.Peek(), ignored.Peek()); err != nil {
					a.notice = errText(err)
				} else {
					ss.name = ""
				}
			}
			ui.TextInput(name).Placeholder(locales.SnapshotsNamePlaceholder()).OnSubmit(a.on(take)).Label(locales.SnapshotsName()).Style(s.Width(fieldMedium)).Disabled(ro)
			ui.Checkbox(ignored, locales.OpsIncludeIgnoredFiles()).Disabled(ro)
			ui.Button(locales.SnapshotsNow()).Disabled(ro).OnClick(a.on(take))
		})
		ui.Show(a.when(func() bool { return ss.err != "" }), func() {
			ui.Text(a.text(func() string { return ss.err })).Style(s.TextColor(s.Palette.Danger), s.Padding(0, insetX))
		})
		ui.Show(a.when(func() bool { return len(ss.list) == 0 }), func() {
			ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(a.text(func() string {
					if ss.loading {
						return locales.SnapshotsReading()
					}
					return locales.SnapshotsNone()
				})).Style(s.TextColor(s.Palette.TextMuted))
			})
		}, func() {
			refs := live(a, func() []string {
				out := make([]string, len(ss.list))
				for i, sn := range ss.list {
					out[i] = sn.Ref
				}
				return out
			})
			sel := chosenKey(a, &ss.chosen, refs)
			a.split(&t.listW, func() {
				var list ui.Element
				l := ui.List(live(a, func() []snapshot.Snapshot { return ss.list }), func(sn snapshot.Snapshot) string { return sn.Ref }, func(sn snapshot.Snapshot, r ui.ListRow) {
					ui.Column().Style(s.Padding(rowTallPadY, insetX)).Children(func() {
						ui.Text(sn.Reason).Style(s.SingleLine(true))
						ui.Text(sn.Time.Format(time.DateTime)).Style(s.FontSize(textSmall), s.TextColor(rowInk(r, &list).Muted))
					})
				}).Select(sel).RowLabel(func(sn snapshot.Snapshot) string { return sn.Reason }).
					Label(locales.SnapshotsSaved()).Style(s.Width(s.Fill), s.Height(s.Fill))
				list = l.Element
				l.TrackScroll(ss.scroll)
			}, func() {
				// The files of the snapshot chosen, made anew for another.
				ui.DynamicOn(live(a, func() string {
					if ss.chosen < 0 || ss.chosen >= len(ss.list) {
						return ""
					}
					return ss.list[ss.chosen].Ref
				}), func(ref string) {
					if i := slices.IndexFunc(ss.list, func(sn snapshot.Snapshot) bool { return sn.Ref == ref }); ref != "" && i >= 0 {
						a.snapshotFiles(t, ss.list[i])
					}
				})
			}).Reset(420).Style(s.Grow(1))
		})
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
func (a *App) snapshotFiles(t *tab, sn snapshot.Snapshot) {
	ss := &t.snaps
	a.keep(func() {
		if ss.filesOf == sn.Ref {
			return
		}
		ss.filesOf, ss.files, ss.filesRead, ss.filesErr = sn.Ref, nil, false, ""
		// A set of its own: the list of the files shown before has the
		// one it chose in.
		ss.picked = ui.NewSet[string]()
		ss.fileAt, ss.patchFor = -1, ""
		ref := sn.Ref
		var ask func()
		ask = func() {
			if ss.filesOf != ref {
				return // another snapshot is shown
			}
			t.s.SnapshotFiles(sn, func(files []snapshot.File, err error) {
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
	})
	paths := func() []string {
		out := make([]string, len(ss.files))
		for i, f := range ss.files {
			out[i] = f.Path
		}
		return out
	}
	info := func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(spaceL), s.Gap(spaceM)).Children(func() {
			ui.Row().Style(s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				ui.Text(sn.Reason).Style(s.FontWeight(s.Bold), s.Grow(1))
				a.deleteSnapshotButton(t, sn)
			})
			var parts string
			switch head := sn.Head[:min(len(sn.Head), 12)]; {
			case head != "" && sn.Ignored:
				parts = locales.SnapshotsTakenOnIgnored(head)
			case head != "":
				parts = locales.SnapshotsTakenOn(head)
			case sn.Ignored:
				parts = locales.SnapshotsIgnoredIncluded()
			}
			if parts != "" {
				ui.Text(parts).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
			}
			const (
				filesReading = iota
				filesFailed
				filesNone
				filesListed
			)
			ui.DynamicOn(live(a, func() int {
				switch {
				case !ss.filesRead:
					return filesReading
				case ss.filesErr != "":
					return filesFailed
				case len(ss.files) == 0:
					return filesNone
				}
				return filesListed
			}), func(what int) {
				switch what {
				case filesReading:
					ui.Spinner().Label(locales.CommonLoading())
				case filesFailed:
					ui.Text(a.text(func() string { return ss.filesErr })).Style(s.TextColor(s.Palette.Danger))
				case filesNone:
					ui.Text(locales.SnapshotsNothingDiffers()).Style(s.TextColor(s.Palette.TextMuted))
				default:
					a.snapshotFileList(t, sn, paths)
				}
			})
		})
	}
	// Until a file is chosen the snapshot takes the column; the file's
	// patch opens in a column of its own beside it, as a commit's does.
	fileAt := func() (snapshot.File, bool) {
		if ss.fileAt < 0 || ss.fileAt >= len(ss.files) {
			return snapshot.File{}, false
		}
		return ss.files[ss.fileAt], true
	}
	ui.Show(a.when(func() bool { _, ok := fileAt(); return ok }), func() {
		a.split(&ss.infoW, info, func() {
			// The patch of the file chosen, made anew for another.
			ui.DynamicOn(live(a, func() string { f, _ := fileAt(); return f.Path }), func(string) {
				if f, ok := fileAt(); ok {
					a.snapshotPatch(t, sn, f)
				}
			})
		}).Reset(commitInfoW).Style(s.Width(s.Fill), s.Height(s.Fill))
	}, info)
}

// snapshotFileList is the list of the files of snapshot sn, paths, which
// restores them.
func (a *App) snapshotFileList(t *tab, sn snapshot.Snapshot, paths func() []string) {
	ss := &t.snaps
	ro := a.when(func() bool { return t.s.Queue == nil })
	picked := ss.picked
	chosen := chosenKey(a, &ss.fileAt, live(a, paths))
	ui.List(live(a, func() []snapshot.File { return ss.files }), func(f snapshot.File) string { return f.Path }, func(f snapshot.File, _ ui.ListRow) {
		shown, flagged := showPath(f.Path)
		ui.Row().Style(s.Padding(rowPadY, insetX), s.Gap(spaceM)).Children(func() {
			ui.Text(string(rune(f.Status))).Style(s.Font("monospace"), s.TextColor(fileStatusColor(plainInk(), byte(f.Status))), s.Width(statusLetterW))
			fileIcon(f.Path, plainInk())
			name := pathLabel(shown).Style(s.Grow(1))
			if flagged != "" {
				name.Style(s.TextColor(s.Palette.Warning)).Description(flagged)
			}
		})
	}).SelectMany(picked).Select(chosen).RowLabel(func(f snapshot.File) string { return f.Path }).
		Label(locales.SnapshotsFiles()).Style(s.Grow(1)).TrackScroll(ss.filesScroll.at(sn.Ref))
	ui.Row().Style(s.Gap(spaceM), s.Justify(s.End)).Children(func() {
		// Restore Selected is there once something is selected: until
		// then it would be a button that cannot be pressed beside the
		// one that can.
		ui.Show(func() bool { return picked.Len() > 0 }, func() {
			ui.Button(func() string { return locales.SnapshotsRestoreSelected(picked.Len()) }).Disabled(ro).OnClick(a.on(func() {
				var paths []string
				for _, f := range ss.files {
					if picked.Has(f.Path) {
						paths = append(paths, f.Path)
					}
				}
				a.restore(t, sn, paths)
			}))
		})
		ui.Button(locales.SnapshotsRestoreAll()).Disabled(ro).OnClick(a.on(func() {
			a.restore(t, sn, paths())
		}))
	})
}

// snapshotPatch shows what snapshot sn holds of file f, against the
// commit it was taken on, as its list of files says how f differs.
func (a *App) snapshotPatch(t *tab, sn snapshot.Snapshot, f snapshot.File) {
	ss := &t.snaps
	a.keep(func() {
		ws := diff.Whitespace(a.diffOpts().ws)
		key := fmt.Sprintf("%s\x00%s\x00%d", sn.Ref, f.Path, ws)
		if ss.patchFor == key {
			return
		}
		ss.patchFor, ss.patch, ss.pager = key, session.PatchResult{}, patchPager{}
		var detail session.CommitDetail
		detail.OID, _ = hex.DecodeString(sn.Commit)
		if head, err := hex.DecodeString(sn.Head); err == nil && len(head) > 0 {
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
	})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
			shown, _ := showPath(f.Path)
			pathLabel(shown).Style(s.FontWeight(s.Bold), s.Grow(1))
			closeButton(locales.CommitClosePatch(shown)).OnClick(a.on(func() {
				ss.fileAt = -1
			}))
		})
		a.diffBar(false, nil)
		patch := live(a, func() session.PatchResult { return ss.patch })
		a.pagerNotice(&ss.pager, patch, a.when(func() bool { return ss.patchLoading }), nil, func() { ss.loadPatch() })
		a.patchBody(t, &ss.pv, patch, nil)
	})
}

// deleteSnapshotButton deletes snapshot sn once the user confirms: it is
// the last copy of what it holds.
func (a *App) deleteSnapshotButton(t *tab, sn snapshot.Snapshot) {
	ss := &t.snaps
	ui.Button(locales.SnapshotsDelete()).Disabled(a.when(func() bool { return t.s.Queue == nil })).OnClick(a.on(func() {
		ss.ask = confirmState{open: true, title: locales.SnapshotsDeleteTitle(redact.Control(sn.Reason)), message: locales.SnapshotsDeleteMessage(),
			button: locales.CommonDelete(), run: func() {
				if _, err := t.s.DeleteSnapshot(sn); err != nil {
					a.notice = errText(err)
				}
			}}
	}))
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
