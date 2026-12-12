package ui

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A page is made anew each time it shows: its lists come back where the
// user left them, as a list made again for the same does.

// within reports whether ok holds in one of the next frames, n at most.
func (h *harness) within(n int, ok func() bool) bool {
	for range n {
		h.until("a frame", func() bool { return true })
		if ok() {
			return true
		}
	}
	return false
}

// scrollList scrolls the list or table named name down by rows rows, as
// the user does with a touchpad.
func (h *harness) scrollList(name string, rows int) {
	h.t.Helper()
	h.until("the list "+name, func() bool { _, ok := h.tt.AccessNamed(name); return ok })
	a, _ := h.tt.AccessNamed(name)
	h.tt.Scroll(pt(a.Bounds.X+a.Bounds.W/2, a.Bounds.Y+a.Bounds.H/2), 0, float32(rows*rowHeight))
}

func TestRefsTableKeepsItsPlace(t *testing.T) {
	h := newHarness(t)
	h.tt.Resize(1200, 400)
	r := h.repoWith()
	for i := range 60 {
		r.Git("branch", fmt.Sprintf("b%02d", i))
	}
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	h.click("Branches and Tags")
	h.app.setSidebar(false)
	h.app.Changed()
	rows := &tb.refs.list.rows
	h.until("the branches", func() bool { return hasExact(h, "b00") && top(rows) == 0 })
	h.scrollDown(rows, "Branches, tags and remotes", 20)
	h.tt.Frame()
	first := top(rows)

	// Back to its page, and to the section gone to again: a page of
	// its own in the history.
	for _, again := range []func(){func() { h.click("Back") }, func() { h.do(func() { tb.sel = "refs" }) }} {
		h.do(func() { tb.sel = "history" })
		h.until("the history", func() bool { return tb.nav.router.Path() == "/history" })
		if rows.visible != nil {
			t.Fatal("the table's rows kept after its page went")
		}
		again()
		h.until("the branches again", func() bool { return top(rows) >= 0 })
		if !h.within(10, func() bool { return top(rows) == first }) {
			t.Fatalf("left at row %d, back at row %d", first, top(rows))
		}
	}
}

// firstBlamed is the first line of the blame built, "line k" for line k,
// -1 for none.
func firstBlamed(h *harness) int {
	first := -1
	for _, s := range h.tt.Texts() {
		if n, ok := strings.CutPrefix(s, "line "); ok {
			if k, err := strconv.Atoi(n); err == nil && (first < 0 || k < first) {
				first = k
			}
		}
	}
	return first
}

// The blame comes back where it was as its page shows again, as it is
// blamed again, and as its mode comes back to it.
func TestBlameKeepsItsPlace(t *testing.T) {
	h := newHarness(t)
	h.tt.Resize(1200, 400)
	r := h.repoWith()
	var text strings.Builder
	for i := range 300 {
		fmt.Fprintf(&text, "line %d\n", i)
	}
	r.Write("f.txt", text.String())
	r.Commit("lines")
	h.trust.Set(r.GitDir(), true)
	h.app.setSidebar(false)
	h.app.ShowFile(filepath.Join(r.Dir, "f.txt"), true)
	h.app.Changed()
	h.until("the blame", func() bool {
		tb := h.app.current()
		return tb != nil && tb.file.blameDone && firstBlamed(h) == 0
	})
	tb := h.app.current()
	fs := &tb.file
	h.scrollList("Lines by commit", 100)
	h.until("the blame scrolled", func() bool { return firstBlamed(h) > 50 })
	h.tt.Frame()
	at := firstBlamed(h)
	back := func(what string) {
		t.Helper()
		h.until(what, func() bool { return fs.blameDone && fs.text != nil && firstBlamed(h) >= 0 })
		if !h.within(10, func() bool { return firstBlamed(h) == at }) {
			t.Fatalf("%s: left at line %d, back at line %d", what, at, firstBlamed(h))
		}
	}

	// The page left goes, and the blame with it.
	h.do(func() { tb.sel = sideChanges })
	h.until("the changes", h.shows("No local changes"))
	h.click("Back")
	back("the blame shown again")

	n := fs.blameN
	r.Write("f.txt", text.String()+"line 300\n")
	r.Commit("one more")
	h.until("blamed again", func() bool { return fs.blameN > n })
	back("the blame blamed again")

	h.do(func() { fs.blame = 0 })
	h.until("the history", func() bool { _, ok := h.tt.AccessNamed("Commits of the file"); return ok })
	h.do(func() { fs.blame = 1 })
	back("the blame chosen again")
}
