package main

import (
	"path/filepath"
	"testing"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"ramus/internal/git/gittest/testrun"
	"ramus/internal/library"
	"ramus/internal/settings"
	"ramus/internal/ui"
)

// A window that changes the library has the others, which share it, show
// it: each shows only what it is told.
func TestLibraryWrittenTellsTheOtherWindows(t *testing.T) {
	dir := t.TempDir()
	lib, err := library.Load(filepath.Join(dir, "library.json"))
	if err != nil {
		t.Fatal(err)
	}
	// What the apps' own work brings back is dropped: it would show the
	// library too, and only being told is to.
	newWindow := func() *window {
		return &window{app: ui.NewApp(ui.Deps{Runner: testrun.Runner(t), Library: lib, Settings: settings.Defaults,
			Update: func(func()) {}})}
	}
	from, other := newWindow(), newWindow()
	ws := &windows{list: []*window{from, other}}
	tt := mygoui.NewTester(other.app.View, 1200, 800)
	tt.Frame()
	repo := filepath.Join(dir, "recorded")
	lib.Opened(repo, time.Unix(1_700_000_000, 0))
	ws.libraryWritten(from)
	tt.Frame()
	if !tt.HasExactText(filepath.Base(repo)) {
		t.Fatalf("the other window does not show the library; texts %q", tt.Texts())
	}
}
