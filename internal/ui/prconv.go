package ui

import (
	"context"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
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
	// commentNow is the longest comment read into its parts within a
	// frame; a longer one, which a host may hold up to a mebibyte of, is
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
	a.commentPartsView(rv, id, key, p.parts)
}

func (a *App) commentPartsView(rv *prReview, id, key string, parts []*commentPart) {
	ui.Column().Style(style.Width(style.Fill), style.Gap(spaceM)).Children(func() {
		for i, p := range parts {
			k := key + "/" + strconv.Itoa(i)
			if !p.fold {
				// TODO(mygo 1.0): View no longer takes a context: give the key to the element it makes with .Key
				markdown.View(p.md, a.markdownOptions(rv)).FillWidth()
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
			ui.Collapsible(summary, open, func() { a.commentPartsView(rv, id, k, p.parts) }).Key(k).Style(style.Width(style.Fill))
		}
	})
}

// card reports an entry with words of its own, shown as a card; the
// others, what happened and verdicts without a word, are a line.
func (e *prEvent) card(first bool) bool {
	return first || e.thread != nil || e.event == nil && strings.TrimSpace(e.body) != ""
}

// mark is the icon of an entry that is a line, and its color.
func (e *prEvent) mark(th *ui.Theme) (*ui.SVG, style.Color) {
	g := glyphs()
	if e.event == nil {
		switch e.state {
		case forge.ReviewApproved:
			return g.check, th.Success
		case forge.ReviewChangesRequested:
			return g.x, th.Danger
		}
		return g.eye, th.TextMuted
	}
	switch e.event.Kind {
	case forge.EventCommits:
		return g.history, th.TextMuted
	case forge.EventForcePushed:
		return g.arrowUp, th.TextMuted
	case forge.EventMerged:
		return g.pullRequest, th.Success
	case forge.EventClosed:
		return g.x, th.Danger
	case forge.EventReopened:
		return g.refresh, th.Success
	case forge.EventReady:
		return g.eye, th.TextMuted
	case forge.EventReviewRequested:
		return g.personAdd, th.TextMuted
	case forge.EventLabeled, forge.EventUnlabeled:
		return g.tag, th.TextMuted
	}
	return g.dot, th.TextMuted
}

// whatColor colors what an entry says it is: a verdict in its color.
func (e *prEvent) whatColor(th *ui.Theme) style.Color {
	switch e.state {
	case forge.ReviewApproved:
		return th.Success
	case forge.ReviewChangesRequested:
		return th.Danger
	}
	return th.TextMuted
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

func (a *App) prConversation(t *tab, rv *prReview) {
	ev := rv.timeline()
	side := rv.asideW()
	// measured holds what is read to its measure, in the middle of the
	// room it has.
	measured := func(pad [4]float32, gap float32, fn func()) ui.Element {
		// TODO(mygo 1.0): .Padding(pad[0]) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Padding(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		return ui.Column().Style(style.Width(style.Fill), style.Padding(pad[0], pad[1], pad[2], pad[3]), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Width(style.Fill), style.MaxWidth(convMaxW), style.Gap(gap)).Children(fn)
		})
	}
	// The line the conversation scrolls under, and the one between it
	// and the details starts from.
	ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(style.Palette.Border))
	// Grow, not Fill: the page's header is above it, and all the height
	// would push the comment being written out of the window.
	ui.Row().Style(style.Width(style.Fill), style.Grow(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Height(style.Fill)).Children(func() {
			rv.conv.Label = func(i int) string { return ev[i].author + ", " + ev[i].what }
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			ui.List(&rv.conv, len(ev), func(i int) {
				e := &ev[i]
				top := float32(spaceS)
				if i == 0 {
					top = spaceM
				}
				measured([4]float32{top, insetX, spaceS, insetX}, 0, func() {
					if e.card(i == 0) {
						a.convCard(t, rv, e)
					} else {
						a.convLine(e)
					}
				})
			}).Label(locales.PrsConversationLabel()).Style(style.Grow(1), style.MinHeight(0))
			ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(style.Palette.Border))
			measured([4]float32{spaceM, insetX, spaceM, insetX}, spaceS, func() {
				// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep rv.comment in a *ui.Signal and pass it
				ui.TextArea(&rv.comment).Placeholder(locales.PrsCommentPlaceholder()).Lines(2, 8).Label(locales.PrsCommentPlaceholder()).Style(style.Width(style.Fill))
				body := strings.TrimSpace(rv.comment)
				ui.Row().Style(style.Width(style.Fill)).Children(func() {
					ui.Spacer()
					ui.Button(locales.PrsAddComment()).Disabled(body == "" || rv.busy()).OnClick(func() {
						a.prSend(t, rv, func(ctx context.Context, cl *forge.CLI) error { return cl.AddComment(ctx, rv.repo, rv.n, body) },
							func() { rv.comment = "" })
					})
				})
			}).Shrink(0)
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if side > 0 {
			ui.Box().Style(style.Width(1), style.Height(style.Fill), style.Background(style.Palette.Border))
			a.prAside(t, rv, side)
		}
	})
}

// prAside is what a wide pane has beside the conversation, where a
// narrow one has a row under the title: who reviews the pull request,
// each with their latest verdict, whom it is assigned to, its labels,
// and the checks to look at.
func (a *App) prAside(t *tab, rv *prReview, w float32) {
	c := ui.Current()
	th := c.Theme()
	r := &rv.r
	open := ""
	section := func(title string, fn func()) {
		ui.Column().Style(style.Width(style.Fill), style.Gap(spaceS)).Children(func() {
			ui.Text(title).Style(style.FontSize(textSmall), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			fn()
		})
	}
	person := func(name string, tail func()) {
		a.avatar(t, name, name, asideMark)
		ui.Text(name).Style(style.SingleLine(true), style.Shrink(1)).TruncateMiddle()
		ui.Spacer()
		if tail != nil {
			tail()
		}
	}
	ui.ScrollView().Style(style.Width(w), style.NoShrink(true), style.Height(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Padding(spaceM, insetX, spaceL, insetX), style.Gap(spaceL+spaceXS)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(r.Reviewers) > 0 {
				section(locales.PrsReviewers(), func() {
					for _, who := range r.Reviewers {
						icon, col, word := reviewerMark(th, who.State)
						name := redact.Control(who.Name)
						says := locales.PrsReviewer(name, word)
						// A team may have the name of a user who reviewed.
						ui.Row().Key(forge.Reviewer{Name: who.Name, Team: who.Team}).Style(style.Width(style.Fill), style.Gap(spaceM), style.Align(style.Center)).
							Label(says).Tooltip(says).Children(func() {
							person(name, func() {
								// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
								ui.Icon(icon).Style(style.FontSize(iconMedium), style.TextColor(col))
							})
						})
					}
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(r.Assignees) > 0 {
				section(locales.PrsAssignees(), func() {
					for _, who := range r.Assignees {
						ui.Row().Key(who).Style(style.Width(style.Fill), style.Gap(spaceM), style.Align(style.Center)).Children(func() { person(redact.Control(who), nil) })
					}
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(r.Labels) > 0 {
				section(locales.PrsLabels(), func() {
					ui.Row().Style(style.Width(style.Fill), style.Gap(spaceXS), style.Wrap(true), style.Align(style.Center)).Children(func() {
						for _, l := range r.Labels {
							labelChip(l)
						}
					})
				})
			}
			if len(rv.checks) > 0 {
				section(locales.PrsChecksLabel(), func() { open = a.asideChecks(rv) })
			}
		})
	})
	if open != "" {
		a.openURL = open
	}
}

// asideMark is the picture of a person beside the conversation.
const asideMark = 18

// asideChecks lists, beside the conversation, the checks that did not
// pass, and counts the others; the counts lead to the page of them all.
// It returns the page of the check that was clicked.
func (a *App) asideChecks(rv *prReview) (open string) {
	c := ui.Current()
	th := c.Theme()
	k := plainInk(th)
	line := func(key any, icon *ui.SVG, col style.Color, text, says, tip string) ui.Element {
		row := ui.Row().Key(key).Style(style.Width(style.Fill), style.Gap(spaceM), style.Align(style.Center), style.Cursor(style.CursorPointer)).Label(says).Role(ui.RoleButton)
		if tip != "" {
			row.Tooltip(tip)
		}
		return row.Children(func() {
			ui.Box().Size(asideMark, asideMark).Style(style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				ui.Icon(icon).Style(style.FontSize(iconMedium), style.TextColor(col))
			})
			ui.Text(text).Style(style.SingleLine(true), style.Shrink(1)).TruncateMiddle()
		})
	}
	// They are sorted: those to look at first, then the passed.
	listed, passed, skipped := 0, 0, 0
	for i, ch := range rv.checks {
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
		row := line(i, icon, col, name, locales.PrsCheckRow(name, locales.PrsCheckState(word)), ch.URL)
		if row.Clicked() {
			if ch.URL != "" {
				open = ch.URL
			} else {
				rv.page = 2
			}
		}
	}
	g := glyphs()
	// Each count leads to the page of all the checks.
	count := func(key string, icon *ui.SVG, col style.Color, n int, says string) {
		if n > 0 && line(key, icon, col, says, says, "").Clicked() {
			rv.page = 2
		}
	}
	rest := len(rv.checks) - listed - passed - skipped
	count("rest", g.dot, k.Muted, rest, locales.PrsChecksRest(rest))
	count("passed", g.check, k.Success, passed, locales.PrsChecksPassed(passed))
	count("skipped", g.dot, k.Muted, skipped, locales.PrsChecksSkipped(skipped))
	return open
}

// convCard is an entry with words: who wrote it and when on a strip, and
// under it what they wrote, or the comments of a thread.
func (a *App) convCard(t *tab, rv *prReview, e *prEvent) {
	c := ui.Current()
	th := c.Theme()
	now := a.Now()
	ui.Column().Style(style.Width(style.Fill), style.BorderWidth(1), style.BorderColor(style.Palette.Border), style.Radius(th.Radius), style.Overflow(style.Clip)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Padding(spaceS, spaceL), style.Gap(spaceM), style.Align(style.Center), style.Background(style.Palette.Surface)).Children(func() {
			a.avatar(t, e.author, e.author, convMark)
			ui.Text(e.author).Style(style.FontWeight(style.Bold), style.FontSize(textSmall), style.SingleLine(true), style.NoShrink(true))
			// TODO(mygo 1.0): .TextColor(e.whatColor(th)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(e.what).Style(style.FontSize(textSmall), style.TextColor(e.whatColor(th)), style.SingleLine(true), style.Shrink(1)).TruncateMiddle()
			ui.Spacer()
			ui.Text(ago(now, e.at)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true))
		})
		ui.Box().Style(style.Height(1), style.Width(style.Fill), style.Background(style.Palette.Border))
		ui.Column().Style(style.Width(style.Fill), style.Padding(spaceL), style.Gap(spaceL)).Children(func() {
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if e.thread != nil {
				for n, cm := range e.thread.Comments {
					ui.Column().Key(cm.ID).Style(style.Width(style.Fill), style.Gap(spaceXS)).Children(func() {
						// The first is whose the card says it is.
						if n > 0 {
							commentHead(cm.Author, cm.At, now)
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
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if p := a.comment(t, rv, e.body); !p.ready || !p.empty {
				a.commentBody(rv, e.id, "", p)
			} else {
				ui.Text(locales.PrsNoDescription()).Style(style.FontSize(noteBodySize), style.TextColor(style.Palette.TextMuted))
			}
		})
	})
}

// convLine is an entry without words: an icon, who did what, and when,
// with the commits an event added under it.
func (a *App) convLine(e *prEvent) {
	c := ui.Current()
	th := c.Theme()
	icon, col := e.mark(th)
	// Its icon stands under the pictures of the cards around it.
	ui.Column().Style(style.Width(style.Fill), style.Padding(0, spaceL+1), style.Gap(space2XS)).Children(func() {
		ui.Row().Style(style.Width(style.Fill), style.Gap(spaceM), style.Align(style.Start)).Children(func() {
			ui.Box().Size(convMark, convMark).Style(style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
				// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Icon(icon).Style(style.FontSize(iconMedium), style.TextColor(col))
			})
			ui.RichText(func() {
				ui.Text(e.author).Style(style.FontSize(textSmall), style.FontWeight(600), style.TextColor(style.Palette.Text))
				ui.Text(" "+e.what).Style(style.FontSize(textSmall), style.TextColor(e.whatColor(th)))
			}).Style(style.Grow(1), style.Shrink(1), style.Padding(space2XS, 0))
			ui.Text(ago(a.Now(), e.at)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.NoShrink(true), style.Padding(space2XS, 0))
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if e.event != nil && len(e.event.Commits) > 0 {
			ui.Column().Style(style.Width(style.Fill), style.Padding(0, 0, 0, convMark+spaceM)).Children(func() { eventCommits(e.event) })
		}
	})
}
