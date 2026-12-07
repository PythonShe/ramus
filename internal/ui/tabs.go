package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/locales"
)

// barOf is what the bar over a repository is made of: the tab shown, by
// id, 0 none, and whether its repository is open.
type barOf struct {
	id    int
	ready bool
}

// tabBar is the bar over a repository: the sidebar and the way back and
// forward, the switch between Changes and History, the repository shown,
// which opens the picker of the others, its branch and worktrees, what it
// is doing, and the app's button. The repositories open stay open behind
// the one shown, in tabs that the strip under the bar shows while there
// are several (tabsStrip).
func (a *App) tabBar() {
	bar := live(a, func() barOf {
		t := a.current()
		if t == nil {
			return barOf{}
		}
		return barOf{id: t.id, ready: !t.s.State.Opening && t.s.State.Err == nil}
	})
	ui.Row().Style(s.Gap(spaceM), s.Padding(spaceXS, insetX), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
		// What acts on the tab shown is made anew as another shows, or as
		// its repository opens.
		ui.DynamicOn(func() int { return bar().id }, func(id int) {
			if t := a.tabByID(id); t != nil {
				a.navBar(t)
				a.viewSwitch(t)
			}
		})
		a.repoButton()
		ui.DynamicOn(bar, func(k barOf) {
			if t := a.tabByID(k.id); t != nil && k.ready {
				a.branchButton(t)
				// The sync button last: it is the one whose width changes.
				a.worktreeButton(t)
				a.syncButton(t)
			}
		})
		ui.Spacer()
		ui.DynamicOn(bar, func(k barOf) {
			if t := a.tabByID(k.id); t != nil && k.ready {
				a.activity(t)
			}
		})
		a.appButton()
	})
}

func (a *App) indexOf(id int) int {
	for i, t := range a.tabs {
		if t.id == id {
			return i
		}
	}
	return -1
}

// appButton is the app's own: its settings, its updates and About, at
// the end of the bar, named by what it opens.
func (a *App) appButton() {
	label := locales.TabsApp()
	item := func(m *ui.Menu, name, id string) *ui.MenuItem {
		it := m.Item(name)
		if ks := a.keys().byID[id]; len(ks) > 0 {
			it.Shortcut(ks[0].mods, ks[0].key)
		}
		return it
	}
	ui.Toolbar(func() {
		b := ui.Button("").Label(label).Tooltip(label)
		b.Children(func() { ui.Icon(glyphs().gear).Style(s.FontSize(iconLarge)) })
		b.Menu(func(m *ui.Menu) {
			item(m, locales.KeysSettings(), "settings").OnClick(a.on(a.openSettings))
			if a.ShowAbout == nil {
				return
			}
			m.Separator()
			item(m, locales.MenuAbout(), "about").OnClick(a.on(a.ShowAbout))
		})
	}).Label(label)
}
