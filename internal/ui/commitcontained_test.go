package ui

import (
	"strings"
	"testing"

	"ramus/locales"
)

// The branch checked out stands apart among the refs that contain the
// commit shown, and follows a checkout that leaves the commit shown.
func TestCommitContainedFollowsTheCheckout(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Git("branch", "other")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("open", h.shows("No local changes"))
	h.click("History")
	tb := h.app.current()
	// detail is the chip of branch name among the refs that contain the
	// commit, right of the list.
	detail := func(name string) (kind string) {
		if tb.hist.list == nil {
			return ""
		}
		list := tb.hist.list.LayoutBounds()
		for _, a := range h.tt.AccessAll() {
			if a.Name == name && a.Bounds.X > list.X+list.W {
				// Its tooltip, then what it is.
				_, kind, _ = strings.Cut(a.Description, "\n")
			}
		}
		return kind
	}
	current, branch := locales.HistoryKindCurrentBranch(), locales.HistoryKindBranch()
	h.until("the refs that contain it", func() bool { return detail("main") == current && detail("other") == branch })
	r.Git("checkout", "-q", "other")
	h.until("the checkout", func() bool { return tb.s.State.Head.Target == "refs/heads/other" })
	h.settle()
	if detail("other") != current || detail("main") != branch {
		t.Fatalf("after the checkout main is a %q and other a %q", detail("main"), detail("other"))
	}
}
