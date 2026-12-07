package ui

import (
	"context"
	"errors"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/crashlog"
	"ramus/internal/git/lifetime"
	"ramus/internal/licenses"
	"ramus/locales"
)

// ErrUpdatesOff is what About.Check returns for a build that does not
// update itself, as one run with mygo dev.
var ErrUpdatesOff error = updatesOff{}

type updatesOff struct{}

func (updatesOff) Error() string { return locales.AboutUpdatesOff() }

// Update is a newer version of the app that About.Check found.
type Update interface {
	Version() string
	// Install downloads the update and puts it in place of the app,
	// reporting how far it is; the app runs it once relaunched.
	Install(ctx context.Context, progress func(done, total int64)) error
}

// About is the About window: the app's name and version and a check for
// a newer one, and, a click away, the license of everything the app is
// built from.
type About struct {
	Version string
	// Icon is the app's icon for a light appearance, IconDark for a dark
	// one.
	Icon, IconDark *ui.SVG
	// Check asks for a version newer than the running one, nil when there
	// is none; it runs off the main thread.
	Check func(ctx context.Context) (Update, error)
	// Update runs fn on the main thread.
	Update func(fn func())
	// Relaunch restarts the app, into an update installed.
	Relaunch func()
	// Crash keeps the crash reports; nil keeps none.
	Crash *crashlog.Log

	upd    updateState
	found  Update
	err    string
	done   float64
	cancel context.CancelFunc

	// licenses is whether the licenses show, in place of the app's name.
	licenses   bool
	notices    []licenses.Notice
	noticesErr string
	read       bool
	// chosen is the license shown in full, -1 for the list of them; text
	// is the one shown, reflowed, of notice shown.
	chosen, shown int
	text          string
	// rev counts the changes of the state, which what the view shows of
	// it follows, as App's.
	rev *ui.Signal[uint64]
}

type updateState int

const (
	updateIdle updateState = iota
	updateChecking
	updateNone
	updateFound
	updateInstalling
	updateOff
	updateFailed
)

// NewAbout is the About window of the app at version.
func NewAbout(version string) *About {
	return &About{Version: version, chosen: -1, shown: -1, rev: ui.NewSignal[uint64](0)}
}

// CheckNow checks for a newer version, as the button does, unless a check
// or an install is under way.
func (ab *About) CheckNow() {
	if ab.upd == updateChecking || ab.upd == updateInstalling || ab.Check == nil {
		return
	}
	ctx := ab.begin(updateChecking)
	check, update := ab.Check, ab.update
	goRecover(ab.Crash, func() {
		u, err := check(ctx)
		update(func() {
			if ctx.Err() != nil {
				return
			}
			switch {
			case errors.Is(err, ErrUpdatesOff):
				ab.upd = updateOff
			case err != nil:
				ab.upd, ab.err = updateFailed, locales.AboutCheckFailed(errText(err))
			case u == nil:
				ab.upd = updateNone
			default:
				ab.upd, ab.found = updateFound, u
			}
		})
	}, ab.failed(update))
}

// failed shows a panic in a check or an install as its failure.
func (ab *About) failed(update func(func())) func(lifetime.Panic) {
	return func(p lifetime.Panic) {
		update(func() { ab.upd, ab.err = updateFailed, locales.AppPanic(p.Value) })
	}
}

// install installs the update found and relaunches into it.
func (ab *About) install() {
	u := ab.found
	ctx := ab.begin(updateInstalling)
	ab.done = -1 // of unknown length until the download says its size
	update, relaunch := ab.update, ab.Relaunch
	goRecover(ab.Crash, func() {
		err := u.Install(ctx, func(done, total int64) {
			if total > 0 {
				update(func() { ab.done = float64(done) / float64(total) })
			}
		})
		update(func() {
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				ab.upd, ab.err = updateFailed, locales.AboutInstallFailed(errText(err))
				return
			}
			if relaunch != nil {
				relaunch()
			}
		})
	}, ab.failed(update))
}

// begin starts work of state s, cancelling any before it.
func (ab *About) begin(s updateState) context.Context {
	if ab.cancel != nil {
		ab.cancel()
	}
	ctx, cancel := context.WithCancel(context.Background())
	ab.cancel, ab.upd, ab.err = cancel, s, ""
	return ctx
}

// Close stops a check or an install under way, as the window closes.
func (ab *About) Close() {
	if ab.cancel != nil {
		ab.cancel()
		ab.cancel = nil
	}
	ab.upd = updateIdle
}

// aboutIconSize is the app's icon in the About window, and aboutStatusW
// the widest a line about an update runs before it wraps.
const (
	aboutIconSize = 104
	aboutStatusW  = 280
)

// View builds the About window.
func (ab *About) View() {
	c := ui.Current()
	ab.followTheme()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		ui.Show(ab.when(func() bool { return ab.licenses }), ab.licensesView, func() {
			// The name sits in the middle of the room over the last lines,
			// which stay at the foot of the window whatever its height.
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Padding(space3XL, space3XL, spaceXL, space3XL)).Children(func() {
				ui.Spacer()
				if ab.Icon != nil {
					ui.Image(func() ui.ImageSource {
						if c.Theme().Dark && ab.IconDark != nil {
							return ab.IconDark
						}
						return ab.Icon
					}).Style(s.Width(aboutIconSize), s.Height(aboutIconSize), s.Margin(0, 0, spaceL, 0)).Role(ui.RoleNone)
				}
				ui.Text(locales.AboutName()).Style(s.FontSize(textDisplay), s.FontWeight(s.Bold))
				ui.Text(locales.AboutVersion(ab.Version)).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Margin(space2XS, 0, 0, 0)).Selectable()
				ab.updates()
				ui.Spacer()
				b := ui.ButtonBase().Style(s.Radius(radiusControl), s.Padding(spaceXS, spaceM), s.Hover(s.Background(s.Palette.SurfaceHover)))
				b.Children(func() {
					ui.Row().Style(s.Gap(spaceXS), s.Align(s.Center)).Children(func() {
						ui.Text(locales.AboutLicenses()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
						ui.Icon(glyphs().chevronRight).Style(s.FontSize(iconSmall), s.TextColor(s.Palette.TextMuted))
					})
				})
				b.OnClick(ab.on(func() {
					ab.licenses, ab.chosen = true, -1
				}))
				ui.Text(locales.AboutCopyright()).Style(s.FontSize(textCaption), s.TextColor(s.Palette.TextMuted), s.Margin(spaceXS, 0, 0, 0))
			})
		})
	})
}

// followTheme gives the window the app's themes, light and dark, which
// mygo shows as the system's appearance is, and gives them anew as the
// desktop's preferences change.
func (ab *About) followTheme() {
	c := ui.Current()
	ui.Watch(c.Preferences, func(prefs, _ ui.Preferences) {
		// Ivory keeps its own accent, which the system's would clash
		// with; it follows the rest of the desktop's preferences.
		follow := prefs
		follow.Accent = s.Color{}
		c.SetTheme(nil)
		c.SetThemes(ivoryTheme().WithPreferences(follow), ui.DarkTheme().WithPreferences(prefs))
	})
}

// updates is the check for a newer version: a button, then what it found.
// The line under the button has its room before it has anything to say,
// so that what is above does not move as it comes.
func (ab *About) updates() {
	ui.Column().Style(s.Align(s.Center), s.Gap(spaceM), s.Margin(space2XL, 0, 0, 0)).Children(func() {
		status := func(text func() string, col s.Color) {
			ui.Text(aboutLive(ab, text)).Style(s.FontSize(textSmall), s.TextColor(col), s.TextAlign(s.Center), s.MaxWidth(aboutStatusW), s.MinHeight(spaceXL))
		}
		ui.DynamicOn(aboutLive(ab, func() updateState { return ab.upd }), func(upd updateState) {
			switch upd {
			case updateFound:
				ui.PrimaryButton(locales.AboutInstallUpdate()).OnClick(ab.on(ab.install))
				status(func() string { return locales.AboutUpdateFound(ab.found.Version()) }, s.Palette.Text)
				return
			case updateInstalling:
				ui.ProgressBar(aboutLive(ab, func() float64 { return ab.done })).Style(s.Width(200), s.Margin(spaceM, 0)).Label(locales.AboutInstalling(ab.found.Version()))
				status(func() string { return locales.AboutInstalling(ab.found.Version()) }, s.Palette.TextMuted)
				return
			}
			ui.Button(locales.AboutCheckForUpdates()).Disabled(upd == updateChecking || ab.Check == nil).OnClick(ab.on(ab.CheckNow))
			switch upd {
			case updateChecking:
				status(locales.AboutChecking, s.Palette.TextMuted)
			case updateNone:
				status(locales.AboutUpToDate, s.Palette.TextMuted)
			case updateOff:
				status(locales.AboutUpdatesOff, s.Palette.TextMuted)
			case updateFailed:
				status(func() string { return ab.err }, s.Palette.Danger)
			default:
				status(func() string { return "" }, s.Palette.TextMuted)
			}
		})
	})
}

// aboutPage is what the licenses page shows: why they could not be
// read, one license in full, or the list of them.
type aboutPage struct {
	err    bool
	chosen int
}

// licensesView lists the licenses, or shows the one chosen in full, under
// a bar that goes back: from a license to the list, from the list to the
// app's name.
func (ab *About) licensesView() {
	if !ab.read {
		ab.read = true
		n, err := licenses.All()
		ab.notices = n
		if err != nil {
			ab.noticesErr = locales.AboutLicensesFailed(errText(err))
		}
	}
	one := func() bool { return ab.noticesErr == "" && ab.chosen >= 0 && ab.chosen < len(ab.notices) }
	ui.Row().Style(s.Padding(spaceM, insetX), s.Gap(spaceM), s.Align(s.Center), s.MinHeight(barHeight)).Children(func() {
		back := ui.ButtonBase().Label(locales.AboutBack()).Tooltip(locales.AboutBack()).Style(s.Width(controlHeight), s.Height(controlHeight),
			s.Radius(radiusControl), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true), s.Hover(s.Background(s.Palette.SurfaceHover)))
		back.Children(func() {
			ui.Icon(glyphs().chevronLeft).Style(s.FontSize(iconSmall), s.TextColor(s.Palette.TextMuted))
		})
		back.OnClick(ab.on(func() {
			if one() {
				ab.chosen = -1
			} else {
				ab.licenses = false
			}
		}))
		ui.Text(aboutLive(ab, func() string {
			if one() {
				return ab.notices[ab.chosen].Name
			}
			return locales.AboutLicenses()
		})).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.TextAlign(s.Center), s.Grow(1), s.Shrink(1)).TruncateMiddle()
		// As wide as the button, for the title to sit in the middle.
		ui.Box().Style(s.Width(controlHeight), s.NoShrink(true))
	})
	ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(hairline()))
	ui.DynamicOn(aboutLive(ab, func() aboutPage {
		switch {
		case ab.noticesErr != "":
			return aboutPage{err: true}
		case one():
			return aboutPage{chosen: ab.chosen}
		}
		return aboutPage{chosen: -1}
	}), func(page aboutPage) {
		switch {
		case page.err:
			ui.Text(ab.noticesErr).Style(s.TextColor(s.Palette.Danger), s.Padding(spaceM, insetX))
		case page.chosen >= 0:
			if ab.shown != page.chosen {
				ab.shown, ab.text = page.chosen, reflow(ab.notices[page.chosen].Text)
			}
			ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
				ui.Text(ab.text).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Padding(spaceL, spaceXL, spaceXL, spaceXL)).Selectable()
			})
		default:
			ab.licenseList()
		}
	})
}

// licenseList is the list of the licenses, each a click away from its
// text.
func (ab *About) licenseList() {
	idx := make([]int, len(ab.notices))
	for i := range idx {
		idx[i] = i
	}
	ui.List(idx, func(i int) int { return i }, func(i int, _ ui.ListRow) {
		n := ab.notices[i]
		row := ui.Row().Style(s.Padding(spaceS, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill), s.Radius(radiusControl), s.Cursor(s.CursorPointer),
			s.Hover(s.Background(s.Palette.SurfaceHover))).Role(ui.RoleButton).Focusable()
		row.Children(func() {
			// Not grown: what grows starts from nothing, and the
			// license's name would take its room before the name.
			ui.Row().Style(s.Gap(spaceS), s.Align(s.Baseline), s.Shrink(1)).Children(func() {
				ui.Text(n.Name).Style(s.SingleLine(true), s.Shrink(1)).TruncateMiddle()
				if n.Version != "" {
					ui.Text(n.Version).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true))
				}
			})
			ui.Spacer()
			if n.Kind != "" {
				// The name is read whole before the license's is.
				ui.Text(n.Kind).Style(s.FontSize(textCaption), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.TextAlign(s.End), s.Shrink(100), s.MinWidth(space3XL))
			}
			ui.Icon(glyphs().chevronRight).Style(s.FontSize(iconSmall), s.TextColor(s.Palette.TextMuted.Alpha(0.6)))
		})
		row.OnClick(ab.on(func() {
			ab.chosen = i
		}))
	}).RowLabel(func(i int) string { return ab.notices[i].Name }).
		Label(locales.AboutLicenses()).Style(s.Grow(1), s.Padding(spaceS, spaceS))
}

// aboutLive is a binding of fn to the About window's state, as live is
// of the app's: fn runs again whenever the state changes.
func aboutLive[T any](ab *About, fn func() T) func() T {
	return func() T {
		ab.rev.Get()
		return fn()
	}
}

// when is aboutLive for a condition.
func (ab *About) when(fn func() bool) func() bool { return aboutLive(ab, fn) }

// on is a handler that changes the About window's state: fn, then
// changed.
func (ab *About) on(fn func()) func() {
	return func() {
		fn()
		ab.changed()
	}
}

// changed is called after the About window's state changed, on the main
// thread: what its view shows of it runs again.
func (ab *About) changed() { ab.rev.Update(func(n uint64) uint64 { return n + 1 }) }

// update runs fn on the main thread through Update, as a change of the
// state.
func (ab *About) update(fn func()) {
	ab.Update(func() {
		fn()
		ab.changed()
	})
}

// reflow joins the lines of each paragraph of a license, which its file
// breaks at 80 columns, for the window to wrap them at its width: a
// line keeps its own only as it starts an item or a copyright.
func reflow(text string) string {
	var b strings.Builder
	blank := true
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		switch {
		case t == "":
			if !blank {
				b.WriteString("\n\n")
			}
			blank = true
			continue
		case blank:
		case startsLine(t):
			b.WriteByte('\n')
		default:
			b.WriteByte(' ')
		}
		b.WriteString(t)
		blank = false
	}
	return strings.TrimSpace(b.String())
}

// startsLine is whether a license's line, trimmed, keeps its own: one
// starting an item, as "1.", "(a)", "-" or "*" do, or a copyright.
func startsLine(t string) bool {
	f, _, _ := strings.Cut(t, " ")
	switch {
	case f == "-" || f == "*" || strings.EqualFold(f, "copyright"):
		return true
	case len(f) >= 2 && f[len(f)-1] == '.' && strings.Trim(f[:len(f)-1], "0123456789") == "":
		return true
	case len(f) >= 3 && f[0] == '(' && f[len(f)-1] == ')':
		return true
	}
	return false
}
