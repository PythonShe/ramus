package ui

import (
	"encoding/hex"
	"maps"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/settings"
	"ramus/locales"
)

// tableState is the state of a table whose columns the user moves and
// resizes, which the settings keep by the table's key.
type tableState struct {
	// el is the table, once made, whose focus the ink of its chosen row
	// follows.
	el ui.Element
	// rows is what its rows last showed.
	rows shownRows
	// scrolls are where its tables, by their keys, were scrolled: a page
	// is made anew each time it shows, its tables with it, which come
	// back where they were left.
	scrolls map[string]*ui.ScrollState
}

// scroll is where table key of ts was scrolled.
func (ts *tableState) scroll(key string) *ui.ScrollState {
	if ts.scrolls == nil {
		ts.scrolls = map[string]*ui.ScrollState{}
	}
	sc := ts.scrolls[key]
	if sc == nil {
		sc = ui.NewScrollState()
		ts.scrolls[key] = sc
	}
	return sc
}

// keptScroll is where a list made anew for each of what it shows, of,
// was scrolled: the list made again for the same, as its page shows
// again, comes back there; one of another starts at its top.
type keptScroll[K comparable] struct {
	of K
	sc *ui.ScrollState
}

// at is where the list of of was scrolled.
func (k *keptScroll[K]) at(of K) *ui.ScrollState {
	if k.sc == nil || k.of != of {
		k.of, k.sc = of, ui.NewScrollState()
	}
	return k.sc
}

// ink is the colors a table cell or a list row takes for its text: the
// theme's, or on a row shown in the accent AccentText, as the muted grey,
// the warning amber and the success green are all hard to read on the
// accent. Each is a binding, given to s.TextColor or s.Background, that
// follows whether the row shows in the accent.
type ink struct {
	Muted, Warning, Success, Danger, Accent func() s.Color
	// on reports whether the row shows in the accent, nil never.
	on func() bool
}

// accented reports whether the row shows in the accent: read in a
// binding, which follows it.
func (k ink) accented() bool { return k.on != nil && k.on() }

// chosenInk is the colors for text on the accent.
func chosenInk() ink { return inkWhen(func() bool { return true }) }

// plainInk is the theme's colors, for text outside a chosen row.
func plainInk() ink { return inkWhen(nil) }

// inkWhen is the theme's colors, and AccentText while on reports the
// row shows in the accent; nil never.
func inkWhen(on func() bool) ink {
	pick := func(c s.Color) func() s.Color {
		if on == nil {
			return func() s.Color { return c }
		}
		return func() s.Color {
			if on() {
				// Secondary text in full: dimmed, it fell to about 3:1 on
				// the dark theme's accent. Its smaller size still sets it
				// apart.
				return s.Palette.AccentText
			}
			return c
		}
	}
	return ink{pick(s.Palette.TextMuted), pick(s.Palette.Warning), pick(s.Palette.Success), pick(s.Palette.Danger), pick(s.Palette.Accent), on}
}

// ink returns the colors for the cells of a row chosen while chosen
// reports so: AccentText only while mygo paints the row in the accent,
// which it does while the table has the focus; without it the row is
// grey and takes the theme's colors.
func (ts *tableState) ink(chosen func() bool) ink {
	return inkWhen(func() bool { return chosen() && ts.el.Valid() && ts.el.FocusWithin() })
}

// rowInk returns the colors for the text of row r of list, which mygo
// paints in the accent while it is chosen, alone or among others, and
// list has the focus.
func rowInk(r ui.ListRow, list *ui.Element) ink {
	return inkWhen(func() bool { return r.Selected() && list.Valid() && list.FocusWithin() })
}

// savedTable is a ui.Table of items whose columns keep the order and the
// widths the user gives them, in the settings under key, and follow the
// settings as another window changes them. Columns are known by their
// IDs, which must not change with the language. Its rows are one line
// high: a table of rows of two lines sets RowHeight.
func savedTable[T any, K comparable](a *App, key string, ts *tableState, items func() []T, keyOf func(T) K, cols []ui.TableColumn, cell func(item T, col int)) *ui.TableElement[T, K] {
	saved := func() ui.TableLayout { return ui.TableLayout(a.Settings.Tables[key]) }
	layout := ui.NewSignalFunc(saved(), ui.TableLayout.Equal)
	ui.WatchFunc(live(a, saved), func(l, _ ui.TableLayout) { layout.Set(l) }, ui.TableLayout.Equal)
	ui.WatchFunc(layout.Get, func(l, _ ui.TableLayout) {
		if !l.Equal(saved()) {
			a.keepTable(key, l)
			a.changed()
		}
	}, ui.TableLayout.Equal)
	tbl := ui.Table(live(a, items), keyOf, cols, cell).Columns(layout).
		// Rows as dense as the history's, not the theme's roomier ones.
		RowHeight(rowHeight).
		// Headers name the columns quietly, below the rows' text.
		HeaderCell(func(cell ui.Element, _ int) { cell.Style(s.FontSize(textSmall)) }).
		HeaderMenu(func(m *ui.Menu, _ int) {
			l := layout.Peek()
			m.Item(locales.ColumnsReset()).Disabled(len(l.Order) == 0 && len(l.Widths) == 0).
				OnClick(func() { layout.Set(ui.TableLayout{}) })
		})
	tbl.Rows.TrackScroll(ts.scroll(key))
	el := tbl.Element
	ts.el, ts.rows = el, rowsShown(tbl.Rows, items, keyOf)
	ui.OnCleanup(func() {
		// Gone with its page, unless another table took its place.
		if ts.el == el {
			ts.el, ts.rows = ui.Element{}, shownRows{}
		}
	})
	return tbl
}

// pointWhileMade sets *p, which outlives the view, to v, made in it, and
// back to nothing as the view goes, unless another took its place by
// then: nothing points into a page gone.
func pointWhileMade[T comparable](p *T, v T) {
	*p = v
	ui.OnCleanup(func() {
		if *p == v {
			var none T
			*p = none
		}
	})
}

// keepTable saves l as the layout of table key's columns.
func (a *App) keepTable(key string, l ui.TableLayout) {
	// A new map: the settings saving off the main thread, and the other
	// windows, hold the old one.
	tables := maps.Clone(a.Settings.Tables)
	if len(l.Order) == 0 && len(l.Widths) == 0 {
		delete(tables, key)
	} else {
		if tables == nil {
			tables = map[string]settings.TableLayout{}
		}
		tables[key] = settings.TableLayout(l)
	}
	if len(tables) == 0 {
		tables = nil
	}
	a.Settings.Tables = tables
	a.keepSettings()
}

// The columns lists of commits share: when, and which.
func dateColumn() ui.TableColumn {
	return ui.TableColumn{Title: locales.ColumnDate(), ID: "date", Width: 120, MinWidth: 90}
}

func commitColumn() ui.TableColumn {
	return ui.TableColumn{Title: locales.ColumnCommit(), ID: "commit", Width: 84, MinWidth: 50}
}

// commitColumns are a list of commits' columns: the message, taking the
// room the others leave, its author, its date and its hash.
func commitColumns() []ui.TableColumn {
	return []ui.TableColumn{
		{Title: locales.ColumnMessage(), ID: "message", MinWidth: 80},
		{Title: locales.ColumnAuthor(), ID: "author", Width: 140, MinWidth: 60},
		dateColumn(), commitColumn(),
	}
}

// mutedCell is the text of a column that says less than the row's
// first: smaller, muted, on one line.
func mutedCell[V ui.StringValue](k ink, text V) ui.Element {
	return ui.Text(text).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true))
}

// hashCell is a commit's abbreviated hash.
func hashCell(k ink, oid []byte) ui.Element {
	return mutedCell(k, hex.EncodeToString(oid)[:min(8, 2*len(oid))]).Style(s.Font("monospace"))
}
