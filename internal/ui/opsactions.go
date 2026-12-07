package ui

import (
	"encoding/hex"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/lanes"
	"ramus/internal/git/redact"
	"ramus/internal/git/refs"
	"ramus/internal/git/repo"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// pickOps adds what applies commits (hex, newest first) to HEAD to a
// menu: cherry-pick and revert. One merge, of merges parents past the
// first, has a submenu for each, of the parents to take its change
// against: git takes a merge with no parent named for neither. Of
// several, merges counts the merges among them, which turn both off:
// git would stop at the first merge, the commits before it applied.
func (a *App) pickOps(m *ui.Menu, t *tab, ids func() []string, n, merges int) {
	onto, off := pickOnto(t)
	pick := func(mainline int) {
		list := ids()
		if mainline == 0 {
			a.cherryPick(t, list)
			return
		}
		op, err := write.CherryPickMerge(t.s.Where(), list[0], mainline, t.s.Seen())
		a.submitUndoable(t, op, err, locales.OpsCherryPicked(len(list), onto), false)
	}
	revert := func(mainline int) {
		list := ids()
		op, err := write.Revert(t.s.Where(), list, t.s.Seen())
		if mainline > 0 {
			op, err = write.RevertMerge(t.s.Where(), list[0], mainline, t.s.Seen())
		}
		a.submitUndoable(t, op, err, locales.OpsReverted(len(list)), false)
	}
	if n == 1 && merges > 0 {
		m.Submenu(locales.OpsCherryPick(n, onto), func(sub *ui.Menu) {
			for p := 1; p <= merges+1; p++ {
				sub.Item(locales.OpsCherryPickAgainst(p)).Disabled(off).OnClick(a.on(func() { pick(p) }))
			}
		}).Disabled(off)
		m.Submenu(locales.OpsRevert(n), func(sub *ui.Menu) {
			for p := 1; p <= merges+1; p++ {
				sub.Item(locales.OpsRevertKeeping(p)).Disabled(off).OnClick(a.on(func() { revert(p) }))
			}
		}).Disabled(off)
		return
	}
	why := ""
	if merges > 0 {
		why = locales.OpsPickedMerge()
	}
	m.Item(locales.OpsCherryPick(n, onto)).Disabled(off || why != "").Tooltip(why).OnClick(a.on(func() { pick(0) }))
	m.Item(locales.OpsRevert(n)).Disabled(off || why != "").Tooltip(why).OnClick(a.on(func() { revert(0) }))
}

// pickOnto names what commits are cherry-picked onto, the branch checked
// out or HEAD, and reports whether nothing can be: a repository only
// read, or with no commit yet.
func pickOnto(t *tab) (onto string, off bool) {
	head := t.s.State.Head
	onto = "HEAD"
	if !head.Detached {
		onto = strings.TrimPrefix(head.Target, "refs/heads/")
	}
	return redact.Control(onto), t.s.Queue == nil || len(head.OID) == 0
}

// cherryPick applies commits (hex, newest first, none a merge) onto
// HEAD, oldest first.
func (a *App) cherryPick(t *tab, ids []string) {
	onto, _ := pickOnto(t)
	list := slices.Clone(ids)
	slices.Reverse(list)
	op, err := write.CherryPick(t.s.Where(), list, t.s.Seen())
	a.submitUndoable(t, op, err, locales.OpsCherryPicked(len(list), onto), false)
}

// commitOps adds what else acts on commits (hex, newest first) to a
// menu: save as a patch, compare, bisect.
func (a *App) commitOps(m *ui.Menu, t *tab, ids func() []string, n int) {
	ro := t.s.Queue == nil
	head := t.s.State.Head
	m.Item(locales.OpsSaveAsPatch(n)).Disabled(a.SaveFile == nil).OnClick(a.on(func() {
		list := ids()
		slices.Reverse(list)
		name := list[0][:10] + ".patch"
		if len(list) > 1 {
			name = strconv.Itoa(len(list)) + "-commits.patch"
		}
		a.savePatch(t, session.PatchSave{Commits: list}, name)
	}))
	if n == 2 {
		m.Item(locales.OpsCompareTheseCommits()).OnClick(a.on(func() {
			list := ids() // newest first
			from, _ := hex.DecodeString(list[1])
			to, _ := hex.DecodeString(list[0])
			a.compareCommits(t, from, to, list[1][:10], list[0][:10])
		}))
	}
	if n == 1 && len(head.OID) > 0 {
		m.Item(locales.OpsCompareWithHead()).OnClick(a.on(func() {
			from, _ := hex.DecodeString(ids()[0])
			a.compareCommits(t, from, head.OID, shortID(from), "HEAD")
		}))
	}
	if n == 1 {
		m.Item(locales.OpsCompareWithWorkTree()).Disabled(t.s.Where().WorkTree == "").OnClick(a.on(func() {
			from, _ := hex.DecodeString(ids()[0])
			a.compareWorkTree(t, from, shortID(from))
		}))
	}
	bs := t.bisect.state
	if n == 2 && !bs.Active {
		m.Item(locales.OpsBisectBetween()).Disabled(ro).OnClick(a.on(func() {
			list := ids()
			op, err := write.BisectStart(t.s.Where(), list[0], list[1:], t.s.Seen())
			a.submit(t, op, err)
		}))
	}
	if n == 1 {
		m.Submenu(locales.OpsBisect(), func(sub *ui.Menu) {
			for _, v := range []struct {
				label string
				v     write.BisectVerdict
			}{{locales.OpsMarkBad(), write.BisectBad}, {locales.OpsMarkGood(), write.BisectGood}, {locales.OpsBisectSkip(), write.BisectSkip}} {
				sub.Item(v.label).Disabled(ro || v.v == write.BisectSkip && !bs.Active).OnClick(a.on(func() {
					// A bisect with its own terms takes them, not bad and good.
					op, err := write.BisectMark(t.s.Where(), bs.Term(v.v), ids()[0], !bs.Active)
					a.submit(t, op, err)
				}))
			}
		})
	}
}

// historyIDs are the commits a history menu acts on, newest first: those
// picked when the row is one of them, else the row's.
func (a *App) historyIDs(t *tab, h session.HistoryState, i int) (func() []string, int) {
	hv := &t.hist
	snap := h.Snap
	k := snap.Commit(i)
	if hv.picked.PeekLen() < 2 || !hv.picked.PeekHas(string(h.OID(k))) {
		id := hex.EncodeToString(h.OID(k))
		return func() []string { return []string{id} }, 1
	}
	// Counted as the actions take them: the commits the history shows,
	// though more may be picked while it is read again.
	return func() []string { return pickedIDs(t, h) }, len(pickedIDs(t, h))
}

// pickedIDs are the commits picked in the history (hex, newest first).
func pickedIDs(t *tab, h session.HistoryState) []string {
	hv := &t.hist
	snap := h.Snap
	n := hv.picked.PeekLen()
	// Rows are newest first; walk them until every pick is found.
	var out []string
	for r := 0; snap != nil && r < snap.Len() && len(out) < n; r++ {
		if id := h.OID(snap.Commit(r)); hv.picked.PeekHas(string(id)) {
			out = append(out, hex.EncodeToString(id))
		}
	}
	return out
}

// pickedBar shows, under the history, how many commits are picked while
// several are, with what acts on them all: compare two, cherry-pick
// them, or let them go. h is the history shown.
func (a *App) pickedBar(t *tab, h func() session.HistoryState) {
	hv := &t.hist
	// The picks the history shows and the merges among them, counted
	// again as the picks or the history change, not on every change: the
	// walk may go far down.
	counted := ui.NewMemo(func() [2]int {
		a.track()
		picks := len(hv.picked.Keys())
		hs := h()
		if picks < 2 || hs.Snap == nil {
			return [2]int{}
		}
		if k := (pickedKey{hs.Snap, picks, string(hv.chosenID)}); k != hv.mergesFor {
			hv.mergesFor = k
			hv.pickedN, hv.merges = pickedCount(t, hs)
		}
		return [2]int{hv.pickedN, hv.merges}
	})
	n := func() int { return counted.Get()[0] }
	why := func() string {
		if counted.Get()[1] > 0 {
			return locales.OpsPickedMerge()
		}
		return ""
	}
	ui.Show(func() bool { return n() >= 2 }, func() {
		ui.Row().Style(s.Padding(barPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
			ui.Text(func() string { return locales.HistoryPicked(n()) }).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.Grow(1))
			ui.Show(func() bool { return n() == 2 }, func() {
				ui.Button(locales.HistoryPickedCompare()).OnClick(a.on(func() {
					if ids := pickedIDs(t, h()); len(ids) == 2 {
						from, _ := hex.DecodeString(ids[1])
						to, _ := hex.DecodeString(ids[0])
						a.compareCommits(t, from, to, ids[1][:10], ids[0][:10])
					}
				}))
			})
			ui.Button(locales.HistoryPickedCherryPick()).Disabled(a.when(func() bool {
				_, off := pickOnto(t)
				return off || why() != ""
			})).Tooltip(why).OnClick(a.on(func() {
				// Counted afresh: a merge must never go in with the others.
				if _, merges := pickedCount(t, h()); merges == 0 {
					a.cherryPick(t, pickedIDs(t, h()))
				}
			}))
			ui.Button(locales.HistoryPickedClear()).OnClick(a.on(func() {
				hv.unpick()
			}))
		})
	})
}

// pickedKey is what the merges among the commits picked were counted
// for.
type pickedKey struct {
	snap   *lanes.Snapshot
	n      int
	chosen string
}

// pickedCount counts the commits picked that the history shows, and the
// merges among them, walking its rows until every pick is found, as
// historyIDs does: once, as the menu opens.
func pickedCount(t *tab, h session.HistoryState) (found, merges int) {
	hv := &t.hist
	snap := h.Snap
	n := hv.picked.PeekLen()
	for r := 0; snap != nil && r < snap.Len() && found < n; r++ {
		if hv.picked.PeekHas(string(h.OID(snap.Commit(r)))) {
			found++
			if snap.Merges(r) > 0 {
				merges++
			}
		}
	}
	return found, merges
}

// prunePicked lets go of the commits picked that the history, read to
// its end, no longer has: a filter hid them, or no branch shown reaches
// them now. What is picked is then what the actions take, and the walks
// counting the picks stop at the oldest.
func (hv *historyState) prunePicked(h session.HistoryState) {
	n := hv.picked.PeekLen()
	if n == 0 || !h.Done || h.Snap == nil {
		return
	}
	snap := h.Snap
	found := make(map[string]bool, n)
	for r := 0; r < snap.Len() && len(found) < n; r++ {
		if id := string(h.OID(snap.Commit(r))); hv.picked.PeekHas(id) {
			found[id] = true
		}
	}
	if len(found) == n {
		return
	}
	var gone []string
	for _, id := range hv.picked.PeekKeys() {
		if !found[id] {
			gone = append(gone, id)
		}
	}
	for _, id := range gone {
		hv.picked.Delete(id)
	}
}

// savePatch asks where to save a patch, then writes it there.
func (a *App) savePatch(t *tab, req session.PatchSave, name string) {
	if a.SaveFile == nil {
		return
	}
	save, update := a.SaveFile, a.Update
	a.goWork(t, func() {
		file, err := save(locales.OpsSavePatchTitle(), name)
		update(func() {
			switch {
			case err != nil:
				a.tell(t, errText(err))
			case file != "":
				var store func()
				store = func() {
					t.s.SavePatch(req, file, func(err error) {
						switch {
						case reopened(err):
							// Cut short: written again, whole, from the
							// repository open now.
							a.askAgain(t, store)
						case err != nil:
							a.tell(t, errText(err))
						}
					})
				}
				store()
			}
		})
	})
}

// applyPatchFile asks for a patch file, reads what it changes, and asks
// before applying it.
func (a *App) applyPatchFile(t *tab) {
	if a.PickFile == nil || t.s.Queue == nil {
		return
	}
	pick, update := a.PickFile, a.Update
	a.goWork(t, func() {
		file, err := pick(locales.OpsApplyPatchTitle())
		update(func() {
			switch {
			case err != nil:
				a.tell(t, errText(err))
			case file != "":
				t.s.ReadPatchFile(file, func(pf session.PatchFile, err error) {
					if err != nil {
						a.tell(t, errText(err))
						return
					}
					a.askApply(t, pf)
				})
			}
		})
	})
}

func (a *App) askApply(t *tab, pf session.PatchFile) {
	base := redact.Control(filepath.Base(pf.Path))
	files := strings.Join(pf.Files[:min(len(pf.Files), 5)], ", ")
	if len(pf.Files) > 5 {
		files = locales.OpsApplyMoreFiles(len(pf.Files)-5, files)
	}
	files = redact.Control(files)
	title, msg := locales.OpsApplyTitle(base), locales.OpsApplyMessage(len(pf.Files), files)
	if pf.Mailbox {
		title, msg = locales.OpsApplyMailboxTitle(base), locales.OpsApplyMailboxMessage(len(pf.Files), files)
	}
	op, err := write.ApplyPatch(t.s.Where(), pf.Path, pf.Mailbox, pf.Files, t.s.Seen())
	if err != nil {
		a.notice = errText(err)
		return
	}
	a.confirm = confirmState{open: true, title: title, message: msg, button: locales.OpsApply(), safe: true, run: func() { a.submit(t, op, nil) }}
}

// bisectState is a tab's bisect in progress, read again as refs change.
type bisectState struct {
	state   session.BisectState
	readFor *refs.List
	readW   int
	readOp  repo.Operation
	loading bool
}

func (a *App) loadBisect(t *tab) {
	bs := &t.bisect
	st := t.s.State
	if bs.loading || (st.Refs == bs.readFor && t.s.Writes == bs.readW && st.Operation == bs.readOp) {
		return
	}
	bs.readFor, bs.readW, bs.readOp, bs.loading = st.Refs, t.s.Writes, st.Operation, true
	t.s.LoadBisect(func(s session.BisectState, err error) {
		bs.loading, bs.state = false, s
		if err != nil {
			a.tell(t, errText(err))
		}
	})
}

// bisectBar shows a bisect in progress over the history: how far it is,
// and the marks for the commit checked out.
func (a *App) bisectBar(t *tab) {
	a.keep(func() { a.loadBisect(t) })
	ro := a.when(func() bool { return t.s.Queue == nil })
	ui.Show(a.when(func() bool { return t.bisect.state.Active }), func() {
		ui.Row().Style(s.Padding(barPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
			ui.Text(a.text(func() string {
				switch bs := t.bisect.state; {
				case bs.FirstBad != "":
					return locales.OpsBisectFirstBad(bs.FirstBad[:10])
				case bs.OnlySkipped:
					return locales.OpsBisectOnlySkipped()
				case bs.Left >= 0:
					return locales.OpsBisectProgress(bs.Left, bs.Steps)
				case bs.OwnTerms():
					return locales.OpsBisectOwnTerms(redact.Control(bs.New), redact.Control(bs.Old))
				case bs.Bad == "":
					return locales.OpsBisectMarkBad()
				}
				return locales.OpsBisectMarkGood()
			})).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.Grow(1))
			ui.Show(a.when(func() bool { return t.bisect.state.FirstBad != "" }), func() {
				ui.Button(locales.OpsBisectShow()).OnClick(a.on(func() {
					id, _ := hex.DecodeString(t.bisect.state.FirstBad)
					a.chooseCommit(t, id)
				}))
			}, func() {
				for _, v := range []struct {
					label string
					v     write.BisectVerdict
				}{{locales.OpsBisectGood(), write.BisectGood}, {locales.OpsBisectBad(), write.BisectBad}, {locales.OpsBisectSkip(), write.BisectSkip}} {
					ui.Button(v.label).Disabled(ro).OnClick(a.on(func() {
						// The commit under test as the bar is clicked: a second
						// click queued behind the first must not mark the commit
						// the first one checks out next, untested.
						bs := t.bisect.state
						under := bs.Testing
						if under == "" {
							under = hex.EncodeToString(t.s.State.Head.OID)
						}
						op, err := write.BisectMarkTesting(t.s.Where(), bs.Term(v.v), under)
						a.submit(t, op, err)
					}))
				}
			})
			ui.Button(locales.OpsEndBisect()).Disabled(ro).OnClick(a.on(func() {
				a.submit(t, write.BisectReset(t.s.Where()), nil)
			}))
		})
	})
}

// cleanState lists what git clean would delete, to delete it.
type cleanState struct {
	open    bool
	t       *tab
	ignored bool
	loading bool
	paths   []string
	seen    []write.FileState
	err     string
}

func (a *App) openClean(t *tab) {
	a.cleanUI = cleanState{open: true, t: t}
	a.listClean()
}

func (a *App) listClean() {
	cs := &a.cleanUI
	cs.loading, cs.paths, cs.err = true, nil, ""
	ignored, t := cs.ignored, cs.t
	t.s.ListClean(ignored, func(paths []string, seen []write.FileState, err error) {
		if cs.t != t || cs.ignored != ignored {
			return
		}
		cs.loading, cs.paths, cs.seen = false, paths, seen
		if err != nil {
			cs.err = errText(err)
		}
	})
}

func (a *App) cleanView() {
	cs := &a.cleanUI
	a.modal(&cs.open, func(ui.Element) {
		t := cs.t
		if t == nil {
			return
		}
		dialogBox().Style(s.Width(dialogMedium), s.Height(440)).Children(func() {
			ui.Text(locales.OpsCleanTitle()).Style(s.FontWeight(s.Bold))
			ignored := field(a, &cs.ignored)
			ui.Checkbox(ignored, locales.OpsIncludeIgnoredFiles()).OnChange(a.on(func() {
				cs.ignored = ignored.Peek()
				a.listClean()
			}))
			const (
				cleanLoading = iota
				cleanFailed
				cleanNothing
				cleanPaths
			)
			ui.DynamicOn(live(a, func() int {
				switch {
				case cs.loading:
					return cleanLoading
				case cs.err != "":
					return cleanFailed
				case len(cs.paths) == 0:
					return cleanNothing
				}
				return cleanPaths
			}), func(what int) {
				switch what {
				case cleanLoading:
					loading("")
				case cleanFailed:
					ui.Text(a.text(func() string { return cs.err })).Style(s.TextColor(s.Palette.Danger), s.Grow(1)).Selectable()
				case cleanNothing:
					ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text(locales.OpsNothingToClean()).Style(s.TextColor(s.Palette.TextMuted))
					})
				default:
					ui.List(live(a, func() []string { return cs.paths }), func(p string) string { return p }, func(p string, _ ui.ListRow) {
						shown, why := showPath(p)
						txt := pathLabel(shown).Style(s.Font("monospace"), s.FontSize(textSmall), s.Padding(rowPadY, insetX))
						if why != "" {
							txt.Style(s.TextColor(s.Palette.Warning)).Description(why)
						}
					}).RowLabel(func(p string) string { return p }).Label(locales.OpsFilesToDelete()).Style(s.Grow(1))
				}
			})
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				label := func() string {
					if n := len(cs.paths); n > 0 {
						return locales.OpsDeleteItems(n)
					}
					return locales.CommonDelete()
				}
				// The destructive choice is never the default one.
				ui.Button(a.text(label)).Disabled(a.when(func() bool { return len(cs.paths) == 0 || cs.loading || t.s.Queue == nil })).OnClick(a.on(func() {
					op, err := write.Clean(t.s.Where(), cs.paths, cs.ignored, cs.seen)
					a.submit(t, op, err)
					cs.open = false
				}))
				ui.PrimaryButton(locales.CommonCancel()).OnClick(a.on(func() {
					cs.open = false
				}))
			})
		})
	})
}
