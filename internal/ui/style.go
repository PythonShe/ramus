package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/locales"
)

// The app's spacing, type sizes and shared frames. Views take their
// numbers from here, never literals, so the same kind of thing looks the
// same in every view.

// The spacing steps.
const (
	space2XS = 2
	spaceXS  = 4
	spaceS   = 6
	spaceM   = 8
	spaceL   = 12
	spaceXL  = 16
	space2XL = 20
	space3XL = 24
)

// Spacing by role.
const (
	// insetX is every pane's left and right inset, so bars, rows,
	// headers and messages in a pane line up.
	insetX = spaceL
	// barPadY pads a toolbar or a pane's header.
	barPadY = spaceS
	// rowPadY pads a one-line list row; rowTallPadY a row of two lines.
	rowPadY     = spaceXS
	rowTallPadY = spaceS
	// bannerPadY pads a band across the top of a pane that asks
	// something: trust, force push, a commit-graph to write.
	bannerPadY = spaceM
	dialogPad  = space2XL
	dialogGap  = spaceL
	// rowHeight is a one-line list row: a line of text and rowPadY
	// above and below it.
	rowHeight = 24
	// rowTallHeight is a list row of two lines: a line of text, a caption
	// under it, and rowTallPadY above and below them.
	rowTallHeight = 44
	// controlHeight is a toolbar button's height, which what sits on a
	// bar beside toolbar buttons, as a tab, takes too.
	controlHeight = 28
	// barHeight is the least height of a pane's first row, its bar or
	// header, whether it holds controls or only text: panes side by side
	// put their first lines at one height.
	barHeight = controlHeight + 2*barPadY
	// messagePadY is the space above a commit's subject, which centres
	// its first line on a bar beside it.
	messagePadY = spaceL
)

// Type sizes. Body text takes the theme's size and sets none: it is 13 on
// macOS and 14 elsewhere.
const (
	textSmall   = 12
	textCaption = 11
	// textTitle heads a pane of a dialog that has several.
	textTitle   = 15
	textDisplay = 28
)

// Icon sizes: a chevron after a title, an icon beside text in a row or
// a button, and a toolbar's icons and a file's.
const (
	iconSmall  = 10
	iconMedium = 14
	iconLarge  = 16
)

// statusLetterW is the width of a file's status letter, M or A, in a list,
// and statusLetterSmallW of one in textSmall.
const (
	statusLetterW      = spaceXL
	statusLetterSmallW = iconMedium
)

// markW is the column of a mark before a row's name, as the check by the
// branch checked out, which rows without one keep empty to line up.
const markW = iconMedium

// treeIndent is the indent of each level of a tree or a list of folders.
const treeIndent = spaceXL

// Corner radii beside the theme's Radius, which controls and rows take:
// a small label's, as a ref's, and a panel's that holds controls.
const (
	// radiusControl is the theme's Radius, which mygo's controls take,
	// for controls of the app's own beside them.
	radiusControl = 6
	radiusSmall   = 4
	radiusLarge   = 10
	// radiusPanel rounds a dialog that holds panels, a step over theirs.
	radiusPanel = 14
)

// hairline is the color of a line between rows of one box, or panes of
// one dialog: fainter than the theme's Border, which outlines controls.
func hairline() s.Color { return s.Palette.Text.Alpha(0.08) }

// Dialog widths. A dialog whose content sets its size, a chart or a
// table, gives its own.
const (
	dialogNarrow = 460
	dialogMedium = 540
	dialogWide   = 640
)

// The least widths of the panes a split shares a view between, which the
// first pane gives way to as the window narrows: a list beside what it
// shows of the row chosen, a commit beside its patch, and that patch.
const (
	leastListW  = 240
	leastInfoW  = 200
	leastPatchW = 300
)

// leastFieldW is the least a text field on a bar narrows to, its
// placeholder still read whole.
const leastFieldW = 160

// The widths of text fields on a bar that do not grow: for a date, for a
// name or a filter, and for a path.
const (
	fieldNarrow = 150
	fieldMedium = 220
	fieldWide   = 260
)

// textAreaH is the height of a text area for a message of a few lines,
// as a tag's.
const textAreaH = 96

// split is ui.Split over a width kept in the app's state, *size, which
// a drag of the divider sets and which the split follows as the state
// changes it.
func (a *App) split(size *float32, first, second func()) *ui.SplitElement {
	return ui.Split(a.sizeOf(size), first, second)
}

// sizeOf is a signal of *size, a pane's size in the app's state: the
// split writing it writes *size, and it follows *size as the state
// changes. A drag does not count as a change of the state (changed),
// which it would at every move: what keeps the layout reads *size.
func (a *App) sizeOf(size *float32) *ui.Signal[float32] {
	sig := ui.NewSignal(*size)
	ui.Watch(sig.Get, func(v, _ float32) { *size = v })
	ui.Watch(live(a, func() float32 { return *size }), func(v, _ float32) { sig.Set(v) })
	return sig
}

// keptSplit is a.split with its first pane given way, as the room
// narrows, down to least, for the second to keep keep: *size stays as
// the user set it, for when there is room again, and a drag sets it.
func (a *App) keptSplit(size *float32, least, keep float32, first, second func()) *ui.SplitElement {
	return a.split(size, first, second).Limits(ui.SplitLimits{FirstMin: least, SecondMin: keep})
}

// dialogBox is the frame inside every dialog; the caller sets its width
// and builds its children. ui.Dialog pads its panel already.
func dialogBox() ui.Element {
	return ui.Column().Style(s.Gap(dialogGap))
}

// darkened is the color of token on the app's light and dark themes,
// mixed toward black by f, for a button's hover and press: palette
// tokens cannot be mixed, as they are colors only as a frame paints.
func darkened(token func(*ui.Theme) s.Color, f float32) s.Color {
	black := s.RGB(0, 0, 0)
	return s.LightDark(token(ivoryTheme()).Mix(black, f), token(ui.DarkTheme()).Mix(black, f))
}

// dangerButton is the button of an action that deletes or throws work
// away, in the theme's Danger color, so that it looks unlike one that
// makes something. Disabled, it is a plain button disabled. disabled is
// a bool, or a function or signal of one.
func dangerButton[V ui.BoolValue](label string, disabled V) ui.Element {
	danger := func(t *ui.Theme) s.Color { return t.Danger }
	bg := s.Palette.Danger
	return ui.Button(label).Disabled(disabled).Style(
		s.Background(bg), s.TextColor(s.Palette.AccentText), s.BorderWidth(1), s.BorderColor(bg),
		s.Hover(s.Background(darkened(danger, 0.12)), s.BorderColor(darkened(danger, 0.12))),
		s.Pressed(s.Background(darkened(danger, 0.24)), s.BorderColor(darkened(danger, 0.24))),
		// Disabled, it is a plain button: the state's look over this one.
		s.Disabled(s.Background(s.Palette.Surface), s.TextColor(s.Palette.Text), s.BorderColor(s.Palette.Border)),
	)
}

// leastNamedW is the least a control whose label holds a name narrows
// to where its row has no room for it whole, wide enough to click. Each
// such control is wider whole, a menu button of a name of one letter
// included, so a row with room is laid out as it would be without.
const leastNamedW = 48

// leastBesideNamedW is the least a text that wraps keeps beside controls
// that give way: without it they would leave it its longest word, and
// it would grow a line for each few letters, out of its dialog.
const leastBesideNamedW = 120

// nameButton is ui.Button for a label holding a name the user or a
// remote chose, in a row of a dialog or a bar whose width is set: where
// the row has room it is ui.Button, and where it has not it gives way
// with the other controls that do, each in proportion to its width and
// down to leastNamedW, its label cut in the middle. Its accessible name
// stays whole, and the dialog's text says the name in full. label is a
// string, or a function or signal of one.
func nameButton[V ui.StringValue](label V) ui.Element {
	return namedLabel(ui.Button(""), label)
}

// primaryNameButton is nameButton for ui.PrimaryButton.
func primaryNameButton[V ui.StringValue](label V) ui.Element {
	return namedLabel(ui.PrimaryButton(""), label)
}

// namedLabel gives b, a button made with no label, label as ui.Button
// does, cut in the middle where b gives way.
func namedLabel[V ui.StringValue](b ui.Element, label V) ui.Element {
	b.Label(label).Children(func() { ui.Text(label).Style(s.SingleLine(true)).TruncateMiddle() })
	return givesWay(b)
}

// givesWay lets a control whose label holds a name, and that cuts its
// label where it narrows, as a menu button does, narrow where its row
// has no room: in proportion to its width, as its siblings that also
// give way, and down to leastNamedW.
func givesWay(e ui.Element) ui.Element { return e.Style(s.Shrink(1), s.MinWidth(leastNamedW)) }

// loading fills the space with a spinner, above what is being read when
// it can take long enough to wonder.
func loading(what string) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(spaceM)).Children(func() {
		sp := ui.Spinner().Label(locales.CommonLoading())
		if what != "" {
			sp.Label(what)
			ui.Text(what).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
		}
	})
}

// emptyState fills the space with why there is nothing to show. msg is
// a string, or a function or signal of one.
func emptyState[V ui.StringValue](msg V) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Text(msg).Style(s.TextColor(s.Palette.TextMuted)).Selectable()
	})
}

// emptyPane fills the space of a pane with nothing chosen to show.
func emptyPane() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill))
}

// errorMessage shows what went wrong where the content would be. msg is
// a string, or a function or signal of one.
func errorMessage[V ui.StringValue](msg V) {
	ui.Text(msg).Style(s.TextColor(s.Palette.Danger), s.Padding(spaceL)).Selectable()
}

// clickable makes a text act when clicked, as a link does: the pointer
// and an underline under it while hovered say so, and it takes the focus
// for Enter and Space. The underline sits below the descenders, so the
// line that skips their ink runs whole.
func clickable(e ui.Element) ui.Element {
	return e.Focusable().Role(ui.RoleButton).Style(s.Cursor(s.CursorPointer),
		s.Hover(s.Underline(true), s.UnderlineOffset(3)))
}

// infoButton is a small icon, in color, that opens more to say in a
// popover: what would crowd a row as a line of text, as git's reason a
// signature could not be checked.
func infoButton(label, text string, color s.Color) {
	open := ui.NewSignal(false)
	b := ui.ButtonBase().Label(label).Tooltip(label).Style(s.Radius(radiusControl), s.Padding(space2XS),
		s.Hover(s.Background(s.Palette.SurfaceHover)))
	b.Children(func() { ui.Icon(glyphs().info).Style(s.FontSize(iconMedium), s.TextColor(color)) })
	b.OnClick(func() { open.Set(!open.Peek()) })
	ui.Popover(b, open, func(ui.Element) {
		ui.Text(text).Style(s.FontSize(textSmall), s.MaxWidth(320)).Selectable()
	})
}

// dismissButton is the x that closes a dialog without buttons of its
// own, named label for assistive technology: in a disc, as a sheet's on
// the system, so that it is found at a corner with nothing beside it.
func dismissButton(label string) ui.Element {
	b := ui.ButtonBase().Label(label).Tooltip(label).Style(s.Width(controlHeight-spaceXS), s.Height(controlHeight-spaceXS),
		s.Radius(controlHeight), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
		s.Background(s.Palette.Text.Alpha(0.07)),
		s.Hover(s.Background(s.Palette.Text.Alpha(0.12))),
		s.Pressed(s.Background(s.Palette.Text.Alpha(0.18))))
	b.Children(func() {
		ui.Icon(glyphs().xThick).Style(s.FontSize(iconSmall), s.TextColor(s.Palette.TextMuted))
	})
	return b
}

// closeButton is the x that closes a tab or a pane, named label for
// assistive technology: without a face until hovered, so that it does not
// box in what it sits on.
func closeButton(label string) ui.Element {
	// A wash of the text's color shows on whatever it sits on: a tab
	// hovered or chosen, or a pane's header.
	b := ui.ButtonBase().Label(label).Tooltip(label).Style(s.Radius(radiusSmall), s.Padding(spaceXS),
		s.Hover(s.Background(s.Palette.Text.Alpha(0.12))))
	b.Children(func() {
		ui.Icon(glyphs().xThick).Style(s.FontSize(iconSmall), s.TextColor(s.Palette.TextMuted))
	})
	return b
}
