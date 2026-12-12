package ui

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/repo"
	"ramus/internal/issuelink"
	"ramus/internal/session"
	"ramus/locales"
)

// tabLinks are the issue link rules in use in a tab: the repository's own,
// then those its remote's host implies.
type tabLinks struct {
	set *issuelink.Set
	// own and remote are the rules the set was built from.
	own, remote []issuelink.Rule
	// For is the open repository they were read for; trusting it opens it
	// again.
	For *repo.Repository
}

// loadLinks reads a tab's rules off the main thread, as the library
// resolves paths on disk, once per open repository.
func (a *App) loadLinks(t *tab) {
	r := t.s.Repo
	if r == nil || t.links.For == r {
		return
	}
	t.links.For = r
	lib, path, update := a.Library, t.s.Path, a.Update
	a.goWork(t, func() {
		var own []issuelink.Rule
		if lib != nil {
			own = lib.IssueLinks(path)
		}
		remote := remoteLinks(r)
		update(func() {
			if t.links.For == r {
				t.links.own, t.links.remote = own, remote
				t.links.set = issuelink.Compile(append(slices.Clone(own), remote...))
			}
		})
	})
}

// remoteLinks are the rules the host of the remote named upstream
// implies, as a fork's issues are its parent's, else those of origin's,
// or of the first remote's when there is no origin.
func remoteLinks(r *repo.Repository) []issuelink.Rule {
	up, origin := session.RemoteURLs(r)
	if rules := issuelink.FromRemote(up); up != "" && rules != nil {
		return rules
	}
	return issuelink.FromRemote(origin)
}

// findLinks is the issue references set finds in text; a test counts
// the searches.
var findLinks = func(set *issuelink.Set, text string) []issuelink.Match { return set.Find(text) }

// linkedText shows text with its issue references ms (findLinks) as
// links, selectable.
func linkedText(text string, ms []issuelink.Match) ui.Element {
	if len(ms) == 0 {
		return ui.Text(text).Selectable()
	}
	return ui.RichText(func() {
		at := 0
		for _, m := range ms {
			if m.Start > at {
				ui.Text(text[at:m.Start])
			}
			ui.Link(text[m.Start:m.End], m.URL).Tooltip(m.URL)
			at = m.End
		}
		if at < len(text) {
			ui.Text(text[at:])
		}
	}).Selectable()
}

// linksDialog edits a repository's own issue link rules.
type linksDialog struct {
	open  bool
	t     *tab
	rules []issuelink.Rule
	// ids name the rules, each its own as rules are added and removed,
	// for the rows editing them; next is the id of the next added.
	ids  []int
	next int
	err  string
}

func (a *App) openLinks(t *tab) {
	d := &a.links
	d.open, d.t, d.err = true, t, ""
	d.rules = slices.Clone(t.links.own)
	if len(d.rules) == 0 {
		d.rules = []issuelink.Rule{{}}
	}
	d.ids, d.next = nil, 0
	for range d.rules {
		d.add()
	}
}

// add names a rule added at the end.
func (d *linksDialog) add() {
	d.ids = append(d.ids, d.next)
	d.next++
}

// rule is the rule of id, nil once removed.
func (d *linksDialog) rule(id int) *issuelink.Rule {
	if i := slices.Index(d.ids, id); i >= 0 && i < len(d.rules) {
		return &d.rules[i]
	}
	return nil
}

// ruleField is a signal of the text of rule id that at gives, for an
// input editing it: as field, of a rule found by its id as rules come
// and go.
func (a *App) ruleField(d *linksDialog, id int, at func(r *issuelink.Rule) *string) *ui.Signal[string] {
	text := func() string {
		if r := d.rule(id); r != nil {
			return *at(r)
		}
		return ""
	}
	sig := ui.NewSignal(text())
	ui.Watch(sig.Get, func(v, _ string) {
		if r := d.rule(id); r != nil && *at(r) != v {
			*at(r) = v
			a.changed()
		}
	})
	ui.Watch(live(a, text), func(v, _ string) { sig.Set(v) })
	return sig
}

// remoteRule is a rule the remote's host implies, in the dialog: its
// place among them keeps two alike apart.
type remoteRule struct {
	i int
	r issuelink.Rule
}

func (a *App) linksView() {
	d := &a.links
	a.modal(&d.open, func(ui.Element) {
		t := d.t
		if t == nil {
			return
		}
		dialogBox().Style(s.Width(dialogWide)).Children(func() {
			ui.Text(locales.IssueLinksTitle()).Style(s.FontWeight(s.Bold))
			ui.For(live(a, func() []int { return slices.Clone(d.ids) }), func(id int) int { return id }, func(id int) {
				ui.Row().Style(s.Gap(spaceM), s.Align(s.Center)).Children(func() {
					ui.TextInput(a.ruleField(d, id, func(r *issuelink.Rule) *string { return &r.Pattern })).Placeholder(`\bPROJ-(\d+)\b`).
						Label(locales.IssueLinksPattern()).Style(s.Font("monospace"), s.Grow(1))
					ui.TextInput(a.ruleField(d, id, func(r *issuelink.Rule) *string { return &r.URL })).Placeholder("https://tracker.example.com/browse/PROJ-$1").
						Label(locales.IssueLinksLink()).Style(s.Grow(2))
					ui.Button(locales.CommonRemove()).OnClick(a.on(func() {
						if i := slices.Index(d.ids, id); i >= 0 {
							d.rules = slices.Delete(d.rules, i, i+1)
							d.ids = slices.Delete(d.ids, i, i+1)
						}
					}))
				})
				problem := a.text(func() string {
					if r := d.rule(id); r != nil && (r.Pattern != "" || r.URL != "") {
						if err := issuelink.Check(*r); err != nil {
							return errText(err)
						}
					}
					return ""
				})
				ui.Show(func() bool { return problem() != "" }, func() {
					ui.Text(problem).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger))
				})
			})
			ui.Button(locales.IssueLinksAddRule()).OnClick(a.on(func() {
				d.rules = append(d.rules, issuelink.Rule{})
				d.add()
			}))
			remote := live(a, func() []remoteRule {
				rs := make([]remoteRule, len(t.links.remote))
				for i, r := range t.links.remote {
					rs[i] = remoteRule{i, r}
				}
				return rs
			})
			ui.For(remote, func(r remoteRule) remoteRule { return r }, func(r remoteRule) {
				ui.Row().Style(s.Gap(spaceM)).Children(func() {
					ui.Text(r.r.Pattern).Style(s.Font("monospace"), s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Grow(1))
					ui.Text(r.r.URL).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Grow(2))
				})
			})
			ui.Show(a.when(func() bool { return d.err != "" }), func() {
				ui.Text(a.text(func() string { return d.err })).Style(s.TextColor(s.Palette.Danger))
			})
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() { d.open = false }))
				ui.PrimaryButton(locales.CommonSave()).OnClick(a.on(a.saveLinks))
			})
		})
	})
}

func (a *App) saveLinks() {
	d := &a.links
	var rules []issuelink.Rule
	for _, r := range d.rules {
		if r.Pattern == "" && r.URL == "" {
			continue
		}
		if err := issuelink.Check(r); err != nil {
			d.err = errText(err)
			return
		}
		rules = append(rules, r)
	}
	t, lib, update := d.t, a.Library, a.Update
	d.open = false
	a.goWrite(func() func() {
		err := lib.SetIssueLinks(t.s.Path, rules)
		return func() {
			update(func() {
				if err != nil {
					a.notice = errText(err)
					return
				}
				// Read again with the remote's rules.
				t.links.For = nil
			})
		}
	})
}
