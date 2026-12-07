package ui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/library"
	"ramus/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type managerState struct {
	open      bool
	query     string
	list      ui.ListState
	chosen    int
	groupName string
	// repos is what the list shows, read when the query changes, since
	// the library is behind a lock and its search sorts.
	repos []library.Repo
	shown string
	dirty bool
}

func (a *App) openManager() {
	m := &a.manager
	m.open, m.dirty = true, true
}

// managerView lists every known repository, searchable, with favourites
// and groups.
func (a *App) managerView() {
	m := &a.manager
	if !m.open || a.Library == nil {
		return
	}

	if m.dirty || m.shown != m.query {
		m.repos, m.shown, m.dirty = a.Library.Search(m.query), m.query, false
		// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
		m.list = ui.ListState{}
		m.chosen = -1
	}
	repos := m.repos
	var act func()
	a.modal(&m.open, func() {
		dialogBox().Style(style.Width(dialogWide), style.Height(560)).Children(func() {
			ui.Text(locales.ManagerTitle()).Style(style.FontWeight(style.Bold))
			// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep m.query in a *ui.Signal and pass it
			ui.SearchField(&m.query).Placeholder(locales.ManagerSearchPlaceholder()).Label(locales.ManagerSearchLabel()).AutoFocus()
			m.list.Selected = &m.chosen
			m.list.Key = func(i int) any { return repos[i].Path }
			m.list.Label = func(i int) string { return repos[i].Name }
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			l := ui.List(&m.list, len(repos), func(i int) {
				r := repos[i]
				ui.Row().Style(style.Padding(rowTallPadY, insetX), style.Gap(spaceM), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
					star := glyphs().star
					if r.Favourite {
						star = glyphs().starFill
					}
					// TODO(mygo 1.0): this handler changes act, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					iconButton(star, favLabel(r)).Style(style.Padding(0, spaceXS)).OnClick(func() {
						path, on := r.Path, !r.Favourite
						act = func() { a.libraryWrite(func(l *library.Library) error { return l.SetFavourite(path, on) }) }
					})
					// TODO(mygo 1.0): RowClicked() is gone: use the collection's OnActivate or a row's OnClick
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if ui.Column().Style(style.Grow(1)).Children(func() {
						ui.Text(r.Name).Style(style.SingleLine(true))
						ui.Text(r.Path).Style(style.SingleLine(true), style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
					}).ContextMenu(func(menu *ui.Menu) {
						if menu.Item(locales.ManagerOpen()).Chosen() {
							p := r.Path
							act = func() { a.Open(p); m.open = false }
						}
						if a.Settings.FetchEvery() > 0 && menu.Item(locales.ManagerFetchInBackground()).Checked(!r.NoFetch).Chosen() {
							p, off := r.Path, !r.NoFetch
							act = func() { a.setFetchOff(p, off) }
						}
						menu.Separator()
						if menu.Item(locales.ManagerForget()).Chosen() {
							p := r.Path
							act = func() { a.libraryWrite(func(l *library.Library) error { return l.Forget(p) }) }
						}
					}).RowClicked() {
						p := r.Path
						act = func() { a.Open(p); m.open = false }
					}
				})
			}).Label(locales.ManagerKnown()).Style(style.Grow(1))
			// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
			if l.Submitted() && m.chosen >= 0 && m.chosen < len(repos) {
				p := repos[m.chosen].Path
				act = func() { a.Open(p); m.open = false }
			}
			a.groupsPanel(&act)
		})
	})
	if act != nil {
		act()
	}
}

func favLabel(r library.Repo) string {
	if r.Favourite {
		return locales.ManagerUnmarkFavourite(r.Name)
	}
	return locales.ManagerMarkFavourite(r.Name)
}

func (a *App) groupsPanel(act *func()) {
	m := &a.manager

	groups := a.Library.Groups()
	ui.Column().Style(style.Gap(spaceM)).Children(func() {
		ui.Text(locales.ManagerGroups()).Style(style.FontWeight(style.Bold))
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for _, g := range groups {
			ui.Row().Style(style.Gap(spaceM), style.Align(style.Center)).Children(func() {
				ui.Text(locales.ManagerGroupCount(g.Name, len(g.Paths))).Style(style.Grow(1), style.MinWidth(leastBesideNamedW))
				// TODO(mygo 1.0): this handler changes *act, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				nameButton(locales.ManagerOpenGroup(g.Name)).OnClick(func() {
					paths := g.Paths
					*act = func() {
						for _, p := range paths {
							a.Open(p)
						}
						m.open = false
					}
				})
				nameButton(locales.ManagerDeleteGroup(g.Name)).OnClick(func() {
					name := g.Name
					*act = func() { a.libraryWrite(func(l *library.Library) error { return l.SetGroup(name, nil) }) }
				})
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(a.tabs) == 0 {
			if len(groups) == 0 {
				ui.Text(locales.ManagerNoGroups()).Style(style.TextColor(style.Palette.TextMuted))
			}
			return
		}
		ui.Row().Style(style.Gap(spaceM)).Children(func() {
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep m.groupName in a *ui.Signal and pass it
			ui.TextInput(&m.groupName).Placeholder(locales.ManagerGroupName()).Label(locales.ManagerGroupName()).Style(style.Grow(1))
			ui.Button(locales.ManagerSaveGroup()).Disabled(strings.TrimSpace(m.groupName) == "").OnClick(func() {
				name := m.groupName
				var paths []string
				for _, t := range a.tabs {
					paths = append(paths, t.s.Path)
				}
				*act = func() {
					m.groupName = ""
					a.libraryWrite(func(l *library.Library) error { return l.SetGroup(name, paths) })
				}
			})
		})
	})
}

// libraryWrite changes the library off the main thread (it saves a
// file), then shows the result.
func (a *App) libraryWrite(fn func(*library.Library) error) {
	lib, update := a.Library, a.Update
	a.goWrite(func() func() {
		err := fn(lib)
		return func() {
			update(func() {
				a.manager.dirty = true
				if err != nil {
					a.notice = errText(err)
				}
			})
		}
	})
}
