package ui

import "github.com/egoist/mygo/ui"

// keepTop sets how keyed list l keeps its place as rows come above the
// row at its top. By its keys alone, mygo keeps that row at the top even
// while the list shows its top, which hides what came above it: a new
// reflog entry, stash or commit. So a list showing its top keeps its
// offset and shows its new top as items, which it shows, change; one the
// user scrolled keeps their row at its top. Call it where l is made; for
// a table, give it the table's Rows.
func keepTop[T any, K comparable](l *ui.ListElement[T, K], items func() []T) {
	l.KeepOffset(func() bool {
		items()
		// As the last frame showed it, before the rows came: mygo reads
		// this as the items change and uses it as the list next lays out.
		first, _ := l.Visible()
		return first <= 0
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
