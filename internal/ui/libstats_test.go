package ui

import (
	"slices"
	"testing"
	"time"

	"ramus/internal/libstats"
)

func TestLibraryStatsView(t *testing.T) {
	h := newHarness(t)
	own := h.repoWith()
	own.Git("config", "user.email", "test@example.com")
	for range 3 {
		own.Write("a", time.Now().String())
		own.Commit("work")
	}
	other := h.repoWith()
	other.Env = []string{"GIT_AUTHOR_EMAIL=someone@example.com"}
	h.app.Changed()
	other.Write("README", "changed")
	other.Git("commit", "-q", "-a", "-m", "theirs")
	other.Env = nil
	h.app.Changed()
	now := time.Now()
	h.lib.Opened(own.Dir, now)
	h.lib.Opened(other.Dir, now.Add(-time.Hour))
	h.lib.SetGroup("Work", []string{other.Dir})
	h.app.Changed()
	t.Cleanup(func() {
		if l := h.app.libStats.loader; l != nil {
			l.Close()
		}
	})

	h.app.openLibStats()
	h.app.Changed()
	s := &h.app.libStats
	h.until("every repository", func() bool { return !s.loading && !s.summing && s.sum != nil })
	if s.sum.Commits != 6 || s.sum.Contributors != 2 || len(s.sum.Rows) != 2 {
		t.Fatalf("summary %+v", s.sum)
	}
	h.until("the comparison", h.shows("Library Statistics"))
	for _, want := range []string{"6", "Longest streak", "Busiest day", "Most active month"} {
		if !slices.Contains(h.tt.Texts(), want) {
			t.Fatalf("no %q in %q", want, h.tt.Texts())
		}
	}

	h.click("Only my commits")
	h.until("my commits", func() bool { return !s.summing && s.sum.Commits == 5 })
	h.app.Settings.Emails = []string{"SOMEONE@example.com"}
	h.app.summarize()
	h.app.Changed()
	h.until("with an added address", func() bool { return !s.summing && s.sum.Commits == 6 })

	s.scope, s.mine = "Work", false
	h.app.loadLibStats()
	h.app.Changed()
	h.until("the group", func() bool { return !s.loading && !s.summing && len(s.sum.Rows) == 1 })
	if s.sum.Rows[0].Totals.Commits != 2 {
		t.Fatalf("group %+v", s.sum.Rows)
	}
	s.from = "2001-01-01"
	s.to = "2001-12-31"
	h.app.summarize()
	h.app.Changed()
	h.until("an empty range", func() bool { return !s.summing && s.sum.Commits == 0 })

	// Closing stops a read, and opening reads again.
	s.open = false
	h.app.Changed()
	h.tt.Frame()
	if s.loading {
		t.Fatal("still loading once closed")
	}
}

// The window closing stops the library statistics reading every
// repository: no frame of it comes to find the dialog closed.
func TestLibraryStatsStopWithTheWindow(t *testing.T) {
	h := newHarness(t)
	for range 3 {
		h.lib.Opened(h.repoWith().Dir, time.Now())
		h.app.LibraryChanged()
	}
	h.app.openLibStats()
	h.app.Changed()
	s := &h.app.libStats
	if !s.loading {
		t.Fatal("not reading")
	}
	h.app.CloseAll()
	h.app.Changed()
	s.loader.Close() // its reading ended, every update it sent is queued
	for {
		select {
		case fn := <-h.updates:
			fn()
			continue
		default:
		}
		break
	}
	if s.loading || slices.ContainsFunc(s.repos, func(r libstats.Repo) bool { return r.Done }) {
		t.Fatalf("read on after the window closed: %+v", s.repos)
	}
}
