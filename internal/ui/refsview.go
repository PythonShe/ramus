package ui

import (
	"encoding/hex"
	"path/filepath"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/refs"
	"ramus/internal/git/signature"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// refsState is a tab's view of its branches, tags and remotes.
type refsState struct {
	kind int // refsBranches, refsTags, refsRemotes
	// sigs are the verdicts on tags' signatures asked for, by tag object.
	sigs   map[string]*sigResult
	filter string
	// from is the sidebar ref the view was last opened at.
	from string

	info    *session.RefInfo
	readFor *refs.List
	readCfg configRead
	readW   int
	loading bool

	closed map[string]bool
	// closedGen counts folders opened and closed, for the rows key.
	closedGen int
	rows      []refRow
	// items are the rows as the table shows them, each known by its key,
	// the ref's full name or the folder's key in closed; keys are those.
	items []refItem
	keys  []string
	// hasFolders says some row of rows is a folder, so that the names
	// are indented past the arrows.
	hasFolders bool
	rowsFor    rowsKey
	// rowsAsked is the key of rows being grouped off the main thread.
	rowsAsked rowsKey
	list      tableState
	chosen    int
	// byName indexes the branches and tags of byNameFor by full name.
	byName    map[string]int
	byNameFor *session.RefInfo
	// chosenName keeps the row chosen as rows come and go: a ref's full
	// name, or a folder's key in closed.
	chosenName string
	reveal     bool
	// scrollTo is the row to bring into view once the table shows, -1
	// none: the row chosen as the view was opened at it.
	scrollTo int

	prune bool
	ask   confirmState
	// switching is the branch asked to be checked out over local changes.
	switching string
	// deleted are the branches last deleted here, until restored.
	deleted []session.BranchInfo
	dlg     refDialog
	clean   cleanupState
}

const (
	refsBranches = iota
	refsTags
	refsRemotes
)

type rowsKey struct {
	info   *session.RefInfo
	kind   int
	filter string
	gen    int
}

// refDialog asks for the names or URL a write needs.
type refDialog struct {
	open   bool
	title  string
	labels []string
	values []string
	// tag shows the kinds of tag and a message.
	tag     bool
	kind    int
	message string
	button  string
	run     func(d *refDialog) (write.Op, error)
	err     string
}

// cleanupState lists the branches that can go, to delete those picked.
type cleanupState struct {
	open bool
	base string
	// stop cancels the search running.
	stop    func()
	loading bool
	err     string
	found   []session.Candidate
	picked  []bool
	// gen counts the searches that found branches: picked is another
	// slice for each.
	gen int
}

// refItem is a row of the branch or tag table: the row, the details its
// ref is among, and its key.
type refItem struct {
	refRow
	info *session.RefInfo
	key  string
	// folders says some row is a folder, so that the names are indented
	// past the arrows.
	folders bool
}

func newRefsState() refsState {
	return refsState{chosen: -1, closed: map[string]bool{}, prune: true, scrollTo: -1}
}

// showRef opens the view at a ref chosen in the sidebar.
func (rs *refsState) showRef(name string) {
	if name == rs.from {
		return
	}
	rs.from = name
	rs.kind = refsBranches
	if strings.HasPrefix(name, "refs/tags/") {
		rs.kind = refsTags
	}
	rs.chosenName, rs.filter, rs.reveal = name, "", true
}

// loadRefs reads the refs again after a ref or a write changed them.
func (a *App) loadRefs(t *tab) {
	rs := &t.refs
	st := t.s.State
	cfg := t.configRead()
	if rs.loading || (st.Refs == rs.readFor && cfg == rs.readCfg && t.s.Writes == rs.readW && rs.info != nil) {
		return
	}
	rs.readFor, rs.readCfg, rs.readW, rs.loading = st.Refs, cfg, t.s.Writes, true
	t.s.LoadRefInfo(func(info session.RefInfo) {
		rs.loading = false
		if reopened(info.Err) {
			// A reopen read the refs again: so is this, as shown next,
			// the branches shown staying till then.
			rs.readFor = nil
			return
		}
		rs.info = &info
	})
}

func (a *App) refsView(t *tab) {
	rs := &t.refs
	a.keep(func() {
		// The router keeps a page left in its history: it reads only
		// while it shows, as leaving it stopped its reads.
		if t.shown != "refs" && !strings.HasPrefix(t.shown, "refs/") {
			return
		}
		a.loadRefs(t)
		if rs.kind == refsBranches {
			a.loadPulls(t)
		}
	})
	ro := a.when(func() bool { return t.s.Queue == nil })
	noHead := a.when(func() bool { return t.s.Queue == nil || len(t.s.State.Head.OID) == 0 })
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
			ui.Segmented(field(a, &rs.kind), locales.RefsBranches(), locales.RefsTags(), locales.RefsRemotes())
			ui.Show(a.when(func() bool { return rs.kind != refsRemotes }), func() {
				f := ui.SearchField(field(a, &rs.filter)).Placeholder(locales.CommonFilter())
				pointWhileMade(&a.find.refs, f)
				f.Label(locales.CommonFilter()).Style(s.Width(fieldMedium))
			})
			ui.Spacer()
			a.remoteMenus(t)
			ui.DynamicOn(live(a, func() int { return rs.kind }), func(kind int) {
				switch kind {
				case refsBranches:
					ui.Show(a.when(func() bool { return len(rs.deleted) > 0 }), func() {
						ui.Text(a.text(func() string {
							d := rs.deleted
							switch len(d) {
							case 0:
								return ""
							case 1:
								return locales.RefsDeletedBranch(redact.Control(strings.TrimPrefix(d[0].Name, "refs/heads/")), d[0].Commit[:min(10, len(d[0].Commit))])
							}
							return locales.RefsDeletedBranches(len(d))
						})).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
						ui.Button(locales.RefsRestore()).Disabled(ro).OnClick(a.on(func() {
							a.restoreBranches(t, rs.deleted)
						}))
					})
					ui.Button(locales.RefsCleanUp()).Disabled(a.when(func() bool { return rs.info == nil })).OnClick(a.on(func() {
						a.openCleanup(t)
					}))
					ui.Button(locales.KeysNewBranch()).Disabled(noHead).OnClick(a.on(func() {
						a.branchUI = branchDialog{open: true, t: t, commit: hex.EncodeToString(t.s.State.Head.OID), checkout: true}
					}))
				case refsTags:
					ui.Button(locales.RefsNewTag()).Disabled(noHead).OnClick(a.on(func() {
						a.tagDialog(t, "HEAD")
					}))
				case refsRemotes:
					ui.Button(locales.RefsAddRemote()).Disabled(ro).OnClick(a.on(func() {
						rs.dlg = refDialog{open: true, title: locales.RefsAddRemoteTitle(), labels: []string{locales.RefsName(), locales.CommonURL()}, values: []string{"", ""}, button: locales.RefsAdd(),
							run: func(d *refDialog) (write.Op, error) {
								return write.AddRemote(t.s.Where(), strings.TrimSpace(d.values[0]), strings.TrimSpace(d.values[1]))
							}}
					}))
				}
			})
		})
		const (
			showLoading = -1
			showErr     = -2
		)
		ui.DynamicOn(live(a, func() int {
			switch {
			case rs.info == nil:
				return showLoading
			case rs.info.Err != nil:
				return showErr
			}
			return rs.kind
		}), func(show int) {
			switch show {
			case showLoading:
				loading("")
			case showErr:
				errorMessage(a.text(func() string {
					if rs.info == nil || rs.info.Err == nil {
						return ""
					}
					return errText(rs.info.Err)
				}))
			case refsRemotes:
				a.remoteList(t)
			default:
				a.refList(t, show)
			}
		})
	})
	a.cleanupView(t)
}

// refNames are the branch or tag names shown, without their prefix.
func refNames(info *session.RefInfo, kind int) []string {
	var out []string
	if kind == refsBranches {
		for _, b := range info.Branches {
			out = append(out, strings.TrimPrefix(b.Name, "refs/heads/"))
		}
		return out
	}
	for _, tg := range info.Tags {
		out = append(out, strings.TrimPrefix(tg.Name, "refs/tags/"))
	}
	return out
}

// closedPrefix keys a list's closed folders in refsState.closed.
func closedPrefix(kind int) string {
	if kind == refsTags {
		return "t:"
	}
	return "b:"
}

// refList is the list of branches or of tags, kind, of tab t.
func (a *App) refList(t *tab, kind int) {
	rs := &t.refs
	prefix := closedPrefix(kind)
	a.keep(func() {
		info := rs.info
		if info == nil || info.Err != nil {
			return
		}
		key := rowsKey{info, kind, rs.filter, rs.closedGen}
		if key != rs.rowsFor && key != rs.rowsAsked {
			// Grouped off the main thread: tens of thousands of refs take
			// milliseconds. The rows shown stay until the new ones come.
			rs.rowsAsked = key
			// The folders closed in this list, by path, as groupRefs takes them.
			closed, update := map[string]bool{}, a.Update
			for k, v := range rs.closed {
				if folder, ok := strings.CutPrefix(k, prefix); ok {
					closed[folder] = v
				}
			}
			a.goWork(t, func() {
				rows := groupRefs(refNames(key.info, key.kind), key.filter, closed)
				folders := slices.ContainsFunc(rows, func(r refRow) bool { return r.idx < 0 })
				items, keys := make([]refItem, len(rows)), make([]string, len(rows))
				for i, r := range rows {
					name := prefix + r.folder
					if r.idx >= 0 {
						name = fullRef(key.info, key.kind, r.idx)
					}
					items[i], keys[i] = refItem{r, key.info, name, folders}, name
				}
				update(func() {
					if rs.rowsAsked != key {
						return
					}
					rs.rows, rs.items, rs.keys, rs.rowsFor = rows, items, keys, key
					rs.hasFolders = folders
					rs.chosen = -1
					for i, name := range keys {
						if name == rs.chosenName {
							rs.chosen = i
							if rs.reveal {
								rs.scrollTo = i
							}
						}
					}
					rs.reveal = false
				})
			})
		}
		if rs.rowsFor.kind == kind && rs.chosen >= 0 && rs.chosen < len(rs.keys) {
			// A folder opened or closed stays chosen, for the keys.
			rs.chosenName = rs.keys[rs.chosen]
		}
	})
	const (
		showLoading = iota
		showNone
		showRows
	)
	ui.DynamicOn(live(a, func() int {
		switch {
		case rs.rowsFor.info == nil || rs.rowsFor.kind != kind:
			return showLoading
		case len(rs.rows) == 0:
			return showNone
		}
		return showRows
	}), func(show int) {
		switch show {
		case showLoading:
			loading("")
		case showNone:
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
				ui.Text(a.text(func() string {
					switch {
					case kind == refsTags && rs.filter != "":
						return locales.RefsNoTagsMatch()
					case kind == refsTags:
						return locales.RefsNoTags()
					case rs.filter != "":
						return locales.RefsNoBranchesMatch()
					}
					return locales.RefsNoBranches()
				})).Style(s.TextColor(s.Palette.TextMuted))
			})
		default:
			a.refTable(t, kind)
		}
	})
}

// refTable is the table of the branches or the tags, kind, of tab t, as
// grouped in folders.
func (a *App) refTable(t *tab, kind int) {
	rs := &t.refs
	prefix := closedPrefix(kind)
	// The rows index the ref details they were grouped from, which stay
	// shown until the rows of newer ones come.
	items := func() []refItem {
		if rs.rowsFor.kind != kind {
			return nil
		}
		return rs.items
	}
	// Rows are known by the ref or folder they show: a menu opened on one
	// acts on the item chosen, by then perhaps at another index as the
	// refs regrouped.
	sel := chosenKey(a, &rs.chosen, live(a, func() []string { return rs.keys }))
	folderOpen := func(folder string) bool { return !rs.closed[prefix+folder] || rs.filter != "" }
	toggle := func(folder string) {
		k := prefix + folder
		rs.closed[k] = !rs.closed[k]
		rs.closedGen++
	}
	isHead := func(name string) bool {
		head := t.s.State.Head
		return !head.Detached && name == head.Target
	}
	table, cols := "branches", []ui.TableColumn{
		{Title: locales.ColumnName(), ID: "name", Width: nameColumn, MinWidth: 120},
		{Title: locales.ColumnUpstream(), ID: "upstream", Width: 190, MinWidth: 60},
		{Title: locales.ColumnLastCommit(), ID: "subject", MinWidth: 80},
		// Wide enough for the Switch button, and for "57 minutes ago".
		dateColumn(),
	}
	if kind == refsTags {
		table, cols = "tags", []ui.TableColumn{
			cols[0],
			{Title: locales.ColumnKind(), ID: "kind", Width: 100, MinWidth: 60},
			{Title: locales.ColumnMessage(), ID: "subject", MinWidth: 80},
			dateColumn(),
		}
	}
	tbl := savedTable(a, table, &rs.list, items, func(r refItem) string { return r.key }, cols, func(r refItem, col int) {
		k := rs.list.ink(func() bool { return sel.Get() == r.key })
		chosen := func() bool { return sel.Get() == r.key }
		info := r.info
		if r.idx < 0 {
			if col != 0 {
				return
			}
			ui.Row().Style(s.Grow(1), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				ui.Box().Style(s.Width(float32(r.depth) * treeIndent))
				open := func() bool { a.track(); return folderOpen(r.folder) }
				ui.Icon(func() *ui.SVG { return disclosure(open()) }).Style(s.FontSize(iconSmall), s.TextColor(k.Muted), s.Width(iconMedium)).
					Label(func() string { return locales.RefsFolderToggle(openState(open())) }).
					OnClick(a.on(func() { toggle(r.folder) }))
				ui.Text(redact.Control(r.label)+"/").Style(s.SingleLine(true), s.Grow(1))
			})
			return
		}
		if col == 0 {
			// Indented as deep as the ref is, in a column as wide at
			// every depth, so the columns after it line up.
			var b session.BranchInfo
			full := ""
			if kind == refsBranches {
				b = info.Branches[r.idx]
				full = strings.TrimPrefix(b.Name, "refs/heads/")
			} else {
				full = strings.TrimPrefix(info.Tags[r.idx].Name, "refs/tags/")
			}
			ui.Row().Style(s.Grow(1), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				indent := float32(r.depth) * treeIndent
				if r.folders {
					// Room for the arrow, which the folders' rows have.
					indent += iconMedium + spaceM
				}
				ui.Box().Style(s.Width(indent))
				name := ui.Text(redact.Control(r.label)).Style(s.SingleLine(true), s.Grow(1)).TruncateMiddle().Tooltip(redact.Control(full))
				if kind == refsBranches {
					name.Style(s.When(a.when(func() bool { return isHead(b.Name) }), s.FontWeight(s.Bold)))
				}
				if b.Worktree != "" {
					ui.Text(locales.RefsInWorktree(redact.Control(filepath.Base(b.Worktree)))).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true)).Description(locales.RefsCheckedOutIn(redact.Control(b.Worktree)))
				}
				if on := stackedOn(info, b.Name); on != "" {
					ui.Text(locales.RefsOnBranch(redact.Control(on))).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true)).Description(locales.RefsStackedOn(redact.Control(on)))
				}
				if kind == refsBranches {
					type pull struct {
						p  session.PullInfo
						ok bool
					}
					ui.DynamicOn(live(a, func() pull {
						p, ok := t.pulls.by[b.Name]
						return pull{p, ok && a.Settings.PullRequests}
					}), func(p pull) {
						if p.ok {
							pullBadge(k, p.p)
						}
					})
					a.stackBadge(k, t, info, b)
				}
			})
			return
		}
		// when is the date column's text, the ref's time from now.
		when := func(at int64) func() string { return func() string { return ago(a.clock(), time.Unix(at, 0)) } }
		if kind == refsBranches {
			b := info.Branches[r.idx]
			switch col {
			case 1:
				ui.Row().Style(s.Gap(spaceS), s.Align(s.Center)).Children(func() {
					color := k.Muted
					if b.Gone {
						color = k.Warning
					}
					ui.Text(tracking(b)).Style(s.FontSize(textSmall), s.SingleLine(true), s.Shrink(1), s.TextColor(color)).TruncateMiddle()
					// The counts apart from the name.
					if !b.Gone {
						aheadBehind(k, b.Ahead, b.Behind, strings.TrimPrefix(b.Upstream, "refs/remotes/"))
					}
				})
			case 2:
				ui.Text(redact.Control(b.Subject)).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true))
			case 3:
				// The branch chosen offers to switch to it where its time
				// is, so that the row keeps its width and its height;
				// hovering changes nothing, as in the other lists. In the
				// small text of the column it is lower than the row's name in
				// any font, as a font a little taller grows the row. One
				// checked out in another worktree cannot be switched to.
				// Beside it, the button of the row's menu.
				ui.DynamicOn(chosen, func(chosen bool) {
					if !chosen {
						ui.Text(when(b.Time)).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true))
						return
					}
					ui.Row().Style(s.Grow(1), s.Gap(spaceXS), s.Align(s.Center)).Children(func() {
						ui.Show(a.when(func() bool { return !isHead(b.Name) && b.Worktree == "" && t.s.Queue != nil }), func() {
							ui.Button(locales.RefsSwitch()).Label(locales.RefsSwitchTo(redact.Control(r.label))).Style(s.FontSize(textSmall), s.Padding(0, spaceM)).
								OnClick(a.on(func() { a.checkOut(t, b) }))
							ui.Spacer()
						}, func() {
							ui.Text(when(b.Time)).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true), s.Shrink(1), s.Grow(1))
						})
						rowMenuButton(k, locales.RefsActionsFor(redact.Control(r.label)), func(m *ui.Menu) { a.branchMenu(m, t, b, a.on) })
					})
				})
			}
			return
		}
		tg := info.Tags[r.idx]
		switch col {
		case 1:
			kind := locales.RefsTagKindLightweight()
			switch {
			case tg.Signed:
				kind = locales.RefsTagKindSigned()
			case tg.Annotated:
				kind = locales.RefsTagKindAnnotated()
			}
			ui.Text(kind).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true))
		case 2:
			type verdict struct {
				v  *sigResult
				ok bool
			}
			ui.DynamicOn(live(a, func() verdict {
				v, ok := rs.sigs[tg.Object]
				return verdict{v, ok}
			}), func(v verdict) {
				if v.ok {
					sigText(k, v.v)
					return
				}
				ui.Text(redact.Control(tg.Subject)).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true))
			})
		case 3:
			ui.DynamicOn(chosen, func(chosen bool) {
				if !chosen {
					ui.Text(when(tg.Time)).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true))
					return
				}
				ui.Row().Style(s.Grow(1), s.Gap(spaceXS), s.Align(s.Center)).Children(func() {
					ui.Text(when(tg.Time)).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true), s.Shrink(1), s.Grow(1))
					rowMenuButton(k, locales.RefsActionsFor(redact.Control(r.label)), func(m *ui.Menu) { a.tagMenu(m, t, tg, a.on) })
				})
			})
		}
	}).Select(sel).
		RowLabel(func(r refItem) string {
			if r.idx < 0 {
				return locales.RefsFolderLabel(openState(folderOpen(r.folder)), redact.Control(r.folder))
			}
			return redact.Control(r.label)
		}).
		CellMenu(func(m *ui.Menu, r refItem, _ int) {
			switch {
			case r.idx < 0:
			case kind == refsBranches:
				a.branchMenu(m, t, r.info.Branches[r.idx], a.on)
			default:
				a.tagMenu(m, t, r.info.Tags[r.idx], a.on)
			}
		}).
		// A double click or Enter checks a branch out, as its menu's first
		// item does, and opens or closes a folder.
		OnActivate(func(r refItem) {
			switch {
			case r.idx < 0 && rs.filter == "":
				toggle(r.folder)
			case r.idx >= 0 && kind == refsBranches:
				a.checkOut(t, r.info.Branches[r.idx])
			}
			a.changed()
		}).
		Label(locales.RefsListLabel()).Style(s.Grow(1))
	// Right and Left open and close a folder, as a tree's.
	tbl.Rows.OnKey(func(ev ui.KeyEvent) bool {
		if ev.Mods != 0 || ev.Key != ui.KeyRight && ev.Key != ui.KeyLeft || rs.filter != "" {
			return false
		}
		r, ok := rs.chosenItem(kind)
		if !ok || r.idx >= 0 {
			return false
		}
		if shut := rs.closed[prefix+r.folder]; shut != (ev.Key == ui.KeyRight) {
			return false
		}
		toggle(r.folder)
		a.changed()
		return true
	})
	// The row the view was opened at, once its rows came. Otherwise the
	// rows are filtered as the user types and regrouped as folders open:
	// the list stays where it is scrolled, by rows, not with the row at
	// its top. Grouped anew, each set of rows has an array of its own.
	type place struct {
		rows *refItem
		to   int
	}
	ui.Watch(live(a, func() place {
		if len(rs.items) == 0 {
			return place{nil, rs.scrollTo}
		}
		return place{&rs.items[0], rs.scrollTo}
	}), func(v, prev place) {
		switch {
		case v.to >= 0:
			rs.scrollTo = -1
			tbl.Rows.ScrollTo(v.to, s.Center)
		case prev.rows != nil && v.rows != nil && v.rows != prev.rows:
			// As the last frame showed it, before the rows came.
			first, _ := tbl.Rows.Visible()
			tbl.Rows.ScrollTo(max(first, 0), s.Start)
		}
	})
}

// chosenItem is the row of the list kind chosen, if one is.
func (rs *refsState) chosenItem(kind int) (refItem, bool) {
	if rs.rowsFor.kind != kind || rs.chosen < 0 || rs.chosen >= len(rs.items) {
		return refItem{}, false
	}
	return rs.items[rs.chosen], true
}

// rowMenuButton is the … at the end of a row that opens the menu its
// right-click does, named label, in the row's ink k: a menu found only by
// a right-click is one many never find.
func rowMenuButton(k ink, label string, build func(m *ui.Menu)) {
	hovered := ui.NewSignal(false)
	b := ui.ButtonBase().Label(label).Tooltip(label).Style(s.Radius(radiusSmall), s.Padding(0, spaceXS), s.NoShrink(true),
		// A wash of the ink shows on the row's colour, chosen or not.
		s.Background(func() s.Color {
			if hovered.Get() {
				return k.Muted().Alpha(0.15)
			}
			return s.Transparent
		})).
		OnHover(hovered.Set)
	b.Children(func() {
		ui.Icon(glyphs().more).Style(s.FontSize(iconMedium), s.TextColor(k.Muted))
	})
	b.Menu(build)
}

// verifyTag asks git about a tag's signature, shown in its row in place
// of its subject. It is kept by the tag object, so a tag made again is
// asked about again.
func (a *App) verifyTag(t *tab, tg session.TagInfo) {
	rs := &t.refs
	if rs.sigs == nil {
		rs.sigs = map[string]*sigResult{}
	}
	obj := tg.Object
	rs.sigs[obj] = nil
	t.s.Verify("", tg.Name, func(st signature.Status, err error) {
		if v, ok := rs.sigs[obj]; ok && v == nil && reopened(err) {
			// Asked again of the repository open now, still checking.
			a.askAgain(t, func() {
				if v, ok := rs.sigs[obj]; ok && v == nil {
					a.verifyTag(t, tg)
				}
			})
			return
		}
		if _, ok := rs.sigs[obj]; ok {
			rs.sigs[obj] = &sigResult{st: st, err: err}
		}
	})
}

// nameColumn is the width of the branch and tag name column.
const nameColumn = 340

// sidebarRefMenu gives a branch or tag in the sidebar the menu it has in
// the branches view, once the refs are read.
func (a *App) sidebarRefMenu(it ui.Element, t *tab, name string) {
	if strings.HasPrefix(name, "refs/remotes/") {
		it.ContextMenu(func(m *ui.Menu) { a.remoteBranchMenu(m, t, name, a.on) })
		return
	}
	if !strings.HasPrefix(name, "refs/heads/") && !strings.HasPrefix(name, "refs/tags/") {
		return
	}
	rs := &t.refs
	it.ContextMenu(func(m *ui.Menu) {
		if !a.refIndex(t) {
			return
		}
		i, ok := rs.byName[name]
		if !ok {
			return
		}
		if strings.HasPrefix(name, "refs/heads/") {
			a.branchMenu(m, t, rs.info.Branches[i], a.on)
		} else {
			a.tagMenu(m, t, rs.info.Tags[i], a.on)
		}
	})
}

// remoteBranchMenu is what can be done with a remote branch, name a full
// ref name: as much as a local branch allows, and deleting it where it
// lives. on makes the handler of what an item does: a.on, or that with
// what the menu's place does besides, as the branch picker closing.
func (a *App) remoteBranchMenu(m *ui.Menu, t *tab, name string, on func(func()) func()) {
	ro := t.s.Queue == nil
	head := t.s.State.Head
	short := strings.TrimPrefix(name, "refs/remotes/")
	// What is deleted on the remote is what its fetch refspec maps there
	// from, not what the name looks like; the item says the remote the
	// name starts with when none does.
	remote, branch, mapped := "", "", false
	if r := t.s.Repo; r != nil {
		remote, branch, mapped = write.RemoteBranchOf(r.Config(), name)
	}
	if !mapped {
		remote, _, _ = strings.Cut(short, "/")
	}
	var tip []byte
	if l := t.s.State.Refs; l != nil {
		if i, ok := l.Find(name); ok {
			tip = l.OID(i)
		}
	}
	commit := hex.EncodeToString(tip)
	isHead := strings.HasSuffix(name, "/HEAD")
	m.Item(locales.RefsSwitch()).Disabled(ro || isHead).OnClick(on(func() { a.checkOutRemote(t, name) }))
	m.Item(locales.RefsNewWorktree()).Disabled(ro).OnClick(on(func() { a.openAddWorktree(t, name) }))
	into := "HEAD"
	if !head.Detached {
		into = strings.TrimPrefix(head.Target, "refs/heads/")
	}
	m.Item(locales.RefsMergeInto(redact.Control(into))).Disabled(ro || isHead).OnClick(on(func() { a.openMerge(t, name) }))
	m.Item(locales.RefsCompareWith(redact.Control(into))).Disabled(len(head.OID) == 0 || len(tip) == 0).
		OnClick(on(func() { a.compareBranches(t, head.OID, tip, into, short, 0) }))
	m.Separator()
	m.Item(locales.CommitCreateBranchHere()).Disabled(ro || len(tip) == 0).OnClick(on(func() {
		a.branchUI = branchDialog{open: true, t: t, commit: commit, from: name, checkout: true}
	}))
	m.Item(locales.RefsCreateTagHere()).Disabled(ro || len(tip) == 0).OnClick(on(func() { a.tagDialog(t, commit) }))
	m.Separator()
	m.Item(locales.RefsDeleteOnRemote(redact.Control(remote))).Disabled(ro || isHead || !mapped || len(tip) == 0).Danger().OnClick(on(func() {
		a.confirm = confirmState{open: true, title: locales.RefsDeleteRemoteBranchTitle(redact.Control(branch), redact.Control(remote)),
			message: locales.RefsDeleteRemoteBranchMessage(), button: locales.CommonDelete(),
			run: func() {
				op, err := write.DeleteRemoteBranch(t.s.Where(), remote, branch, commit)
				a.submit(t, op, err)
			}}
	}))
	m.Item(locales.RefsCopyName()).OnClick(on(func() { a.clip = short }))
	a.historyRefItems(m, t, name, on)
}

// refIndex reads the refs when they are not and indexes the branches and
// tags by full name in refsState.byName; it reports whether they are
// read.
func (a *App) refIndex(t *tab) bool {
	a.loadRefs(t)
	rs := &t.refs
	if rs.info == nil {
		return false
	}
	if rs.byNameFor != rs.info {
		rs.byNameFor, rs.byName = rs.info, map[string]int{}
		for i, b := range rs.info.Branches {
			rs.byName[b.Name] = i
		}
		for i, tg := range rs.info.Tags {
			rs.byName[tg.Name] = i
		}
	}
	return true
}

// sidebarSwitch switches to the branch a double click chose in the
// sidebar, as a double click does in the branches view. In a repository
// opened read-only it does nothing, as its menu items are off.
func (a *App) sidebarSwitch(t *tab, name string) {
	if t.s.Queue == nil {
		return
	}
	switch {
	case strings.HasPrefix(name, "refs/remotes/"):
		if !strings.HasSuffix(name, "/HEAD") {
			a.checkOutRemote(t, name)
		}
	case strings.HasPrefix(name, "refs/heads/"):
		a.switchTo(t, name)
	}
}

func fullRef(info *session.RefInfo, kind, idx int) string {
	if kind == refsBranches {
		return info.Branches[idx].Name
	}
	return info.Tags[idx].Name
}

// stackedOn is the branch name is stacked on, short, or "".
func stackedOn(info *session.RefInfo, name string) string {
	for _, st := range info.Stacks {
		if i := slices.Index(st, name); i > 0 {
			return strings.TrimPrefix(st[i-1], "refs/heads/")
		}
	}
	return ""
}

// tracking says where a branch is against its upstream.
func tracking(b session.BranchInfo) string {
	if b.Upstream == "" {
		return ""
	}
	up := redact.Control(strings.TrimPrefix(b.Upstream, "refs/remotes/"))
	if b.Gone {
		return locales.RefsUpstreamGone(up)
	}
	return up
}

// branchMenu is what can be done with a local branch; on makes the
// handler of what an item does, as for remoteBranchMenu.
func (a *App) branchMenu(m *ui.Menu, t *tab, b session.BranchInfo, on func(func()) func()) {
	ro := t.s.Queue == nil
	head := t.s.State.Head
	current := !head.Detached && head.Target == b.Name
	short := strings.TrimPrefix(b.Name, "refs/heads/")
	w, seen := t.s.Where(), t.s.Seen()
	m.Item(locales.RefsSwitch()).Disabled(ro || current).OnClick(on(func() { a.checkOut(t, b) }))
	m.Item(locales.RefsNewWorktree()).Disabled(ro || current || b.Worktree != "").OnClick(on(func() { a.openAddWorktree(t, b.Name) }))
	into := "HEAD"
	if !head.Detached {
		into = strings.TrimPrefix(head.Target, "refs/heads/")
	}
	m.Item(locales.RefsMergeInto(redact.Control(into))).Disabled(ro || current).OnClick(on(func() { a.openMerge(t, b.Name) }))
	m.Item(locales.RefsRebaseOnto(redact.Control(into))).Disabled(ro || current || head.Detached).OnClick(on(func() {
		op, err := write.Rebase(w, b.Name, t.s.LocalBranches(), seen)
		a.submitRewrite(t, op, err)
	}))
	m.Item(locales.RefsCompareWith(redact.Control(into))).Disabled(current || len(head.OID) == 0).OnClick(on(func() {
		if id, err := hex.DecodeString(b.Commit); err == nil {
			a.compareBranches(t, head.OID, id, into, short, 0)
		}
	}))
	if info := t.refs.info; info != nil {
		if st := info.StackOf(b.Name); len(st) > 1 {
			m.Item(locales.RefsPushStack(len(st))).Disabled(ro).OnClick(on(func() {
				if _, err := t.s.PushStack(st); err != nil {
					a.notice = errText(err)
				}
			}))
		}
	}
	m.Separator()
	m.Item(locales.CommitCreateBranchHere()).Disabled(ro).OnClick(on(func() {
		a.branchUI = branchDialog{open: true, t: t, commit: b.Commit, from: b.Name, checkout: true}
	}))
	m.Item(locales.RefsCreateTagHere()).Disabled(ro).OnClick(on(func() { a.tagDialog(t, b.Commit) }))
	m.Item(locales.RefsRenameItem()).Disabled(ro).OnClick(on(func() {
		t.refs.dlg = refDialog{open: true, title: locales.RefsRenameTitle(redact.Control(short)), labels: []string{locales.RefsNewName()}, values: []string{short}, button: locales.CommonRename(),
			run: func(d *refDialog) (write.Op, error) {
				return write.RenameBranch(w, b.Name, strings.TrimSpace(d.values[0]), seen)
			}}
	}))
	m.Item(locales.RefsDeleteItem()).Disabled(ro || current).Danger().OnClick(on(func() { a.deleteBranches(t, []session.BranchInfo{b}) }))
	m.Separator()
	m.Item(locales.RefsCopyName()).OnClick(on(func() { a.clip = short }))
	a.pullItems(m, t, b)
	m.Separator()
	pin := locales.RefsPinToTop()
	if slices.Contains(t.prefs.pinned, b.Name) {
		pin = locales.RefsUnpin()
	}
	m.Item(pin).Disabled(!t.prefs.loaded).OnClick(on(func() { a.toggleRef(t, &t.prefs.pinned, b.Name) }))
	a.historyRefItems(m, t, b.Name, on)
}

// historyRefItems hide a ref from history, show it again, or show it
// alone.
func (a *App) historyRefItems(m *ui.Menu, t *tab, name string, on func(func()) func()) {
	hide := locales.RefsHideInHistory()
	if slices.Contains(t.prefs.hidden, name) {
		hide = locales.RefsShowInHistory()
	}
	m.Item(hide).Disabled(!t.prefs.loaded).OnClick(on(func() { a.toggleRef(t, &t.prefs.hidden, name) }))
	m.Item(locales.RefsShowOnlyInHistory()).OnClick(on(func() {
		hf := &t.hist.filter
		hf.only, hf.open = name, true
		if i := slices.Index(t.prefs.hidden, name); i >= 0 {
			a.toggleRef(t, &t.prefs.hidden, name)
		} else {
			a.applyHistoryFilter(t)
		}
		t.sel = "history"
	}))
}

// checkOut switches to a branch, asking first what to do with local
// changes when there are some.
func (a *App) checkOut(t *tab, b session.BranchInfo) {
	if t.s.Queue == nil {
		return
	}
	if b.Worktree != "" {
		a.elsewhereUI = elsewhere{open: true, branch: b.Name, folder: b.Worktree}
		return
	}
	if st := t.s.State.Status; st != nil && st.Len() > 0 {
		t.refs.switching = b.Name
		return
	}
	a.submit(t, write.SwitchWith(t.s.Where(), b.Name, write.CarryChanges, t.s.Seen()), nil)
}

// switchAsk asks what to do with the local changes as the branch
// checkOut was asked for is checked out, while it is set.
func (a *App) switchAsk(t *tab) {
	rs := &t.refs
	ui.DynamicOn(live(a, func() string { return rs.switching }), func(branch string) {
		if branch == "" {
			return
		}
		// Counted as a.modal counts its dialogs: the app menu's commands
		// wait while it is up.
		a.modals++
		ui.OnCleanup(func() { a.modals-- })
		open := ui.NewSignal(true)
		ui.Watch(open.Get, func(v, _ bool) {
			if !v && rs.switching == branch {
				rs.switching = ""
				a.changed()
			}
		})
		name := redact.Control(strings.TrimPrefix(branch, "refs/heads/"))
		ui.AlertDialog(open, locales.RefsSwitchTitle(name), locales.RefsSwitchMessage(),
			ui.AlertButton{Label: locales.RefsCarryThem(), OnClick: a.on(func() {
				a.submit(t, write.SwitchWith(t.s.Where(), branch, write.CarryChanges, t.s.Seen()), nil)
			})},
			ui.AlertButton{Label: locales.RefsStashThem(), OnClick: a.on(func() {
				a.submit(t, write.SwitchWith(t.s.Where(), branch, write.StashChanges, t.s.Seen()), nil)
			})},
			ui.AlertButton{Label: locales.CommonCancel()})
	})
}

// deleteBranches asks, naming each branch's commit, then deletes them,
// each with the worktree that has it. Each is backed up first, and each
// delete is undone on its own.
func (a *App) deleteBranches(t *tab, bs []session.BranchInfo) {
	if len(bs) == 0 {
		return
	}
	title := locales.RefsDeleteBranchesTitle(len(bs))
	if len(bs) == 1 {
		b := bs[0]
		title = locales.RefsDeleteBranchTitle(redact.Control(strings.TrimPrefix(b.Name, "refs/heads/")), b.Commit[:min(10, len(b.Commit))])
	}
	msg := locales.RefsDeleteBranchesMessage()
	var wts []string
	for _, b := range bs {
		if b.Worktree != "" {
			wts = append(wts, b.Worktree)
		}
	}
	if len(wts) > 0 {
		msg = locales.RefsDeleteBranchesWorktreesMessage(strings.Join(wts, ", "))
	}
	w, seen := t.s.Where(), t.s.Seen()
	t.refs.ask = confirmState{open: true, title: title, message: msg, button: locales.CommonDelete(), run: func() {
		for _, b := range bs {
			a.submit(t, write.DeleteBranch(w, b.Name, b.Commit, true, b.Worktree, seen), nil)
		}
		t.refs.deleted = bs
	}}
}

// restoreBranches makes deleted branches again at the commits they were
// at; a worktree removed with one is not made again.
func (a *App) restoreBranches(t *tab, bs []session.BranchInfo) {
	w, seen := t.s.Where(), t.s.Seen()
	for _, b := range bs {
		op, err := write.CreateBranch(w, b.Name, b.Commit, false, seen)
		op.Name = locales.RefsRestoreBranchJob(strings.TrimPrefix(b.Name, "refs/heads/"), b.Commit[:min(12, len(b.Commit))])
		a.submit(t, op, err)
	}
	t.refs.deleted = nil
}

// tagMenu is what can be done with a tag; on makes the handler of what
// an item does, as for remoteBranchMenu.
func (a *App) tagMenu(m *ui.Menu, t *tab, tg session.TagInfo, on func(func()) func()) {
	ro := t.s.Queue == nil
	short := strings.TrimPrefix(tg.Name, "refs/tags/")
	m.Item(locales.RefsCheckOut()).Disabled(ro || tg.Commit == "").OnClick(on(func() {
		a.submit(t, write.Detach(t.s.Where(), tg.Commit, t.s.Seen()), nil)
	}))
	var remotes []session.RemoteInfo
	if t.refs.info != nil {
		remotes = t.refs.info.Remotes
	}
	m.Submenu(locales.RefsPushTo(), func(sub *ui.Menu) {
		for _, r := range remotes {
			sub.Item(redact.Control(r.Name)).Disabled(ro).OnClick(on(func() {
				op, err := write.PushTag(t.s.Where(), r.Name, short)
				a.submit(t, op, err)
			}))
		}
	}).Disabled(len(remotes) == 0)
	m.Item(locales.RefsDeleteItem()).Disabled(ro).Danger().OnClick(on(func() {
		t.refs.ask = confirmState{open: true, title: locales.RefsDeleteTagTitle(redact.Control(short), tg.Object[:min(10, len(tg.Object))]),
			message: locales.RefsDeleteTagMessage(), button: locales.CommonDelete(),
			run: func() { a.submit(t, write.DeleteTag(t.s.Where(), short, tg.Object), nil) }}
	}))
	if tg.Signed {
		m.Item(locales.RefsCheckSignature()).OnClick(on(func() { a.verifyTag(t, tg) }))
	}
	m.Separator()
	m.Item(locales.RefsCopyName()).OnClick(on(func() { a.clip = short }))
}

// tagDialog asks for a tag to make at commit.
func (a *App) tagDialog(t *tab, commit string) {
	shown := commit
	if len(shown) > 10 {
		shown = shown[:10]
	}
	t.refs.dlg = refDialog{open: true, title: locales.RefsCreateTagTitle(shown), labels: []string{locales.RefsTagName()}, values: []string{""}, tag: true, kind: 1, button: locales.CommonCreate(),
		run: func(d *refDialog) (write.Op, error) {
			kinds := []write.TagKind{write.Lightweight, write.Annotated, write.Signed}
			return write.CreateTag(t.s.Where(), strings.TrimSpace(d.values[0]), commit, kinds[d.kind], d.message)
		}}
}

// refDialogView shows d while it is open: the names or URL a write of
// tab t needs.
func (a *App) refDialogView(d *refDialog, t *tab) {
	a.modal(&d.open, func(ui.Element) {
		empty := func() bool {
			for _, v := range d.values {
				if strings.TrimSpace(v) == "" {
					return true
				}
			}
			return false
		}
		run := func() {
			if empty() || d.run == nil {
				return
			}
			op, err := d.run(d)
			if err == nil {
				_, err = t.s.Submit(op)
			}
			if err != nil {
				d.err = errText(err)
				return
			}
			d.open = false
		}
		dialogBox().Style(s.Width(dialogNarrow)).Children(func() {
			ui.Text(d.title).Style(s.FontWeight(s.Bold))
			// The fields of the dialog as it opened, which stay while it
			// shows.
			for i, l := range d.labels {
				in := ui.TextInput(field(a, &d.values[i])).Placeholder(l)
				if !d.tag {
					in.OnSubmit(a.on(run))
				}
				in.Label(l)
				if i == 0 {
					in.AutoFocus()
				}
			}
			if d.tag {
				kind := field(a, &d.kind)
				ui.Segmented(kind, locales.RefsTagLightweight(), locales.RefsTagAnnotated(), locales.RefsTagSigned())
				ui.Show(func() bool { return kind.Get() > 0 }, func() {
					ui.TextArea(field(a, &d.message)).Placeholder(locales.CommonMessage()).Label(locales.CommonMessage()).Style(s.Height(textAreaH))
				})
			}
			ui.Show(a.when(func() bool { return d.err != "" }), func() {
				ui.Text(a.text(func() string { return d.err })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger)).Selectable()
			})
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() { d.open = false }))
				ui.PrimaryButton(d.button).Disabled(a.when(empty)).OnClick(a.on(run))
			})
		})
	})
}

// remoteMenus are fetch, pull and push.
func (a *App) remoteMenus(t *tab) {
	rs := &t.refs
	// What the menus act on, read as they open.
	state := func() (ro bool, remotes []session.RemoteInfo, cur *session.BranchInfo) {
		head := t.s.State.Head
		if rs.info != nil {
			remotes = rs.info.Remotes
			for i, b := range rs.info.Branches {
				if !head.Detached && b.Name == head.Target {
					cur = &rs.info.Branches[i]
				}
			}
		}
		return t.s.Queue == nil, remotes, cur
	}
	glyphMenuButton(glyphs().refresh, locales.RefsFetch(), func(m *ui.Menu) {
		ro, remotes, _ := state()
		none := ro || len(remotes) == 0
		w := t.s.Where()
		m.Item(locales.RefsFetchAll()).Disabled(none).OnClick(a.on(func() {
			op, err := write.Fetch(w, "", rs.prune)
			a.submit(t, op, err)
		}))
		for _, r := range remotes {
			m.Item(locales.RefsFetchRemote(redact.Control(r.Name))).Disabled(none).OnClick(a.on(func() {
				op, err := write.Fetch(w, r.Name, rs.prune)
				a.submit(t, op, err)
			}))
		}
		m.Separator()
		m.Item(locales.RefsPruneDeleted()).Checked(rs.prune).OnClick(a.on(func() { rs.prune = !rs.prune }))
	})
	glyphMenuButton(glyphs().arrowDown, locales.RefsPull(), func(m *ui.Menu) {
		ro, remotes, cur := state()
		noUp := ro || len(remotes) == 0 || cur == nil || cur.Upstream == "" || cur.Gone
		w := t.s.Where()
		for _, mode := range []struct {
			label string
			mode  write.PullMode
		}{
			{locales.RefsPullMerging(), write.PullMerge},
			{locales.RefsPullRebasing(), write.PullRebase},
			{locales.RefsPullFFOnly(), write.PullFFOnly},
		} {
			m.Item(mode.label).Disabled(noUp).OnClick(a.on(func() {
				op, err := write.Pull(w, mode.mode, t.s.LocalBranches(), t.s.Seen())
				a.submit(t, op, err)
			}))
		}
	})
	glyphMenuButton(glyphs().arrowUp, locales.RefsPush(), func(m *ui.Menu) {
		ro, remotes, cur := state()
		none := ro || len(remotes) == 0
		noUp := none || cur == nil || cur.Upstream == "" || cur.Gone
		w := t.s.Where()
		// The branch the menu is for: a push refuses once HEAD is on
		// another, which git would push in its place.
		branch := t.s.Seen().Branch
		m.Item(locales.RefsPush()).Disabled(noUp).OnClick(a.on(func() {
			a.submit(t, write.Push(w, write.PushOptions{Branch: branch}), nil)
		}))
		for _, r := range remotes {
			m.Item(locales.RefsPushAndTrack(redact.Control(r.Name))).Disabled(none || cur == nil).OnClick(a.on(func() {
				a.submit(t, write.Push(w, write.PushOptions{Remote: r.Name, Branch: branch}), nil)
			}))
		}
		m.Separator()
		m.Item(locales.RefsForcePushItem()).Disabled(noUp).Danger().OnClick(a.on(func() {
			up := strings.TrimPrefix(cur.Upstream, "refs/remotes/")
			rs.ask = confirmState{open: true, title: locales.RefsForcePushTitle(redact.Control(up)),
				message: locales.RefsForcePushMessage(), button: locales.RefsForcePush(),
				run: func() { a.submit(t, write.Push(w, write.PushOptions{ForceWithLease: true, Branch: branch}), nil) }}
		}))
	})
}

func (a *App) remoteList(t *tab) {
	rs := &t.refs
	remotes := func() []session.RemoteInfo {
		if rs.info == nil {
			return nil
		}
		return rs.info.Remotes
	}
	ui.Show(a.when(func() bool { return len(remotes()) == 0 }), func() {
		emptyState(locales.RefsNoRemotes())
	}, func() {
		ui.Column().Style(s.Grow(1)).Children(func() {
			ui.For(live(a, remotes), func(r session.RemoteInfo) string { return r.Name }, func(r session.RemoteInfo) {
				a.remoteRow(t, r)
			})
		})
	})
}

// remoteRow is remote r in the list of tab t's remotes.
func (a *App) remoteRow(t *tab, r session.RemoteInfo) {
	rs := &t.refs
	menu := func(m *ui.Menu) {
		ro := t.s.Queue == nil
		w := t.s.Where()
		m.Item(locales.RefsFetch()).Disabled(ro).OnClick(a.on(func() {
			op, err := write.Fetch(w, r.Name, rs.prune)
			a.submit(t, op, err)
		}))
		m.Item(locales.RefsRenameItem()).Disabled(ro).OnClick(a.on(func() {
			rs.dlg = refDialog{open: true, title: locales.RefsRenameRemoteTitle(redact.Control(r.Name)), labels: []string{locales.RefsNewName()}, values: []string{r.Name}, button: locales.CommonRename(),
				run: func(d *refDialog) (write.Op, error) {
					return write.RenameRemote(w, r.Name, strings.TrimSpace(d.values[0]))
				}}
		}))
		m.Item(locales.RefsChangeURLItem()).Disabled(ro).OnClick(a.on(func() {
			// A URL with a credential in it is not put back in
			// the field, where it would show.
			url := r.URL
			if redact.Secrets(url) != url {
				url = ""
			}
			rs.dlg = refDialog{open: true, title: locales.RefsChangeURLTitle(redact.Control(r.Name)), labels: []string{locales.CommonURL()}, values: []string{url}, button: locales.RefsChange(),
				run: func(d *refDialog) (write.Op, error) {
					return write.SetRemoteURL(w, r.Name, strings.TrimSpace(d.values[0]))
				}}
		}))
		m.Separator()
		m.Item(locales.RefsRemoveItem()).Disabled(ro).Danger().OnClick(a.on(func() {
			rs.ask = confirmState{open: true, title: locales.RefsRemoveRemoteTitle(redact.Control(r.Name)),
				message: locales.RefsRemoveRemoteMessage(), button: locales.CommonRemove(),
				run: func() {
					op, err := write.RemoveRemote(w, r.Name)
					a.submit(t, op, err)
				}}
		}))
	}
	row := ui.Row().Key(r.Name).Style(s.Padding(barPadY, insetX), s.Gap(spaceL), s.Align(s.Center), s.Width(s.Fill))
	row.Children(func() {
		ui.Text(redact.Control(r.Name)).Style(s.FontWeight(s.Bold), s.Width(160), s.SingleLine(true))
		ui.Column().Style(s.Grow(1)).Children(func() {
			ui.Text(redact.Shown(r.URL)).Style(s.FontSize(textSmall), s.SingleLine(true)).Selectable()
			if r.PushURL != "" && r.PushURL != r.URL {
				ui.Text(locales.RefsPushURL(redact.Shown(r.PushURL))).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Selectable()
			}
		})
		// The menu by a button too: the rows are few, and none is
		// chosen to show it on.
		rowMenuButton(plainInk(), locales.RefsActionsFor(redact.Control(r.Name)), menu)
	})
	row.ContextMenu(menu)
}

// openCleanup looks for branches that can go, against the branch the
// current one most likely merges into.
func (a *App) openCleanup(t *tab) {
	cs := &t.refs.clean
	*cs = cleanupState{open: true, base: cleanupBase(t)}
	a.findCleanup(t)
}

// cleanupBase is main or master when there is one, else the current
// branch.
func cleanupBase(t *tab) string {
	if info := t.refs.info; info != nil {
		for _, want := range []string{"refs/heads/main", "refs/heads/master", "refs/heads/trunk"} {
			for _, b := range info.Branches {
				if b.Name == want {
					return want
				}
			}
		}
	}
	return t.s.State.Head.Target
}

func (a *App) findCleanup(t *tab) {
	cs := &t.refs.clean
	info := t.refs.info
	if info == nil || cs.base == "" {
		return
	}
	cs.loading, cs.found, cs.picked, cs.err = true, nil, nil, ""
	base := cs.base
	current := ""
	if h := t.s.State.Head; !h.Detached {
		current = h.Target
	}
	cs.stop = t.s.FindCleanup(base, current, info.Branches, func(found []session.Candidate, err error) {
		if base != cs.base {
			return
		}
		if reopened(err) {
			// Looked for again once open, still looking till then.
			a.askAgain(t, func() {
				if cs.open && cs.loading && cs.base == base {
					a.findCleanup(t)
				}
			})
			return
		}
		cs.loading, cs.found = false, found
		cs.gen++
		cs.picked = make([]bool, len(found))
		for i := range cs.picked {
			cs.picked[i] = true
		}
		if err != nil {
			cs.err = errText(err)
		}
	})
}

// whyWords says why a branch can go.
func whyWords(w session.Why) string {
	var out []string
	for _, x := range []struct {
		bit  session.Why
		word string
	}{
		{session.Merged, locales.RefsWhyMerged()},
		{session.RebaseMerged, locales.RefsWhyRebased()},
		{session.SquashMerged, locales.RefsWhySquashed()},
		{session.UpstreamGone, locales.RefsWhyUpstreamGone()},
	} {
		if w&x.bit != 0 {
			out = append(out, x.word)
		}
	}
	return strings.Join(out, ", ")
}

// cleanRow is a branch the cleanup found, the i-th of search gen.
type cleanRow struct {
	gen, i int
	name   string
}

func (a *App) cleanupView(t *tab) {
	cs := &t.refs.clean
	a.keep(func() {
		if !cs.open && cs.stop != nil {
			// A search for a sheet closed runs git for each branch to no
			// end.
			cs.stop()
			cs.stop = nil
		}
	})
	a.modal(&cs.open, func(ui.Element) {
		picked := func() int {
			n := 0
			for _, p := range cs.picked {
				if p {
					n++
				}
			}
			return n
		}
		dialogBox().Style(s.Width(dialogWide), s.Height(480)).Children(func() {
			ui.Row().Style(s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				ui.Text(locales.RefsCleanupTitle()).Style(s.FontWeight(s.Bold), s.Grow(1))
				ui.Text(locales.RefsCleanupAgainst()).Style(s.TextColor(s.Palette.TextMuted))
				ui.DynamicOn(live(a, func() string { return cs.base }), func(base string) {
					givesWay(ui.PopoverMenuButton(redact.Control(strings.TrimPrefix(base, "refs/heads/")), func(m *ui.Menu) {
						if t.refs.info == nil {
							return
						}
						for i, b := range t.refs.info.Branches {
							if i == sideLimit {
								break
							}
							m.Item(redact.Control(strings.TrimPrefix(b.Name, "refs/heads/"))).Radio(b.Name == cs.base).OnClick(a.on(func() {
								cs.base = b.Name
								a.findCleanup(t)
							}))
						}
					}))
				})
			})
			const (
				showLoading = iota
				showErr
				showNone
				showFound
			)
			ui.DynamicOn(live(a, func() int {
				switch {
				case cs.loading:
					return showLoading
				case cs.err != "":
					return showErr
				case len(cs.found) == 0:
					return showNone
				}
				return showFound
			}), func(show int) {
				switch show {
				case showLoading:
					loading("")
				case showErr:
					ui.Text(a.text(func() string { return cs.err })).Style(s.TextColor(s.Palette.Danger), s.Grow(1)).Selectable()
				case showNone:
					ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
						ui.Text(locales.RefsCleanupNone()).Style(s.TextColor(s.Palette.TextMuted))
					})
				default:
					rows := live(a, func() []cleanRow {
						rs := make([]cleanRow, len(cs.found))
						for i, f := range cs.found {
							rs[i] = cleanRow{cs.gen, i, f.Branch.Name}
						}
						return rs
					})
					// A row is made again for each search, its box then
					// of the branches that search found.
					ui.List(rows, func(r cleanRow) string { return r.name }, func(r cleanRow, _ ui.ListRow) {
						f := cs.found[r.i]
						ui.Row().Style(s.Padding(rowPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
							ui.Checkbox(field(a, &cs.picked[r.i]), redact.Control(strings.TrimPrefix(f.Branch.Name, "refs/heads/"))).Style(s.Grow(1))
							if f.Branch.Worktree != "" {
								ui.Text(locales.RefsInWorktree(redact.Control(filepath.Base(f.Branch.Worktree)))).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
							}
							ui.Text(whyWords(f.Why)).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Width(200), s.SingleLine(true))
						})
					}).RowLabel(func(r cleanRow) string { return redact.Control(strings.TrimPrefix(r.name, "refs/heads/")) }).
						Label(locales.RefsCleanupListLabel()).Style(s.Grow(1))
				}
			})
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() { cs.open = false }))
				label := a.text(func() string {
					if n := picked(); n > 0 {
						return locales.RefsCleanupDelete(n)
					}
					return locales.CommonDelete()
				})
				dangerButton("", a.when(func() bool { return picked() == 0 || t.s.Queue == nil || cs.loading })).Label(label).
					Children(func() { ui.Text(label) }).
					OnClick(a.on(func() {
						var bs []session.BranchInfo
						for i, f := range cs.found {
							if cs.picked[i] {
								bs = append(bs, f.Branch)
							}
						}
						cs.open = false
						a.deleteBranches(t, bs)
					}))
			})
		})
	})
}
