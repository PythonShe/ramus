package ui

import "github.com/egoist/mygo/ui"

// The window's own shortcuts wait while a mygo dialog shows, but the app
// menu takes its keys before the window and mygo tells no one a dialog is
// up. Every dialog of the app is made through modal, dialogBase or
// confirmView, which count it while it shows, so that the menu's
// commands wait too: a Cmd+Enter meant for a dialog's text must not
// commit what is staged behind it.
//
// A dialog shows while its open, a plain field of the app's state, is
// set: made anew as it opens, from the state as it is then, and gone as
// it closes. A press outside it or Escape closes it, as mygo's do.

// modal shows a dialog as ui.Dialog does while *open, counting it.
func (a *App) modal(open *bool, fn func(panel ui.Element)) {
	a.dialogOf(open, func(sig *ui.Signal[bool]) { ui.Dialog(sig, fn) })
}

// dialogBase shows a dialog as ui.DialogBase does while *open, counting
// it.
func (a *App) dialogBase(open *bool, fn func(backdrop, panel ui.Element)) {
	a.dialogOf(open, func(sig *ui.Signal[bool]) { ui.DialogBase(sig, fn) })
}

// dialogOf makes a dialog with show while *open, giving it a signal of
// its own that closing it clears, which clears *open.
func (a *App) dialogOf(open *bool, show func(*ui.Signal[bool])) {
	ui.Show(a.when(func() bool { return *open }), func() {
		a.modals++
		ui.OnCleanup(func() { a.modals-- })
		sig := ui.NewSignal(true)
		ui.Watch(sig.Get, func(v, _ bool) {
			if !v && *open {
				*open = false
				a.changed()
			}
		})
		show(sig)
	})
}

// DialogOpen reports whether a dialog of the window shows, which then
// has the keys: the app menu's commands wait.
func (a *App) DialogOpen() bool { return a.modals > 0 }
