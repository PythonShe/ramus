package ui

import "testing"

// TestPagesLeftGo checks that only the page shown is made: the router
// keeps the pages near it, hidden, and one made again for an entry of its
// own, as Changes after History, would leave the first behind, its reads,
// dialogs and keepers running.
func TestPagesLeftGo(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	settled := func() int {
		h.tt.Frame()
		return len(h.app.keepers)
	}
	onChanges := settled()
	h.click("History")
	h.until("the history", func() bool { return tb.sel == "history" })
	h.click("Changes")
	h.until("the changes", func() bool { return tb.sel == "changes" && h.tt.HasText("No local changes") })
	h.click("History")
	h.click("Changes")
	h.until("the changes again", func() bool { return tb.sel == "changes" && h.tt.HasText("No local changes") })
	if n := settled(); n != onChanges {
		t.Fatalf("%d keepers back on Changes, %d first: a page left stayed", n, onChanges)
	}
	h.click("Back")
	h.until("History, gone back to", func() bool { return tb.sel == "history" })
	h.click("Back")
	h.until("Changes, gone back to", func() bool { return tb.sel == "changes" })
	if n := settled(); n != onChanges {
		t.Fatalf("%d keepers after Back, %d first", n, onChanges)
	}
}
