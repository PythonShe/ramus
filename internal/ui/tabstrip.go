package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/locales"
)

// tabStrip is what the strip of tabs under the bar keeps from frame to
// frame.
type tabStrip struct {
	// room is the strip's width as last laid out, which its tabs share.
	room float32
	// middle is the tab the middle button pressed, by id, 0 none: it
	// closes once the button lets go over it, as a click would.
	middle int
	// shown is the tab last scrolled into view, by id: the strip follows
	// the tab chosen, by the keys or the palette, but leaves the user to
	// scroll it otherwise.
	shown int
}

// tabDrag is a tab dragged along the strip, by id, to put elsewhere.
type tabDrag struct{ id int }

// A tab's widths: the tabs share the strip's room between these, and
// past their least the strip scrolls. tabCloseW is its close button's,
// which a tab not hovered keeps empty, so its name does not move.
const (
	tabLeastW = 104
	tabMostW  = 220
	tabCloseW = iconSmall + 2*spaceXS
)

// tabWidth is the width of each of n tabs sharing room, less the gaps
// and the strip's insets.
func tabWidth(room float32, n int) float32 {
	if room <= 0 || n == 0 {
		return tabMostW
	}
	w := (room - 2*insetX - float32(n-1)*space2XS) / float32(n)
	return max(tabLeastW, min(tabMostW, w))
}

// tabsStrip shows the repositories open in the window as tabs, under the
// bar, while there is more than one: each named as the palette names it,
// with a dot when its working tree has changes and a spinner while a
// write the user asked for runs there. A click shows it, a drag puts it
// elsewhere, its button or the middle button closes it as Close Tab
// would, asking first when that stops a write.
func (a *App) tabsStrip() {
	c := ui.Current()
	n := len(a.tabs)
	if n < 2 {
		return
	}
	th := c.Theme()
	s := &a.strip
	w := tabWidth(s.room, n)
	from, to, closing, moving := -1, -1, -1, -1
	var act func()
	sc := ui.ScrollView().Style(style.Direction(style.Horizontal), style.Overflow(style.ScrollX), style.Width(style.Fill), style.Background(style.Palette.Surface))
	sc.Children(func() {
		// TODO(mygo 1.0): ui.TabsBase takes a signal in 1.0, not a pointer: keep a.active in a *ui.Signal and pass it
		parts := ui.TabsBase(&a.active)
		parts.List.Label(locales.TabsList()).Gap(space2XS).Padding(0, insetX, spaceXS, insetX).AlignItems(style.Center).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, t := range a.tabs {
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				c.Key(t.id)
				// TODO(mygo 1.0): .Tab() takes no index in 1.0: the first call makes tab 0, the next tab 1, so call it in their order (it was i)
				// TODO(mygo 1.0): .AlignItems is an attribute now: put s.AlignItems(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Gap is an attribute now: put s.Gap(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Radius is an attribute now: put s.Radius(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .MinHeight is an attribute now: put s.MinHeight(…) in the element's Style, given a signal or a function of the state
				// TODO(mygo 1.0): .Width is an attribute now: put s.Width(…) in the element's Style, given a signal or a function of the state
				tb := parts.Tab().Drag(tabDrag{t.id}).Width(w).MinHeight(controlHeight).Padding(0, spaceXS).Radius(th.Radius).Gap(spaceXS).AlignItems(style.Center)
				on, hover := i == a.active, tb.Hovered()
				switch {
				case on:
					tb.Background(style.Palette.SurfacePressed)
				case hover:
					tb.Background(style.Palette.SurfaceHover)
				}
				// TODO(mygo 1.0): ui.DragOver is gone: use el.OnDragOver(func(v T, over bool) { … })
				if _, over := ui.DragOver[tabDrag](tb); over {
					tb.Border(1, style.Palette.Accent)
				}
				// TODO(mygo 1.0): ui.Drop is gone: use el.OnDrop(func(v T, at ui.Point) { … })
				if d, ok := ui.Drop[tabDrag](tb); ok {
					from, to = a.indexOf(d.id), i
				}
				if tb.Dragging() {
					tb.Style(ui.LiveOpacity(0.5))
				}
				if b, ok := tb.PressedButton(); ok && b == 2 {
					s.middle = t.id
				} else if s.middle == t.id {
					s.middle = 0
					if hover {
						closing = i
					}
				}
				if on && s.shown != t.id {
					s.shown = t.id
					tb.ScrollIntoView()
				}
				name := a.paletteTitle(t)
				state, write := tabState(t)
				tb.Label(locales.TabsTab(state, name, write)).Tooltip(t.s.Path)
				tb.ContextMenu(func(m *ui.Menu) {
					if a.NewWindow != nil && m.Item(locales.TabsMoveToNewWindow()).Disabled(busyWrite(t) != nil).Chosen() {
						moving = i
					}
					a.editorMenu(m, t, &act)
					m.Separator()
					if m.Item(locales.TabsCloseTab()).Chosen() {
						closing = i
					}
				})
				tb.Children(func() {
					// The close button first, as Safari has it, in a slot
					// kept empty when it does not show, and another as
					// wide after the name, which stays centred.
					ui.Row().Style(style.Width(tabCloseW), style.NoShrink(true)).Children(func() {
						// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
						if (on || hover) && closeButton(locales.TabsClose(name)).Style(style.NoShrink(true)).Clicked() {
							closing = i
						}
					})
					ui.Spacer()
					txt := ui.Text(name).Style(style.SingleLine(true), style.Shrink(1)).TruncateMiddle()
					if !on {
						// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
						txt.TextColor(style.Palette.TextMuted)
					}
					tabMark(state, write, style.Palette.TextMuted)
					ui.Spacer()
					ui.Box().Style(style.Width(tabCloseW), style.NoShrink(true))
				})
			}
		})
	})
	if room := sc.LayoutBounds().W; room != s.room {
		// The tabs take their share of the new room in the next frame.
		s.room = room
		// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
		c.AnimationFrame()
	}
	if act != nil {
		act()
	}
	if from >= 0 {
		a.Move(from, to)
	}
	switch {
	case closing >= 0:
		a.closeTab(closing)
	case moving >= 0:
		a.moveToNewWindow(moving)
	}
}

// tabState is what the repository of tab t is doing, as its tab and the
// repository picker show it: "running", with the write's name, while a
// write the user asked for runs; "changed" while its working tree has
// changes; else "".
func tabState(t *tab) (state, write string) {
	if e := busyWrite(t); e != nil {
		return "running", e.Name
	}
	if st := t.s.State.Status; st != nil && st.Len() > 0 {
		return "changed", ""
	}
	return "", ""
}

// tabMark shows state as tabState says it: a spinner named by the write
// while it runs, a dot in col while there are changes.
func tabMark(state, write string, col style.Color) {
	switch state {
	case "running":
		ui.Spinner().Style(style.FontSize(textSmall), style.NoShrink(true)).Label(write)
	case "changed":
		ui.Icon(glyphs().dot).Style(style.FontSize(iconMedium), style.TextColor(col), style.NoShrink(true))
	}
}
