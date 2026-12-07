package ui

import (
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/locales"
)

// tabStrip is what the strip of tabs under the bar keeps of its tabs.
type tabStrip struct {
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
	ui.Show(a.when(func() bool { return len(a.tabs) >= 2 }), func() {
		active := field(a, &a.active)
		sc := ui.ScrollView().Style(s.Direction(s.Horizontal), s.Overflow(s.ScrollX), s.Width(s.Fill), s.Background(s.Palette.Surface))
		room := sc.Size()
		sc.Children(func() {
			// mygo's tabs are told their index as they are made, in order:
			// the tabs are made anew as one opens, closes or moves, in the
			// strip, which keeps where it is scrolled.
			ui.DynamicOn(live(a, func() string {
				ids := make([]string, len(a.tabs))
				for i, t := range a.tabs {
					ids[i] = strconv.Itoa(t.id)
				}
				return strings.Join(ids, " ")
			}), func(string) {
				tabs := slices.Clone(a.tabs)
				parts := ui.TabsBase(active)
				parts.List.Label(locales.TabsList()).Style(s.Gap(space2XS), s.Padding(0, insetX, spaceXS, insetX), s.Align(s.Center)).Children(func() {
					for _, t := range tabs {
						a.stripTab(parts.Tab(), t, len(tabs), room)
					}
				})
			})
		})
	})
}

// stripTab makes tb the tab of t, one of n sharing the strip's room.
func (a *App) stripTab(tb ui.Element, t *tab, n int, room ui.Reader[ui.Size]) {
	st := &a.strip
	on := a.when(func() bool { return a.current() == t })
	hover, over, dragging := ui.NewSignal(false), ui.NewSignal(false), ui.NewSignal(false)
	tb.Drag(tabDrag{t.id}).
		OnHover(func(in bool) { hover.Set(in) }).
		OnDragOver(func(_ tabDrag, in bool) { over.Set(in) }).
		OnDrop(func(d tabDrag, _ ui.Point) {
			a.Move(a.indexOf(d.id), a.indexOf(t.id))
			a.changed()
		}).
		OnDragging(func(on bool) { dragging.Set(on) }).
		OnPointer(func(ev ui.PointerEvent) {
			switch {
			case ev.Kind == ui.PointerPress && ev.Button == 2:
				st.middle = t.id
			case ev.Kind == ui.PointerRelease && st.middle == t.id:
				st.middle = 0
				if b := tb.LayoutBounds(); ev.X >= 0 && ev.Y >= 0 && ev.X < b.W && ev.Y < b.H {
					a.closeTab(a.indexOf(t.id))
					a.changed()
				}
			case ev.Kind == ui.PointerCancel && st.middle == t.id:
				st.middle = 0
			}
		})
	tb.Style(s.Width(func() float32 { return tabWidth(room.Get().Width, n) }), s.MinHeight(controlHeight), s.Padding(0, spaceXS),
		s.Radius(radiusControl), s.Gap(spaceXS), s.Align(s.Center),
		s.Hover(s.Background(s.Palette.SurfaceHover)),
		s.When(on, s.Background(s.Palette.SurfacePressed), s.Hover(s.Background(s.Palette.SurfacePressed))),
		s.When(over, s.BorderWidth(1), s.BorderColor(s.Palette.Accent)),
		ui.LiveOpacity(func() float32 {
			if dragging.Get() {
				return 0.5
			}
			return 1
		}))
	ui.Watch(on, func(now, _ bool) {
		if now && st.shown != t.id {
			st.shown = t.id
			tb.ScrollIntoView(ui.ScrollIntoViewOptions{})
		}
	})
	name := a.text(func() string { return a.paletteTitle(t) })
	type mark struct{ state, write string }
	state := live(a, func() mark {
		state, write := tabState(t)
		return mark{state, write}
	})
	tb.Label(func() string {
		m := state()
		return locales.TabsTab(m.state, name(), m.write)
	}).Tooltip(t.s.Path)
	tb.ContextMenu(func(m *ui.Menu) {
		if a.NewWindow != nil {
			m.Item(locales.TabsMoveToNewWindow()).Disabled(busyWrite(t) != nil).OnClick(a.on(func() {
				if i := a.indexOf(t.id); i >= 0 {
					a.moveToNewWindow(i)
				}
			}))
		}
		a.editorMenu(m, t)
		m.Separator()
		m.Item(locales.TabsCloseTab()).OnClick(a.on(func() { a.closeTab(a.indexOf(t.id)) }))
	})
	tb.Children(func() {
		// The close button first, as Safari has it, in a slot
		// kept empty when it does not show, and another as
		// wide after the name, which stays centred.
		ui.Row().Style(s.Width(tabCloseW), s.NoShrink(true)).Children(func() {
			ui.Show(func() bool { return on() || hover.Get() }, func() {
				closeButton(locales.TabsClose(ui.Untrack(name))).Style(s.NoShrink(true)).OnClick(a.on(func() {
					a.closeTab(a.indexOf(t.id))
				}))
			})
		})
		ui.Spacer()
		ui.Text(name).Style(s.SingleLine(true), s.Shrink(1), s.When(func() bool { return !on() }, s.TextColor(s.Palette.TextMuted))).TruncateMiddle()
		ui.DynamicOn(state, func(m mark) { tabMark(m.state, m.write, s.Palette.TextMuted) })
		ui.Spacer()
		ui.Box().Style(s.Width(tabCloseW), s.NoShrink(true))
	})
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
// while it runs, a dot in col while there are changes. col is a color, or
// a function or signal of one.
func tabMark[C s.ColorValue](state, write string, col C) {
	switch state {
	case "running":
		ui.Spinner().Style(s.FontSize(textSmall), s.NoShrink(true)).Label(write)
	case "changed":
		ui.Icon(glyphs().dot).Style(s.FontSize(iconMedium), s.TextColor(col), s.NoShrink(true))
	}
}
