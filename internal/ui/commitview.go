package ui

import (
	"bytes"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/forge"
	"ramus/internal/git/diff"
	"ramus/internal/git/message"
	"ramus/internal/git/object"
	"ramus/internal/git/redact"
	"ramus/internal/git/signature"
	"ramus/internal/git/textenc"
	"ramus/internal/issuelink"
	"ramus/internal/session"
	"ramus/locales"
)

// commitView is the detail of the commit chosen in the history: its
// message, people, parents and signature, the files it changed, and the
// patch of the file chosen.
type commitView struct {
	id      []byte
	loading bool
	// cancel stops reading the commit shown before.
	cancel func()
	d      *session.CommitDetail
	// names is the mailmap's number d was last read again for.
	names int
	// view names the view of the tab the detail is in (viewName).
	view string
	// list is the list beside the commit, the element that takes the
	// focus (a table's Rows), which its caller keeps here: it is made anew
	// as a commit is chosen in it, and keeps the focus it had alone, which
	// wholeFocus says.
	list       ui.Element
	wholeFocus bool
	// filesEl is the list of the files, made anew as the patch opens or
	// closes, and file the one chosen; filesFocus is whether the files
	// have the focus, which they keep as they move. filesScroll is where
	// the list shows them, which a list made anew, as the page shows
	// again, shows them at; a commit read anew starts at its top.
	filesEl     ui.Element
	file        int
	filesFocus  bool
	filesScroll *ui.ScrollState
	// infoW is the width of the commit beside its patch, and listW the
	// list's beside them, while a patch is open; both are kept from commit
	// to commit. listRoom is the room of the list and the commit as last
	// laid out.
	infoW, listW float32
	listRoom     float32
	// msgH is the height of a message with a body, above a divider of
	// its own; it fits the message, up to commitBodyMax of body, until
	// the user drags it (msgSized). subjectH and bodyH are what the
	// message's parts took when last laid out, and msgFit the height they
	// fit in.
	msgH, subjectH, bodyH, msgFit float32
	msgSized                      bool
	// metaW is the width of the rows under the message as last laid out,
	// kept from commit to commit: narrow, each label goes above its value.
	metaW float32
	// metaGen counts what came to show under the message since the commit
	// was read: the pull request, the parents' and children's subjects,
	// the refs that contain it.
	metaGen int
	// want is a file to choose once the commit is read.
	want string
	// stay keeps a file chosen, its patch open, where nothing else shows
	// in its place: no Close, no Escape.
	stay bool
	// asOf names the commit a file is restored from, for a comparison,
	// where "this commit" says too little; "" names it so.
	asOf string
	// workSlot reads the patches of a comparison with the work tree.
	workSlot *session.PatchSlot

	patchFor     string
	patchLoading bool
	patch        session.PatchResult
	pv           patchView
	pager        patchPager
	loadPatch    func()
	// sig is the signature's verdict as shown.
	sig sigResult
	// pull is the pull request the commit came in by, once asked
	// (pullAsked) and answered; pullCancel stops the asking while
	// pullWaiting.
	pull                   session.CommitPullResult
	pullAsked, pullWaiting bool
	pullCancel             func()
	// noPull keeps the pull request from being asked for: a stash entry
	// is never pushed.
	noPull bool
	// msgOf is the detail that subject, body and coAuthors were taken
	// from: the message as shown, its Co-authored-by trailers taken out
	// to show as people.
	msgOf         *session.CommitDetail
	subject, body []byte
	coAuthors     []message.Person
	// shown is the message as shown, made once for the detail and the
	// issue-link rules, not as each part of the view shows it.
	shown shownMessage
	// parentSubjects are the subjects of the commit's parents once read,
	// in their order; parentsAsked is set once they are asked for.
	parentSubjects []string
	parentsAsked   bool
	parentsCancel  func()
	// rel are the refs that contain the commit and its children, once
	// read; relAsked is set once they are asked for. childSubjects are
	// the subjects of the children shown.
	rel           *session.CommitRelations
	relAsked      bool
	relCancel     func()
	childSubjects []string
	childCancel   func()
}

// sigResult is a verdict on a signature, or why there is none.
type sigResult struct {
	st  signature.Status
	err error
}

// detailKey is what commitDetail shows: nothing, the commit being read,
// why it could not be, or the commit (of names which).
type detailKey struct {
	shows detailShows
	of    string
}

type detailShows int

const (
	detailNone detailShows = iota
	detailLoading
	detailError
	detailCommit
)

// inView reports whether the session is told the detail's view shows,
// which its reads wait for: one started before, or after the view was
// left and before it goes, would be cancelled, or would outlive it. A
// commit's parts shown outside commitDetail know no view and always read.
func (cv *commitView) inView(t *tab) bool { return cv.view == "" || t.shown == cv.view }

// commitDetail shows the commit id gives in cv, reading it as id
// changes.
func (a *App) commitDetail(t *tab, id func() []byte, cv *commitView) {
	cv.view = viewName(t)
	a.keep(func() {
		if cv.inView(t) {
			a.readCommit(t, ui.Untrack(id), cv)
		}
	})
	ui.DynamicOn(live(a, func() detailKey {
		id := id()
		switch d := cv.d; {
		case id == nil:
			return detailKey{}
		case d == nil || !bytes.Equal(cv.id, id):
			return detailKey{shows: detailLoading}
		case d.Err != nil:
			return detailKey{detailError, errText(d.Err)}
		}
		return detailKey{detailCommit, string(id)}
	}), func(k detailKey) {
		switch k.shows {
		case detailNone:
			emptyPane()
		case detailLoading:
			loading("")
		case detailError:
			errorMessage(k.of)
		default:
			a.commitShown(t, cv)
		}
	})
}

// readCommit reads commit id into cv when cv holds another, and once it
// is read what the detail shows of it: its people's names again as the
// mailmap changes, their pictures, the file wanted, the issue links, the
// pull request, the parents' subjects and the refs that contain it.
func (a *App) readCommit(t *tab, id []byte, cv *commitView) {
	if id == nil {
		return
	}
	if !bytes.Equal(cv.id, id) {
		if cv.cancel != nil {
			cv.cancel()
		}
		for _, cancel := range []func(){cv.parentsCancel, cv.relCancel, cv.childCancel} {
			if cancel != nil {
				cancel()
			}
		}
		cv.stopPull()
		// The patch shown goes: its pictures need not take their turn.
		cv.pv.stale.set()
		// The list beside, and whether it had the focus, are the caller's:
		// they stay as the commit changes.
		*cv = commitView{id: id, loading: true, file: -1, view: cv.view, list: cv.list, wholeFocus: cv.wholeFocus, infoW: cv.infoW, listW: cv.listW, listRoom: cv.listRoom,
			msgH: cv.msgH, msgSized: cv.msgSized, metaW: cv.metaW, want: cv.want, noPull: cv.noPull}
		cv.cancel = t.s.LoadCommit(id, func(d session.CommitDetail) {
			switch {
			case !bytes.Equal(cv.id, d.OID):
			case reopened(d.Err):
				// Read again, with all it shows, as the view is shown next.
				cv.id = nil
			default:
				cv.loading, cv.d = !d.Done, &d
			}
		})
	}
	d := cv.d
	if d == nil {
		return
	}
	if n := t.s.History.Names; d.Done && d.Err == nil && n > d.Names && cv.names < n {
		// The mailmap changed since it was read: read again for its
		// people's names, shown as they were until then.
		cv.names = n
		if cv.cancel != nil {
			cv.cancel()
		}
		cv.cancel = t.s.LoadCommit(id, func(nd session.CommitDetail) {
			switch {
			case !nd.Done || !bytes.Equal(cv.id, nd.OID):
			case reopened(nd.Err):
				cv.id = nil // read again whole, as above
			default:
				cv.d = &nd
			}
		})
	}
	a.syncAvatars(t, [][]byte{d.OID})
	if cv.want != "" && cv.file < 0 && d.Files != nil {
		for i := range d.Files.Len() {
			if string(d.Files.Path(i)) == cv.want {
				cv.file = i
				break
			}
		}
	}
	if d.Err != nil {
		return
	}
	a.loadLinks(t)
	// The row shows only once the host names a pull request: nothing
	// stands in for it while asking, so nothing moves when it does not.
	a.loadCommitPull(t, cv, d)
	if len(d.Parents) > 0 && !cv.parentsAsked {
		cv.parentsAsked = true
		id := cv.id
		cv.parentsCancel = t.s.LoadSubjects(d.Parents, func(subjects []string) {
			if bytes.Equal(cv.id, id) {
				cv.parentSubjects = subjects
				cv.metaGen++
			}
		})
	}
	a.loadRelations(t, cv)
}

// commitShown shows the commit cv holds, read: the commit, and the patch
// of its file chosen beside it.
func (a *App) commitShown(t *tab, cv *commitView) {
	// Escape closes the patch wherever the focus is; a dialog or a field
	// that takes Escape gets it first.
	ui.Show(a.when(cv.patchOpen), func() {
		ui.Shortcut(0, ui.KeyEscape, a.on(func() { cv.file = -1 }))
	})
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.DynamicOn(live(a, cv.patchOpen), func(open bool) {
			// Read before the files are made in their new place, which they
			// are as the patch opens or closes.
			refocus := cv.filesFocus
			top := func() { a.commitTop(t, cv) }
			// Until a file is chosen there is no patch: the commit takes the
			// column. Its patch opens in a column of its own, beside it.
			if !open {
				top()
			} else {
				if cv.infoW == 0 {
					cv.infoW = commitInfoW
				}
				a.keptSplit(&cv.infoW, leastInfoW, leastPatchW, top, func() {
					a.commitPatch(t, cv, func() *session.CommitDetail { return cv.d })
				}).Reset(commitInfoW).Style(s.Width(s.Fill), s.Height(s.Fill))
			}
			if refocus && cv.filesEl.Valid() {
				// Given once the files are made in their new place.
				cv.filesEl.AutoFocus()
			}
		})
	})
}

// commitTop shows the commit's message, the rows under it and its files.
func (a *App) commitTop(t *tab, cv *commitView) {
	d := func() *session.CommitDetail { return cv.d }
	files := func() { a.commitFiles(t, cv, d, a.patchCopier(t, cv.d)) }
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Overflow(s.Clip)).Children(func() {
		// The message is the commit's whichever of its details came last:
		// what they add is its files and people's names.
		if _, body, _ := cv.message(cv.d); len(body) == 0 {
			a.commitMessage(t, cv)
			a.commitMeta(t, cv)
			files()
			return
		}
		// The message is as tall as the user drags it.
		var subject, body ui.Element
		size := a.sizeOf(&cv.msgH)
		sp := ui.SplitVertical(size, func() { subject, body = a.commitMessage(t, cv) }, func() {
			ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
				a.commitMeta(t, cv)
				files()
			})
		})
		sp.Reset(cv.fittedMessage()).Style(s.Width(s.Fill), s.Height(s.Fill))
		type measured struct{ subject, body float32 }
		subjectSize, bodySize := subject.Size(), body.Size()
		ui.Watch(func() measured {
			return measured{subjectSize.Get().Height, bodySize.Get().Height}
		}, func(m, _ measured) {
			if m.subject <= 0 {
				// Not laid out yet: the height it had stays till it is.
				return
			}
			cv.subjectH, cv.bodyH = m.subject, max(m.body, 1)
			fit := cv.fittedMessage()
			cv.msgFit = fit
			// A double click on the divider fits the message again.
			sp.Reset(fit)
			if !cv.msgSized {
				size.Set(fit)
			}
		})
		// A drag sets the height, or a double click back to the fitted one:
		// another than the fit stays as the user left it, from commit to
		// commit.
		ui.Watch(size.Get, func(v, _ float32) {
			if cv.msgFit != 0 {
				cv.msgSized = v != cv.msgFit
			}
		})
	})
}

// The widths of a commit and of the list beside it while its patch is
// open, until the user sizes them: the patch takes the rest.
const (
	commitInfoW = 320
	commitListW = 360
)

// patchOpen reports whether a file of the commit is chosen, its patch
// shown.
func (cv *commitView) patchOpen() bool {
	return cv.d != nil && cv.d.Files != nil && cv.file >= 0 && cv.file < cv.d.Files.Len()
}

// listPane is the width listBesideCommit gives the list: *w, or the
// list's own while the commit's patch is open, given way for the commit
// to keep its least; with no commit chosen, the whole room.
func listPane(w float32, cv *commitView, chosen bool) float32 {
	if !chosen && cv.listRoom > 0 {
		return cv.listRoom
	}
	if cv.patchOpen() {
		w = cv.listW
		if w == 0 {
			w = commitListW
		}
	}
	if cv.listRoom <= 0 {
		return w
	}
	// The divider between them is a point wide.
	return max(leastListW, min(w, cv.listRoom-1-commitKeep(cv)))
}

// commitKeep is the least the commit keeps beside the list: with its
// patch open, room for both.
func commitKeep(cv *commitView) float32 {
	if cv.patchOpen() {
		return leastInfoW + 1 + leastPatchW
	}
	return leastPatchW
}

// listBesideCommit splits a list of commits from the commit chosen in it.
// While the commit's patch is open, the list takes a width of its own,
// narrower, which leaves the patch room; it goes back to *w as the patch
// closes. With no commit chosen, the list takes the whole room, its
// messages cut short beside nothing otherwise, and *w waits for one. The
// list is made anew as a commit is chosen or none is: cv.list, which the
// caller keeps, gets back the focus it had.
func (a *App) listBesideCommit(w *float32, reset float32, cv *commitView, chosen func() bool, list, detail func()) ui.Element {
	box := ui.Box()
	boxSize := box.Size()
	ui.Watch(func() float32 { return boxSize.Get().Width }, func(rw, _ float32) {
		if rw > 0 && rw != cv.listRoom {
			// What lays itself out by the list's width, as the history's
			// columns, follows it.
			cv.listRoom = rw
			a.changed()
		}
	})
	box.Children(func() {
		ui.Show(chosen, func() {
			// Read before the list is made in its new place.
			refocus := cv.wholeFocus
			cv.wholeFocus = false
			width := live(a, func() float32 {
				if !cv.patchOpen() {
					return *w
				}
				if cv.listW == 0 {
					return commitListW
				}
				return cv.listW
			})
			size := ui.NewSignal(ui.Untrack(width))
			ui.Watch(size.Get, func(v, _ float32) {
				if cv.patchOpen() {
					cv.listW = v
				} else {
					*w = v
				}
			})
			ui.Watch(width, func(v, _ float32) { size.Set(v) })
			sp := ui.Split(size, list, detail)
			ui.Watch(live(a, cv.patchOpen), func(open, _ bool) {
				if open {
					sp.Reset(commitListW)
				} else {
					sp.Reset(reset)
				}
				sp.Limits(ui.SplitLimits{FirstMin: leastListW, SecondMin: commitKeep(cv)})
			})
			sp.Style(s.Width(s.Fill), s.Height(s.Fill))
			if refocus && cv.list.Valid() {
				// Given once the list is made in its new place.
				cv.list.AutoFocus()
			}
		}, func() {
			col := ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(list)
			ui.Watch(col.FocusWithin, func(v, _ bool) { cv.wholeFocus = v })
			// A row chosen with a click focuses the list and makes it anew
			// at once, before the watch above hears of the focus: it is
			// read as the list goes.
			ui.OnCleanup(func() {
				cv.wholeFocus = ui.Untrack(func() bool { return col.Valid() && col.FocusWithin() })
			})
		})
	})
	return box
}

// commitBodyMax is the most of a body the message shows until the user
// drags it taller; more scrolls.
const commitBodyMax = 160

// messageParts are a commit message's subject and its body, trimmed.
func messageParts(d *session.CommitDetail) (subject, body []byte) {
	subject, body, _ = bytes.Cut(bytes.TrimRight(d.Commit.Message, "\n"), []byte("\n"))
	return subject, bytes.TrimSpace(body)
}

// message returns d's subject and body as shown, and the co-authors its
// trailers name, whose lines the body leaves out: they show as people.
func (cv *commitView) message(d *session.CommitDetail) (subject, body []byte, coAuthors []message.Person) {
	if cv.msgOf != d {
		msg := d.Commit.Message
		var kept []byte
		at := 0
		cv.coAuthors = nil
		for _, tr := range message.Trailers(msg) {
			if p, ok := message.CoAuthor(tr); ok {
				kept = append(kept, msg[at:tr.Start]...)
				at = tr.End
				cv.coAuthors = append(cv.coAuthors, p)
			}
		}
		if at > 0 {
			msg = append(kept, msg[at:]...)
		}
		cv.subject, cv.body, _ = bytes.Cut(bytes.TrimRight(msg, "\n"), []byte("\n"))
		cv.body = bytes.TrimSpace(cv.body)
		cv.msgOf = d
	}
	return cv.subject, cv.body, cv.coAuthors
}

// fittedMessage is the height that shows the subject and the body, or
// commitBodyMax of a longer one.
func (cv *commitView) fittedMessage() float32 {
	return messagePadY + cv.subjectH + spaceS + min(cv.bodyH, commitBodyMax) + spaceS
}

// shownMessage is a commit's subject and body as shown, cleaned of
// control characters, the body reflowed, with the issue references in
// each, for the subject and body (rawSubject, rawBody) and the rules
// (links) they were made of. It holds one message and at most a few
// hundred references of each part, and goes with the view.
type shownMessage struct {
	rawSubject, rawBody []byte
	links               *issuelink.Set
	subject, body       string
	subjectRefs         []issuelink.Match
	bodyRefs            []issuelink.Match
}

// shownMessage is the message of d as shown with the rules links: made
// again only when either changed, as a search of a long message takes
// a while and each part of the view asks for it. The message is
// compared, not the detail, which is handed over again as more of it is
// read.
func (cv *commitView) shownMessage(d *session.CommitDetail, links *issuelink.Set) *shownMessage {
	m := &cv.shown
	subject, body, _ := cv.message(d)
	if m.links == links && m.rawSubject != nil && bytes.Equal(m.rawSubject, subject) && bytes.Equal(m.rawBody, body) {
		return m
	}
	*m = shownMessage{rawSubject: subject, rawBody: body, links: links, subject: redact.Control(string(subject))}
	if m.rawSubject == nil {
		m.rawSubject = []byte{}
	}
	m.subjectRefs = findLinks(links, m.subject)
	if len(body) > 0 {
		m.body = redact.Control(reflowBody(string(body)))
		m.bodyRefs = findLinks(links, m.body)
	}
	return m
}

// commitMessage shows the subject and the body; a body taller than the
// space it has scrolls. It returns the boxes of the subject and of the
// body, none without one, as tall as they are laid out.
func (a *App) commitMessage(t *tab, cv *commitView) (subject, body ui.Element) {
	_, raw, _ := cv.message(cv.d)
	col := ui.Column().Style(s.Padding(messagePadY, insetX, 0, insetX), s.Gap(spaceS), s.Width(s.Fill))
	if len(raw) > 0 {
		col.Style(s.Height(s.Fill))
	}
	// The references are found again as the rules are read.
	links := live(a, func() *issuelink.Set { return t.links.set })
	col.Children(func() {
		// Selected and copied as any text; Copy Message in the row's
		// menu copies the message whole.
		subject = ui.Box().Style(s.Width(s.Fill)).Children(func() {
			ui.DynamicOn(links, func(l *issuelink.Set) {
				m := cv.shownMessage(cv.d, l)
				linkedText(m.subject, m.subjectRefs).Style(s.FontWeight(s.Bold))
			})
		})
		if len(raw) == 0 {
			return
		}
		// The body scrolls in its own box: text past an element's height
		// still draws, over the rows below.
		ui.ScrollView().Style(s.Grow(1), s.Width(s.Fill)).Children(func() {
			body = ui.Box().Style(s.Width(s.Fill)).Children(func() {
				ui.DynamicOn(links, func(l *issuelink.Set) {
					m := cv.shownMessage(cv.d, l)
					linkedText(m.body, m.bodyRefs).Style(s.Width(s.Fill))
				})
			})
		})
	})
	return subject, body
}

// metaLabelW is the width of the labels before what commitMeta shows, so
// that what they label lines up.
const metaLabelW = 84

// metaGap parts a label from what it labels.
const metaGap = spaceL

// metaStackW is the width of the rows under which each label goes above
// what it labels, which then takes the whole width: beside a label, a
// date or a hash would break over lines.
const metaStackW = leastInfoW + metaLabelW + metaGap + 2*insetX

// metaKey is what the rows under the message are made of: the detail,
// what came for it since (metaGen), whether they are narrow, whether the
// repository is trusted, whether pull requests are asked for, and the
// branch checked out, which the refs that contain the commit show apart.
type metaKey struct {
	d                         *session.CommitDetail
	gen                       int
	stacked, restricted, pull bool
	branch                    string
}

// commitMeta shows who made the commit, its id, signature and parents.
func (a *App) commitMeta(t *tab, cv *commitView) {
	meta := ui.Column().Style(s.Padding(spaceM, insetX, spaceL, insetX), s.Gap(spaceM), s.Width(s.Fill))
	// Before the rows are laid out, the width they had for the commit
	// before stands for theirs.
	metaSize := meta.Size()
	width := func() float32 {
		if w := metaSize.Get().Width; w > 0 {
			return w
		}
		return cv.metaW
	}
	ui.Watch(width, func(w, _ float32) { cv.metaW = w })
	meta.Children(func() {
		ui.DynamicOn(live(a, func() metaKey {
			w := width()
			branch := ""
			if h := t.s.State.Head; !h.Detached {
				branch = h.Target
			}
			return metaKey{d: cv.d, gen: cv.metaGen, stacked: w > 0 && w < metaStackW, restricted: t.s.State.Restricted, pull: a.Settings.PullRequests, branch: branch}
		}), func(k metaKey) { a.commitMetaRows(t, cv, k) })
	})
}

// commitMetaRows makes the rows of commitMeta, of k.
func (a *App) commitMetaRows(t *tab, cv *commitView, k metaKey) {
	d, stacked := k.d, k.stacked
	cm := d.Commit
	label := func(text string) {
		l := ui.Text(text).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
		if !stacked {
			l.Style(s.Width(metaLabelW))
		}
	}
	// row puts a label before what it labels, or above it when narrow.
	row := func(text string, align s.Alignment, value func()) {
		if stacked {
			ui.Column().Style(s.Gap(space2XS), s.Width(s.Fill)).Children(func() {
				label(text)
				ui.Row().Style(s.Align(align), s.Width(s.Fill), s.MinWidth(0)).Children(value)
			})
			return
		}
		ui.Row().Style(s.Gap(metaGap), s.Align(align)).Children(func() {
			label(text)
			value()
		})
	}
	// The time goes under the person it is theirs, rather than beside
	// them, where a narrow panel would break it over lines. Wide, the
	// picture goes under the role, for the name to start where the
	// other rows' values do.
	person := func(role string, p object.Signature) {
		when := func() {
			at := signatureTime(p)
			when := zoneTime(at)
			if stacked {
				// Narrow, the offset alone says the zone: the places
				// at it would be cut.
				_, off := at.Zone()
				when = locales.CommitTimeZone(at.Format("2006-01-02 15:04:05"), utcOffset(off))
			}
			ui.Text(when).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).
				Tooltip(func() string { return since(a.clock(), at) })
		}
		name, email := string(p.Name), string(p.Email)
		if stacked {
			row(role, s.Start, func() {
				ui.Row().Style(s.Gap(spaceM), s.Align(s.Center), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
					a.personAvatar(t, name, email, avatarMeta)
					a.personText(t, name, email, true, when)
				})
			})
			return
		}
		ui.Row().Style(s.Gap(metaGap), s.Align(s.Start)).Children(func() {
			ui.Column().Style(s.Gap(spaceS), s.NoShrink(true)).Children(func() {
				label(role)
				a.personAvatar(t, name, email, avatarMeta)
			})
			a.personText(t, name, email, true, when)
		})
	}
	person(locales.CommitAuthor(), cm.Author)
	if _, _, co := cv.message(d); len(co) > 0 {
		row(locales.CommitCoAuthors(len(co)), s.Start, func() {
			ui.Column().Style(s.Gap(spaceS), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
				for _, p := range co {
					a.personLine(t, p.Name, p.Email, avatarSmall, nil)
				}
			})
		})
	}
	if !samePerson(cm.Author, cm.Committer) {
		person(locales.CommitCommitter(), cm.Committer)
	}
	// The people apart from what names the commit.
	ui.Box().Style(s.Height(spaceS))
	row(locales.CommitHashLabel(), s.Center, func() {
		id := hex.EncodeToString(d.OID)
		// Cut in its middle where it does not fit, as a hash is told by
		// its start and its end; it is copied whole.
		ui.Text(id).Style(s.Font("monospace"), s.FontSize(textSmall), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).TruncateMiddle().Tooltip(id).Selectable()
		smallIconButton(glyphs().copy, locales.CommonCopyHash()).Style(s.MarginStart(spaceXS)).OnClick(a.on(func() {
			a.clip = id
		}))
	})
	// The row shows only once the host names a pull request: nothing
	// stands in for it while asking, so nothing moves when it does not.
	if p := cv.pull.Pull; k.pull && cv.pull.Found {
		row(locales.CommitPullRequest(kindName(p.Repo.Kind)), s.Center, func() {
			ui.Row().Style(s.Gap(spaceS), s.Align(s.Center), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
				ui.Link(p.Ref(p.Repo.Kind), p.URL).Style(s.FontSize(textSmall)).Tooltip(redact.Control(p.Title))
				pullState(plainInk(), p.Pull)
			})
		})
	}
	// The commit's own signature, under its hash: the kind of key that
	// made it, then what git made of it.
	if cm.Signed {
		row(locales.CommitSignature(), s.Center, func() {
			ui.Row().Style(s.Gap(spaceS), s.Align(s.Center), s.Shrink(1), s.MinWidth(0)).Children(func() {
				if kind := sigKindName(cm.SigKind); kind != "" {
					ui.Badge(kind).Style(s.FontSize(textCaption), s.NoShrink(true))
				}
				commitSigText(cv, d, k.restricted)
			})
		})
	}
	if enc := string(cm.Encoding); !textenc.IsUTF8(enc) || d.Odd {
		row(locales.CommitEncoding(), s.Start, func() {
			name := redact.Control(enc)
			if textenc.IsUTF8(enc) {
				name = "UTF-8"
			}
			if !d.Odd {
				ui.Text(name).Style(s.FontSize(textSmall))
				return
			}
			ui.Text(locales.CommitEncodingInvalid(name)).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning), s.Shrink(1), s.MinWidth(0))
		})
	}
	if len(d.Parents) > 0 {
		row(locales.CommitParents(len(d.Parents)), s.Start, func() {
			a.commitLinks(t, d.Parents, cv.parentSubjects, locales.CommitGoToParent())
		})
	}
	// Nothing stands in for these while they are read, as for the pull
	// request: a commit no ref contains has neither row.
	rel := cv.rel
	if rel == nil || rel.Err != nil {
		return
	}
	if n := len(rel.Children); n > 0 {
		row(locales.CommitChildren(n), s.Start, func() {
			ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
				a.commitLinks(t, rel.Children[:min(n, shownChildren)], cv.childSubjects, locales.CommitGoToChild())
				if n > shownChildren {
					ui.Text(locales.CommitMoreChildren(n-shownChildren)).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
				}
			})
		})
	}
	if len(rel.Refs) > 0 {
		row(locales.CommitContainedIn(), s.Start, func() {
			ui.Row().Style(s.Gap(spaceS), s.Wrap(true), s.Align(s.Center), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
				shown := min(len(rel.Refs), shownRefs)
				for _, name := range rel.Refs[:shown] {
					refChip(containedLabel(t, name))
				}
				if more := len(rel.Refs) - shown + rel.More; more > 0 {
					ui.Text(locales.CommitMoreRefs(more)).Style(s.FontSize(textCaption), s.TextColor(s.Palette.TextMuted))
				}
			})
		})
	}
}

// shownChildren and shownRefs are the most children and containing refs
// a commit lists; it counts the rest.
const (
	shownChildren = 10
	shownRefs     = 24
)

// loadRelations asks once per commit shown for the refs that contain it
// and its children, then for the subjects of the children it lists.
func (a *App) loadRelations(t *tab, cv *commitView) {
	if cv.relAsked {
		return
	}
	cv.relAsked = true
	id := cv.id
	cv.relCancel = t.s.LoadCommitRelations(id, func(rel session.CommitRelations) {
		if !bytes.Equal(cv.id, id) {
			return
		}
		if reopened(rel.Err) {
			cv.relAsked = false // asked again as shown next
			return
		}
		cv.rel = &rel
		cv.metaGen++
		if n := len(rel.Children); n > 0 {
			cv.childCancel = t.s.LoadSubjects(rel.Children[:min(n, shownChildren)], func(subjects []string) {
				if bytes.Equal(cv.id, id) {
					cv.childSubjects = subjects
					cv.metaGen++
				}
			})
		}
	})
}

// containedLabel is the chip of a ref named in full that contains a
// commit, as the history labels it.
func containedLabel(t *tab, name string) refLabel {
	st := t.s.State
	switch {
	case strings.HasPrefix(name, "refs/heads/"):
		kind := labelBranch
		if name == st.Head.Target && !st.Head.Detached {
			kind = labelCurrent
		}
		return refLabel{strings.TrimPrefix(name, "refs/heads/"), kind}
	case strings.HasPrefix(name, "refs/tags/"):
		return refLabel{strings.TrimPrefix(name, "refs/tags/"), labelTag}
	}
	return refLabel{strings.TrimPrefix(name, "refs/remotes/"), labelRemote}
}

// loadCommitPull asks GitHub or GitLab once per commit shown, when the settings
// turn pull requests on, for the pull request that brought it in.
func (a *App) loadCommitPull(t *tab, cv *commitView, d *session.CommitDetail) {
	if !a.Settings.PullRequests || cv.noPull || cv.pullAsked || a.Runner == nil && a.forgeFind == nil {
		return
	}
	cv.pullAsked, cv.pullWaiting = true, true
	id := cv.id
	subject, _ := messageParts(d)
	cancel := t.s.LoadCommitPull(a.findForge(), id, string(subject), func(res session.CommitPullResult) {
		if !bytes.Equal(cv.id, id) {
			return
		}
		cv.pull, cv.pullWaiting = res, false
		cv.metaGen++
		// A missing gh is the branches view's to say.
		if res.Err != nil && !errors.Is(res.Err, forge.ErrNoCLI) {
			a.forgeNotice(res.Err)
		}
	})
	if cv.pullWaiting {
		cv.pullCancel = cancel
	}
}

// stopPull stops asking for the commit's pull request, so that showing
// it again asks again.
func (cv *commitView) stopPull() {
	if cv.pullWaiting && cv.pullCancel != nil {
		cv.pullCancel()
	}
	if cv.pullWaiting {
		cv.pullAsked, cv.pullWaiting = false, false
	}
	cv.pullCancel = nil
}

// The sizes of the people's pictures: the author's and committer's, a
// co-author's, beside one line, and an author's in a history row.
const (
	avatarMeta  = 28
	avatarSmall = 18
	avatarRow   = 16
)

// personLine shows a person: their picture, their name, which shows the
// history of their commits, their email, and under them what more is
// given.
func (a *App) personLine(t *tab, name, email string, size float32, more func()) {
	ui.Row().Style(s.Gap(spaceM), s.Align(s.Center), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
		a.personAvatar(t, name, email, size)
		a.personText(t, name, email, false, more)
	})
}

// personAvatar is a person's picture, which shows the history of their
// commits.
func (a *App) personAvatar(t *tab, name, email string, size float32) {
	name, email = redact.Control(name), redact.Control(email)
	a.avatar(t, name, email, size).Style(s.Cursor(s.CursorPointer)).Tooltip(locales.CommitShowPersonHistory(name)).OnClick(a.on(func() {
		a.showPersonHistory(t, name, email)
	}))
}

// personText is a person's name, which shows the history of their
// commits, their email, beside the name or under it, and under them what
// more is given.
func (a *App) personText(t *tab, name, email string, emailUnder bool, more func()) {
	name, email = redact.Control(name), redact.Control(email)
	ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
		nameText := func() {
			clickable(ui.Text(name).Style(s.FontSize(textSmall), s.FontWeight(600))).Tooltip(locales.CommitShowPersonHistory(name)).OnClick(a.on(func() {
				a.showPersonHistory(t, name, email)
			}))
		}
		emailText := func() {
			ui.Text(email).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0)).Selectable()
		}
		if emailUnder {
			nameText()
			emailText()
		} else {
			ui.Row().Style(s.Gap(spaceS), s.Wrap(true), s.Align(s.Center)).Children(func() {
				nameText()
				emailText()
			})
		}
		if more != nil {
			more()
		}
	})
}

// showPersonHistory shows the history of the commits the person with
// email authored, through the history's author filter, where it can be
// seen and cleared, under their name. The email in brackets matches it
// whole.
func (a *App) showPersonHistory(t *tab, name, email string) {
	hf := &t.hist.filter
	hf.author = "<" + email + ">"
	hf.person, hf.personAuthor = name, hf.author
	hf.open = true
	t.sel = "history"
	a.applyHistoryFilter(t)
}

// commitLinks lists commits by their short ids and subjects, once read;
// a click goes to one in the history.
func (a *App) commitLinks(t *tab, ids [][]byte, subjects []string, tip string) {
	ui.Column().Style(s.Gap(spaceXS), s.Grow(1), s.Shrink(1), s.MinWidth(0)).Children(func() {
		for i, id := range ids {
			row := ui.Row().Style(s.Gap(spaceS), s.Align(s.Center), s.Width(s.Fill), s.MinWidth(0), s.Cursor(s.CursorPointer)).Focusable().Role(ui.RoleButton).Tooltip(tip).Group()
			row.Children(func() {
				ui.Text(shortID(id)).Style(s.Font("monospace"), s.FontSize(textSmall), s.NoShrink(true),
					s.GroupHover(s.Underline(true), s.UnderlineOffset(3)))
				if i < len(subjects) && subjects[i] != "" {
					ui.Text(redact.Control(subjects[i])).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.Grow(1), s.Shrink(1), s.MinWidth(0))
				}
			})
			row.OnClick(a.on(func() {
				t.sel = "history"
				a.chooseCommit(t, id)
			}))
		}
	})
}

// since says how long before now t was, as words, for a tooltip beside
// the date itself.
func since(now, t time.Time) string {
	d := now.Sub(t)
	switch {
	case d < 60*24*time.Hour:
		return ago(now, t)
	case d < 365*24*time.Hour:
		return locales.TimeMonthsAgo(int(d / (30 * 24 * time.Hour)))
	}
	return locales.TimeYearsAgo(int(d / (365 * 24 * time.Hour)))
}

func signatureTime(p object.Signature) time.Time {
	return time.Unix(p.When, 0).In(time.FixedZone("", int(p.Offset)*60))
}

func samePerson(a, b object.Signature) bool {
	return bytes.Equal(a.Name, b.Name) && bytes.Equal(a.Email, b.Email) && a.When == b.When && a.Offset == b.Offset
}

// sigKindName names the kind of key a signature was made with, "" when
// it is not known.
func sigKindName(k object.SigKind) string {
	switch k {
	case object.SigSSH:
		return locales.CommitSigKind("ssh")
	case object.SigOpenPGP:
		return locales.CommitSigKind("openpgp")
	case object.SigX509:
		return locales.CommitSigKind("x509")
	}
	return ""
}

// commitSigText says what git made of a signed commit's signature.
func commitSigText(cv *commitView, d *session.CommitDetail, restricted bool) {
	switch {
	case restricted:
		ui.Text(locales.CommitSigNotTrusted()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
	case d.Sig.Code == 0 && d.SigErr == nil:
		sigText(plainInk(), nil)
	default:
		r := &cv.sig
		r.st, r.err = d.Sig, d.SigErr
		sigText(plainInk(), r)
	}
}

// patchCopier copies commit d's patch, nil for a merge, which has no one
// patch.
func (a *App) patchCopier(t *tab, d *session.CommitDetail) func() {
	if len(d.Parents) > 1 {
		return nil
	}
	return func() { a.copyPatch(t, d.OID) }
}

// filesShow is what commitFiles shows: the files being read, none, or
// the list of them.
type filesShow int

const (
	filesLoading filesShow = iota
	filesNone
	filesListed
)

// commitFiles lists the files the detail d gives changed under their
// count, following it as more of it is read; onCopy, when not nil, makes
// the count copy their patch, which it stands for.
func (a *App) commitFiles(t *tab, cv *commitView, d func() *session.CommitDetail, onCopy func()) {
	ui.DynamicOn(live(a, func() filesShow {
		switch dd := d(); {
		case dd == nil || dd.Files == nil && !dd.Done:
			return filesLoading
		case dd.Files == nil || dd.Files.Len() == 0:
			return filesNone
		}
		return filesListed
	}), func(k filesShow) {
		switch k {
		case filesLoading:
			loading("")
		case filesNone:
			ui.Text(locales.CommitNoFiles()).Style(s.TextColor(s.Palette.TextMuted), s.Padding(spaceM, insetX))
		default:
			a.commitFileList(t, cv, d, onCopy)
		}
	})
}

// commitFile is a row of a commit's files: its path, as shown (with
// where a rename or copy came from), its status and its lines.
type commitFile struct {
	path, name string
	status     byte
	lines      diff.Lines
}

// commitFileRows are the rows of d's files.
func commitFileRows(d *session.CommitDetail) ([]commitFile, []string) {
	if d == nil || d.Files == nil {
		return nil, nil
	}
	f := d.Files
	rows, paths := make([]commitFile, f.Len()), make([]string, f.Len())
	for i := range rows {
		paths[i] = string(f.Path(i))
		rows[i] = commitFile{path: paths[i], name: commitFileName(f, i), status: f.Status(i), lines: lineAt(d.Lines, i)}
	}
	return rows, paths
}

// commitFileList is commitFiles with files to list.
func (a *App) commitFileList(t *tab, cv *commitView, d func() *session.CommitDetail, onCopy func()) {
	// The rows are made again only for another detail: a commit can
	// change many thousands of files. The list is given them only then
	// too, as given them again it places its rows anew.
	detail := ui.NewMemo(live(a, d))
	var of *session.CommitDetail
	var rows []commitFile
	var paths []string
	read := func() {
		if dd := detail.Get(); dd != of {
			of = dd
			rows, paths = commitFileRows(dd)
		}
	}
	items := func() []commitFile { read(); return rows }
	keys := func() []string { read(); return paths }
	ui.Row().Style(s.Padding(rowPadY, insetX), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
		count := ui.Text(a.text(func() string { read(); return locales.CommitFilesChanged(len(rows)) })).
			Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
		if onCopy != nil {
			clickable(count).Tooltip(locales.CommitCopyPatch()).OnClick(onCopy)
		}
		ui.DynamicOn(live(a, func() diff.Lines {
			if dd := d(); dd != nil {
				return dd.Sum
			}
			return diff.Lines{}
		}), func(l diff.Lines) { lineCounts(int(l.Added), int(l.Deleted)) })
	})
	sel := chosenKey(a, &cv.file, keys)
	var el ui.Element
	// A menu opened on a file is made for the file it was opened on, by
	// then perhaps at another index as the work tree's files changed.
	files := ui.List(items, func(f commitFile) string { return f.path }, func(f commitFile, r ui.ListRow) {
		k := rowInk(r, &el)
		row := ui.Row().Style(s.Padding(rowPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill))
		row.ContextMenu(func(m *ui.Menu) { a.commitFileMenu(m, t, d(), cv.asOf, f.path) })
		row.Children(func() {
			ui.Text(string(f.status)).Style(s.Font("monospace"), s.FontSize(textSmall), s.Width(statusLetterSmallW), s.TextColor(fileStatusColor(k, f.status)))
			fileIcon(f.path, k)
			shown, why := showPath(f.name)
			txt := pathLabel(shown).Style(s.Grow(1))
			if why != "" {
				txt.Style(s.TextColor(k.Warning)).Tooltip(why)
			}
			inkFileLines(k, f.lines)
		})
	}).Select(sel).
		RowLabel(func(f commitFile) string { return fileLabel(fileStatusWord(f.status), f.name, f.lines) }).
		Label(locales.CommitFilesLabel()).Style(s.Grow(1))
	el = files.Element
	cv.filesEl = el
	if cv.filesScroll == nil {
		cv.filesScroll = ui.NewScrollState()
	}
	files.TrackScroll(cv.filesScroll)
	ui.Watch(el.FocusWithin, func(v, _ bool) { cv.filesFocus = v })
}

// commitFileMenu is the menu of the file at path of commit d: copy its
// path, put it back in the work tree as d has it, and what the work
// tree's files offer, its history and blame among them. asOf names d in
// the restore item, "" for "this commit".
func (a *App) commitFileMenu(m *ui.Menu, t *tab, d *session.CommitDetail, asOf string, path string) {
	if d == nil || d.Files == nil {
		return
	}
	f := d.Files
	i := -1
	for j := range f.Len() {
		if string(f.Path(j)) == path {
			i = j
			break
		}
	}
	if i < 0 {
		return
	}
	m.Item(locales.CommitCopyPath()).OnClick(a.on(func() { a.clip = path }))
	// A file the commit deleted has nothing to restore, nor has the work
	// tree compared with.
	if f.Status(i) != 'D' && !d.WorkTree {
		a.restoreFromItem(m, t, path, hex.EncodeToString(d.OID), asOf)
	}
	m.Separator()
	a.fileMenu(m, t, path)
}

func commitFileName(f *diff.Raw, i int) string {
	switch f.Status(i) {
	case 'R', 'C':
		return string(f.OldPath(i)) + " → " + string(f.Path(i))
	}
	return string(f.Path(i))
}

// commitFilePaths are what file i's patch is read for: the old path
// first for a rename or a copy.
func commitFilePaths(f *diff.Raw, i int) []string {
	paths := []string{string(f.Path(i))}
	if st := f.Status(i); st == 'R' || st == 'C' {
		paths = []string{string(f.OldPath(i)), paths[0]}
	}
	return paths
}

func fileStatusWord(st byte) string {
	switch st {
	case 'A', 'D', 'R', 'C', 'T':
		return locales.ChangesState(string(st))
	}
	return locales.ChangesState("M")
}

// fileStatusColor is the color of a file's status letter, a binding for
// s.TextColor, which follows k.
func fileStatusColor(k ink, st byte) func() s.Color {
	switch st {
	case 'A':
		return k.Success
	case 'D':
		return k.Danger
	case 'R', 'C':
		return k.Accent
	}
	return k.Warning
}

// commitPatch shows the patch of the file chosen of the detail d gives,
// reading it as another is chosen.
func (a *App) commitPatch(t *tab, cv *commitView, d func() *session.CommitDetail) {
	a.keep(func() {
		if cv.inView(t) {
			a.readCommitPatch(t, cv, ui.Untrack(d))
		}
	})
	chosen := func() (*session.CommitDetail, bool) {
		dd := d()
		return dd, dd != nil && dd.Files != nil && cv.file >= 0 && cv.file < dd.Files.Len()
	}
	ui.DynamicOn(live(a, func() string {
		if dd, ok := chosen(); ok {
			return commitFileName(dd.Files, cv.file)
		}
		return ""
	}), func(name string) {
		if name == "" {
			emptyPane()
			return
		}
		shown, _ := showPath(name)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				pathLabel(shown).Style(s.FontWeight(s.Bold), s.Grow(1))
				ui.DynamicOn(live(a, func() diff.Lines {
					if dd, ok := chosen(); ok {
						return lineAt(dd.Lines, cv.file)
					}
					return diff.Lines{}
				}), fileLines)
				if !cv.stay {
					closeButton(locales.CommitClosePatch(shown)).OnClick(a.on(func() { cv.file = -1 }))
				}
			})
			a.diffBar(false, func() {
				ui.Button(locales.DiffOpenInTool()).Disabled(a.when(func() bool {
					dd, ok := chosen()
					return t.s.Queue == nil || !ok || len(dd.Parents) == 0
				})).OnClick(a.on(func() {
					dd, ok := chosen()
					if !ok || len(dd.Parents) == 0 {
						return
					}
					to := locales.CompareWorkTree()
					if !dd.WorkTree {
						to = shortID(dd.OID)
					}
					t.s.OpenDiffTool(session.DiffToolRequest{Paths: commitFilePaths(dd.Files, cv.file), From: dd.Parents[0], To: dd.OID, Own: a.ownDiffTool(shortID(dd.Parents[0]), to)}, a.toolDone)
				}))
			})
			patch := func() session.PatchResult { return cv.patch }
			a.pagerNotice(&cv.pager, patch, func() bool { return cv.patchLoading }, nil, func() { cv.loadPatch() })
			a.patchBody(t, &cv.pv, patch, nil)
		})
	})
}

// readCommitPatch reads the patch of d's file chosen into cv when it is
// not the one cv holds, or is read again.
func (a *App) readCommitPatch(t *tab, cv *commitView, d *session.CommitDetail) {
	if d == nil {
		return
	}
	f := d.Files
	if f == nil || cv.file < 0 || cv.file >= f.Len() {
		return
	}
	paths := commitFilePaths(f, cv.file)
	ws := diff.Whitespace(a.diffOpts().ws)
	file := fmt.Sprintf("%x\x00%s\x00%s\x00%d", d.OID, paths[0], paths[len(paths)-1], ws)
	key := file
	if d.WorkTree {
		// Each reading of the work tree reads the patch again; the one
		// shown stays until the new one comes.
		file = fmt.Sprintf("w%x\x00%s\x00%s\x00%d", d.Parents[0], paths[0], paths[len(paths)-1], ws)
		key = fmt.Sprintf("%s\x00%p", file, d)
	}
	if cv.patchFor == key {
		return
	}
	if !strings.HasPrefix(cv.patchFor, file) {
		cv.patch, cv.pager = session.PatchResult{}, patchPager{}
	}
	cv.patchFor = key
	_, oldID := f.Old(cv.file)
	_, newID := f.New(cv.file)
	detail := *d
	var load func()
	load = func() {
		cv.patchLoading = true
		sides := session.Sides{Old: oldID, New: newID, Max: cv.pager.sides()}
		read := func(done func(session.PatchResult)) {
			t.s.CommitPatch(detail, paths, cv.pager.max(), ws, sides, done)
		}
		if detail.WorkTree {
			if cv.workSlot == nil {
				cv.workSlot = new(session.PatchSlot)
			}
			read = func(done func(session.PatchResult)) {
				t.s.WorkTreeComparePatch(cv.workSlot, detail.Parents[0], paths, cv.pager.max(), ws, sides, done)
			}
		}
		read(func(res session.PatchResult) {
			if cv.patchFor != key {
				return
			}
			if reopened(res.Err) {
				// Read again as the view is shown next.
				cv.patchFor, cv.patchLoading = "", false
				return
			}
			cv.patch = res
			a.setPatch(&cv.pv, res)
			if cv.pager.more(res) {
				load()
				return
			}
			cv.patchLoading = false
		})
	}
	cv.loadPatch = load
	load()
}

// sigText shows a verdict on a signature, colored by what it means: one
// that checks from a key git trusts, one that checks from another key,
// and one that does not check.
func sigText(k ink, r *sigResult) {
	if r == nil {
		ui.Text(locales.CommitSigCheckingVerdict()).Style(s.FontSize(textSmall), s.TextColor(k.Muted))
		return
	}
	// Why it was not checked is git's own word, often long: a popover
	// holds it.
	why := func(short, reason string) {
		ui.Row().Style(s.Gap(spaceXS), s.Align(s.Center), s.Shrink(1), s.MinWidth(0)).Children(func() {
			ui.Text(short).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			if reason != "" {
				infoButton(locales.CommitSigWhy(), reason, ui.Untrack(k.Warning))
			}
		})
	}
	if r.err != nil {
		why(locales.CommitSigNotChecked(), errText(r.err))
		return
	}
	if r.st.Code == signature.CannotCheck {
		why(locales.CommitSigCannotCheck(), redact.Shown(r.st.Reason))
		return
	}
	st := r.st
	color := k.Warning
	switch st.Code {
	case signature.Good:
		color = k.Success
	case signature.Bad, signature.Revoked:
		color = k.Danger
	case signature.None:
		color = k.Muted
	}
	ui.Text(verdictText(st)).Style(s.FontSize(textSmall), s.TextColor(color)).Selectable()
}

// verdictText says git's verdict on a signature, naming the signer when
// the checking program did.
func verdictText(st signature.Status) string {
	by := func(anon func() string, named func(string) string) string {
		if st.Signer == "" {
			return anon()
		}
		return named(redact.Control(st.Signer))
	}
	switch st.Code {
	case signature.Good:
		return by(locales.CommitSigGood, locales.CommitSigGoodBy)
	case signature.Bad:
		return by(locales.CommitSigBad, locales.CommitSigBadBy)
	case signature.Untrusted:
		return by(locales.CommitSigUntrusted, locales.CommitSigUntrustedBy)
	case signature.Expired:
		return by(locales.CommitSigExpired, locales.CommitSigExpiredBy)
	case signature.KeyExpired:
		return by(locales.CommitSigExpiredKey, locales.CommitSigExpiredKeyBy)
	case signature.Revoked:
		return by(locales.CommitSigRevoked, locales.CommitSigRevokedBy)
	}
	return locales.CommitSigNone()
}
