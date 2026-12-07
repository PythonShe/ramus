package ui

import (
	"slices"

	"github.com/egoist/mygo/style"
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
	err   string
}

func (a *App) openLinks(t *tab) {
	d := &a.links
	d.open, d.t, d.err = true, t, ""
	d.rules = slices.Clone(t.links.own)
	if len(d.rules) == 0 {
		d.rules = []issuelink.Rule{{}}
	}
}

func (a *App) linksView() {
	d := &a.links
	if !d.open || d.t == nil {
		return
	}

	t := d.t
	a.modal(&d.open, func() {
		dialogBox().Style(style.Width(dialogWide)).Children(func() {
			ui.Text(locales.IssueLinksTitle()).Style(style.FontWeight(style.Bold))
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i := range d.rules {
				r := &d.rules[i]
				ui.Row().Key(i).Style(style.Gap(spaceM), style.Align(style.Center)).Children(func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.Pattern in a *ui.Signal and pass it
					ui.TextInput(&r.Pattern).Placeholder(`\bPROJ-(\d+)\b`).Label(locales.IssueLinksPattern()).Style(style.Font("monospace"), style.Grow(1))
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep r.URL in a *ui.Signal and pass it
					ui.TextInput(&r.URL).Placeholder("https://tracker.example.com/browse/PROJ-$1").Label(locales.IssueLinksLink()).Style(style.Grow(2))
					ui.Button(locales.CommonRemove()).OnClick(func() {
						d.rules = slices.Delete(d.rules, i, i+1)
					})
				})
				if i >= len(d.rules) {
					break
				}
				if r.Pattern != "" || r.URL != "" {
					if err := issuelink.Check(*r); err != nil {
						ui.Text(errText(err)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger))
					}
				}
			}
			// TODO(mygo 1.0): this handler changes d.rules, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.IssueLinksAddRule()).OnClick(func() {
				d.rules = append(d.rules, issuelink.Rule{})
			})
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, r := range t.links.remote {
				ui.Row().Style(style.Gap(spaceM)).Children(func() {
					ui.Text(r.Pattern).Style(style.Font("monospace"), style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Grow(1))
					ui.Text(r.URL).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Grow(2))
				})
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.err != "" {
				ui.Text(d.err).Style(style.TextColor(style.Palette.Danger))
			}
			ui.Row().Style(style.Gap(spaceM)).Children(func() {
				ui.Spacer()
				// TODO(mygo 1.0): this handler changes d.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.CommonCancel()).OnClick(func() {
					d.open = false
				})
				ui.PrimaryButton(locales.CommonSave()).OnClick(func() {
					a.saveLinks()
				})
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
