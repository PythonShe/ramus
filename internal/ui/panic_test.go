package ui

import (
	"context"
	"strings"
	"testing"
)

// A panic in one repository's work is shown in its tab; the other tab
// and the window go on, and Reopen brings the repository back.
func TestPanicInTab(t *testing.T) {
	h := newHarness(t)
	h.panics = true
	one, two := h.repoWith("a.txt"), h.repoWith("b.txt")
	h.trust.Set(one.GitDir(), true)
	h.trust.Set(two.GitDir(), true)
	h.app.Open(one.Dir)
	h.app.Changed()
	h.until("the first", h.shows("a.txt"))
	h.app.Open(two.Dir)
	h.app.Changed()
	h.until("the second", h.shows("b.txt"))
	h.app.active = 0
	h.app.Changed()
	broken := h.app.current()
	broken.sel = "history"
	h.app.Changed()
	broken.s.Repo.Life().Go(func(context.Context) { panic("index out of range [3] with length 3") })
	h.until("the banner", h.shows("Something in Ramus failed while working on this repository: index out of range [3] with length 3"))
	h.click("Copy Details")
	h.until("the details copied", func() bool { return strings.Contains(h.tt.Clipboard(), "panic_test.go") })
	h.app.active = 1
	h.app.Changed()
	h.until("the other tab", h.shows("b.txt"))
	if h.tt.HasText("Something in Ramus failed") {
		t.Fatal("the other tab shows the failure")
	}
	h.app.active = 0
	h.app.Changed()
	h.tt.Frame()
	h.click("Reopen")
	h.until("the repository again", func() bool { return h.app.current().s.Repo != nil && h.app.current().s.State.Status != nil })
	if tb := h.app.current(); tb == broken || tb.s.Panic != nil || tb.sel != "history" || h.app.active != 0 || tb.s.Path != broken.s.Path {
		t.Fatalf("reopened %+v at %d", tb.s.Path, h.app.active)
	}
	h.until("no banner", func() bool { return !h.tt.HasText("Something in Ramus failed") })
}

// A panic in work a view started off the main thread does not end the
// app: one for a repository shows in its tab, one for none in a notice.
func TestPanicInViewWork(t *testing.T) {
	h := newHarness(t)
	h.panics = true
	r := h.repoWith("a.txt")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("a.txt"))
	h.app.goWork(h.app.current(), func() { panic("view work broke") })
	h.app.Changed()
	h.until("the banner", h.shows("Something in Ramus failed while working on this repository: view work broke"))
	h.app.goWork(nil, func() { panic("window work broke") })
	h.app.Changed()
	h.until("the notice", func() bool { return h.app.notice == "Something in Ramus failed: window work broke" })
}
