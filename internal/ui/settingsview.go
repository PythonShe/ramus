package ui

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/cli"
	"ramus/internal/git/run"
	"ramus/internal/git/write"
	"ramus/internal/settings"
	"ramus/internal/tools"
	"ramus/locales"
)

// The panes of the settings, which its sidebar chooses among.
const (
	paneGeneral      = "general"
	paneGit          = "git"
	paneRepositories = "repositories"
	paneTools        = "tools"
)

// TODO(mygo 1.0): ui.Handle is gone: an ui.Element lasts as long as the element; keep it with .Ref(&el)
type settingsState struct {
	open bool
	// pane is the pane shown, kept from one opening to the next.
	pane string
	// edit is the form; what it says is in force at once (applySettings).
	edit  settings.Settings
	theme int
	lang  string
	// editor and terminal are the programs chosen, nil for the app's own
	// choice.
	editor, terminal []string
	emails           string
	days, recent     int
	focusRefresh     bool
	hideDeps         bool
	// fetchMinutes is 0 for no fetching in the background.
	fetchMinutes int
	pulls        bool
	// difftool is whether git's global config makes the app its difftool
	// and mergetool: as read, in difftoolWas, once difftoolRead.
	difftool, difftoolWas, difftoolRead bool
	// ident is the identity git uses, in the repository shown if any,
	// as the form has it, identWas as read or last written, once
	// identRead; identFrom says where each field is read from and goes.
	// It is written as the settings close, or as a field of it takes
	// Enter: not as typed.
	ident, identWas write.Identity
	identFrom       write.IdentityFrom
	identRead       bool
	identSaver      *identSaver
	// identGen counts the openings of the settings, for a read or a
	// failure of one before to leave the form alone.
	identGen int
	// nameField is the field of the name, which focusName focuses once
	// it can take the focus.
	nameField ui.Handle
	focusName bool
	err       string
}

func (a *App) openSettings() {
	s := &a.settingsUI
	s.open, s.err = true, ""
	if s.pane == "" {
		s.pane = paneGeneral
	}
	a.loadSettingsForm()
	s.difftool, s.difftoolWas, s.difftoolRead = false, false, false
	a.readDifftool()
	// Closed, and opened again before a frame wrote what it had.
	a.saveIdentity()
	s.ident, s.identWas, s.identFrom, s.identRead = write.Identity{}, write.Identity{}, write.IdentityFrom{}, false
	s.identGen++
	a.readIdentity()
}

// openIdentity opens the settings with the focus in the name git
// commits with, for a commit git refused for want of it.
func (a *App) openIdentity() {
	a.openSettings()
	a.settingsUI.pane, a.settingsUI.focusName = paneGit, true
}

// loadSettingsForm puts the settings in force in the form: as it opens,
// and as another window changes them, or the form, applied as it is in
// each frame, would put back what it said.
func (a *App) loadSettingsForm() {
	s := &a.settingsUI
	s.edit = a.Settings.WithDefaults()
	s.theme = max(0, indexOf(settings.Themes, s.edit.Theme))
	s.editor, s.terminal = slices.Clone(s.edit.Editor), slices.Clone(s.edit.Terminal)
	s.emails = strings.Join(s.edit.Emails, ", ")
	s.days, s.recent = s.edit.SnapshotDays, s.edit.RecentLimit
	s.focusRefresh = !s.edit.NoFocusRefresh
	s.hideDeps = !s.edit.ShowDependencyFolders
	s.fetchMinutes = s.edit.FetchEvery()
	s.pulls = s.edit.PullRequests
	if a.ChosenLocale != nil {
		tags, names := a.languageChoices()
		s.lang = names[max(0, indexOf(tags, a.ChosenLocale()))]
	}
}

// languageChoices are what Settings offers as the app's language: the
// system's first, then each language the app is written in, named in
// itself.
func (a *App) languageChoices() (tags, names []string) {
	tags, names = []string{""}, []string{locales.SettingsLanguageSystem()}
	for _, tag := range a.Languages {
		tags, names = append(tags, tag), append(names, i18n.Autonym(tag))
	}
	return tags, names
}

func indexOf(xs []string, x string) int {
	for i, v := range xs {
		if v == x {
			return i
		}
	}
	return -1
}

// The settings' sizes: the dialog's, which no pane outgrows, so that
// choosing another moves nothing; its sidebar's; and the width of the
// text inputs at the end of their rows, which a menu's choice stays
// within.
const (
	settingsW        = 800
	settingsH        = 500
	settingsSideW    = 200
	settingsControlW = 220
)

func (a *App) settingsView() {
	c := ui.Current()
	s := &a.settingsUI
	if !s.open {
		a.saveIdentity()
		return
	}
	th := c.Theme()
	// TODO(mygo 1.0): c.Size() returns a ui.Reader[ui.Size] (.Get().Width, .Get().Height) in 1.0: read it with Get in a binding to follow it
	ww, wh := c.Size()
	// A modal of a look of its own: the panes' names down its side, as
	// the system's settings have them, and the pane chosen beside them.
	a.dialogBase(&s.open, func(back, panel ui.Element) {
		back.Background(style.RGBA(0, 0, 0, 0.4))
		panel.Width(min(settingsW, ww-2*space2XL)).Height(min(settingsH, wh-2*space2XL)).Radius(radiusPanel).Background(style.Palette.Background).Clip().
			Shadow(0, 10, 30, 0, style.RGBA(0, 0, 0, 0.3)).Label(locales.SettingsTitle())
		ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			a.settingsSidebar()
			ui.Box().Style(style.Width(1), style.Height(style.Fill), style.Background(hairline(th)))
			ui.Column().Style(style.Grow(1), style.Shrink(1), style.MinWidth(0), style.Height(style.Fill)).Children(func() {
				ui.Row().Style(style.Align(style.Center), style.Padding(spaceXL, dialogPad, spaceL, dialogPad)).Children(func() {
					ui.Text(settingsPaneName(s.pane)).Style(style.FontSize(textTitle), style.FontWeight(style.Bold), style.Grow(1), style.Shrink(1), style.SingleLine(true))
					// TODO(mygo 1.0): this handler changes s.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					dismissButton(locales.CommonClose()).OnClick(func() {
						s.open = false
					})
				})
				// The pane's name and the x stay; a pane scrolls when
				// the window is too short for it.
				ui.ScrollView().Style(style.Grow(1), style.Shrink(1), style.Width(style.Fill)).Children(func() {
					ui.Column().Style(style.Gap(spaceXL), style.Padding(0, dialogPad, dialogPad, dialogPad)).Children(func() {
						a.settingsPane()
					})
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if s.err != "" {
					ui.Text(s.err).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger), style.Padding(spaceM, dialogPad, spaceL, dialogPad)).Selectable()
				}
			})
		})
	})
}

// settingsSidebar is the settings' title over the names of its panes.
func (a *App) settingsSidebar() {
	s := &a.settingsUI

	g := glyphs()
	// TODO(mygo 1.0): .Background(style.Palette.Text.Alpha(0.03)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(settingsSideW), style.NoShrink(true), style.Height(style.Fill), style.Background(style.Palette.Text.Alpha(0.03))).Children(func() {
		// In line with the items' icons, which the sidebar and each
		// item pad.
		ui.Text(locales.SettingsTitle()).Style(style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.FontSize(textSmall), style.Padding(spaceXL, spaceXL+space2XS, spaceXS, spaceXL+space2XS))
		// TODO(mygo 1.0): ui.Sidebar takes a signal in 1.0, not a pointer: keep s.pane in a *ui.Signal and pass it
		ui.Sidebar(&s.pane, func() {
			ui.SidebarItem(paneGeneral, g.gear, locales.SettingsGeneral())
			ui.SidebarItem(paneGit, g.branch, locales.SettingsGit())
			ui.SidebarItem(paneRepositories, g.repo, locales.SettingsRepositories())
			ui.SidebarItem(paneTools, g.terminal, locales.SettingsTools())
		}).Style(style.Background(style.RGBA(0, 0, 0, 0)), style.Width(style.Fill), style.Grow(1)).Label(locales.SettingsTitle())
	})
}

// settingsPaneName is what the sidebar calls a pane, its heading too.
func settingsPaneName(pane string) string {
	switch pane {
	case paneGit:
		return locales.SettingsGit()
	case paneRepositories:
		return locales.SettingsRepositories()
	case paneTools:
		return locales.SettingsTools()
	}
	return locales.SettingsGeneral()
}

// settingsPane is the pane chosen, its settings grouped as the system's
// are: each group a box of rows, a row's name at its start and its
// control at its end. Every value is chosen, none typed, but git's own
// and the email addresses.
func (a *App) settingsPane() {
	s := &a.settingsUI
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch s.pane {
	case paneGit:
		a.settingsGit()
	case paneRepositories:
		settingsGroup(func(row settingsRow) {
			row(locales.SettingsFetch(), func() ui.Element {
				return quietSelect(choice(&s.fetchMinutes, fetchChoices, func(n int) string {
					switch {
					case n == 0:
						return locales.SettingsFetchNever()
					case n%60 == 0:
						return locales.SettingsEveryHours(n / 60)
					}
					return locales.SettingsEveryMinutes(n)
				}))
			})
			row(locales.SettingsFocusRefresh(), func() ui.Element {
				// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep s.focusRefresh in a *ui.Signal and pass it
				// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
				return ui.Switch(&s.focusRefresh)
			})
		})
		settingsGroup(func(row settingsRow) {
			row(locales.SettingsHideDependencies(), func() ui.Element {
				// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep s.hideDeps in a *ui.Signal and pass it
				// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
				return ui.Switch(&s.hideDeps)
			})
			row(locales.SettingsPullRequests(), func() ui.Element {
				// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep s.pulls in a *ui.Signal and pass it
				// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
				return ui.Switch(&s.pulls)
			})
		})
		settingsGroup(func(row settingsRow) {
			row(locales.SettingsRecentLimit(), func() ui.Element {
				return quietSelect(choice(&s.recent, []int{5, 10, 20, 50, 100}, strconv.Itoa))
			})
			row(locales.SettingsSnapshotDays(), func() ui.Element {
				return quietSelect(choice(&s.days, []int{7, 14, 30, 90, 365}, locales.SettingsDays))
			})
		})
	case paneTools:
		settingsGroup(func(row settingsRow) {
			row(locales.SettingsEditor(), func() ui.Element { return quietSelect(a.toolChoice(tools.Editor, &s.editor)) })
			row(locales.SettingsTerminal(), func() ui.Element { return quietSelect(a.toolChoice(tools.Terminal, &s.terminal)) })
		})
		if a.Program != "" && a.Runner != nil {
			settingsGroup(func(row settingsRow) {
				row(locales.SettingsDiffTool(), func() ui.Element {
					// TODO(mygo 1.0): ui.Switch takes a signal in 1.0, not a pointer: keep s.difftool in a *ui.Signal and pass it
					// TODO(mygo 1.0): ui.Switch takes a label in 1.0, as Checkbox does: ui.Switch(on, "Label")
					return ui.Switch(&s.difftool).Disabled(!s.difftoolRead)
				})
			})
		}
	default:
		settingsGroup(func(row settingsRow) {
			row(locales.SettingsAppearance(), func() ui.Element {
				// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep s.theme in a *ui.Signal and pass it
				return ui.Segmented(&s.theme, locales.SettingsThemeSystem(), locales.SettingsThemeLight(), locales.SettingsThemeDark())
			})
			if a.SetLocale != nil {
				row(locales.SettingsLanguage(), func() ui.Element {
					_, names := a.languageChoices()
					// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep s.lang in a *ui.Signal and pass it
					return quietSelect(ui.Select(&s.lang, names))
				})
			}
		})
		settingsGroup(func(row settingsRow) {
			row(locales.SettingsKeyboardShortcuts(), func() ui.Element {
				b := ui.Button(locales.SettingsCustomize())
				b.OnClick(func() {
					a.openKeys()
				})
				return b
			})
			if a.SettingsPath != "" {
				row(locales.SettingsFile(), func() ui.Element {
					b := ui.Button(locales.SettingsOpenFile())
					b.OnClick(func() {
						p, update := a.SettingsPath, a.Update
						a.goWork(nil, func() {
							if err := tools.OpenDefault(p); err != nil {
								update(func() { s.err = errText(err) })
							}
						})
					})
					return b
				})
			}
		})
	}
}

// settingsGit is the pane of git's own settings: who commits are by,
// and the branch a new repository starts on.
func (a *App) settingsGit() {
	s := &a.settingsUI
	field := func(v *string, from write.Origin) ui.Element {
		in := settingsField(v).Disabled(!s.identRead)
		in.OnSubmit(func() {
			a.saveIdentity()
		})
		return identTooltip(in, from)
	}
	settingsGroup(func(row settingsRow) {
		if a.Runner != nil {
			row(locales.SettingsGitName(), func() ui.Element {
				in := field(&s.ident.Name, s.identFrom[0]).Bind(&s.nameField)
				if s.focusName && s.identRead {
					s.nameField.Focus()
					s.focusName = false
				}
				return in
			})
			row(locales.SettingsGitEmail(), func() ui.Element { return field(&s.ident.Email, s.identFrom[1]) })
		}
		row(locales.SettingsEmails(), func() ui.Element {
			return settingsField(&s.emails).Placeholder(locales.SettingsEmailsExample())
		})
	})
	if a.Runner != nil {
		settingsGroup(func(row settingsRow) {
			row(locales.SettingsDefaultBranch(), func() ui.Element {
				return field(&s.ident.DefaultBranch, s.identFrom[2]).Placeholder(locales.SettingsDefaultBranchGit())
			})
		})
	}
}

// settingsField is a text input at the end of a row of settings: the
// window's own color in the box's wash, with a line fainter than a
// control's, which the pointer and the focus still darken and color.
func settingsField(v *string) ui.Element {
	// TODO(mygo 1.0): .Border(style.Palette.Text.Alpha(0.12)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Border(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	return ui.TextInput(v).Style(style.Width(settingsControlW), style.Background(style.Palette.Background), style.BorderWidth(1), style.BorderColor(style.Palette.Text.Alpha(0.12)))
}

// quietSelect gives a pop-up menu the look it has at the end of a row of
// settings: its choice and its arrow alone, with a face only under the
// pointer, so that a pane of them is not a column of boxes. Its arrow
// lines up with the switches of the rows around it.
func quietSelect(sel ui.Element) ui.Element {
	clear := style.RGBA(0, 0, 0, 0)
	sel = sel.MinWidth(0).MaxWidth(settingsControlW).Padding(spaceXS, spaceM).MarginEnd(-spaceM).Gap(spaceS).Border(1, clear).Background(clear)
	if sel.Hovered() || sel.Pressed() {
		sel = sel.Background(style.Palette.Text.Alpha(0.07))
	}
	return sel
}

// fetchChoices are the minutes between background fetches offered, 0
// for none.
var fetchChoices = []int{0, 5, 10, 15, 30, 60, 120}

// choice is a pop-up menu choosing *v among vs, each named by name; a
// value set in the settings file that is not among them is offered too.
func choice(v *int, vs []int, name func(int) string) ui.Element {
	if !slices.Contains(vs, *v) {
		vs = append(slices.Clone(vs), *v)
		slices.Sort(vs)
	}
	names := make([]string, len(vs))
	for i, x := range vs {
		names[i] = name(x)
	}
	sel := name(*v)
	// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
	e := ui.Select(&sel, names)
	if i := slices.Index(names, sel); i >= 0 {
		*v = vs[i]
	}
	return e
}

// toolChoice is a pop-up menu choosing the editor or the terminal: the
// app's own choice, which names the one it takes, each one found, the
// one chosen before if it is none of those, and one to choose from the
// disk.
func (a *App) toolChoice(kind tools.Kind, argv *[]string) ui.Element {
	title := locales.SettingsChooseEditor()
	if kind == tools.Terminal {
		title = locales.SettingsChooseTerminal()
	}
	auto := locales.SettingsToolAutomaticNone()
	if name := a.palette.auto[kind]; name != "" {
		auto = locales.SettingsToolAutomatic(name)
	}
	names, vals := []string{auto}, [][]string{nil}
	for _, tl := range a.palette.tools {
		if tl.Kind == kind && tl.Name != yourEditor && tl.Name != yourTerminal && !slices.Contains(names, tl.Name) {
			names, vals = append(names, tl.Name), append(vals, []string{tl.Program()})
		}
	}
	cur := slices.IndexFunc(vals, func(v []string) bool { return slices.Equal(v, *argv) })
	if cur < 0 {
		names, vals, cur = append(names, programName(*argv)), append(vals, *argv), len(names)
	}
	other := locales.SettingsToolOther()
	names = append(names, other)
	sel := names[cur]
	// TODO(mygo 1.0): ui.Select takes a signal in 1.0, not a pointer: keep sel in a *ui.Signal and pass it
	e := ui.Select(&sel, names)
	switch i := slices.Index(names, sel); {
	case sel == other:
		a.pickTool(kind, title, argv)
	case i >= 0 && i != cur:
		*argv = vals[i]
	}
	return e
}

// programName is what a program chosen is called: its app's name, or its
// file's.
func programName(argv []string) string {
	if len(argv) == 0 {
		return ""
	}
	return strings.TrimSuffix(filepath.Base(argv[0]), ".app")
}

// pickTool asks for the program of an editor or a terminal, and makes it
// *argv once it is one.
func (a *App) pickTool(kind tools.Kind, title string, argv *[]string) {
	if a.PickFile == nil {
		return
	}
	pick, update, s := a.PickFile, a.Update, &a.settingsUI
	a.goWork(nil, func() {
		p, err := pick(title)
		if err == nil && p != "" {
			_, err = tools.Custom(title, kind, []string{p})
		}
		update(func() {
			switch {
			case err != nil:
				s.err = errText(err)
			case p != "" && s.open:
				*argv, s.err = []string{p}, ""
			}
		})
	})
}

// readDifftool reads whether git's global config makes the app its
// difftool and mergetool, for the settings' switch.
func (a *App) readDifftool() {
	if a.Program == "" || a.Runner == nil {
		return
	}
	r, tool, update, s := a.Runner, a.globalTool(), a.Update, &a.settingsUI
	a.goWork(nil, func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		on, err := write.ToolIsSet(ctx, r, tool)
		cancel()
		update(func() {
			if err == nil && s.open {
				s.difftool, s.difftoolWas, s.difftoolRead = on, on, true
			}
		})
	})
}

// identTooltip says where a field of the identity is read from and
// goes when that is not the global config itself; else nothing.
func identTooltip(in ui.Element, from write.Origin) ui.Element {
	switch {
	case from.Kept != "":
		in.Tooltip(locales.SettingsGitRepositoryOwn(homeTilde(from.Kept)))
	case from.Included:
		in.Tooltip(locales.SettingsGitFromFile(homeTilde(from.File)))
	}
	return in
}

// homeTilde is path with the user's home folder at its start written ~.
// On Windows, whose file names ignore case, the folder is matched in
// any case, as a config can name it.
func homeTilde(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	home = filepath.Clean(home)
	if len(path) < len(home) {
		return path
	}
	head, rest := path[:len(home)], path[len(home):]
	same := head == home || runtime.GOOS == "windows" && strings.EqualFold(head, home)
	if same && (rest == "" || rest[0] == filepath.Separator) {
		return "~" + rest
	}
	return path
}

// readIdentity reads the identity git uses, in the repository shown if
// there is one, as its own config and includeIf make it there, for the
// settings' fields.
func (a *App) readIdentity() {
	if a.Runner == nil {
		return
	}
	var w write.Where
	if t := a.current(); t != nil && t.s.Repo != nil {
		w = t.s.Where()
	}
	r, update, s := a.Runner, a.Update, &a.settingsUI
	gen, saver := s.identGen, s.identSaver
	a.goWork(nil, func() {
		if saver != nil {
			// What a save asked before has to be in what is read, or
			// the form would show, and save over, what it replaced.
			saver.waitIdle()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		id, from, err := write.ReadIdentity(ctx, r, w)
		cancel()
		update(func() {
			switch {
			case !s.open || s.identRead || s.identGen != gen:
				// Read for an opening of the settings since gone.
			case err != nil:
				// The fields stay off: what they would write over is
				// not known.
				s.err = locales.SettingsGitReadFailed(errText(err))
			default:
				s.ident, s.identWas, s.identFrom, s.identRead = id, id, from, true
			}
		})
	})
}

// saveIdentity writes the identity the form has to git's global config,
// or the files it includes where a field comes from, off the main
// thread, when it changed. A failure says so, in the form while the
// same opening of it shows; the identity is read again the next time
// the settings open.
func (a *App) saveIdentity() {
	s := &a.settingsUI
	if !s.identRead || s.ident == s.identWas || a.Runner == nil {
		return
	}
	r, update, was, now, from, gen := a.Runner, a.Update, s.identWas, s.ident, s.identFrom, s.identGen
	s.identWas = now
	if s.identSaver == nil {
		s.identSaver = newIdentSaver()
	}
	saver := s.identSaver
	saver.save(a, r, &identWrite{was: was, now: now, from: from, failed: func(has *write.Identity, err error) {
		msg := errText(err)
		if errors.Is(err, write.ErrBranchName) {
			msg = locales.SettingsDefaultBranchInvalid(strings.TrimSpace(now.DefaultBranch))
		}
		update(func() {
			last := saver.told(has)
			if s.open && s.identGen == gen {
				s.err = locales.SettingsGitFailed(msg)
				if last {
					// What the config has, for the next save to write
					// what did not go in. A save asked since started
					// from it already.
					s.identWas = *has
				}
				return
			}
			if !s.open {
				s.identRead = false
			}
			a.notice = locales.SettingsGitFailed(msg)
		})
	}})
}

// SaveIdentity writes the identity the settings have, open or not: as
// the window closes or the app quits, which no frame follows to write it.
func (a *App) SaveIdentity() { a.saveIdentity() }

// WaitIdentity waits, up to d, for the identity being written, for the
// app to quit once it is, and reports whether it was.
func (a *App) WaitIdentity(d time.Duration) bool {
	if is := a.settingsUI.identSaver; is != nil {
		return is.wait(d)
	}
	return true
}

// identSaver writes the identity one change at a time: two writers of
// git's global config at once, the second fails on its lock. A change
// asked for while one is written follows it, the latest only.
type identSaver struct {
	mu      sync.Mutex
	running bool
	next    *identWrite
	// idle is closed as the last write ends, before its failure is
	// told; made again as the next starts.
	idle chan struct{}
	// failedHas is what the config holds after the last write failed,
	// until the failure is told (told): a save asked meanwhile writes
	// from it, as the form does not know it yet.
	failedHas *write.Identity
}

func newIdentSaver() *identSaver { return &identSaver{} }

// wait waits, up to d, until nothing is being written, and reports
// whether nothing is.
func (is *identSaver) wait(d time.Duration) bool {
	is.mu.Lock()
	running, idle := is.running, is.idle
	is.mu.Unlock()
	return !running || waitFor(idle, d)
}

// waitIdle waits until nothing is being written: off the main thread,
// each write is time-limited.
func (is *identSaver) waitIdle() {
	for {
		is.mu.Lock()
		running, idle := is.running, is.idle
		is.mu.Unlock()
		if !running {
			return
		}
		<-idle
	}
}

type identWrite struct {
	was, now write.Identity
	from     write.IdentityFrom
	// failed is told, on the saver's goroutine once it is idle, what the
	// config holds after the write failed, and why.
	failed func(has *write.Identity, err error)
}

// told reports whether has, the config after a failed write, is still
// the latest known to the saver, no save asked since, and forgets it:
// on the main thread, as the failure is told.
func (is *identSaver) told(has *write.Identity) bool {
	is.mu.Lock()
	defer is.mu.Unlock()
	if is.failedHas != has {
		return false
	}
	is.failedHas = nil
	return true
}

// save writes w, or after the write running.
func (is *identSaver) save(a *App, r *run.Runner, w *identWrite) {
	is.mu.Lock()
	defer is.mu.Unlock()
	if is.running {
		if is.next != nil {
			w.was = is.next.was // the one dropped was never written
		}
		is.next = w
		return
	}
	if is.failedHas != nil {
		w.was, is.failedHas = *is.failedHas, nil
	}
	is.running, is.idle = true, make(chan struct{})
	a.goWork(nil, func() { is.drain(r, w) })
}

// drain writes w, then each write asked meanwhile, until none is left,
// and leaves the saver idle. The last write's failure is told once the
// saver is idle: telling waits for the main thread, which a quit holds
// in WaitIdentity. A read of the settings opened again, which waits for
// the saver too, may land before it; the failure is then said in the
// app's notice, not in the form, which shows what the read found.
func (is *identSaver) drain(r *run.Runner, w *identWrite) {
	for w != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		has, err := write.SetIdentity(ctx, r, w.was, w.now, w.from)
		cancel()
		is.mu.Lock()
		next := is.next
		is.next = nil
		if next != nil && err != nil {
			// The next changes the config as it is, with what of
			// this one went in before the failure, not as asked.
			next.was = has
		}
		var failed *write.Identity
		if next == nil {
			if err != nil {
				failed = &has
				is.failedHas = failed
			}
			is.running = false
			close(is.idle)
		}
		is.mu.Unlock()
		if failed != nil {
			w.failed(failed, err)
		}
		w = next
	}
}

// globalTool is the app as git's difftool and mergetool.
func (a *App) globalTool() write.GlobalTool {
	d, m := cli.ToolCommands(a.Program)
	return write.GlobalTool{Name: cli.ToolName, DiffCmd: d, MergeCmd: m}
}

// settingsRow adds a row to a group of settings: its name, which names
// its control for assistive technology and gives it a click, as a
// label does, and the control, which control builds.
type settingsRow func(label string, control func() ui.Element)

// settingsGroup is a group of settings: fn adds its rows, with a line
// between them. The box is a wash of the text's color, no outline, so
// that the controls in it are the only edges.
func settingsGroup(fn func(row settingsRow)) {
	c := ui.Current()
	th := c.Theme()
	// TODO(mygo 1.0): .Background(style.Palette.Text.Alpha(0.04)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(style.Fill), style.Radius(radiusLarge), style.Background(style.Palette.Text.Alpha(0.04))).Children(func() {
		first := true
		fn(func(label string, control func() ui.Element) {
			if !first {
				ui.Box().Style(style.Height(1), style.Background(hairline(th)), style.Margin(0, spaceL))
			}
			first = false
			ui.Row().Style(style.Gap(spaceL), style.Align(style.Center), style.MinHeight(barHeight), style.Padding(spaceS, spaceL)).Children(func() {
				name := ui.Text(label).Style(style.Grow(1), style.Shrink(1))
				control().LabelledBy(name)
			})
		})
	})
}

// applySettings puts what the form says in force as soon as it says it,
// as the system's settings do: there is no Save. The file is written off
// the main thread, the last of several changes in a row only.
func (a *App) applySettings() {
	s := &a.settingsUI
	if !s.open || !a.settingsChanged() {
		return
	}
	next := a.formSettings()
	if s.difftoolRead && s.difftool != s.difftoolWas {
		r, tool, on, update := a.Runner, a.globalTool(), s.difftool, a.Update
		s.difftoolWas = on
		a.goWork(nil, func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			err := write.SetTool(ctx, r, tool, on)
			cancel()
			if err != nil {
				update(func() { a.notice = locales.SettingsDiffToolFailed(errText(err)) })
			}
		})
	}
	if next.Theme != a.Settings.Theme && a.ApplyTheme != nil {
		a.ApplyTheme(next.Theme)
	}
	toolsChanged := !slices.Equal(next.Editor, a.Settings.Editor) || !slices.Equal(next.Terminal, a.Settings.Terminal)
	a.Settings = next.WithDefaults()
	a.settingsToSessions()
	if a.SettingsChanged != nil {
		// The other windows too: one of them keeping what it had would
		// write it back over this the next time it keeps its settings.
		a.SettingsChanged(a.Settings)
	}
	// Looking for the tools reads the disk: only when they changed, not
	// at each key typed in another field.
	if toolsChanged {
		a.findTools()
	}
	if tag, changed := a.formLanguage(); changed {
		a.SetLocale(tag)
	}
	a.writeSettings(next, locales.SettingsNotSaved)
}

// settingsChanged reports whether the form says anything other than
// what is in force, for applySettings to have something to do.
func (a *App) settingsChanged() bool {
	s := &a.settingsUI
	if _, changed := a.formLanguage(); changed || s.difftoolRead && s.difftool != s.difftoolWas {
		return true
	}
	// Compared as written, where a list left empty and none are the same,
	// and with the minutes between fetches as they take effect.
	norm := func(x settings.Settings) string {
		x = x.WithDefaults()
		on := x
		on.NoFetch = false
		x.FetchMinutes = on.FetchEvery()
		b, _ := json.Marshal(x)
		return string(b)
	}
	return norm(a.formSettings()) != norm(a.Settings)
}

// formLanguage is the language the form chooses, and whether it is
// another than the app's.
func (a *App) formLanguage() (string, bool) {
	if a.SetLocale == nil || a.ChosenLocale == nil {
		return "", false
	}
	tags, names := a.languageChoices()
	tag := tags[max(0, indexOf(names, a.settingsUI.lang))]
	return tag, tag != a.ChosenLocale()
}

// formSettings are the settings as the form has them.
func (a *App) formSettings() settings.Settings {
	s := &a.settingsUI
	next := a.Settings
	next.Theme = settings.Themes[min(max(s.theme, 0), len(settings.Themes)-1)]
	next.SnapshotDays, next.RecentLimit = s.days, s.recent
	next.NoFocusRefresh = !s.focusRefresh
	next.ShowDependencyFolders = !s.hideDeps
	next.PullRequests = s.pulls
	// The minutes stay as they were while fetching is off, and at the
	// default they are left out, to follow it.
	next.NoFetch = s.fetchMinutes == 0
	if s.fetchMinutes > 0 {
		next.FetchMinutes = s.fetchMinutes
		if next.FetchMinutes == settings.DefaultFetchMinutes {
			next.FetchMinutes = 0
		}
	}
	next.Emails = nil
	for _, e := range strings.FieldsFunc(s.emails, func(r rune) bool { return r == ',' || r == ' ' || r == ';' }) {
		next.Emails = append(next.Emails, e)
	}
	next.Editor, next.Terminal = s.editor, s.terminal
	return next
}
