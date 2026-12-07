package ui

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/run"
	"ramus/internal/session"
	"ramus/locales"
)

// noticeOwner is whom App.notice belongs to. Most of the app raises a
// notice by setting App.notice where the user acted, in the tab shown;
// claimNotice gives it to that tab as the change is told, which keeps it as
// its own, so a notice of one tab never takes another's place. Work that
// ends later says its tab with tell, and Notify says the window.
type noticeOwner struct {
	// seen is the notice a tab was found for; tab is nil for none, the
	// welcome's.
	seen string
	tab  *tab
}

// tabNote is the notice of a tab.
type tabNote struct {
	text string
	// after is the last entry of the tab's log when the notice came: a
	// write logged after it that ends well clears the notice.
	after *session.LogEntry
}

// claimNotice gives a notice set since the last change to the tab shown.
func (a *App) claimNotice() {
	if a.notice == a.noticeBy.seen {
		return
	}
	t := a.current()
	a.noticeBy = noticeOwner{seen: a.notice, tab: t}
	if t != nil && a.notice != "" {
		t.note = tabNote{text: a.notice, after: lastEntry(t)}
	}
}

// tell raises msg as a notice of tab t, which no other tab shows.
func (a *App) tell(t *tab, msg string) {
	a.notice = msg
	a.noticeBy = noticeOwner{seen: msg, tab: t}
	if t != nil {
		t.note = tabNote{text: msg, after: lastEntry(t)}
	}
}

// dropNotice clears the notice no tab took, the welcome's.
func (a *App) dropNotice() {
	a.notice = ""
	a.noticeBy = noticeOwner{}
}

// dropTabNotice clears the notice of tab t.
func (a *App) dropTabNotice(t *tab) {
	if a.noticeBy.tab == t && a.notice == t.note.text {
		a.dropNotice()
	}
	t.note = tabNote{}
}

// dropWindowNote clears one of the window's notices.
func (a *App) dropWindowNote(msg string) {
	a.windowNotes = slices.DeleteFunc(a.windowNotes, func(n string) bool { return n == msg })
	if a.notice == msg && a.noticeBy.tab == nil {
		a.dropNotice()
	}
}

func lastEntry(t *tab) *session.LogEntry {
	if t == nil || len(t.s.Log) == 0 {
		return nil
	}
	return t.s.Log[len(t.s.Log)-1]
}

// tabNotice is the notice tab t shows, "" none. One a write ending well
// has made old since is dropped.
func (a *App) tabNotice(t *tab) string {
	if t.note.text == "" {
		return ""
	}
	log := t.s.Log
	for i := len(log) - 1; i >= 0 && log[i] != t.note.after; i-- {
		if e := log[i]; !e.Running && e.Err == nil && !e.Quiet {
			a.dropTabNotice(t)
			return ""
		}
	}
	return t.note.text
}

// failedWrite is the write or action of tab t that ended last, when it
// failed and the user has not dismissed it: one ending well after it
// clears it, and one the user stopped is no failure to tell of. A write
// the app made on its own is neither: it is tried again quietly.
func failedWrite(t *tab) *session.LogEntry {
	log := t.s.Log
	for i := len(log) - 1; i >= 0; i-- {
		e := log[i]
		switch {
		case e.Running, e.Quiet:
			continue
		case e.Err == nil || errors.Is(e.Err, context.Canceled) || e == t.failSeen || e == t.seq.unread(t):
			return nil
		}
		return e
	}
	return nil
}

// errorBar says what went wrong last in tab t: the window's notices, the
// tab's own and the write that failed, each until dismissed or a write
// ends well, with what can be done about it where the app knows. It is
// not there while all is well.
func (a *App) errorBar(t *tab) {
	// The tab's notice goes once a write ending well made it old.
	a.keep(func() { a.tabNotice(t) })
	notes := live(a, func() []noteOf {
		var out []noteOf
		for _, n := range a.windowNotes {
			out = append(out, noteOf{kind: noteWindow, text: n})
		}
		if n := t.note.text; n != "" {
			out = append(out, noteOf{kind: noteNotice, text: n})
		}
		if failed := failedWrite(t); failed != nil {
			if d := a.diagnose(t, failed); !d.covered {
				fixes := make([]string, len(d.fixes))
				for i, f := range d.fixes {
					fixes[i] = f.label
				}
				out = append(out, noteOf{kind: noteFailed, text: d.text + "\x00" + d.full, failed: failed, fixes: strings.Join(fixes, "\x00")})
			}
		}
		return out
	})
	ui.For(notes, noteKey, func(n noteOf) {
		switch n.kind {
		case noteWindow:
			a.noteRow(noteLine{text: oneLine(n.text), full: n.text, color: s.Palette.Danger, dismiss: func() { a.dropWindowNote(n.text) }})
		case noteNotice:
			a.noteRow(noteLine{text: oneLine(n.text), full: n.text, color: s.Palette.Danger, dismiss: func() { a.dropTabNotice(t) }})
		case noteFailed:
			failed := n.failed
			d := a.diagnose(t, failed)
			a.noteRow(noteLine{text: d.text, full: d.full, color: s.Palette.Danger, fixes: d.fixes,
				log: func() { a.showLogEntry(t, failed) }, dismiss: func() { t.failSeen = failed }})
		}
	})
}

// noteKey keys a message among a bar's rows: by its text, and a failure
// by its write, whose row is made anew as what it says changes.
func noteKey(n noteOf) noteOf {
	if n.kind == noteFailed {
		return noteOf{kind: n.kind, failed: n.failed}
	}
	return noteOf{kind: n.kind, text: n.text}
}

// noteLine is a message in a band: text, one line of it, in color,
// after glyph (the error glyph when nil), with the remedies of fixes, the
// whole message in full, the way to its command in the log, and to
// dismiss it, where there are.
type noteLine struct {
	text, full   string
	color        s.Color
	glyph        *ui.SVG
	fixes        []remedy
	log, dismiss func()
}

// noteRow is a message of the error bar, and of the welcome window: a
// line, with Details showing the whole of a message cut to it.
func (a *App) noteRow(n noteLine) ui.Element {
	return ui.Row().Style(s.Padding(bannerPadY, insetX), s.Gap(spaceL), s.Align(s.Center), s.Background(s.Palette.Surface)).Children(func() {
		// A glyph to see it by, as red alone is missed at a glance.
		g := n.glyph
		if g == nil {
			g = glyphs().error
		}
		ui.Row().Style(s.Gap(spaceS), s.Align(s.Center), s.Shrink(1), s.Grow(1)).Children(func() {
			ui.Icon(g).Style(s.FontSize(iconMedium), s.TextColor(n.color), s.NoShrink(true))
			ui.Text(n.text).Style(s.FontSize(textSmall), s.TextColor(n.color), s.SingleLine(true), s.Shrink(1), s.Grow(1)).Tooltip(n.full)
		})
		for _, f := range n.fixes {
			ui.Button(f.label).OnClick(a.on(f.run))
		}
		if full := strings.TrimSpace(n.full); full != "" && full != strings.TrimSpace(n.text) {
			a.noteDetails(full)
		}
		if n.log != nil {
			ui.Button(locales.RepoShowInLog()).OnClick(a.on(n.log))
		}
		if n.dismiss != nil {
			closeButton(locales.RepoDismiss()).OnClick(a.on(n.dismiss))
		}
	})
}

// noteDetails is the button that shows the whole of message full, to
// read, select and copy, which the line of it in a band cuts short.
func (a *App) noteDetails(full string) {
	b := ui.Button(locales.RepoNoticeDetails())
	b.OnClick(a.on(func() {
		if a.noteShown == full {
			a.noteShown = ""
		} else {
			a.noteShown = full
		}
	}))
	// It shows while the app's state says so, which outlasts the row: a
	// row made anew keeps it open.
	open := ui.NewSignal(a.noteShown == full)
	ui.Watch(a.when(func() bool { return a.noteShown == full }), func(v, _ bool) { open.Set(v) })
	ui.Watch(open.Get, func(v, _ bool) {
		if !v && a.noteShown == full {
			a.noteShown = ""
			a.changed()
		}
	})
	ui.Popover(b, open, func(ui.Element) {
		ui.Column().Style(s.Gap(spaceM), s.Padding(spaceS), s.MaxWidth(dialogMedium)).Children(func() {
			ui.ScrollView().Style(s.MaxHeight(320)).Children(func() {
				ui.Text(full).Style(s.FontSize(textSmall)).Selectable()
			})
			ui.Row().Style(s.Justify(s.End)).Children(func() {
				ui.Button(locales.RepoNoticeCopy()).OnClick(a.on(func() {
					a.clip = full
				}))
			})
		})
	})
}

// showLogEntry shows entry e in the command log of tab t.
func (a *App) showLogEntry(t *tab, e *session.LogEntry) {
	i := slices.Index(t.s.Log, e)
	if i < 0 {
		return
	}
	t.sel, t.gitLog.mode = "log", 0
	t.logChosen = len(t.s.Log) - 1 - i // newest first
}

// failure is why a write failed, as git said it, without the command
// line the log already shows.
func failure(err error) string {
	var re *run.Error
	if errors.As(err, &re) {
		if s := strings.TrimSpace(re.Stderr); s != "" {
			return redact.Shown(s)
		}
		return errText(re.Err)
	}
	return errText(err)
}

// oneLine is the line of a message from git that says most, for a bar
// one line high: its first error, else its first line.
func oneLine(msg string) string {
	lines := strings.Split(msg, "\n")
	// git ends a failed push or fetch with a line that says nothing of
	// why ("failed to push some refs", "Could not read from remote
	// repository"); the cause is in the lines before it.
	for _, l := range lines {
		l = strings.TrimSpace(l)
		for _, m := range causeMarks {
			if strings.Contains(l, m) {
				for _, p := range []string{"remote: ", "fatal: ", "error: ", "! "} {
					l = strings.TrimPrefix(l, p)
				}
				return strings.Join(strings.Fields(l), " ")
			}
		}
	}
	for _, l := range lines {
		for _, p := range []string{"fatal: ", "error: "} {
			if rest, ok := strings.CutPrefix(strings.TrimSpace(l), p); ok {
				return rest
			}
		}
	}
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}

// causeMarks are what a line naming a failure's cause holds: the refs a
// remote rejected, and ssh's and the server's words, which git does not
// translate.
var causeMarks = []string{
	"[rejected]",
	"[remote rejected]",
	"Host key verification failed",
	"REMOTE HOST IDENTIFICATION HAS CHANGED",
	"Permission denied (",
	"Authentication failed",
	"Invalid username or password",
	"hook declined",
}

// toast shows t once the change is told (settle): what went well, briefly, with an
// action such as Undo. Failures stay in the error bar, which waits for
// the user.
func (a *App) toast(t ui.Toast) {
	a.toasts = append(a.toasts, t)
}

// tabToast shows toast, which tells of work in tab t: one from a tab not
// shown names its repository, as the action it offers acts there. Its
// ID is the tab's own, so that it does not take the place of another
// tab's.
func (a *App) tabToast(t *tab, toast ui.Toast) {
	if t != a.current() {
		toast.Description = redact.Control(a.title(t))
	}
	if toast.ID != "" {
		toast.ID += "/" + strconv.Itoa(t.id)
	}
	a.toast(toast)
}
