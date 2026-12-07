package ui

import (
	"context"
	"errors"
	"strings"

	"github.com/egoist/mygo/style"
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

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// About is the About window: the app's name and version and a check for
// a newer one, and, a click away, the license of everything the app is
// built from.
type About struct {
	themes  themes
	Version string
	// Icon is the app's icon for a light appearance, IconDark for a dark
	// one.
	Icon, IconDark *ui.SVG
	// Check asks for a version newer than the running one, nil when there
	// is none; it runs off the main thread.
	Check func(ctx context.Context) (Update, error)
	// Update runs fn on the main thread and builds the view again.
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
	list          ui.ListState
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
func NewAbout(version string) *About { return &About{Version: version, chosen: -1, shown: -1} }

// CheckNow checks for a newer version, as the button does, unless a check
// or an install is under way.
func (ab *About) CheckNow() {
	if ab.upd == updateChecking || ab.upd == updateInstalling || ab.Check == nil {
		return
	}
	ctx := ab.begin(updateChecking)
	check, update := ab.Check, ab.Update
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
	update, relaunch := ab.Update, ab.Relaunch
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
	ab.themes.apply("")
	th := c.Theme()
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
		if ab.licenses {
			ab.licensesView()
			return
		}
		// The name sits in the middle of the room over the last lines,
		// which stay at the foot of the window whatever its height.
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Padding(space3XL, space3XL, spaceXL, space3XL)).Children(func() {
			ui.Spacer()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if icon := ab.Icon; icon != nil {
				if th.Dark && ab.IconDark != nil {
					icon = ab.IconDark
				}
				ui.Image(icon).Style(style.Width(aboutIconSize), style.Height(aboutIconSize), style.Margin(0, 0, spaceL, 0)).Role(ui.RoleNone)
			}
			ui.Text(locales.AboutName()).Style(style.FontSize(textDisplay), style.FontWeight(style.Bold))
			ui.Text(locales.AboutVersion(ab.Version)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Margin(space2XS, 0, 0, 0)).Selectable()
			ab.updates()
			ui.Spacer()
			b := ui.ButtonBase().Style(style.Radius(th.Radius), style.Padding(spaceXS, spaceM))
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if b.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				b.Background(style.Palette.SurfaceHover)
			}
			b.Children(func() {
				ui.Row().Style(style.Gap(spaceXS), style.Align(style.Center)).Children(func() {
					ui.Text(locales.AboutLicenses()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
					ui.Icon(glyphs().chevronRight).Style(style.FontSize(iconSmall), style.TextColor(style.Palette.TextMuted))
				})
			})
			// TODO(mygo 1.0): this handler changes ab.licenses, ab.chosen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			b.OnClick(func() {
				ab.licenses, ab.chosen = true, -1
			})
			ui.Text(locales.AboutCopyright()).Style(style.FontSize(textCaption), style.TextColor(style.Palette.TextMuted), style.Margin(spaceXS, 0, 0, 0))
		})
	})
}

// updates is the check for a newer version: a button, then what it found.
// The line under the button has its room before it has anything to say,
// so that what is above does not move as it comes.
func (ab *About) updates() {
	ui.Column().Style(style.Align(style.Center), style.Gap(spaceM), style.Margin(space2XL, 0, 0, 0)).Children(func() {
		status := func(s string, col style.Color) {
			ui.Text(s).Style(style.FontSize(textSmall), style.TextColor(col), style.TextAlign(style.Center), style.MaxWidth(aboutStatusW), style.MinHeight(spaceXL))
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch ab.upd {
		case updateFound:
			ui.PrimaryButton(locales.AboutInstallUpdate()).OnClick(func() {
				ab.install()
			})
			status(locales.AboutUpdateFound(ab.found.Version()), style.Palette.Text)
			return
		case updateInstalling:
			ui.ProgressBar(ab.done).Style(style.Width(200), style.Margin(spaceM, 0)).Label(locales.AboutInstalling(ab.found.Version()))
			status(locales.AboutInstalling(ab.found.Version()), style.Palette.TextMuted)
			return
		}
		b := ui.Button(locales.AboutCheckForUpdates()).Disabled(ab.upd == updateChecking || ab.Check == nil)
		b.OnClick(func() {
			ab.CheckNow()
		})
		switch ab.upd {
		case updateChecking:
			status(locales.AboutChecking(), style.Palette.TextMuted)
		case updateNone:
			status(locales.AboutUpToDate(), style.Palette.TextMuted)
		case updateOff:
			status(locales.AboutUpdatesOff(), style.Palette.TextMuted)
		case updateFailed:
			status(ab.err, style.Palette.Danger)
		default:
			status("", style.Palette.TextMuted)
		}
	})
}

// licensesView lists the licenses, or shows the one chosen in full, under
// a bar that goes back: from a license to the list, from the list to the
// app's name.
func (ab *About) licensesView() {
	c := ui.Current()
	th := c.Theme()
	if !ab.read {
		ab.read = true
		n, err := licenses.All()
		ab.notices = n
		if err != nil {
			ab.noticesErr = locales.AboutLicensesFailed(errText(err))
		}
	}
	one := ab.noticesErr == "" && ab.chosen >= 0 && ab.chosen < len(ab.notices)
	title := locales.AboutLicenses()
	if one {
		title = ab.notices[ab.chosen].Name
	}
	ui.Row().Style(style.Padding(spaceM, insetX), style.Gap(spaceM), style.Align(style.Center), style.MinHeight(barHeight)).Children(func() {
		back := ui.ButtonBase().Label(locales.AboutBack()).Tooltip(locales.AboutBack()).Size(controlHeight, controlHeight).Style(style.Radius(th.Radius), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true))
		// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
		if back.Hovered() {
			// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
			back.Background(style.Palette.SurfaceHover)
		}
		back.Children(func() {
			ui.Icon(glyphs().chevronLeft).Style(style.FontSize(iconSmall), style.TextColor(style.Palette.TextMuted))
		})
		// After the build, which still shows the license it leaves.
		back.OnClick(func() {
			if one {
				ab.chosen = -1
			} else {
				ab.licenses = false
			}
		})
		ui.Text(title).Style(style.FontWeight(style.Bold), style.SingleLine(true), style.TextAlign(style.Center), style.Grow(1), style.Shrink(1)).TruncateMiddle()
		// As wide as the button, for the title to sit in the middle.
		ui.Box().Style(style.Width(controlHeight), style.NoShrink(true))
	})
	ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(hairline(th)))
	// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	switch {
	case ab.noticesErr != "":
		ui.Text(ab.noticesErr).Style(style.TextColor(style.Palette.Danger), style.Padding(spaceM, insetX))
	case one:
		if ab.shown != ab.chosen {
			ab.shown, ab.text = ab.chosen, reflow(ab.notices[ab.chosen].Text)
		}
		ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
			ui.Text(ab.text).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Padding(spaceL, spaceXL, spaceXL, spaceXL)).Selectable()
		})
	default:
		ab.list.Label = func(i int) string { return ab.notices[i].Name }
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		ui.List(&ab.list, len(ab.notices), func(i int) {
			n := ab.notices[i]
			row := ui.Row().Style(style.Padding(spaceS, insetX), style.Gap(spaceM), style.Align(style.Center), style.Width(style.Fill), style.Radius(th.Radius), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Focusable()
			// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
			if row.Hovered() {
				// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
				row.Background(style.Palette.SurfaceHover)
			}
			row.Children(func() {
				// Not grown: what grows starts from nothing, and the
				// license's name would take its room before the name.
				ui.Row().Style(style.Gap(spaceS), style.Align(style.Baseline), style.Shrink(1)).Children(func() {
					ui.Text(n.Name).Style(style.SingleLine(true), style.Shrink(1)).TruncateMiddle()
					if n.Version != "" {
						ui.Text(n.Version).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
					}
				})
				ui.Spacer()
				if n.Kind != "" {
					// The name is read whole before the license's is.
					ui.Text(n.Kind).Style(style.FontSize(textCaption), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.TextAlign(style.End), style.Shrink(100), style.MinWidth(space3XL))
				}
				// TODO(mygo 1.0): .TextColor(style.Palette.TextMuted.Alpha(0.6)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(glyphs().chevronRight).Style(style.FontSize(iconSmall), style.TextColor(style.Palette.TextMuted.Alpha(0.6)))
			})
			// TODO(mygo 1.0): this handler changes ab.chosen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			row.OnClick(func() {
				ab.chosen = i
			})
		}).Label(locales.AboutLicenses()).Style(style.Grow(1), style.Padding(spaceS, spaceS))
	}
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
