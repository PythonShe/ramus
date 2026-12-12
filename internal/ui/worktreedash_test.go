package ui

import (
	"os"
	"path/filepath"
	"testing"
)

// The dashboard lists every worktree with its branch and how many files
// changed there; two picked compare, and one opens in its tab.
func TestWorktreeDashboard(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	t.Cleanup(h.closeAll) // before the folder above goes
	other := filepath.Join(base, "agent")
	r.Git("worktree", "add", "-q", "-b", "agent-work", other)
	for _, f := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(other, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the worktrees", h.shows("All Worktrees"))
	h.click("All Worktrees")
	h.until("the dashboard", h.shows("2 worktrees"))
	tb := h.app.current()
	h.until("the counts", func() bool {
		// By name: git gives the paths with forward slashes on Windows.
		changes := map[string]int{}
		for p, s := range tb.dash.sums {
			changes[filepath.Base(p)] = s.Changes
		}
		return len(changes) == 2 && changes["agent"] == 2 && changes[filepath.Base(r.Dir)] == 0
	})
	if !h.tt.HasText("agent-work") {
		t.Fatalf("no branch; texts %q", h.tt.Texts())
	}
	// A row holds its name and the path under it, clear of the next row:
	// rows of one line squeezed the two together.
	path, _ := h.tt.Find(r.Dir)
	next, _ := h.tt.Find("agent")
	if path.H == 0 || next.Y-(path.Y+path.H) < spaceS {
		t.Fatalf("the path at %v runs into the next row's name at %v", path, next)
	}

	h.click("Compare " + filepath.Base(r.Dir))
	h.click("Compare agent")
	h.click("Compare Branches")
	h.until("the comparison", func() bool { return tb.sel == "compare" })

	tb.sel = "worktrees"
	h.app.Changed()
	h.tt.Frame()
	tb.dash.chosen = 1
	h.app.Changed()
	h.click("Compare Folders")
	h.until("the folder comparison", func() bool { return h.app.compareUI.open })
	h.click("Close")
	h.until("the comparison closed", func() bool { return !h.app.compareUI.open })

	h.click("Open agent")
	h.until("its tab", func() bool { return len(h.app.tabs) == 2 })
}
