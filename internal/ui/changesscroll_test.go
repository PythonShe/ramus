package ui

import (
	"fmt"
	"regexp"
	"slices"
	"testing"

	"ramus/locales"
)

// shownFiles are the files of the rows the tester reads now, those in
// view, as row, whose first group is the path, matches their names.
func shownFiles(h *harness, row *regexp.Regexp) []string {
	var out []string
	for _, a := range h.tt.AccessAll() {
		if m := row.FindStringSubmatch(a.Name); m != nil && !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	slices.Sort(out)
	return out
}

// scrollList scrolls the list named name down by rows rows, as a
// touchpad does.
func scrollList(h *harness, name string, rows int) {
	h.t.Helper()
	h.until("the list "+name, func() bool { _, ok := h.tt.AccessNamed(name); return ok })
	a, _ := h.tt.AccessNamed(name)
	h.tt.Scroll(pt(a.Bounds.X+a.Bounds.W/2, a.Bounds.Y+a.Bounds.H/2), 0, float32(rows*rowHeight))
}

// awayAndBack shows the history and then, by Back, the changes again,
// whose page is made anew.
func awayAndBack(h *harness, tb *tab) {
	h.t.Helper()
	h.do(func() { tb.sel = "history" })
	h.until("the history", func() bool { _, ok := h.tt.AccessNamed(locales.ChangesListLabel()); return !ok })
	h.do(func() { tb.nav.router.Back() })
}

// The changes list, made again when its page shows again, shows the rows
// it was scrolled to when the user left it.
func TestChangesListKeepsItsScroll(t *testing.T) {
	h := newHarness(t)
	h.tt.Resize(1200, 500)
	var files []string
	for i := range 80 {
		files = append(files, fmt.Sprintf("f%02d.txt", i))
	}
	r := h.repoWith(files...)
	r.Commit("files")
	for _, f := range files {
		r.Write(f, "changed\n")
	}
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the changes", h.shows("f00.txt"))
	tb := h.app.current()
	row := regexp.MustCompile(`^modified (f\d\d\.txt),`)
	scrollList(h, locales.ChangesListLabel(), 30)
	var was []string
	h.until("the list scrolled", func() bool {
		was = shownFiles(h, row)
		return len(was) > 0 && !slices.Contains(was, "f00.txt") && !slices.Contains(was, "f01.txt")
	})
	awayAndBack(h, tb)
	h.until("the changes again", func() bool { _, ok := h.tt.AccessNamed(locales.ChangesListLabel()); return ok })
	for range 3 {
		h.tt.Frame()
	}
	if got := shownFiles(h, row); !slices.Equal(got, was) {
		t.Errorf("left showing %q; back, it shows %q", was, got)
	}
}

// So does the review's.
func TestReviewKeepsItsScroll(t *testing.T) {
	h := newHarness(t)
	h.tt.Resize(1200, 500)
	var files []string
	for i := range 40 {
		files = append(files, fmt.Sprintf("f%02d.txt", i))
	}
	r := h.repoWith(files...)
	r.Commit("files")
	for _, f := range files {
		r.Write(f, "changed\n")
	}
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the changes", h.shows("f00.txt"))
	tb := h.app.current()
	row := regexp.MustCompile(`^(f\d\d\.txt) modified`)
	h.do(func() { tb.cv.mode = modeReview })
	h.until("the review", func() bool { _, ok := h.tt.AccessNamed(locales.ReviewChanges()); return ok })
	scrollList(h, locales.ReviewChanges(), 30)
	var was []string
	h.until("the review scrolled", func() bool {
		was = shownFiles(h, row)
		return len(was) > 0 && !slices.Contains(was, "f00.txt")
	})
	awayAndBack(h, tb)
	h.until("the review again", func() bool { _, ok := h.tt.AccessNamed(locales.ReviewChanges()); return ok })
	for range 3 {
		h.tt.Frame()
	}
	if got := shownFiles(h, row); !slices.Equal(got, was) {
		t.Errorf("left showing %q; back, it shows %q", was, got)
	}
}
