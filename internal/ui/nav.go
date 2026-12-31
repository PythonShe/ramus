package ui

import (
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/locales"
)

// A tab's pages go through a router, which keeps them for Back and
// Forward: the toolbar's buttons, Cmd+[ and Cmd+] (Alt+Left and
// Alt+Right elsewhere) and a mouse's side buttons. The tab's own state
// stays what chooses the page; as it changes the router hears of a page
// the tab went to, and the tab of one the router went back or forward
// to.

// tabNav is a tab's history of pages.
type tabNav struct {
	router *ui.Router
	// at is the location the router and the tab last agreed on.
	at string
	// jump is set when a commit was gone to, rather than moved to in the
	// list: it is a page of its own, which Back returns from.
	jump bool
	// pages numbers the router's pages (entryKey), the last given.
	pages int
}

// entryKey is the query parameter numbering the page of a router entry:
// the router keeps the pages of the entries near the one shown, and two
// of them can be at one location, as Changes, History, then Changes
// again; the page shown is the one whose number the entry shown has
// (repoview.go). An entry pushed at the path of the one shown shares its
// page, as the router does (Router.Push): it keeps the number.
const entryKey = "p"

// withEntry is loc numbered n.
func withEntry(loc string, n int) string {
	u, err := url.Parse(loc)
	if err != nil {
		return loc
	}
	q := u.Query()
	q.Set(entryKey, strconv.Itoa(n))
	u.RawQuery = q.Encode()
	return u.String()
}

// withoutEntry is loc without its entry's number: the page the tab shows.
func withoutEntry(loc string) string {
	u, err := url.Parse(loc)
	if err != nil {
		return loc
	}
	q := u.Query()
	if !q.Has(entryKey) {
		return loc
	}
	q.Del(entryKey)
	u.RawQuery = q.Encode()
	return u.String()
}

// location is the page tab t shows: its sidebar item, the commit chosen
// in the history, the file shown.
func (t *tab) location() string {
	q := url.Values{}
	switch t.sel {
	case "history":
		if id := t.hist.chosenID; id != nil {
			q.Set("commit", hex.EncodeToString(id))
		}
	case "file":
		q.Set("path", t.file.path)
		if t.file.blame != 0 {
			q.Set("blame", "1")
		}
	}
	loc := "/" + url.PathEscape(t.sel)
	if len(q) > 0 {
		loc += "?" + q.Encode()
	}
	return loc
}

// syncNav brings tab t and its router to the same page: the one the router
// went back or forward to, else the one the tab went to. A section or a
// commit gone to is a new page; a commit moved to in the list takes the
// place of the one before.
func (a *App) syncNav(t *tab) {
	n := &t.nav
	jump := n.jump
	n.jump = false
	if n.router == nil {
		t.makeRouter()
		return
	}
	r := n.router
	if loc := r.Location(); loc != n.at {
		a.goTo(t, withoutEntry(loc))
	} else if loc := t.location(); loc != withoutEntry(n.at) {
		page := ui.Untrack(func() int { return entryOf(r) })
		switch {
		case pagePath(loc) != pagePath(n.at):
			n.pages++
			r.Push(withEntry(loc, n.pages))
		case jump:
			r.Push(withEntry(loc, page))
		default:
			// The same page, moved on.
			r.Replace(withEntry(loc, page))
		}
	}
	n.at = r.Location()
}

// entryOf is the number of the page router r shows.
func entryOf(r *ui.Router) int {
	n, _ := strconv.Atoi(r.Query(entryKey))
	return n
}

// makeRouter gives tab t its router, at the page it shows, unless it
// has one: as the bar is made, for Back and Forward to be there from the
// start, as the content beside them must not move once shown.
func (t *tab) makeRouter() *ui.Router {
	n := &t.nav
	if n.router == nil {
		n.router = ui.NewRouter(withEntry(t.location(), n.pages))
		// Pages come at once: a section built twice as one fades into
		// the other would load twice.
		n.router.Transition = ui.PageNone
		n.at = ui.Untrack(n.router.Location)
	}
	return n.router
}

func pagePath(loc string) string { p, _, _ := strings.Cut(loc, "?"); return p }

// goTo shows the page at loc in tab t.
func (a *App) goTo(t *tab, loc string) {
	u, err := url.Parse(loc)
	if err != nil {
		return
	}
	q := u.Query()
	sel := strings.TrimPrefix(u.Path, "/")
	switch sel {
	case "history":
		if id, err := hex.DecodeString(q.Get("commit")); err == nil && len(id) > 0 {
			a.showCommit(t, id)
		}
	case "file":
		a.showFile(t, q.Get("path"), q.Get("blame") != "")
	}
	t.sel = sel
}

// pageTitle names the page tab t shows, as Back and Forward list it.
func (a *App) pageTitle(t *tab) string {
	switch {
	case t.sel == sideChanges:
		return locales.RepoSectionChanges()
	case t.sel == sideCompare:
		return locales.RepoSectionComparison()
	case t.sel == "file":
		return redact.Control(t.file.path)
	case t.sel == "history" && t.hist.chosenID != nil:
		if d := t.hist.detail.d; d != nil && string(d.OID) == string(t.hist.chosenID) {
			subject, _ := messageParts(d)
			// Back and Forward list it: a bidi override in it could
			// make it read as another commit's.
			return redact.Control(string(subject))
		}
		return hex.EncodeToString(t.hist.chosenID)[:10]
	case t.sel == "history":
		return locales.RepoSectionHistory()
	case strings.HasPrefix(t.sel, "refs/"):
		return redact.Control(shortRef(t.sel))
	}
	return partName(t.sel)
}

func shortRef(name string) string {
	for _, p := range []string{"refs/heads/", "refs/tags/", "refs/remotes/"} {
		if s, ok := strings.CutPrefix(name, p); ok {
			return s
		}
	}
	return name
}

// navBar holds what goes through the pages of tab t: the sidebar's
// toggle, Back and Forward.
func (a *App) navBar(t *tab) {
	// In a toolbar the buttons have no face until hovered.
	ui.Toolbar(func() {
		label := a.text(func() string {
			if a.Settings.NoSidebar {
				return locales.HidingShowSidebar()
			}
			return locales.HidingHideSidebar()
		})
		b := ui.Button("").Label(label).Tooltip(label)
		b.Children(func() { ui.Icon(glyphs().sidebar).Style(s.FontSize(iconLarge)) })
		b.OnClick(a.on(func() {
			a.setSidebar(a.Settings.NoSidebar)
		}))
		// Made with the bar, not as the repository opens: made later, they
		// would push the bar's other buttons along under the pointer, and
		// the toolbar takes the face off only the buttons made with it.
		r := t.makeRouter()
		// mygo names both in English only.
		ui.BackButton(r).Label(locales.NavBack).Tooltip(locales.NavBack)
		ui.ForwardButton(r).Label(locales.NavForward).Tooltip(locales.NavForward)
	}).Label(locales.NavToolbar())
}
