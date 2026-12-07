package ui

import (
	"encoding/hex"
	"maps"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/settings"
	"ramus/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// tableState is the state of a table whose columns the user moves and
// resizes, which the settings keep by the table's key.
type tableState struct {
	ui.ListState
	// key is the table whose layout Columns holds, and from that layout
	// as the settings had it, to follow a change another window saved.
	key  string
	from settings.TableLayout
}

// chosen reports whether row is chosen.
func (s *tableState) chosen(row int) bool {
	return s.Selected != nil && *s.Selected == row
}

// ink is the colours a table cell takes for its text: the theme's, or on
// a chosen row AccentText, as the muted grey, the warning amber and the
// success green are all hard to read on the accent.
type ink struct {
	Muted, Warning, Success, Danger, Accent style.Color
}

// plainInk is the theme's colours, for a cell outside a chosen row.
func plainInk(th *ui.Theme) ink {
	return ink{th.TextMuted, th.Warning, th.Success, th.Danger, th.Accent}
}

// chosenInk is the colours for the text of a chosen row.
func chosenInk(th *ui.Theme) ink {
	// Secondary text in full: dimmed, it fell to about 3:1 on the dark
	// theme's accent. Its smaller size still sets it apart.
	return ink{th.AccentText, th.AccentText, th.AccentText, th.AccentText, th.AccentText}
}

// ink returns the colours for the cells of row: AccentText only while
// mygo paints the row in the accent, which it does while the table has
// the focus; without it the row is grey and takes the theme's colours.
func (s *tableState) ink(row int) ink {
	c := ui.Current()
	if !s.chosen(row) || !s.Emphasized() {
		return plainInk(c.Theme())
	}
	return chosenInk(c.Theme())
}

// rowInk returns the colours for the text of a list's row r, which mygo
// paints in the accent while it is chosen, alone or among others, and its
// list has the focus.
func rowInk(r ui.ListRow) ink {
	if r.Emphasized() {
		return chosenInk(r.Context.Theme())
	}
	return plainInk(r.Context.Theme())
}

// savedTable is a ui.Table whose columns keep the order and the widths
// the user gives them, in the settings under key. Columns are known by
// their IDs, which must not change with the language. It returns the
// table, whose Changed and Submitted report as a ui.Table's do.
func (a *App) savedTable(key string, s *tableState, cols []ui.TableColumn, n int, cell func(row, col int)) ui.Element {
	saved := a.Settings.Tables[key]
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if s.key != key || !sameLayout(s.from, saved) {
		s.key, s.from = key, saved
		s.Columns = ui.TableLayout(saved)
	}
	// Rows as dense as the history's, not the theme's roomier ones, but
	// for a table that set rows of two lines.
	if s.RowHeight == 0 {
		s.RowHeight = rowHeight
	}
	// Headers name the columns quietly, below the rows' text.
	s.HeaderCell = func(cell ui.Element, _ int) { cell.FontSize(textSmall) }
	s.HeaderMenu = func(m *ui.Menu, _ int) {
		if m.Item(locales.ColumnsReset()).Disabled(len(s.Columns.Order) == 0 && len(s.Columns.Widths) == 0).Chosen() {
			s.Columns = ui.TableLayout{}
			a.keepTable(key, s)
		}
	}
	// TODO(mygo 1.0): ui.Table takes the items and a key in 1.0, not a *ListState: ui.Table(items, key, columns, func(it T, col int) { … }); selection is .Select or .SelectMany
	tbl := ui.Table(&s.ListState, cols, n, cell)
	// Changed reports a new choice of row too: only a new layout is kept.
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	if tbl.Changed() && !sameLayout(settings.TableLayout(s.Columns), saved) {
		a.keepTable(key, s)
	}
	return tbl
}

// keepTable saves the layout of s's columns as table key's.
func (a *App) keepTable(key string, s *tableState) {
	// A new map: the settings saving off the main thread, and the other
	// windows, hold the old one.
	tables := maps.Clone(a.Settings.Tables)
	l := settings.TableLayout(s.Columns)
	if len(l.Order) == 0 && len(l.Widths) == 0 {
		delete(tables, key)
	} else {
		if tables == nil {
			tables = map[string]settings.TableLayout{}
		}
		tables[key] = l
	}
	if len(tables) == 0 {
		tables = nil
	}
	a.Settings.Tables = tables
	s.from = l
	a.keepSettings()
}

func sameLayout(x, y settings.TableLayout) bool {
	return slices.Equal(x.Order, y.Order) && maps.Equal(x.Widths, y.Widths)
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
func mutedCell(k ink, s string) ui.Element {
	// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.Text(s).Style(style.FontSize(textSmall), style.TextColor(k.Muted), style.SingleLine(true))
}

// hashCell is a commit's abbreviated hash.
func hashCell(k ink, oid []byte) ui.Element {
	return mutedCell(k, hex.EncodeToString(oid)[:min(8, 2*len(oid))]).Style(style.Font("monospace"))
}
