package ui

import (
	"bytes"
	"encoding/hex"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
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
	a.keep(func() {
		if !d.open && d.t != nil {
			// Closed: let go of the tab, and of the status counted, which
			// can list hundreds of thousands of files. Opening starts
			// afresh.
			*d = stashDialog{}
		}
	})
	a.modal(&d.open, func(ui.Element) {
		t := d.t
		if t == nil {
			return
		}
		message := field(a, &d.message)
		what := field(a, &d.what)
		untracked := field(a, &d.untracked)
		keepIndex := field(a, &d.keepIndex)
		staged := func() bool { return len(d.paths) == 0 && what.Get() == 1 }
		// count is how many files the stash takes, -1 for the files of
		// the paths: none is a stash of no file, which git refuses.
		count := ui.NewMemo(live(a, func() int {
			if st := t.s.State.Status; len(d.paths) == 0 && st != nil {
				return d.count(st, staged(), untracked.Get())
			}
			return -1
		}))
		none := func() bool { return count.Get() == 0 }
		stash := func() {
			if none() || t.s.Queue == nil {
				return
			}
			op := write.Stash(t.s.Where(), write.StashOptions{Message: message.Peek(), Untracked: untracked.Peek(), KeepIndex: keepIndex.Peek(),
				Paths: d.paths, Staged: ui.Untrack(staged)})
			if _, err := t.s.Submit(op); err != nil {
				d.err = errText(err)
				return
			}
			d.open = false
		}
		dialogBox().Style(s.Width(dialogNarrow)).Children(func() {
			ui.Text(func() string {
				switch n := len(d.paths); {
				case n == 1:
					return locales.StashFileTitle(d.paths[0])
				case n > 0:
					return locales.StashFilesTitle(n)
				case count.Get() >= 0:
					return locales.StashFilesTitle(count.Get())
				}
				return locales.StashTitle()
			}).Style(s.FontWeight(s.Bold))
			ui.TextInput(message).Placeholder(locales.CommonMessage()).OnSubmit(a.on(stash)).
				Label(locales.CommonMessage()).AutoFocus()
			if len(d.paths) == 0 && canStashStaged(t) {
				ui.Segmented(what, locales.StashAllChanges(), locales.StashStagedOnly())
			}
			ui.Show(func() bool { return !staged() }, func() {
				ui.Checkbox(untracked, locales.StashIncludeUntracked())
				ui.Checkbox(keepIndex, locales.StashKeepIndex())
			})
			ui.Show(a.when(func() bool { return d.err != "" }), func() {
				ui.Text(a.text(func() string { return d.err })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger))
			})
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() { d.open = false }))
				ui.PrimaryButton(locales.StashStash()).
					Disabled(a.when(func() bool { return t.s.Queue == nil || none() })).
					OnClick(a.on(stash))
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

// stashRow is a row of the stashes' table: entry e, stash@{n}.
type stashRow struct {
	n   int
	e   session.ReflogEntry
	key reflogKey
}

func (a *App) stashView(t *tab) {
	ss := &t.stash
	a.keep(func() {
		refs := t.s.State.Refs
		if (refs == ss.readFor && t.s.Writes == ss.readW) || ss.loading {
			return
		}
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
	})
	chosen := func() bool { return ss.chosen >= 0 && ss.chosen < len(ss.entries) }
	a.listBesideCommit(&ss.detailW, 560, &ss.detail, a.when(chosen), func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				ui.DynamicOn(live(a, func() *session.ReflogEntry { return ss.dropped }), func(d *session.ReflogEntry) {
					if d == nil {
						ui.Spacer()
						return
					}
					ui.Text(locales.StashDropped(hex.EncodeToString(d.OID)[:10])).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1))
					ui.Button(locales.StashRestore()).Disabled(a.when(func() bool { return t.s.Queue == nil })).OnClick(a.on(func() {
						op, err := write.StashRestore(t.s.Where(), hex.EncodeToString(d.OID), d.Message)
						a.submit(t, op, err)
						ss.dropped = nil
					}))
				})
				ui.Button(locales.StashChangesEllipsis()).Disabled(a.when(func() bool { return t.s.Queue == nil })).
					OnClick(a.on(func() { a.openStash(t) }))
			})
			ui.Show(a.when(func() bool { return ss.err != "" }), func() {
				errorMessage(a.text(func() string { return ss.err }))
			}, func() {
				ui.Show(a.when(func() bool { return len(ss.entries) == 0 }), func() {
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Show(a.when(func() bool { return ss.loading }), func() {
							ui.Spinner().Label(locales.CommonLoading())
						}, func() {
							ui.Text(locales.StashNone()).Style(s.TextColor(s.Palette.TextMuted))
						})
					})
				}, func() { a.stashTable(t) })
			})
		})
	}, func() {
		ss.detail.noPull = true
		a.commitDetail(t, live(a, func() []byte {
			if chosen() {
				return ss.entries[ss.chosen].OID
			}
			return nil
		}), &ss.detail)
	}).Style(s.Width(s.Fill), s.Height(s.Fill))
	a.confirmView(&ss.ask)
	a.refDialogView(&ss.branch, t)
}

// stashTable is the table of tab t's stashes.
func (a *App) stashTable(t *tab) {
	ss := &t.stash
	rows := func() []stashRow {
		rs := make([]stashRow, len(ss.entries))
		for i, e := range ss.entries {
			rs[i] = stashRow{i, e, ss.keys[i]}
		}
		return rs
	}
	sel := chosenKey(a, &ss.chosen, live(a, func() []reflogKey { return ss.keys }))
	cols := []ui.TableColumn{
		{Title: locales.ColumnEntry(), ID: "entry", Width: 100, MinWidth: 60},
		{Title: locales.ColumnMessage(), ID: "message", MinWidth: 80},
		dateColumn(),
	}
	key := func(r stashRow) reflogKey { return r.key }
	tbl := savedTable(a, "stashes", &ss.list, rows, key, cols, func(r stashRow, col int) {
		k := ss.list.ink(func() bool { return sel.Get() == r.key })
		switch col {
		case 0:
			mutedCell(k, stashName(r.n)).Style(s.Font("monospace"))
		case 1:
			ui.Text(redact.Control(r.e.Message)).Style(s.SingleLine(true))
		case 2:
			mutedCell(k, func() string { return ago(a.clock(), r.e.Time) })
		}
	}).Select(sel).
		RowLabel(func(r stashRow) string {
			return locales.StashEntryLabel(stashName(r.n), redact.Control(r.e.Message))
		}).
		CellMenu(func(m *ui.Menu, r stashRow, _ int) { a.stashMenu(m, t, r.e) }).
		// A double click or Enter pops the stash, as its menu's Pop does,
		// which keeps it when it does not apply.
		OnActivate(func(r stashRow) {
			if t.s.Queue != nil {
				a.popStash(t, r.n, r.e)
				a.changed()
			}
		}).
		Label(locales.StashEntriesLabel()).Style(s.Grow(1))
	keepTop(tbl.Rows, live(a, rows), key)
	// The table is made anew as a stash is chosen or none is: the detail
	// gives it back the focus it had.
	pointWhileMade(&ss.detail.list, tbl.Rows.Element)
}

// popStash applies stash entry n, e, and drops it.
func (a *App) popStash(t *tab, n int, e session.ReflogEntry) {
	op, err := write.StashPop(t.s.Where(), write.StashEntry{N: n, Commit: hex.EncodeToString(e.OID)}, false)
	a.submit(t, op, err)
}

// stashName is git's name of the stash entry n.
func stashName(n int) string { return "stash@{" + strconv.Itoa(n) + "}" }

func (a *App) stashMenu(m *ui.Menu, t *tab, e session.ReflogEntry) {
	ss := &t.stash
	ro := t.s.Queue == nil
	w := t.s.Where()
	// at runs fn on e where it is as an item is chosen: a stash pushed
	// while the menu was open moves it down. One dropped since is left.
	at := func(fn func(n int, entry write.StashEntry)) func() {
		return a.on(func() {
			for n, o := range ss.entries {
				if bytes.Equal(o.OID, e.OID) {
					fn(n, write.StashEntry{N: n, Commit: hex.EncodeToString(e.OID)})
					return
				}
			}
		})
	}
	m.Item(locales.StashApply()).Disabled(ro).OnClick(at(func(_ int, entry write.StashEntry) {
		op, err := write.StashApply(w, entry, false)
		a.submit(t, op, err)
	}))
	m.Item(locales.StashApplyStaged()).Disabled(ro).OnClick(at(func(_ int, entry write.StashEntry) {
		op, err := write.StashApply(w, entry, true)
		a.submit(t, op, err)
	}))
	m.Item(locales.StashPop()).Disabled(ro).OnClick(at(func(n int, _ write.StashEntry) { a.popStash(t, n, e) }))
	m.Item(locales.StashCreateBranch()).Disabled(ro).OnClick(at(func(n int, entry write.StashEntry) {
		seen := t.s.Seen()
		ss.branch = refDialog{open: true, title: locales.StashBranchTitle(stashName(n)), labels: []string{locales.CommonBranchName()}, values: []string{""}, button: locales.CommonCreate(),
			run: func(d *refDialog) (write.Op, error) {
				return write.StashBranch(w, entry, strings.TrimSpace(d.values[0]), seen)
			}}
	}))
	m.Separator()
	m.Item(locales.StashDropEllipsis()).Disabled(ro).Danger().OnClick(at(func(n int, entry write.StashEntry) {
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
				// Restore is offered for a stash dropped, not one asked to
				// be.
				t.s.Then(j, func(err error) {
					if err == nil {
						ss.dropped = &e
					}
				})
			}}
	}))
	m.Item(locales.CommonCopyHash()).OnClick(a.on(func() { a.clip = hex.EncodeToString(e.OID) }))
}
