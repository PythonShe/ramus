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

// themes keeps the theme a window last built with, so that a frame does
// not make one: it changes only with the appearance or the desktop's
// preferences.
type themes struct {
	dark  bool
	prefs ui.Preferences
	theme *ui.Theme
	// code colors the diffs of the theme.
	code *editor.Theme
}

// apply gives the window the app's theme for its appearance: dark when
// choice is "dark", light when it is "light", else the system's, which
// mygo has resolved into c.Theme by now.
func (ts *themes) apply(choice string) {
	c := ui.Current()
	dark := c.Theme().Dark
	switch choice {
	case "light":
		dark = false
	case "dark":
		dark = true
	}
	prefs := c.Preferences()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if ts.theme == nil || ts.dark != dark || ts.prefs != prefs {
		t, follow := ivoryTheme(), prefs
		// Ivory keeps its own accent, which the system's would clash with;
		// it follows the rest of the desktop's preferences.
		follow.Accent = s.Color{}
		if dark {
			t, follow = ui.DarkTheme(), prefs
		}
		ts.dark, ts.prefs, ts.theme = dark, prefs, t.WithPreferences(follow)
		ts.code = codeTheme(ts.theme)
	}
	c.SetTheme(ts.theme)
}

// codeTheme marks the changes of diffs in the theme's own colors, where
// the editor's are GitHub's: a saturated blue for a change that both
// adds and deletes, on the ivory's warm paper beside its amber. The
// rest of the code theme follows t as it would.
func codeTheme(t *ui.Theme) *editor.Theme {
	return &editor.Theme{Added: t.Success, Deleted: t.Danger, Modified: t.Accent}
}
