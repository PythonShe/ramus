package ui

import (
	"github.com/egoist/mygo/ui"

	"ramus/locales"
)

// confirmView shows a pending question as an alert: Cancel, then the
// action. An action that loses nothing is the default; one that destroys
// is destructive, in the Danger color with Cancel the default. Escape
// answers Cancel.
func (a *App) confirmView(q *confirmState) {
	if !q.open {
		return
	}
	// Counted as a.modal counts its dialogs: the app menu's commands wait
	// while it is up.
	a.modals++
	// TODO(mygo 1.0): ui.AlertDialogWith takes a signal in 1.0, not a pointer: keep q.open in a *ui.Signal and pass it
	// TODO(mygo 1.0): ui.AlertDialogWith is gone: ui.AlertDialog(open, title, message, ui.AlertButton{Label: …, Destructive: true, OnClick: …})
	choice := ui.AlertDialogWith(&q.open, q.title, q.message,
		ui.AlertButton{Label: locales.CommonCancel()},
		ui.AlertButton{Label: q.button, Destructive: !q.safe})
	if choice == 1 && q.run != nil {
		run := q.run
		q.run = nil
		run()
	}
}
