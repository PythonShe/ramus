package ui

import (
	"math"
	"strings"

	"github.com/egoist/mygo/ui"
)

// findFields are the search and filter fields Find focuses, one of each
// view that has one; a view keeps its own here as it makes it
// (a.find.changes = ui.SearchField(...)), nil or gone while it does not
// show.
type findFields struct {
	welcome, changes, refs *ui.TextInputElement
	// waiting stops the Find waiting for its field, nil none.
	waiting func()
}

// focusFind focuses the search or filter field of what the window
// shows, with its text selected for typing anew: Find.
func (a *App) focusFind() {
	// A Find still waiting for another view's field would take the focus
	// there once that field shows.
	a.find.cancel()
	t := a.current()
	if t != nil {
		t.hist.focusFind = false
	}
	var f **ui.TextInputElement
	switch {
	case t == nil:
		f = &a.find.welcome
	case t.sel == "changes":
		f = &a.find.changes
	case t.sel == "history":
		a.focusHistoryFind(t)
	case t.sel == "refs" || strings.HasPrefix(t.sel, "refs/"):
		// A ref chosen in the sidebar shows the same page, at it.
		f = &a.find.refs
	}
	if f == nil {
		return
	}
	focus := func() {
		if in := *f; in != nil && in.Valid() {
			in.Focus()
			in.SetTextSelection(0, math.MaxInt)
		}
	}
	// Asked from a shortcut, the field takes the focus at once; from the
	// menu or the palette, the page it is on may show only once what the
	// command changed is laid out, and a dialog closing gives the focus
	// back to where it was: it takes it again then. A Find whose field
	// does not show by then, as Remotes, which has no filter, is dropped,
	// or it would take the focus once that field shows, the user typing
	// elsewhere by then.
	focus()
	if c := a.ctx; c != nil {
		a.find.waiting = c.After(0, func() {
			a.find.waiting = nil
			focus()
		})
	}
}

// cancel drops the Find waiting for a field, if one is.
func (f *findFields) cancel() {
	if f.waiting != nil {
		f.waiting()
		f.waiting = nil
	}
}
