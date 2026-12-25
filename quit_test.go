package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	mygoui "github.com/egoist/mygo/ui"

	"ramus/internal/drafts"
	"ramus/internal/forge"
	"ramus/internal/git/gittest"
	"ramus/internal/git/gittest/testrun"
	"ramus/internal/git/trust"
	"ramus/internal/library"
	"ramus/internal/settings"
	"ramus/internal/statefile"
	"ramus/internal/ui"
)

// A quit gives up on a write that hangs at its bound and names it, with
// one that failed; the next quit waits on the same hung write rather
// than start another wait for it; once the write ends, a quit finds it
// done.
func TestQuitGivesUpOnAHungWrite(t *testing.T) {
	ws := &windows{}
	block := make(chan struct{})
	var started atomic.Int32
	waits := []pendingWrite{
		{"hung", "/data/layout.json", func() bool { started.Add(1); <-block; return true }},
		{"done", "/data/trust.json", func() bool { return true }},
		{"failed", "/data/drafts", func() bool { return false }},
	}
	// Long enough for the writes that end to be seen ended, on a machine
	// slow to run their goroutines.
	if left := ws.waitAll(time.Second, waits); !slices.Equal(left, []string{"/data/layout.json", "/data/drafts"}) {
		t.Fatalf("left %q", left)
	}
	if left := ws.waitAll(20*time.Millisecond, waits[:1]); len(left) != 1 || started.Load() != 1 {
		t.Fatalf("left %q, the hung write waited on %d times", left, started.Load())
	}
	close(block)
	if left := ws.waitAll(time.Minute, waits[:2]); len(left) != 0 {
		t.Fatalf("left %q once written", left)
	}
}

// A settings write held past the quit's bound, here by another copy's
// lock, is named in the record the next launch tells once; a later quit
// that writes everything removes the record.
func TestQuitRecordsWhatItGaveUpOn(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "settings.json")
	unlock, err := statefile.Lock(p, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	k := settings.NewKeeper(p)
	t.Cleanup(k.Close)
	s := settings.Defaults
	s.DiffSplit = true
	k.Keep(s, nil)
	ws := &windows{dataDir: dir, deps: ui.Deps{SettingsKeeper: k}}
	// ended waits for the wait of key, which a quit leaves at its bound.
	ended := func(key string) {
		ws.waitMu.Lock()
		w := ws.waiting[key]
		ws.waitMu.Unlock()
		if w != nil {
			<-w.done
		}
	}
	ws.flush()
	unlock()
	ended("unsaved")
	files := takeUnsaved(dir)
	if !slices.Equal(files, []string{p}) {
		t.Fatalf("recorded %q", files)
	}
	if n := unsavedNotice(files); !strings.Contains(n, p) {
		t.Fatalf("told %q", n)
	}
	if again := takeUnsaved(dir); again != nil {
		t.Fatalf("told twice: %q", again)
	}
	// The next quit, once the first's wait ended, writes the change and
	// records nothing.
	ended("settings")
	ws.flush()
	ended("unsaved")
	if _, err := os.Stat(filepath.Join(dir, unsavedFile)); !os.IsNotExist(err) {
		t.Fatalf("a record left: %v", err)
	}
	if got, _ := settings.Load(p); !got.DiffSplit {
		t.Fatalf("the quit's write did not land: %+v", got)
	}
	ws.waitMu.Lock()
	defer ws.waitMu.Unlock()
	if len(ws.waiting) != 0 {
		t.Fatalf("waits left running: %v", ws.waiting)
	}
}

// A session that ends is asked nothing, and a quit writes the review
// comments kept, those given back since the launch gone from them.
func TestQuitKeepsReviewComments(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, reviewsFile)
	repo := forge.Repo{Kind: forge.GitHub, Host: "github.com", Path: "o/r"}
	was, _ := drafts.LoadReviews(path)
	if err := was.Keep([]drafts.Review{{Repo: repo, N: 7, Comment: "seven"}, {Repo: repo, N: 8, Comment: "eight"}}); err != nil {
		t.Fatal(err)
	}
	reviews, err := drafts.LoadReviews(path)
	if err != nil {
		t.Fatal(err)
	}
	ws := &windows{dataDir: dir, deps: ui.Deps{Reviews: reviews}}
	if _, ok := reviews.Take(repo, 7); !ok {
		t.Fatal("not kept")
	}
	if ws.beforeQuit(&mygo.QuitEvent{SessionEnding: true}) || !ws.ending {
		t.Fatal("the end of the session held")
	}
	ws.flush()
	left, err := drafts.LoadReviews(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := left.Take(repo, 7); ok {
		t.Fatal("given back, and kept still")
	}
	if _, ok := left.Take(repo, 8); !ok {
		t.Fatal("one not opened since is lost")
	}
	if ws.beforeQuit(&mygo.QuitEvent{}); ws.ending {
		t.Fatal("a quit of the user's taken for the session's end")
	}
}

// What is written in a review open as the session ends is on disk once
// the quit's writes are; a quit of the user's, which asked, keeps none.
func TestSessionEndKeepsOpenReviews(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake tool is a shell script")
	}
	bin := t.TempDir()
	script := `#!/bin/sh
case "$*" in
*"pullRequests(states"*) echo '{"data":{"repository":{"pullRequests":{"totalCount":1,"nodes":[{"number":7,"title":"Add a thing",
"url":"https://github.com/o/r/pull/7","state":"OPEN","author":{"login":"ann"},"headRefName":"thing","baseRefName":"main",
"updatedAt":"2026-11-13T16:04:48Z","headRepositoryOwner":{"login":"o"},"commits":{"nodes":[]}}]}}}}' ;;
*) echo '{}' ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r := gittest.Init(t)
	r.Write("a.txt", "a\n")
	r.Commit("first")
	r.Git("remote", "add", "origin", "https://github.com/o/r")

	dir := t.TempDir()
	path := filepath.Join(dir, reviewsFile)
	repo := forge.Repo{Kind: forge.GitHub, Host: "github.com", Path: "o/r"}
	was, _ := drafts.LoadReviews(path)
	if err := was.Keep([]drafts.Review{{Repo: repo, N: 7, Comment: "Overall"}}); err != nil {
		t.Fatal(err)
	}
	reviews, err := drafts.LoadReviews(path)
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.Load(filepath.Join(dir, "library.json"))
	if err != nil {
		t.Fatal(err)
	}
	trusted, err := trust.Load(filepath.Join(dir, "trust.json"))
	if err != nil {
		t.Fatal(err)
	}
	trusted.Set(r.GitDir(), true)
	set := settings.Defaults
	set.PullRequests = true
	updates := make(chan func(), 1024)
	deps := ui.Deps{Runner: testrun.Runner(t), Trust: trusted, Library: lib, Settings: set, Reviews: reviews,
		Update: func(fn func()) { updates <- fn }}
	app := ui.NewApp(deps)
	ws := &windows{dataDir: dir, deps: deps, list: []*window{{app: app}}}
	tt := mygoui.NewTester(app.View, 1200, 800)
	until := func(what string, ok func() bool) {
		t.Helper()
		for deadline := time.Now().Add(time.Minute); ; {
			tt.Frame()
			if ok() {
				return
			}
			select {
			case fn := <-updates:
				fn()
			case <-time.After(20 * time.Millisecond):
			}
			if time.Now().After(deadline) {
				t.Fatalf("waited for %s; texts %q", what, tt.Texts())
			}
		}
	}
	app.Open(r.Dir)
	app.Changed()
	until("the pull requests", func() bool { return tt.Click("Pull Requests") == nil })
	until("the one listed", func() bool { return tt.Click("Add a thing") == nil })
	// Opening it takes what was kept: only the open review holds it now.
	until("its comment given back", func() bool { return len(app.UnsentReviews()) == 1 })

	kept := func() bool {
		data, err := os.ReadFile(path)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		return strings.Contains(string(data), "Overall")
	}
	if ws.beforeQuit(&mygo.QuitEvent{SessionEnding: true}) {
		t.Fatal("the end of the session held")
	}
	ws.flush()
	if !kept() {
		t.Fatal("not kept as the session ended")
	}
	ws.beforeQuit(&mygo.QuitEvent{})
	ws.flush()
	if kept() {
		t.Fatal("kept by a quit of the user's")
	}
}

// The record of an earlier close of the last window, still being written
// as it closes again with everything written, is not left as the last
// word: the next launch would tell of files that were saved.
func TestQuitRecordWrittenOverOneStillBeingWritten(t *testing.T) {
	was := unsavedWait
	unsavedWait = time.Minute
	t.Cleanup(func() { unsavedWait = was })
	dir := t.TempDir()
	ws := &windows{dataDir: dir, told: true}
	block := make(chan struct{})
	ws.start("unsaved", func() bool {
		<-block
		return writeUnsaved(dir, []string{"/data/settings.json"}) == nil
	})
	go func() {
		time.Sleep(50 * time.Millisecond)
		close(block)
	}()
	ws.recordUnsaved(nil)
	if files := takeUnsaved(dir); files != nil {
		t.Fatalf("left recorded as not saved: %q", files)
	}
	if ws.told {
		t.Fatal("a record still taken to stand")
	}
}
