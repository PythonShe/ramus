package ui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"ramus/internal/git/conflict"
	"ramus/internal/git/gittest"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

func conflictingRepo(h *harness) *gittest.Repo {
	r := h.repoWith()
	r.Write("a.txt", "one\n")
	r.Write("b.bin", "\x00base")
	r.Write("c.txt", "c\n")
	r.Commit("base")
	r.Git("switch", "-q", "-c", "topic")
	r.Write("a.txt", "theirs\n")
	r.Write("b.bin", "\x00theirs")
	r.Git("rm", "-q", "c.txt")
	r.Commit("topic")
	r.Git("switch", "-q", "main")
	r.Write("a.txt", "ours\n")
	r.Write("b.bin", "\x00ours")
	r.Write("c.txt", "c changed\n")
	r.Commit("main")
	return r
}

// A merge previewed, then stopped on conflicts that are resolved in the
// app one way each, then continued.
func TestMergeAndResolve(t *testing.T) {
	h := newHarness(t)
	r := conflictingRepo(h)
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(r.Dir, name)); return string(b) }

	h.click("Branches and Tags")
	h.until("the branches", func() bool { return tb.refs.info != nil })
	h.tt.Frame()
	h.menu("topic", "Merge into main…")
	h.until("the preview", h.shows("3 files will conflict"))
	if !hasExact(h, "a.txt") || !hasExact(h, "conflict") {
		t.Fatalf("preview %q", h.tt.Texts())
	}
	h.click("Fast-Forward If Possible")
	h.click("Create Merge Commit")
	if m := mergeModes[h.app.mergeUI.mode]; m != write.MergeNoFF {
		t.Fatalf("mode %v chosen", m)
	}
	h.click("Merge")
	h.until("the stop", h.shows("Merge stopped: 3 conflicted files left"))

	tb.sel = "changes"
	h.app.Changed()
	h.tt.Frame()
	// Each conflict says what kind it is: once the status read after the
	// merge wrote its index shows, not one read halfway.
	h.until("the conflicts", func() bool {
		return hasExact(h, "a.txt") && hasExact(h, "both modified") && hasExact(h, "deleted by them")
	})
	h.click("a.txt")
	h.until("the editor", h.shows("Conflict 1"))
	h.click("Theirs")
	h.click("Save and Mark Resolved")
	h.until("a.txt resolved", func() bool { return read("a.txt") == "theirs\n" && !strings.Contains(r.Git("ls-files", "-u"), "a.txt") })
	h.idle(tb, "the resolve")

	h.until("b.bin listed", func() bool { return hasExact(h, "b.bin") })
	h.click("b.bin")
	h.until("the sides", h.shows("Binary file changed on both sides"))
	h.click("Take Ours")
	h.until("b.bin resolved", func() bool { return !strings.Contains(r.Git("ls-files", "-u"), "b.bin") })
	h.idle(tb, "the take")

	h.until("c.txt listed", func() bool { return hasExact(h, "c.txt") })
	h.menu("c.txt", "Take Theirs for File")
	h.until("c.txt resolved", func() bool { return r.Git("ls-files", "-u") == "" })
	if _, err := os.Stat(filepath.Join(r.Dir, "c.txt")); !os.IsNotExist(err) {
		t.Fatal("c.txt kept though theirs deleted it")
	}
	h.idle(tb, "the delete")

	h.until("no conflicts left", func() bool {
		st := tb.s.State.Status
		return st != nil && st.Unmerged() == 0 && h.tt.HasText("Merge stopped")
	})
	// The last conflict read is let go, once the list, built off the main
	// thread, shows none.
	h.until("the conflict let go", func() bool {
		ms := &tb.merge
		return ms.path == "" && ms.cf.Segments == nil && ms.shown == nil
	})
	h.click("Continue")
	h.idle(tb, "the continue")
	if l := tb.s.Log; l[len(l)-1].Err != nil || h.app.notice != "" {
		t.Fatalf("%s: %v; notice %q; output %q", l[len(l)-1].Name, l[len(l)-1].Err, h.app.notice, l[len(l)-1].Output)
	}
	h.until("the merge commit", func() bool { return len(strings.Fields(r.Git("log", "-1", "--format=%P"))) == 2 })
	h.until("the bar gone", func() bool { return !h.tt.HasText("Merge stopped") })
}

func TestAbortMerge(t *testing.T) {
	h := newHarness(t)
	r := conflictingRepo(h)
	main := strings.TrimSpace(r.Git("rev-parse", "HEAD"))
	r.Run(nil, "merge", "topic")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the bar", h.shows("Merge stopped"))
	h.click("Abort…")
	h.until("the question", h.shows("Abort the merge?"))
	h.click("Abort")
	h.until("aborted", func() bool {
		_, err := os.Stat(filepath.Join(r.GitDir(), "MERGE_HEAD"))
		return os.IsNotExist(err) && strings.TrimSpace(r.Git("status", "--porcelain")) == ""
	})
	if strings.TrimSpace(r.Git("rev-parse", "HEAD")) != main {
		t.Fatal("HEAD moved")
	}
}

// A long run of unchanged text opened keeps its last lines, those next
// to the conflict after it, and counts what it leaves out.
func TestOpenedText(t *testing.T) {
	var b strings.Builder
	for i := range maxOpenedLines + 500 {
		b.WriteString("line " + strconv.Itoa(i) + "\n")
	}
	got := openedText([]byte(b.String()))
	last := "line " + strconv.Itoa(maxOpenedLines+499)
	if !strings.HasPrefix(got, "line 0\n") || !strings.HasSuffix(got, last) || !strings.Contains(got, "\n⋯ 500 more lines\n") {
		t.Fatalf("opened %.20q…%q", got, got[max(0, len(got)-40):])
	}
	if got := openedText([]byte("a\nb\n")); got != "a\nb" {
		t.Fatalf("short run %q", got)
	}
}

// A write that leaves the conflicted file as it was, as a background
// fetch or another file staged, keeps the choices made and the text
// typed; one that changed the file on disk starts again, and says so.
func TestMergeChoicesOutliveOtherWrites(t *testing.T) {
	h := newHarness(t)
	r := conflictingRepo(h)
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	r.Run(nil, "merge", "topic")
	h.until("the conflicts", func() bool { return hasExact(h, "a.txt") })
	r.Write("z.txt", "z\n")
	r.Write("y.txt", "y\n")
	h.until("z listed", func() bool { return hasExact(h, "z.txt") && hasExact(h, "y.txt") })
	h.click("a.txt")
	h.until("the editor", h.shows("Conflict 1"))
	ms := &tb.merge
	h.click("Edit")
	ms.custom[0] = "typed by hand\n"
	h.app.Changed()

	stage := func(path string) {
		t.Helper()
		w := tb.s.Writes
		if _, err := tb.s.Submit(write.Stage(tb.s.Where(), []string{path})); err != nil {
			t.Fatal(err)
		}
		h.until("the write counted", func() bool { return tb.s.Writes > w })
		h.until("reloaded", func() bool { return ms.readW == tb.s.Writes && !ms.loading })
	}
	stage("z.txt")
	if ms.choices[0] != conflict.Custom || ms.custom[0] != "typed by hand\n" {
		t.Fatalf("after an unrelated write: choice %v, text %q", ms.choices[0], ms.custom[0])
	}
	if ms.err != "" {
		t.Fatalf("an unchanged file said %q", ms.err)
	}

	r.Write("a.txt", "<<<<<<< HEAD\nours again, longer\n=======\ntheirs again\n>>>>>>> topic\n")
	stage("y.txt")
	if ms.choices[0] != conflict.Unresolved {
		t.Fatalf("a file changed on disk kept choice %v", ms.choices[0])
	}
	h.until("why", h.shows(locales.MergeChangedOnDisk()))
}

// A conflicted file edited in another editor shows as it is now, with
// no write of the app's to read it again: the choices made stay while
// its conflicts are the ones they were made on, and go, said, once one
// changed.
func TestMergeRereadsAFileEditedElsewhere(t *testing.T) {
	h := newHarness(t)
	r := conflictingRepo(h)
	h.trust.Set(r.GitDir(), true)
	h.app.Changed()
	r.Run(nil, "merge", "topic")
	h.app.Open(r.Dir)
	h.app.Changed()
	tb := h.app.current()
	h.until("the conflicts", func() bool { return hasExact(h, "a.txt") })
	h.click("a.txt")
	h.until("the editor", h.shows("Conflict 1"))
	ms := &tb.merge
	h.click("Theirs")
	if ms.choices[0] != conflict.Theirs {
		t.Fatalf("choice %v", ms.choices[0])
	}
	w := tb.s.Writes

	r.Write("a.txt", "added elsewhere\n<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> topic\n")
	h.until("the text added", h.shows("added elsewhere"))
	if ms.choices[0] != conflict.Theirs || ms.err != "" {
		t.Fatalf("the same conflict: choice %v, said %q", ms.choices[0], ms.err)
	}

	r.Write("a.txt", "added elsewhere\n<<<<<<< HEAD\nours, edited elsewhere\n=======\ntheirs\n>>>>>>> topic\n")
	h.until("the conflict edited", h.shows("ours, edited elsewhere"))
	h.until("why", h.shows(locales.MergeChangedOnDisk()))
	if ms.choices[0] != conflict.Unresolved {
		t.Fatalf("a changed conflict kept choice %v", ms.choices[0])
	}
	if tb.s.Writes != w {
		t.Fatal("a write of the app's read the file again")
	}
}

// A conflict edited elsewhere to text of the same size, its time put
// back, is told from the one the choices were made on when the file is
// read again: by what it holds, not by its size and time.
func TestMergeTellsAnEditOfTheSameSize(t *testing.T) {
	h := newHarness(t)
	r := conflictingRepo(h)
	h.trust.Set(r.GitDir(), true)
	h.app.Changed()
	r.Run(nil, "merge", "topic")
	h.app.Open(r.Dir)
	h.app.Changed()
	tb := h.app.current()
	h.until("the conflicts", func() bool { return hasExact(h, "a.txt") })
	h.click("a.txt")
	h.until("the editor", h.shows("Conflict 1"))
	ms := &tb.merge
	h.click("Theirs")
	name := filepath.Join(r.Dir, "a.txt")
	before, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := os.ReadFile(name)
	edited := strings.Replace(string(old), "ours\n", "OURS\n", 1)
	if edited == string(old) {
		t.Fatalf("no ours side in %q", old)
	}
	r.Write("a.txt", edited)
	if err := os.Chtimes(name, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}
	r.Write("z.txt", "z\n")
	w := tb.s.Writes
	if _, err := tb.s.Submit(write.Stage(tb.s.Where(), []string{"z.txt"})); err != nil {
		t.Fatal(err)
	}
	h.until("read again", func() bool { return tb.s.Writes > w && ms.readW == tb.s.Writes && !ms.loading })
	if ms.choices[0] != conflict.Unresolved {
		t.Fatalf("a conflict edited to the same size kept choice %v", ms.choices[0])
	}
	h.until("why", h.shows(locales.MergeChangedOnDisk()))
	h.until("the edit shown", h.shows("OURS"))
}

// A save that failed says why until the file is read again and shows
// well: the error does not outlive it.
func TestMergeSaveErrorGoesWithARead(t *testing.T) {
	h := newHarness(t)
	r := conflictingRepo(h)
	h.trust.Set(r.GitDir(), true)
	h.app.Changed()
	r.Run(nil, "merge", "topic")
	h.app.Open(r.Dir)
	h.app.Changed()
	tb := h.app.current()
	h.until("the conflicts", func() bool { return hasExact(h, "a.txt") })
	h.click("a.txt")
	h.until("the editor", h.shows("Conflict 1"))
	ms := &tb.merge
	ms.err = "the save failed"
	h.app.Changed()
	r.Write("z.txt", "z\n")
	w := tb.s.Writes
	if _, err := tb.s.Submit(write.Stage(tb.s.Where(), []string{"z.txt"})); err != nil {
		t.Fatal(err)
	}
	h.until("read again", func() bool { return tb.s.Writes > w && ms.readW == tb.s.Writes && !ms.loading })
	h.tt.Frame()
	if h.tt.HasText("the save failed") {
		t.Fatal("a save error outlived a good read")
	}
}

// explainMarking says, for a Mark Resolved whose question never came,
// what the tab's guard holds and the git commands run in the repository
// since from, with how long each took: on Windows the question has not
// come within a minute now and then, which no other machine has shown.
func explainMarking(h *harness, tb *tab, from time.Time) func() string {
	return func() string {
		var b strings.Builder
		fmt.Fprintf(&b, "marking %q (in the repository open: %v), chosen %d, git commands running %d", tb.cv.marking.paths, tb.cv.marking.in == tb.s.Repo, tb.cv.chosen, h.runner.Commands())
		if tb.s.Repo != nil {
			for _, rec := range tb.s.Repo.Runner.Journal().For(tb.s.Repo.GitDir) {
				if !rec.Started.Before(from) {
					fmt.Fprintf(&b, "\n  +%v %v exit %d %s: %s", rec.Started.Sub(from).Round(time.Millisecond), rec.Duration.Round(time.Millisecond), rec.Exit, rec.Err, rec.Short)
				}
			}
		}
		return b.String()
	}
}

// Enter, a double click or Mark Resolved on a file that still holds
// conflict markers asks before staging it, Cancel the default; a file
// whose markers are gone is staged at once.
func TestConflictMarkersAskBeforeStaging(t *testing.T) {
	h := newHarness(t)
	r := conflictingRepo(h)
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	r.Run(nil, "merge", "topic")
	h.until("the conflicts", func() bool { return hasExact(h, "a.txt") })
	conflicted := func(p string) bool { return strings.Contains(r.Git("ls-files", "-u", "--", p), p) }
	cf := &tb.cv.confirm
	h.click("a.txt")
	h.until("the editor", h.shows("Conflict 1"))

	h.explain = explainMarking(h, tb, time.Now())
	h.tt.Key(0, ui.KeyEnter)
	h.until("the question", func() bool { return cf.open })
	h.explain = nil
	if cf.safe || cf.button != locales.ChangesMarkResolvedAnyway() || !strings.Contains(cf.message, "a.txt") {
		t.Fatalf("question %+v", *cf)
	}
	h.click("Cancel")
	h.tt.Frame()
	if !conflicted("a.txt") {
		t.Fatal("Enter staged a.txt with its markers")
	}

	h.click("a.txt")
	// The second click of a double click: the platform counts the clicks,
	// and the Tester's Click is always a first.
	if rc, ok := h.tt.Find("a.txt"); ok {
		h.tt.ClickCount(rc.Center(), 2)
	}
	h.until("the question again", func() bool { return cf.open })
	h.click("Cancel")
	h.tt.Frame()
	if !conflicted("a.txt") {
		t.Fatal("a double click staged a.txt with its markers")
	}

	h.tt.RightClick("a.txt")
	if err := h.tt.ChooseMenuItem(locales.ChangesMarkResolved(1)); err != nil {
		t.Fatalf("%v: %q", err, h.tt.Menu())
	}
	h.until("the question from the menu", func() bool { return cf.open })
	h.click(locales.ChangesMarkResolvedAnyway())
	h.until("a.txt staged as it is", func() bool { return !conflicted("a.txt") })
	h.idle(tb, "the stage")

	// Its markers taken out by hand: staged without a word.
	r.Write("b.bin", "\x00resolved")
	h.until("b.bin listed", func() bool { return hasExact(h, "b.bin") })
	h.tt.RightClick("b.bin")
	if err := h.tt.ChooseMenuItem(locales.ChangesMarkResolved(1)); err != nil {
		t.Fatalf("%v: %q", err, h.tt.Menu())
	}
	h.until("b.bin staged", func() bool { return !conflicted("b.bin") })
	if cf.open {
		t.Fatalf("asked about a file with no markers: %+v", *cf)
	}
}

// Edit, kept off for a conflict too long to edit in place, says why
// under the pointer, where the other choices stand as they did.
func TestMergeEditTooLongSaysWhy(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Write("a.txt", "base\n")
	r.Commit("base")
	r.Git("switch", "-q", "-c", "topic")
	r.Write("a.txt", "theirs\n")
	r.Commit("topic")
	r.Git("switch", "-q", "main")
	r.Write("a.txt", strings.Repeat("ours\n", maxEditLines+1))
	r.Commit("main")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	r.Run(nil, "merge", "topic")
	h.until("the conflicts", func() bool { return hasExact(h, "a.txt") })
	h.click("a.txt")
	h.until("the editor", h.shows("Conflict 1"))
	edit, _ := h.tt.Find("Edit")
	base, _ := h.tt.Find("Base")
	ours, _ := h.tt.Find("Ours")
	if edit.Y != ours.Y || edit.H != ours.H || edit.X <= base.X+base.W {
		t.Fatalf("Edit at %v, Base at %v, Ours at %v", edit, base, ours)
	}
	why := locales.MergeEditTooLong(maxEditLines)
	h.tt.MoveTo(pt(edit.X+edit.W/2, edit.Y+edit.H/2))
	h.tt.Frame()
	h.tt.Advance(2 * time.Second)
	h.until("the tooltip", h.shows(why))
}

// A conflict that failed to load says why, and offers no side to take:
// both would have read as deleted.
func TestMergeLoadErrorIsNotADeletion(t *testing.T) {
	h := newHarness(t)
	r := conflictingRepo(h)
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	r.Run(nil, "merge", "topic")
	h.until("the conflicts", func() bool { return hasExact(h, "a.txt") })
	h.click("a.txt")
	h.until("the editor", h.shows("Conflict 1"))
	tb.merge.cf = session.ConflictFile{Path: "a.txt", Err: errors.New("git ls-files failed")}
	h.app.Changed()
	h.tt.Frame()
	if !h.tt.HasText("git ls-files failed") || h.tt.HasText(locales.MergeDeletedHere()) || h.tt.HasText(locales.MergeDeleteIt()) {
		t.Fatalf("texts %q", h.tt.Texts())
	}
	// ls-files found no stage: resolved outside the app, before the
	// status read says so.
	tb.merge.cf = session.ConflictFile{Path: "a.txt"}
	h.app.Changed()
	h.tt.Frame()
	if h.tt.HasText(locales.MergeDeletedHere()) || h.tt.HasText(locales.MergeDeleteIt()) {
		t.Fatalf("no stages: texts %q", h.tt.Texts())
	}
	// Deleted on both sides: git keeps the base stage alone.
	tb.merge.cf = session.ConflictFile{Path: "a.txt", Staged: true}
	h.app.Changed()
	h.tt.Frame()
	if !h.tt.HasText(locales.MergeDeleteIt()) {
		t.Fatalf("both deleted: texts %q", h.tt.Texts())
	}
}

// Two quick Enters on a conflicted file read it once and ask once: the
// second comes while the first still reads.
func TestMarkResolvedReadsOnce(t *testing.T) {
	h := newHarness(t)
	r := conflictingRepo(h)
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	r.Run(nil, "merge", "topic")
	h.until("the conflicts", func() bool { return hasExact(h, "a.txt") })
	h.click("a.txt")
	h.until("the editor", func() bool { return h.tt.HasText("Conflict 1") && !tb.merge.loading })
	// Each read of the conflict asks git once for its marker size.
	reads := func() int {
		n := 0
		for _, rec := range tb.s.Repo.Runner.Journal().For(tb.s.Repo.GitDir) {
			if strings.Contains(rec.Line, "check-attr -z conflict-marker-size -- a.txt") {
				n++
			}
		}
		return n
	}
	before := reads()
	cf := &tb.cv.confirm

	h.explain = explainMarking(h, tb, time.Now())
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Key(0, ui.KeyEnter)
	h.until("the question", func() bool { return cf.open })
	h.explain = nil
	if n := reads() - before; n != 1 {
		t.Fatalf("two quick Enters read a.txt %d times", n)
	}
	h.click("Cancel")
	// One once the first has answered reads again: what it asks is its
	// own.
	h.click("a.txt")
	h.tt.Key(0, ui.KeyEnter)
	h.until("the question again", func() bool { return cf.open })
	h.click("Cancel")
	if n := reads() - before; n != 2 {
		t.Fatalf("an Enter after the question read a.txt %d times in all", n)
	}
}

// A Mark Resolved whose read the view's leaving stopped is asked again
// when the view is back: the read stopped never answers.
func TestMarkResolvedAfterLeavingTheView(t *testing.T) {
	h := newHarness(t)
	r := conflictingRepo(h)
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	r.Run(nil, "merge", "topic")
	h.until("the conflicts", func() bool { return hasExact(h, "a.txt") })
	h.click("a.txt")
	h.until("the editor", func() bool { return h.tt.HasText("Conflict 1") && !tb.merge.loading })
	cf := &tb.cv.confirm

	// The read is answered on the main thread, through the updates the
	// harness runs only while it waits: History is shown before.
	h.tt.Key(0, ui.KeyEnter)
	h.click("History")
	h.until("the history", func() bool { return tb.sel == "history" })
	if cf.open {
		t.Fatal("the question came after the view was left")
	}
	h.click("Changes")
	h.until("the conflicts again", func() bool { return hasExact(h, "a.txt") })
	h.click("a.txt")
	h.tt.Key(0, ui.KeyEnter)
	h.until("the question", func() bool { return cf.open })
}

// The merge editor emptied once nothing is left to resolve stays empty
// when a build of what it showed lands after.
func TestDroppedMergeStaysEmpty(t *testing.T) {
	h := newHarness(t)
	orig, ran := h.app.Update, make(chan struct{})
	h.app.Update = func(fn func()) { orig(func() { fn(); close(ran) }) }
	h.app.Changed()
	ms := &mergeState{cf: session.ConflictFile{Segments: []conflict.Segment{{Text: []byte("kept\n")}}}}
	h.app.showConflicts(ms)
	h.app.Update = orig
	h.app.Changed()
	ms.drop()
	h.until("the build", func() bool {
		select {
		case <-ran:
			return true
		default:
			return false
		}
	})
	if ms.shown != nil {
		t.Fatalf("an emptied editor holds %+v", ms.shown)
	}
}

// A file git did not merge line by line, as its merge attribute is unset
// (-merge, or binary on a text file), holds our side whole and no
// markers: the editor offers a side, whole, as for a binary file, rather
// than saying its conflicts are resolved.
func TestMergeOffersASideForAFileKeptWhole(t *testing.T) {
	for _, attr := range []string{"-merge", "binary"} {
		t.Run(attr, func(t *testing.T) {
			h := newHarness(t)
			r := h.repoWith()
			r.Write(".gitattributes", "*.txt "+attr+"\n")
			r.Write("w.txt", "base\n")
			r.Commit("base")
			r.Git("switch", "-q", "-c", "topic")
			r.Write("w.txt", "theirs\n")
			r.Commit("topic")
			r.Git("switch", "-q", "main")
			r.Write("w.txt", "ours\n")
			r.Commit("main")
			r.Run(nil, "merge", "topic")
			if !strings.Contains(r.Git("ls-files", "-u"), "w.txt") || readFile(t, filepath.Join(r.Dir, "w.txt")) != "ours\n" {
				t.Fatal("git did not leave w.txt conflicted with our side whole")
			}
			h.trust.Set(r.GitDir(), true)
			h.app.Open(r.Dir)
			h.app.Changed()
			h.until("the conflicts", func() bool { return hasExact(h, "w.txt") })
			h.click("w.txt")
			h.until("the sides", h.shows(locales.MergeWholeBothSides()))
			if h.tt.HasText(locales.MergeNoMarkersLeft()) {
				t.Fatalf("texts %q", h.tt.Texts())
			}
			h.click(locales.MergeTakeTheirs())
			h.until("theirs taken", func() bool {
				return !strings.Contains(r.Git("ls-files", "-u"), "w.txt") && readFile(t, filepath.Join(r.Dir, "w.txt")) == "theirs\n"
			})
		})
	}
}
