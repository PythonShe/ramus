package ui

import (
	"cmp"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
func mergeText(r *forge.Review) (string, s.Color) {
	base := redact.Control(r.Base)
	switch r.Mergeable {
	case forge.MergeReady:
		return locales.PrsMergeable("ready", base), s.Palette.Success
	case forge.MergeConflicts:
		return locales.PrsMergeable("conflicts", base), s.Palette.Danger
	case forge.MergeBehind:
		return locales.PrsMergeable("behind", base), s.Palette.Warning
	case forge.MergeBlocked:
		return locales.PrsMergeable("blocked", base), s.Palette.TextMuted
	case forge.MergeUnstable:
		return locales.PrsMergeable("unstable", base), s.Palette.Warning
	}
	return "", s.Color{}
}

// labelColor is a label's color, as six hex digits; ok is false for none.
func labelColor(hex string) (col s.Color, ok bool) {
	if len(hex) != 6 {
		return s.Color{}, false
	}
	n, err := strconv.ParseUint(hex, 16, 32)
	if err != nil {
		return s.Color{}, false
	}
	return s.RGB(uint8(n>>16), uint8(n>>8), uint8(n)), true
}

// labelChip shows a label of a pull request: its name on a wash of its
// color, with a dot of the color itself, which a wash alone loses for
// the pale ones.
func labelChip(l forge.Label) {
	name := redact.Control(l.Name)
	col, ok := labelColor(l.Color)
	if !ok {
		col = s.Palette.TextMuted
	}
	ui.Row().Style(s.Gap(spaceXS), s.Align(s.Center), s.Padding(1, spaceS), s.Radius(radiusSmall), s.Background(col.Alpha(0.16))).Tooltip(name).Children(func() {
		ui.Box().Style(s.Width(labelDot), s.Height(labelDot), s.Radius(labelDot/2), s.Background(col))
		ui.Text(name).Style(s.FontSize(textCaption), s.SingleLine(true), s.MaxWidth(refChipMax)).TruncateMiddle()
	})
}

// labelDot is the side of the dot of a label's color.
const labelDot = 7

// reviewerMark is the icon of a reviewer's latest verdict, its color and
// the word a message selects it by.
func reviewerMark(st forge.ReviewState) (*ui.SVG, s.Color, string) {
	g := glyphs()
	switch st {
	case forge.ReviewApproved:
		return g.check, s.Palette.Success, "approved"
	case forge.ReviewChangesRequested:
		return g.x, s.Palette.Danger, "changes"
	case forge.ReviewCommented:
		return g.dot, s.Palette.TextMuted, "commented"
	case forge.ReviewDismissed:
		return g.dot, s.Palette.TextMuted, "dismissed"
	}
	return g.history, s.Palette.Warning, "awaited"
}

// prPeople is the row under a pull request's title of its labels, its
// reviewers, each with their latest verdict, and those it is assigned
// to; nothing when it has none. A pane with room to spare has them
// beside the tabs instead, on one line (inline), and beside the
// conversation (prAside).
func prPeople(r *forge.Review, inline bool) {
	if len(r.Labels) == 0 && len(r.Reviewers) == 0 && len(r.Assignees) == 0 {
		return
	}
	caption := func(text string) {
		ui.Text(text).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
	}
	row := ui.Row().Style(s.Gap(spaceM), s.Align(s.Center))
	if inline {
		// What does not fit is cut: a second line would move the tabs.
		row.Style(s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip))
	} else {
		row.Style(s.Padding(0, insetX, spaceXS, insetX), s.Wrap(true), s.Width(s.Fill))
	}
	row.Children(func() {
		if len(r.Reviewers) > 0 {
			ui.Row().Style(s.Gap(spaceS), s.Align(s.Center)).Label(locales.PrsReviewers()).Children(func() {
				caption(locales.PrsReviewers())
				for _, rv := range r.Reviewers {
					icon, col, word := reviewerMark(rv.State)
					says := locales.PrsReviewer(redact.Control(rv.Name), word)
					ui.Row().Style(s.Gap(space2XS), s.Align(s.Center)).Label(says).Tooltip(says).Children(func() {
						ui.Icon(icon).Style(s.FontSize(iconSmall), s.TextColor(col))
						ui.Text(redact.Control(rv.Name)).Style(s.FontSize(textSmall), s.SingleLine(true))
					})
				}
			})
		}
		if len(r.Assignees) > 0 {
			ui.Row().Style(s.Gap(spaceS), s.Align(s.Center)).Children(func() {
				caption(locales.PrsAssignees())
				ui.Text(redact.Control(strings.Join(r.Assignees, ", "))).Style(s.FontSize(textSmall), s.SingleLine(true))
			})
		}
		if len(r.Labels) > 0 {
			labels := ui.Row().Style(s.Gap(spaceXS), s.Align(s.Center)).Label(locales.PrsLabels())
			if !inline {
				labels.Style(s.Wrap(true))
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
func checkMark(k ink, st forge.CheckState) (*ui.SVG, func() s.Color, string) {
	g := glyphs()
	switch st {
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

// checkRow is a check as its row shows it.
type checkRow struct {
	key checkKey
	ch  forge.Check
}

// prChecks lists the checks of the pull request's latest commit; one
// opens its page in the browser.
func (a *App) prChecks(rv *prReview) {
	ui.Show(a.when(func() bool { return len(rv.checks) == 0 }), func() {
		emptyState(locales.PrsNoChecks())
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Show(a.when(func() bool { return rv.r.ChecksMore }), func() {
				ui.Text(locales.PrsChecksMore(kindName(rv.repo.Kind))).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning), s.Padding(0, insetX, spaceS, insetX))
			})
			rows := func() []checkRow {
				rs := make([]checkRow, len(rv.checks))
				for i, ch := range rv.checks {
					rs[i] = checkRow{rv.checkKeys[i], ch}
				}
				return rs
			}
			// Sorted again as they end: a row keeps its key, and the list
			// stays on its rows.
			key := func(r checkRow) checkKey { return r.key }
			items := live(a, rows)
			list := ui.List(items, key, func(r checkRow, _ ui.ListRow) {
				ch := r.ch
				k := plainInk()
				icon, col, word := checkMark(k, ch.State)
				row := ui.Row().Style(s.Height(rowHeight), s.Padding(0, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill)).
					Label(locales.PrsCheckRow(redact.Control(ch.Name), locales.PrsCheckState(word)))
				if ch.URL != "" {
					row.Role(ui.RoleButton).Style(s.Cursor(s.CursorPointer)).Tooltip(ch.URL)
					row.ContextMenu(func(m *ui.Menu) {
						m.Item(locales.PrsOpenInBrowser()).OnClick(a.on(func() { a.openURL = ch.URL }))
					})
					row.OnClick(a.on(func() { a.openURL = ch.URL }))
				}
				row.Children(func() {
					says := locales.PrsCheckState(word)
					ui.Icon(icon).Style(s.FontSize(iconMedium), s.TextColor(col)).Label(says).Tooltip(says)
					ui.Text(redact.Control(ch.Name)).Style(s.SingleLine(true), s.Shrink(1)).TruncateMiddle()
					if ch.Group != "" {
						ui.Text(redact.Control(ch.Group)).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true), s.Shrink(2))
					}
					ui.Spacer()
					if ch.Required {
						ui.Text(locales.PrsCheckRequired()).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true))
					}
					// Its room is kept for one that did not run, so that what is
					// before it lines up.
					ui.Text(func() string { return checkTook(ch, a.clock()) }).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true), s.Width(checkTookW), s.TextAlign(s.End))
				})
			}).Label(locales.PrsChecksLabel()).Style(s.Grow(1))
			// Failed ones sort first: a list showing its top shows them.
			keepTop(list, items)
			rv.checksShown = rowsShown(list, rows, key)
		})
	})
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
	for _, cm := range e.Commits {
		ui.Row().Style(s.Gap(spaceM)).Children(func() {
			ui.Text(redact.Control(cm.ID)).Style(s.Font("monospace"), s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			ui.Text(redact.Control(cm.Subject)).Style(s.FontSize(textSmall), s.SingleLine(true), s.Shrink(1)).Selectable()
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
		// Always true: a link answered false mygo opens itself, by a
		// looser rule than webLink's.
		OnLink: func(dest string) bool {
			if webLink(dest) {
				a.openURL = dest
				a.changed()
			}
			return true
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
