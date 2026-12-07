package ui

import (
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/repo"
	"ramus/internal/git/write"
	"ramus/locales"
)

// worktreeDialog makes a worktree of a branch: a local one checked out
// there, or a remote one with a new local branch tracking it.
type worktreeDialog struct {
	open bool
	t    *tab
	// branch is the full name of the branch the worktree is for.
	branch string
	remote bool
	// fresh makes the worktree of a new branch started at HEAD, named by
	// name, and follows the branch's name with the folder's until the
	// folder is edited; autoPath is the folder as last suggested.
	fresh    bool
	autoPath string
	// name is the new branch's, for a remote branch.
	name, path string
	openTab    bool
	err        string
}

// worktreeRemoval is the dialog removing a worktree.
type worktreeRemoval struct {
	open bool
	t    *tab
	wt   repo.Worktree
	// withBranch also deletes the branch checked out there; force removes
	// it with changes or untracked files.
	withBranch, force bool
}

// worktreeLock asks why a worktree is locked.
type worktreeLock struct {
	open   bool
	t      *tab
	path   string
	reason string
}

// openAddWorktree starts the dialog for branch, a full ref name.
func (a *App) openAddWorktree(t *tab, branch string) {
	d := worktreeDialog{open: true, t: t, branch: branch, openTab: true}
	short := strings.TrimPrefix(branch, "refs/heads/")
	if rest, ok := strings.CutPrefix(branch, "refs/remotes/"); ok {
		d.remote = true
		// origin/topic makes topic.
		_, short, _ = strings.Cut(rest, "/")
		d.name = short
	}
	d.path = worktreePath(t, short)
	a.worktreeUI = d
}

// openNewWorktree starts the dialog for a worktree of a new branch.
func (a *App) openNewWorktree(t *tab) {
	d := worktreeDialog{open: true, t: t, fresh: true, openTab: true}
	d.path = worktreePath(t, "")
	d.autoPath = d.path
	a.worktreeUI = d
}

// worktreePath is the folder suggested for a worktree of branch: beside
// the main one, named after both.
func worktreePath(t *tab, branch string) string {
	main := t.s.Path
	if wts := t.s.State.Worktrees; len(wts) > 0 && !wts[0].Bare {
		main = wts[0].Path
	}
	name := strings.NewReplacer("/", "-", `\`, "-").Replace(branch)
	if name == "" {
		return filepath.Join(filepath.Dir(main), filepath.Base(main)+"-")
	}
	return filepath.Join(filepath.Dir(main), filepath.Base(main)+"-"+name)
}

func (a *App) worktreeView() {
	d := &a.worktreeUI
	a.modal(&d.open, func(ui.Element) {
		if d.t == nil {
			return
		}
		short := strings.TrimPrefix(strings.TrimPrefix(d.branch, "refs/heads/"), "refs/remotes/")
		a.keep(func() {
			if d.fresh && d.path == d.autoPath {
				d.autoPath = worktreePath(d.t, strings.TrimSpace(d.name))
				d.path = d.autoPath
			}
		})
		named := d.remote || d.fresh
		ready := func() bool {
			return strings.TrimSpace(d.path) != "" && (!named || strings.TrimSpace(d.name) != "")
		}
		create := func() {
			if ready() {
				a.addWorktree(d)
			}
		}
		dialogBox().Style(s.Width(dialogMedium)).Children(func() {
			title := locales.WorktreeNewTitle(redact.Control(short))
			if d.fresh {
				title = locales.WorktreeNewBranchTitle()
			}
			ui.Text(title).Style(s.FontWeight(s.Bold))
			if named {
				ui.TextInput(field(a, &d.name)).Placeholder(locales.CommonBranchName()).OnSubmit(a.on(create)).
					Label(locales.CommonNewBranch()).AutoFocus().Style(s.Width(s.Fill))
			}
			ui.Row().Style(s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				p := ui.TextInput(field(a, &d.path)).Placeholder(locales.CommonFolder()).OnSubmit(a.on(create)).
					Label(locales.CommonFolder()).Style(s.Grow(1))
				if !named {
					p.AutoFocus()
				}
				if a.PickFolder != nil {
					ui.Button(locales.CommonChoose()).OnClick(a.on(func() { a.pickWorktreeParent(d) }))
				}
			})
			ui.Checkbox(field(a, &d.openTab), locales.WorktreeOpenTab())
			ui.Show(a.when(func() bool { return d.err != "" }), func() {
				ui.Text(a.text(func() string { return d.err })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger)).Selectable()
			})
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() { d.open = false }))
				ui.PrimaryButton(locales.CommonCreate()).Disabled(a.when(func() bool { return !ready() })).OnClick(a.on(create))
			})
		})
	})
}

// pickWorktreeParent asks for the folder to put the worktree in, keeping
// the worktree's own folder name.
func (a *App) pickWorktreeParent(d *worktreeDialog) {
	pick, update := a.PickFolder, a.Update
	a.goWork(nil, func() {
		p, err := pick(locales.WorktreePickFolder())
		update(func() {
			switch {
			case err != nil:
				d.err = errText(err)
			case p != "":
				d.path = filepath.Join(p, filepath.Base(strings.TrimSpace(d.path)))
			}
		})
	})
}

func (a *App) addWorktree(d *worktreeDialog) {
	t := d.t
	path := strings.TrimSpace(d.path)
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	o := write.WorktreeOptions{Path: path, Branch: d.branch}
	switch {
	case d.fresh:
		o = write.WorktreeOptions{Path: path, NewBranch: strings.TrimSpace(d.name)}
	case d.remote:
		o = write.WorktreeOptions{Path: path, NewBranch: strings.TrimSpace(d.name), Start: d.branch, Track: true}
	}
	op, err := write.AddWorktree(t.s.Where(), o)
	var j *write.Job
	if err == nil {
		j, err = t.s.Submit(op)
	}
	if err != nil {
		d.err = errText(err)
		return
	}
	d.open = false
	if d.openTab {
		t.s.Then(j, func(err error) {
			if err == nil {
				a.Open(path)
			}
		})
	}
}

// worktreeLabel is how the sidebar lists w.
func worktreeLabel(w repo.Worktree) string {
	head, state := "none", "none"
	switch {
	case w.Branch != "":
		head = "branch"
	case w.Detached:
		head = "detached"
	}
	switch {
	case w.Prunable:
		state = "missing"
	case w.Locked:
		state = "locked"
	}
	return redact.Control(locales.WorktreeLabel(filepath.Base(w.Path), head, strings.TrimPrefix(w.Branch, "refs/heads/"), state))
}

// worktreeMenu is what can be done with worktree w from the sidebar. The
// first is the main one, which git never removes.
func (a *App) worktreeMenu(it ui.Element, t *tab, w repo.Worktree, main bool) {
	it.ContextMenu(func(m *ui.Menu) { a.worktreeItems(m, t, w, main, a.on) })
}

// worktreeItems fills the menu of worktree w, in the sidebar or the
// worktree panel; on makes the handler of what an item does, a.on, or
// that with what the menu's place does besides, as the panel closing.
func (a *App) worktreeItems(m *ui.Menu, t *tab, w repo.Worktree, main bool, on func(func()) func()) {
	ro := t.s.Queue == nil
	m.Item(locales.WorktreeOpenInNewTab()).Disabled(w.Current || w.Prunable).OnClick(on(func() { a.openWorktree(t, w) }))
	if a.NewWindow != nil {
		m.Item(locales.WorktreeOpenInNewWindow()).Disabled(w.Current || w.Prunable).OnClick(on(func() { a.NewWindow([]string{w.Path}) }))
	}
	m.Item(locales.WorktreeCopyPath()).OnClick(on(func() { a.clip = w.Path }))
	if w.Locked {
		m.Item(locales.WorktreeUnlock()).Disabled(ro).OnClick(on(func() { a.submit(t, write.UnlockWorktree(t.s.Where(), w.Path), nil) }))
	} else {
		m.Item(locales.WorktreeLockEllipsis()).Disabled(ro || main).OnClick(on(func() { a.worktreeLockUI = worktreeLock{open: true, t: t, path: w.Path} }))
	}
	if w.Prunable {
		m.Item(locales.WorktreePruneEllipsis()).Disabled(ro || w.Locked).OnClick(on(func() { a.askPrune(t, w) }))
	} else {
		m.Item(locales.WorktreeRemoveEllipsis()).Disabled(ro || main || w.Current || w.Locked).Danger().
			OnClick(on(func() { a.worktreeRemoveUI = worktreeRemoval{open: true, t: t, wt: w} }))
	}
}

// askPrune offers to forget a worktree whose folder is gone, which is
// what opening it would otherwise fail on.
func (a *App) askPrune(t *tab, w repo.Worktree) {
	title := locales.WorktreeMissingTitle(filepath.Base(w.Path))
	msg := locales.WorktreeGoneMessage(w.Path)
	if w.Locked {
		msg = locales.WorktreeGoneLockedMessage(w.Path)
		if w.LockReason != "" {
			msg = locales.WorktreeGoneLockedReasonMessage(w.Path, w.LockReason)
		}
		a.confirm = confirmState{open: true, title: title, message: msg, button: locales.WorktreeUnlock(), safe: true,
			run: func() { a.submit(t, write.UnlockWorktree(t.s.Where(), w.Path), nil) }}
		return
	}
	a.confirm = confirmState{open: true, title: title, message: msg, button: locales.WorktreePrune(), safe: true,
		run: func() { a.submit(t, write.PruneWorktrees(t.s.Where()), nil) }}
}

func (a *App) worktreeRemoveView() {
	d := &a.worktreeRemoveUI
	a.modal(&d.open, func(ui.Element) {
		if d.t == nil {
			return
		}
		branch := strings.TrimPrefix(d.wt.Branch, "refs/heads/")
		dialogBox().Style(s.Width(dialogNarrow)).Children(func() {
			ui.Text(locales.WorktreeRemoveTitle(filepath.Base(d.wt.Path))).Style(s.FontWeight(s.Bold))
			ui.Text(locales.WorktreeRemoveFolder(d.wt.Path)).Selectable()
			if branch != "" {
				ui.Checkbox(field(a, &d.withBranch), locales.WorktreeAlsoDeleteBranch(redact.Control(branch)))
			}
			ui.Checkbox(field(a, &d.force), locales.WorktreeRemoveForce())
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				// The destructive choice is never the default one: Enter
				// must not delete a folder, least of all with force on.
				ui.Button(locales.CommonRemove()).OnClick(a.on(func() {
					d.open = false
					a.removeWorktree(d)
				}))
				ui.PrimaryButton(locales.CommonCancel()).OnClick(a.on(func() { d.open = false }))
			})
		})
	})
}

// removeWorktree removes the worktree, then, once it is gone, its branch
// when asked; the branch delete is backed up and undone on its own.
func (a *App) removeWorktree(d *worktreeRemoval) {
	t, w := d.t, d.t.s.Where()
	j, err := t.s.Submit(write.RemoveWorktree(w, d.wt.Path, d.force))
	if err != nil {
		a.notice = errText(err)
		return
	}
	if d.withBranch && d.wt.Branch != "" {
		branch, head := d.wt.Branch, d.wt.Head
		// Once the worktree went: before, the delete fails too, and its
		// error hides the one that says why.
		t.s.Then(j, func(err error) {
			if err == nil {
				a.submit(t, write.DeleteBranch(w, branch, head, true, "", t.s.Seen()), nil)
			}
		})
	}
}

func (a *App) worktreeLockView() {
	d := &a.worktreeLockUI
	a.modal(&d.open, func(ui.Element) {
		if d.t == nil {
			return
		}
		lock := func() {
			d.open = false
			a.submit(d.t, write.LockWorktree(d.t.s.Where(), d.path, d.reason), nil)
		}
		dialogBox().Style(s.Width(dialogNarrow)).Children(func() {
			ui.Text(locales.WorktreeLockTitle(filepath.Base(d.path))).Style(s.FontWeight(s.Bold))
			ui.TextInput(field(a, &d.reason)).Placeholder(locales.WorktreeReasonPlaceholder()).OnSubmit(a.on(lock)).
				Label(locales.WorktreeReason()).AutoFocus().Style(s.Width(s.Fill))
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() { d.open = false }))
				ui.PrimaryButton(locales.WorktreeLock()).OnClick(a.on(lock))
			})
		})
	})
}
