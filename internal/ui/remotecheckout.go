package ui

import (
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// remoteCheckout is the dialog for checking out a remote branch whose
// name a local branch already has: switch to that one, bring it up to
// the remote one, or make another.
type remoteCheckout struct {
	open bool
	t    *tab
	// remote is the remote branch's full name; local the branch of the
	// same name.
	remote string
	local  session.BranchInfo
	// unread is set while the branches' details, which say how local
	// stands to remote, are read; early on a dialog opened before then,
	// which keeps the shape it opened with as they land.
	unread, early bool
	// other is the name of a new branch to make instead.
	other string
	err   string
}

// elsewhere is the dialog for a branch checked out in another worktree,
// which git will not check out here too.
type elsewhere struct {
	open           bool
	branch, folder string
}

// localName is the branch a remote branch is checked out as:
// origin/topic/x makes topic/x.
func localName(remote string) string {
	_, name, _ := strings.Cut(strings.TrimPrefix(remote, "refs/remotes/"), "/")
	return name
}

// checkOutRemote checks out remote branch remote as a local branch of
// its name, asking first when one already exists.
func (a *App) checkOutRemote(t *tab, remote string) {
	name := localName(remote)
	ref := "refs/heads/" + name
	var local *session.BranchInfo
	unread := false
	if info := t.refs.info; info != nil {
		for i, b := range info.Branches {
			if b.Name == ref {
				local = &info.Branches[i]
			}
		}
	} else if slices.Contains(t.s.LocalBranches(), ref) {
		// Its upstream, its counts and its worktree come with the details:
		// the dialog waits for them before it offers a reset.
		local, unread = &session.BranchInfo{Name: ref}, true
		a.loadRefs(t)
	}
	switch {
	case local == nil:
		op, err := write.CheckoutRemote(t.s.Where(), remote, name, "", false, write.CarryChanges, t.s.Seen())
		a.submit(t, op, err)
	case local.Worktree != "":
		a.elsewhereUI = elsewhere{open: true, branch: ref, folder: local.Worktree}
	default:
		a.remoteUI = remoteCheckout{open: true, t: t, remote: remote, local: *local, unread: unread, early: unread,
			other: strings.ReplaceAll(strings.TrimPrefix(remote, "refs/remotes/"), "/", "-")}
	}
}

// relation says where the local branch stands to the remote one.
func (d *remoteCheckout) relation() (text string, ff, behind bool) {
	short := strings.TrimPrefix(d.remote, "refs/remotes/")
	name := strings.TrimPrefix(d.local.Name, "refs/heads/")
	b := d.local
	switch {
	case d.unread:
		return locales.RemoteCheckoutReading(name, short), false, false
	case b.Worktree != "":
		// Only a dialog opened before the details were read gets here: one
		// opened after explains the other worktree instead.
		return locales.RemoteCheckoutElsewhereMessage(b.Worktree), false, false
	case b.Upstream != d.remote:
		return locales.RemoteCheckoutNotTracking(name, short), false, true
	case b.Ahead == 0 && b.Behind == 0:
		return locales.RemoteCheckoutSame(name, short), false, false
	case b.Ahead == 0:
		return locales.RemoteCheckoutBehind(b.Behind, name, short), true, true
	case b.Behind == 0:
		return locales.RemoteCheckoutAhead(b.Ahead, name, short), false, false
	}
	return locales.RemoteCheckoutDiverged(name, short, b.Ahead, b.Behind), false, true
}

func (a *App) remoteCheckoutView() {
	d := &a.remoteUI
	a.modal(&d.open, func(ui.Element) {
		t := d.t
		if t == nil {
			return
		}
		a.keep(func() {
			if d.open && d.unread {
				a.readLocal(d)
			}
		})
		name := strings.TrimPrefix(d.local.Name, "refs/heads/")
		short := strings.TrimPrefix(d.remote, "refs/remotes/")
		_, ff, behind := d.relation()
		current := func() bool { return !t.s.State.Head.Detached && t.s.State.Head.Target == d.local.Name }
		canSwitch := func() bool { return true }
		canReset := func() bool { return !d.unread }
		if d.early {
			// Opened before the details were read, the dialog was laid out as
			// for a branch that does not track the remote one, all it could
			// say then; it keeps that shape as they land, so that nothing moves
			// under the pointer. A fast-forward is a reset too, and takes the
			// Reset button; what git would refuse, for a branch checked out in
			// another worktree, is disabled.
			canSwitch = func() bool { return d.local.Worktree == "" }
			canReset = func() bool {
				_, _, behind := d.relation()
				return !d.unread && behind
			}
			ff, behind = false, true
		}
		submit := func(op write.Op, err error) {
			if err == nil {
				_, err = t.s.Submit(op)
			}
			if err != nil {
				d.err = errText(err)
				return
			}
			d.open = false
		}
		reset := func() {
			submit(write.CheckoutRemote(t.s.Where(), d.remote, name, d.local.Commit, true, write.CarryChanges, t.s.Seen()))
		}
		asNew := func() {
			if strings.TrimSpace(d.other) != "" {
				submit(write.CheckoutRemote(t.s.Where(), d.remote, strings.TrimSpace(d.other), "", false, write.CarryChanges, t.s.Seen()))
			}
		}
		dialogBox().Style(s.Width(dialogNarrow)).Children(func() {
			ui.Text(locales.RemoteCheckoutExists(redact.Control(name))).Style(s.FontWeight(s.Bold))
			if d.early {
				inRoomOf(redact.Control(locales.RemoteCheckoutNotTracking(name, short)), live(a, func() []string {
					text, _, _ := d.relation()
					texts := []string{redact.Control(text)}
					if d.local.Worktree != "" {
						texts = append(texts, locales.RemoteCheckoutElsewhereTitle(redact.Control(name)))
					}
					return texts
				}))
			} else {
				ui.Text(a.text(func() string {
					text, _, _ := d.relation()
					return redact.Control(text)
				})).Selectable()
			}
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Show(a.when(func() bool { return !current() }), func() {
					nameButton(locales.RemoteCheckoutSwitch(redact.Control(name))).Disabled(a.when(func() bool { return !canSwitch() })).
						OnClick(a.on(func() { submit(write.Switch(t.s.Where(), d.local.Name, t.s.Seen()), nil) }))
				})
				switch {
				case ff:
					ui.PrimaryButton(locales.RemoteCheckoutFastForward()).OnClick(a.on(reset))
				case behind:
					nameButton(locales.RemoteCheckoutReset(redact.Control(short))).Disabled(a.when(func() bool { return !canReset() })).
						OnClick(a.on(reset))
				}
			})
			if behind && !ff {
				ui.Text(locales.RemoteCheckoutResetNote(redact.Control(name))).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
			}
			ui.Row().Style(s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				ui.TextInput(field(a, &d.other)).Placeholder(locales.CommonNewBranch()).OnSubmit(a.on(asNew)).
					Label(locales.CommonNewBranch()).Style(s.Grow(1))
				ui.Button(locales.RemoteCheckoutAsNew()).Disabled(a.when(func() bool { return strings.TrimSpace(d.other) == "" })).
					OnClick(a.on(asNew))
			})
			ui.Show(a.when(func() bool { return d.err != "" }), func() {
				ui.Text(a.text(func() string { return d.err })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger)).Selectable()
			})
			ui.Row().Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() { d.open = false }))
			})
		})
	})
}

// inRoomOf shows the first of texts whose lines fit in the lines room
// takes in the dialog, or else the last cut to them, in the room room
// takes: what was laid out stays where it was whatever is said. texts
// is followed as it changes.
func inRoomOf(room string, texts func() []string) {
	c := ui.Current()
	lines := func(str string) int {
		return max(1, len(ui.ShapeText(str, s.FontSize(c.Theme().FontSize), dialogNarrow).Lines))
	}
	n := ui.NewMemo(func() int { return lines(room) })
	ui.Column().Children(func() {
		ui.Text(room).Style(s.Invisible(true))
		ui.Text(func() string {
			ts := texts()
			for _, str := range ts {
				if lines(str) <= n.Get() {
					return str
				}
			}
			return ts[len(ts)-1]
		}).Selectable().Style(s.MaxLines(n.Get), s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0))
	})
}

// readLocal fills the local branch of d once the branches' details are
// read.
func (a *App) readLocal(d *remoteCheckout) {
	t := d.t
	info := t.refs.info
	if info == nil {
		a.loadRefs(t)
		return
	}
	d.unread = false
	for _, b := range info.Branches {
		if b.Name == d.local.Name {
			d.local = b
		}
	}
}

func (a *App) elsewhereView() {
	d := &a.elsewhereUI
	a.modal(&d.open, func(ui.Element) {
		name := strings.TrimPrefix(d.branch, "refs/heads/")
		folder := d.folder
		dialogBox().Style(s.Width(dialogNarrow)).Children(func() {
			ui.Text(locales.RemoteCheckoutElsewhereTitle(redact.Control(name))).Style(s.FontWeight(s.Bold))
			ui.Text(locales.RemoteCheckoutElsewhereMessage(folder)).Selectable()
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() { d.open = false }))
				primaryNameButton(locales.RemoteCheckoutOpen(filepath.Base(folder))).OnClick(a.on(func() {
					d.open = false
					a.Open(folder)
				}))
			})
		})
	})
}
