package ui

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"

	"ramus/internal/forge"
	"ramus/internal/git/diff"
	"ramus/internal/git/redact"
	"ramus/internal/session"
	"ramus/locales"
)

// sidePulls is the sidebar key of the pull requests page.
const sidePulls = "pulls"

// prListMaxAge is how old the list may be before the page, shown again,
// reads it again; nothing reads on a timer.
const prListMaxAge = 2 * time.Minute

// prState is a tab's pull requests page: the open ones, and the one
// under review.
type prState struct {
	listing bool
	// listAt is when the list was read, zero to read it again.
	listAt  time.Time
	repo    forge.Repo
	list    []forge.Listed
	more    bool
	listErr string
	// detailErr is why some of the list came without its details.
	detailErr string
	table     tableState
	chosen    int

	// rv is the pull request under review, nil for the list.
	rv *prReview
}

func newPRState() prState { return prState{chosen: -1} }

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// prReview is one pull request under review: what the host says of it,
// its commits fetched, and the review being written.
type prReview struct {
	n    int
	repo forge.Repo

	loading bool
	read    bool
	// readN numbers the reads asked for (reread): one answering an older
	// ask leaves the review to be read again.
	readN int
	r     forge.Review
	err   string
	// verify holds sending while the review is read again after a write
	// that timed out, which the host may have taken.
	verify bool
	// events is the conversation (prTimeline), made again as the review
	// or its files are read; threadsOn counts the threads on the lines of
	// each file, by path.
	events    []prEvent
	threadsOn map[string]int
	// checks are the checks of the head, in the order listed.
	checks []forge.Check
	// checkKeys name checks in their list, checkKeys[i] checks[i]
	// (setChecks).
	checkKeys []checkKey
	checkList ui.ListState
	// md is how its Markdown shows, kept from frame to frame.
	md *markdown.Options

	// fetchedFor is the head and base branch the commits were fetched
	// for (fetchKey); a review read with others fetches again.
	fetchedFor string
	// mismatched counts the fetches in a row whose head was not the one
	// the review was read at, which reread it.
	mismatched int
	fetching   bool
	// fetchN numbers the fetches: one left behind as the page was left
	// goes on to nothing.
	fetchN   int
	fetchErr string
	// deepened counts the fetches made deeper for a shallow clone that
	// lacked the merge base.
	deepened  int
	rng       session.PullRange
	detail    *session.CommitDetail
	cancelCmp func()

	page  int // 0 files, 1 conversation, 2 checks
	files ui.ListState
	file  int
	// filePath is the file chosen, chosen again in a list read anew.
	filePath string
	listW    float32

	patchFor     string
	patch        session.PatchResult
	pv           patchView
	pager        patchPager
	patchLoading bool
	loadPatch    func()
	// diffW is the viewer's width in the last frame, which the comments
	// under its lines are measured at.
	diffW float32
	// unplaced are the threads on the file shown that its patch has no
	// line for, as of the last frame.
	unplaced []*forge.Thread

	drafts []forge.Draft
	// draftsAt are the commits the drafts' lines are of: a head read
	// since moves lines the drafts do not follow.
	draftsAt forge.Revs
	// dropDraft is the draft to delete, from 1, once no note under the
	// patch's lines is being built.
	dropDraft int
	compose   *prCompose
	replies   map[string]*string
	opened    map[string]bool // resolved threads shown whole
	sending   bool

	conv    ui.ListState
	comment string
	// paneW is the width the page was last laid out in.
	paneW float32
	// bodies are the comments shown, each read once into its parts
	// (commentParts), of the review as last read; folds is whether each
	// fold of theirs is open, by the entry it is in (prEvent.id) and by
	// where it is in the entry.
	bodies readComments
	folds  map[string]map[string]*bool
	// notes are the comments under the lines of the Files tab.
	notes noteTexts
	// staleList lists the drafts on an older head in the submit dialog,
	// unplacedList the threads the patch shown has no line for.
	staleList, unplacedList ui.ListState
	submit                  prSubmit
}

// prCompose is a comment being written on lines of a file.
type prCompose struct {
	path, oldPath string
	side          forge.Side
	start, line   int
	across        int // see forge.Draft
	body          string
	// oid is the commit compared, whose lines these are, and at the
	// commits the comment goes on.
	oid string
	at  forge.Revs
}

func (cp *prCompose) draft(body string) forge.Draft {
	return forge.Draft{Path: cp.path, OldPath: cp.oldPath, Side: cp.side, Line: cp.line, StartLine: cp.start, Across: cp.across, Body: body}
}

// prSubmit is the dialog that submits the review.
type prSubmit struct {
	open    bool
	verdict int
	body    string
	err     string
}

// errForge says a failure of the host's tool in the app's words where it
// has them.
func errForge(err error) string {
	switch {
	case errors.Is(err, forge.ErrNoCLI):
		return locales.PullsNoCLI()
	case errors.Is(err, forge.ErrNoReview):
		return locales.PrsNoReview()
	case errors.Is(err, forge.ErrHeadMoved):
		return locales.PrsHeadMoved()
	case errors.Is(err, forge.ErrUnknownHost):
		return locales.PrsUnknownHost()
	case errors.Is(err, forge.ErrNotFound):
		return locales.PrsNotFound()
	case errors.Is(err, forge.ErrTimeout):
		return locales.PrsTimeout()
	case errors.Is(err, forge.ErrTooLarge):
		return locales.PrsTooLarge()
	case errors.Is(err, session.ErrReadOnly):
		return locales.PrsReadOnly()
	}
	var login *forge.LoginError
	if errors.As(err, &login) {
		return locales.PrsNotLoggedIn(login.Program, login.Host)
	}
	var rej *forge.RejectedError
	if errors.As(err, &rej) {
		return locales.PrsRejected(redact.Control(rej.Msg))
	}
	return errText(err)
}

// hasPulls reports whether the tab offers its pull requests.
func (a *App) hasPulls(t *tab) bool {
	if !a.Settings.PullRequests || a.Runner == nil && a.forgeFind == nil {
		return false
	}
	_, ok := t.s.ReviewRepo()
	return ok
}

// kindName is how a message selects on a host's kind.
func kindName(k forge.Kind) string {
	if k == forge.GitLab {
		return "gitlab"
	}
	return "github"
}

func (a *App) pullsView(t *tab) {
	c := ui.Current()
	if !a.hasPulls(t) {
		// Turned off in the settings, or its remote gone: the page goes as
		// its sidebar item does, and leaving it stops its reads.
		t.sel = "changes"
		// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
		c.AnimationFrame()
		return
	}
	if rv := t.pr.rv; rv != nil {
		a.prReviewView(t, rv)
		return
	}
	a.prListView(t)
}

func (a *App) loadPRList(t *tab) {
	ps := &t.pr
	if !a.Settings.PullRequests || ps.listing || !ps.listAt.IsZero() && a.Now().Sub(ps.listAt) < prListMaxAge {
		return
	}
	ps.listing = true
	t.s.OpenPulls(a.findForge(), func(res session.OpenPullsResult) {
		// Also of the last list, when the details of some could not be
		// read: what was shown of them is better than nothing.
		if res.Repo == ps.repo {
			keepDetails(res.List, ps.list)
		}
		ps.listing, ps.listAt = res.Partial, a.Now()
		ps.repo, ps.list, ps.more, ps.listErr, ps.detailErr = res.Repo, res.List, res.More, "", ""
		if res.Err != nil {
			ps.listErr = errForge(res.Err)
		}
		if res.DetailErr != nil {
			ps.detailErr = errForge(res.DetailErr)
		}
		// The commits fetched of those no longer open go, so the refs
		// that keep them stay as many as the pull requests open.
		if keep, ok := a.keptPulls(t, res); ok {
			t.s.ForgetPulls(keep)
		}
	})
}

// keptPulls are the pull requests whose fetched commits tab t keeps
// after the open list res: those open, the one t reviews, and those the
// window's other tabs review of the same repository, as worktrees of
// one repository, whose refs are shared, do; one closed since their list
// was read would otherwise have its commits deleted under its review.
// ok is false when res does not tell which are no longer open: a read
// that failed, is still under way, or lists only the first page.
func (a *App) keptPulls(t *tab, res session.OpenPullsResult) (keep []int, ok bool) {
	if res.Err != nil || res.Partial || res.More {
		return nil, false
	}
	keep = make([]int, 0, len(res.List)+1)
	for _, l := range res.List {
		keep = append(keep, l.Number)
	}
	for _, o := range a.tabs {
		if rv := o.pr.rv; rv != nil && (o == t || rv.repo == res.Repo) {
			keep = append(keep, rv.n)
		}
	}
	return keep, true
}

// keepDetails gives the pull requests of list whose details are not
// read yet what was shown of them, so that a list read again does not
// go blank where it is about to say the same.
func keepDetails(list, was []forge.Listed) {
	if len(was) == 0 {
		return
	}
	by := make(map[int]*forge.Listed, len(was))
	for i := range was {
		if was[i].Detailed {
			by[was[i].Number] = &was[i]
		}
	}
	for i := range list {
		l := &list[i]
		if o := by[l.Number]; o != nil && !l.Detailed {
			l.Decision, l.Checks, l.Added, l.Deleted, l.Detailed = o.Decision, o.Checks, o.Added, o.Deleted, true
		}
	}
}

func (a *App) prListView(t *tab) {
	ps := &t.pr
	a.loadPRList(t)

	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(bannerPadY, insetX), style.Gap(spaceL), style.Align(style.Center)).Children(func() {
			ui.Text(locales.PrsSection(kindName(ps.repo.Kind))).Style(style.FontWeight(style.Bold))
			ui.Text(ps.repo.Path).Style(style.TextColor(style.Palette.TextMuted), style.Grow(1), style.SingleLine(true))
			// TODO(mygo 1.0): this handler changes ps.listAt, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.MenuRefresh()).Disabled(ps.listing).OnClick(func() {
				ps.listAt = time.Time{}
			})
		})
		list := ps.list
		switch {
		case ps.listErr != "":
			errorMessage(ps.listErr)
			return
		case list == nil && ps.listing:
			loading("")
			return
		case len(list) == 0:
			emptyState(locales.PrsNone(kindName(ps.repo.Kind)))
			return
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ps.more {
			ui.Text(locales.PrsMore(kindName(ps.repo.Kind), len(list))).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Padding(0, insetX, spaceS, insetX))
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if ps.detailErr != "" {
			ui.Text(ps.detailErr).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger), style.Padding(0, insetX, spaceS, insetX)).Selectable()
		}
		ps.table.Selected = &ps.chosen
		// Newer ones come in at the top: the list stays where it is
		// scrolled rather than with the row it showed first.
		ps.table.Key, ps.table.KeepOffset = func(i int) any { return list[i].Number }, true
		ps.table.Label = func(i int) string {
			return locales.PrsRow(list[i].Ref(ps.repo.Kind), redact.Control(list[i].Title), redact.Control(list[i].Author))
		}
		var act func()
		ps.table.CellMenu = func(m *ui.Menu, i, _ int) {
			if m.Item(locales.PrsOpenInBrowser()).Chosen() {
				url := list[i].URL
				act = func() { a.openURL = url }
			}
		}
		cols := []ui.TableColumn{
			{Title: "#", ID: "number", Width: 64, MinWidth: 40},
			{Title: locales.ColumnTitle(), ID: "title", MinWidth: 120},
			{Title: locales.ColumnAuthor(), ID: "author", Width: 120, MinWidth: 60},
			{Title: locales.ColumnBranch(), ID: "branch", Width: 160, MinWidth: 60},
			{Title: locales.ColumnReview(), ID: "review", Width: 150, MinWidth: 60},
			{Title: locales.ColumnLines(), ID: "lines", Width: 100, MinWidth: 60},
			{Title: locales.ColumnUpdated(), ID: "updated", Width: 100, MinWidth: 60},
		}
		now := a.Now()
		a.savedTable("pulls", &ps.table, cols, len(list), func(i, col int) {
			p := list[i]
			k := ps.table.ink(i)
			switch col {
			case 0:
				mutedCell(k, p.Ref(ps.repo.Kind))
			case 1:
				ui.Row().Style(style.Gap(spaceS), style.Align(style.Center)).Children(func() {
					ui.Text(redact.Control(p.Title)).Style(style.SingleLine(true))
					if p.Draft {
						mutedCell(k, locales.PullsDraft())
					}
				})
			case 2:
				mutedCell(k, redact.Control(p.Author))
			case 3:
				// A branch name may hold what reads as another's.
				mutedCell(k, redact.Control(p.Branch))
			case 4:
				// TODO(mygo 1.0): .TextColor(decisionColor(k, p.Decision)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(prStatus(p.Decision, p.Checks)).Style(style.FontSize(textSmall), style.TextColor(decisionColor(k, p.Decision)), style.SingleLine(true))
			case 5:
				inkLineCounts(k, p.Added, p.Deleted)
			case 6:
				mutedCell(k, ago(now, p.Updated))
			}
		}).Label(locales.PrsList(kindName(ps.repo.Kind))).Style(style.Grow(1))
		if act != nil {
			act()
		}
		if ps.chosen >= 0 && ps.chosen < len(list) {
			a.openReview(t, ps.repo, list[ps.chosen].Number)
			ps.chosen = -1
		}
	})
}

// prStatus says what the reviews and checks of a pull request add up to.
func prStatus(d forge.ReviewState, ch forge.Checks) string {
	var parts []string
	if s := decisionText(d); s != "" {
		parts = append(parts, s)
	}
	switch ch {
	case forge.ChecksPending:
		parts = append(parts, locales.PullsChecksRunning())
	case forge.ChecksPassing:
		parts = append(parts, locales.PullsChecksPassed())
	case forge.ChecksFailing:
		parts = append(parts, locales.PullsChecksFailed())
	}
	return strings.Join(parts, ", ")
}

func decisionText(d forge.ReviewState) string {
	switch d {
	case forge.ReviewApproved:
		return locales.PrsDecision("approved")
	case forge.ReviewChangesRequested:
		return locales.PrsDecision("changes")
	case forge.ReviewRequired:
		return locales.PrsDecision("required")
	}
	return ""
}

func decisionColor(k ink, d forge.ReviewState) style.Color {
	switch d {
	case forge.ReviewApproved:
		return k.Success
	case forge.ReviewChangesRequested:
		return k.Danger
	}
	return k.Muted
}

// openReview shows pull request n of repo for review.
func (a *App) openReview(t *tab, repo forge.Repo, n int) {
	t.pr.rv = &prReview{n: n, repo: repo, file: -1, listW: 300, replies: map[string]*string{}, opened: map[string]bool{}}
}

// leaveReview goes back to the list, once the user agrees to drop the
// comments not sent.
func (a *App) leaveReview(t *tab, rv *prReview) {
	n := rv.unsent()
	if n == 0 {
		a.closeReview(t)
		return
	}
	a.confirm = confirmState{open: true, title: locales.PrsDropDraftsTitle(n),
		message: locales.PrsDropDraftsMessage(),
		button:  locales.PrsDropDrafts(),
		run: func() {
			if t.pr.rv == rv {
				a.closeReview(t)
			}
		}}
}

// unsent counts the comments written in the review and not sent: its
// drafts, the comment on lines being written, the conversation's and
// the replies.
func (rv *prReview) unsent() int {
	n := len(rv.drafts)
	if cp := rv.compose; cp != nil && strings.TrimSpace(cp.body) != "" {
		n++
	}
	if strings.TrimSpace(rv.comment) != "" {
		n++
	}
	for _, r := range rv.replies {
		if r != nil && strings.TrimSpace(*r) != "" {
			n++
		}
	}
	return n
}

// unsentPR counts the comments not sent in the tab's pull request review.
func (t *tab) unsentPR() int {
	if t.pr.rv == nil {
		return 0
	}
	return t.pr.rv.unsent()
}

// closeReview goes back to the list, dropping what was being read.
func (a *App) closeReview(t *tab) {
	if rv := t.pr.rv; rv != nil && rv.cancelCmp != nil {
		rv.cancelCmp()
	}
	t.pr.rv = nil
	t.pr.listAt = time.Time{}
}

// loadPRReview reads the pull request, and its commits when they are not
// the ones fetched.
func (a *App) loadPRReview(t *tab, rv *prReview) {
	if !a.Settings.PullRequests || rv.read || rv.loading {
		return
	}
	rv.loading = true
	n := rv.readN
	t.s.PullReview(a.findForge(), rv.repo, rv.n, func(r forge.Review, err error) {
		if t.pr.rv != rv {
			return
		}
		// Asked again while this read ran, as after a write: read again.
		rv.loading, rv.read, rv.err = false, rv.readN == n, ""
		if err != nil {
			// A write that timed out stays unknown: Refresh reads again.
			rv.err = errForge(err)
			return
		}
		if rv.read {
			rv.verify = false
		}
		if r.Warning != "" {
			rv.err = locales.PrsReadInPart(redact.Control(r.Warning))
		}
		rv.r, rv.events = r, nil
		rv.setChecks(sortChecks(r.CheckList))
		// The folds stay as they are: read again, a comment opened is
		// still being read. The comments read stay read.
		rv.bodies.keep(&r)
		rv.notes.keep(&r)
		rv.threadsOn = map[string]int{}
		for _, th := range r.Threads {
			if !th.Outdated && th.Line > 0 {
				rv.threadsOn[th.Path]++
			}
		}
		if fetchKey(r) != rv.fetchedFor {
			a.fetchReview(t, rv)
		}
	})
}

// fetchReview fetches the pull request's commits and reads what they
// change.
// fetchKey is what the commits fetched for r depend on: its head, the
// base branch it is diffed against, and where that branch is, which
// moves the merge base as a pull request below it is merged.
func fetchKey(r forge.Review) string { return r.HeadOID + "\x00" + r.BaseOID + "\x00" + r.Base }

// prDeepen is how much deeper each fetch again goes, in a shallow clone
// lacking the merge base.
var prDeepen = [...]int{0, 200, 2000}

func (a *App) fetchReview(t *tab, rv *prReview) {
	if !a.Settings.PullRequests {
		return
	}
	rv.fetching, rv.fetchErr, rv.fetchedFor = true, "", fetchKey(rv.r)
	rv.fetchN++
	n := rv.fetchN
	// A fetch that failed is tried again when the review is read again.
	failed := func(err error) { rv.fetching, rv.fetchErr, rv.fetchedFor = false, errForge(err), "" }
	j, err := t.s.FetchPull(rv.repo, rv.n, rv.r.Base, prDeepen[rv.deepened])
	if err != nil {
		failed(err)
		return
	}
	update := a.Update
	a.goWork(t, func() {
		<-j.Done()
		_, err := j.Result()
		update(func() {
			if t.pr.rv != rv || rv.fetchN != n {
				return
			}
			if err != nil {
				failed(err)
				return
			}
			t.s.LoadPullRange(rv.n, func(pr session.PullRange, err error) {
				if t.pr.rv != rv || rv.fetchN != n {
					return
				}
				var none *session.NoMergeBaseError
				switch {
				case errors.As(err, &none) && none.Shallow && rv.deepened < len(prDeepen)-1:
					rv.deepened++
					a.fetchReview(t, rv)
					return
				case errors.As(err, &none) && none.Shallow:
					failed(errors.New(locales.PrsShallow(kindName(rv.repo.Kind))))
					return
				case errors.As(err, &none):
					failed(errors.New(locales.PrsNoMergeBase(kindName(rv.repo.Kind), redact.Control(rv.r.Base))))
					return
				case err != nil:
					failed(err)
					return
				}
				// The host moved the head between the review read and the
				// fetch: its threads are of the head read, so it is read
				// again, a few times at most, as the host's ref and its
				// API may disagree for a while.
				if fmt.Sprintf("%x", pr.Head) != rv.r.HeadOID && rv.mismatched < 2 {
					rv.mismatched++
					rv.fetching, rv.fetchedFor = false, ""
					rv.reread()
					return
				}
				rv.mismatched = 0
				rv.rng = pr
				a.compareReview(t, rv)
			})
		})
	})
}

func (a *App) compareReview(t *tab, rv *prReview) {
	if rv.cancelCmp != nil {
		rv.cancelCmp()
	}
	rv.fetching = true
	rv.cancelCmp = t.s.Compare(rv.rng.MergeBase, rv.rng.Head, func(d session.CommitDetail) {
		if t.pr.rv != rv {
			return
		}
		// The list comes first, then again with its lines counted: the
		// patch shown stays.
		listed := rv.detail == nil || rv.detail.Files != d.Files
		rv.fetching, rv.detail = false, &d
		if d.Done {
			rv.cancelCmp = nil
		}
		if d.Err != nil {
			// Compared again as the review is read again.
			rv.fetchErr, rv.fetchedFor = errText(d.Err), ""
		}
		if listed {
			rv.patchFor, rv.events = "", nil
			// The file chosen stays chosen where the list puts it.
			rv.file = -1
			if f := d.Files; f != nil && rv.filePath != "" {
				for i := range f.Len() {
					if string(f.Path(i)) == rv.filePath {
						rv.file = i
						break
					}
				}
			}
		}
	})
}

// reread reads the pull request again after a write to it.
func (rv *prReview) reread() { rv.read, rv.readN = false, rv.readN+1 }

// busy reports a write to the host on its way, or one that timed out
// whose outcome is not read yet: nothing more is sent meanwhile.
func (rv *prReview) busy() bool { return rv.sending || rv.verify }

// timeline is the conversation, made once per review and files read.
func (rv *prReview) timeline() []prEvent {
	if rv.events == nil {
		var files *diff.Raw
		if rv.detail != nil {
			files = rv.detail.Files
		}
		rv.events = prTimeline(&rv.r, files)
		// What is open in an entry that is gone goes with it.
		maps.DeleteFunc(rv.folds, func(id string, _ map[string]*bool) bool {
			return !slices.ContainsFunc(rv.events, func(e prEvent) bool { return e.id == id })
		})
	}
	return rv.events
}

// onHead reports whether the patch shown is of the head the review was
// read at, which its threads' lines are of.
func (rv *prReview) onHead() bool {
	return rv.detail != nil && len(rv.rng.Head) > 0 && string(rv.detail.OID) == string(rv.rng.Head) &&
		fmt.Sprintf("%x", rv.rng.Head) == rv.r.HeadOID
}

func (a *App) prReviewView(t *tab, rv *prReview) {
	c := ui.Current()
	if i := rv.dropDraft - 1; i >= 0 {
		if i < len(rv.drafts) {
			rv.drafts = slices.Delete(rv.drafts, i, i+1)
		}
		rv.dropDraft = 0
	}
	a.loadPRReview(t, rv)
	th := c.Theme()
	r := &rv.r
	// A wide pane has the labels and the people beside the tabs, or
	// beside the conversation, rather than on a row of their own.
	wide := rv.paneW >= convAsideMin
	page := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(bannerPadY, insetX, 0, insetX), style.Gap(spaceM), style.Align(style.Center)).Children(func() {
			// Esc leaves a comment being written to its text area.
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): c.Shortcut is gone: use ui.Shortcut(mods, key, func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ui.Button(locales.PrsBackToList(kindName(rv.repo.Kind))).Clicked() || rv.compose == nil && c.Shortcut(0, ui.KeyEscape) {
				a.leaveReview(t, rv)
			}
			title := locales.PrsTitle(r.Ref(rv.repo.Kind), redact.Control(r.Title))
			ui.Text(title).Style(style.FontWeight(style.Bold), style.SingleLine(true), style.Grow(1)).Selectable()
			ui.Button(locales.MenuRefresh()).Disabled(rv.loading).OnClick(func() {
				rv.reread()
			})
			// TODO(mygo 1.0): this handler changes a.openURL, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.PrsOpenInBrowser()).Disabled(r.URL == "").OnClick(func() {
				a.openURL = r.URL
			})
			// TODO(mygo 1.0): this handler changes rv.submit, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.PrimaryButton(locales.PrsSubmitReview(len(rv.drafts))).Disabled(rv.r.HeadOID == "").OnClick(func() {
				rv.submit = prSubmit{open: true}
			})
		})
		if t.pr.rv != rv {
			return
		}
		// Read again, the pull request stays shown as it was.
		have := rv.r.Number != 0
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case rv.err != "" && !have:
			errorMessage(rv.err)
			return
		case !have:
			loading(locales.PrsReading(kindName(rv.repo.Kind)))
			return
		case rv.err != "":
			ui.Text(rv.err).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger), style.Padding(0, insetX)).Selectable()
		}
		ui.Row().Style(style.Padding(spaceXS, insetX), style.Gap(spaceM)).Children(func() {
			ui.Text(locales.PrsMeta(redact.Control(r.Author), redact.Control(r.Branch), redact.Control(r.Base))).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if r.Draft {
				ui.Text(locales.PullsDraft()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if s := prStatus(r.Decision, r.Checks); s != "" {
				// TODO(mygo 1.0): .TextColor(decisionColor(plainInk(th), r.Decision)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(s).Style(style.FontSize(textSmall), style.TextColor(decisionColor(plainInk(th), r.Decision)), style.SingleLine(true))
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if s, col := mergeText(th, r); s != "" {
				// TODO(mygo 1.0): .TextColor(col) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(s).Style(style.FontSize(textSmall), style.TextColor(col), style.SingleLine(true))
			}
			lineCounts(r.Added, r.Deleted)
		})
		if !wide {
			prPeople(r, false)
		}
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if r.More {
			ui.Text(locales.PrsMoreOnHost(kindName(rv.repo.Kind))).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Warning), style.Padding(0, insetX))
		}
		nFiles := 0
		if rv.detail != nil && rv.detail.Files != nil {
			nFiles = rv.detail.Files.Len()
		}
		ui.Row().Style(style.Padding(spaceS, insetX), style.Gap(spaceL), style.Align(style.Center)).Children(func() {
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep rv.page in a *ui.Signal and pass it
			ui.Segmented(&rv.page, locales.PrsFiles(nFiles), locales.PrsConversation(len(rv.timeline())), locales.PrsChecks(len(rv.checks))).Style(style.NoShrink(true))
			if wide && !(rv.page == 1 && rv.asideW() > 0) {
				prPeople(r, true)
			}
		})
		switch rv.page {
		case 1:
			a.prConversation(t, rv)
		case 2:
			a.prChecks(rv)
		default:
			a.prFiles(t, rv)
		}
	})
	// The pane's width is known once it is laid out: a frame more lays
	// the page out for it.
	if w := page.LayoutBounds().W; w != rv.paneW {
		rv.paneW = w
		// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
		c.AnimationFrame()
	}
	a.prSubmitView(t, rv)
}

// prFiles lists the files the pull request changes, beside the patch of
// the one chosen with the review's threads under its lines.
func (a *App) prFiles(t *tab, rv *prReview) {
	switch {
	case rv.fetchErr != "":
		errorMessage(rv.fetchErr)
		return
	case rv.detail == nil || rv.detail.Files == nil:
		loading(locales.PrsFetching(kindName(rv.repo.Kind)))
		return
	}
	f := rv.detail.Files
	if f.Len() == 0 {
		emptyState(locales.CommitNoFiles())
		return
	}
	var drafts map[string]int
	if !rv.draftsStale() {
		drafts = map[string]int{}
		for _, d := range rv.drafts {
			drafts[d.Path]++
		}
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if lim := rv.detail.Renames; lim.Skipped {
		ui.Text(locales.PrsRenamesSkipped(lim.Needed)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Padding(0, insetX, spaceS, insetX))
	}
	// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep rv.listW in a *ui.Signal and pass it
	// TODO(mygo 1.0): SplitReset is a split's .Reset in 1.0, called before Style
	ui.Split(&rv.listW, func() {
		rv.files.Selected = &rv.file
		rv.files.Label = func(i int) string {
			return fileLabel(fileStatusWord(f.Status(i)), commitFileName(f, i), lineAt(rv.detail.Lines, i))
		}
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		// TODO(mygo 1.0): .Rows is not in 1.0: see docs/ui/migration.md
		ui.List(&rv.files, f.Len()).Rows(func(r ui.ListRow) {
			i, k := r.Index, rowInk(r)
			ui.Row().Style(style.Padding(rowPadY, insetX), style.Gap(spaceM), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
				// TODO(mygo 1.0): .TextColor(fileStatusColor(k, f.Status(i))) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(string(f.Status(i))).Style(style.Font("monospace"), style.FontSize(textSmall), style.Width(statusLetterSmallW), style.TextColor(fileStatusColor(k, f.Status(i))))
				fileIcon(string(f.Path(i)), k)
				shown, _ := showPath(commitFileName(f, i))
				pathLabel(shown).Style(style.Grow(1))
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if n := rv.threadsOn[string(f.Path(i))] + drafts[string(f.Path(i))]; n > 0 {
					// TODO(mygo 1.0): .TextColor(k.Accent) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(fmt.Sprint(n)).Style(style.FontSize(textSmall), style.TextColor(k.Accent)).Tooltip(locales.PrsCommentCount(n))
				}
				inkFileLines(k, lineAt(rv.detail.Lines, i))
			})
		}).Label(locales.CommitFilesLabel()).Style(style.Width(style.Fill), style.Height(style.Fill))
	}, func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			if cp := rv.compose; cp != nil && cp.oid != string(rv.detail.OID) {
				a.staleCompose(t, rv)
			}
			a.prPatch(t, rv)
		})
	}).SplitReset(300).Style(style.Width(style.Fill), style.Height(style.Fill))
}

// staleCompose is the comment being written on lines of a head the
// review no longer shows: kept with its text, and sent to those lines.
func (a *App) staleCompose(t *tab, rv *prReview) {
	c := ui.Current()
	ui.Column().Style(style.Width(style.Fill), style.Padding(spaceXS, insetX)).Children(func() {
		// TODO(mygo 1.0): .Radius(c.Theme().Radius) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(style.Fill), style.Gap(spaceS), style.Padding(spaceM), style.Background(style.Palette.Surface), style.Radius(c.Theme().Radius)).Children(func() {
			ui.Text(locales.PrsStaleCompose()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Warning))
			a.composeNote(t, rv)
		})
	})
}

func (a *App) prPatch(t *tab, rv *prReview) {
	c := ui.Current()
	d := rv.detail
	f := d.Files
	if rv.file < 0 || rv.file >= f.Len() {
		rv.filePath = ""
		emptyPane()
		return
	}
	path := string(f.Path(rv.file))
	rv.filePath = path
	paths := []string{path}
	if st := f.Status(rv.file); st == 'R' || st == 'C' {
		paths = []string{string(f.OldPath(rv.file)), path}
	}
	// GitHub places comments on lines of a diff with all white space
	// kept; a patch leaving some out would number them otherwise.
	key := fmt.Sprintf("%x\x00%s\x00%s", d.OID, paths[0], path)
	if rv.patchFor != key {
		if cp := rv.compose; cp != nil && cp.oid != string(d.OID) && strings.TrimSpace(cp.body) == "" {
			// Its lines are of the head shown before; one with text in it
			// stays, sent to those (staleCompose).
			rv.compose = nil
		}
		rv.patchFor, rv.patch, rv.pager, rv.unplaced = key, session.PatchResult{}, patchPager{}, nil
		_, oldID := f.Old(rv.file)
		_, newID := f.New(rv.file)
		detail := *d
		var load func()
		load = func() {
			rv.patchLoading = true
			sides := session.Sides{Old: oldID, New: newID, Max: rv.pager.sides()}
			t.s.HostPatch(detail, paths, rv.pager.max(), sides, func(res session.PatchResult) {
				if rv.patchFor != key {
					return
				}
				rv.patch = res
				a.setPatch(&rv.pv, res)
				if rv.pager.more(res) {
					load()
					return
				}
				rv.patchLoading = false
			})
		}
		rv.loadPatch = load
		load()
	}
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(barPadY, insetX), style.MinHeight(barHeight), style.Gap(spaceM), style.Align(style.Center)).Children(func() {
			shown, _ := showPath(commitFileName(f, rv.file))
			pathLabel(shown).Style(style.FontWeight(style.Bold), style.Grow(1))
			fileLines(lineAt(d.Lines, rv.file))
			// TODO(mygo 1.0): this handler changes rv.file, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			closeButton(locales.CommitClosePatch(shown)).OnClick(func() {
				rv.file = -1
			})
		})
		a.diffBar(false, nil)
		a.pagerNotice(&rv.pager, rv.patch, rv.patchLoading, "", rv.loadPatch)
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case rv.onHead():
			if len(rv.unplaced) > 0 && !rv.patchLoading {
				a.unplacedThreads(rv)
			}
		case rv.fetching:
			ui.Text(locales.PrsUpdating()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Padding(0, insetX, spaceS, insetX))
		default:
			ui.Text(locales.PrsHeadDiffers(kindName(rv.repo.Kind))).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Warning), style.Padding(0, insetX, spaceS, insetX))
		}
		el := a.patchBodyWith(t, &rv.pv, rv.patch, nil, func(dv *editor.DiffState) { a.decorateReview(t, rv, paths[0], path, dv) })
		if w := el.Bounds().W; w > 0 && w != rv.diffW {
			rv.diffW = w
			// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
			c.AnimationFrame() // the comments, measured anew
		}
	})
}

// prNote is what shows under a line of the patch: a thread, a draft or
// the comment being written.
type prNote struct {
	thread  *forge.Thread
	draft   int // index in drafts, -1 for none
	compose bool
}

func editorSide(s forge.Side) editor.DiffSide {
	if s == forge.Left {
		return editor.DiffOld
	}
	return editor.DiffNew
}

func forgeSide(s editor.DiffSide) forge.Side {
	if s == editor.DiffOld {
		return forge.Left
	}
	return forge.Right
}

// decorateReview puts the review's threads, its drafts and the comment
// being written under their lines of path's patch, and the gutter's +
// to start a comment.
func (a *App) decorateReview(t *tab, rv *prReview, oldPath, path string, d *editor.DiffState) {
	c := ui.Current()
	pv := &rv.pv
	notes := map[any]prNote{}
	add := func(side editor.DiffSide, line int, key any, n prNote, h float32) {
		if v := pv.viewLine(side, line); v >= 0 {
			d.Annotations = append(d.Annotations, editor.DiffAnnotation{Side: side, Line: v, Height: h, Key: key})
			notes[key] = n
		}
	}
	w := rv.noteWidth(d)
	onHead := rv.onHead()
	var unplaced []*forge.Thread
	for i := range rv.r.Threads {
		th := &rv.r.Threads[i]
		if !onHead || th.Path != path || th.Outdated || th.Line <= 0 {
			continue
		}
		if pv.viewLine(editorSide(th.Side), th.Line) < 0 {
			unplaced = append(unplaced, th)
			continue
		}
		add(editorSide(th.Side), th.Line, "t:"+th.ID, prNote{thread: th, draft: -1}, rv.threadHeight(th, w))
	}
	if len(unplaced) != len(rv.unplaced) {
		// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
		c.AnimationFrame() // shown above the patch
	}
	rv.unplaced = unplaced
	stale := rv.draftsStale()
	for i, dr := range rv.drafts {
		if dr.Path != path || stale {
			continue
		}
		add(editorSide(dr.Side), dr.Line, fmt.Sprintf("d:%d", i), prNote{draft: i}, rv.draftHeight(dr.Body, w))
	}
	if cp := rv.compose; cp != nil && cp.path == path && rv.detail != nil && cp.oid == string(rv.detail.OID) {
		add(editorSide(cp.side), cp.line, "compose", prNote{draft: -1, compose: true}, composeHeight)
	}
	d.LineSelection = true
	d.OnGutterButton = func(r editor.DiffLineRange) {
		start, line := pv.fileLine(r.Side, r.Start), pv.fileLine(r.Side, r.End)
		if !rv.onHead() {
			// Its lines would be of a head the host no longer shows.
			a.tell(t, locales.PrsUpdating())
			return
		}
		if line == 0 || !pv.inHunk(r.Side, line) || start > 0 && !pv.inHunk(r.Side, start) {
			a.tell(t, locales.PrsNotInDiff(kindName(rv.repo.Kind)))
			return
		}
		if start == line {
			start = 0
		}
		if cp := rv.compose; cp != nil && strings.TrimSpace(cp.body) != "" {
			// One comment written at a time: its text is not dropped.
			a.tell(t, locales.PrsFinishComment())
			return
		}
		rv.compose = &prCompose{path: path, oldPath: oldPath, side: forgeSide(r.Side), start: start, line: line, across: pv.across(r.Side, line),
			oid: string(rv.detail.OID), at: rv.revs()}
	}
	d.RenderAnnotation = func(an editor.DiffAnnotation) {
		c := ui.Current()
		n, ok := notes[an.Key]
		if !ok {
			return
		}
		// TODO(mygo 1.0): .Height(an.Height) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Height(an.Height), style.Width(style.Fill), style.Padding(spaceXS, spaceM)).Children(func() {
			// TODO(mygo 1.0): .Radius(c.Theme().Radius) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Radius(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			box := ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Gap(spaceS), style.Padding(spaceM), style.Background(style.Palette.Surface), style.Radius(c.Theme().Radius), style.Overflow(style.Clip))
			box.Children(func() {
				switch {
				case n.compose:
					a.composeNote(t, rv)
				case n.draft >= 0:
					a.draftNote(rv, n.draft)
				case n.thread != nil:
					a.threadNote(t, rv, n.thread)
				}
			})
		})
	}
}

// Heights of what shows under a line.
const (
	composeHeight  = 190
	noteHeaderH    = 18
	noteMaxHeight  = 480
	noteBodySize   = 13
	noteFrame      = 2*spaceXS + 2*spaceM
	resolvedHeight = 32 + noteFrame
)

// noteWidth is the width the text under a line wraps at.
func (rv *prReview) noteWidth(d *editor.DiffState) float32 {
	w := rv.diffW
	if w <= 0 {
		w = 600
	}
	if d.Layout == editor.DiffSplit {
		w /= 2
	}
	// The gutter's numbers, the frame and the scroll bar.
	return max(120, w-80-2*spaceM-2*spaceM)
}

// noteBudget bounds the comment texts the Files tab keeps ready, counted
// as the text and what is shown of it.
const noteBudget = 16 << 20

// noteTexts are the comments the Files tab shows, by their text as the
// host holds it, each made ready to show once and measured once per
// width: every frame builds the notes of the file shown, and would
// otherwise read and lay out the whole of each.
type noteTexts struct {
	m     map[string]*noteText
	bytes int
}

// noteText is a comment as shown, and its height at width w in font.
type noteText struct {
	shown string
	font  string
	w, h  float32
}

// text is body ready to show.
func (nt *noteTexts) text(body string) *noteText {
	if n := nt.m[body]; n != nil {
		return n
	}
	shown := shownBody(body)
	if nt.m == nil || nt.bytes+len(body)+len(shown) > noteBudget {
		nt.m, nt.bytes = map[string]*noteText{}, 0
	}
	n := &noteText{shown: shown, w: -1}
	nt.m[body] = n
	nt.bytes += len(body) + len(shown)
	return n
}

// keep drops the comments r no longer has, and the drafts' text.
func (nt *noteTexts) keep(r *forge.Review) {
	if len(nt.m) == 0 {
		return
	}
	has := map[string]bool{}
	for _, th := range r.Threads {
		for _, c := range th.Comments {
			has[c.Body] = true
		}
	}
	for body, n := range nt.m {
		if !has[body] {
			delete(nt.m, body)
			nt.bytes -= len(body) + len(n.shown)
		}
	}
}

// height is the height of the comment's text at width w.
func (n *noteText) height(w float32) float32 {
	c := ui.Current()
	if font := c.Theme().Font; n.w != w || n.font != font {
		// TODO(mygo 1.0): c.MeasureText is gone: lay the text out with ui.ShapeText, or its spans with ui.ShapeRichText, and read its Width and Height
		_, h := c.MeasureText(w, ui.Span{Text: n.shown, Style: style.FontSize(noteBodySize)})
		n.font, n.w, n.h = font, w, max(h, noteHeaderH)
	}
	return n.h
}

func (rv *prReview) threadHeight(th *forge.Thread, w float32) float32 {
	if th.Resolved && !rv.opened[th.ID] {
		return resolvedHeight
	}
	h := float32(noteFrame)
	for _, cm := range th.Comments {
		h += noteHeaderH + spaceXS + rv.notes.text(cm.Body).height(w) + spaceS
	}
	h += controlHeight + spaceS
	return min(h+spaceS, noteMaxHeight)
}

func (rv *prReview) draftHeight(body string, w float32) float32 {
	return min(noteFrame+noteHeaderH+spaceXS+rv.notes.text(body).height(w)+spaceS+controlHeight+spaceS, noteMaxHeight)
}

// htmlComment is what GitHub's pages hide of a text: the comments of a
// pull request template.
var htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)

// shownBody is a comment's text as shown: without what its page hides,
// control characters and the white space around it.
func shownBody(s string) string {
	return strings.TrimSpace(redact.Control(htmlComment.ReplaceAllString(strings.ReplaceAll(s, "\r\n", "\n"), "")))
}

func commentHead(author string, at time.Time, now time.Time) {
	ui.Row().Style(style.Gap(spaceM)).Children(func() {
		ui.Text(redact.Control(author)).Style(style.FontWeight(style.Bold), style.FontSize(textSmall))
		ui.Text(ago(now, at)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
	})
}

func (a *App) threadNote(t *tab, rv *prReview, th *forge.Thread) {
	now := a.Now()
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if th.Resolved && !rv.opened[th.ID] {
		ui.Row().Style(style.Gap(spaceM), style.Align(style.Center)).Children(func() {
			ui.Text(locales.PrsResolvedThread(len(th.Comments))).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Grow(1))
			// TODO(mygo 1.0): this handler changes rv.opened[th.ID], which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.PrsShow()).OnClick(func() {
				rv.opened[th.ID] = true
			})
		})
		return
	}
	ui.ScrollView().Style(style.Grow(1), style.Width(style.Fill)).Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Gap(spaceS)).Children(func() {
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, cm := range th.Comments {
				ui.Column().Key(cm.ID).Style(style.Width(style.Fill), style.Gap(spaceXS)).Children(func() {
					commentHead(cm.Author, cm.At, now)
					ui.Text(rv.notes.text(cm.Body).shown).Style(style.FontSize(noteBodySize)).Selectable()
				})
			}
		})
	})
	reply := rv.replies[th.ID]
	if reply == nil {
		reply = new(string)
		rv.replies[th.ID] = reply
	}
	ui.Row().Style(style.Gap(spaceM), style.Align(style.Center)).Children(func() {
		in := ui.TextInput(reply).Placeholder(locales.PrsReplyPlaceholder()).Label(locales.PrsReplyPlaceholder()).Style(style.Grow(1)).Disabled(!th.CanReply || rv.busy())
		body := strings.TrimSpace(*reply)
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if (ui.Button(locales.PrsReply()).Disabled(!th.CanReply || body == "" || rv.busy()).Clicked() || in.Submitted() && body != "") && len(th.Comments) > 0 {
			thr := *th
			a.prSend(t, rv, func(ctx context.Context, cl *forge.CLI) error { return cl.Reply(ctx, rv.repo, rv.n, thr, body) }, func() { *reply = "" })
		}
		// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		switch {
		case th.Resolved && th.CanUnresolve:
			ui.Button(locales.PrsUnresolve()).Disabled(rv.busy()).OnClick(func() {
				thr := *th
				a.prSend(t, rv, func(ctx context.Context, cl *forge.CLI) error { return cl.Resolve(ctx, rv.repo, rv.n, thr, false) }, nil)
			})
		case !th.Resolved && th.CanResolve:
			ui.Button(locales.PrsResolve()).Disabled(rv.busy()).OnClick(func() {
				thr := *th
				a.prSend(t, rv, func(ctx context.Context, cl *forge.CLI) error { return cl.Resolve(ctx, rv.repo, rv.n, thr, true) }, nil)
			})
		}
		// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if th.Resolved && ui.Button(locales.PrsHide()).Clicked() {
			delete(rv.opened, th.ID)
		}
	})
}

func (a *App) draftNote(rv *prReview, i int) {
	dr := rv.drafts[i]
	ui.Text(locales.PrsPending()).Style(style.FontWeight(style.Bold), style.FontSize(textSmall), style.TextColor(style.Palette.Warning))
	ui.Text(rv.notes.text(dr.Body).shown).Style(style.FontSize(noteBodySize), style.Grow(1)).Selectable()
	ui.Row().Children(func() {
		ui.Spacer()
		// TODO(mygo 1.0): this handler changes rv.dropDraft, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Button(locales.CommonDelete()).Disabled(rv.sending).OnClick(func() {
			rv.dropDraft = i + 1
		})
	})
}

func (a *App) composeNote(t *tab, rv *prReview) {
	cp := rv.compose
	label := locales.PrsCommentLine(cp.line)
	if cp.start > 0 {
		label = locales.PrsCommentLines(cp.start, cp.line)
	}
	ui.Text(label).Style(style.FontWeight(style.Bold), style.FontSize(textSmall))
	// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep cp.body in a *ui.Signal and pass it
	ui.TextArea(&cp.body).Placeholder(locales.PrsCommentPlaceholder()).Lines(3, 5).Label(label).Style(style.Width(style.Fill)).AutoFocus()
	// Drafts go with one review, on one head.
	apart := len(rv.drafts) > 0 && rv.draftsAt.Head != cp.at.Head
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if apart {
		ui.Text(locales.PrsDraftsStale(len(rv.drafts))).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
	}
	body := strings.TrimSpace(cp.body)
	ui.Row().Style(style.Gap(spaceM)).Children(func() {
		ui.Spacer()
		// TODO(mygo 1.0): this handler changes rv.compose, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Button(locales.CommonCancel()).OnClick(func() {
			rv.compose = nil
		})
		ui.Button(locales.PrsCommentNow()).Disabled(body == "" || rv.busy()).OnClick(func() {
			dr, at := cp.draft(body), cp.at
			a.prSend(t, rv, func(ctx context.Context, cl *forge.CLI) error {
				return cl.CommentNow(ctx, rv.repo, rv.n, at, dr)
			}, func() {
				if rv.compose == cp {
					rv.compose = nil
				}
			})
		})
		// A review being sent takes the drafts it was given away when it
		// is through.
		// TODO(mygo 1.0): this handler changes rv.draftsAt, rv.drafts, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.PrimaryButton(locales.PrsAddToReview()).Disabled(body == "" || rv.busy() || apart).OnClick(func() {
			if len(rv.drafts) == 0 {
				rv.draftsAt = cp.at
			}
			rv.drafts = append(rv.drafts, cp.draft(body))
			rv.compose = nil
		})
	})
}

// draftsStale reports drafts written on a head the review no longer
// shows: their lines are of it, so they are not shown on these, and go
// with a review of that head only.
func (rv *prReview) draftsStale() bool {
	return len(rv.drafts) > 0 && rv.draftsAt.Head != rv.revs().Head
}

// revs are the commits comments are placed on: the head the patch shown
// is of, and what the host diffs it against.
func (rv *prReview) revs() forge.Revs {
	at := forge.Revs{Base: rv.r.BaseOID, Start: rv.r.StartOID, Head: rv.r.HeadOID}
	if len(rv.rng.Head) > 0 {
		at.Head = fmt.Sprintf("%x", rv.rng.Head)
	}
	return at
}

// prSend runs a write to the host, then reads the pull request again;
// ok runs once it succeeded.
func (a *App) prSend(t *tab, rv *prReview, fn func(ctx context.Context, c *forge.CLI) error, ok func()) {
	if !a.Settings.PullRequests {
		return
	}
	rv.sending = true
	t.s.ForgeDo(a.findForge(), rv.repo, fn, func(err error) {
		rv.sending = false
		if errors.Is(err, forge.ErrTimeout) {
			a.tell(t, locales.PrsMaybeSent(kindName(rv.repo.Kind)))
			rv.maybeSent(t)
			return
		}
		if err != nil {
			a.tell(t, errForge(err))
			return
		}
		if ok != nil {
			ok()
		}
		if t.pr.rv == rv {
			rv.reread()
		}
	})
}

// maybeSent holds sending until the review is read again, after a write
// that timed out and may have reached the host: sent again, it would
// show twice.
func (rv *prReview) maybeSent(t *tab) {
	if t.pr.rv == rv {
		rv.verify = true
		rv.reread()
	}
}

// prEvent is one entry of a pull request's conversation.
type prEvent struct {
	// id tells an entry with words from the others, as long as the host
	// has it: what is open in it stays open when the pull request is
	// read again, whatever came or went before it.
	id     string
	author string
	at     time.Time
	body   string
	// what says what the entry is: opened, commented, a verdict, or a
	// thread's place.
	what   string
	state  forge.ReviewState
	thread *forge.Thread
	// event is what happened, for an entry that is no one's words.
	event *forge.Event
}

// prTimeline is the conversation: the description, the comments, the
// reviews with something to say, the threads whose lines are gone from
// the patch, or on files not among files (once read), and what happened
// to the pull request between them, oldest first.
func prTimeline(r *forge.Review, files *diff.Raw) []prEvent {
	if r.Number == 0 {
		return nil
	}
	// A review has no id of its own here: who submitted it and when
	// tells it from the others.
	id := func(kind, id, author string, at time.Time) string {
		if id == "" {
			id = author + "@" + at.UTC().Format(time.RFC3339Nano)
		}
		return kind + ":" + id
	}
	ev := []prEvent{{id: "description", author: r.Author, at: r.Created, body: r.Body, what: locales.PrsOpened()}}
	for _, c := range r.Comments {
		ev = append(ev, prEvent{id: id("comment", c.ID, c.Author, c.At), author: c.Author, at: c.At, body: c.Body, what: locales.PrsCommented()})
	}
	for _, s := range r.Reviews {
		if s.State == forge.ReviewCommented && strings.TrimSpace(s.Body) == "" || s.State == forge.ReviewPending {
			continue
		}
		ev = append(ev, prEvent{id: id("review", "", s.Author, s.At), author: s.Author, at: s.At, body: s.Body, what: reviewedText(s.State), state: s.State})
	}
	var listed map[string]bool
	if files != nil {
		listed = make(map[string]bool, files.Len())
		for i := range files.Len() {
			listed[string(files.Path(i))] = true
		}
	}
	for i := range r.Threads {
		th := &r.Threads[i]
		if len(th.Comments) == 0 {
			continue
		}
		// Shown as the files list shows it: one that could read as
		// another's is quoted.
		path, _ := showPath(th.Path)
		what := locales.PrsOutdatedOn(path, th.OriginalLine)
		switch {
		case th.File && th.Outdated:
			what = locales.PrsCommentOnFile("yes", path)
		case th.File:
			what = locales.PrsCommentOnFile("no", path)
		case !th.Outdated && th.Line > 0:
			if listed == nil || listed[th.Path] {
				continue
			}
			what = locales.PrsCommentOn(path, th.Line)
		}
		ev = append(ev, prEvent{id: id("thread", th.ID, th.Comments[0].Author, th.Comments[0].At), author: th.Comments[0].Author, at: th.Comments[0].At, thread: th, what: what})
	}
	for i := range r.Events {
		e := &r.Events[i]
		// The author of a commit with no account is a name out of the
		// commit, which may hold anything.
		ev = append(ev, prEvent{author: redact.Control(e.Actor), at: e.At, what: eventText(e), event: e})
	}
	slices.SortStableFunc(ev[1:], func(x, y prEvent) int {
		// One the host gives no time, as a GitLab approval, stands as of
		// now: last, not first.
		if xz, yz := x.at.IsZero(), y.at.IsZero(); xz != yz {
			if xz {
				return 1
			}
			return -1
		}
		return x.at.Compare(y.at)
	})
	for i := range ev {
		ev[i].author = redact.Control(ev[i].author)
	}
	return ev
}

func reviewedText(s forge.ReviewState) string {
	switch s {
	case forge.ReviewApproved:
		return locales.PrsReviewed("approved")
	case forge.ReviewChangesRequested:
		return locales.PrsReviewed("changes")
	case forge.ReviewDismissed:
		return locales.PrsReviewed("dismissed")
	}
	return locales.PrsReviewed("other")
}

func (a *App) prSubmitView(t *tab, rv *prReview) {
	d := &rv.submit
	if !d.open {
		return
	}

	own := rv.r.Viewer != "" && strings.EqualFold(rv.r.Viewer, rv.r.Author)
	a.modal(&d.open, func() {
		dialogBox().Style(style.Width(dialogMedium)).Children(func() {
			ui.Text(locales.PrsSubmitTitle(rv.r.Ref(rv.repo.Kind))).Style(style.FontWeight(style.Bold))
			// TODO(mygo 1.0): ui.TextArea takes a signal in 1.0, not a pointer: keep d.body in a *ui.Signal and pass it
			ui.TextArea(&d.body).Placeholder(locales.PrsSummary()).Lines(3, 8).Label(locales.PrsSummary()).Style(style.Width(style.Fill)).AutoFocus()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if own {
				// The host takes no verdict from a pull request's author.
				d.verdict = 0
			} else {
				// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep d.verdict in a *ui.Signal and pass it
				ui.Segmented(&d.verdict, locales.PrsVerdictComment(), locales.PrsVerdictApprove(), locales.PrsVerdictRequestChanges())
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if n := len(rv.drafts); n > 0 {
				ui.Text(locales.PrsPendingCount(n)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
				if rv.draftsStale() {
					// Not shown under the lines of the head shown: listed
					// here, each with its Delete.
					ui.Text(locales.PrsDraftsStaleSent()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
					a.staleDrafts(rv)
					// TODO(mygo 1.0): this handler changes rv.drafts, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
					ui.Button(locales.PrsDiscardDrafts(n)).Disabled(rv.busy()).OnClick(func() {
						rv.drafts = nil
					})
				}
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.err != "" {
				ui.Text(d.err).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger)).Selectable()
			}
			body := strings.TrimSpace(d.body)
			empty := body == "" && len(rv.drafts) == 0 && d.verdict != 1
			ui.Row().Style(style.Gap(spaceM)).Children(func() {
				ui.Spacer()
				// TODO(mygo 1.0): this handler changes d.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.CommonCancel()).OnClick(func() {
					d.open = false
				})
				// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.PrimaryButton(locales.PullsSubmit()).Disabled(empty || rv.busy()).Clicked() && a.Settings.PullRequests {
					drafts, at, v := slices.Clone(rv.drafts), rv.revs(), forge.Verdict(d.verdict)
					if len(drafts) > 0 {
						at = rv.draftsAt
					}
					rv.sending, d.err = true, ""
					t.s.ForgeDo(a.findForge(), rv.repo, func(ctx context.Context, cl *forge.CLI) error {
						return cl.SubmitReview(ctx, rv.repo, rv.n, at, v, body, drafts)
					}, func(err error) {
						rv.sending = false
						var sent *forge.SentError
						if errors.As(err, &sent) {
							// What was sent is not sent again: what may be
							// left to do is approve.
							rv.drafts = nil
							if strings.TrimSpace(d.body) == body {
								// Not what was typed since it was sent.
								d.body = ""
							}
							d.err = locales.PrsSentAnswerLost(kindName(rv.repo.Kind), errForge(sent.Err))
							if sent.NotApproved {
								d.err = locales.PrsSentNotApproved(errForge(sent.Err))
							}
							if t.pr.rv == rv {
								rv.reread()
							}
							return
						}
						var left *forge.LeftError
						if errors.As(err, &left) {
							d.err = locales.PrsDraftsLeft(left.Left, errForge(left.Err))
							return
						}
						if errors.Is(err, forge.ErrTimeout) {
							d.err = locales.PrsMaybeSent(kindName(rv.repo.Kind))
							rv.maybeSent(t)
							return
						}
						if err != nil {
							d.err = errForge(err)
							return
						}
						d.open, rv.drafts = false, nil
						if t.pr.rv == rv {
							rv.reread()
						}
					})
				}
			})
		})
	})
}

// staleDrafts lists the drafts written on a head the review no longer
// shows, with their text and a Delete each.
func (a *App) staleDrafts(rv *prReview) {
	drop := -1
	// TODO(mygo 1.0): .Height(min(float32(len(rv.drafts))*(controlHeight+spaceXS), 200)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	ui.Column().Style(style.Width(style.Fill), style.Height(min(float32(len(rv.drafts))*(controlHeight+spaceXS), 200))).Children(func() {
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		ui.List(&rv.staleList, len(rv.drafts), func(i int) {
			dr := rv.drafts[i]
			ui.Row().Style(style.Width(style.Fill), style.Gap(spaceM), style.Align(style.Center), style.Padding(space2XS, 0)).Children(func() {
				shown, _ := showPath(dr.Path)
				ui.Textf("%s:%d", shown, dr.Line).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				ui.Text(rv.notes.text(dr.Body).shown).Style(style.FontSize(textSmall), style.SingleLine(true), style.Grow(1))
				// TODO(mygo 1.0): this handler changes drop, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.CommonDelete()).Disabled(rv.busy()).OnClick(func() {
					drop = i
				})
			})
		}).Label(locales.PrsPendingCount(len(rv.drafts))).Style(style.Width(style.Fill), style.Height(style.Fill))
	})
	if drop >= 0 && drop < len(rv.drafts) {
		rv.drafts = slices.Delete(rv.drafts, drop, drop+1)
	}
}

// unplacedThreads lists the threads on the file shown that its patch has
// no line for, as in one too large to show whole.
func (a *App) unplacedThreads(rv *prReview) {
	now := a.Now()
	ui.Column().Style(style.Width(style.Fill), style.Padding(0, insetX, spaceS, insetX), style.Gap(spaceXS)).Children(func() {
		ui.Text(locales.PrsUnplaced(len(rv.unplaced))).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
		// TODO(mygo 1.0): .Height(min(float32(len(rv.unplaced))*72, 220)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
		ui.Column().Style(style.Width(style.Fill), style.Height(min(float32(len(rv.unplaced))*72, 220))).Children(func() {
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			ui.List(&rv.unplacedList, len(rv.unplaced), func(i int) {
				t := rv.unplaced[i]
				ui.Column().Style(style.Width(style.Fill), style.Padding(spaceXS, 0), style.Gap(space2XS)).Children(func() {
					ui.Text(locales.PrsCommentLine(t.Line)).Style(style.FontWeight(style.Bold), style.FontSize(textSmall))
					// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					for _, cm := range t.Comments {
						ui.Column().Key(cm.ID).Style(style.Padding(0, 0, 0, spaceL), style.Gap(space2XS)).Children(func() {
							commentHead(cm.Author, cm.At, now)
							ui.Text(rv.notes.text(cm.Body).shown).Style(style.FontSize(noteBodySize)).Selectable()
						})
					}
				})
			}).Label(locales.PrsUnplaced(len(rv.unplaced))).Style(style.Width(style.Fill), style.Height(style.Fill))
		})
	})
}

// pullsSection is the sidebar's name of the pull requests page, as the
// repository's host names them.
func (a *App) pullsSection(t *tab) string {
	r, _ := t.s.ReviewRepo()
	return locales.PrsSection(kindName(r.Kind))
}
