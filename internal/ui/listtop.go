package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// keepTop sets how keyed list l keeps its place as rows come above the
// row at its top. By its keys alone, mygo keeps that row at the top even
// while the list shows its top, which hides what came above it: a new
// reflog entry, stash or commit. So a list showing its top shows its new
// top as the first of items, keyed by key, changes; one the user
// scrolled keeps their row at its top. Call it where l is made, with
// the items it shows; for a table, give it the table's Rows.
func keepTop[T any, K comparable](l *ui.ListElement[T, K], items func() []T, key func(T) K) {
	ui.Watch(func() K {
		var none K
		if its := items(); len(its) > 0 {
			return key(its[0])
		}
		return none
	}, func(_, _ K) {
		// As the last frame showed it, before the rows came: the list
		// places them, and the scroll asked here after, as it next lays
		// out.
		if first, _ := l.Visible(); first <= 0 {
			l.ScrollTo(0, s.Start)
		}
	})
}

// shownRows is what a list showed in its last frame and the key of each
// of its rows, which the tests of how a list keeps its place ask: mygo's
// list does not give its keys back.
type shownRows struct {
	visible func() (first, last int)
	key     func(i int) any
}

// rowsShown is the shownRows of list l of items, keyed by key.
func rowsShown[T any, K comparable](l *ui.ListElement[T, K], items func() []T, key func(T) K) shownRows {
	return shownRows{l.Visible, func(i int) any {
		its := ui.Untrack(items)
		if i < 0 || i >= len(its) {
			return nil
		}
		return key(its[i])
	}}
}
