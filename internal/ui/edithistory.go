package ui

import (
	"bytes"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// historyEdit is the editor of a run of history: its commits, oldest
// first as git replays them, each with what to do with it. The list
// shows them newest first, as History does, so a row is where the user
// just saw it; chosen and the list's indexes count in that order.
type historyEdit struct {
	open bool
	t    *tab
	rw   write.Rewrite
	// seen is HEAD as the rows were read: the write refuses a HEAD
	// moved since, whose new commits the rows do not hold.
	seen   write.Seen
	rows   []editRow
	chosen int
	err    string
}

// row is the index in rows of the commit the list shows at i.
func (he *historyEdit) row(i int) int { return len(he.rows) - 1 - i }

// reorder moves the rows the list shows at shown before the one it
// shows at to, as the list's Reorder asks: in git's order, after it.
// The row chosen stays chosen where it went.
func (he *historyEdit) reorder(shown []int, to int) {
	var chosen []byte
	if i := he.chosen; i >= 0 && i < len(he.rows) {
		chosen = he.rows[he.row(i)].OID
	}
	rows := make([]int, len(shown))
	for k, i := range shown {
		rows[k] = he.row(i)
	}
	he.move(rows, len(he.rows)-to)
	if chosen != nil {
		for i := range he.rows {
			if bytes.Equal(he.rows[he.row(i)].OID, chosen) {
				he.chosen = i
			}
		}
	}
}

// shown is the rows in the list's order, newest first.
func (he *historyEdit) shown() []editRow {
	out := make([]editRow, len(he.rows))
	for i := range out {
		out[i] = he.rows[he.row(i)]
	}
	return out
}

// at is the row of commit id, nil for none.
func (he *historyEdit) at(id string) *editRow {
	for i := range he.rows {
		if string(he.rows[i].OID) == id {
			return &he.rows[i]
		}
	}
	return nil
}

type editRow struct {
	session.EditCommit
	action   write.Action
	message  string
	position int // where git had it
	// loaded is set once message holds the commit's own message.
	loaded bool
}

// editActions are the actions of a row, in the order of the menu.
var editActions = [...]write.Action{write.DoPick, write.DoReword, write.DoEdit, write.DoSquash, write.DoFixup, write.DoDrop}

// actionLabel names action act.
func actionLabel(act write.Action) string {
	switch act {
	case write.DoReword:
		return locales.RewriteReword()
	case write.DoEdit:
		return locales.RewriteActionEdit()
	case write.DoSquash:
		return locales.RewriteSquash()
	case write.DoFixup:
		return locales.RewriteActionFixUp()
	case write.DoDrop:
		return locales.RewriteDrop()
	}
	return locales.RewriteActionPick()
}

// editHistory opens the editor of the history from commit id to HEAD,
// its rows as prefill makes them when it is not nil.
func (a *App) editHistory(t *tab, id []byte, prefill func(rows []editRow) ([]editRow, error)) {
	t.s.EditRange(id, func(rw write.Rewrite, seen write.Seen, commits []session.EditCommit, err error) {
		if err != nil {
			a.tell(t, errText(err))
			return
		}
		rows := make([]editRow, len(commits))
		for i, c := range commits {
			rows[i] = editRow{EditCommit: c, position: i}
		}
		if prefill != nil {
			if rows, err = prefill(rows); err != nil {
				a.tell(t, errText(err))
				return
			}
		}
		a.history = historyEdit{open: true, t: t, rw: rw, seen: seen, rows: rows, chosen: -1}
	})
}

// steps are the rows as the steps of the edit.
func (he *historyEdit) steps() []write.Step {
	steps := make([]write.Step, len(he.rows))
	for i, r := range he.rows {
		s := write.Step{Action: r.action, Commit: hex.EncodeToString(r.OID), Refs: r.Branches}
		if r.action == write.DoReword || r.action == write.DoSquash {
			s.Message = r.message
		}
		steps[i] = s
	}
	return steps
}

// changed reports whether the edit does anything.
func (he *historyEdit) changed() bool {
	for i, r := range he.rows {
		if r.action != write.DoPick || r.position != i {
			return true
		}
	}
	return false
}

// move puts rows before row to, keeping their order.
func (he *historyEdit) move(rows []int, to int) {
	take := map[int]bool{}
	for _, i := range rows {
		take[i] = true
	}
	var moved, rest []editRow
	at := 0
	for i, r := range he.rows {
		if i == to {
			at = len(rest)
		}
		if take[i] {
			moved = append(moved, r)
		} else {
			rest = append(rest, r)
		}
	}
	if to >= len(he.rows) {
		at = len(rest)
	}
	he.rows = append(append(append(make([]editRow, 0, len(he.rows)), rest[:at]...), moved...), rest[at:]...)
}

// editMessage is the row chosen whose message is edited, by its
// commit, and its action: none but a reword's and a squash's.
type editMessage struct {
	id     string
	action write.Action
}

func (a *App) historyEditView() {
	he := &a.history
	a.modal(&he.open, func(ui.Element) {
		t := he.t
		if t == nil {
			return
		}
		dialogBox().Style(s.Width(760)).Children(func() {
			ui.Text(locales.RewriteEditHistoryFrom(he.rw.Commit[:min(10, len(he.rw.Commit))])).Style(s.FontWeight(s.Bold))
			keys := live(a, func() []string {
				ks := make([]string, len(he.rows))
				for i := range ks {
					ks[i] = string(he.rows[he.row(i)].OID)
				}
				return ks
			})
			ui.List(live(a, he.shown), func(r editRow) string { return string(r.OID) }, func(r editRow, row ui.ListRow) {
				ui.Row().Style(s.Padding(rowPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.PopoverMenuButton(actionLabel(r.action), func(m *ui.Menu) {
						for _, act := range editActions {
							m.Item(actionLabel(act)).Checked(r.action == act).OnClick(a.on(func() {
								i := row.Index()
								a.setAction(he, he.row(i), act)
								he.chosen = i
							}))
						}
					}).Style(s.Width(96))
					subject := ui.Text(redact.Control(r.Subject)).Style(s.SingleLine(true), s.Grow(1))
					if r.action == write.DoDrop {
						subject.Style(s.TextColor(s.Palette.TextMuted), s.Strikethrough(true))
					}
					for _, b := range r.Branches {
						ui.Text(redact.Control(strings.TrimPrefix(b, "refs/heads/"))).Style(s.FontSize(textCaption), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MaxWidth(140))
					}
					ui.Text(hex.EncodeToString(r.OID)[:8]).Style(s.Font("monospace"), s.FontSize(textSmall), s.Width(64), s.TextColor(s.Palette.TextMuted))
				})
			}).Select(chosenKey(a, &he.chosen, keys)).
				RowLabel(func(r editRow) string {
					return locales.RewriteRowLabel(actionLabel(r.action), redact.Control(r.Subject))
				}).
				Reorder(func(rows []int, to int) {
					he.reorder(rows, to)
					a.changed()
				}).
				Label(locales.RewriteCommitsLabel()).Style(s.Height(live(a, func() float32 { return min(float32(len(he.rows))*30+8, 360) })))
			ui.DynamicOn(live(a, func() editMessage {
				if i := he.chosen; i >= 0 && i < len(he.rows) {
					if r := he.rows[he.row(i)]; r.action == write.DoReword || r.action == write.DoSquash {
						return editMessage{string(r.OID), r.action}
					}
				}
				return editMessage{}
			}), func(e editMessage) {
				if e.id == "" {
					return
				}
				msg := a.editMessageField(he, e.id)
				area := ui.TextArea(msg)
				if e.action == write.DoSquash {
					area.Placeholder(locales.RewriteSquashPlaceholder())
				}
				area.Lines(3, 10).Label(locales.CommonMessage()).Style(s.Width(s.Fill))
			})
			ui.Show(a.when(func() bool { return he.err != "" }), func() {
				ui.Text(a.text(func() string { return he.err })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger)).Selectable()
			})
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() { he.open = false }))
				ui.PrimaryButton(a.text(func() string { return locales.RewriteCommits(len(he.rows)) })).
					Disabled(a.when(func() bool { return !he.changed() })).OnClick(a.on(func() {
					op, err := write.EditHistory(t.s.Where(), he.rw, he.steps(), he.seen)
					if err != nil {
						he.err = errText(err)
						return
					}
					he.open = false
					a.submitRewrite(t, op, nil)
				}))
			})
		})
	})
}

// editMessageField is a signal of the message of the row of commit id,
// for the text area editing it: as field, of a row found by its commit
// as the rows move.
func (a *App) editMessageField(he *historyEdit, id string) *ui.Signal[string] {
	text := func() string {
		if r := he.at(id); r != nil {
			return r.message
		}
		return ""
	}
	sig := ui.NewSignal(text())
	ui.Watch(sig.Get, func(v, _ string) {
		if r := he.at(id); r != nil && r.message != v {
			r.message = v
			a.changed()
		}
	})
	ui.Watch(live(a, text), func(v, _ string) { sig.Set(v) })
	return sig
}

// setAction gives row i action act; a reword starts from the commit's
// own message.
func (a *App) setAction(he *historyEdit, i int, act write.Action) {
	r := &he.rows[i]
	r.action, he.err = act, ""
	if act != write.DoReword || r.loaded {
		return
	}
	id, t := r.OID, he.t
	a.withCommit(t, id, func(d session.CommitDetail) {
		for k := range he.rows {
			if row := &he.rows[k]; bytes.Equal(row.OID, id) && !row.loaded {
				row.loaded = true
				if row.message == "" {
					row.message = strings.TrimRight(string(d.Commit.Message), "\n")
				}
			}
		}
	})
}

// squashPlan gathers the rows of folded (hex) right after the row of
// into, in their order, as squashes into it.
func squashPlan(into string, folded []string) func([]editRow) ([]editRow, error) {
	return func(rows []editRow) ([]editRow, error) {
		fold := map[string]bool{}
		for _, f := range folded {
			if f != into {
				fold[f] = true
			}
		}
		var moved, rest []editRow
		for _, r := range rows {
			if fold[hex.EncodeToString(r.OID)] {
				r.action = write.DoSquash
				moved = append(moved, r)
			} else {
				rest = append(rest, r)
			}
		}
		at := -1
		for i, r := range rest {
			if hex.EncodeToString(r.OID) == into {
				at = i
			}
		}
		if at < 0 || len(moved) != len(fold) {
			return nil, errors.New(locales.RewriteNotOnFirstParents())
		}
		return append(append(append(make([]editRow, 0, len(rows)), rest[:at+1]...), moved...), rest[at+1:]...), nil
	}
}

// dropPlan marks the rows of dropped (hex) to be dropped.
func dropPlan(dropped []string) func([]editRow) ([]editRow, error) {
	return func(rows []editRow) ([]editRow, error) {
		n := 0
		for i := range rows {
			if slices.Contains(dropped, hex.EncodeToString(rows[i].OID)) {
				rows[i].action = write.DoDrop
				n++
			}
		}
		if n != len(dropped) {
			return nil, errors.New(locales.RewriteNotOnFirstParents())
		}
		return rows, nil
	}
}

// rewriteMany adds what rewrites several commits picked (hex, newest
// first) to a menu; each opens the history editor with the plan.
func (a *App) rewriteMany(m *ui.Menu, t *tab, ids func() []string, n int) {
	ro := t.s.Queue == nil || t.s.Repo == nil
	m.Separator()
	open := func(plan func([]string) func([]editRow) ([]editRow, error)) {
		list := ids()
		oldest, _ := hex.DecodeString(list[len(list)-1])
		a.editHistory(t, oldest, plan(list))
	}
	m.Item(locales.RewriteSquashCommits(n)).Disabled(ro).OnClick(a.on(func() {
		open(func(list []string) func([]editRow) ([]editRow, error) { return squashPlan(list[len(list)-1], list) })
	}))
	m.Item(locales.RewriteDropCommits(n)).Disabled(ro).Danger().OnClick(a.on(func() { open(dropPlan) }))
}

// draggedCommits are history rows dragged, by hex id, newest first.
type draggedCommits []string

// dropOnCommit opens the history editor with the commits dragged squashed
// into the commit into (hex), from whichever of them is oldest.
func (a *App) dropOnCommit(t *tab, h session.HistoryState, into string, dragged draggedCommits) {
	if len(dragged) == 0 || len(dragged) == 1 && dragged[0] == into {
		return
	}
	// The rows are newest first: the oldest of them is the last found,
	// and the walk ends there, not at the root of a long history.
	want := map[string]bool{}
	for _, id := range append(slices.Clone([]string(dragged)), into) {
		if b, err := hex.DecodeString(id); err == nil {
			want[string(b)] = true
		}
	}
	var from []byte
	for r, found := 0, 0; r < h.Snap.Len() && found < len(want); r++ {
		if id := h.OID(h.Snap.Commit(r)); want[string(id)] {
			from, found = slices.Clone(id), found+1
		}
	}
	if from == nil {
		return
	}
	a.editHistory(t, from, squashPlan(into, dragged))
}
