package ui

import (
	"errors"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/lfs"
	"ramus/internal/git/redact"
	"ramus/internal/session"
	"ramus/locales"
)

// lockState is a tab's Git LFS locks view: the files locked on the
// repository's LFS server, and who holds each.
type lockState struct {
	// listed is the session's Writes count the locks were read at, -1
	// for never: a lock or unlock is a write, so it reads them again.
	listed  int
	loading bool
	// read is set once the locks were read at all, if not lately.
	read   bool
	locks  lfs.Locks
	err    string
	list   tableState
	chosen int
	// path is the file the next lock is taken on.
	path string
	ask  confirmState
}

func newLockState() lockState { return lockState{listed: -1, chosen: -1} }

// sideLocks is the sidebar key of the locks view.
const sideLocks = "lfslocks"

// loadLocks reads the locks when the view has none or a write may have
// changed them.
func (a *App) loadLocks(t *tab) {
	ls := &t.locks
	if ls.loading || ls.listed == t.s.Writes || t.s.Repo == nil {
		return
	}
	ls.loading = true
	at := t.s.Writes
	t.s.LFSLocks(func(l lfs.Locks, err error) {
		if reopened(err) {
			// Read again as shown next, a reopen counting as a write; the
			// locks listed stay till then.
			ls.loading = false
			return
		}
		ls.loading, ls.listed, ls.read = false, at, true
		ls.err = ""
		switch {
		case errors.Is(err, lfs.ErrNoLFS):
			ls.err = locales.LocksNoLFS()
		case errors.Is(err, session.ErrReadOnly):
			ls.err = locales.LocksReadOnly()
		case err != nil:
			ls.err = errText(err)
		}
		var keep string
		if ls.chosen >= 0 && ls.chosen < len(ls.locks.List) {
			keep = ls.locks.List[ls.chosen].ID
		}
		ls.locks, ls.chosen = l, -1
		for i, x := range l.List {
			if x.ID == keep {
				ls.chosen = i
			}
		}
	})
}

// lfsLocksView lists the locks and takes and releases them.
func (a *App) lfsLocksView(t *tab) {
	ls := &t.locks
	a.loadLocks(t)
	ro := t.s.Queue == nil
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(bannerPadY, insetX), style.Gap(spaceL), style.Align(style.Center)).Children(func() {
			ui.Text(locales.RepoSectionLocks()).Style(style.FontWeight(style.Bold), style.Grow(1))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep ls.path in a *ui.Signal and pass it
			in := ui.TextInput(&ls.path).Placeholder(locales.LocksPath()).Label(locales.LocksPath()).Style(style.Width(fieldWide)).Disabled(ro)
			path := strings.TrimSpace(ls.path)
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Button(locales.LocksLock()).Disabled(ro || path == "").Clicked() || in.Submitted() && !ro && path != "" {
				if _, err := t.s.LFSLock(path); err != nil {
					a.tell(t, errText(err))
				} else {
					ls.path = ""
				}
			}
			// TODO(mygo 1.0): this handler changes ls.listed, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.MenuRefresh()).Disabled(ls.loading).OnClick(func() {
				ls.listed = -1
			})
		})
		locks := ls.locks.List
		switch {
		case ls.err != "":
			errorMessage(ls.err)
			return
		case len(locks) == 0 && ls.loading:
			loading("")
			return
		case len(locks) == 0:
			emptyState(locales.LocksNone())
			return
		}
		ls.list.Selected = &ls.chosen
		// A menu opened on a lock is built again for the item chosen, by
		// then perhaps at another index as the locks were read again.
		ls.list.Key = func(i int) any { return [2]string{locks[i].ID, locks[i].Path} }
		keepTop(&ls.list.ListState)
		ls.list.Label = func(i int) string { return locales.LocksRow(locks[i].Path, lockOwner(locks[i])) }
		var act func()
		ls.list.CellMenu = func(m *ui.Menu, i, _ int) { a.lockMenu(m, t, locks[i], &act) }
		cols := []ui.TableColumn{
			{Title: locales.ColumnFile(), ID: "file", MinWidth: 120},
			{Title: locales.ColumnOwner(), ID: "owner", Width: 160, MinWidth: 60},
			dateColumn(),
		}
		now := a.Now()
		a.savedTable("lfslocks", &ls.list, cols, len(locks), func(i, col int) {
			l := locks[i]
			k := ls.list.ink(i)
			switch col {
			case 0:
				ui.Row().Style(style.Gap(spaceS), style.Align(style.Center)).Children(func() {
					fileIcon(l.Path, k)
					ui.Text(redact.Control(l.Path)).Style(style.SingleLine(true))
				})
			case 1:
				o := ui.Text(lockOwner(l)).Style(style.SingleLine(true))
				if !l.Ours {
					// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
					o.TextColor(k.Muted)
				}
			case 2:
				mutedCell(k, ago(now, l.At))
			}
		}).Label(locales.LocksList()).Style(style.Grow(1))
		if act != nil {
			act()
		}
	})
	a.confirmView(&ls.ask)
}

// lockOwner names who holds l, the user as themselves.
func lockOwner(l lfs.Lock) string {
	if l.Ours {
		return locales.LocksYou(redact.Control(l.Owner))
	}
	return redact.Control(l.Owner)
}

// lockMenu is the context menu of a lock: release it, forced when
// someone else holds it, and what a changed file's menu offers.
func (a *App) lockMenu(m *ui.Menu, t *tab, l lfs.Lock, act *func()) {
	ro := t.s.Queue == nil
	if m.Item(locales.LocksUnlock()).Disabled(ro || t.locks.locks.Verified && !l.Ours).Chosen() {
		*act = func() { a.unlock(t, l, false) }
	}
	if m.Item(locales.LocksForceUnlock()).Disabled(ro).Danger().Chosen() {
		msg := locales.LocksForceMessageOurs()
		if !l.Ours {
			msg = locales.LocksForceMessage(redact.Control(l.Owner))
		}
		*act = func() {
			t.locks.ask = confirmState{open: true, title: locales.LocksForceTitle(redact.Control(l.Path)), message: msg,
				button: locales.LocksForceButton(), run: func() { a.unlock(t, l, true) }}
		}
	}
	m.Separator()
	a.fileMenu(m, t, l.Path, act)
}

func (a *App) unlock(t *tab, l lfs.Lock, force bool) {
	if _, err := t.s.LFSUnlock(l, force); err != nil {
		a.tell(t, errText(err))
	}
}

// fileLockMenu offers a changed file's lock in its menu, in a repository
// that keeps files in LFS: to take it, to release it when it is the
// user's, or who holds it.
func (a *App) fileLockMenu(m *ui.Menu, t *tab, path string, act *func()) {
	if !t.s.State.LFS {
		return
	}
	// Read here too: the locks page may never have been shown, and a
	// lock offered on a file already locked only fails at the server.
	a.loadLocks(t)
	if !t.locks.read {
		m.Item(locales.LocksReading()).Disabled(true)
		m.Separator()
		return
	}
	if t.locks.err != "" {
		// Not offered blind: a lock taken may be another's.
		m.Item(locales.LocksNotRead()).Disabled(true)
		m.Separator()
		return
	}
	ro := t.s.Queue == nil
	for _, l := range t.locks.locks.List {
		if l.Path != path {
			continue
		}
		if l.Ours || !t.locks.locks.Verified {
			if m.Item(locales.LocksUnlockFile()).Disabled(ro).Chosen() {
				*act = func() { a.unlock(t, l, false) }
			}
		} else {
			m.Item(locales.LocksLockedBy(redact.Control(l.Owner))).Disabled(true)
		}
		m.Separator()
		return
	}
	if m.Item(locales.LocksLockFile()).Disabled(ro).Chosen() {
		*act = func() {
			if _, err := t.s.LFSLock(path); err != nil {
				a.tell(t, errText(err))
			}
		}
	}
	m.Separator()
}
