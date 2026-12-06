package ui

import (
	"github.com/egoist/mygo/ui"

	"ramus/locales"
)

// confirmView shows a pending question as an alert: Cancel, then the
// action. An action that loses nothing is the default; one that destroys
// is destructive, in the Danger color with Cancel the default. Escape
// answers Cancel.
func (a *App) confirmView(c *ui.Context, q *confirmState) {
	if !q.open {
		return
	}
	// Counted as a.modal counts its dialogs: the app menu's commands wait
	// while it is up.
	a.modals++
	choice := ui.AlertDialogWith(c, &q.open, q.title, q.message,
		ui.AlertButton{Label: locales.CommonCancel()},
		ui.AlertButton{Label: q.button, Destructive: !q.safe})
	if choice == 1 && q.run != nil {
		run := q.run
		q.run = nil
		run()
	}
}
