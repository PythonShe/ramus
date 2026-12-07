package ui

import (
	"fmt"
	"testing"
	"time"
)

// commitOfManyFiles opens a repository whose last commit changed n files
// on History, and returns its tab once that commit's files show and all
// is at rest.
func commitOfManyFiles(t *testing.T, h *harness, n int) *tab {
	t.Helper()
	r := h.repoWith()
	for i := range n {
		r.Write(fmt.Sprintf("f%03d.txt", i), "x\n")
	}
	r.Commit("many files")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("open", h.shows("No local changes"))
	h.click("History")
	tb := h.app.current()
	cv := &tb.hist.detail
	h.until("the files", func() bool { return cv.d != nil && cv.d.Files != nil && h.tt.HasText("f000.txt") })
	h.settle()
	return tb
}

// The commit's files are given to their list as the commit is read, not
// again as anything else changes: given them again, it would place its
// rows anew, a frame each time.
func TestCommitFilesStayAsTheAppChanges(t *testing.T) {
	h := newHarness(t)
	commitOfManyFiles(t, h, 300)
	for i := range 3 {
		before := h.tt.Stats().Frames
		h.app.Changed()
		h.tt.Frame()
		if n := h.tt.Stats().Frames - before; n != 0 {
			t.Fatalf("change %d: %d frames laid out and painted, with nothing changed", i, n)
		}
	}
}

// The commit's files show where they were scrolled to as History shows
// again, its content made anew.
func TestCommitFilesKeepTheirScroll(t *testing.T) {
	h := newHarness(t)
	tb := commitOfManyFiles(t, h, 300)
	at, ok := h.tt.Find("Files of the commit")
	if !ok {
		t.Fatal("no list of the commit's files")
	}
	// The first of the files the list shows.
	first := func() int {
		for i := range 300 {
			if h.tt.HasText(fmt.Sprintf("f%03d.txt", i)) {
				return i
			}
		}
		return -1
	}
	h.tt.Wheel(pt(at.X+at.W/2, at.Y+at.H/2), 0, 2000, false, 0)
	h.tt.Advance(time.Second)
	was := first()
	if was <= 0 {
		t.Fatalf("the files did not scroll: the first shown is %d", was)
	}
	h.click("Changes")
	h.until("Changes", func() bool { return !h.tt.HasText("many files") })
	// Back to the page History was, which the router kept, hidden.
	tb.nav.router.Back()
	h.app.Changed()
	h.until("the files again", h.shows("many files"))
	h.tt.Advance(time.Second)
	if now := first(); now != was {
		t.Fatalf("shown again, the files show from f%03d.txt, not f%03d.txt", now, was)
	}
}
