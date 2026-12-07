package ui

import (
	"os"
	"path/filepath"
	"testing"

	"ramus/internal/git/watch"
)

// A repository past the system's watch limit says so and still refreshes
// on focus, even with focus refresh turned off.
func TestWatchLimit(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith("a.txt")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("a.txt"))
	tb := h.app.current()
	h.app.Settings.NoFocusRefresh = true
	tb.s.State.WatchErr = watch.ErrLimit
	h.app.Changed()
	h.until("the warning", h.shows("Too many folders to watch for changes; refreshing when the window is focused"))
	r.Write("late.txt", "x")
	h.app.WindowFocused()
	h.until("the change", h.shows("late.txt"))
}

// With focus refresh off and the repository watched, the dashboard shown
// still reads its worktrees again on focus: the others are not watched.
func TestFocusRereadsDashboard(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	base, _ := filepath.EvalSymlinks(t.TempDir())
	t.Cleanup(h.closeAll) // before the folder above goes
	other := filepath.Join(base, "agent")
	r.Git("worktree", "add", "-q", "-b", "agent-work", other)
	h.app.Settings.NoFocusRefresh = true
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the worktrees", h.shows("All Worktrees"))
	h.click("All Worktrees")
	tb := h.app.current()
	changes := func(n int) func() bool {
		return func() bool {
			for p, s := range tb.dash.sums {
				// By name: git gives the paths with forward slashes on
				// Windows.
				if filepath.Base(p) == "agent" {
					return s.Changes == n
				}
			}
			return false
		}
	}
	h.until("the dashboard read", changes(0))
	if err := os.WriteFile(filepath.Join(other, "late.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h.app.WindowFocused()
	h.until("the dashboard read again", changes(1))
}
