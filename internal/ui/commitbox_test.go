package ui

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"ramus/internal/session"
)

// A hook that fails, printing a lot, leaves the box its size: its last
// lines show, the rest is in the log, and the error bar does not say it
// again. Committing without hooks goes through; Skip hooks, ticked for a
// commit, is not left ticked after it.
func TestCommitHookFails(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	h := newHarness(t)
	r := h.repoWith()
	var hook strings.Builder
	hook.WriteString("#!/bin/sh\necho 'lint: running checks'\n")
	for i := range 40 {
		hook.WriteString("echo 'x.go:" + string(rune('a'+i%26)) + ": something is wrong' >&2\n")
	}
	hook.WriteString("echo 'lint: 40 problems' >&2\nexit 1\n")
	path := filepath.Join(r.GitDir(), "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(hook.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	r.Write("a.txt", "a")
	r.Git("add", "a.txt")
	h.until("staged", h.shows("Staged (1)"))
	tb := h.app.current()
	cs := &tb.commit
	cs.subject = "Hooked"
	h.app.Changed()
	h.until("ready", func() bool { return commitReady(tb) })
	h.click("Commit to main")
	h.until("the failure", func() bool { return !cs.busy && cs.err != "" })
	h.until("the error bar told", func() bool { return cs.errChecked })
	h.tt.Frame()
	if !h.tt.HasText("Commit Without Hooks") || !h.tt.HasText("Show in Log") || failedWrite(tb) != nil {
		t.Fatalf("texts %q", h.tt.Texts())
	}
	if text, _ := lastLines(cs.err, errLines); !strings.HasSuffix(text, "lint: 40 problems") || strings.Count(text, "\n") != errLines-1 {
		t.Fatalf("shown %q", text)
	}
	if !h.tt.HasText("a.txt") {
		t.Fatal("the staged file is no longer shown")
	}
	h.click("Commit Without Hooks")
	h.until("the commit", func() bool { return strings.TrimSpace(r.Git("log", "-1", "--format=%s")) == "Hooked" })
	h.until("the editor cleared", func() bool { return !cs.busy && cs.subject == "" && cs.err == "" })

	r.Write("b.txt", "b")
	r.Git("add", "b.txt")
	h.until("staged", h.shows("Staged (1)"))
	cs.subject, cs.noVerify = "Skipped", true
	h.app.Changed()
	h.until("ready", func() bool { return commitReady(tb) })
	h.click("Commit to main")
	h.until("the commit", func() bool { return strings.TrimSpace(r.Git("log", "-1", "--format=%s")) == "Skipped" })
	h.until("the editor cleared", func() bool { return !cs.busy && cs.subject == "" })
	if cs.noVerify {
		t.Fatal("Skip hooks is still ticked")
	}
}

// A commit that failed for a reason not of its hooks, with hooks there,
// is not offered to commit without them, which would skip the user's
// checks for nothing.
func TestCommitFailsNotForHooks(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the hook is a shell script")
	}
	h := newHarness(t)
	r := h.repoWith()
	path := filepath.Join(r.GitDir(), "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	r.Git("config", "commit.gpgSign", "true")
	r.Git("config", "gpg.format", "openpgp")
	r.Git("config", "gpg.program", "false")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	r.Write("a.txt", "a")
	r.Git("add", "a.txt")
	h.until("staged", h.shows("Staged (1)"))
	tb := h.app.current()
	cs := &tb.commit
	cs.subject = "Signed"
	h.app.Changed()
	h.until("ready", func() bool { return commitReady(tb) })
	h.click("Commit to main")
	h.until("the failure", func() bool { return !cs.busy && cs.err != "" })
	if !strings.Contains(cs.err, "gpg") {
		t.Fatalf("failed with %q", cs.err)
	}
	if cs.withoutHooks {
		t.Fatal("a signing failure offered to commit without hooks")
	}
}

// A commit made says so, with Undo, which takes it back and puts its
// message back in the editor. The box keeps its setup, and its Recent
// menu, while the setup is read again.
func TestCommitUndo(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	r.Write("a.txt", "a")
	r.Git("add", "a.txt")
	h.until("staged", h.shows("Staged (1)"))
	tb := h.app.current()
	cs := &tb.commit
	before := strings.TrimSpace(r.Git("rev-parse", "HEAD"))
	cs.subject, cs.body = "Add a", "Because."
	h.app.Changed()
	h.until("ready", func() bool { return commitReady(tb) })
	h.click("Commit to main")
	h.until("the toast", h.shows("Committed “Add a”"))
	if cs.setup == nil || !h.tt.HasText("Recent") {
		t.Fatal("the setup went while it is read again")
	}
	h.click("Undo")
	h.until("the undo", func() bool { return strings.TrimSpace(r.Git("rev-parse", "HEAD")) == before })
	if cs.subject != "Add a" || cs.body != "Because." {
		t.Fatalf("editor %q %q", cs.subject, cs.body)
	}
	h.until("staged again", h.shows("Staged (1)"))
}

// The toast's Undo takes back the commit it was shown for and no other:
// once Undo from the menu took that back, it says nothing was undone,
// though the commit before has the same name.
func TestCommitUndoOnlyItsOwn(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	tb := h.app.current()
	cs := &tb.commit
	for _, f := range []string{"a", "b"} {
		r.Write(f+".txt", f)
		r.Git("add", f+".txt")
		h.until("staged", h.shows("Staged (1)"))
		cs.subject = "Add " + f
		h.app.Changed()
		h.until("ready", func() bool { return commitReady(tb) })
		h.click("Commit to main")
		h.until("the toast", h.shows("Committed “Add "+f+"”"))
		h.idle(tb, "the commit done")
	}
	first := strings.TrimSpace(r.Git("rev-parse", "HEAD~1"))
	h.app.undo(tb, false)
	h.app.Changed()
	h.until("b undone", func() bool { return strings.TrimSpace(r.Git("rev-parse", "HEAD")) == first })
	h.idle(tb, "the undo done")
	h.click("Undo")
	h.until("the refusal", h.shows("Nothing undone: other changes came since"))
	h.idle(tb, "nothing more")
	if got := strings.TrimSpace(r.Git("rev-parse", "HEAD")); got != first {
		t.Fatalf("the toast for \"Add b\" undid \"Add a\" too")
	}
}

// The commit that ends a merge has no Undo in its toast: undone, the
// merge would not be in progress again, and its message committed again
// would make a plain commit of it.
func TestCommitMergeNoUndo(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Write("a.txt", "base\n")
	r.Commit("base")
	r.Git("switch", "-q", "-c", "other")
	r.Write("a.txt", "theirs\n")
	r.Commit("theirs")
	r.Git("switch", "-q", "main")
	r.Write("a.txt", "ours\n")
	r.Commit("ours")
	r.Run(nil, "merge", "-q", "other")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the merge", h.shows("Commit Merge"))
	tb := h.app.current()
	cs := &tb.commit
	h.until("git's message", func() bool { return cs.subject == "Merge branch 'other'" })
	r.Write("a.txt", "both\n")
	r.Git("add", "a.txt")
	h.until("resolved", func() bool { return commitReady(tb) })
	h.click("Commit Merge")
	h.until("the toast", h.shows("Committed “Merge branch 'other'”"))
	if h.tt.HasText("Undo") {
		t.Fatal("the commit of a merge offers Undo")
	}
}

// The commit button says why it is disabled; a recent message chosen
// over one written asks first.
func TestCommitWhyNotAndRecent(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	cs := &tb.commit
	h.until("the reason", func() bool { _, why := commitWhyNot(tb); return why == "Stage changes to commit" })
	r.Write("a.txt", "a")
	r.Git("add", "a.txt")
	h.until("staged", h.shows("Staged (1)"))
	if _, why := commitWhyNot(tb); why != "Write a summary to commit" {
		t.Fatalf("why %q", why)
	}

	h.until("recent", func() bool { return cs.setup != nil && len(cs.setup.Recent) > 0 })
	cs.subject = "Written"
	h.app.Changed()
	h.tt.Frame()
	h.click("Recent")
	// The menu is drawn in the window, not the system's: its item is
	// clicked as the user does.
	h.click("one")
	h.until("the question", h.shows("Replace the message?"))
	if cs.subject != "Written" {
		t.Fatalf("replaced before asking: %q", cs.subject)
	}
	h.click("Replace")
	if cs.subject != "one" {
		t.Fatalf("subject %q", cs.subject)
	}
}

// Amending a commit already on the upstream says so, and pushes with a
// force, after asking; one not pushed yet is amended and pushed.
func TestAmendPushed(t *testing.T) {
	h := newHarness(t)
	up := h.repoWith()
	up.Git("config", "receive.denyCurrentBranch", "ignore")
	r := h.repoWith()
	r.Git("remote", "add", "origin", up.Dir)
	r.Git("fetch", "-q", "origin")
	r.Git("reset", "-q", "--hard", "origin/main")
	r.Git("branch", "-q", "--set-upstream-to", "origin/main")
	r.Write("a.txt", "a\n")
	r.Commit("add a")
	r.Git("push", "-q", "origin", "main")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	cs := &tb.commit
	h.until("set up", func() bool { return cs.setup != nil })
	cs.amend = true
	h.app.Changed()
	h.until("the pushed commit", h.shows("Amend Pushed Commit"))
	h.until("its message", func() bool { return cs.subject == "add a" })
	cs.subject = "add a, amended"
	h.app.Changed()
	h.click("Amend and Force Push…")
	h.until("the question", h.shows("Overwrite origin/main?"))
	h.click("Amend and Force Push")
	h.until("the force push", func() bool {
		out, _ := up.Run(nil, "log", "-1", "--format=%s", "main")
		return strings.TrimSpace(out) == "add a, amended"
	})
	h.idle(tb, "the push done")
	if h.tt.HasText("was rewritten after it was pushed") {
		t.Fatal("a force push offered after one")
	}

	r.Write("b.txt", "b\n")
	r.Commit("add b")
	h.until("set up again", func() bool { return !cs.busy && cs.setup != nil && !cs.loading })
	cs.amend = true
	h.app.Changed()
	h.until("the commit not pushed", h.shows("Amend and Push"))
	if h.tt.HasText("Amend Pushed Commit") {
		t.Fatal("a commit not pushed told as pushed")
	}
}

// With Amend ticked, the commit box and the sync button both read the
// track as the refs change; neither is left waiting on a read the other
// replaced.
func TestAmendTrackShared(t *testing.T) {
	h := newHarness(t)
	up := h.repoWith()
	up.Git("config", "receive.denyCurrentBranch", "ignore")
	r := h.repoWith()
	r.Git("remote", "add", "origin", up.Dir)
	r.Git("fetch", "-q", "origin")
	r.Git("reset", "-q", "--hard", "origin/main")
	r.Git("branch", "-q", "--set-upstream-to", "origin/main")
	r.Write("a.txt", "a\n")
	r.Commit("add a")
	r.Git("push", "-q", "origin", "main")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	cs := &tb.commit
	h.until("set up", func() bool { return cs.setup != nil })
	cs.amend = true
	h.app.Changed()
	h.until("the pushed commit", h.shows("Amend Pushed Commit"))
	r.Write("b.txt", "b\n")
	r.Commit("add b")
	h.until("the sync button ahead", h.shows("Push 1 commit to origin/main"))
	h.until("the commit box ahead", func() bool {
		return !cs.trackLoading && cs.trackRead == "refs/heads/main" && cs.track.Ahead == 1
	})
}

// While a merge waits for its commit, the box offers git's message and
// commits the merge once conflicts are resolved; while a rebase waits on
// its continue it is not there, but where it stopped to edit a commit.
func TestCommitDuringOperations(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Write("a.txt", "base\n")
	r.Commit("base")
	r.Git("switch", "-q", "-c", "other")
	r.Write("a.txt", "theirs\n")
	r.Commit("theirs")
	r.Git("switch", "-q", "main")
	r.Write("a.txt", "ours\n")
	r.Commit("ours")
	if _, err := r.Run(nil, "merge", "-q", "other"); err == nil {
		t.Fatal("the merge did not stop")
	}
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the merge", h.shows("Commit Merge"))
	tb := h.app.current()
	cs := &tb.commit
	h.until("git's message", func() bool { return cs.subject == "Merge branch 'other'" })
	if cs.body != "" {
		t.Fatalf("body %q", cs.body)
	}
	h.until("the reason", func() bool { _, why := commitWhyNot(tb); return why == "Resolve the conflicts to commit" })
	r.Write("a.txt", "both\n")
	r.Git("add", "a.txt")
	h.until("resolved", func() bool { return commitReady(tb) })
	h.click("Commit Merge")
	h.until("the merge commit", func() bool {
		return strings.TrimSpace(r.Git("log", "-1", "--format=%P")) != "" && len(strings.Fields(r.Git("log", "-1", "--format=%P"))) == 2
	})
	if msg := strings.TrimSpace(r.Git("log", "-1", "--format=%B")); msg != "Merge branch 'other'" {
		t.Fatalf("message %q", msg)
	}

	// A rebase stopped on a conflict: its continue commits.
	h.idle(tb, "the merge done")
	r.Git("switch", "-q", "-c", "side", "HEAD~1")
	r.Write("a.txt", "side\n")
	r.Commit("side")
	if _, err := r.Run(nil, "rebase", "-q", "main"); err == nil {
		t.Fatal("the rebase did not stop")
	}
	h.until("the rebase", func() bool { return tb.s.State.Operation == "rebase" })
	h.until("the box gone", func() bool { return !h.tt.HasText("Commit and Push") })
	r.Git("rebase", "--abort")

	// A rebase stopped to edit a commit: the box amends it.
	r.Env = []string{"GIT_SEQUENCE_EDITOR=sed -i.bak -e 1s/^pick/edit/"}
	h.app.Changed()
	r.Git("rebase", "-q", "-i", "HEAD~1")
	r.Env = nil
	h.app.Changed()
	h.until("the edit stop", func() bool { return tb.s.State.Operation == "rebase" && cs.prepRead })
	h.until("the box", h.shows("Commit and Push"))
}

// The message git prepared for a cherry-pick gives way to the next
// one's, as one pick ends and another stops between two reads of the
// state, unless it was edited.
func TestCommitNextPreparedMessage(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Write("a.txt", "base\n")
	r.Commit("base")
	r.Git("switch", "-q", "-c", "other")
	r.Write("a.txt", "A\n")
	r.Commit("pick A")
	r.Git("switch", "-q", "main")
	r.Write("a.txt", "main\n")
	r.Commit("main")
	if _, err := r.Run(nil, "cherry-pick", "other"); err == nil {
		t.Fatal("the cherry-pick did not stop")
	}
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	tb := h.app.current()
	cs := &tb.commit
	h.until("the first message", func() bool { return cs.subject == "pick A" })
	if err := os.WriteFile(filepath.Join(r.GitDir(), "MERGE_MSG"), []byte("pick B\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.Write("b.txt", "status changes\n")
	h.until("the next message", func() bool { return cs.subject == "pick B" })

	cs.subject = "mine"
	h.app.Changed()
	if err := os.WriteFile(filepath.Join(r.GitDir(), "MERGE_MSG"), []byte("pick C\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.Write("b.txt", "status changes again\n")
	h.until("the status read", func() bool {
		return cs.prepRead && cs.prepStatus == tb.s.State.Status && strings.HasPrefix(cs.prep.Message, "pick C")
	})
	if cs.subject != "mine" {
		t.Fatalf("an edited message replaced: %q", cs.subject)
	}
}

// Amend ticked over the commit template, which the user has not written
// in, puts HEAD's message there, which the amend keeps; unticked, the
// template comes back.
func TestAmendOverTemplate(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Write(".tpl", "Ticket: \n\n# say why\n")
	r.Git("config", "commit.template", ".tpl")
	r.Write(".gitignore", ".tpl\n")
	r.Commit("the real message")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	tb := h.app.current()
	cs := &tb.commit
	h.until("the template", func() bool { return strings.HasPrefix(cs.subject, "Ticket:") })
	cs.amend = true
	h.app.Changed()
	h.until("HEAD's message", func() bool { return cs.subject == "the real message" })
	cs.amend = false
	h.app.Changed()
	h.until("the template back", func() bool { return strings.HasPrefix(cs.subject, "Ticket:") })
	cs.amend = true
	h.app.Changed()
	h.until("ready", func() bool { return cs.subject == "the real message" && commitReady(tb) })
	h.click("Amend Last Commit")
	h.until("amended", func() bool { return !cs.busy && cs.subject != "the real message" })
	if got := strings.TrimSpace(r.Git("log", "-1", "--format=%B")); got != "the real message" {
		t.Fatalf("HEAD's message now %q", got)
	}
}

// A setup read again after a commit that lands as Amend is ticked over
// the emptied editor leaves the template out: HEAD's message goes there.
func TestAmendBeforeTemplate(t *testing.T) {
	cs := &commitState{amend: true, draftRead: true, setup: &session.CommitSetup{Template: "Subject line\n"}}
	cs.fillTemplate()
	if cs.subject != "" || cs.body != "" {
		t.Fatalf("the template went in over Amend: %q %q", cs.subject, cs.body)
	}
	cs.amend = false
	cs.fillTemplate()
	if cs.subject != "Subject line" {
		t.Fatalf("no template without Amend: %q", cs.subject)
	}
}
