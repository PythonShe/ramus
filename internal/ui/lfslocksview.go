package ui

import (
	"errors"
	"strings"

	s "github.com/egoist/mygo/style"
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
	a.keep(func() {
		// The router keeps a page left in its history: it reads only
		// while it shows, as leaving it stopped its read.
		if t.shown == sideLocks {
			a.loadLocks(t)
		}
	})
	ro := a.when(func() bool { return t.s.Queue == nil })
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Padding(bannerPadY, insetX), s.Gap(spaceL), s.Align(s.Center)).Children(func() {
			ui.Text(locales.RepoSectionLocks()).Style(s.FontWeight(s.Bold), s.Grow(1))
			lock := func() {
				path := strings.TrimSpace(ls.path)
				if t.s.Queue == nil || path == "" {
					return
				}
				if _, err := t.s.LFSLock(path); err != nil {
					a.tell(t, errText(err))
				} else {
					ls.path = ""
				}
			}
			ui.TextInput(field(a, &ls.path)).Placeholder(locales.LocksPath()).OnSubmit(a.on(lock)).
				Label(locales.LocksPath()).Style(s.Width(fieldWide)).Disabled(ro)
			ui.Button(locales.LocksLock()).Disabled(a.when(func() bool { return t.s.Queue == nil || strings.TrimSpace(ls.path) == "" })).
				OnClick(a.on(lock))
			ui.Button(locales.MenuRefresh()).Disabled(a.when(func() bool { return ls.loading })).OnClick(a.on(func() {
				ls.listed = -1
			}))
		})
		const (
			showErr = iota
			showLoading
			showNone
			showLocks
		)
		ui.DynamicOn(live(a, func() int {
			switch n := len(ls.locks.List); {
			case ls.err != "":
				return showErr
			case n == 0 && ls.loading:
				return showLoading
			case n == 0:
				return showNone
			}
			return showLocks
		}), func(show int) {
			switch show {
			case showErr:
				errorMessage(a.text(func() string { return ls.err }))
			case showLoading:
				loading("")
			case showNone:
				emptyState(locales.LocksNone())
			default:
				a.locksTable(t)
			}
		})
	})
	a.confirmView(&ls.ask)
}

// lockKey is a lock's key in the table: a menu opened on a lock acts on
// it, by then perhaps at another index as the locks were read again.
func lockKey(l lfs.Lock) [2]string { return [2]string{l.ID, l.Path} }

// locksTable is the table of tab t's locks.
func (a *App) locksTable(t *tab) {
	ls := &t.locks
	locks := func() []lfs.Lock { return ls.locks.List }
	sel := chosenKey(a, &ls.chosen, live(a, func() [][2]string {
		keys := make([][2]string, len(ls.locks.List))
		for i, l := range ls.locks.List {
			keys[i] = lockKey(l)
		}
		return keys
	}))
	cols := []ui.TableColumn{
		{Title: locales.ColumnFile(), ID: "file", MinWidth: 120},
		{Title: locales.ColumnOwner(), ID: "owner", Width: 160, MinWidth: 60},
		dateColumn(),
	}
	tbl := savedTable(a, "lfslocks", &ls.list, locks, lockKey, cols, func(l lfs.Lock, col int) {
		k := ls.list.ink(func() bool { return sel.Get() == lockKey(l) })
		switch col {
		case 0:
			ui.Row().Style(s.Gap(spaceS), s.Align(s.Center)).Children(func() {
				fileIcon(l.Path, k)
				ui.Text(redact.Control(l.Path)).Style(s.SingleLine(true))
			})
		case 1:
			o := ui.Text(lockOwner(l)).Style(s.SingleLine(true))
			if !l.Ours {
				o.Style(s.TextColor(k.Muted))
			}
		case 2:
			mutedCell(k, func() string { return ago(a.clock(), l.At) })
		}
	}).Select(sel).
		RowLabel(func(l lfs.Lock) string { return locales.LocksRow(l.Path, lockOwner(l)) }).
		CellMenu(func(m *ui.Menu, l lfs.Lock, _ int) { a.lockMenu(m, t, l) }).
		Label(locales.LocksList()).Style(s.Grow(1))
	keepTop(tbl.Rows, live(a, locks), lockKey)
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
func (a *App) lockMenu(m *ui.Menu, t *tab, l lfs.Lock) {
	ro := t.s.Queue == nil
	m.Item(locales.LocksUnlock()).Disabled(ro || t.locks.locks.Verified && !l.Ours).OnClick(a.on(func() { a.unlock(t, l, false) }))
	msg := locales.LocksForceMessageOurs()
	if !l.Ours {
		msg = locales.LocksForceMessage(redact.Control(l.Owner))
	}
	m.Item(locales.LocksForceUnlock()).Disabled(ro).Danger().OnClick(a.on(func() {
		t.locks.ask = confirmState{open: true, title: locales.LocksForceTitle(redact.Control(l.Path)), message: msg,
			button: locales.LocksForceButton(), run: func() { a.unlock(t, l, true) }}
	}))
	m.Separator()
	a.fileMenu(m, t, l.Path)
}

func (a *App) unlock(t *tab, l lfs.Lock, force bool) {
	if _, err := t.s.LFSUnlock(l, force); err != nil {
		a.tell(t, errText(err))
	}
}

// fileLockMenu offers a changed file's lock in its menu, in a repository
// that keeps files in LFS: to take it, to release it when it is the
// user's, or who holds it.
func (a *App) fileLockMenu(m *ui.Menu, t *tab, path string) {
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
			m.Item(locales.LocksUnlockFile()).Disabled(ro).OnClick(a.on(func() { a.unlock(t, l, false) }))
		} else {
			m.Item(locales.LocksLockedBy(redact.Control(l.Owner))).Disabled(true)
		}
		m.Separator()
		return
	}
	m.Item(locales.LocksLockFile()).Disabled(ro).OnClick(a.on(func() {
		if _, err := t.s.LFSLock(path); err != nil {
			a.tell(t, errText(err))
		}
	}))
	m.Separator()
}
