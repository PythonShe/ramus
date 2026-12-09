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
	a.dialogOf(&q.open, nil, func(open *ui.Signal[bool]) {
		ui.AlertDialog(open, q.title, q.message,
			ui.AlertButton{Label: locales.CommonCancel()},
			ui.AlertButton{Label: q.button, Destructive: !q.safe, OnClick: func() {
				// The alert closes as it runs: open is cleared, then this.
				if run := q.run; run != nil {
					q.run = nil
					q.open = false
					run()
					a.changed()
				}
			}})
	})
}
