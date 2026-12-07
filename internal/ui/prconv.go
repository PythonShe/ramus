package ui

import (
	"context"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"

	"ramus/internal/forge"
	"ramus/internal/git/redact"
	"ramus/locales"
)

const (
	// convMaxW is the measure of a conversation: lines the width of a
	// wide window are not read, they are followed with a finger. What a
	// pane has past it goes to the details beside (prAside) and to the
	// margins, the conversation in the middle of its room.
	convMaxW = 860
	// convAsideMin is the pane from which the details stand beside the
	// conversation, and asideMinW to asideMaxW the room they take, a
	// share (asideShare) of the pane's.
	convAsideMin         = 900
	asideMinW, asideMaxW = 260, 340
	asideShare           = 0.24
	// asideChecks bounds the checks listed beside the conversation: the
	// ones to look at, the others counted.
	asideChecks = 6
	// convMark is the picture of who wrote a comment, and the room of
	// the icon of what happened between two.
	convMark = 20
)

// commentTheme is how a comment's Markdown looks: text of the size of
// the app's, with headings that head a comment rather than a page.
func commentTheme() *markdown.Theme {
	th := &markdown.Theme{FontSize: noteBodySize}
	for i, size := range [6]float32{1.3, 1.2, 1.1, 1, 1, 1} {
		th.Headings[i] = markdown.HeadingStyle{Size: size, Top: 1, Bottom: 0.4}
	}
	return th
}

const (
	// commentNow is the longest comment read into its parts at once, on
	// the main thread; a longer one, which a host may hold up to a mebibyte of, is
	// read in the background and shown once it is.
	commentNow = 16 << 10
	// commentBudget bounds the comments kept read, counted twice over:
	// their text and their parts.
	commentBudget = 32 << 20
)

// readComment is a comment read into what is shown of it (commentParts).
type readComment struct {
	parts []*commentPart
	// empty is a comment with nothing to show once its page's hidden
	// text is out (shownBody).
	empty bool
	// ready is false while it is read in the background.
	ready bool
}

// readComments are the comments of a review read into their parts, by
// their text as the host holds it: a read again, after a refresh or a
// write, reads only those that are new.
type readComments struct {
	m     map[string]*readComment
	bytes int
}

// keep drops the comments r no longer has.
func (rc *readComments) keep(r *forge.Review) {
	if len(rc.m) == 0 {
		return
	}
	has := map[string]bool{r.Body: true}
	for _, c := range r.Comments {
		has[c.Body] = true
	}
	for _, s := range r.Reviews {
		has[s.Body] = true
	}
	for _, th := range r.Threads {
		for _, c := range th.Comments {
			has[c.Body] = true
		}
	}
	for body := range rc.m {
		if !has[body] {
			delete(rc.m, body)
			rc.bytes -= 2 * len(body)
		}
	}
}

// comment is body, a comment as the host holds it, read into its parts:
// at once when it is short, in the background when not, not ready then.
func (a *App) comment(t *tab, rv *prReview, body string) *readComment {
	rc := &rv.bodies
	if p := rc.m[body]; p != nil {
		return p
	}
	if rc.m == nil || rc.bytes+2*len(body) > commentBudget {
		rc.m, rc.bytes = map[string]*readComment{}, 0
	}
	p := &readComment{}
	rc.m[body] = p
	rc.bytes += 2 * len(body)
	image := locales.PrsImage()
	read := func() (parts []*commentPart, empty bool) {
		shown := shownBody(body)
		return commentParts(shown, image), shown == ""
	}
	if len(body) <= commentNow {
		p.parts, p.empty = read()
		p.ready = true
		return p
	}
	update := a.Update
	a.goWork(t, func() {
		parts, empty := read()
		update(func() { p.parts, p.empty, p.ready = parts, empty, true })
	})
	return p
}

// commentBody shows p, a description or a comment, as its Markdown
// reads; id is the entry it is in and key what tells it from the others
// there, for the folds it has.
func (a *App) commentBody(rv *prReview, id, key string, p *readComment) {
	// Its parts are read once, at once or in the background.
	ui.Show(a.when(func() bool { return p.ready }), func() { a.commentPartsView(rv, id, key, p.parts) })
}

func (a *App) commentPartsView(rv *prReview, id, key string, parts []*commentPart) {
	ui.Column().Style(s.Width(s.Fill), s.Gap(spaceM)).Children(func() {
		for i, p := range parts {
			k := key + "/" + strconv.Itoa(i)
			if !p.fold {
				markdown.View(p.md, a.markdownOptions(rv)).Style(s.Width(s.Fill))
				continue
			}
			open := rv.folds[id][k]
			if open == nil {
				if rv.folds == nil {
					rv.folds = map[string]map[string]*bool{}
				}
				if rv.folds[id] == nil {
					rv.folds[id] = map[string]*bool{}
				}
				open = new(bool)
				*open = p.open
				rv.folds[id][k] = open
			}
			summary := p.summary
			if summary == "" {
				summary = locales.PrsFold()
			}
			ui.Collapsible(summary, field(a, open), func() { a.commentPartsView(rv, id, k, p.parts) }).Style(s.Width(s.Fill))
		}
	})
}

// card reports an entry with words of its own, shown as a card; the
// others, what happened and verdicts without a word, are a line.
func (e *prEvent) card(first bool) bool {
	return first || e.thread != nil || e.event == nil && strings.TrimSpace(e.body) != ""
}

// mark is the icon of an entry that is a line, and its color.
func (e *prEvent) mark() (*ui.SVG, s.Color) {
	g := glyphs()
	if e.event == nil {
		switch e.state {
		case forge.ReviewApproved:
			return g.check, s.Palette.Success
		case forge.ReviewChangesRequested:
			return g.x, s.Palette.Danger
		}
		return g.eye, s.Palette.TextMuted
	}
	switch e.event.Kind {
	case forge.EventCommits:
		return g.history, s.Palette.TextMuted
	case forge.EventForcePushed:
		return g.arrowUp, s.Palette.TextMuted
	case forge.EventMerged:
		return g.pullRequest, s.Palette.Success
	case forge.EventClosed:
		return g.x, s.Palette.Danger
	case forge.EventReopened:
		return g.refresh, s.Palette.Success
	case forge.EventReady:
		return g.eye, s.Palette.TextMuted
	case forge.EventReviewRequested:
		return g.personAdd, s.Palette.TextMuted
	case forge.EventLabeled, forge.EventUnlabeled:
		return g.tag, s.Palette.TextMuted
	}
	return g.dot, s.Palette.TextMuted
}

// whatColor colors what an entry says it is: a verdict in its color.
func (e *prEvent) whatColor() s.Color {
	switch e.state {
	case forge.ReviewApproved:
		return s.Palette.Success
	case forge.ReviewChangesRequested:
		return s.Palette.Danger
	}
	return s.Palette.TextMuted
}

// asideW is the room of the details beside the conversation: 0 in a
// pane too narrow for both, and for a pull request with none.
func (rv *prReview) asideW() float32 {
	r := &rv.r
	if rv.paneW < convAsideMin || len(r.Labels)+len(r.Reviewers)+len(r.Assignees)+len(rv.checks) == 0 {
		return 0
	}
	return min(max(rv.paneW*asideShare, asideMinW), asideMaxW)
}

// convKey tells an entry of the conversation from the others: its id,
// as long as the host has it, and its place among those of the same id,
// as what happened between the words, which have none.
type convKey struct {
	id string
	n  int
}

// convRow is an entry of the conversation as its list shows it.
type convRow struct {
	key   convKey
	e     prEvent
	first bool
}

// convRows are the entries of the conversation, keyed.
func convRows(ev []prEvent) []convRow {
	rows := make([]convRow, len(ev))
	seen := map[string]int{}
	for i, e := range ev {
		k := convKey{id: e.id, n: seen[e.id]}
		seen[e.id]++
		rows[i] = convRow{key: k, e: e, first: i == 0}
	}
	return rows
}

func (a *App) prConversation(t *tab, rv *prReview) {
	// measured holds what is read to its measure, in the middle of the
	// room it has.
	measured := func(pad [4]float32, gap float32, fn func()) ui.Element {
		return ui.Column().Style(s.Width(s.Fill), s.Padding(pad[0], pad[1], pad[2], pad[3]), s.Align(s.Center)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.MaxWidth(convMaxW), s.Gap(gap)).Children(fn)
		})
	}
	// The line the conversation scrolls under, and the one between it
	// and the details starts from.
	ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(s.Palette.Border))
	// Grow, not Fill: the page's header is above it, and all the height
	// would push the comment being written out of the window.
	ui.Row().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
			// The rows are made again as the conversation is.
			var (
				of   []prEvent
				rows []convRow
			)
			items := live(a, func() []convRow {
				if ev := rv.timeline(); len(ev) != len(of) || len(ev) > 0 && &ev[0] != &of[0] {
					of, rows = ev, convRows(ev)
				}
				return rows
			})
			ui.List(items, func(r convRow) convKey { return r.key }, func(r convRow, _ ui.ListRow) {
				e := &r.e
				top := float32(spaceS)
				if r.first {
					top = spaceM
				}
				measured([4]float32{top, insetX, spaceS, insetX}, 0, func() {
					if e.card(r.first) {
						a.convCard(t, rv, e)
					} else {
						a.convLine(e)
					}
				})
			}).RowLabel(func(r convRow) string { return r.e.author + ", " + r.e.what }).
				Label(locales.PrsConversationLabel()).Style(s.Grow(1), s.MinHeight(0))
			ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(s.Palette.Border))
			measured([4]float32{spaceM, insetX, spaceM, insetX}, spaceS, func() {
				ui.TextArea(field(a, &rv.comment)).Placeholder(locales.PrsCommentPlaceholder()).Lines(2, 8).Label(locales.PrsCommentPlaceholder()).Style(s.Width(s.Fill))
				ui.Row().Style(s.Width(s.Fill)).Children(func() {
					ui.Spacer()
					ui.Button(locales.PrsAddComment()).Disabled(a.when(func() bool { return strings.TrimSpace(rv.comment) == "" || rv.busy() })).OnClick(a.on(func() {
						body := strings.TrimSpace(rv.comment)
						if body == "" || rv.busy() {
							return
						}
						a.prSend(t, rv, func(ctx context.Context, cl *forge.CLI) error { return cl.AddComment(ctx, rv.repo, rv.n, body) },
							func() { rv.comment = "" })
					}))
				})
			}).Style(s.NoShrink(true))
		})
		ui.Show(a.when(func() bool { return rv.asideW() > 0 }), func() {
			ui.Box().Style(s.Width(1), s.Height(s.Fill), s.Background(s.Palette.Border))
			a.prAside(t, rv)
		})
	})
}

// prAside is what a wide pane has beside the conversation, where a
// narrow one has a row under the title: who reviews the pull request,
// each with their latest verdict, whom it is assigned to, its labels,
// and the checks to look at.
func (a *App) prAside(t *tab, rv *prReview) {
	r := &rv.r
	section := func(title string, fn func()) {
		ui.Column().Style(s.Width(s.Fill), s.Gap(spaceS)).Children(func() {
			ui.Text(title).Style(s.FontSize(textSmall), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			fn()
		})
	}
	person := func(name string, tail func()) {
		a.avatar(t, name, name, asideMark)
		ui.Text(name).Style(s.SingleLine(true), s.Shrink(1)).TruncateMiddle()
		ui.Spacer()
		if tail != nil {
			tail()
		}
	}
	ui.ScrollView().Style(s.Width(live(a, rv.asideW)), s.NoShrink(true), s.Height(s.Fill)).Children(func() {
		// Made again as the pull request is read again.
		ui.DynamicOn(live(a, func() int { return rv.got }), func(int) {
			ui.Column().Style(s.Width(s.Fill), s.Padding(spaceM, insetX, spaceL, insetX), s.Gap(spaceL+spaceXS)).Children(func() {
				if len(r.Reviewers) > 0 {
					section(locales.PrsReviewers(), func() {
						for _, who := range r.Reviewers {
							icon, col, word := reviewerMark(who.State)
							name := redact.Control(who.Name)
							says := locales.PrsReviewer(name, word)
							ui.Row().Style(s.Width(s.Fill), s.Gap(spaceM), s.Align(s.Center)).
								Label(says).Tooltip(says).Children(func() {
								person(name, func() {
									ui.Icon(icon).Style(s.FontSize(iconMedium), s.TextColor(col))
								})
							})
						}
					})
				}
				if len(r.Assignees) > 0 {
					section(locales.PrsAssignees(), func() {
						for _, who := range r.Assignees {
							ui.Row().Style(s.Width(s.Fill), s.Gap(spaceM), s.Align(s.Center)).Children(func() { person(redact.Control(who), nil) })
						}
					})
				}
				if len(r.Labels) > 0 {
					section(locales.PrsLabels(), func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(spaceXS), s.Wrap(true), s.Align(s.Center)).Children(func() {
							for _, l := range r.Labels {
								labelChip(l)
							}
						})
					})
				}
				if len(rv.checks) > 0 {
					section(locales.PrsChecksLabel(), func() { a.asideChecks(rv) })
				}
			})
		})
	})
}

// asideMark is the picture of a person beside the conversation.
const asideMark = 18

// asideChecks lists, beside the conversation, the checks that did not
// pass, and counts the others; the counts lead to the page of them all,
// and a check clicked to its page.
func (a *App) asideChecks(rv *prReview) {
	k := plainInk()
	line := func(icon *ui.SVG, col func() s.Color, text, says, tip string) ui.Element {
		row := ui.Row().Style(s.Width(s.Fill), s.Gap(spaceM), s.Align(s.Center), s.Cursor(s.CursorPointer)).Label(says).Role(ui.RoleButton)
		if tip != "" {
			row.Tooltip(tip)
		}
		return row.Children(func() {
			ui.Box().Style(s.Width(asideMark), s.Height(asideMark), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Icon(icon).Style(s.FontSize(iconMedium), s.TextColor(col))
			})
			ui.Text(text).Style(s.SingleLine(true), s.Shrink(1)).TruncateMiddle()
		})
	}
	// They are sorted: those to look at first, then the passed.
	listed, passed, skipped := 0, 0, 0
	for _, ch := range rv.checks {
		switch rank := checkRank(ch.State); {
		case ch.State == forge.CheckPassed:
			passed++
			continue
		case rank > checkRank(forge.CheckPassed):
			skipped++
			continue
		case listed == asideChecks:
			continue
		}
		listed++
		icon, col, word := checkMark(k, ch.State)
		name := redact.Control(ch.Name)
		line(icon, col, name, locales.PrsCheckRow(name, locales.PrsCheckState(word)), ch.URL).OnClick(a.on(func() {
			if ch.URL != "" {
				a.openURL = ch.URL
			} else {
				rv.page = 2
			}
		}))
	}
	g := glyphs()
	// Each count leads to the page of all the checks.
	count := func(icon *ui.SVG, col func() s.Color, n int, says string) {
		if n > 0 {
			line(icon, col, says, says, "").OnClick(a.on(func() { rv.page = 2 }))
		}
	}
	rest := len(rv.checks) - listed - passed - skipped
	count(g.dot, k.Muted, rest, locales.PrsChecksRest(rest))
	count(g.check, k.Success, passed, locales.PrsChecksPassed(passed))
	count(g.dot, k.Muted, skipped, locales.PrsChecksSkipped(skipped))
}

// convCard is an entry with words: who wrote it and when on a strip, and
// under it what they wrote, or the comments of a thread.
func (a *App) convCard(t *tab, rv *prReview, e *prEvent) {
	ui.Column().Style(s.Width(s.Fill), s.BorderWidth(1), s.BorderColor(s.Palette.Border), s.Radius(radiusControl), s.Overflow(s.Clip)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Padding(spaceS, spaceL), s.Gap(spaceM), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
			a.avatar(t, e.author, e.author, convMark)
			ui.Text(e.author).Style(s.FontWeight(s.Bold), s.FontSize(textSmall), s.SingleLine(true), s.NoShrink(true))
			ui.Text(e.what).Style(s.FontSize(textSmall), s.TextColor(e.whatColor()), s.SingleLine(true), s.Shrink(1)).TruncateMiddle()
			ui.Spacer()
			ui.Text(func() string { return ago(a.clock(), e.at) }).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true))
		})
		ui.Box().Style(s.Height(1), s.Width(s.Fill), s.Background(s.Palette.Border))
		ui.Column().Style(s.Width(s.Fill), s.Padding(spaceL), s.Gap(spaceL)).Children(func() {
			if e.thread != nil {
				for n, cm := range e.thread.Comments {
					ui.Column().Style(s.Width(s.Fill), s.Gap(spaceXS)).Children(func() {
						// The first is whose the card says it is.
						if n > 0 {
							a.commentHead(cm.Author, cm.At)
						}
						// One the host gave no id is told by its place.
						key := cm.ID
						if key == "" {
							key = strconv.Itoa(n)
						}
						a.commentBody(rv, e.id, key, a.comment(t, rv, cm.Body))
					})
				}
				return
			}
			// One still being read is not said to be empty.
			p := a.comment(t, rv, e.body)
			ui.Show(a.when(func() bool { return !p.ready || !p.empty }), func() {
				a.commentBody(rv, e.id, "", p)
			}, func() {
				ui.Text(locales.PrsNoDescription()).Style(s.FontSize(noteBodySize), s.TextColor(s.Palette.TextMuted))
			})
		})
	})
}

// convLine is an entry without words: an icon, who did what, and when,
// with the commits an event added under it.
func (a *App) convLine(e *prEvent) {
	icon, col := e.mark()
	// Its icon stands under the pictures of the cards around it.
	ui.Column().Style(s.Width(s.Fill), s.Padding(0, spaceL+1), s.Gap(space2XS)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(spaceM), s.Align(s.Start)).Children(func() {
			ui.Box().Style(s.Width(convMark), s.Height(convMark), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Icon(icon).Style(s.FontSize(iconMedium), s.TextColor(col))
			})
			ui.RichText(func() {
				ui.Text(e.author).Style(s.FontSize(textSmall), s.FontWeight(600), s.TextColor(s.Palette.Text))
				ui.Text(" "+e.what).Style(s.FontSize(textSmall), s.TextColor(e.whatColor()))
			}).Style(s.Grow(1), s.Shrink(1), s.Padding(space2XS, 0))
			ui.Text(func() string { return ago(a.clock(), e.at) }).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.NoShrink(true), s.Padding(space2XS, 0))
		})
		if e.event != nil && len(e.event.Commits) > 0 {
			ui.Column().Style(s.Width(s.Fill), s.Padding(0, 0, 0, convMark+spaceM)).Children(func() { eventCommits(e.event) })
		}
	})
}
