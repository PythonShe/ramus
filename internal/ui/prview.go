package ui

import (
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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

// prReview is one pull request under review: what the host says of it,
// its commits fetched, and the review being written.
type prReview struct {
	// checksShown is what the list of checks last showed.
	checksShown shownRows
	n           int
	repo        forge.Repo

	loading bool
	read    bool
	// readN numbers the reads asked for (reread): one answering an older
	// ask leaves the review to be read again.
	readN int
	r     forge.Review
	err   string
	// got counts the reads that came, for what shows of the review to be
	// made again.
	got int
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
	// md is how its Markdown shows, made once.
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

	page int // 0 files, 1 conversation, 2 checks
	file int
	// filePath is the file chosen, chosen again in a list read anew.
	filePath string
	listW    float32

	patchFor     string
	patch        session.PatchResult
	pv           patchView
	pager        patchPager
	patchLoading bool
	loadPatch    func()
	// diffW is the viewer's width as last laid out, which the comments
	// under its lines are measured at until they show; noteW is the width
	// they last showed at under the lines of each side, old then new,
	// which they are measured at since: the user moves the line between
	// the sides of a split view.
	diffW float32
	noteW [2]float32
	// unplaced are the threads on the file shown that its patch has no
	// line for, and notesAt what is under each of its lines, by the key
	// of the viewer's room there, as of the last time they were placed.
	unplaced []*forge.Thread
	notesAt  map[any]prNote

	drafts []forge.Draft
	// draftsAt are the commits the drafts' lines are of: a head read
	// since moves lines the drafts do not follow.
	draftsAt forge.Revs
	compose  *prCompose
	replies  map[string]*string
	opened   map[string]bool // resolved threads shown whole
	sending  bool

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
	notes  noteTexts
	submit prSubmit
	// summary is the text the dialog that submits the review opens with:
	// what was in it as the session ended.
	summary string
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
	has := a.when(func() bool { return a.hasPulls(t) })
	ui.Watch(has, func(on, _ bool) {
		if !on {
			// Turned off in the settings, or its remote gone: the page goes as
			// its sidebar item does, and leaving it stops its reads.
			c.Post(a.on(func() {
				if t.sel == sidePulls && !a.hasPulls(t) {
					t.sel = "changes"
				}
			}))
		}
	})
	ui.Show(has, func() {
		ui.DynamicOn(live(a, func() *prReview { return t.pr.rv }), func(rv *prReview) {
			if rv != nil {
				a.prReviewView(t, rv)
				return
			}
			a.prListView(t)
		})
	})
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
	a.keep(func() {
		a.loadPRList(t)
		if ps.chosen >= 0 && ps.chosen < len(ps.list) {
			a.openReview(t, ps.repo, ps.list[ps.chosen].Number)
			ps.chosen = -1
		}
	})
	kind := func() string { return kindName(ps.repo.Kind) }
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Padding(bannerPadY, insetX), s.Gap(spaceL), s.Align(s.Center)).Children(func() {
			ui.Text(a.text(func() string { return locales.PrsSection(kind()) })).Style(s.FontWeight(s.Bold))
			ui.Text(a.text(func() string { return ps.repo.Path })).Style(s.TextColor(s.Palette.TextMuted), s.Grow(1), s.SingleLine(true))
			ui.Button(locales.MenuRefresh()).Disabled(a.when(func() bool { return ps.listing })).OnClick(a.on(func() {
				ps.listAt = time.Time{}
			}))
		})
		ui.DynamicOn(live(a, func() int {
			switch {
			case ps.listErr != "":
				return 0
			case ps.list == nil && ps.listing:
				return 1
			case len(ps.list) == 0:
				return 2
			}
			return 3
		}), func(phase int) {
			switch phase {
			case 0:
				errorMessage(a.text(func() string { return ps.listErr }))
			case 1:
				loading("")
			case 2:
				emptyState(a.text(func() string { return locales.PrsNone(kind()) }))
			default:
				a.prTable(t)
			}
		})
	})
}

// prTable is the table of the pull requests open; one chosen is opened
// for review.
func (a *App) prTable(t *tab) {
	ps := &t.pr
	kind := func() string { return kindName(ps.repo.Kind) }
	ui.Show(a.when(func() bool { return ps.more }), func() {
		ui.Text(a.text(func() string { return locales.PrsMore(kind(), len(ps.list)) })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Padding(0, insetX, spaceS, insetX))
	})
	ui.Show(a.when(func() bool { return ps.detailErr != "" }), func() {
		ui.Text(a.text(func() string { return ps.detailErr })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger), s.Padding(0, insetX, spaceS, insetX)).Selectable()
	})
	// The numbers, as of the list they were taken of.
	var (
		of   []forge.Listed
		nums []int
	)
	keys := live(a, func() []int {
		if len(ps.list) != len(of) || len(of) > 0 && &ps.list[0] != &of[0] {
			of, nums = ps.list, make([]int, len(ps.list))
			for i, p := range of {
				nums[i] = p.Number
			}
		}
		return nums
	})
	sel := chosenKey(a, &ps.chosen, keys)
	cols := []ui.TableColumn{
		{Title: "#", ID: "number", Width: 64, MinWidth: 40},
		{Title: locales.ColumnTitle(), ID: "title", MinWidth: 120},
		{Title: locales.ColumnAuthor(), ID: "author", Width: 120, MinWidth: 60},
		{Title: locales.ColumnBranch(), ID: "branch", Width: 160, MinWidth: 60},
		{Title: locales.ColumnReview(), ID: "review", Width: 150, MinWidth: 60},
		{Title: locales.ColumnLines(), ID: "lines", Width: 100, MinWidth: 60},
		{Title: locales.ColumnUpdated(), ID: "updated", Width: 100, MinWidth: 60},
	}
	items := func() []forge.Listed { return ps.list }
	number := func(p forge.Listed) int { return p.Number }
	tbl := savedTable(a, "pulls", &ps.table, items, number, cols, func(p forge.Listed, col int) {
		k := ps.table.ink(func() bool { return sel.Get() == p.Number })
		switch col {
		case 0:
			mutedCell(k, p.Ref(ps.repo.Kind))
		case 1:
			ui.Row().Style(s.Gap(spaceS), s.Align(s.Center)).Children(func() {
				ui.Text(redact.Control(p.Title)).Style(s.SingleLine(true))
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
			ui.Text(prStatus(p.Decision, p.Checks)).Style(s.FontSize(textSmall), s.TextColor(decisionColor(k, p.Decision)), s.SingleLine(true))
		case 5:
			inkLineCounts(k, p.Added, p.Deleted)
		case 6:
			mutedCell(k, func() string { return ago(a.clock(), p.Updated) })
		}
	}).Select(sel).
		RowLabel(func(p forge.Listed) string {
			return locales.PrsRow(p.Ref(ps.repo.Kind), redact.Control(p.Title), redact.Control(p.Author))
		}).
		CellMenu(func(m *ui.Menu, p forge.Listed, _ int) {
			m.Item(locales.PrsOpenInBrowser()).OnClick(a.on(func() { a.openURL = p.URL }))
		}).
		Label(a.text(func() string { return locales.PrsList(kind()) })).Style(s.Grow(1))
	// Newer ones come in at the top: a list showing its top shows them.
	keepTop(tbl.Rows, live(a, items))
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

func decisionColor(k ink, d forge.ReviewState) func() s.Color {
	switch d {
	case forge.ReviewApproved:
		return k.Success
	case forge.ReviewChangesRequested:
		return k.Danger
	}
	return k.Muted
}

// openReview shows pull request n of repo for review, with what was
// written in it when the session ended.
func (a *App) openReview(t *tab, repo forge.Repo, n int) {
	rv := &prReview{n: n, repo: repo, file: -1, listW: 300, replies: map[string]*string{}, opened: map[string]bool{}}
	if a.Reviews != nil {
		if r, ok := a.Reviews.Take(repo, n); ok {
			rv.restore(r)
		}
	}
	t.pr.rv = rv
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
// drafts, its summary, the comment on lines being written, the
// conversation's and the replies.
func (rv *prReview) unsent() int {
	n := len(rv.drafts)
	if cp := rv.compose; cp != nil && strings.TrimSpace(cp.body) != "" {
		n++
	}
	if strings.TrimSpace(rv.comment) != "" {
		n++
	}
	if strings.TrimSpace(rv.unsentSummary()) != "" {
		n++
	}
	for _, r := range rv.replies {
		if r != nil && strings.TrimSpace(*r) != "" {
			n++
		}
	}
	return n
}

// unsentSummary is the review's summary not sent: that of the open
// dialog, which drops it when cancelled, or the one it is to open with.
func (rv *prReview) unsentSummary() string {
	if rv.submit.open {
		return rv.submit.body
	}
	return rv.summary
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
		rv.got++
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
	a.keep(func() {
		a.loadPRReview(t, rv)
		rv.timeline()
	})
	r := &rv.r
	// A wide pane has the labels and the people beside the tabs, or
	// beside the conversation, rather than on a row of their own.
	wide := func() bool { return rv.paneW >= convAsideMin }
	page := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Padding(bannerPadY, insetX, 0, insetX), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
			ui.Button(locales.PrsBackToList(kindName(rv.repo.Kind))).OnClick(a.on(func() { a.leaveReview(t, rv) }))
			// Esc leaves a comment being written to its text area.
			ui.Shortcut(0, ui.KeyEscape, a.on(func() {
				if rv.compose == nil {
					a.leaveReview(t, rv)
				}
			}))
			ui.Text(a.text(func() string { return locales.PrsTitle(r.Ref(rv.repo.Kind), redact.Control(r.Title)) })).
				Style(s.FontWeight(s.Bold), s.SingleLine(true), s.Grow(1)).Selectable()
			ui.Button(locales.MenuRefresh()).Disabled(a.when(func() bool { return rv.loading })).OnClick(a.on(rv.reread))
			ui.Button(locales.PrsOpenInBrowser()).Disabled(a.when(func() bool { return r.URL == "" })).OnClick(a.on(func() {
				a.openURL = r.URL
			}))
			ui.PrimaryButton(a.text(func() string { return locales.PrsSubmitReview(len(rv.drafts)) })).
				Disabled(a.when(func() bool { return rv.r.HeadOID == "" })).OnClick(a.on(func() {
				rv.submit, rv.summary = prSubmit{open: true, body: rv.summary}, ""
			}))
		})
		// Read again, the pull request stays shown as it was.
		ui.DynamicOn(live(a, func() int {
			have := rv.r.Number != 0
			switch {
			case rv.err != "" && !have:
				return 0
			case !have:
				return 1
			}
			return 2
		}), func(phase int) {
			switch phase {
			case 0:
				errorMessage(a.text(func() string { return rv.err }))
			case 1:
				loading(locales.PrsReading(kindName(rv.repo.Kind)))
			default:
				a.prReviewRead(t, rv, wide)
			}
		})
	})
	// The pane's width is known once it is laid out.
	size := page.Size()
	ui.Watch(func() float32 { return size.Get().Width }, func(w, _ float32) {
		if w > 0 && w != rv.paneW {
			rv.paneW = w
			a.changed()
		}
	})
	a.prSubmitView(t, rv)
}

// prReviewRead is the pull request under review once read: what the host
// says of it, and the page of its files, its conversation or its checks.
func (a *App) prReviewRead(t *tab, rv *prReview, wide func() bool) {
	r := &rv.r
	// What the host says of it is made again as it is read again.
	read := live(a, func() int { return rv.got })
	ui.Show(a.when(func() bool { return rv.err != "" }), func() {
		ui.Text(a.text(func() string { return rv.err })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger), s.Padding(0, insetX)).Selectable()
	})
	ui.Row().Style(s.Padding(spaceXS, insetX), s.Gap(spaceM)).Children(func() {
		ui.DynamicOn(read, func(int) {
			ui.Text(locales.PrsMeta(redact.Control(r.Author), redact.Control(r.Branch), redact.Control(r.Base))).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			if r.Draft {
				ui.Text(locales.PullsDraft()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
			}
			if st := prStatus(r.Decision, r.Checks); st != "" {
				ui.Text(st).Style(s.FontSize(textSmall), s.TextColor(decisionColor(plainInk(), r.Decision)), s.SingleLine(true))
			}
			if st, col := mergeText(r); st != "" {
				ui.Text(st).Style(s.FontSize(textSmall), s.TextColor(col), s.SingleLine(true))
			}
			lineCounts(r.Added, r.Deleted)
		})
	})
	ui.Show(a.when(func() bool { return !wide() }), func() {
		ui.DynamicOn(read, func(int) { prPeople(r, false) })
	})
	ui.Show(a.when(func() bool { return r.More }), func() {
		ui.Text(locales.PrsMoreOnHost(kindName(rv.repo.Kind))).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning), s.Padding(0, insetX))
	})
	ui.Row().Style(s.Padding(spaceS, insetX), s.Gap(spaceL), s.Align(s.Center)).Children(func() {
		// The tabs count what each holds: made again as the counts change.
		ui.DynamicOn(live(a, func() [3]string {
			nFiles := 0
			if rv.detail != nil && rv.detail.Files != nil {
				nFiles = rv.detail.Files.Len()
			}
			return [3]string{locales.PrsFiles(nFiles), locales.PrsConversation(len(rv.timeline())), locales.PrsChecks(len(rv.checks))}
		}), func(tabs [3]string) {
			ui.Segmented(field(a, &rv.page), tabs[0], tabs[1], tabs[2]).Style(s.NoShrink(true))
		})
		ui.Show(a.when(func() bool { return wide() && !(rv.page == 1 && rv.asideW() > 0) }), func() {
			ui.DynamicOn(read, func(int) { prPeople(r, true) })
		})
	})
	ui.DynamicOn(live(a, func() int { return rv.page }), func(page int) {
		switch page {
		case 1:
			a.prConversation(t, rv)
		case 2:
			a.prChecks(rv)
		default:
			a.prFiles(t, rv)
		}
	})
}

// prFiles lists the files the pull request changes, beside the patch of
// the one chosen with the review's threads under its lines.
func (a *App) prFiles(t *tab, rv *prReview) {
	ui.DynamicOn(live(a, func() int {
		switch {
		case rv.fetchErr != "":
			return 0
		case rv.detail == nil || rv.detail.Files == nil:
			return 1
		case rv.detail.Files.Len() == 0:
			return 2
		}
		return 3
	}), func(phase int) {
		switch phase {
		case 0:
			errorMessage(a.text(func() string { return rv.fetchErr }))
		case 1:
			loading(locales.PrsFetching(kindName(rv.repo.Kind)))
		case 2:
			emptyState(locales.CommitNoFiles())
		default:
			a.prFileList(t, rv)
		}
	})
}

// prFileRow is a file of the pull request as its row shows it.
type prFileRow struct {
	path   string
	name   string
	status byte
	// notes counts the threads and the drafts on its lines.
	notes int
	lines diff.Lines
}

// prFilesOf is what the rows of the files are made of.
type prFilesOf struct {
	detail *session.CommitDetail
	got    int
	drafts int
	stale  bool
}

func (a *App) prFileList(t *tab, rv *prReview) {
	// The rows are made again only as what they show changes, not on
	// every change of the app's state.
	var (
		of    prFilesOf
		rows  []prFileRow
		paths []string
	)
	files := func() []prFileRow {
		now := prFilesOf{rv.detail, rv.got, len(rv.drafts), rv.draftsStale()}
		if now == of {
			return rows
		}
		of = now
		if rv.detail == nil || rv.detail.Files == nil {
			rows, paths = nil, nil
			return rows
		}
		var drafts map[string]int
		if !now.stale {
			drafts = map[string]int{}
			for _, d := range rv.drafts {
				drafts[d.Path]++
			}
		}
		f := rv.detail.Files
		rows, paths = make([]prFileRow, f.Len()), make([]string, f.Len())
		for i := range f.Len() {
			p := string(f.Path(i))
			rows[i] = prFileRow{path: p, name: commitFileName(f, i), status: f.Status(i), notes: rv.threadsOn[p] + drafts[p], lines: lineAt(rv.detail.Lines, i)}
			paths[i] = p
		}
		return rows
	}
	ui.Show(a.when(func() bool { return rv.detail != nil && rv.detail.Renames.Skipped }), func() {
		ui.Text(a.text(func() string { return locales.PrsRenamesSkipped(rv.detail.Renames.Needed) })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Padding(0, insetX, spaceS, insetX))
	})
	sel := chosenKey(a, &rv.file, live(a, func() []string { files(); return paths }))
	a.split(&rv.listW, func() {
		var list ui.Element
		list = ui.List(live(a, files), func(fr prFileRow) string { return fr.path }, func(fr prFileRow, r ui.ListRow) {
			k := rowInk(r, &list)
			ui.Row().Style(s.Padding(rowPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.Text(string(fr.status)).Style(s.Font("monospace"), s.FontSize(textSmall), s.Width(statusLetterSmallW), s.TextColor(fileStatusColor(k, fr.status)))
				fileIcon(fr.path, k)
				shown, _ := showPath(fr.name)
				pathLabel(shown).Style(s.Grow(1))
				if fr.notes > 0 {
					ui.Text(strconv.Itoa(fr.notes)).Style(s.FontSize(textSmall), s.TextColor(k.Accent)).Tooltip(locales.PrsCommentCount(fr.notes))
				}
				inkFileLines(k, fr.lines)
			})
		}).Select(sel).
			RowLabel(func(fr prFileRow) string { return fileLabel(fileStatusWord(fr.status), fr.name, fr.lines) }).
			Label(locales.CommitFilesLabel()).Style(s.Width(s.Fill), s.Height(s.Fill)).Element
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.DynamicOn(live(a, func() *prCompose {
				if cp := rv.compose; cp != nil && rv.detail != nil && cp.oid != string(rv.detail.OID) {
					return cp
				}
				return nil
			}), func(cp *prCompose) {
				if cp != nil {
					a.staleCompose(t, rv, cp)
				}
			})
			a.prPatch(t, rv)
		})
	}).Reset(300).Style(s.Width(s.Fill), s.Height(s.Fill))
}

// staleCompose is the comment being written on lines of a head the
// review no longer shows: kept with its text, and sent to those lines.
func (a *App) staleCompose(t *tab, rv *prReview, cp *prCompose) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(spaceXS, insetX)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(spaceS), s.Padding(spaceM), s.Background(s.Palette.Surface), s.Radius(radiusControl)).Children(func() {
			ui.Text(locales.PrsStaleCompose()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning))
			a.composeNote(t, rv, cp, func() {
				ui.Show(a.when(func() bool { return rv.draftsApart(cp) }), func() {
					ui.Text(a.text(func() string { return locales.PrsDraftsStale(len(rv.drafts)) })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
				})
			})
		})
	})
}

// loadPRPatch reads the patch of the file chosen, once per file and
// head.
func (a *App) loadPRPatch(t *tab, rv *prReview) {
	d := rv.detail
	if d == nil || d.Files == nil {
		return
	}
	f := d.Files
	if rv.file < 0 || rv.file >= f.Len() {
		rv.filePath = ""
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
	if rv.patchFor == key {
		return
	}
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

func (a *App) prPatch(t *tab, rv *prReview) {
	a.keep(func() { a.loadPRPatch(t, rv) })
	ui.DynamicOn(live(a, func() string {
		if d := rv.detail; d == nil || d.Files == nil || rv.file < 0 || rv.file >= d.Files.Len() {
			return ""
		}
		return rv.patchFor
	}), func(key string) {
		if key == "" {
			emptyPane()
			return
		}
		a.prPatchOf(t, rv)
	})
}

// prPatchOf is the patch of the file chosen, as it is read, with the
// review's threads under its lines.
func (a *App) prPatchOf(t *tab, rv *prReview) {
	i, f := rv.file, rv.detail.Files
	path := string(f.Path(i))
	paths := []string{path}
	if st := f.Status(i); st == 'R' || st == 'C' {
		paths = []string{string(f.OldPath(i)), path}
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
			shown, _ := showPath(commitFileName(f, i))
			pathLabel(shown).Style(s.FontWeight(s.Bold), s.Grow(1))
			ui.DynamicOn(live(a, func() diff.Lines {
				if rv.detail == nil {
					return diff.Lines{}
				}
				return lineAt(rv.detail.Lines, i)
			}), fileLines)
			closeButton(locales.CommitClosePatch(shown)).OnClick(a.on(func() {
				rv.file = -1
			}))
		})
		a.diffBar(false, nil)
		a.pagerNotice(&rv.pager, func() session.PatchResult { return rv.patch }, func() bool { return rv.patchLoading }, nil, func() { rv.loadPatch() })
		ui.DynamicOn(live(a, func() int {
			switch {
			case rv.onHead():
				if len(rv.unplaced) > 0 && !rv.patchLoading {
					return 1
				}
				return 0
			case rv.fetching:
				return 2
			}
			return 3
		}), func(n int) {
			switch n {
			case 1:
				a.unplacedThreads(rv)
			case 2:
				ui.Text(locales.PrsUpdating()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Padding(0, insetX, spaceS, insetX))
			case 3:
				ui.Text(locales.PrsHeadDiffers(kindName(rv.repo.Kind))).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning), s.Padding(0, insetX, spaceS, insetX))
			}
		})
		decorate := func(dv *editor.DiffState) { a.decorateReview(t, rv, paths[0], path, dv) }
		body := ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0)).Children(func() {
			a.patchBodyWith(t, &rv.pv, func() session.PatchResult { return rv.patch }, nil, decorate)
		})
		// The comments under the lines are measured at the viewer's width.
		size := body.Size()
		ui.Watch(func() float32 { return size.Get().Width }, func(w, _ float32) {
			if w > 0 && w != rv.diffW {
				rv.diffW = w
				a.changed()
			}
		})
		// What is under the lines follows the review: its threads read
		// again, a draft added, the width they wrap at.
		a.keep(func() {
			if d := rv.pv.d; d != nil && d.RenderAnnotation != nil && rv.patch.Parsed != nil {
				was := d.Annotations
				decorate(d)
				if !slices.Equal(was, d.Annotations) {
					d.Refresh()
				}
			}
		})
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
	pv := &rv.pv
	var anns []editor.DiffAnnotation
	notes := map[any]prNote{}
	add := func(side editor.DiffSide, line int, key any, n prNote, h float32) {
		if v := pv.viewLine(side, line); v >= 0 {
			anns = append(anns, editor.DiffAnnotation{Side: side, Line: v, Height: h, Key: key})
			notes[key] = n
		}
	}
	w := func(side editor.DiffSide) float32 { return rv.noteWidth(d, side) }
	// A comment keeps room to be read beside its line as the user moves
	// the line between the sides.
	d.SideMin = noteSideMin
	// The theme's font the notes are measured in: this runs for the viewer,
	// outside the window's handlers, where ui.Current is not.
	var font string
	if a.ctx != nil {
		font = a.ctx.Theme().Font
	}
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
		key := threadKey{id: th.ID, folded: th.Resolved && !rv.opened[th.ID], sum: threadSum(th)}
		add(editorSide(th.Side), th.Line, key, prNote{thread: th, draft: -1}, rv.threadHeight(th, w(editorSide(th.Side)), font))
	}
	// Shown above the patch.
	rv.unplaced = unplaced
	stale := rv.draftsStale()
	for i, dr := range rv.drafts {
		if dr.Path != path || stale {
			continue
		}
		add(editorSide(dr.Side), dr.Line, draftKey{i, dr}, prNote{draft: i}, rv.draftHeight(dr.Body, w(editorSide(dr.Side)), font))
	}
	if cp := rv.compose; cp != nil && cp.path == path && rv.detail != nil && cp.oid == string(rv.detail.OID) {
		key := composeKey{cp: cp}
		if rv.draftsApart(cp) {
			key.apart = len(rv.drafts)
		}
		add(editorSide(cp.side), cp.line, key, prNote{draft: -1, compose: true}, composeHeight)
	}
	d.Annotations, rv.notesAt = anns, notes
	d.LineSelection = true
	d.OnGutterButton = func(r editor.DiffLineRange) {
		defer a.changed()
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
	// The viewer makes what is under a line once, for its key, and what it
	// makes there it does not take apart with what it removes: what a
	// note shows is made whole from its key, with nothing in it that
	// follows the state, and a key changes as what it shows does, for
	// the viewer to make it again.
	d.RenderAnnotation = func(an editor.DiffAnnotation) {
		n, ok := rv.notesAt[an.Key]
		if !ok {
			return
		}
		// The viewer places it as high as the annotation asks, as wide as
		// its side, which the notes are measured at again as it changes.
		col := ui.Column().Style(s.Height(s.Fill), s.Width(s.Fill), s.Padding(spaceXS, spaceM))
		size, side := col.Size(), sideIndex(an.Side)
		ui.Watch(func() float32 { return size.Get().Width }, func(w, _ float32) {
			if w > 0 && w != rv.noteW[side] {
				rv.noteW[side] = w
				a.changed()
			}
		})
		col.Children(func() {
			box := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Gap(spaceS), s.Padding(spaceM), s.Background(s.Palette.Surface), s.Radius(radiusControl), s.Overflow(s.Clip))
			box.Children(func() {
				switch k := an.Key.(type) {
				case composeKey:
					a.composeNote(t, rv, k.cp, func() {
						if k.apart > 0 {
							ui.Text(locales.PrsDraftsStale(k.apart)).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
						}
					})
				case draftKey:
					a.draftNote(rv, k.i, k.d)
				case threadKey:
					a.threadNote(t, rv, n.thread, k.folded)
				}
			})
		})
	}
}

// The keys of the notes under the lines: what each shows, so that it is
// made again as that changes. A thread is told by a sum of what it
// shows, as a read of the review makes all of them anew.
type (
	threadKey struct {
		id     string
		folded bool
		sum    uint64
	}
	draftKey struct {
		i int
		d forge.Draft
	}
	composeKey struct {
		cp *prCompose
		// apart is the count of drafts on another head, 0 for none.
		apart int
	}
)

// threadSum sums up what a thread under a line shows.
func threadSum(th *forge.Thread) uint64 {
	h := fnv.New64a()
	fmt.Fprint(h, th.Resolved, th.CanReply, th.CanResolve, th.CanUnresolve, len(th.Comments))
	for _, cm := range th.Comments {
		fmt.Fprint(h, "\x00", cm.ID, "\x00", cm.Author, "\x00", cm.At.UnixNano(), "\x00", cm.Body)
	}
	return h.Sum64()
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

// noteSideMin is the least width of a side of a split view, where
// comments show beside the lines.
const noteSideMin = 280

// sideIndex is the index of side in noteW.
func sideIndex(side editor.DiffSide) int {
	if side == editor.DiffOld {
		return 0
	}
	return 1
}

// noteWidth is the width the text under a line of side wraps at: that
// of the frame it last showed in less the frame's padding, or before it
// showed, about half the viewer's in a split view.
func (rv *prReview) noteWidth(d *editor.DiffState, side editor.DiffSide) float32 {
	if w := rv.noteW[sideIndex(side)]; w > 0 {
		return max(120, w-2*spaceM-2*spaceM)
	}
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
// width: the notes of the file shown are placed again on every change
// of the app's state, and would otherwise read and lay out the whole of
// each.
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
func (n *noteText) height(w float32, font string) float32 {
	if n.w != w || n.font != font {
		st := s.FontSize(noteBodySize)
		if font != "" {
			st = s.Of(s.Font(font), st)
		}
		n.font, n.w, n.h = font, w, max(ui.ShapeText(n.shown, st, w).Height, noteHeaderH)
	}
	return n.h
}

func (rv *prReview) threadHeight(th *forge.Thread, w float32, font string) float32 {
	if th.Resolved && !rv.opened[th.ID] {
		return resolvedHeight
	}
	h := float32(noteFrame)
	for _, cm := range th.Comments {
		h += noteHeaderH + spaceXS + rv.notes.text(cm.Body).height(w, font) + spaceS
	}
	h += controlHeight + spaceS
	return min(h+spaceS, noteMaxHeight)
}

func (rv *prReview) draftHeight(body string, w float32, font string) float32 {
	return min(noteFrame+noteHeaderH+spaceXS+rv.notes.text(body).height(w, font)+spaceS+controlHeight+spaceS, noteMaxHeight)
}

// htmlComment is what GitHub's pages hide of a text: the comments of a
// pull request template.
var htmlComment = regexp.MustCompile(`(?s)<!--.*?-->`)

// shownBody is a comment's text as shown: without what its page hides,
// control characters and the white space around it.
func shownBody(s string) string {
	return strings.TrimSpace(redact.Control(htmlComment.ReplaceAllString(strings.ReplaceAll(s, "\r\n", "\n"), "")))
}

func (a *App) commentHead(author string, at time.Time) {
	ui.Row().Style(s.Gap(spaceM)).Children(func() {
		ui.Text(redact.Control(author)).Style(s.FontWeight(s.Bold), s.FontSize(textSmall))
		ui.Text(func() string { return ago(a.clock(), at) }).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
	})
}

func (a *App) threadNote(t *tab, rv *prReview, th *forge.Thread, folded bool) {
	if folded {
		ui.Row().Style(s.Gap(spaceM), s.Align(s.Center)).Children(func() {
			ui.Text(locales.PrsResolvedThread(len(th.Comments))).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Grow(1))
			ui.Button(locales.PrsShow()).OnClick(a.on(func() {
				rv.opened[th.ID] = true
			}))
		})
		return
	}
	ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(spaceS)).Children(func() {
			for _, cm := range th.Comments {
				ui.Column().Style(s.Width(s.Fill), s.Gap(spaceXS)).Children(func() {
					a.commentHead(cm.Author, cm.At)
					ui.Text(rv.notes.text(cm.Body).shown).Style(s.FontSize(noteBodySize)).Selectable()
				})
			}
		})
	})
	reply := rv.replies[th.ID]
	if reply == nil {
		reply = new(string)
		rv.replies[th.ID] = reply
	}
	ui.Row().Style(s.Gap(spaceM), s.Align(s.Center)).Children(func() {
		send := a.on(func() {
			body := strings.TrimSpace(*reply)
			if !th.CanReply || body == "" || rv.busy() || len(th.Comments) == 0 {
				return
			}
			thr := *th
			a.prSend(t, rv, func(ctx context.Context, cl *forge.CLI) error { return cl.Reply(ctx, rv.repo, rv.n, thr, body) }, func() { *reply = "" })
		})
		ui.TextInput(field(a, reply)).Placeholder(locales.PrsReplyPlaceholder()).OnSubmit(send).Label(locales.PrsReplyPlaceholder()).Style(s.Grow(1)).
			Disabled(a.when(func() bool { return !th.CanReply || rv.busy() }))
		ui.Button(locales.PrsReply()).Disabled(a.when(func() bool { return !th.CanReply || strings.TrimSpace(*reply) == "" || rv.busy() })).OnClick(send)
		switch {
		case th.Resolved && th.CanUnresolve:
			ui.Button(locales.PrsUnresolve()).Disabled(a.when(rv.busy)).OnClick(a.on(func() {
				thr := *th
				a.prSend(t, rv, func(ctx context.Context, cl *forge.CLI) error { return cl.Resolve(ctx, rv.repo, rv.n, thr, false) }, nil)
			}))
		case !th.Resolved && th.CanResolve:
			ui.Button(locales.PrsResolve()).Disabled(a.when(rv.busy)).OnClick(a.on(func() {
				thr := *th
				a.prSend(t, rv, func(ctx context.Context, cl *forge.CLI) error { return cl.Resolve(ctx, rv.repo, rv.n, thr, true) }, nil)
			}))
		}
		if th.Resolved {
			ui.Button(locales.PrsHide()).OnClick(a.on(func() {
				delete(rv.opened, th.ID)
			}))
		}
	})
}

// draftNote is draft i, dr, under its line, with its Delete.
func (a *App) draftNote(rv *prReview, i int, dr forge.Draft) {
	ui.Text(locales.PrsPending()).Style(s.FontWeight(s.Bold), s.FontSize(textSmall), s.TextColor(s.Palette.Warning))
	ui.Text(rv.notes.text(dr.Body).shown).Style(s.FontSize(noteBodySize), s.Grow(1)).Selectable()
	ui.Row().Children(func() {
		ui.Spacer()
		ui.Button(locales.CommonDelete()).Disabled(a.when(func() bool { return rv.sending })).OnClick(a.on(func() {
			if i < len(rv.drafts) && rv.drafts[i] == dr {
				rv.drafts = slices.Delete(rv.drafts, i, i+1)
			}
		}))
	})
}

// composeNote is cp, the comment being written on lines of a file;
// apart shows, under its text, that the drafts are of another head.
func (a *App) composeNote(t *tab, rv *prReview, cp *prCompose, apart func()) {
	label := locales.PrsCommentLine(cp.line)
	if cp.start > 0 {
		label = locales.PrsCommentLines(cp.start, cp.line)
	}
	ui.Text(label).Style(s.FontWeight(s.Bold), s.FontSize(textSmall))
	ui.TextArea(field(a, &cp.body)).Placeholder(locales.PrsCommentPlaceholder()).Lines(3, 5).Label(label).Style(s.Width(s.Fill)).AutoFocus()
	apart()
	empty := func() bool { return strings.TrimSpace(cp.body) == "" }
	ui.Row().Style(s.Gap(spaceM)).Children(func() {
		ui.Spacer()
		ui.Button(locales.CommonCancel()).OnClick(a.on(func() {
			rv.compose = nil
		}))
		ui.Button(locales.PrsCommentNow()).Disabled(a.when(func() bool { return empty() || rv.busy() })).OnClick(a.on(func() {
			body := strings.TrimSpace(cp.body)
			if body == "" || rv.busy() {
				return
			}
			dr, at := cp.draft(body), cp.at
			a.prSend(t, rv, func(ctx context.Context, cl *forge.CLI) error {
				return cl.CommentNow(ctx, rv.repo, rv.n, at, dr)
			}, func() {
				if rv.compose == cp {
					rv.compose = nil
				}
			})
		}))
		// A review being sent takes the drafts it was given away when it
		// is through.
		ui.PrimaryButton(locales.PrsAddToReview()).Disabled(a.when(func() bool { return empty() || rv.busy() || rv.draftsApart(cp) })).OnClick(a.on(func() {
			if empty() || rv.busy() || rv.draftsApart(cp) {
				return
			}
			if len(rv.drafts) == 0 {
				rv.draftsAt = cp.at
			}
			rv.drafts = append(rv.drafts, cp.draft(strings.TrimSpace(cp.body)))
			rv.compose = nil
		}))
	})
}

// draftsApart reports drafts on another head than cp's: drafts go with
// one review, on one head.
func (rv *prReview) draftsApart(cp *prCompose) bool {
	return len(rv.drafts) > 0 && rv.draftsAt.Head != cp.at.Head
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
	a.modal(&d.open, func(ui.Element) {
		own := rv.r.Viewer != "" && strings.EqualFold(rv.r.Viewer, rv.r.Author)
		if own {
			// The host takes no verdict from a pull request's author.
			d.verdict = 0
		}
		empty := func() bool { return strings.TrimSpace(d.body) == "" && len(rv.drafts) == 0 && d.verdict != 1 }
		submit := func() {
			if empty() || rv.busy() || !a.Settings.PullRequests {
				return
			}
			body := strings.TrimSpace(d.body)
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
		dialogBox().Style(s.Width(dialogMedium)).Children(func() {
			ui.Text(locales.PrsSubmitTitle(rv.r.Ref(rv.repo.Kind))).Style(s.FontWeight(s.Bold))
			ui.TextArea(field(a, &d.body)).Placeholder(locales.PrsSummary()).Lines(3, 8).Label(locales.PrsSummary()).Style(s.Width(s.Fill)).AutoFocus()
			if !own {
				ui.Segmented(field(a, &d.verdict), locales.PrsVerdictComment(), locales.PrsVerdictApprove(), locales.PrsVerdictRequestChanges())
			}
			ui.Show(a.when(func() bool { return len(rv.drafts) > 0 }), func() {
				ui.Text(a.text(func() string { return locales.PrsPendingCount(len(rv.drafts)) })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
				ui.Show(a.when(rv.draftsStale), func() {
					// Not shown under the lines of the head shown: listed
					// here, each with its Delete.
					ui.Text(locales.PrsDraftsStaleSent()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
					a.staleDrafts(rv)
					ui.Button(a.text(func() string { return locales.PrsDiscardDrafts(len(rv.drafts)) })).Disabled(a.when(rv.busy)).OnClick(a.on(func() {
						rv.drafts = nil
					}))
				})
			})
			ui.Show(a.when(func() bool { return d.err != "" }), func() {
				ui.Text(a.text(func() string { return d.err })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger)).Selectable()
			})
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() {
					d.open = false
				}))
				ui.PrimaryButton(locales.PullsSubmit()).Disabled(a.when(func() bool { return empty() || rv.busy() })).OnClick(a.on(submit))
			})
		})
	})
}

// staleDraft is a draft of those written on a head the review no longer
// shows, by its place among them.
type staleDraft struct {
	i  int
	dr forge.Draft
}

// staleDrafts lists the drafts written on a head the review no longer
// shows, with their text and a Delete each.
func (a *App) staleDrafts(rv *prReview) {
	drafts := func() []staleDraft {
		ds := make([]staleDraft, len(rv.drafts))
		for i, dr := range rv.drafts {
			ds[i] = staleDraft{i, dr}
		}
		return ds
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(live(a, func() float32 { return min(float32(len(rv.drafts))*(controlHeight+spaceXS), 200) }))).Children(func() {
		ui.List(live(a, drafts), func(d staleDraft) int { return d.i }, func(d staleDraft, _ ui.ListRow) {
			ui.Row().Style(s.Width(s.Fill), s.Gap(spaceM), s.Align(s.Center), s.Padding(space2XS, 0)).Children(func() {
				shown, _ := showPath(d.dr.Path)
				ui.Textf("%s:%d", shown, d.dr.Line).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				ui.Text(rv.notes.text(d.dr.Body).shown).Style(s.FontSize(textSmall), s.SingleLine(true), s.Grow(1))
				ui.Button(locales.CommonDelete()).Disabled(a.when(rv.busy)).OnClick(a.on(func() {
					if d.i < len(rv.drafts) && rv.drafts[d.i] == d.dr {
						rv.drafts = slices.Delete(rv.drafts, d.i, d.i+1)
					}
				}))
			})
		}).Label(a.text(func() string { return locales.PrsPendingCount(len(rv.drafts)) })).Style(s.Width(s.Fill), s.Height(s.Fill))
	})
}

// unplacedThreads lists the threads on the file shown that its patch has
// no line for, as in one too large to show whole.
func (a *App) unplacedThreads(rv *prReview) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(0, insetX, spaceS, insetX), s.Gap(spaceXS)).Children(func() {
		ui.Text(a.text(func() string { return locales.PrsUnplaced(len(rv.unplaced)) })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
		ui.Column().Style(s.Width(s.Fill), s.Height(live(a, func() float32 { return min(float32(len(rv.unplaced))*72, 220) }))).Children(func() {
			ui.List(live(a, func() []*forge.Thread { return rv.unplaced }), func(th *forge.Thread) *forge.Thread { return th }, func(th *forge.Thread, _ ui.ListRow) {
				ui.Column().Style(s.Width(s.Fill), s.Padding(spaceXS, 0), s.Gap(space2XS)).Children(func() {
					ui.Text(locales.PrsCommentLine(th.Line)).Style(s.FontWeight(s.Bold), s.FontSize(textSmall))
					for _, cm := range th.Comments {
						ui.Column().Style(s.Padding(0, 0, 0, spaceL), s.Gap(space2XS)).Children(func() {
							a.commentHead(cm.Author, cm.At)
							ui.Text(rv.notes.text(cm.Body).shown).Style(s.FontSize(noteBodySize)).Selectable()
						})
					}
				})
			}).Label(a.text(func() string { return locales.PrsUnplaced(len(rv.unplaced)) })).Style(s.Width(s.Fill), s.Height(s.Fill))
		})
	})
}

// pullsSection is the sidebar's name of the pull requests page, as the
// repository's host names them.
func (a *App) pullsSection(t *tab) string {
	r, _ := t.s.ReviewRepo()
	return locales.PrsSection(kindName(r.Kind))
}
