package ui

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/refs"
	"ramus/internal/session"
	"ramus/locales"
)

// reflogState is a tab's reflog view: where HEAD or a branch has been,
// and the commits nothing reaches any more.
type reflogState struct {
	// lostShown shows lost commits instead of the reflog.
	lostShown int
	ref       string

	readFor *refs.List
	readRef string
	loading bool
	// shownRef is the ref whose reflog entries and err are.
	shownRef string
	entries  []session.ReflogEntry
	// keys name entries in the list, keys[i] entries[i].
	keys     []reflogKey
	err      string
	list     tableState
	chosen   int
	chosenID []byte

	lost         []session.LostCommit
	lostLoading  bool
	lostErr      string
	lostSearched bool
	lostList     tableState
	lostChosen   int

	detail  commitView
	detailW float32
}

// reflogKey names a reflog entry in the list across reads, as its
// selector does not: each new entry renumbers those below it. An entry is
// known by its commit, and by how many older entries have that commit,
// which a new entry on top leaves as it was.
type reflogKey struct {
	oid string
	n   int
}

// reflogKeys are the keys of entries, newest first as git lists them.
func reflogKeys(entries []session.ReflogEntry) []reflogKey {
	keys := make([]reflogKey, len(entries))
	seen := make(map[string]int, len(entries))
	for i := len(entries) - 1; i >= 0; i-- {
		id := string(entries[i].OID)
		keys[i] = reflogKey{id, seen[id]}
		seen[id]++
	}
	return keys
}

func newReflogState() reflogState {
	return reflogState{ref: "HEAD", chosen: -1, lostChosen: -1, detailW: 560, detail: commitView{}}
}

func (a *App) reflogView(t *tab) {
	rs := &t.reflog
	chosen := func() bool {
		return rs.lostShown == 0 && rs.chosen >= 0 && rs.chosen < len(rs.entries) ||
			rs.lostShown == 1 && rs.lostChosen >= 0 && rs.lostChosen < len(rs.lost)
	}
	a.listBesideCommit(&rs.detailW, 560, &rs.detail, a.when(chosen), func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				ui.Segmented(field(a, &rs.lostShown), locales.RepoSectionReflog(), locales.ReflogLostCommits())
				ui.Show(a.when(func() bool { return rs.lostShown == 0 }), func() { a.reflogRefMenu(t) })
			})
			ui.Show(a.when(func() bool { return rs.lostShown == 0 }), func() { a.reflogList(t) }, func() { a.lostList(t) })
		})
	}, func() {
		a.commitDetail(t, live(a, func() []byte {
			switch {
			case rs.lostShown == 0 && rs.chosen >= 0 && rs.chosen < len(rs.entries):
				return rs.entries[rs.chosen].OID
			case rs.lostShown == 1 && rs.lostChosen >= 0 && rs.lostChosen < len(rs.lost):
				return rs.lost[rs.lostChosen].OID
			}
			return nil
		}), &rs.detail)
	}).Style(s.Width(s.Fill), s.Height(s.Fill))
}

// reflogRefMenu chooses whose reflog is shown: HEAD or a local branch.
func (a *App) reflogRefMenu(t *tab) {
	rs := &t.reflog
	// Made again as the ref changes: the button's label is the one it was
	// made with.
	ui.DynamicOn(live(a, func() string { return redact.Control(strings.TrimPrefix(rs.ref, "refs/heads/")) }), func(label string) {
		givesWay(ui.PopoverMenuButton(label, func(m *ui.Menu) {
			m.Item("HEAD").OnClick(a.on(func() { rs.ref = "HEAD" }))
			if list := t.s.State.Refs; list != nil {
				n := 0
				for i := range list.Len() {
					name := list.Name(i)
					if !strings.HasPrefix(name, "refs/heads/") {
						continue
					}
					if n++; n > sideLimit {
						break
					}
					// By the full name: two names cleaned for showing may
					// read alike.
					m.Item(redact.Control(strings.TrimPrefix(name, "refs/heads/"))).ID(name).OnClick(a.on(func() { rs.ref = name }))
				}
			}
		}))
	})
}

// reflogRow is a row of the reflog's table: entry e, of key key.
type reflogRow struct {
	e   session.ReflogEntry
	key reflogKey
}

func (a *App) reflogList(t *tab) {
	rs := &t.reflog
	a.keepShown(t, "reflog", func() {
		if rs.ref != rs.shownRef && (rs.entries != nil || rs.err != "") {
			// Another ref's entries are not shown, nor acted on, under this
			// one's name while its own are read.
			rs.entries, rs.keys, rs.err, rs.chosen, rs.chosenID = nil, nil, "", -1, nil
		}
		// Any ref change may have added an entry.
		if refs := t.s.State.Refs; (refs != rs.readFor || rs.ref != rs.readRef) && !rs.loading {
			rs.readFor, rs.readRef, rs.loading = refs, rs.ref, true
			ref := rs.ref
			t.s.Reflog(ref, func(es []session.ReflogEntry, err error) {
				rs.loading = false
				if ref != rs.ref || reopened(err) {
					// A reopen read the refs again: so is the reflog, the
					// entries shown staying till then.
					return
				}
				rs.shownRef, rs.entries, rs.keys, rs.err = ref, es, reflogKeys(es), ""
				if err != nil {
					rs.err = errText(err)
				}
				// Keep the chosen entry chosen as new ones come on top.
				rs.chosen = -1
				for i, e := range es {
					if rs.chosenID != nil && string(e.OID) == string(rs.chosenID) {
						rs.chosen = i
						break
					}
				}
			})
		}
		if rs.chosen >= 0 && rs.chosen < len(rs.entries) {
			rs.chosenID = rs.entries[rs.chosen].OID
		}
	})
	// 0 failed, 1 read the first time, 2 none, 3 the entries.
	ui.DynamicOn(live(a, func() int {
		switch {
		case rs.err != "":
			return 0
		case rs.entries == nil && rs.loading:
			return 1
		case len(rs.entries) == 0:
			return 2
		}
		return 3
	}), func(state int) {
		switch state {
		case 0:
			errorMessage(a.text(func() string { return rs.err }))
		case 1:
			loading("")
		case 2:
			emptyState(locales.ReflogNoEntries())
		default:
			a.reflogTable(t)
		}
	})
}

// reflogTable is the table of the entries of the reflog shown.
func (a *App) reflogTable(t *tab) {
	rs := &t.reflog
	// The rows, made again only as the entries are read again, not on
	// every change of the app's state.
	var (
		rows []reflogRow
		of   []session.ReflogEntry
	)
	items := live(a, func() []reflogRow {
		if len(rs.entries) != len(of) || len(of) > 0 && &rs.entries[0] != &of[0] {
			of = rs.entries
			rows = make([]reflogRow, len(of))
			for i, e := range of {
				rows[i] = reflogRow{e, rs.keys[i]}
			}
		}
		return rows
	})
	keyOf := func(r reflogRow) reflogKey { return r.key }
	sel := chosenKey(a, &rs.chosen, live(a, func() []reflogKey { return rs.keys }))
	cols := []ui.TableColumn{
		{Title: locales.ColumnEntry(), ID: "entry", Width: 110, MinWidth: 60},
		{Title: locales.ColumnMessage(), ID: "message", MinWidth: 80},
		dateColumn(), commitColumn(),
	}
	tbl := savedTable(a, "reflog", &rs.list, items, keyOf, cols, func(r reflogRow, col int) {
		e := r.e
		k := rs.list.ink(func() bool { return sel.Get() == r.key })
		switch col {
		case 0:
			mutedCell(k, e.Selector).Style(s.Font("monospace"))
		case 1:
			ui.Text(redact.Control(e.Message)).Style(s.SingleLine(true))
		case 2:
			mutedCell(k, func() string { return ago(a.clock(), e.Time) })
		case 3:
			hashCell(k, e.OID)
		}
	}).Select(sel).
		RowLabel(func(r reflogRow) string {
			return locales.ReflogEntry(r.e.Selector, redact.Control(r.e.Message))
		}).
		// A menu opened on an entry is built for its item, wherever it is
		// by then as entries came on top.
		CellMenu(func(m *ui.Menu, r reflogRow, _ int) { a.commitItems(m, t, r.e.OID, r.e.Merges) }).
		Label(locales.ReflogEntries()).Style(s.Grow(1))
	keepTop(tbl.Rows, items, keyOf)
	// Given back the focus as a commit is chosen in it or none is.
	pointWhileMade(&rs.detail.list, tbl.Rows.Element)
}

func (a *App) lostList(t *tab) {
	rs := &t.reflog
	// 0 not searched, 1 searching, 2 failed, 3 none, 4 the commits.
	ui.DynamicOn(live(a, func() int {
		switch {
		case !rs.lostSearched:
			return 0
		case rs.lostLoading:
			return 1
		case rs.lostErr != "":
			return 2
		case len(rs.lost) == 0:
			return 3
		}
		return 4
	}), func(state int) {
		switch state {
		case 0:
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(spaceL)).Children(func() {
				ui.Button(locales.ReflogFindLost()).OnClick(a.on(func() { a.findLost(t) }))
			})
		case 1:
			loading("")
		case 2:
			errorMessage(a.text(func() string { return rs.lostErr }))
		case 3:
			emptyState(locales.ReflogNoLost())
		default:
			a.lostTable(t)
		}
	})
}

// findLost looks for the commits nothing reaches any more.
func (a *App) findLost(t *tab) {
	rs := &t.reflog
	rs.lostSearched, rs.lostLoading = true, true
	var search func()
	search = func() {
		t.s.LostCommits(func(l []session.LostCommit, err error) {
			if reopened(err) {
				// Searched again, unless the view was left meanwhile,
				// which ended the search.
				a.askAgain(t, func() {
					if rs.lostLoading {
						search()
					}
				})
				return
			}
			rs.lostLoading, rs.lost, rs.lostErr, rs.lostChosen = false, l, "", -1
			if err != nil {
				rs.lostErr = errText(err)
			}
		})
	}
	search()
}

// lostTable is the table of the commits found lost.
func (a *App) lostTable(t *tab) {
	rs := &t.reflog
	var (
		keys []string
		of   []session.LostCommit
	)
	lostKeys := live(a, func() []string {
		if len(rs.lost) != len(of) || len(of) > 0 && &rs.lost[0] != &of[0] {
			of = rs.lost
			keys = make([]string, len(of))
			for i, l := range of {
				keys[i] = string(l.OID)
			}
		}
		return keys
	})
	items := live(a, func() []session.LostCommit { return rs.lost })
	keyOf := func(l session.LostCommit) string { return string(l.OID) }
	sel := chosenKey(a, &rs.lostChosen, lostKeys)
	tbl := savedTable(a, "lostCommits", &rs.lostList, items, keyOf, commitColumns(), func(l session.LostCommit, col int) {
		k := rs.lostList.ink(func() bool { return sel.Get() == string(l.OID) })
		switch col {
		case 0:
			ui.Text(redact.Control(l.Subject)).Style(s.SingleLine(true))
		case 1:
			mutedCell(k, redact.Control(l.Author))
		case 2:
			mutedCell(k, func() string { return ago(a.clock(), l.Time) })
		case 3:
			hashCell(k, l.OID)
		}
	}).Select(sel).
		RowLabel(func(l session.LostCommit) string { return locales.ReflogLost(redact.Control(l.Subject), l.Author) }).
		CellMenu(func(m *ui.Menu, l session.LostCommit, _ int) { a.commitItems(m, t, l.OID, l.Merges) }).
		Label(locales.ReflogLostList()).Style(s.Grow(1))
	keepTop(tbl.Rows, items, keyOf)
	pointWhileMade(&rs.detail.list, tbl.Rows.Element)
}

// ago says how long before now t was, roughly.
func ago(now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	switch {
	case d < time.Minute:
		return locales.ReflogJustNow()
	case d < time.Hour:
		return locales.ReflogMinutesAgo(int(d / time.Minute))
	case d < 24*time.Hour:
		return locales.ReflogHoursAgo(int(d / time.Hour))
	case d < 60*24*time.Hour:
		return locales.ReflogDaysAgo(int(d / (24 * time.Hour)))
	}
	return t.Format("2006-01-02")
}
