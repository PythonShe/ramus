package ui

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/library"
	"ramus/internal/session"
	"ramus/locales"
)

// welcomeIconSize is the side of the app's icon above its name.
const welcomeIconSize = 64

type welcomeState struct {
	query  string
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

// noteOf is a message the welcome or a tab's error bar shows: of the
// window, its notice, or the warning about git; failed, in a tab, is
// the write that failed, and text and fixes what its diagnosis says, so
// that its row is made anew as they change.
type noteOf struct {
	kind   noteKind
	text   string
	failed *session.LogEntry
	fixes  string
}

type noteKind int

const (
	noteWindow noteKind = iota
	noteNotice
	noteGit
	noteFailed
)

// welcomeRow is a known repository as the welcome lists it.
type welcomeRow struct{ name, path string }

func (a *App) welcomeBody() {
	c := ui.Current()
	w := &a.welcome
	ui.Column().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
		ui.Column().Style(s.Width(560), s.Gap(spaceXL)).Children(func() {
			if a.Icon != nil {
				ui.Image(func() ui.ImageSource {
					if c.Theme().Dark && a.IconDark != nil {
						return a.IconDark
					}
					return a.Icon
				}).Style(s.Width(welcomeIconSize), s.Height(welcomeIconSize)).Role(ui.RoleNone)
			}
			ui.Text(locales.AboutName()).Style(s.FontSize(textDisplay), s.FontWeight(s.Bold))
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.PrimaryButton(locales.WelcomeOpen()).OnClick(a.on(a.pickAndOpen))
				ui.Button(locales.WelcomeClone()).OnClick(a.on(func() {
					a.clone.open = true
				}))
				ui.Button(locales.WelcomeNew()).OnClick(a.on(a.initAndOpen))
			})
			// The messages of the error bar a repository has, in its look.
			notes := live(a, func() []noteOf {
				var out []noteOf
				for _, n := range a.windowNotes {
					out = append(out, noteOf{kind: noteWindow, text: n})
				}
				if a.notice != "" && a.noticeBy.tab == nil && !slices.Contains(a.windowNotes, a.notice) {
					out = append(out, noteOf{kind: noteNotice, text: a.notice})
				}
				if a.gitWarning != "" {
					out = append(out, noteOf{kind: noteGit, text: a.gitWarning})
				}
				return out
			})
			ui.For(notes, noteKey, func(n noteOf) {
				line := noteLine{text: oneLine(n.text), full: n.text, color: s.Palette.Danger}
				switch n.kind {
				case noteWindow:
					line.dismiss = func() { a.dropWindowNote(n.text) }
				case noteNotice:
					line.dismiss = a.dropNotice
				case noteGit:
					line = noteLine{text: n.text, full: n.text, color: s.Palette.Warning, glyph: glyphs().warning, dismiss: func() { a.gitWarning = "" }}
				}
				a.noteRow(line).Style(s.Radius(radiusControl))
			})
			if a.Library == nil {
				return
			}
			repos := ui.NewMemoFunc(live(a, func() []welcomeRow {
				rs := a.known()
				out := make([]welcomeRow, len(rs))
				for i, r := range rs {
					out[i] = welcomeRow{r.Name, r.Path}
				}
				return out
			}), slices.Equal[[]welcomeRow])
			ui.Show(a.when(func() bool { return len(repos.Get()) > 0 || w.query != "" }), func() {
				// One repository is chosen, for Enter, as they change: told
				// as a change once the view is made.
				made := false
				ui.Watch(func() int { return len(repos.Get()) }, func(n, _ int) {
					if c := min(max(w.chosen, 0), n-1); c != w.chosen {
						w.chosen = c
						if made {
							a.changed()
						}
					}
					made = true
				})
				var list *ui.ListElement[welcomeRow, string]
				var listEl ui.Element
				move := func(d int) {
					rs := repos.Peek()
					if len(rs) == 0 {
						return
					}
					w.chosen = min(max(w.chosen+d, 0), len(rs)-1)
					list.ScrollTo(w.chosen, 0)
					a.changed()
				}
				open := func() {
					if rs := repos.Peek(); w.chosen >= 0 && w.chosen < len(rs) {
						a.Open(rs[w.chosen].path)
						a.changed()
					}
				}
				// Typing searches at once, unless a dialog has the keys.
				f := ui.SearchField(field(a, &w.query)).Placeholder(locales.WelcomeFind()).
					OnChange(func() {
						w.chosen = 0
						a.changed()
					}).
					OnTextKey(func(k ui.TextKey) bool {
						if k.Mods != 0 || len(repos.Peek()) == 0 {
							return false
						}
						switch k.Key {
						case ui.KeyDown:
							move(1)
						case ui.KeyUp:
							move(-1)
						default:
							return false
						}
						return true
					}).
					OnSubmit(open)
				a.find.welcome = f
				f.Label(locales.WelcomeFind())
				if !a.DialogOpen() {
					f.AutoFocus()
				}
				ui.Show(func() bool { return len(repos.Get()) == 0 }, func() {
					ui.Text(locales.WelcomeNoMatch()).Style(s.TextColor(s.Palette.TextMuted))
				}, func() {
					sel := chosenKey(a, &w.chosen, func() []string {
						rs := repos.Get()
						keys := make([]string, len(rs))
						for i, r := range rs {
							keys[i] = r.path
						}
						return keys
					})
					list = ui.List(repos, func(r welcomeRow) string { return r.path }, func(r welcomeRow, row ui.ListRow) {
						k := rowInk(row, &listEl)
						ui.Column().Style(s.Padding(rowTallPadY, insetX), s.Width(s.Fill)).Children(func() {
							ui.Text(r.name).Style(s.SingleLine(true))
							ui.Text(r.path).Style(s.SingleLine(true), s.FontSize(textSmall), s.TextColor(k.Muted))
						}).OnClick(func() {
							a.Open(r.path)
							a.changed()
						})
					}).Select(sel).
						RowLabel(func(r welcomeRow) string { return locales.WelcomeRepoLabel(r.name, r.path) }).
						OnActivate(func(r welcomeRow) {
							a.Open(r.path)
							a.changed()
						}).
						Label(locales.WelcomeRecent()).Style(s.Height(360))
					listEl = list.Element
				})
			})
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
