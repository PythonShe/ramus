package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/session"
	"ramus/locales"
)

// viewSwitchW is the width of each half of the view switch: fixed, so a
// count of changes growing a digit moves nothing after it in the bar.
// It holds "Changes" and a count of four digits; more is cut.
const viewSwitchW = 108

// viewSwitch is the bar's switch between the two pages used all day,
// Changes and History, so that the sidebar can stay hidden. Neither half
// is down while another page shows: one click goes back. They are
// toggles, not a radio group, as a radio group has always one chosen.
func (a *App) viewSwitch(t *tab) {
	st := t.s.State
	km := a.keys()
	views := []struct {
		sel, name, label, action, id string
		count                        int
	}{
		{sideChanges, locales.RepoSectionChanges(), changesLabel(st), locales.KeysShowChanges(), "show-changes", changedFiles(st)},
		{"history", locales.RepoSectionHistory(), locales.RepoSectionHistory(), locales.KeysShowHistory(), "show-history", 0},
	}
	ui.ToggleGroup(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, v := range views {
			on := t.sel == v.sel
			tip := v.action
			if ks := km.byID[v.id]; len(ks) > 0 {
				tip = locales.TabsViewTooltip(v.action, ks[0].label())
			}
			// TODO(mygo 1.0): ui.Toggle takes a signal in 1.0, not a pointer: keep on in a *ui.Signal and pass it
			b := ui.Toggle(&on, "").Label(v.label).Tooltip(tip).Style(style.Width(viewSwitchW), style.NoShrink(true))
			b.Children(func() {
				ui.Row().Style(style.Gap(spaceS), style.Align(style.Center), style.Shrink(1)).Children(func() {
					ui.Text(v.name).Style(style.SingleLine(true), style.NoShrink(true))
					if v.count > 0 {
						ui.Text(locales.TabsChangesCount(v.count)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.Shrink(1))
					}
				})
			})
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if b.Changed() {
				// A click on the half already down leaves it down.
				t.sel = v.sel
			}
		}
	}).Label(locales.TabsViews()).Style(style.NoShrink(true))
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
