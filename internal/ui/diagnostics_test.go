package ui

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"ramus/internal/crashlog"
	"ramus/internal/git/lifetime"
)

func TestDiagnostics(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith("a.txt")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("a.txt"))
	h.app.Crash = crashlog.New(t.TempDir(), "9.9.9")
	h.app.Changed()
	if _, err := h.app.Crash.Panic(r.Dir, r.GitDir(), lifetime.Panic{Value: "boom", Stack: "goroutine 1"}); err != nil {
		t.Fatal(err)
	}
	h.app.openDiagnostics()
	h.app.Changed()
	h.until("the crash report offered", func() bool { return h.app.diag.crashName != "" })
	text := h.app.diagnostics()
	for _, want := range []string{"Ramus: 9.9.9", "Git: ", "Open repositories: 1", "1: sha1; files refs"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, r.Dir) || strings.Contains(text, "boom") {
		t.Errorf("says more than asked:\n%s", text)
	}
	h.tt.Frame()
	h.click("Include the latest crash report (" + h.app.diag.crashName + ")")
	h.click("Copy Diagnostics")
	h.until("the copy", func() bool {
		got := h.tt.Clipboard()
		return strings.HasPrefix(got, "Ramus: 9.9.9") && strings.Contains(got, "Panic: boom")
	})
	// The count of git processes is live: a read the open started may end
	// between the frame that copied and this call.
	running := regexp.MustCompile(`(?m)^Git processes running: \d+$`)
	same := func(s string) string { return running.ReplaceAllString(s, "Git processes running: N") }
	if got := h.tt.Clipboard(); same(got) != same(h.app.diagnostics()) {
		t.Fatalf("copied text differs from the text shown")
	}
	// The issue page opens in the browser.
	h.click("Open Issue Page")
	h.until("the page", func() bool { return slices.Contains(h.tt.OpenedURLs(), issueURL) })
}

// Showing the crash reports' folder or opening the settings file says
// why when the system cannot, rather than do nothing.
func TestOpenFailuresShown(t *testing.T) {
	h := newHarness(t)
	// Relative paths, which no opener takes.
	h.app.Crash = crashlog.New("crashes", "9.9.9")
	h.app.SettingsPath = "settings.json"
	h.app.runCommand("crash-reports")
	h.app.Changed()
	h.until("the crash reports' failure", func() bool { return h.app.notice != "" })
	h.app.openSettings()
	h.app.Changed()
	h.until("the settings", h.shows("Settings file"))
	h.click("Open")
	h.until("the settings file's failure", func() bool { return h.app.settingsUI.err != "" })
}
