package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// The window's own shortcuts wait while a mygo dialog shows, but the app
// menu takes its keys before the window and mygo tells no one a dialog is
// up. Every dialog of the app is made through modal, dialogBase or
// confirmView, which count it while it shows, so that the menu's
// commands wait too: a Cmd+Enter meant for a dialog's text must not
// commit what is staged behind it.
//
// A dialog shows while its open, a plain field of the app's state, is
// set: made anew as it opens, from the state as it is then, and gone as
// it closes. A press outside it or Escape closes it, as mygo's do, unless
// it is held (heldModal).

// modal shows a dialog as ui.Dialog does while *open, counting it.
func (a *App) modal(open *bool, fn func(panel ui.Element)) { a.heldModal(open, nil, fn) }

// heldModal is modal for a dialog that Escape and a press outside do not
// close while held reports true: one showing work that only its own
// button stops.
func (a *App) heldModal(open *bool, held func() bool, fn func(panel ui.Element)) {
	a.dialogOf(open, held, func(sig *ui.Signal[bool]) {
		size := ui.Current().Size()
		ui.Dialog(sig, func(panel ui.Element) {
			// The theme's panel is at most 560 wide, under what a
			// dialog of the app gives its content (dialogWide, a chart):
			// the window bounds it instead.
			panel.Style(s.MaxWidth(func() float32 { return size.Get().Width - 2*insetX }))
			fn(panel)
		})
	})
}

// dialogBase shows a dialog as ui.DialogBase does while *open, counting
// it.
func (a *App) dialogBase(open *bool, fn func(backdrop, panel ui.Element)) {
	a.dialogOf(open, nil, func(sig *ui.Signal[bool]) { ui.DialogBase(sig, fn) })
}

// dialogOf makes a dialog with show while *open, giving it a signal of
// its own that closing it clears, which clears *open, unless held (if
// any) reports true.
func (a *App) dialogOf(open *bool, held func() bool, show func(*ui.Signal[bool])) {
	ui.Show(a.when(func() bool { return *open }), func() {
		// The app menu's commands wait while it shows: told as the count
		// moves, which settle, run before it, does not see.
		a.modals++
		a.tellRepoCommands()
		ui.OnCleanup(func() {
			a.modals--
			a.tellRepoCommands()
		})
		sig := ui.NewSignal(true)
		ui.Watch(sig.Get, func(v, _ bool) {
			if v || !*open {
				return
			}
			if held != nil && held() {
				// Set back as it is cleared, the dialog stays as it was.
				sig.Set(true)
				return
			}
			*open = false
			a.changed()
		})
		show(sig)
	})
}

// DialogOpen reports whether a dialog of the window shows, which then
// has the keys: the app menu's commands wait.
func (a *App) DialogOpen() bool { return a.modals > 0 }
