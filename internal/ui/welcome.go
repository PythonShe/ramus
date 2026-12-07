package ui

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/library"
	"ramus/locales"
)

// welcomeIconSize is the side of the app's icon above its name.
const welcomeIconSize = 64

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
type welcomeState struct {
	query  string
	list   ui.ListState
	chosen int
}

// welcomeView is the window with no repository open: open, clone, and
// the known repositories, searchable.
func (a *App) welcomeView() {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		// The app's button where the tab bar has it once a repository is
		// open.
		ui.Row().Style(s.Width(s.Fill), s.Padding(spaceXS, insetX), s.Align(s.Center)).Children(func() {
			ui.Spacer()
			a.appButton()
		})
		a.welcomeBody()
	})
}

func (a *App) welcomeBody() {
	c := ui.Current()
	th := c.Theme()
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(s.Width(560), s.Gap(spaceXL)).Children(func() {
			icon := a.Icon
			if th.Dark && a.IconDark != nil {
				icon = a.IconDark
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if icon != nil {
				ui.Image(icon).Style(s.Width(welcomeIconSize), s.Height(welcomeIconSize)).Role(ui.RoleNone)
			}
			ui.Text(locales.AboutName()).Style(s.FontSize(textDisplay), s.FontWeight(s.Bold))
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.PrimaryButton(locales.WelcomeOpen()).OnClick(func() {
					a.pickAndOpen()
				})
				// TODO(mygo 1.0): this handler changes a.clone.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.WelcomeClone()).OnClick(func() {
					a.clone.open = true
				})
				ui.Button(locales.WelcomeNew()).OnClick(func() {
					a.initAndOpen()
				})
			})
			// The messages of the error bar a repository has, in its look.
			note := func(n noteLine) {
				a.noteRow(n).Style(s.Radius(th.Radius))
			}
			for i, n := range a.windowNotes {
				// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
				c.Key(windowKey(i))
				note(noteLine{text: oneLine(n), full: n, color: s.Palette.Danger, dismiss: func() { a.dropWindowNote(n) }})
			}
			if a.notice != "" && a.noticeBy.tab == nil && !slices.Contains(a.windowNotes, a.notice) {
				c.Key("notice")
				note(noteLine{text: oneLine(a.notice), full: a.notice, color: s.Palette.Danger, dismiss: a.dropNotice})
			}
			if a.gitWarning != "" {
				c.Key("git")
				note(noteLine{text: a.gitWarning, full: a.gitWarning, color: s.Palette.Warning, glyph: glyphs().warning, dismiss: func() { a.gitWarning = "" }})
			}
			repos := a.known()
			if a.Library == nil || (len(repos) == 0 && a.welcome.query == "") {
				return
			}
			w := &a.welcome
			// Typing searches at once, unless a dialog has the keys.
			// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep w.query in a *ui.Signal and pass it
			// TODO(mygo 1.0): Bind is gone: keep the element with .Ref(&el)
			f := ui.SearchField(&w.query).Placeholder(locales.WelcomeFind()).Label(locales.WelcomeFind()).Bind(&a.find.welcome)
			if !a.DialogOpen() {
				f.AutoFocus()
			}
			// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
			if f.Changed() {
				w.chosen = 0
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(repos) == 0 {
				ui.Text(locales.WelcomeNoMatch()).Style(s.TextColor(s.Palette.TextMuted))
				return
			}
			w.chosen = min(max(w.chosen, 0), len(repos)-1)
			// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
			switch {
			case f.Shortcut(0, ui.KeyDown):
				w.chosen = min(w.chosen+1, len(repos)-1)
				w.list.ScrollIntoView(w.chosen)
			case f.Shortcut(0, ui.KeyUp):
				w.chosen = max(w.chosen-1, 0)
				w.list.ScrollIntoView(w.chosen)
			}
			open := ""
			// TODO(mygo 1.0): this handler changes open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			f.OnSubmit(func() {
				open = repos[w.chosen].Path
			})
			w.list.Label = func(i int) string { return locales.WelcomeRepoLabel(repos[i].Name, repos[i].Path) }
			w.list.Selected = &w.chosen
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			// TODO(mygo 1.0): .Rows is not in 1.0: see docs/ui/migration.md
			l := ui.List(&w.list, len(repos)).Rows(func(row ui.ListRow) {
				r := repos[row.Index]
				// TODO(mygo 1.0): RowClicked() is gone: use the collection's OnActivate or a row's OnClick
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Column().Style(s.Padding(rowTallPadY, insetX), s.Width(s.Fill)).Children(func() {
					ui.Text(r.Name).Style(s.SingleLine(true))
					// TODO(mygo 1.0): .TextColor(rowInk(row).Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(r.Path).Style(s.SingleLine(true), s.FontSize(textSmall), s.TextColor(rowInk(row).Muted))
				}).RowClicked() {
					open = r.Path
				}
			}).Label(locales.WelcomeRecent()).Style(s.Height(360))
			// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
			if l.Submitted() && a.welcome.chosen >= 0 && a.welcome.chosen < len(repos) {
				open = repos[a.welcome.chosen].Path
			}
			if open != "" {
				a.Open(open)
			}
		})
	})
}

// known lists the library's repositories matching the search, favourites
// and the most recent first.
func (a *App) known() []library.Repo {
	if a.Library == nil {
		return nil
	}
	if a.welcome.query != "" {
		return a.Library.Search(a.welcome.query)
	}
	fav := a.Library.Favourites()
	out := fav
	for _, r := range a.Library.Recent(a.Settings.WithDefaults().RecentLimit) {
		if !r.Favourite {
			out = append(out, r)
		}
	}
	return out
}
