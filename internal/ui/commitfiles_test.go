package ui

import (
	"fmt"
	"testing"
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
