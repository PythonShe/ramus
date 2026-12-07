package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/session"
	"ramus/locales"
)

// viewSwitchW is the width of each half of the view switch: fixed, so a
// count of changes growing a digit moves nothing after it in the bar.
// It holds "Changes" and a count of four digits; more is cut.
const viewSwitchW = 108

// segmentPadX is the padding at each side of a segment of mygo's
// ToggleGroup, inside which the switch's halves set their width: a
// toggle the app styles keeps its own look rather than a segment's.
const segmentPadX = 12

// viewSwitch is the bar's switch between the two pages used all day,
// Changes and History, so that the sidebar can stay hidden. Neither half
// is down while another page shows: one click goes back. They are
// toggles, not a radio group, as a radio group has always one chosen.
func (a *App) viewSwitch(t *tab) {
	views := []struct {
		sel, name, action, id string
		label                 func() string
		count                 func() int
	}{
		{sideChanges, locales.RepoSectionChanges(), locales.KeysShowChanges(), "show-changes",
			func() string { return changesLabel(t.s.State) }, func() int { return changedFiles(t.s.State) }},
		{"history", locales.RepoSectionHistory(), locales.KeysShowHistory(), "show-history",
			locales.RepoSectionHistory, func() int { return 0 }},
	}
	ui.ToggleGroup(func() {
		for _, v := range views {
			on := ui.NewSignal(t.sel == v.sel)
			ui.Watch(a.when(func() bool { return t.sel == v.sel }), func(down, _ bool) { on.Set(down) })
			tip := a.text(func() string {
				if ks := a.keys().byID[v.id]; len(ks) > 0 {
					return locales.TabsViewTooltip(v.action, ks[0].label())
				}
				return v.action
			})
			b := ui.Toggle(on, "").Label(a.text(v.label)).Tooltip(tip)
			b.Children(func() {
				ui.Row().Style(s.Width(viewSwitchW-2*segmentPadX), s.NoShrink(true), s.Gap(spaceS), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(v.name).Style(s.SingleLine(true), s.NoShrink(true))
					count := live(a, v.count)
					ui.Show(func() bool { return count() > 0 }, func() {
						ui.Text(func() string { return locales.TabsChangesCount(count()) }).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Shrink(1))
					})
				})
			})
			b.OnChange(func() {
				// A click on the half already down leaves it down.
				on.Set(true)
				t.sel = v.sel
				a.changed()
			})
		}
	}).Label(locales.TabsViews()).Style(s.NoShrink(true))
}

// changedFiles is how many files the working tree has changed: the
// entries of the status, and what the folders it lists whole hold past
// the entry each is.
func changedFiles(st session.State) int {
	if st.Status == nil {
		return 0
	}
	n := st.Status.Len()
	if st.Folders != nil {
		n += st.Folders.Extra
	}
	return n
}
