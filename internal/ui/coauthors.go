package ui

import (
	"regexp"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/session"
	"ramus/locales"
)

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
	// list is the list of rows while the picker shows, to scroll to hi.
	list *ui.ListElement[coAuthorRow, coAuthorRow]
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
	b := iconButton(glyphs().personAdd, label).Disabled(a.when(func() bool { return cs.busy }))
	b.OnClick(a.on(func() {
		if p.open {
			p.open = false
		} else {
			p.open, p.query, p.hi, p.hover, p.rowsOK = true, "", -1, -1, false
			t.s.LoadAuthors(func(people []session.Person) { p.people, p.read = people, true })
		}
	}))
	choose := func(r coAuthorRow) {
		p.open = false
		cs.coAuthors = strings.Join(append(coAuthorList(cs.coAuthors), r.person()), ", ")
	}
	ui.Popover(b, field(a, &p.open), func(ui.Element) {
		a.keep(func() { p.build(cs, a.Settings.Emails) })
		// move moves hi by d through the rows, showing it.
		move := func(d int) {
			if d > 0 {
				p.hi = min(p.hi+1, len(p.rows)-1)
			} else {
				p.hi = max(p.hi-1, min(0, len(p.rows)-1))
			}
			if p.list != nil && p.hi >= 0 {
				p.list.ScrollTo(p.hi, 0)
			}
		}
		ui.Column().Style(s.Width(pickWidth), s.Gap(spaceS)).Children(func() {
			ui.Row().Style(s.Gap(spaceS), s.Align(s.Center)).Children(func() {
				ui.SearchField(field(a, &p.query)).Placeholder(locales.CommitBoxSearchPeople()).
					OnTextKey(func(k ui.TextKey) bool {
						switch {
						case k.Mods != 0:
							return false
						case k.Key == ui.KeyDown:
							move(1)
						case k.Key == ui.KeyUp:
							move(-1)
						default:
							return false
						}
						a.changed()
						return true
					}).
					OnSubmit(a.on(func() {
						if p.hi >= 0 && p.hi < len(p.rows) {
							choose(p.rows[p.hi])
						}
					})).
					Label(locales.CommitBoxSearchPeople()).AutoFocus().Style(s.Grow(1))
				ui.Show(a.when(func() bool { return !p.read }), func() {
					ui.Spinner().Style(s.FontSize(textSmall)).Label(locales.CommonLoading())
				})
			})
			ui.Show(a.when(func() bool { return len(p.rows) == 0 }), func() {
				ui.Show(a.when(func() bool { return p.read && p.query != "" }), func() {
					ui.Text(locales.CommitBoxNoPeople()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Padding(spaceM, spaceS))
				})
			}, func() {
				l := ui.List(live(a, func() []coAuthorRow { return p.rows }), func(r coAuthorRow) coAuthorRow { return r }, func(r coAuthorRow, row ui.ListRow) {
					hi := a.when(func() bool { return row.Index() == p.hi })
					coAuthorRowView(r, hi).
						OnClick(a.on(func() { choose(r) })).
						OnHover(func(in bool) {
							// The row under the pointer is the one Enter
							// chooses, until the arrows move it.
							i := row.Index()
							switch {
							case in && p.hover != i:
								p.hover, p.hi = i, i
							case !in && p.hover == i:
								p.hover = -1
							default:
								return
							}
							a.changed()
						})
				}).Label(locales.CommitBoxPeople()).
					Style(s.Width(s.Fill), s.Height(live(a, func() float32 { return float32(min(len(p.rows), pickRows) * rowHeight) })))
				p.list = l
				ui.OnCleanup(func() {
					if p.list == l {
						p.list = nil
					}
				})
			})
		})
	})
}

// coAuthorRowView builds a row of the picker: a person's name and
// address, or someone typed in to add; in the accent while hi.
func coAuthorRowView(r coAuthorRow, hi func() bool) ui.Element {
	label := r.name
	if r.typed {
		label = locales.CommitBoxAddPerson(r.person())
	}
	pick := func(on, off s.Color) func() s.Color {
		return func() s.Color {
			if hi() {
				return on
			}
			return off
		}
	}
	fg, muted := pick(s.Palette.AccentText, s.Palette.Text), pick(s.Palette.AccentText, s.Palette.TextMuted)
	row := ui.Row().Style(s.Height(rowHeight), s.Padding(0, spaceS), s.Gap(spaceS), s.Align(s.Center), s.Radius(radiusControl), s.Cursor(s.CursorPointer),
		s.Background(pick(s.Palette.Accent, s.Transparent))).Role(ui.RoleButton).Label(label)
	row.Children(func() {
		if r.typed {
			ui.Text(label).Style(s.SingleLine(true), s.Shrink(1), s.TextColor(fg)).TruncateMiddle()
			return
		}
		ui.Text(r.name).Style(s.SingleLine(true), s.NoShrink(true), s.TextColor(fg))
		ui.Text(r.email).Style(s.FontSize(textSmall), s.SingleLine(true), s.Shrink(1), s.TextColor(muted)).TruncateMiddle()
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
func (a *App) coAuthorChips(cs *commitState) {
	people := live(a, func() []string { return coAuthorList(cs.coAuthors) })
	ui.Show(func() bool { return len(people()) > 0 }, func() {
		ui.Row().Style(s.Gap(spaceXS), s.Wrap(true), s.Width(s.Fill)).Label(locales.CommitBoxCoAuthors()).Children(func() {
			ui.For(people, func(person string) string { return person }, func(person string) {
				name := person
				if m := typedPerson.FindStringSubmatch(person); m != nil {
					name = strings.TrimSpace(m[1])
				}
				ui.Row().Style(s.Gap(space2XS), s.Align(s.Center), s.Padding(space2XS, space2XS, space2XS, spaceS), s.Radius(radiusControl), s.Background(s.Palette.Background),
					s.BorderWidth(1), s.BorderColor(s.Palette.Border)).Tooltip(redact.Control(person)).Children(func() {
					ui.Text(redact.Control(name)).Style(s.FontSize(textSmall), s.SingleLine(true))
					closeButton(locales.CommitBoxRemoveCoAuthor(name)).Disabled(a.when(func() bool { return cs.busy })).OnClick(a.on(func() {
						people := coAuthorList(cs.coAuthors)
						if i := slices.Index(people, person); i >= 0 {
							cs.coAuthors = strings.Join(slices.Delete(people, i, i+1), ", ")
						}
					}))
				})
			})
		})
	})
}
