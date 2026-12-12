package ui

import (
	"bytes"
	"errors"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/status"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// messageDialog asks for a commit message, to reword a commit or squash
// into it.
type messageDialog struct {
	open          bool
	t             *tab
	title, button string
	message       string
	run           func(msg string) (write.Op, error)
	err           string
}

// rewriteActions are what rewrites commit id of HEAD's history: reword,
// fix up or squash what is staged into it, drop it.
func (a *App) rewriteActions(m *ui.Menu, t *tab, id []byte) {
	ro := t.s.Queue == nil || t.s.Repo == nil
	staged := hasStaged(t.s.State.Status)
	m.Item(locales.RewriteRewordMenu()).Disabled(ro).OnClick(a.on(func() {
		a.withCommit(t, id, func(d session.CommitDetail) {
			rw := t.s.Rewrite(d)
			a.message = messageDialog{open: true, t: t, title: locales.RewriteRewordTitle(shortID(id)), button: locales.RewriteReword(),
				message: string(bytes.TrimRight(d.Commit.Message, "\n")),
				run:     func(msg string) (write.Op, error) { return write.Reword(t.s.Where(), rw, msg, t.s.Seen()) }}
		})
	}))
	m.Item(locales.RewriteFixUpStaged()).Disabled(ro || !staged).OnClick(a.on(func() {
		a.withCommit(t, id, func(d session.CommitDetail) {
			op, err := write.FixupInto(t.s.Where(), t.s.Rewrite(d), "", t.s.Seen())
			a.submitRewrite(t, op, err)
		})
	}))
	// Hidden rather than disabled while read-only, as it always was; every
	// git Ramus runs on can squash, through a rebase before git history.
	if !ro {
		m.Item(locales.RewriteSquashStaged()).Disabled(!staged).OnClick(a.on(func() {
			a.withCommit(t, id, func(d session.CommitDetail) {
				rw := t.s.Rewrite(d)
				a.message = messageDialog{open: true, t: t, title: locales.RewriteSquashIntoTitle(shortID(id)), button: locales.RewriteSquash(),
					message: string(bytes.TrimRight(d.Commit.Message, "\n")),
					run:     func(msg string) (write.Op, error) { return write.FixupInto(t.s.Where(), rw, msg, t.s.Seen()) }}
			})
		}))
	}
	m.Item(locales.RewriteEditHistoryHere()).Disabled(ro).OnClick(a.on(func() { a.editHistory(t, id, nil) }))
	m.Separator()
	m.Item(locales.RewriteDropCommit()).Disabled(ro).Danger().OnClick(a.on(func() {
		a.withCommit(t, id, func(d session.CommitDetail) {
			op, err := write.DropCommit(t.s.Where(), t.s.Rewrite(d), t.s.Seen())
			if err != nil {
				a.tell(t, errText(err))
				return
			}
			subject, _, _ := bytes.Cut(d.Commit.Message, []byte("\n"))
			a.confirm = confirmState{
				open:    true,
				title:   locales.RewriteDropTitle(shortID(id)),
				message: locales.RewriteDropMessage(string(subject)),
				button:  locales.RewriteDrop(),
				run:     func() { a.submitRewrite(t, op, nil) },
			}
		})
	}))
}

// hasStaged reports whether st has a change staged; it stops at the
// first.
func hasStaged(st *status.Status) bool {
	if st == nil {
		return false
	}
	for i := range st.Len() {
		switch st.Kind(i) {
		case status.Changed, status.Renamed:
			if x, _ := st.XY(i); x != '.' {
				return true
			}
		}
	}
	return false
}

// withCommit reads commit id, kept from the view most often, and hands it
// to fn once whole.
func (a *App) withCommit(t *tab, id []byte, fn func(session.CommitDetail)) {
	t.s.LoadCommit(id, func(d session.CommitDetail) {
		switch {
		case d.Err != nil:
			a.tell(t, errText(d.Err))
		case d.Done:
			fn(d)
		}
	})
}

func (a *App) messageView() {
	d := &a.message
	a.modal(&d.open, func(ui.Element) {
		if d.t == nil {
			return
		}
		msg := field(a, &d.message)
		dialogBox().Style(s.Width(dialogMedium)).Children(func() {
			ui.Text(d.title).Style(s.FontWeight(s.Bold))
			ui.TextArea(msg).Lines(4, 14).Label(locales.CommonMessage()).AutoFocus().Style(s.Width(s.Fill))
			ui.Show(a.when(func() bool { return d.err != "" }), func() {
				ui.Text(a.text(func() string { return d.err })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger)).Selectable()
			})
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() { d.open = false }))
				ui.PrimaryButton(d.button).Disabled(func() bool { return len(bytes.TrimSpace([]byte(msg.Get()))) == 0 }).OnClick(a.on(func() {
					op, err := d.run(d.message + "\n")
					if err != nil {
						if errors.Is(err, write.ErrNeedsNewerGit) {
							err = errors.New(locales.RewriteNeedsNewerGit())
						}
						d.err = errText(err)
						return
					}
					d.open = false
					a.submitRewrite(d.t, op, nil)
				}))
			})
		})
	})
}

// forcePush offers to force a branch that a rewrite left apart from what
// was pushed.
type forcePush struct {
	branch, upstream string
}

// submitRewrite runs a write that rewrites history, and offers a force
// push when it rewrote commits already pushed.
func (a *App) submitRewrite(t *tab, op write.Op, err error) {
	if err != nil {
		a.notice = errText(err)
		return
	}
	seen := t.s.Seen()
	j, err := t.s.Submit(op)
	if err != nil {
		a.notice = errText(err)
		return
	}
	t.s.Then(j, func(err error) {
		if err == nil {
			a.checkPushed(t, seen)
		}
	})
}

// checkPushed offers a force push when the branch seen no longer holds
// what its upstream got from it.
func (a *App) checkPushed(t *tab, seen write.Seen) {
	t.s.PushedRewrite(seen.Branch, seen.Head, func(up string) {
		t.forcePush = forcePush{branch: seen.Branch, upstream: up}
	})
}

// forcePushOffer is the offer, while HEAD is on the branch rewritten.
func (a *App) forcePushOffer(t *tab) {
	a.keep(func() {
		if fp := t.forcePush; fp.upstream != "" {
			if h := t.s.State.Head; h.Detached || h.Target != fp.branch {
				t.forcePush = forcePush{}
			}
		}
	})
	ui.DynamicOn(live(a, func() forcePush { return t.forcePush }), func(fp forcePush) {
		if fp.upstream == "" {
			return
		}
		ui.Row().Style(s.Padding(bannerPadY, insetX), s.Gap(spaceL), s.Align(s.Center), s.Background(s.Palette.Surface), s.Width(s.Fill)).Children(func() {
			ui.Text(locales.RewritePushedOffer(redact.Control(strings.TrimPrefix(fp.branch, "refs/heads/")), redact.Control(fp.upstream))).Style(s.Grow(1))
			ui.Button(locales.RewriteNotNow()).OnClick(a.on(func() { t.forcePush = forcePush{} }))
			// It overwrites the upstream, so it asks first, as Force Push
			// with Lease does from the sync button.
			ui.Button(locales.RewriteForcePush()).Disabled(a.when(func() bool { return t.s.Queue == nil })).OnClick(a.on(func() {
				a.confirm = confirmState{open: true, title: locales.RefsForcePushTitle(redact.Control(fp.upstream)),
					message: locales.RefsForcePushMessage(), button: locales.RefsForcePush(),
					run: func() {
						t.forcePush = forcePush{}
						// git pushes the branch HEAD is on as it runs: only
						// the branch the offer named, still checked out.
						if h := t.s.State.Head; h.Detached || h.Target != fp.branch {
							a.notice = locales.RewriteForcePushMoved(redact.Control(strings.TrimPrefix(fp.branch, "refs/heads/")))
							return
						}
						a.submit(t, write.Push(t.s.Where(), write.PushOptions{ForceWithLease: true, Branch: fp.branch}), nil)
					}}
			}))
		})
	})
}
