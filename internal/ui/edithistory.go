package ui

import (
	"bytes"
	"encoding/hex"
	"errors"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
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
	list   ui.ListState
	chosen int
	err    string
}

// row is the index in rows of the commit the list shows at i.
func (he *historyEdit) row(i int) int { return len(he.rows) - 1 - i }

// reorder moves the rows the list shows at shown before the one it
// shows at to, as the list's Reorder asks: in git's order, after it.
func (he *historyEdit) reorder(shown []int, to int) {
	rows := make([]int, len(shown))
	for k, i := range shown {
		rows[k] = he.row(i)
	}
	he.move(rows, len(he.rows)-to)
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

func (a *App) historyEditView() {
	he := &a.history
	if !he.open || he.t == nil {
		return
	}
	t := he.t

	a.modal(&he.open, func() {
		dialogBox().Style(style.Width(760)).Children(func() {
			ui.Text(locales.RewriteEditHistoryFrom(he.rw.Commit[:min(10, len(he.rw.Commit))])).Style(style.FontWeight(style.Bold))
			rows := he.rows
			he.list.Selected = &he.chosen
			he.list.Key = func(i int) any { return string(rows[he.row(i)].OID) }
			he.list.Label = func(i int) string {
				r := rows[he.row(i)]
				return locales.RewriteRowLabel(actionLabel(r.action), redact.Control(r.Subject))
			}
			he.list.Reorder = he.reorder
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			// TODO(mygo 1.0): .Height(min(float32(len(rows))*30+8, 360)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.List(&he.list, len(rows), func(i int) {
				r := &rows[he.row(i)]
				ui.Row().Style(style.Padding(rowPadY, insetX), style.Gap(spaceM), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
					ui.PopoverMenuButton(actionLabel(r.action), func(m *ui.Menu) {
						for _, act := range editActions {
							if m.Item(actionLabel(act)).Checked(r.action == act).Chosen() {
								a.setAction(he, he.row(i), act)
								he.chosen = i
							}
						}
					}).Style(style.Width(96))
					subject := ui.Text(redact.Control(r.Subject)).Style(style.SingleLine(true), style.Grow(1))
					if r.action == write.DoDrop {
						// TODO(mygo 1.0): .Strikethrough is an attribute now: put s.Strikethrough(…) in the element's Style, given a signal or a function of the state
						// TODO(mygo 1.0): .TextColor is an attribute now: put s.TextColor(…) in the element's Style, given a signal or a function of the state
						subject.TextColor(style.Palette.TextMuted).Strikethrough()
					}
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for _, b := range r.Branches {
						ui.Text(redact.Control(strings.TrimPrefix(b, "refs/heads/"))).Style(style.FontSize(textCaption), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MaxWidth(140))
					}
					ui.Text(hex.EncodeToString(r.OID)[:8]).Style(style.Font("monospace"), style.FontSize(textSmall), style.Width(64), style.TextColor(style.Palette.TextMuted))
				})
			}).Label(locales.RewriteCommitsLabel()).Style(style.Height(min(float32(len(rows))*30+8, 360)))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if i := he.chosen; i >= 0 && i < len(rows) {
				switch r := &rows[he.row(i)]; r.action {
				case write.DoReword:
					// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep r.message in a *ui.Signal and pass it
					ui.TextArea(&r.message).Lines(3, 10).Label(locales.CommonMessage()).Style(style.Width(style.Fill))
				case write.DoSquash:
					// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep r.message in a *ui.Signal and pass it
					ui.TextArea(&r.message).Placeholder(locales.RewriteSquashPlaceholder()).Lines(3, 10).Label(locales.CommonMessage()).Style(style.Width(style.Fill))
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if he.err != "" {
				ui.Text(he.err).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger)).Selectable()
			}
			ui.Row().Style(style.Gap(spaceM)).Children(func() {
				ui.Spacer()
				// TODO(mygo 1.0): this handler changes he.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.CommonCancel()).OnClick(func() {
					he.open = false
				})
				n := len(rows)
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.PrimaryButton(locales.RewriteCommits(n)).Disabled(!he.changed()).Clicked() {
					op, err := write.EditHistory(t.s.Where(), he.rw, he.steps(), he.seen)
					if err != nil {
						he.err = errText(err)
						return
					}
					he.open = false
					a.submitRewrite(t, op, nil)
				}
			})
		})
	})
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
	if m.Item(locales.RewriteSquashCommits(n)).Disabled(ro).Chosen() {
		open(func(list []string) func([]editRow) ([]editRow, error) { return squashPlan(list[len(list)-1], list) })
	}
	if m.Item(locales.RewriteDropCommits(n)).Disabled(ro).Danger().Chosen() {
		open(dropPlan)
	}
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
