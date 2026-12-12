package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// ivoryTheme is the app's light theme: warm paper rather than mygo's
// white and zinc, with ink of the same warmth. Code and diffs take their
// background and text from it (editor.DefaultTheme), and diffs tint their
// lines by mixing into that background, so they warm with it.
func ivoryTheme() *ui.Theme {
	t := ui.LightTheme()
	t.Background = s.Hex("#fffcf0")
	t.Surface = s.Hex("#f5efdc")
	t.SurfaceHover = s.Hex("#ede5cc")
	t.SurfacePressed = s.Hex("#e3d9bc")
	t.Border = s.Hex("#ddd2b2")
	t.Text = s.Hex("#2a2416")
	t.TextMuted = s.Hex("#6b6046")
	t.Accent = s.Hex("#9a6a00")
	t.AccentHover = s.Hex("#855b00")
	t.AccentPressed = s.Hex("#704c00")
	t.AccentText = s.Hex("#fffcf0")
	t.Danger = s.Hex("#b42318")
	t.Warning = s.Hex("#a15c07")
	t.Success = s.Hex("#3f7d20")
	t.Selection = s.RGBA(196, 146, 20, 0.28)
	t.Focus = s.RGBA(154, 106, 0, 0.5)
	t.Scrollbar = s.RGBA(60, 45, 10, 0.3)
	return t
}

// themes are the themes the window was last given.
type themes struct {
	// code colors the diffs of the theme shown.
	code        *editor.Theme
	light, dark *ui.Theme
}

// themeChoice is what the window's theme is made of: the appearance
// chosen ("system", "light" or "dark") and the desktop's preferences.
type themeChoice struct {
	choice string
	prefs  ui.Preferences
}

// follow gives the window the app's themes, and gives them anew as the
// appearance chosen or the desktop's preferences change: with "system",
// mygo shows the light or the dark one as the system's appearance is.
func (ts *themes) follow(a *App) {
	c := ui.Current()
	ui.WatchFunc(live(a, func() themeChoice {
		return themeChoice{a.Settings.Theme, c.Preferences()}
	}), func(k, _ themeChoice) {
		light := ivoryTheme()
		// Ivory keeps its own accent, which the system's would clash
		// with; it follows the rest of the desktop's preferences.
		follow := k.prefs
		follow.Accent = s.Color{}
		ts.light, ts.dark = light.WithPreferences(follow), ui.DarkTheme().WithPreferences(k.prefs)
		switch k.choice {
		case "light":
			c.SetTheme(ts.light)
		case "dark":
			c.SetTheme(ts.dark)
		default:
			c.SetTheme(nil)
			c.SetThemes(ts.light, ts.dark)
		}
	}, func(x, y themeChoice) bool { return x == y })
	// The diffs' colors follow the theme shown, whichever made it.
	first := true
	ui.Watch(func() bool { return c.Theme().Dark }, func(bool, bool) {
		ts.code = codeTheme(c.Theme())
		if !first {
			a.changed()
		}
		first = false
	})
}

// codeTheme marks the changes of diffs in the theme's own colors, where
// the editor's are GitHub's: a saturated blue for a change that both
// adds and deletes, on the ivory's warm paper beside its amber. The
// rest of the code theme follows t as it would.
func codeTheme(t *ui.Theme) *editor.Theme {
	return &editor.Theme{Added: t.Success, Deleted: t.Danger, Modified: t.Accent}
}
