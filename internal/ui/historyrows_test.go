package ui

import (
	"encoding/binary"
	"encoding/hex"
	"strings"
	"testing"
	"time"

	"ramus/internal/git/lanes"
	"ramus/internal/session"
	"ramus/locales"
)

// The rows of the commits history keeps as commits land on its top, or
// as a reset lays it out anew, are the rows they were: the list makes
// rows for the commits that came alone, and the rows kept glide to their
// new places rather than jump there.
func TestHistoryRowsStayAsCommitsCome(t *testing.T) {
	h := newHarness(t)
	tb, r := longHistory(t, h, 60)
	hv := &tb.hist
	oid := func(row int) string {
		hs := tb.s.History
		return hex.EncodeToString(hs.OID(hs.Snap.Commit(row)))
	}
	landed := func(what, head string) {
		t.Helper()
		h.until(what, func() bool { return tb.s.History.For == tb.s.State.Refs && oid(0) == head })
	}
	if first, _ := hv.list.Visible(); first != 0 {
		t.Fatalf("the list shows row %d at its top", first)
	}
	// Away from the commit chosen, whose subject the detail shows too.
	const row = "commit 45"
	at := func() float32 {
		t.Helper()
		b, ok := h.tt.Find(row)
		if !ok {
			t.Fatalf("%q does not show", row)
		}
		return b.Y
	}

	made := hv.rowsMade
	r.Write("g.txt", "g\n")
	landed("a commit on top", r.Commit("new on top"))
	h.tt.Advance(time.Second)
	if !h.tt.HasText("new on top") {
		t.Fatal("the commit on top does not show")
	}
	// The row of the commit that came, and a row or two at the bottom
	// edge as the list slides to it.
	if n := hv.rowsMade - made; n > 3 {
		t.Fatalf("a commit on top made %d rows", n)
	}

	from := at()
	made = hv.rowsMade
	r.Git("reset", "-q", "--hard", "HEAD~1")
	landed("the reset", strings.TrimSpace(r.Git("rev-parse", "HEAD")))
	if n := hv.rowsMade - made; n > 3 {
		t.Fatalf("a reset made %d rows", n)
	}
	// A row up, gliding there: in the first frame of the history laid
	// out anew, short of it.
	to := from - historyRowHeight
	if y := at(); y <= to || y > from {
		t.Fatalf("in the first frame after the reset %q is at %v, from %v to %v: it does not glide", row, y, from, to)
	}
	h.tt.Advance(time.Second)
	if y := at(); y != to {
		t.Fatalf("after the reset %q came to rest at %v, want %v", row, y, to)
	}
}

// The row of a commit chosen far from the one chosen before, as End
// chooses the last, is found without looking through the whole history.
func TestHistoryRowOfTheEndsLooksNearThem(t *testing.T) {
	const n = 200000
	var l lanes.Layout
	for i := range uint32(n) {
		var parents []uint32
		if i+1 < n {
			parents = []uint32{i + 1}
		}
		l.Append(i, parents)
	}
	var looked int
	h := session.HistoryState{Snap: l.Snapshot(), OID: func(id uint32) []byte {
		looked++
		return binary.BigEndian.AppendUint32(make([]byte, 0, 20), id)
	}}
	hv := newHistoryState()
	hv.chosen = n / 2
	for _, row := range []int{0, n - 1, n/2 + 3} {
		looked = 0
		if got := hv.rowOf(h, historyKey(h, row)); got != row {
			t.Fatalf("row %d found at %d", row, got)
		}
		if looked > 4*historyFollow+2 {
			t.Fatalf("row %d of %d: looked at %d commits", row, n, looked)
		}
	}
}

// A row's chips follow a checkout, which moves no ref: the branch
// checked out stands apart.
func TestHistoryRowLabelsFollowTheCheckout(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Git("branch", "other")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("open", h.shows("No local changes"))
	h.click("History")
	tb := h.app.current()
	// row is what the chip of branch name on the row says it is.
	row := func(name string) (kind string) {
		if tb.hist.list == nil {
			return ""
		}
		list := tb.hist.list.LayoutBounds()
		for _, a := range h.tt.AccessAll() {
			if a.Name == name && a.Bounds.X > list.X && a.Bounds.X < list.X+list.W && a.Bounds.Y > list.Y {
				// Its tooltip, then what it is.
				_, kind, _ = strings.Cut(a.Description, "\n")
			}
		}
		return kind
	}
	current, branch := locales.HistoryKindCurrentBranch(), locales.HistoryKindBranch()
	h.until("the row's chips", func() bool { return row("main") == current && row("other") == branch })
	r.Git("checkout", "-q", "other")
	h.until("the checkout", func() bool { return tb.s.State.Head.Target == "refs/heads/other" })
	h.settle()
	if row("other") != current || row("main") != branch {
		t.Fatalf("after the checkout main is a %q and other a %q", row("main"), row("other"))
	}
}
