package ui

import (
	"encoding/hex"
	"slices"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestBackAndForward(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Write("a.txt", "alpha\n")
	r.Commit("add alpha")
	r.Write("README", "hello again\n")
	r.Commit("edit readme")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("open", h.shows("No local changes"))
	tab := h.app.current()
	head := strings.TrimSpace(r.Git("rev-parse", "HEAD"))
	parent := strings.TrimSpace(r.Git("rev-parse", "HEAD~1"))
	chosen := func() string { return hex.EncodeToString(tab.hist.chosenID) }

	h.click("History")
	h.until("the commits", h.shows("edit readme"))
	h.click("edit readme")
	h.until("the detail", h.shows(parent[:10]))
	// A parent gone to is a page of its own.
	h.click(parent[:10])
	h.until("the parent", func() bool { return chosen() == parent })

	h.click("Back")
	h.until("back to the child", func() bool { return chosen() == head && tab.sel == "history" })
	h.tt.Key(0, ui.KeyBack)
	h.until("back to the changes", func() bool { return tab.sel == sideChanges })
	h.tt.Key(0, ui.KeyForward)
	h.until("forward to the history", func() bool { return tab.sel == "history" && chosen() == head })
	h.click("Forward")
	h.until("forward to the parent", func() bool { return chosen() == parent })

	// Going somewhere else forgets the pages ahead.
	h.click("Back")
	h.until("back again", func() bool { return chosen() == head })
	h.click("Reflog")
	h.until("the reflog", func() bool { return tab.sel == "reflog" })
	if tab.nav.router.CanGoForward() {
		t.Fatal("pages ahead kept after going elsewhere")
	}
}

func TestSidebarToggle(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("open", h.shows("No local changes"))
	// dividers are the bounds of the dividers shown: the sidebar's, while
	// it shows, then the page's own.
	dividers := func() (at []ui.Rect) {
		for _, a := range h.tt.AccessAll() {
			if a.Name == "Divider" {
				at = append(at, a.Bounds)
			}
		}
		return at
	}
	// The width the user gave the sidebar is the one it comes back at.
	d := dividers()[0]
	h.tt.Drag(ui.Point{X: d.X + d.W/2, Y: d.Y + d.H/2}, ui.Point{X: d.X + d.W/2 + 60, Y: d.Y + d.H/2})
	h.app.Changed()
	shown := dividers()
	if len(shown) != 2 || shown[0].X != d.X+60 {
		t.Fatalf("the divider dragged by 60 from %v: %v", d, shown)
	}
	h.click("Hide Sidebar")
	h.until("no sidebar", func() bool { return !h.tt.HasText("Repository sections") })
	if !h.app.Settings.NoSidebar {
		t.Fatal("the sidebar's absence is not kept")
	}
	// No strip is left where it was, nor its divider: the page starts at
	// the window's edge, its own divider as far left as the sidebar was
	// wide, the 1 DIP line of its divider with it.
	line := shown[0].X + shown[0].W/2 + 0.5
	if at := dividers(); len(at) != 1 || at[0].X != shown[1].X-line {
		t.Fatalf("with the sidebar hidden the dividers are at %v, not %v left of %v", at, line, shown[1])
	}
	h.click("Show Sidebar")
	h.until("the sidebar", h.shows("Repository sections"))
	if at := dividers(); !slices.Equal(at, shown) {
		t.Fatalf("the sidebar came back with the dividers at %v, not %v", at, shown)
	}

	// The panes beside the sidebar stay as it comes and goes: the focus
	// stays in the field it was in.
	h.click("History")
	// A field's placeholder is not among the texts the window shows.
	field := "Go to hash or ref"
	h.until("the history", func() bool { _, ok := h.tt.Find(field); return ok })
	h.click(field)
	if !h.tt.Focused(field) {
		t.Fatal("the field did not take the focus")
	}
	for range 2 {
		h.app.runCommand("toggle-sidebar")
		h.app.Changed()
		h.tt.Frame()
		if !h.tt.Focused(field) {
			t.Fatalf("the field lost the focus as the sidebar toggled (hidden %v)", h.app.Settings.NoSidebar)
		}
	}
}

func TestOpenAnotherRepository(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("open", h.shows("No local changes"))
	// The repository's button sits on the line of the buttons beside it,
	// as tall as the branch's.
	name := "Repository " + h.app.title(h.app.tabs[0])
	repo, _ := h.tt.Find(name)
	back, _ := h.tt.Find("Back")
	branch, _ := h.tt.Find("Branch main")
	if mid := func(r ui.Rect) float32 { return r.Y + r.H/2 }; mid(repo) != mid(back) || repo.H != branch.H {
		t.Fatalf("repository at %v, Back at %v, branch at %v", repo, back, branch)
	}
	if err := h.tt.Click(name); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	// The picker's Add holds the ways to bring in a repository. Its menu
	// is drawn in the window, not the system's, so its items are found
	// among the window's texts: none is there before it opens.
	items := []string{"Open Repository…", "Clone Repository…", "New Repository…", "Repositories…"}
	for _, item := range items {
		if h.tt.HasExactText(item) {
			t.Fatalf("%q shown before the menu opens: %q", item, h.tt.Texts())
		}
	}
	if err := h.tt.Click("Add"); err != nil {
		t.Fatalf("%v: %q", err, h.tt.Texts())
	}
	h.tt.Frame()
	for _, want := range items {
		if !h.tt.HasExactText(want) {
			t.Fatalf("menu %q lacks %q", h.tt.Texts(), want)
		}
	}
	if err := h.tt.Click("Clone Repository…"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if !h.app.clone.open || h.app.repoPick.open {
		t.Fatal("the clone dialog did not open in the picker's place")
	}
}
