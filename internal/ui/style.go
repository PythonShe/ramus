package ui

import (
	"github.com/egoist/mygo/style"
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
	radiusSmall = 4
	radiusLarge = 10
	// radiusPanel rounds a dialog that holds panels, a step over theirs.
	radiusPanel = 14
)

// hairline is the color of a line between rows of one box, or panes of
// one dialog: fainter than the theme's Border, which outlines controls.
func hairline(th *ui.Theme) style.Color { return th.Text.Alpha(0.08) }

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

// fitPane is the width the first pane of a split takes of room, the
// split's width as last laid out: size, as the user set it, cut for the
// second pane to keep keep, but never under least. Before the split was
// laid out, room is 0 and size is taken as it is.
func fitPane(size, room, least, keep float32) float32 {
	if room <= 0 {
		return size
	}
	// The divider between them is a point wide.
	return max(least, min(size, room-1-keep))
}

// keptSplit is ui.Split with its first pane given way, as the room
// narrows, for the second to keep keep: *size stays as the user set it,
// for when there is room again, and a drag sets it. *room keeps the
// split's width as last laid out.
func keptSplit(size, room *float32, least, keep float32, first, second func()) ui.Element {
	c := ui.Current()
	v := fitPane(*size, *room, least, keep)
	// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep v in a *ui.Signal and pass it
	sp := ui.Split(&v, first, second)
	// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
	if sp.Changed() {
		*size = v
	}
	if w := sp.LayoutBounds().W; w != *room {
		// The panes take the new room in the next frame.
		*room = w
		// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
		c.AnimationFrame()
	}
	return sp
}

// dialogBox is the frame inside every dialog; the caller sets its width
// and builds its children. ui.Modal pads its panel already.
func dialogBox() ui.Element {
	return ui.Column().Style(style.Gap(dialogGap))
}

// dangerButton is the button of an action that deletes or throws work
// away, in the theme's Danger color, so that it looks unlike one that
// makes something. Disabled, it is a plain button disabled.
func dangerButton(label string, disabled bool) ui.Element {
	b := ui.Button(label).Disabled(disabled)
	bg := style.Palette.Danger
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case disabled:
		return b
	case b.Pressed():
		bg = bg.Mix(style.RGBA(0, 0, 0, 1), 0.24)
	case b.Hovered():
		bg = bg.Mix(style.RGBA(0, 0, 0, 1), 0.12)
	}
	// TODO(mygo 1.0): .Border is an attribute now: put s.Border(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	return b.Background(bg).TextColor(style.Palette.AccentText).Border(1, bg)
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
// stays whole, and the dialog's text says the name in full.
func nameButton(label string) ui.Element {
	return namedLabel(ui.Button(""), label)
}

// primaryNameButton is nameButton for ui.PrimaryButton.
func primaryNameButton(label string) ui.Element {
	return namedLabel(ui.PrimaryButton(""), label)
}

// namedLabel gives b, a button built with no label, label as ui.Button
// does, cut in the middle where b gives way.
func namedLabel(b ui.Element, label string) ui.Element {
	b.Children(func() { ui.Text(label).Style(style.SingleLine(true)).TruncateMiddle() })
	return givesWay(b)
}

// givesWay lets a control whose label holds a name, and that cuts its
// label where it narrows, as a menu button does, narrow where its row
// has no room: in proportion to its width, as its siblings that also
// give way, and down to leastNamedW.
func givesWay(e ui.Element) ui.Element { return e.Shrink(1).MinWidth(leastNamedW) }

// loading fills the space with a spinner, above what is being read when
// it can take long enough to wonder.
func loading(what string) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(spaceM)).Children(func() {
		s := ui.Spinner().Label(locales.CommonLoading())
		if what != "" {
			s.Label(what)
			ui.Text(what).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
		}
	})
}

// emptyState fills the space with why there is nothing to show.
func emptyState(msg string) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		ui.Text(msg).Style(style.TextColor(style.Palette.TextMuted)).Selectable()
	})
}

// emptyPane fills the space of a pane with nothing chosen to show.
func emptyPane() {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill))
}

// errorMessage shows what went wrong where the content would be.
func errorMessage(msg string) {
	ui.Text(msg).Style(style.TextColor(style.Palette.Danger), style.Padding(spaceL)).Selectable()
}

// clickable makes a text act when clicked, as a link does: the pointer
// and an underline under it while hovered say so, and it takes the focus
// for Enter and Space. The underline sits below the descenders, so the
// line that skips their ink runs whole.
func clickable(e ui.Element) ui.Element {
	e = e.Cursor(style.CursorPointer).Focusable().Role(ui.RoleButton)
	if e.Hovered() {
		e = e.Underline().UnderlineOffset(3)
	}
	return e
}

// infoButton is a small icon, in color, that opens more to say in a
// popover: what would crowd a row as a line of text, as git's reason a
// signature could not be checked. *open keeps the popover open.
func infoButton(open *bool, label, text string, color style.Color) {
	c := ui.Current()
	th := c.Theme()
	b := ui.ButtonBase().Label(label).Tooltip(label).Style(style.Radius(th.Radius), style.Padding(space2XS))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(style.Palette.SurfaceHover)
	}
	b.Children(func() { ui.Icon(glyphs().info).Style(style.FontSize(iconMedium), style.TextColor(color)) })
	// TODO(mygo 1.0): this handler changes *open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	b.OnClick(func() {
		*open = !*open
	})
	ui.Popover(b, open, func() {
		ui.Text(text).Style(style.FontSize(textSmall), style.MaxWidth(320)).Selectable()
	})
}

// dismissButton is the x that closes a dialog without buttons of its
// own, named label for assistive technology: in a disc, as a sheet's on
// the system, so that it is found at a corner with nothing beside it.
func dismissButton(label string) ui.Element {
	b := ui.ButtonBase().Label(label).Tooltip(label).Size(controlHeight-spaceXS, controlHeight-spaceXS).Style(style.Radius(controlHeight), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
	wash := float32(0.07)
	// TODO(mygo 1.0): Pressed() is gone: style the press with s.Pressed(…), or use .OnPointer
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	switch {
	case b.Pressed():
		wash = 0.18
	case b.Hovered():
		wash = 0.12
	}
	// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
	b.Background(style.Palette.Text.Alpha(wash))
	b.Children(func() {
		ui.Icon(glyphs().xThick).Style(style.FontSize(iconSmall), style.TextColor(style.Palette.TextMuted))
	})
	return b
}

// closeButton is the x that closes a tab or a pane, named label for
// assistive technology: without a face until hovered, so that it does not
// box in what it sits on.
func closeButton(label string) ui.Element {
	b := ui.ButtonBase().Label(label).Tooltip(label).Style(style.Radius(radiusSmall), style.Padding(spaceXS))
	// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
	if b.Hovered() {
		// A wash of the text's color shows on whatever it sits on: a tab
		// hovered or chosen, or a pane's header.
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		b.Background(style.Palette.Text.Alpha(0.12))
	}
	b.Children(func() {
		ui.Icon(glyphs().xThick).Style(style.FontSize(iconSmall), style.TextColor(style.Palette.TextMuted))
	})
	return b
}
