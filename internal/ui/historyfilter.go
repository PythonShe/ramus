package ui

import (
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/history"
	"ramus/internal/git/redact"
	"ramus/internal/git/refs"
	"ramus/internal/library"
	"ramus/internal/session"
	"ramus/locales"
)

// historyFilter is the history's filter bar as typed; apply hands it to
// the session.
type historyFilter struct {
	open                                         bool
	author, message, changed, path, since, until string
	regexp, firstParent, noMerges                bool
	// only is the branch history shows alone, "" for every branch.
	only string
	err  string
	// person names whom author, set to personAuthor from a person's
	// name in a commit, matches: the bar shows the name, while author,
	// their email, filters. Once author is anything else, it shows as
	// typed.
	person, personAuthor string
	// applied is the filter as last applied, by its fields, "" for none;
	// typed, when set, is when a field last changed, to apply once typing
	// pauses.
	applied string
	typed   time.Time
	// waiting is set while a timer waits for typing to pause.
	waiting bool
}

// filterPause is how long typing in the filter bar pauses before what
// was typed applies.
const filterPause = 400 * time.Millisecond

// key is the filter as typed, to tell whether it changed since it was
// applied.
func (hf *historyFilter) key() string {
	flag := func(b bool) string {
		if b {
			return "1"
		}
		return "0"
	}
	return strings.Join([]string{hf.author, hf.message, hf.changed, hf.path, hf.since, hf.until, hf.only,
		flag(hf.regexp), flag(hf.firstParent), flag(hf.noMerges)}, "\x00")
}

// pending reports whether the filter as typed differs from the one
// applied: an empty filter typed into and cleared again is none, and
// reloads nothing.
func (hf *historyFilter) pending() bool {
	k := hf.key()
	if hf.applied == "" {
		return k != noFilterKey
	}
	return k != hf.applied
}

// noFilterKey is the key of the empty filter.
var noFilterKey = (&historyFilter{}).key()

// refPrefs are a repository's pinned branches and the refs hidden from
// its history, as the library keeps them.
type refPrefs struct {
	loaded         bool
	loading        bool
	pinned, hidden []string
	// fetchOff keeps the repository from fetching in the background.
	fetchOff bool
	// editor names the editor the repository's files open in, "" the
	// app's own choice.
	editor string
	// gen counts changes, for what is built from them.
	gen int
}

// loadRefPrefs reads the pinned and hidden refs once per tab, and shows
// history without the hidden ones.
func (a *App) loadRefPrefs(t *tab) {
	rp := &t.prefs
	if rp.loaded || rp.loading {
		return
	}
	if a.Library == nil {
		rp.loaded = true
		return
	}
	rp.loading = true
	lib, path, update := a.Library, t.s.Path, a.Update
	a.goWork(t, func() {
		pinned, hidden := lib.RefPrefs(path)
		fetchOff, editor := lib.FetchOff(path), lib.Editor(path)
		update(func() {
			rp.loading, rp.loaded = false, true
			rp.fetchOff, rp.editor = fetchOff, editor
			rp.pinned, rp.hidden = pinned, hidden
			rp.gen++
			if len(hidden) > 0 {
				a.applyHistoryFilter(t)
			}
		})
	})
}

// saveRefPrefs keeps the pinned and hidden refs off the main thread,
// the lists of the last change the ones left however the writes run.
func (a *App) saveRefPrefs(t *tab) {
	if a.Library == nil {
		return
	}
	lib, path, update := a.Library, t.s.Path, a.Update
	pinned, hidden := slices.Clone(t.prefs.pinned), slices.Clone(t.prefs.hidden)
	n := a.refPrefsWrites.ask(path)
	a.goWrite(func() func() {
		var err error
		a.refPrefsWrites.do(path, n, func() { err = lib.SetRefPrefs(path, pinned, hidden) })
		if err == nil {
			return nil
		}
		return func() { update(func() { a.tell(t, errText(err)) }) }
	})
}

// toggleRef adds name to the list or takes it out, and saves.
func (a *App) toggleRef(t *tab, list *[]string, name string) {
	if i := slices.Index(*list, name); i >= 0 {
		*list = slices.Delete(*list, i, i+1)
	} else {
		*list = append(*list, name)
	}
	t.prefs.gen++
	a.saveRefPrefs(t)
	a.applyHistoryFilter(t)
}

// filter is the history filter as typed; err says what is wrong with it.
func (hf *historyFilter) filter(now time.Time) (history.Filter, string) {
	f := history.Filter{
		Author: strings.TrimSpace(hf.author), Message: strings.TrimSpace(hf.message),
		Changed: hf.changed, Regexp: hf.regexp,
		FirstParent: hf.firstParent, NoMerges: hf.noMerges,
	}
	if p := strings.Trim(strings.TrimSpace(hf.path), "/"); p != "" {
		f.Paths = []string{p}
	}
	day := func(s string) (time.Time, bool) {
		d, err := time.ParseInLocation("2006-01-02", strings.TrimSpace(s), now.Location())
		return d, err == nil
	}
	if s := strings.TrimSpace(hf.since); s != "" {
		d, ok := day(s)
		if !ok {
			return f, locales.HistoryDateFormat()
		}
		f.Since = d
	}
	if s := strings.TrimSpace(hf.until); s != "" {
		d, ok := day(s)
		if !ok {
			return f, locales.HistoryDateFormat()
		}
		// The day named is included.
		f.Until = d.AddDate(0, 0, 1).Add(-time.Second)
	}
	return f, ""
}

// applyHistoryFilter loads history again with the filter as typed and the
// branches shown.
func (a *App) applyHistoryFilter(t *tab) {
	hf := &t.hist.filter
	f, err := hf.filter(a.Now())
	hf.err = err
	var only []string
	if hf.only != "" {
		only = []string{hf.only}
	}
	if err != "" {
		// A field half typed keeps its error, and the filter applied
		// stays; the branches hidden or shown alone apply all the same.
		v := t.s.HistoryView()
		if !slices.Equal(v.Hidden, t.prefs.hidden) || !slices.Equal(v.Only, only) {
			v.Hidden, v.Only = slices.Clone(t.prefs.hidden), only
			t.s.SetHistoryView(v)
		}
		return
	}
	hf.applied, hf.typed = hf.key(), time.Time{}
	t.s.SetHistoryView(session.HistoryView{Filter: f, Hidden: slices.Clone(t.prefs.hidden), Only: only})
}

// active counts the filters applied, for the button that opens them:
// what is typed counts once it narrows history.
func (hf *historyFilter) active() int { return filtersIn(hf.applied) }

// filtersIn counts the filters set in key, as key writes them: the
// fields, then the regexp flag, which narrows nothing, then the others.
func filtersIn(key string) int {
	if key == "" {
		return 0
	}
	n := 0
	for i, f := range strings.Split(key, "\x00") {
		switch {
		case i < 7 && strings.TrimSpace(f) != "", i > 7 && f == "1":
			n++
		}
	}
	return n
}

// filterButton opens and closes the filter bar. It looks pressed while
// the bar is open, and in the accent while a filter narrows history,
// which the count says too.
func (a *App) filterButton(t *tab) {
	hf := &t.hist.filter
	ui.Button(a.text(func() string {
		if n := hf.active(); n > 0 {
			return locales.HistoryFilterCount(n)
		}
		return locales.CommonFilter()
	})).Style(
		s.When(a.when(func() bool { return hf.open }), s.Background(s.Palette.SurfacePressed)),
		s.When(a.when(func() bool { return hf.active() > 0 }), s.TextColor(s.Palette.Accent)),
	).OnClick(a.on(func() {
		hf.open = !hf.open
		if !hf.open && hf.pending() {
			// Closed before typing paused: what was typed applies, as
			// Escape applies it.
			a.applyHistoryFilter(t)
		}
	}))
}

// findInMessages shows the commits whose message has text, in the
// filter bar, open.
func (a *App) findInMessages(t *tab, text string) {
	hf := &t.hist.filter
	hf.open, hf.message = true, text
	a.applyHistoryFilter(t)
}

// clearHistoryFilter shows every commit again, the bar left as it was.
func (a *App) clearHistoryFilter(t *tab) {
	hf := &t.hist.filter
	*hf = historyFilter{open: hf.open}
	a.applyHistoryFilter(t)
}

// filterBar is the history filter: what is typed in a field applies as
// typing pauses, or at once on Return; a checkbox or a branch applies at
// once. Escape closes it.
func (a *App) filterBar(t *tab) {
	hf := &t.hist.filter
	ui.Show(a.when(func() bool { return hf.open }), func() {
		c := ui.Current()
		apply := a.on(func() { a.applyHistoryFilter(t) })
		input := func(v *string, label, placeholder, tip string) ui.Element {
			return ui.TextInput(field(a, v)).Placeholder(placeholder).OnSubmit(apply).Label(label).Tooltip(tip).
				OnChange(func() {
					hf.typed = c.Now()
					// Once the field's edit is in the filter.
					c.Post(a.on(func() { a.typedFilter(t) }))
				}).Style(s.MinWidth(leastFieldW))
		}
		check := func(v *bool, label string) {
			ui.Checkbox(fieldThen(a, v, func() { a.applyHistoryFilter(t) }), label)
		}
		bar := ui.Column().Style(s.Padding(0, insetX, spaceS, insetX), s.Gap(spaceS), s.Width(s.Fill))
		bar.OnShortcut(0, ui.KeyEscape, a.on(func() {
			hf.open = false
			t.hist.focusList()
			if hf.pending() {
				// Closed before typing paused: what was typed applies, as
				// the bar no longer shows to apply it.
				a.applyHistoryFilter(t)
			}
		}))
		bar.Children(func() {
			ui.Row().Style(s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				// Made again as the branch shown changes: the button's
				// label is the one it was made with.
				ui.DynamicOn(live(a, func() string {
					if hf.only != "" {
						return redact.Control(shortRefName(hf.only))
					}
					return locales.HistoryAllBranches()
				}), func(label string) {
					givesWay(ui.PopoverMenuButton(label, func(m *ui.Menu) {
						m.Item(locales.HistoryAllBranches()).Radio(hf.only == "").OnClick(a.on(func() {
							hf.only = ""
							a.applyHistoryFilter(t)
						}))
						m.Separator()
						for _, b := range a.branchesPinnedFirst(t) {
							m.Item(redact.Control(strings.TrimPrefix(b, "refs/heads/"))).Radio(hf.only == b).OnClick(a.on(func() {
								hf.only = b
								a.applyHistoryFilter(t)
							}))
						}
					}))
				})
				for _, f := range []struct {
					v     *string
					label string
				}{{&hf.author, locales.HistoryFilterAuthor()}, {&hf.message, locales.CommonMessage()}, {&hf.path, locales.HistoryFilterPath()}} {
					if f.v != &hf.author {
						input(f.v, f.label, f.label, f.label).Style(s.Grow(1))
						continue
					}
					ui.Show(a.when(func() bool { return hf.person != "" && hf.author == hf.personAuthor }), func() {
						a.personChip(t)
					}, func() {
						input(f.v, f.label, f.label, f.label).Style(s.Grow(1))
					})
				}
			})
			// The rest on one row, which wraps only where it must.
			ui.Row().Style(s.GapX(spaceM), s.GapY(spaceS), s.Wrap(true), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				input(&hf.changed, locales.HistoryFilterChanged(), locales.HistoryFilterChanged(), locales.HistoryFilterChangedTip()).Style(s.Grow(2))
				check(&hf.regexp, locales.HistoryFilterRegexp())
				input(&hf.since, locales.HistoryFilterSince(), locales.HistoryFilterSinceDay(), locales.HistoryFilterSince()).Style(s.Grow(1))
				input(&hf.until, locales.HistoryFilterUntil(), locales.HistoryFilterUntilDay(), locales.HistoryFilterUntil()).Style(s.Grow(1))
				check(&hf.firstParent, locales.HistoryFilterFirstParent())
				check(&hf.noMerges, locales.HistoryFilterNoMerges())
				ui.Show(a.when(func() bool { return hf.err != "" }), func() {
					ui.Text(a.text(func() string { return hf.err })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger))
				})
				ui.Spacer()
				ui.Button(locales.HistoryFilterClear()).Disabled(a.when(func() bool { return hf.active() == 0 && filtersIn(hf.key()) == 0 })).
					OnClick(a.on(func() {
						*hf = historyFilter{open: hf.open}
						a.applyHistoryFilter(t)
					}))
			})
		})
	})
}

// typedFilter applies what was typed in the filter bar once typing
// paused long enough, and has a date left half typed say how dates are
// written.
func (a *App) typedFilter(t *tab) {
	hf := &t.hist.filter
	if hf.typed.IsZero() {
		return
	}
	c := ui.Current()
	switch wait := filterPause - c.Now().Sub(hf.typed); {
	case !hf.pending():
		// Typed back to the filter applied: nothing to load again, but an
		// error said of what was typed before may be stale.
		hf.typed = time.Time{}
		_, hf.err = hf.filter(a.Now())
	case wait > 0:
		if !hf.waiting {
			hf.waiting = true
			c.After(wait, a.on(func() {
				hf.waiting = false
				a.typedFilter(t)
			}))
		}
	default:
		hf.typed = time.Time{}
		a.applyHistoryFilter(t)
	}
}

// personChip stands in the Author field for the person history is
// filtered to: their name, their email in its tooltip, and an x that
// stops filtering by them.
func (a *App) personChip(t *tab) {
	hf := &t.hist.filter
	// Made again for another person.
	ui.DynamicOn(live(a, func() string { return hf.person }), func(person string) {
		ui.Row().Style(s.Grow(1), s.MinWidth(leastFieldW), s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Gap(space2XS), s.Align(s.Center), s.Padding(space2XS, space2XS, space2XS, spaceS), s.Shrink(1), s.MinWidth(0), s.Radius(radiusControl),
				s.Background(s.Palette.Background), s.BorderWidth(1), s.BorderColor(s.Palette.Border)).
				Tooltip(a.text(func() string { return redact.Control(hf.author) })).
				Label(locales.HistoryFilterPerson(person)).Children(func() {
				ui.Text(person).Style(s.FontSize(textSmall), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				closeButton(locales.HistoryFilterRemovePerson(person)).OnClick(a.on(func() {
					hf.author, hf.person, hf.personAuthor = "", "", ""
					a.applyHistoryFilter(t)
				}))
			})
		})
	})
}

// fieldThen is field for a widget whose edits do more: then runs after
// each of the user's edits has written *p.
func fieldThen[T comparable](a *App, p *T, then func()) *ui.Signal[T] {
	sig := ui.NewSignal(*p)
	ui.Watch(sig.Get, func(v, _ T) {
		if *p != v {
			*p = v
			then()
			a.changed()
		}
	})
	ui.Watch(live(a, func() T { return *p }), func(v, _ T) { sig.Set(v) })
	return sig
}

// shortRefName is a branch or tag name as the user knows it.
func shortRefName(name string) string {
	for _, p := range []string{"refs/heads/", "refs/remotes/", "refs/tags/"} {
		if s, ok := strings.CutPrefix(name, p); ok {
			return s
		}
	}
	return name
}

// branchesPinnedFirst are the local branches, pinned ones first in the
// order they were pinned.
func (a *App) branchesPinnedFirst(t *tab) []string {
	return t.sideRefs.build(t).heads
}

// sideRefs are the refs the sidebar lists, split by kind and pinned
// branches first, built again only when the refs or the pins change.
type sideRefs struct {
	refs                 *refs.List
	gen                  int
	heads, remotes, tags []string
	// hidden are the refs hidden from history, as a set for the rows
	// the sidebar shows each frame.
	hidden map[string]bool
}

func (sr *sideRefs) build(t *tab) *sideRefs {
	list := t.s.State.Refs
	if list == sr.refs && t.prefs.gen == sr.gen {
		return sr
	}
	*sr = sideRefs{refs: list, gen: t.prefs.gen, hidden: make(map[string]bool, len(t.prefs.hidden))}
	for _, h := range t.prefs.hidden {
		sr.hidden[h] = true
	}
	if list == nil {
		return sr
	}
	var pinned []string
	for i := range list.Len() {
		name := list.Name(i)
		switch {
		case strings.HasPrefix(name, "refs/heads/"):
			if slices.Contains(t.prefs.pinned, name) {
				pinned = append(pinned, name)
			} else {
				sr.heads = append(sr.heads, name)
			}
		case strings.HasPrefix(name, "refs/remotes/"):
			if !strings.HasSuffix(name, "/HEAD") {
				sr.remotes = append(sr.remotes, name)
			}
		case strings.HasPrefix(name, "refs/tags/"):
			sr.tags = append(sr.tags, name)
		}
	}
	slices.SortStableFunc(pinned, func(x, y string) int {
		return slices.Index(t.prefs.pinned, x) - slices.Index(t.prefs.pinned, y)
	})
	sr.heads = append(pinned, sr.heads...)
	return sr
}

// keepFetching has t's repository fetch in the background as the
// settings and the repository's own choice say.
func (a *App) keepFetching(t *tab) {
	a.loadRefPrefs(t)
	every := time.Duration(a.Settings.FetchEvery()) * time.Minute
	if !t.prefs.loaded || t.prefs.fetchOff {
		every = 0
	}
	// Why it stopped stays in the warning bar, with a way to resume.
	t.s.SetBackgroundFetch(every, nil)
}

// setEditor has the files of the repository at path open in the editor
// named, "" in the app's own choice, in its open tab and in the library.
func (a *App) setEditor(path, name string) {
	for _, t := range a.tabs {
		// path is the library's, the path resolved; the tab's may be
		// spelled another way.
		if t.is(cleanPath(path)) {
			t.prefs.editor = name
		}
	}
	a.libraryWrite(func(l *library.Library) error { return l.SetEditor(path, name) })
}

// setFetchOff keeps the repository at path from fetching in the
// background, or lets it again, in its open tab and in the library.
func (a *App) setFetchOff(path string, off bool) {
	for _, t := range a.tabs {
		// path is the library's, the path resolved; the tab's may be
		// spelled another way.
		if t.is(cleanPath(path)) {
			t.prefs.fetchOff = off
		}
	}
	a.libraryWrite(func(l *library.Library) error { return l.SetFetchOff(path, off) })
}
