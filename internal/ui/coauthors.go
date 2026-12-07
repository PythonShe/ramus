package ui

import (
	"regexp"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/session"
	"ramus/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// coAuthorPick is the commit box's picker of co-authors: the people who
// wrote the repository's recent commits, searched by name or address,
// and anyone typed in whole as Name <email>.
type coAuthorPick struct {
	open  bool
	query string
	// hi is the row the arrows and the pointer are on, which Enter
	// chooses; hover the row under the pointer, -1 none, as in the
	// branch picker.
	hi, hover int
	list      ui.ListState
	// people are those LoadAuthors read, once read.
	people []session.Person
	read   bool
	// rows are the people matching query and not chosen yet, rebuilt as
	// either changes.
	rows             []coAuthorRow
	rowsWith         string
	rowsRead, rowsOK bool
}

// coAuthorRow is a person in the picker: one of the authors, or one
// typed in, who is added as typed.
type coAuthorRow struct {
	name, email string
	typed       bool
}

func (r coAuthorRow) person() string { return r.name + " <" + r.email + ">" }

// typedPerson is a query that names someone whole; the name may hold a
// comma or a semicolon.
var typedPerson = regexp.MustCompile(`^([^<>\n]+)<([^<>\s]+)>$`)

// coAuthorButton opens the picker, beside the summary.
func (a *App) coAuthorButton(t *tab) {
	cs := &t.commit
	p := &cs.pick
	label := locales.CommitBoxAddCoAuthor()
	b := iconButton(glyphs().personAdd, label).Disabled(cs.busy)
	// TODO(mygo 1.0): this handler changes p.open, p.query, p.hi, p.hover, p.rowsOK, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
	b.OnClick(func() {
		if p.open {
			p.open = false
		} else {
			p.open, p.query, p.hi, p.hover, p.rowsOK = true, "", -1, -1, false
			t.s.LoadAuthors(func(people []session.Person) { p.people, p.read = people, true })
		}
	})
	if !p.open {
		return
	}
	var chosen *coAuthorRow
	// TODO(mygo 1.0): ui.Popover takes a signal in 1.0, not a pointer: keep p.open in a *ui.Signal and pass it
	ui.Popover(b, &p.open, func() {
		ui.Column().Style(style.Width(pickWidth), style.Gap(spaceS)).Children(func() {
			var f ui.Element
			ui.Row().Style(style.Gap(spaceS), style.Align(style.Center)).Children(func() {
				// TODO(mygo 1.0): ui.SearchField takes a signal in 1.0, not a pointer: keep p.query in a *ui.Signal and pass it
				f = ui.SearchField(&p.query).Placeholder(locales.CommitBoxSearchPeople()).Label(locales.CommitBoxSearchPeople()).AutoFocus().Style(style.Grow(1))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if !p.read {
					ui.Spinner().Style(style.FontSize(textSmall)).Label(locales.CommonLoading())
				}
			})
			rows := p.build(cs, a.Settings.Emails)
			switch {
			case f.Shortcut(0, ui.KeyDown):
				p.hi = min(p.hi+1, len(rows)-1)
				p.list.ScrollIntoView(p.hi)
			case f.Shortcut(0, ui.KeyUp):
				p.hi = max(p.hi-1, min(0, len(rows)-1))
				p.list.ScrollIntoView(p.hi)
			}
			if f.Submitted() && p.hi >= 0 && p.hi < len(rows) {
				chosen = &rows[p.hi]
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if len(rows) == 0 {
				if p.read && p.query != "" {
					ui.Text(locales.CommitBoxNoPeople()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Padding(spaceM, spaceS))
				}
				return
			}
			hover := -1
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			// TODO(mygo 1.0): .Height(float32(min(len(rows), pickRows) * rowHeight)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.List(&p.list, len(rows), func(i int) {
				r := coAuthorRowView(rows[i], i == p.hi)
				// TODO(mygo 1.0): this handler changes chosen, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				r.OnClick(func() {
					chosen = &rows[i]
				})
				// TODO(mygo 1.0): Hovered() is gone: style the hover with s.Hover(…), or follow it with .OnHover(func(in bool) { … })
				if r.Hovered() {
					hover = i
				}
			}).Label(locales.CommitBoxPeople()).Style(style.Width(style.Fill), style.Height(float32(min(len(rows), pickRows)*rowHeight)))
			if hover != p.hover {
				p.hover = hover
				if hover >= 0 {
					p.hi = hover
				}
			}
		})
	})
	if chosen != nil {
		p.open = false
		cs.coAuthors = strings.Join(append(coAuthorList(cs.coAuthors), chosen.person()), ", ")
	}
}

// coAuthorRowView builds a row of the picker: a person's name and
// address, or someone typed in to add.
func coAuthorRowView(r coAuthorRow, hi bool) ui.Element {
	c := ui.Current()
	th := c.Theme()
	label := r.name
	if r.typed {
		label = locales.CommitBoxAddPerson(r.person())
	}
	row := ui.Row().Style(style.Height(rowHeight), style.Padding(0, spaceS), style.Gap(spaceS), style.Align(style.Center), style.Radius(th.Radius), style.Cursor(style.CursorPointer)).Role(ui.RoleButton).Label(label)
	fg, muted := style.Palette.Text, style.Palette.TextMuted
	if hi {
		// TODO(mygo 1.0): .Background is an attribute now: put s.Background(…) in the element's Style, given a signal or a function of the state
		row.Background(style.Palette.Accent)
		fg, muted = style.Palette.AccentText, style.Palette.AccentText
	}
	row.Children(func() {
		if r.typed {
			ui.Text(label).Style(style.SingleLine(true), style.Shrink(1), style.TextColor(fg)).TruncateMiddle()
			return
		}
		ui.Text(r.name).Style(style.SingleLine(true), style.NoShrink(true), style.TextColor(fg))
		ui.Text(r.email).Style(style.FontSize(textSmall), style.SingleLine(true), style.Shrink(1), style.TextColor(muted)).TruncateMiddle()
	})
	return row
}

// build is the people matching the query, but those chosen and the
// user's own addresses; first, someone typed in whole who is not among
// them.
func (p *coAuthorPick) build(cs *commitState, mine []string) []coAuthorRow {
	with := p.query + "\x00" + cs.coAuthors
	if p.rowsOK && p.rowsWith == with && p.rowsRead == p.read {
		return p.rows
	}
	p.rowsOK, p.rowsWith, p.rowsRead, p.rows = true, with, p.read, nil
	skip := map[string]bool{}
	for _, e := range mine {
		skip[strings.ToLower(e)] = true
	}
	for _, s := range coAuthorList(cs.coAuthors) {
		if m := typedPerson.FindStringSubmatch(s); m != nil {
			skip[strings.ToLower(m[2])] = true
		}
	}
	words := strings.Fields(strings.ToLower(p.query))
	for _, pp := range p.people {
		if skip[strings.ToLower(pp.Email)] {
			continue
		}
		s := strings.ToLower(pp.Name + " " + pp.Email)
		if !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(s, w) }) {
			p.rows = append(p.rows, coAuthorRow{name: pp.Name, email: pp.Email})
		}
	}
	if m := typedPerson.FindStringSubmatch(strings.TrimSpace(p.query)); m != nil {
		r := coAuthorRow{name: strings.TrimSpace(m[1]), email: m[2], typed: true}
		known := slices.ContainsFunc(p.rows, func(x coAuthorRow) bool { return strings.EqualFold(x.email, r.email) })
		if !known && !skip[strings.ToLower(r.email)] {
			p.rows = append([]coAuthorRow{r}, p.rows...)
		}
	}
	p.hi = min(0, len(p.rows)-1)
	return p.rows
}

// coAuthorChips are the co-authors chosen, each with a button taking it
// off.
func coAuthorChips(cs *commitState) {
	c := ui.Current()
	people := coAuthorList(cs.coAuthors)
	if len(people) == 0 {
		return
	}
	th := c.Theme()
	remove := -1
	ui.Row().Style(style.Gap(spaceXS), style.Wrap(true), style.Width(style.Fill)).Label(locales.CommitBoxCoAuthors()).Children(func() {
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, s := range people {
			name := s
			if m := typedPerson.FindStringSubmatch(s); m != nil {
				name = strings.TrimSpace(m[1])
			}
			// TODO(mygo 1.0): c.Key is gone: give an element its key with .Key(k), and keyed rows with ui.For
			c.Key(s)
			ui.Row().Style(style.Gap(space2XS), style.Align(style.Center), style.Padding(space2XS, space2XS, space2XS, spaceS), style.Radius(th.Radius), style.Background(style.Palette.
				Background), style.BorderWidth(1), style.BorderColor(style.Palette.
				Border)).Tooltip(redact.Control(s)).Children(func() {
				ui.Text(redact.Control(name)).Style(style.FontSize(textSmall), style.SingleLine(true))
				// TODO(mygo 1.0): this handler changes remove, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				closeButton(locales.CommitBoxRemoveCoAuthor(name)).Disabled(cs.busy).OnClick(func() {
					remove = i
				})
			})
		}
	})
	if remove >= 0 {
		cs.coAuthors = strings.Join(slices.Delete(people, remove, remove+1), ", ")
	}
}
