package ui

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"ramus/internal/git/gittest"
	"ramus/internal/git/gittest/testrun"
	"ramus/internal/git/run"
	"ramus/internal/git/snapshot"
	"ramus/internal/git/trust"
	"ramus/internal/library"
	"ramus/internal/session"
	"ramus/internal/settings"
	"ramus/internal/tools"
)

// harness runs the app's view headless; Update queues functions that pump
// runs on the test goroutine, as the main thread would.
type harness struct {
	t       *testing.T
	app     *App
	tt      *ui.Tester
	updates chan func()
	trust   *trust.Store
	lib     *library.Library
	runner  *run.Runner
	// seen are the sessions of every tab a frame showed, so that one a
	// test closed has stopped too before its folder is removed.
	seen map[*session.Session]bool
	// panics lets a repository's work panic; otherwise a panic, which the
	// app recovers from, fails the test with its stack at once.
	panics bool
	// explain, when set, adds to what a wait that timed out says: what
	// the test knows of the state it waited on.
	explain func() string
}

// note records the sessions of the tabs now open.
func (h *harness) note() {
	if h.seen == nil {
		h.seen = map[*session.Session]bool{}
	}
	for _, t := range h.app.tabs {
		h.seen[t.s] = true
	}
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	return newHarnessWith(t, testrun.Runner(t))
}

// newHarnessWith is newHarness with the app running git through r.
func newHarnessWith(t *testing.T, r *run.Runner) *harness {
	t.Helper()
	dir := t.TempDir()
	ts, err := trust.Load(filepath.Join(dir, "trust.json"))
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.Load(filepath.Join(dir, "library.json"))
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, updates: make(chan func(), 1024), trust: ts, lib: lib, runner: r}
	h.app = NewApp(Deps{Runner: r, Trust: ts, Library: lib, Settings: settings.Defaults,
		Update: func(fn func()) { h.updates <- fn }})
	h.tt = ui.NewTester(h.app.View, 1200, 800)
	t.Cleanup(h.reactive)
	// The app looks for the editors and terminals installed as it starts
	// and posts what it found, on a slow machine in the middle of a test
	// that counts or takes what is posted: it is taken here.
	deadline := time.After(time.Minute)
	for !h.app.palette.found {
		select {
		case fn := <-h.updates:
			fn()
		case <-deadline:
			t.Fatal("the editors and terminals were not looked for")
		}
	}
	return h
}

// until pumps updates and frames until ok holds. It gives up after a
// minute: a push took over twenty seconds on a slow day of CI's Windows
// runner, where every test of git ran half as long again.
func (h *harness) until(what string, ok func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(time.Minute)
	for {
		h.tt.Frame()
		h.note()
		for s := range h.seen {
			if p := s.Panic; p != nil && !h.panics {
				h.t.Fatalf("a repository's work panicked: %s\n%s", p.Value, p.Stack)
			}
		}
		if ok() {
			return
		}
		select {
		case fn := <-h.updates:
			fn()
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			more := ""
			if h.explain != nil {
				more = "\n" + h.explain()
			}
			h.t.Fatalf("timed out waiting for %s; texts %q%s", what, h.tt.Texts(), more)
		}
	}
}

// reactive fails the test on the mistakes a view of signals makes
// silently: a read that happens once, an effect that depends on nothing,
// a write while a view or a binding runs, and a memo read after its view
// went, each a view that stops following the state; and a DynamicOn
// whose key changed but printed the same, equal by identity alone, which
// remakes its pane on every update and costs every frame.
func (h *harness) reactive() {
	h.t.Helper()
	var sameKey []string
	for _, r := range h.tt.Remakes() {
		if r.Cause == ui.RemakeSameKey {
			sameKey = append(sameKey, r.At)
		}
	}
	for _, l := range []struct {
		what  string
		where []string
	}{
		{"signals read once, outside any binding", h.tt.Untracked()},
		{"effects that read no signal", h.tt.StaticEffects()},
		{"signals written while a view or binding ran", h.tt.OwnedWrites()},
		{"memos used after their view went", h.tt.DisposedMemos()},
		{"panes remade for a key that printed the same", slices.Compact(slices.Sorted(slices.Values(sameKey)))},
	} {
		if len(l.where) > 0 {
			h.t.Errorf("%s:\n%s", l.what, strings.Join(l.where, "\n"))
		}
	}
}

// do changes the app's state as a test, outside any handler: it tells
// the views, as a handler would.
func (h *harness) do(fn func()) {
	fn()
	h.app.Changed()
}

// showsOldSide reports whether a patch shows its old text beside the new,
// as a viewer side by side does, or, with false, that none does.
func (h *harness) showsOldSide(want bool) func() bool {
	return func() bool {
		return slices.ContainsFunc(h.tt.AccessAll(), func(a ui.AccessInfo) bool { return a.Name == "Old text" }) == want
	}
}

func (h *harness) shows(s string) func() bool { return func() bool { return h.tt.HasText(s) } }

// describes reports whether an element tells assistive technology s, as
// a glyph standing for a word does, as a line of a description.
func (h *harness) describes(s string) func() bool {
	return func() bool {
		return slices.ContainsFunc(h.tt.AccessAll(), func(a ui.AccessInfo) bool { return slices.Contains(strings.Split(a.Description, "\n"), s) })
	}
}

// patchHas reports whether the viewer of pv is built and its new side
// holds added and its old side removed.
func patchHas(pv *patchView, added, removed string) func() bool {
	return func() bool {
		return pv.d != nil && strings.Contains(pv.d.New.String(), added) && strings.Contains(pv.d.Old.String(), removed)
	}
}

func (h *harness) click(s string) {
	h.t.Helper()
	h.note()
	h.inPlace(s)
	if err := h.tt.Click(s); err != nil {
		// What a test waited for and what it clicks next can arrive in
		// different frames, as a list's rows after the bar's subject:
		// the click waits for its own target, as a user does.
		h.until("something to click that shows "+s, func() bool {
			h.inPlace(s)
			return h.tt.Click(s) == nil
		})
	}
	h.tt.Frame()
}

// inPlace lets what shows s, found but with no area, as a row opening its
// place in a list with a MoveAnimation, get there: the Tester's clock
// stands still until advanced.
func (h *harness) inPlace(s string) {
	if r, ok := h.tt.Find(s); ok && (r.W == 0 || r.H == 0) {
		h.tt.Advance(time.Second)
	}
}

// repoWith makes a repository the harness closes, and waits for, before
// the repository's folder is removed.
func (h *harness) repoWith(files ...string) *gittest.Repo {
	t := h.t
	r := gittest.Init(t)
	t.Cleanup(h.closeAll)
	r.Write("README", "hello")
	r.Commit("one")
	for _, f := range files {
		r.Write(f, "x")
	}
	return r
}

func (h *harness) closeAll() {
	h.note()
	var lives []<-chan struct{}
	for s := range h.seen {
		lives = append(lives, s.Done())
	}
	closeApp(h.app)
	for _, d := range lives {
		select {
		case <-d:
		case <-time.After(time.Minute):
			h.t.Error("a repository did not close")
		}
	}
}

// closeApp closes a's tabs and waits for its writes, as a quit does: a
// write still going, as of the library, puts files in a test's folder
// as it is removed.
func closeApp(a *App) {
	a.CloseAll()
	a.writes.Wait()
	a.repoPick.reading.Wait()
	if k := a.keeper; k != nil {
		k.Wait()
	}
}

func TestWelcome(t *testing.T) {
	h := newHarness(t)
	told := 0
	h.app.LibraryWritten = func() { told++ }
	h.tt.Frame()
	for _, s := range []string{"Ramus", "Open Repository…", "Clone Repository…"} {
		if !h.tt.HasText(s) {
			t.Fatalf("missing %q in %q", s, h.tt.Texts())
		}
	}
	// Recorded by another window, which tells this one as windows.go
	// does.
	r := h.repoWith()
	h.lib.Opened(r.Dir, time.Unix(1_700_000_000, 0))
	h.app.LibraryChanged()
	h.until("the recent repository", h.shows(filepath.Base(r.Dir)))
	h.click(filepath.Base(r.Dir))
	h.until("the opened repository", h.shows("No local changes"))
	// Opening records it, and the other windows are told.
	h.until("the other windows told", func() bool { return told == 1 })
}

// Typing in the welcome window searches the repositories at once; Down
// and Enter open the one chosen.
func TestWelcomeKeys(t *testing.T) {
	h := newHarness(t)
	one, two := h.repoWith(), h.repoWith()
	h.lib.Opened(one.Dir, time.Unix(1_700_000_000, 0))
	h.lib.Opened(two.Dir, time.Unix(1_700_000_100, 0))
	h.app.LibraryChanged()
	h.until("the recent repositories", h.shows(filepath.Base(one.Dir)))
	h.tt.Frame()
	h.tt.Key(0, ui.KeyDown)
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEnter)
	h.until("the second repository", func() bool { return len(h.app.tabs) == 1 })
	if got := h.app.tabs[0].s.Path; got != one.Dir {
		t.Fatalf("opened %q, want %q", got, one.Dir)
	}
}

func TestOpenFollowsChanges(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("clean status", h.shows("No local changes"))
	if h.tt.HasText("Read-only") {
		t.Fatal("trusted repository shown read-only")
	}
	r.Write("new.txt", "x")
	h.until("the new file", h.shows("new.txt"))
	if !h.tt.HasText("Changes (1)") || !h.tt.HasText("main") {
		t.Fatalf("texts %q", h.tt.Texts())
	}
	h.click("new.txt")
	if r, ok := h.app.current().cv.chosenFile(); !ok || r.sec != secUnstaged {
		t.Fatal("click did not choose the file")
	}
	h.until("its patch", patchHas(&h.app.current().cv.diff.pv, "x", ""))
}

func TestWorktreesInSidebar(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Changed()
	other := filepath.Join(t.TempDir(), "second")
	t.Cleanup(h.closeAll) // before the folder above goes
	r.Git("worktree", "add", "-q", other, "-b", "topic")
	h.app.Open(r.Dir)
	h.app.Changed()
	label := "second  topic"
	h.until("the worktree", h.shows(label))
	h.click(label)
	h.until("its tab", func() bool { return len(h.app.tabs) == 2 })
	if h.app.current().s.Path != library.Clean(other) {
		t.Fatalf("opened %s", h.app.current().s.Path)
	}
}

func TestTrustBanner(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the banner", h.shows("Read-only"))
	h.click("Trust Repository")
	h.until("the banner to go", func() bool { return !h.tt.HasText("Read-only") && h.tt.HasText("No local changes") })
	if !h.trust.Trusted(r.GitDir()) {
		t.Fatal("trust not recorded")
	}
}

// Repositories open stay open behind the one shown: the picker switches
// between them, marks them, and closes one; Cmd+W closes the one shown.
func TestTabs(t *testing.T) {
	h := newHarness(t)
	a, b := h.repoWith(), h.repoWith()
	h.app.Open(a.Dir)
	h.app.Open(b.Dir)
	h.app.Open(a.Dir)
	h.app.Changed()
	if len(h.app.tabs) != 2 || h.app.active != 0 {
		t.Fatalf("tabs %d active %d", len(h.app.tabs), h.app.active)
	}
	nameA, nameB := filepath.Base(a.Dir), filepath.Base(b.Dir)
	h.until("the repository shown", h.shows("Repository "+nameA))
	if h.tt.HasText("Repository " + nameB) {
		t.Fatal("the repository behind shows in the bar")
	}

	// The picker marks the one shown and the one behind it.
	h.click("Repository " + nameA)
	h.until("both rows", func() bool {
		_, okA := h.tt.AccessByRole(ui.RoleButton, nameA)
		_, okB := h.tt.AccessByRole(ui.RoleButton, nameB)
		return okA && okB
	})
	if !h.describes("Shown in this window")() || !h.describes("Open in a tab")() {
		t.Fatalf("marks: %v", h.tt.AccessAll())
	}
	row, _ := h.tt.AccessByRole(ui.RoleButton, nameB)
	h.tt.ClickAt(pt(row.Bounds.X+row.Bounds.W/2, row.Bounds.Y+row.Bounds.H/2))
	h.tt.Frame()
	if len(h.app.tabs) != 2 || h.app.current().s.Path != library.Clean(b.Dir) {
		t.Fatalf("tabs %d, current %s", len(h.app.tabs), h.app.current().s.Path)
	}

	h.repoMenu(nameA, "Close")
	if len(h.app.tabs) != 1 || h.app.current().s.Path != library.Clean(b.Dir) {
		t.Fatal("close")
	}
	h.app.repoPick.open = false
	h.app.Changed()
	h.tt.Frame()
	h.tt.Key(ui.Cmd, ui.KeyW)
	h.tt.Frame()
	if len(h.app.tabs) != 0 || !h.tt.HasText("Open Repository…") {
		t.Fatalf("Cmd+W: %q", h.tt.Texts())
	}
}

func TestNewRepository(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(t.TempDir(), "fresh")
	t.Cleanup(h.closeAll)
	h.app.PickFolder = func(string) (string, error) { return dir, nil }
	h.app.Changed()
	h.tt.Frame()
	h.click("New Repository…")
	h.until("the new repository", func() bool { return len(h.app.tabs) == 1 && h.tt.HasText("No local changes") })
	if h.tt.HasText("Read-only") {
		t.Fatal("a repository the app made asks to be trusted")
	}
}

func TestDropOpens(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.tt.Frame()
	if !h.tt.DropFiles(pt(600, 400), r.Dir) {
		t.Fatal("drop not taken")
	}
	h.tt.Frame()
	if len(h.app.tabs) != 1 {
		t.Fatal("dropped folder not opened")
	}
}

func TestPaletteAndClone(t *testing.T) {
	h := newHarness(t)
	src := h.repoWith()
	h.tt.Frame()
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyP)
	h.tt.Frame()
	h.tt.Type("clone")
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	h.until("the clone dialog", h.shows("Clone a repository"))
	h.app.clone.url = "file://" + src.Dir
	h.app.clone.dir = filepath.Join(t.TempDir(), "copy")
	h.app.Changed()
	h.tt.Frame()
	h.click("Clone")
	h.until("the clone to open", func() bool { return len(h.app.tabs) == 1 && h.tt.HasText("No local changes") })
	if h.tt.HasText("Read-only") {
		t.Fatal("a repository the app cloned asks to be trusted")
	}
	if _, err := os.Stat(filepath.Join(h.app.clone.dir, "README")); err == nil {
		t.Fatal("dialog state kept")
	}
}

func TestSettings(t *testing.T) {
	h := newHarness(t)
	h.app.SettingsPath = filepath.Join(t.TempDir(), "settings.json")
	h.app.Changed()
	var theme string
	h.app.ApplyTheme = func(s string) { theme = s }
	h.app.Changed()
	chosen := ""
	h.app.Languages = []string{"en"}
	h.app.ChosenLocale = func() string { return chosen }
	h.app.SetLocale = func(tag string) { chosen = tag }
	h.app.Changed()
	var told []settings.Settings
	h.app.SettingsChanged = func(s settings.Settings) { told = append(told, s) }
	h.app.Changed()
	// Tall enough for every setting, which scroll in a shorter window.
	h.tt.Resize(1200, 1400)
	h.tt.Frame()
	h.tt.Key(ui.Cmd, ui.KeyComma)
	h.until("the settings", h.shows("Appearance"))
	// The language follows the system's until one is chosen, and each is
	// named in itself.
	if !h.tt.HasText("Language") || h.app.settingsUI.lang != "System" {
		t.Fatalf("language %q; texts %q", h.app.settingsUI.lang, h.tt.Texts())
	}
	// What the form says is in force from the frame after it says it.
	if h.app.settingsChanged() {
		t.Fatalf("changed as opened: %+v", h.app.settingsUI)
	}
	h.app.settingsUI.theme = 2
	h.app.settingsUI.lang = "English"
	h.app.Changed()
	h.tt.Frame()
	if theme != "dark" || h.app.Settings.Theme != "dark" || chosen != "en" || h.app.settingsChanged() {
		t.Fatalf("not in force: theme %q %q, language %q", theme, h.app.Settings.Theme, chosen)
	}
	// And told the other windows, or one would write back what it had.
	if len(told) == 0 || told[len(told)-1].Theme != "dark" {
		t.Fatalf("the other windows told %+v", told)
	}
	// One changed in another window shows in the form open here, which
	// does not put back what it said.
	other := h.app.Settings
	other.Theme = "light"
	h.app.Changed()
	n := len(told)
	h.app.UseSettings(other)
	h.app.Changed()
	h.tt.Frame()
	if h.app.Settings.Theme != "light" || len(told) != n {
		t.Fatalf("the form put back theme %q, told %+v", h.app.Settings.Theme, told[n:])
	}
	// The editor is chosen, never typed: a program that cannot be one is
	// refused, one that can is kept.
	exe, _ := os.Executable()
	picked := filepath.Join(t.TempDir(), "nope")
	h.app.PickFile = func(string) (string, error) { return picked, nil }
	h.app.Changed()
	// The tools are found in the background; the menu names the one
	// found once they are.
	h.until("the tools", func() bool { return h.app.palette.found })
	auto := "Automatic"
	if name := h.app.palette.auto[tools.Editor]; name != "" {
		auto = "Automatic (" + name + ")"
	}
	h.click("Tools")
	h.click(auto)
	h.click("Other…")
	h.until("refused", func() bool { return h.app.settingsUI.err != "" && h.app.settingsUI.editor == nil })
	picked = exe
	h.click(auto)
	h.click("Other…")
	h.until("chosen", h.shows(filepath.Base(exe)))
	if len(h.app.Settings.Editor) != 1 || h.app.Settings.Editor[0] != exe {
		t.Fatalf("editor %+v", h.app.Settings)
	}
	h.click("Close")
	if h.app.settingsUI.open {
		t.Fatal("Close left the settings open")
	}
	h.app.openSettings()
	h.app.Changed()
	if h.app.settingsUI.lang != "English" {
		t.Fatalf("language shown again as %q", h.app.settingsUI.lang)
	}
	h.app.settingsUI.open = false
	h.app.Changed()
	h.until("the file", func() bool {
		s, err := settings.Load(h.app.SettingsPath)
		return err == nil && s.Theme == "light"
	})
}

func TestManagerAndGroups(t *testing.T) {
	h := newHarness(t)
	a, b := h.repoWith(), h.repoWith()
	h.lib.Opened(a.Dir, time.Unix(1_700_000_000, 0))
	h.lib.Opened(b.Dir, time.Unix(1_700_000_100, 0))
	h.app.LibraryChanged()
	h.tt.Frame()
	h.tt.Key(ui.Cmd|ui.Shift, ui.KeyO)
	h.until("the manager", h.shows("Repositories"))
	h.click("Mark " + filepath.Base(a.Dir) + " as favorite")
	h.until("the favourite", func() bool { return len(h.lib.Favourites()) == 1 })
	// The whole path: the base name alone may be in the temporary
	// directory's random name too.
	h.app.manager.query = b.Dir
	h.app.Changed()
	h.until("the search", func() bool { return len(h.app.manager.repos) == 1 })
	h.click(filepath.Base(b.Dir))
	h.until("the tab", func() bool { return len(h.app.tabs) == 1 && !h.app.manager.open })

	h.app.Open(a.Dir)
	h.app.openManager()
	h.app.manager.groupName = "Work"
	h.app.Changed()
	h.tt.Frame()
	h.click("Save Open Tabs as Group")
	h.until("the group", func() bool { return len(h.lib.Groups()) == 1 && h.tt.HasText("Work (2)") })
	h.app.CloseAll()
	h.app.Changed()
	h.tt.Frame()
	h.app.openManager()
	h.app.Changed()
	h.tt.Frame()
	h.click("Open Work")
	if len(h.app.tabs) != 2 {
		t.Fatalf("group opened %d tabs", len(h.app.tabs))
	}
}

func TestActionsAndLog(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Changed()
	sh := gittest.Shell(t)
	h.app.Settings.Actions = []settings.Action{
		{Name: "Say hello", Command: []string{sh, "-c", "echo hello $1 on $2", "sh", "${prompt:Who}", "${branch}"}},
		{Name: "Count bytes", Command: []string{sh, "-c", `wc -c "$1"`, "sh", "${file}"}, On: "file"},
	}
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	h.app.palette.open = true
	h.app.Changed()
	h.tt.Frame()
	h.tt.Type("say hello")
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEnter)
	h.until("the question", h.shows("Who"))
	h.tt.Type("world")
	h.tt.Key(0, ui.KeyEnter)
	h.until("the output", h.shows("hello world on main"))
	// The answer, which may be a token, is not in the command logged.
	if log := h.app.current().s.Log; len(log) == 0 || strings.Contains(log[len(log)-1].Command, "world") ||
		!strings.Contains(log[len(log)-1].Command, "${prompt:Who}") {
		t.Fatalf("logged %q", log[len(log)-1].Command)
	}

	r.Write("f.txt", "12345")
	h.until("the change", h.shows("Changes (1)"))
	h.click("Changes (1)")
	h.until("the file", h.shows("f.txt"))
	if err := h.tt.RightClick("f.txt"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("Count bytes"); err != nil {
		t.Fatalf("menu %q: %v", h.tt.Menu(), err)
	}
	h.until("the second output", h.shows("5 "))
}

func TestShowPath(t *testing.T) {
	for p, flagged := range map[string]bool{"src/a.go": false, "a\nb": true, ".GIT/config": true, "x/../y": true, "dir/git~1/x": true, "\x1b[31mred": true, `"quoted".txt`: false} {
		shown, why := showPath(p)
		if (why != "") != flagged || (flagged && shown == p) || flaggedShown(shown) != flagged {
			t.Errorf("showPath(%q) = %q, %q", p, shown, why)
		}
	}
}

func TestSnapshotsView(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	r.Write("README", "work in progress")
	h.until("the change", h.shows("Changes (1)"))
	h.app.current().sel = "snapshots"
	h.app.Changed()
	h.until("the empty list", h.shows("No snapshots"))
	h.click("Snapshot Now")
	h.until("the snapshot, named by where it was taken", h.shows("1 changed file"))
	h.until("its files", h.shows("README"))
	h.click("README")
	ss := &h.app.current().snaps
	h.until("the patch of README", func() bool { return ss.pv.d != nil && strings.Contains(ss.pv.d.New.String(), "work in progress") })

	r.Write("README", "an agent broke this")
	h.click("Restore All")
	h.until("the restore", func() bool {
		b, _ := os.ReadFile(filepath.Join(r.Dir, "README"))
		return string(b) == "work in progress"
	})
	h.until("the state it replaced", h.shows("Before restoring"))

	h.tt.Key(ui.Cmd, ui.KeyZ)
	h.until("the undo in the log", func() bool {
		l := h.app.current().s.Log
		return len(l) > 0 && strings.HasPrefix(l[len(l)-1].Name, "Undo") && !l[len(l)-1].Running
	})
}

// A snapshot of a clean work tree holds no file but HEAD's: it says so
// and stops reading, though the list of its files comes back empty.
func TestSnapshotOfACleanWorkTree(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	h.app.current().sel = "snapshots"
	h.app.Changed()
	h.until("the empty list", h.shows("No snapshots"))
	h.click("Snapshot Now")
	h.until("the snapshot", h.shows("no changed files"))
	h.until("its files read", h.shows("Nothing in it differs from the commit it was taken on"))
}

// A snapshot taken by hand has the name typed for it, and is deleted
// once the user confirms.
func TestSnapshotNamedAndDeleted(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	h.app.current().sel = "snapshots"
	h.app.Changed()
	h.until("the empty list", h.shows("No snapshots"))
	h.click("Name")
	h.tt.Type("before the agent")
	h.tt.Frame()
	h.click("Snapshot Now")
	h.until("the named snapshot", func() bool { return hasExact(h, "before the agent") })
	if h.app.current().snaps.name != "" {
		t.Fatal("the name stays for the next snapshot")
	}
	h.click("Delete")
	h.until("the question", h.shows("Delete snapshot “before the agent”?"))
	h.click("Delete")
	h.until("the snapshot gone", h.shows("No snapshots"))
	if refs := strings.TrimSpace(r.Git("for-each-ref", snapshot.Prefix)); refs != "" {
		t.Fatalf("refs left: %s", refs)
	}
}

func TestChangesStageAndDiscard(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Write("a.txt", "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n")
	r.Write("dir/deep.txt", "d\n")
	r.Commit("a")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	r.Write("a.txt", "one\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\ntwelve\n")
	r.Write("new.txt", "x\n")
	h.until("the changes", func() bool { return h.tt.HasText("a.txt") && h.tt.HasText("new.txt") })
	tb := h.app.current()
	index := func() string { return r.Git("show", ":a.txt") }
	read := func(name string) string { b, _ := os.ReadFile(filepath.Join(r.Dir, name)); return string(b) }

	// Stage the untracked file from its menu.
	if err := h.tt.RightClick("new.txt"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("Stage File"); err != nil {
		t.Fatalf("%v: %q", err, h.tt.Menu())
	}
	h.until("new.txt staged", h.shows("Staged (1)"))

	// Stage the first change of a.txt only.
	h.click("a.txt")
	pv := &tb.cv.diff.pv
	h.until("its patch", patchHas(pv, "one", "1"))
	if !pv.whole || len(pv.runs) != 2 {
		t.Fatalf("whole %v, %d changes", pv.whole, len(pv.runs))
	}
	h.app.applyLines(tb, pv.changeLines(0), true, false)
	h.app.Changed()
	h.until("the first change staged", func() bool { return strings.HasPrefix(index(), "one\n") })
	if strings.Contains(index(), "twelve") {
		t.Fatal("the second change was staged too")
	}

	// Select the added line of the second change and discard it, then
	// undo.
	// Whole: a status read before the write, shown after it, builds a
	// viewer of the patch alone, whose lines are numbered otherwise.
	h.until("the patch again", func() bool { return pv.d != nil && pv.whole && len(pv.runs) == 1 })
	pv.d.SetSelectedLines(editor.DiffLineRange{Side: editor.DiffNew, Start: 11, End: 11}, true)
	h.until("the line picked", h.shows("Discard 1 Line…"))
	h.click("Discard 1 Line…")
	h.until("the question", h.shows("Discard 1 changed line?"))
	h.click("Discard")
	// Read while git writes it, as a slow machine may, the file is empty
	// or not there: wait for it written.
	h.until("the line discarded", func() bool { s := read("a.txt"); return s != "" && !strings.Contains(s, "twelve") })
	if !strings.HasPrefix(read("a.txt"), "one\n") {
		t.Fatalf("discard took more than the line: %q", read("a.txt"))
	}
	h.tt.Key(ui.Cmd, ui.KeyZ)
	h.until("the discard undone", func() bool { return strings.Contains(read("a.txt"), "twelve") })

	// Unstage everything from the section header; the tree shows folders.
	h.click("Unstage All")
	h.until("nothing staged", func() bool { return !h.tt.HasText("Staged (") })
	r.Write("dir/deep.txt", "changed\n")
	r.Write("loose/x", "x\n")
	h.click("Tree")
	// Both writes: a status read can come between them.
	h.until("the folders", func() bool { return hasExact(h, "dir") && h.tt.HasText("loose/") })
	if !h.tt.HasText("deep.txt") {
		t.Fatal("a folder does not start open")
	}
	if h.tt.HasText("Folder loose") {
		t.Fatalf("an untracked folder is not one row: %q", h.tt.Texts())
	}
	// Its summed counts, the folder's own row's.
	h.until("the folder's lines", func() bool { return countExact(h, "+1") >= 2 })
	tb.cv.toggleFolder(openKey{secUnstaged, "dir"})
	h.until("the folder closed", func() bool { return !h.tt.HasText("deep.txt") })
	tb.cv.toggleFolder(openKey{secUnstaged, "dir"})
	h.until("the folder open", h.shows("deep.txt"))
	tb.cv.filter = "deep"
	h.app.Changed()
	h.until("the filter", func() bool { return !h.tt.HasText("a.txt") && h.tt.HasText("deep.txt") })
}

func TestChangesBulk(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	r.Write("one.txt", "1")
	r.Write("two.txt", "2")
	r.Write("three.txt", "3")
	h.until("the files", h.shows("three.txt"))
	h.click("one.txt")
	if err := h.clickWith(ui.Cmd, "two.txt"); err != nil {
		t.Fatal(err)
	}
	h.tt.Frame()
	if err := h.tt.RightClick("two.txt"); err != nil {
		t.Fatal(err)
	}
	if err := h.tt.ChooseMenuItem("Stage 2 Files"); err != nil {
		t.Fatalf("%v: %q", err, h.tt.Menu())
	}
	h.until("two staged", h.shows("Staged (2)"))
	if s := r.Git("status", "--porcelain"); !strings.Contains(s, "?? three.txt") {
		t.Fatalf("status\n%s", s)
	}
}

// An amend replaces the commit whose message the editor took, though the
// HEAD shown is still the one before it, as it is after a commit until
// what follows it is read: refused then, an amend right after a commit
// said HEAD had changed.
func TestAmendTakesTheCommitItsMessageIsOf(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	before := strings.TrimSpace(r.Git("rev-parse", "HEAD"))
	r.Write("a.txt", "a\n")
	r.Commit("second")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("Commit to main"))
	tb := h.app.current()
	cs := &tb.commit
	h.until("ready", func() bool { return !cs.busy && cs.setup != nil })
	cs.subject, cs.body = "", ""
	cs.amend = true
	h.app.Changed()
	h.tt.Frame()
	h.until("HEAD's message", func() bool { return cs.subject == "second" })
	cs.subject = "second, amended"
	h.app.Changed()
	// A click on the button before it can commit does nothing.
	h.until("ready to commit", func() bool { return commitReady(tb) })
	// The state as a refresh not yet come leaves it: set last, with no
	// wait after it in which a refresh would put the HEAD right.
	old, err := hex.DecodeString(before)
	if err != nil {
		t.Fatal(err)
	}
	tb.s.State.Head.OID = old
	h.app.Changed()
	h.click("Amend Last Commit")
	h.until("the amend", func() bool {
		return !cs.busy && (cs.err != "" || strings.TrimSpace(r.Git("log", "-1", "--format=%s")) == "second, amended")
	})
	if cs.err != "" {
		t.Fatalf("the amend was refused: %s", cs.err)
	}
	if n := strings.TrimSpace(r.Git("rev-list", "--count", "HEAD")); n != "2" {
		t.Fatalf("%s commits after an amend", n)
	}
}

func TestCommitBox(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	r.Write("lf.txt", "a\nb\n")
	r.Commit("lf")
	r.Write(".tpl", "Subject line\n\n# Explain why\n")
	r.Git("config", "commit.template", ".tpl")
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("Commit to main"))
	tb := h.app.current()
	cs := &tb.commit
	h.until("the template", func() bool { return cs.subject == "Subject line" })
	if !strings.Contains(cs.body, "# Explain why") {
		t.Fatalf("body %q", cs.body)
	}

	// A commit with the template's comment stripped.
	r.Write("lf.txt", "a\nb\nc\n")
	r.Git("add", "lf.txt")
	h.until("staged", h.shows("Staged (1)"))
	cs.subject, cs.body = "Add c", "Because.\n\n# Explain why"
	h.app.Changed()
	h.click("Commit to main")
	h.until("the commit", func() bool { return strings.TrimSpace(r.Git("log", "-1", "--format=%B")) == "Add c\n\nBecause." })
	h.until("the editor cleared", func() bool { return cs.subject == "Subject line" && !cs.busy })

	// CRLF into an LF file asks first.
	r.Write("lf.txt", "a\r\nb\r\nc\r\n")
	r.Git("-c", "core.autocrlf=false", "add", "lf.txt")
	h.until("staged", h.shows("Staged (1)"))
	cs.subject, cs.body = "CRLF", ""
	h.app.Changed()
	h.click("Commit to main")
	h.until("the warning", h.shows("Line endings change in 1 file"))
	if !h.tt.HasText("core.autocrlf: not set") {
		t.Fatalf("settings not named: %q", h.tt.Texts())
	}
	h.click("Commit Anyway")
	h.until("the commit", func() bool { return strings.TrimSpace(r.Git("log", "-1", "--format=%s")) == "CRLF" })

	// Amend loads HEAD's message; recent messages are offered.
	h.until("ready again", func() bool { return !cs.busy && cs.setup != nil })
	cs.subject, cs.body = "", ""
	cs.amend = true
	h.app.Changed()
	h.tt.Frame()
	h.until("HEAD's message", func() bool { return cs.subject == "CRLF" })
	cs.subject = "CRLF line endings"
	h.app.Changed()
	h.click("Amend Last Commit")
	h.until("the amend", func() bool { return strings.TrimSpace(r.Git("log", "-1", "--format=%s")) == "CRLF line endings" })
	if n := strings.TrimSpace(r.Git("rev-list", "--count", "HEAD")); n != "4" {
		t.Fatalf("%s commits after an amend", n)
	}
	h.until("recent loaded", func() bool { return cs.setup != nil && len(cs.setup.Recent) >= 3 })

	// Amend takes HEAD as it is when ticked, though a terminal moved it;
	// unticked, the message it brought gives way to the template again.
	h.until("the amend ended", func() bool { return !cs.busy && !cs.amend && cs.setup != nil })
	r.Git("commit", "-q", "--allow-empty", "-m", "from a terminal")
	cs.amend = false
	h.app.Changed()
	h.tt.Frame()
	cs.subject, cs.body = "", ""
	cs.amend = true
	h.app.Changed()
	h.tt.Frame()
	h.until("the terminal's message", func() bool { return cs.subject == "from a terminal" })
	cs.amend = false
	h.app.Changed()
	h.tt.Frame()
	if cs.subject != "Subject line" {
		t.Fatalf("unticked, the editor keeps %q", cs.subject)
	}

	// With nowhere to push, the commit is made all the same: its message
	// goes, and the box says it was not pushed.
	r.Write("lf.txt", "not pushed\n")
	r.Git("add", "lf.txt")
	h.until("staged", h.shows("Staged (1)"))
	cs.subject, cs.body = "Not pushed", ""
	h.app.Changed()
	// The amend's toast, at the foot of the window, reaches over Commit
	// and Push or not by the fonts of the platform, as with Windows': its
	// time ends first.
	h.tt.Advance(10 * time.Second)
	h.until("the amend's toast gone", func() bool { return !h.tt.HasText("Amended") })
	h.click("Commit and Push")
	h.until("the commit", func() bool { return !cs.busy && cs.err != "" })
	if got := strings.TrimSpace(r.Git("log", "-1", "--format=%s")); got != "Not pushed" || cs.subject != "" ||
		!strings.HasPrefix(cs.err, "Committed, but not pushed") {
		t.Fatalf("HEAD %q, subject %q, error %q", got, cs.subject, cs.err)
	}

	// Commit and push sets the upstream on the one remote.
	remote := gittest.Init(t, "--bare")
	r.Git("remote", "add", "origin", remote.Dir)
	r.Write("lf.txt", "pushed\n")
	r.Git("add", "lf.txt")
	h.until("staged", h.shows("Staged (1)"))
	cs.subject, cs.body = "Pushed", ""
	h.app.Changed()
	h.click("Commit and Push")
	h.until("the push", func() bool {
		out, err := remote.Run(nil, "log", "-1", "--format=%s", "main")
		return err == nil && strings.TrimSpace(out) == "Pushed"
	})
}

// Tabs of folders of one name are told apart in the palette, each going
// to its own.
func TestPaletteTabsOfOneName(t *testing.T) {
	h := newHarness(t)
	src := h.repoWith()
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	t.Cleanup(h.closeAll)
	var dirs []string
	for _, p := range []string{"a", "b"} {
		dir := filepath.Join(tmp, p, "app")
		src.Git("clone", "-q", src.Dir, dir)
		h.trust.Set(filepath.Join(dir, ".git"), true)
		h.app.Open(dir)
		h.app.Changed()
		dirs = append(dirs, dir)
	}
	h.until("both tabs", func() bool { return len(h.app.tabs) == 2 })
	h.app.active = 1
	h.app.palette.open = true
	h.app.Changed()
	h.tt.Frame()
	h.tt.Type("go to a/app")
	h.tt.Frame()
	h.tt.Key(0, ui.KeyEnter)
	h.tt.Frame()
	if got := h.app.current().s.Path; got != library.Clean(dirs[0]) {
		t.Fatalf("went to %s", got)
	}
}

// A notice on the welcome screen is dismissed there, and does not follow
// into the repository opened next.
func TestWelcomeNotice(t *testing.T) {
	h := newHarness(t)
	r := h.repoWith()
	h.app.notice = "could not open it"
	h.app.Changed()
	h.until("the notice", h.shows("could not open it"))
	h.click("Dismiss Message")
	h.until("dismissed", func() bool { return !h.tt.HasText("could not open it") })
	h.app.notice = "could not open it"
	h.app.Changed()
	h.tt.Frame()
	h.trust.Set(r.GitDir(), true)
	h.app.Open(r.Dir)
	h.app.Changed()
	h.until("the repository", h.shows("No local changes"))
	if h.tt.HasText("could not open it") {
		t.Fatal("the welcome's notice followed into the tab")
	}
}

// pt is the point at (x, y), for the Tester's pointer.
func pt(x, y float32) ui.Point { return ui.Point{X: x, Y: y} }

// clickWith clicks what shows s with the modifier keys mods held.
func (h *harness) clickWith(mods ui.Modifiers, s string) error {
	h.tt.HoldModifiers(mods)
	defer h.tt.HoldModifiers(0)
	return h.tt.Click(s)
}
