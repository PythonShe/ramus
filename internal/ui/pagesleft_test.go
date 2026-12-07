package ui

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ramus/internal/git/run"
)

// The router keeps the pages near the one shown alive and hidden; what
// is in a page goes as it hides and is made again as it shows. These
// are what a page kept whole did wrong.

// Back to a tag chosen in the sidebar shows the tags with it chosen, as
// the page made again opens the view at its ref; a page kept whole
// showed the branch chosen after it.
func TestBackToATagChosenInTheSidebar(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Git("tag", "v1")
	r.Git("branch", "topic")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	rs := &tb.refs
	shows := func(kind int, ref string) func() bool {
		return func() bool {
			return rs.kind == kind && rs.chosenName == ref && rs.chosen >= 0 && rs.rowsFor.kind == kind
		}
	}

	// The sidebar's tags start folded.
	h.click("Tags (1)")
	h.until("the tag in the sidebar", func() bool { return hasExact(h, "v1") })
	h.click("v1")
	h.until("the tag chosen", shows(refsTags, "refs/tags/v1"))
	h.click("topic")
	h.until("the branch chosen", shows(refsBranches, "refs/heads/topic"))
	h.click("Back")
	h.until("the tag chosen again", shows(refsTags, "refs/tags/v1"))
	if tb.sel != "refs/tags/v1" {
		t.Fatalf("back at %q", tb.sel)
	}
}

// A page shown twice in the router's history asks once: the stashes'
// Drop opens one dialog, not one for each stashes page kept.
func TestDropAsksOnceAfterTheStashesShowAgain(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Write("README", "changed")
	r.Git("stash", "push", "-q", "-m", "my work")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()

	h.click("Stashes (1)")
	h.until("the stashes", func() bool { return hasExact(h, "On main: my work") })
	h.click("Changes")
	h.until("the changes", func() bool { return tb.sel == sideChanges && h.tt.HasText("No local changes") })
	h.click("Stashes (1)")
	h.until("the stashes again", func() bool { return hasExact(h, "On main: my work") })

	stash := strings.TrimSpace(r.Git("rev-parse", "stash@{0}"))
	h.menu("On main: my work", "Drop…")
	h.until("the question", h.shows("Drop stash@{0} ("+stash[:10]+")?"))
	h.tt.Frame()
	if n := h.app.modals; n != 1 {
		t.Fatalf("%d dialogs shown; want one", n)
	}
}

// The command log polls the journal while it shows, not once left: a
// command git runs while another page shows changes nothing.
func TestGitLogLeftStopsPolling(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()

	h.click("Command Log")
	h.click("Git Commands")
	h.until("the log", func() bool { return len(tb.gitLog.recs) > 0 })
	// While it shows, the poll sees a command and the log reads it.
	n := len(tb.gitLog.recs)
	tb.s.Repo.Runner.Run(t.Context(), &run.Cmd{GitDir: r.GitDir(), Read: true, Args: []string{"rev-parse", "HEAD"}})
	h.until("the command in the log", func() bool {
		h.tt.Advance(gitLogPoll)
		return len(tb.gitLog.recs) > n
	})

	h.click("History")
	h.until("the history", func() bool { return tb.sel == "history" })
	h.settle()
	was := h.app.rev.Peek()
	tb.s.Repo.Runner.Run(t.Context(), &run.Cmd{GitDir: r.GitDir(), Read: true, Args: []string{"rev-parse", "HEAD"}})
	for range 8 {
		h.tt.Advance(gitLogPoll)
		h.pumpFor(20 * time.Millisecond)
	}
	if now := h.app.rev.Peek(); now != was {
		t.Fatalf("the state changed %d times as a command ran with the log left", now-was)
	}
}

// What a page points the tab or the app at, its filter, its table, its
// list, goes with it: nothing points into a page gone.
func TestPageLeftLetsGoOfItsElements(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Write("README", "changed")
	r.Git("stash", "push", "-q", "-m", "my work")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()

	h.click("Branches and Tags")
	h.until("the branches", func() bool { return h.app.find.refs != nil && tb.refs.list.el.Valid() })
	h.click("Stashes (1)")
	h.until("the stashes", func() bool { return tb.stash.detail.list.Valid() })
	if h.app.find.refs != nil || tb.refs.list.el != (ui.Element{}) {
		t.Fatal("the branches' filter or table kept after their page went")
	}
	h.click("Changes")
	h.until("the changes", func() bool { return tb.sel == sideChanges })
	if tb.stash.detail.list != (ui.Element{}) || tb.stash.list.el != (ui.Element{}) {
		t.Fatal("the stashes' table kept after their page went")
	}
}
