package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/library"
	"ramus/locales"
)

type managerState struct {
	open      bool
	query     string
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

// managerRow is a repository as the list of them shows it.
type managerRow struct {
	name, path         string
	favourite, noFetch bool
}

// managerView lists every known repository, searchable, with favourites
// and groups.
func (a *App) managerView() {
	m := &a.manager
	if a.Library == nil {
		return
	}
	a.keep(func() {
		if m.open && (m.dirty || m.shown != m.query) {
			m.repos, m.shown, m.dirty = a.Library.Search(m.query), m.query, false
			m.chosen = -1
		}
	})
	a.modal(&m.open, func(ui.Element) {
		openRepo := func(path string) {
			a.Open(path)
			m.open = false
			a.changed()
		}
		rows := live(a, func() []managerRow {
			out := make([]managerRow, len(m.repos))
			for i, r := range m.repos {
				out[i] = managerRow{r.Name, r.Path, r.Favourite, r.NoFetch}
			}
			return out
		})
		dialogBox().Style(s.Width(dialogWide), s.Height(560)).Children(func() {
			ui.Text(locales.ManagerTitle()).Style(s.FontWeight(s.Bold))
			ui.SearchField(field(a, &m.query)).Placeholder(locales.ManagerSearchPlaceholder()).Label(locales.ManagerSearchLabel()).AutoFocus()
			sel := chosenKey(a, &m.chosen, func() []string {
				keys := make([]string, len(m.repos))
				for i, r := range m.repos {
					keys[i] = r.Path
				}
				return keys
			})
			ui.List(rows, func(r managerRow) string { return r.path }, func(r managerRow, _ ui.ListRow) {
				ui.Row().Style(s.Padding(rowTallPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					star := glyphs().star
					if r.favourite {
						star = glyphs().starFill
					}
					iconButton(star, favLabel(r.name, r.favourite)).Style(s.Padding(0, spaceXS)).OnClick(a.on(func() {
						path, on := r.path, !r.favourite
						a.libraryWrite(func(l *library.Library) error { return l.SetFavourite(path, on) })
					}))
					ui.Column().Style(s.Grow(1)).Children(func() {
						ui.Text(r.name).Style(s.SingleLine(true))
						ui.Text(r.path).Style(s.SingleLine(true), s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
					}).ContextMenu(func(menu *ui.Menu) {
						menu.Item(locales.ManagerOpen()).OnClick(func() { openRepo(r.path) })
						if a.Settings.FetchEvery() > 0 {
							p, off := r.path, !r.noFetch
							menu.Item(locales.ManagerFetchInBackground()).Checked(!r.noFetch).OnClick(a.on(func() { a.setFetchOff(p, off) }))
						}
						menu.Separator()
						menu.Item(locales.ManagerForget()).OnClick(a.on(func() {
							p := r.path
							a.libraryWrite(func(l *library.Library) error { return l.Forget(p) })
						}))
					}).OnClick(func() { openRepo(r.path) })
				})
			}).Select(sel).
				RowLabel(func(r managerRow) string { return r.name }).
				OnActivate(func(r managerRow) { openRepo(r.path) }).
				Label(locales.ManagerKnown()).Style(s.Grow(1))
			a.groupsPanel()
		})
	})
}

func favLabel(name string, favourite bool) string {
	if favourite {
		return locales.ManagerUnmarkFavourite(name)
	}
	return locales.ManagerMarkFavourite(name)
}

func (a *App) groupsPanel() {
	m := &a.manager
	groups := live(a, a.Library.Groups)
	ui.Column().Style(s.Gap(spaceM)).Children(func() {
		ui.Text(locales.ManagerGroups()).Style(s.FontWeight(s.Bold))
		ui.For(groups, func(g library.Group) string { return g.Name }, func(g library.Group) {
			ui.Row().Style(s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				ui.Text(locales.ManagerGroupCount(g.Name, len(g.Paths))).Style(s.Grow(1), s.MinWidth(leastBesideNamedW))
				nameButton(locales.ManagerOpenGroup(g.Name)).OnClick(a.on(func() {
					for _, p := range g.Paths {
						a.Open(p)
					}
					m.open = false
				}))
				nameButton(locales.ManagerDeleteGroup(g.Name)).OnClick(a.on(func() {
					name := g.Name
					a.libraryWrite(func(l *library.Library) error { return l.SetGroup(name, nil) })
				}))
			})
		})
		ui.Show(a.when(func() bool { return len(a.tabs) == 0 }), func() {
			ui.Show(func() bool { return len(groups()) == 0 }, func() {
				ui.Text(locales.ManagerNoGroups()).Style(s.TextColor(s.Palette.TextMuted))
			})
		}, func() {
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.TextInput(field(a, &m.groupName)).Placeholder(locales.ManagerGroupName()).Label(locales.ManagerGroupName()).Style(s.Grow(1))
				ui.Button(locales.ManagerSaveGroup()).Disabled(a.when(func() bool { return strings.TrimSpace(m.groupName) == "" })).OnClick(a.on(func() {
					name := m.groupName
					var paths []string
					for _, t := range a.tabs {
						paths = append(paths, t.s.Path)
					}
					m.groupName = ""
					a.libraryWrite(func(l *library.Library) error { return l.SetGroup(name, paths) })
				}))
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
				if err != nil {
					a.notice = errText(err)
				}
				// A write that failed may still have changed the library
				// read in memory.
				a.libraryWritten()
			})
		}
	})
}

// libraryWritten has this window and the others show the library as this
// window just changed it.
func (a *App) libraryWritten() {
	a.manager.dirty = true
	if a.LibraryWritten != nil {
		a.LibraryWritten()
	}
}

// LibraryChanged tells the app that another window changed the library:
// what shows it reads it again. Call it on the main thread, in the
// window's Update.
func (a *App) LibraryChanged() {
	a.manager.dirty = true
	a.changed()
}
