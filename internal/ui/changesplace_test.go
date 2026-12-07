package ui

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

// chosenFile is the section and path of the file row chosen in cv, ""
// with none.
func chosenFile(cv *changesState) string {
	m := cv.model
	if m == nil || cv.chosen < 0 || cv.chosen >= len(m.rows) || m.rows[cv.chosen].kind != rowFile {
		return ""
	}
	r := m.rows[cv.chosen]
	return r.sec.title() + " " + string(m.st.Path(int(r.idx)))
}

// Unstaging a file clicked, and so picked, chooses the one now in its
// place, though that sits at the index the file left: the choice is the
// app's there, not the user's row to follow out of its section.
func TestUnstagingAPickedFileKeepsThePlace(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith("a.txt", "x.txt", "y.txt")
	r.Commit("files")
	for _, f := range []string{"a.txt", "x.txt", "y.txt"} {
		r.Write(f, "changed\n")
	}
	r.Git("add", "a.txt", "x.txt", "y.txt")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the changes", h.shows("y.txt"))
	cv := &h.app.current().cv
	h.click("x.txt")
	h.until("x chosen", func() bool { return chosenFile(cv) == secStaged.title()+" x.txt" })
	if m := cv.model; !cv.picked.PeekHas(m.key(m.rows[cv.chosen])) {
		t.Fatal("x clicked but not picked")
	}
	h.tt.Key(0, ui.KeyEnter)
	h.until("x unstaged", func() bool {
		return cv.model != nil && len(cv.model.files[secStaged]) == 2 && !cv.building
	})
	// The frames after, which choose the first file once none is.
	for range 3 {
		h.tt.Frame()
	}
	if got := chosenFile(cv); got != secStaged.title()+" y.txt" {
		t.Errorf("chosen %q, want y in Staged", got)
	}
}
