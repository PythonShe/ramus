package ui

import (
	"encoding/hex"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/gitexe"
	"ramus/internal/git/redact"
	"ramus/internal/git/refs"
	"ramus/internal/git/status"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// stashState is a tab's list of stashes and the one chosen.
type stashState struct {
	readFor *refs.List
	readW   int
	loading bool
	entries []session.ReflogEntry
	// keys are the entries' keys in the list: a commit stored twice is
	// two entries.
	keys    []reflogKey
	err     string
	list    tableState
	chosen  int
	detail  commitView
	detailW float32
	ask     confirmState
	// dropped is the last stash dropped here, until it is restored or
	// another is dropped.
	dropped *session.ReflogEntry
	branch  refDialog
}

func newStashState() stashState {
	return stashState{chosen: -1, detailW: 560, detail: commitView{}}
}

// stashDialog asks how to stash local changes.
type stashDialog struct {
	open      bool
	t         *tab
	message   string
	untracked bool
	keepIndex bool
	// paths, when set, are the files stashed; else what is 0 for every
	// change and 1 for what is staged alone.
	paths []string
	what  int
	err   string
	// counted is stashCount as of the status and choices it was counted
	// for: the dialog builds every frame, and a status can list hundreds
	// of thousands of files.
	counted stashCounted
}

type stashCounted struct {
	ok                bool
	of                *status.Status
	staged, untracked bool
	n                 int
}

// count is stashCount, counted again only as its inputs change.
func (d *stashDialog) count(st *status.Status, staged, untracked bool) int {
	c := &d.counted
	if !c.ok || c.of != st || c.staged != staged || c.untracked != untracked {
		*c = stashCounted{ok: true, of: st, staged: staged, untracked: untracked, n: stashCount(st, staged, untracked)}
	}
	return c.n
}

func (a *App) openStash(t *tab) {
	a.stashUI = stashDialog{open: true, t: t, untracked: true}
}

// openStashPaths asks how to stash the changes to paths alone.
func (a *App) openStashPaths(t *tab, paths []string) {
	a.stashUI = stashDialog{open: true, t: t, untracked: true, paths: paths}
}

// canStashStaged reports whether git can stash what is staged alone.
func canStashStaged(t *tab) bool {
	return t.s.Repo != nil && t.s.Repo.Runner.Git().Version.Has(gitexe.StashStaged)
}

func (a *App) stashDialogView() {
	d := &a.stashUI
	if !d.open || d.t == nil {
		// Closed: let go of the tab, and of the status counted, which can
		// list hundreds of thousands of files. Opening starts afresh.
		if d.t != nil {
			*d = stashDialog{}
		}
		return
	}

	a.modal(&d.open, func() {
		dialogBox().Style(style.Width(dialogNarrow)).Children(func() {
			staged := len(d.paths) == 0 && d.what == 1
			title := locales.StashTitle()
			// none is a stash of no file, which git refuses.
			none := false
			if st := d.t.s.State.Status; len(d.paths) == 0 && st != nil {
				n := d.count(st, staged, d.untracked)
				title, none = locales.StashFilesTitle(n), n == 0
			}
			if n := len(d.paths); n > 0 {
				title = locales.StashFilesTitle(n)
				if n == 1 {
					title = locales.StashFileTitle(d.paths[0])
				}
			}
			ui.Text(title).Style(style.FontWeight(style.Bold))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep d.message in a *ui.Signal and pass it
			in := ui.TextInput(&d.message).Placeholder(locales.CommonMessage()).Label(locales.CommonMessage()).AutoFocus()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(d.paths) == 0 && canStashStaged(d.t) {
				// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep d.what in a *ui.Signal and pass it
				ui.Segmented(&d.what, locales.StashAllChanges(), locales.StashStagedOnly())
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !staged {
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep d.untracked in a *ui.Signal and pass it
				ui.Checkbox(&d.untracked, locales.StashIncludeUntracked())
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep d.keepIndex in a *ui.Signal and pass it
				ui.Checkbox(&d.keepIndex, locales.StashKeepIndex())
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.err != "" {
				ui.Text(d.err).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger))
			}
			ui.Row().Style(style.Gap(spaceM)).Children(func() {
				ui.Spacer()
				// TODO(mygo 1.0): this handler changes d.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.CommonCancel()).OnClick(func() {
					d.open = false
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if (ui.PrimaryButton(locales.StashStash()).Disabled(d.t.s.Queue == nil || none).Clicked() || in.Submitted()) && !none {
					op := write.Stash(d.t.s.Where(), write.StashOptions{Message: d.message, Untracked: d.untracked, KeepIndex: d.keepIndex,
						Paths: d.paths, Staged: staged})
					if _, err := d.t.s.Submit(op); err != nil {
						d.err = errText(err)
						return
					}
					d.open = false
				}
			})
		})
	})
}

// stashCount is how many entries of st a stash takes: those staged,
// with staged set; else every change, the untracked with untracked set.
func stashCount(st *status.Status, staged, untracked bool) int {
	n := 0
	for i := range st.Len() {
		switch {
		case staged:
			if inSection(st, i, secStaged) {
				n++
			}
		case st.Kind(i) == status.Untracked:
			if untracked {
				n++
			}
		case st.Kind(i) != status.Ignored:
			n++
		}
	}
	return n
}

func (a *App) stashView(t *tab) {
	ss := &t.stash
	if refs := t.s.State.Refs; (refs != ss.readFor || t.s.Writes != ss.readW) && !ss.loading {
		ss.readFor, ss.readW, ss.loading = refs, t.s.Writes, true
		t.s.Reflog("refs/stash", func(es []session.ReflogEntry, err error) {
			if reopened(err) {
				// A reopen read the refs again: so are the stashes, those
				// shown staying till then.
				ss.loading = false
				return
			}
			ss.loading, ss.entries, ss.keys, ss.err = false, es, reflogKeys(es), ""
			if st := t.s.State.Status; err != nil && st != nil && st.Branch.Stashes > 0 {
				ss.err = errText(err)
			}
			if ss.chosen >= len(es) {
				ss.chosen = len(es) - 1
			}
		})
	}
	listBesideCommit(&ss.detailW, 560, &ss.detail, ss.chosen >= 0 && ss.chosen < len(ss.entries), &ss.list.ListState, func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			ui.Row().Style(style.Padding(barPadY, insetX), style.MinHeight(barHeight), style.Gap(spaceM), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if d := ss.dropped; d != nil {
					ui.Text(locales.StashDropped(hex.EncodeToString(d.OID)[:10])).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Grow(1))
					// TODO(mygo 1.0): this handler changes ss.dropped, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(locales.StashRestore()).Disabled(t.s.Queue == nil).OnClick(func() {
						op, err := write.StashRestore(t.s.Where(), hex.EncodeToString(d.OID), d.Message)
						a.submit(t, op, err)
						ss.dropped = nil
					})
				} else {
					ui.Spacer()
				}
				ui.Button(locales.StashChangesEllipsis()).Disabled(t.s.Queue == nil).OnClick(func() {
					a.openStash(t)
				})
			})
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case ss.err != "":
				errorMessage(ss.err)
				return
			case len(ss.entries) == 0:
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					if ss.loading {
						ui.Spinner().Label(locales.CommonLoading())
						return
					}
					ui.Text(locales.StashNone()).Style(style.TextColor(style.Palette.TextMuted))
				})
				return
			}
			entries, keys := ss.entries, ss.keys
			ss.list.Selected = &ss.chosen
			ss.list.Key = func(i int) any { return keys[i] }
			keepTop(&ss.list.ListState)
			ss.list.Label = func(i int) string { return locales.StashEntryLabel(stashName(i), redact.Control(entries[i].Message)) }
			now := a.Now()
			var act func()
			ss.list.CellMenu = func(m *ui.Menu, i, _ int) { a.stashMenu(m, t, i, entries[i], &act) }
			cols := []ui.TableColumn{
				{Title: locales.ColumnEntry(), ID: "entry", Width: 100, MinWidth: 60},
				{Title: locales.ColumnMessage(), ID: "message", MinWidth: 80},
				dateColumn(),
			}
			tbl := a.savedTable("stashes", &ss.list, cols, len(entries), func(i, col int) {
				e := entries[i]
				k := ss.list.ink(i)
				switch col {
				case 0:
					mutedCell(k, stashName(i)).Style(style.Font("monospace"))
				case 1:
					ui.Text(redact.Control(e.Message)).Style(style.SingleLine(true))
				case 2:
					mutedCell(k, ago(now, e.Time))
				}
			}).Label(locales.StashEntriesLabel()).Style(style.Grow(1))
			// A double click or Enter pops the stash, as its menu's Pop
			// does, which keeps it when it does not apply.
			// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
			if tbl.Submitted() && t.s.Queue != nil && ss.chosen >= 0 && ss.chosen < len(entries) {
				n, e := ss.chosen, entries[ss.chosen]
				act = func() { a.popStash(t, n, e) }
			}
			if act != nil {
				act()
			}
		})
	}, func() {
		var id []byte
		if ss.chosen >= 0 && ss.chosen < len(ss.entries) {
			id = ss.entries[ss.chosen].OID
		}
		ss.detail.noPull = true
		a.commitDetail(t, id, &ss.detail)
	}).Style(style.Width(style.Fill), style.Height(style.Fill))
	a.confirmView(&ss.ask)
	a.refDialogView(&ss.branch, t)
}

// popStash applies stash entry n, e, and drops it.
func (a *App) popStash(t *tab, n int, e session.ReflogEntry) {
	op, err := write.StashPop(t.s.Where(), write.StashEntry{N: n, Commit: hex.EncodeToString(e.OID)}, false)
	a.submit(t, op, err)
}

// stashName is git's name of the stash entry n.
func stashName(n int) string { return "stash@{" + strconv.Itoa(n) + "}" }

func (a *App) stashMenu(m *ui.Menu, t *tab, n int, e session.ReflogEntry, act *func()) {
	ss := &t.stash
	ro := t.s.Queue == nil
	entry := write.StashEntry{N: n, Commit: hex.EncodeToString(e.OID)}
	w := t.s.Where()
	if m.Item(locales.StashApply()).Disabled(ro).Chosen() {
		*act = func() {
			op, err := write.StashApply(w, entry, false)
			a.submit(t, op, err)
		}
	}
	if m.Item(locales.StashApplyStaged()).Disabled(ro).Chosen() {
		*act = func() {
			op, err := write.StashApply(w, entry, true)
			a.submit(t, op, err)
		}
	}
	if m.Item(locales.StashPop()).Disabled(ro).Chosen() {
		*act = func() { a.popStash(t, n, e) }
	}
	if m.Item(locales.StashCreateBranch()).Disabled(ro).Chosen() {
		*act = func() {
			seen := t.s.Seen()
			ss.branch = refDialog{open: true, title: locales.StashBranchTitle(stashName(n)), labels: []string{locales.CommonBranchName()}, values: []string{""}, button: locales.CommonCreate(),
				run: func(d *refDialog) (write.Op, error) {
					return write.StashBranch(w, entry, strings.TrimSpace(d.values[0]), seen)
				}}
		}
	}
	m.Separator()
	if m.Item(locales.StashDropEllipsis()).Disabled(ro).Danger().Chosen() {
		*act = func() {
			ss.ask = confirmState{open: true, title: locales.StashDropTitle(stashName(n), entry.Commit[:10]),
				message: locales.StashDropMessage(redact.Control(e.Message)), button: locales.StashDrop(),
				run: func() {
					op, err := write.StashDrop(w, entry)
					var j *write.Job
					if err == nil {
						j, err = t.s.Submit(op)
					}
					if err != nil {
						a.notice = errText(err)
						return
					}
					// Restore is offered for a stash dropped, not one
					// asked to be.
					t.s.Then(j, func(err error) {
						if err == nil {
							ss.dropped = &e
						}
					})
				}}
		}
	}
	if m.Item(locales.CommonCopyHash()).Chosen() {
		a.clip = entry.Commit
	}
}
