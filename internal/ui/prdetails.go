package ui

import (
	"cmp"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/markdown/parser"

	"ramus/internal/forge"
	"ramus/internal/git/redact"
	"ramus/locales"
)

// What a pull request's page shows beside its files and what was said:
// whether it can be merged, its labels and reviewers, the checks of its
// latest commit, and what happened to it.

// mergeText says whether the host would merge r now, and in what color;
// "" for one it has not worked out, and for a draft, which says so
// already.
func mergeText(th *ui.Theme, r *forge.Review) (string, style.Color) {
	base := redact.Control(r.Base)
	switch r.Mergeable {
	case forge.MergeReady:
		return locales.PrsMergeable("ready", base), th.Success
	case forge.MergeConflicts:
		return locales.PrsMergeable("conflicts", base), th.Danger
	case forge.MergeBehind:
		return locales.PrsMergeable("behind", base), th.Warning
	case forge.MergeBlocked:
		return locales.PrsMergeable("blocked", base), th.TextMuted
	case forge.MergeUnstable:
		return locales.PrsMergeable("unstable", base), th.Warning
	}
	return "", style.Color{}
}

// labelColor is a label's color, as six hex digits; ok is false for none.
func labelColor(hex string) (col style.Color, ok bool) {
	if len(hex) != 6 {
		return style.Color{}, false
	}
	n, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return style.Color{}, false
	}
	return style.RGB(uint8(n>>16), uint8(n>>8), uint8(n)), true
}

// labelChip shows a label of a pull request: its name on a wash of its
// color, with a dot of the color itself, which a wash alone loses for
// the pale ones.
func labelChip(l forge.Label) {
	name := redact.Control(l.Name)
	col, ok := labelColor(l.Color)
	if !ok {
		col = style.Palette.TextMuted
	}
	// TODO(mygo 1.0): .Background(col.Alpha(0.16)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Row().Style(style.Gap(spaceXS), style.Align(style.Center), style.Padding(1, spaceS), style.Radius(radiusSmall), style.Background(col.Alpha(0.16))).Tooltip(name).Children(func() {
		// TODO(mygo 1.0): .Background(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Box().Style(style.Width(labelDot), style.Height(labelDot), style.Radius(labelDot/2), style.Background(col))
		ui.Text(name).Style(style.FontSize(textCaption), style.SingleLine(true), style.MaxWidth(refChipMax)).TruncateMiddle()
	})
}

// labelDot is the side of the dot of a label's color.
const labelDot = 7

// reviewerMark is the icon of a reviewer's latest verdict, its color and
// the word a message selects it by.
func reviewerMark(th *ui.Theme, s forge.ReviewState) (*ui.SVG, style.Color, string) {
	g := glyphs()
	switch s {
	case forge.ReviewApproved:
		return g.check, th.Success, "approved"
	case forge.ReviewChangesRequested:
		return g.x, th.Danger, "changes"
	case forge.ReviewCommented:
		return g.dot, th.TextMuted, "commented"
	case forge.ReviewDismissed:
		return g.dot, th.TextMuted, "dismissed"
	}
	return g.history, th.Warning, "awaited"
}

// prPeople is the row under a pull request's title of its labels, its
// reviewers, each with their latest verdict, and those it is assigned
// to; nothing when it has none. A pane with room to spare has them
// beside the tabs instead, on one line (inline), and beside the
// conversation (prAside).
func prPeople(r *forge.Review, inline bool) {
	c := ui.Current()
	if len(r.Labels) == 0 && len(r.Reviewers) == 0 && len(r.Assignees) == 0 {
		return
	}
	th := c.Theme()
	caption := func(s string) {
		ui.Text(s).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	}
	row := ui.Row().Style(style.Gap(spaceM), style.Align(style.Center))
	if inline {
		// What does not fit is cut: a second line would move the tabs.
		// TODO(mygo 1.0): .Clip is an attribute now: put s.Clip(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .MinWidth is an attribute now: put s.MinWidth(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Shrink is an attribute now: put s.Shrink(…) in the element's Style, given a signal or a function of the state
		row.Shrink(1).MinWidth(0).Clip()
	} else {
		// TODO(mygo 1.0): .FillWidth is an attribute now: put s.FillWidth(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Wrap is an attribute now: put s.Wrap(…) in the element's Style, given a signal or a function of the state
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		row.Padding(0, insetX, spaceXS, insetX).Wrap().FillWidth()
	}
	row.Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(r.Reviewers) > 0 {
			ui.Row().Style(style.Gap(spaceS), style.Align(style.Center)).Label(locales.PrsReviewers()).Children(func() {
				caption(locales.PrsReviewers())
				for _, rv := range r.Reviewers {
					icon, col, word := reviewerMark(th, rv.State)
					says := locales.PrsReviewer(redact.Control(rv.Name), word)
					// A team may have the name of a user who reviewed.
					ui.Row().Key(forge.Reviewer{Name: rv.Name, Team: rv.Team}).Style(style.Gap(space2XS), style.Align(style.Center)).Label(says).Tooltip(says).Children(func() {
						// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Icon(icon).Style(style.FontSize(iconSmall), style.TextColor(col))
						ui.Text(redact.Control(rv.Name)).Style(style.FontSize(textSmall), style.SingleLine(true))
					})
				}
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(r.Assignees) > 0 {
			ui.Row().Style(style.Gap(spaceS), style.Align(style.Center)).Children(func() {
				caption(locales.PrsAssignees())
				ui.Text(redact.Control(strings.Join(r.Assignees, ", "))).Style(style.FontSize(textSmall), style.SingleLine(true))
			})
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if len(r.Labels) > 0 {
			labels := ui.Row().Style(style.Gap(spaceXS), style.Align(style.Center)).Label(locales.PrsLabels())
			if !inline {
				// TODO(mygo 1.0): .Wrap is an attribute now: put s.Wrap(…) in the element's Style, given a signal or a function of the state
				labels.Wrap()
			}
			labels.Children(func() {
				for _, l := range r.Labels {
					labelChip(l)
				}
			})
		}
	})
}

// checkRank orders the checks: what needs looking at first.
func checkRank(s forge.CheckState) int {
	switch s {
	case forge.CheckFailed:
		return 0
	case forge.CheckRunning:
		return 1
	case forge.CheckWaiting:
		return 2
	case forge.CheckCancelled:
		return 3
	case forge.CheckPassed:
		return 4
	}
	return 5
}

// checkKey names a check in the list: two runs of one job, as a workflow
// run for a push and for the pull request, may have one group, name and
// address (none, when the host's is refused), and are told apart by
// their order among those.
type checkKey struct {
	group, name, url string
	n                int
}

// setChecks shows list, the checks in the order listed.
func (rv *prReview) setChecks(list []forge.Check) {
	keys := make([]checkKey, len(list))
	seen := make(map[checkKey]int, len(list))
	for i, ch := range list {
		k := checkKey{group: ch.Group, name: ch.Name, url: ch.URL}
		keys[i] = k
		keys[i].n = seen[k]
		seen[k]++
	}
	rv.checks, rv.checkKeys = list, keys
}

// sortChecks orders list as the page lists it: the failed first, then
// those running and waiting; among those that stand alike the required
// first, then each by its group and name.
func sortChecks(list []forge.Check) []forge.Check {
	out := slices.Clone(list)
	required := func(c forge.Check) int {
		if c.Required {
			return 0
		}
		return 1
	}
	slices.SortStableFunc(out, func(x, y forge.Check) int {
		return cmp.Or(cmp.Compare(checkRank(x.State), checkRank(y.State)), cmp.Compare(required(x), required(y)),
			cmp.Compare(strings.ToLower(x.Group), strings.ToLower(y.Group)), cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)))
	})
	return out
}

// checkMark is the icon of where a check stands, its color and the word
// a message selects it by.
func checkMark(k ink, s forge.CheckState) (*ui.SVG, style.Color, string) {
	g := glyphs()
	switch s {
	case forge.CheckPassed:
		return g.check, k.Success, "passed"
	case forge.CheckFailed:
		return g.x, k.Danger, "failed"
	case forge.CheckRunning:
		return g.dot, k.Warning, "running"
	case forge.CheckWaiting:
		return g.history, k.Muted, "waiting"
	case forge.CheckCancelled:
		return g.x, k.Muted, "cancelled"
	}
	return g.dot, k.Muted, "skipped"
}

// checkTook is how long a check ran, or has run so far; "" for one that
// did not start.
func checkTook(ch forge.Check, now time.Time) string {
	if ch.Started.IsZero() {
		return ""
	}
	end := ch.Ended
	if end.IsZero() {
		if ch.State != forge.CheckRunning {
			return ""
		}
		end = now
	}
	// One skipped ends as it starts.
	d := end.Sub(ch.Started).Round(time.Second)
	if d <= 0 {
		return ""
	}
	return d.String()
}

// prChecks lists the checks of the pull request's latest commit; one
// opens its page in the browser.
func (a *App) prChecks(rv *prReview) {
	c := ui.Current()
	th := c.Theme()
	list := rv.checks
	if len(list) == 0 {
		emptyState(locales.PrsNoChecks())
		return
	}
	now := a.Now()
	open := ""
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if rv.r.ChecksMore {
			ui.Text(locales.PrsChecksMore(kindName(rv.repo.Kind))).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Warning), style.Padding(0, insetX, spaceS, insetX))
		}
		keys := rv.checkKeys
		// Sorted again as they end: the list stays where it is scrolled.
		rv.checkList.Key, rv.checkList.KeepOffset = func(i int) any { return keys[i] }, true
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		ui.List(&rv.checkList, len(list), func(i int) {
			ch := list[i]
			k := plainInk(th)
			icon, col, word := checkMark(k, ch.State)
			row := ui.Row().Style(style.Height(rowHeight), style.Padding(0, insetX), style.Gap(spaceM), style.Align(style.Center), style.Width(style.Fill)).
				Label(locales.PrsCheckRow(redact.Control(ch.Name), locales.PrsCheckState(word)))
			if ch.URL != "" {
				// TODO(mygo 1.0): .Cursor is an attribute now: put s.Cursor(…) in the element's Style, given a signal or a function of the state
				row.Role(ui.RoleButton).Cursor(style.CursorPointer).Tooltip(ch.URL)
				row.ContextMenu(func(m *ui.Menu) {
					if m.Item(locales.PrsOpenInBrowser()).Chosen() {
						open = ch.URL
					}
				})
				// TODO(mygo 1.0): this handler changes open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				row.OnClick(func() {
					open = ch.URL
				})
			}
			row.Children(func() {
				says := locales.PrsCheckState(word)
				// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(icon).Style(style.FontSize(iconMedium), style.TextColor(col)).Label(says).Tooltip(says)
				ui.Text(redact.Control(ch.Name)).Style(style.SingleLine(true), style.Shrink(1)).TruncateMiddle()
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ch.Group != "" {
					// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(redact.Control(ch.Group)).Style(style.FontSize(textSmall), style.TextColor(k.Muted), style.SingleLine(true), style.Shrink(2))
				}
				ui.Spacer()
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ch.Required {
					// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.PrsCheckRequired()).Style(style.FontSize(textSmall), style.TextColor(k.Muted), style.SingleLine(true))
				}
				// Its room is kept for one that did not run, so that what is
				// before it lines up.
				// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(checkTook(ch, now)).Style(style.FontSize(textSmall), style.TextColor(k.Muted), style.SingleLine(true), style.Width(checkTookW), style.TextAlign(style.End))
			})
		}).Label(locales.PrsChecksLabel()).Style(style.Grow(1))
	})
	if open != "" {
		a.openURL = open
	}
}

// checkTookW is the room of a check's time, so that the times line up.
const checkTookW = 72

// eventText says what happened, after who did it.
func eventText(e *forge.Event) string {
	switch e.Kind {
	case forge.EventCommits:
		return locales.PrsEventCommits(len(e.Commits))
	case forge.EventForcePushed:
		return locales.PrsEventForcePushed(redact.Control(e.From), redact.Control(e.Subject))
	case forge.EventMerged:
		return locales.PrsEventState("merged")
	case forge.EventClosed:
		return locales.PrsEventState("closed")
	case forge.EventReopened:
		return locales.PrsEventState("reopened")
	case forge.EventReady:
		return locales.PrsEventState("ready")
	case forge.EventDrafted:
		return locales.PrsEventState("draft")
	case forge.EventReviewRequested:
		return locales.PrsEventReviewRequested(redact.Control(e.Subject))
	case forge.EventLabeled:
		return locales.PrsEventLabeled(len(e.Labels), redact.Control(strings.Join(e.Labels, ", ")))
	case forge.EventUnlabeled:
		return locales.PrsEventUnlabeled(len(e.Labels), redact.Control(strings.Join(e.Labels, ", ")))
	case forge.EventRenamed:
		return locales.PrsEventRenamed(redact.Control(e.From), redact.Control(e.Subject))
	}
	return ""
}

// eventCommits lists the commits an event added, under it.
func eventCommits(e *forge.Event) {
	// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	for _, cm := range e.Commits {
		ui.Row().Key(cm.ID).Style(style.Gap(spaceM)).Children(func() {
			ui.Text(redact.Control(cm.ID)).Style(style.Font("monospace"), style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			ui.Text(redact.Control(cm.Subject)).Style(style.FontSize(textSmall), style.SingleLine(true), style.Shrink(1)).Selectable()
		})
	}
}

// webLink reports an address a link in a comment may send the browser
// to: a page, with no user name in it.
func webLink(dest string) bool {
	u, err := url.Parse(dest)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.User == nil && u.Opaque == "" && u.Hostname() != ""
}

// markdownOptions are how the review shows what was written in Markdown:
// links open in the browser, and on GitHub a mention and a reference to
// an issue or a pull request are links to their pages. Pictures are not
// fetched: they show as their descriptions.
func (a *App) markdownOptions(rv *prReview) *markdown.Options {
	if rv.md != nil {
		return rv.md
	}
	repo := rv.repo
	site := strings.TrimSuffix(repo.Web(), "/"+repo.Path)
	rv.md = &markdown.Options{
		Theme: commentTheme(),
		OnLink: func(dest string) {
			if webLink(dest) {
				a.openURL = dest
			}
		},
		Resolve: func(in parser.Inline) (string, bool) {
			if repo.Kind != forge.GitHub {
				return "", false
			}
			switch in.Kind {
			case parser.Mention:
				// A team's page is under its organization's.
				if login := in.Login(); login != "" && !strings.Contains(login, "/") {
					return site + "/" + login, true
				}
			case parser.Reference:
				// GitHub sends an issue's address to the pull request of
				// that number.
				if path, n := in.Ref(); n > 0 {
					if path == "" {
						path = repo.Path
					}
					return site + "/" + path + "/issues/" + strconv.Itoa(n), true
				}
			}
			return "", false
		},
	}
	return rv.md
}
