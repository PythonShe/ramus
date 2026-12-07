package ui

import (
	"encoding/hex"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/actions"
	"ramus/internal/git/pathsafe"
	"ramus/internal/session"
	"ramus/internal/settings"
	"ramus/internal/tools"
	"ramus/locales"
)

type promptState struct {
	open      bool
	tab       *tab
	action    settings.Action
	vars      actions.Vars
	questions []string
	answers   []string
}

// varsFor is what an action started in t runs on.
func varsFor(t *tab) actions.Vars {
	st := t.s.State
	v := actions.Vars{Branch: strings.TrimPrefix(st.Head.Target, "refs/heads/"), Commit: hex.EncodeToString(st.Head.OID)}
	if r := t.s.Repo; r != nil {
		v.Repo = r.WorkTree
	}
	return v
}

// startAction asks the action's questions, if any, then runs it.
func (a *App) startAction(t *tab, act settings.Action, v actions.Vars) {
	qs := actions.Prompts(act.Command)
	if len(qs) == 0 {
		a.runAction(t, act, v, nil)
		return
	}
	a.prompt = promptState{open: true, tab: t, action: act, vars: v, questions: qs, answers: make([]string, len(qs))}
}

func (a *App) runAction(t *tab, act settings.Action, v actions.Vars, answers map[string]string) {
	argv, err := actions.Expand(act.Command, v, answers)
	if err != nil {
		a.notice = locales.ActionsError(act.Name, errText(err))
		return
	}
	t.s.RunActionShown(act.Name, actions.Shown(act.Command, v), argv)
	t.sel = "log"
	t.logChosen = 0 // newest first
}

func (a *App) promptView() {
	p := &a.prompt
	if !p.open {
		return
	}
	run := false
	a.modal(&p.open, func() {
		dialogBox().Style(style.Width(dialogNarrow)).Children(func() {
			ui.Text(p.action.Name).Style(style.FontWeight(style.Bold))
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for i, q := range p.questions {
				ui.Field(q, func() {
					// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep p.answers[i] in a *ui.Signal and pass it
					in := ui.TextInput(&p.answers[i]).Label(q)
					if i == 0 {
						in.AutoFocus()
					}
					// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
					if in.Submitted() && i == len(p.questions)-1 {
						run = true
					}
				})
			}
			ui.Row().Style(style.Gap(spaceM), style.Justify(style.End)).Children(func() {
				// TODO(mygo 1.0): this handler changes p.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.CommonCancel()).OnClick(func() {
					p.open = false
				})
				// TODO(mygo 1.0): this handler changes run, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.PrimaryButton(locales.ActionsRun()).OnClick(func() {
					run = true
				})
			})
		})
	})
	if run && p.open {
		answers := map[string]string{}
		for i, q := range p.questions {
			answers[q] = p.answers[i]
		}
		p.open = false
		if p.tab != nil {
			a.runAction(p.tab, p.action, p.vars, answers)
		}
	}
}

// editor is the tool t's files open in: the one chosen for the
// repository, else the user's own, else the first found.
func (a *App) editor(t *tab) (tools.Tool, bool) {
	if name := t.prefs.editor; name != "" {
		for _, tl := range a.palette.tools {
			if tl.Kind == tools.Editor && tl.Name == name {
				return tl, true
			}
		}
	}
	for _, tl := range a.palette.tools {
		if tl.Kind == tools.Editor {
			return tl, true
		}
	}
	return tools.Tool{}, false
}

// editorMenu chooses the editor a repository's files open in.
func (a *App) editorMenu(m *ui.Menu, t *tab, act *func()) {
	var eds []string
	for _, tl := range a.palette.tools {
		if tl.Kind == tools.Editor && !slices.Contains(eds, tl.Name) {
			eds = append(eds, tl.Name)
		}
	}
	if len(eds) < 2 {
		return
	}
	a.loadRefPrefs(t) // a tab never shown has not read them
	path, cur := t.s.Path, t.prefs.editor
	if !slices.Contains(eds, cur) {
		cur = ""
	}
	m.Submenu(locales.ActionsOpenFilesIn(), func(sub *ui.Menu) {
		if sub.Item(locales.ActionsDefaultEditor(toolName(eds[0]))).Checked(cur == "").Chosen() {
			*act = func() { a.setEditor(path, "") }
		}
		sub.Separator()
		for _, name := range eds {
			if sub.Item(toolName(name)).Checked(cur == name).Chosen() {
				*act = func() { a.setEditor(path, name) }
			}
		}
	})
}

// fileMenu is the context menu of a changed file. Each choice checks
// the path first, off the main thread: a path from git may lead out of
// the work tree through a symlink, and nothing is opened there.
func (a *App) fileMenu(m *ui.Menu, t *tab, rel string, act *func()) {
	root := ""
	if r := t.s.Repo; r != nil {
		root = r.WorkTree
	}
	withPath := func(fn func(abs string) error) func() {
		update := a.Update
		return func() {
			a.goWork(t, func() {
				abs, err := pathsafe.Target(root, rel)
				if err == nil {
					err = fn(abs)
				}
				if err != nil {
					update(func() { a.tell(t, errText(err)) })
				}
			})
		}
	}
	if m.Item(locales.ActionsShowFileHistory()).Disabled(root == "").Chosen() {
		*act = func() { a.showFile(t, rel, false) }
	}
	if m.Item(locales.ActionsBlame()).Disabled(root == "").Chosen() {
		*act = func() { a.showFile(t, rel, true) }
	}
	ed, ok := a.editor(t)
	if m.Item(locales.ActionsOpenInEditor()).Disabled(!ok || root == "").Chosen() {
		*act = withPath(func(abs string) error { return ed.Open(abs, 0) })
	}
	if m.Item(locales.ActionsReveal()).Disabled(root == "").Chosen() {
		*act = withPath(tools.Reveal)
	}
	var mine []settings.Action
	for _, x := range a.Settings.Actions {
		if x.On == "file" {
			mine = append(mine, x)
		}
	}
	if len(mine) > 0 {
		m.Separator()
		for _, x := range mine {
			if m.Item(x.Name).Disabled(root == "").Chosen() {
				x, update := x, a.Update
				*act = withPath(func(abs string) error {
					update(func() {
						v := varsFor(t)
						v.File = abs
						a.startAction(t, x, v)
					})
					return nil
				})
			}
		}
	}
}

// logView lists what the app ran in the repository, and the output of
// the entry chosen.
func (a *App) logView(t *tab) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(barPadY, insetX)).Children(func() {
			// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep t.gitLog.mode in a *ui.Signal and pass it
			ui.Segmented(&t.gitLog.mode, locales.ActionsActions(), locales.ActionsGitCommands())
		})
		if t.gitLog.mode == 1 {
			a.gitLogView(t)
		} else {
			a.actionLogView(t)
		}
	})
}

// actionLogView lists the writes and actions run for the user, and the
// output of the entry chosen as it came.
func (a *App) actionLogView(t *tab) {
	log := t.s.Log
	if len(log) == 0 {
		emptyState(locales.ActionsEmpty())
		return
	}
	t.logList.Selected = &t.logChosen
	t.logList.Label = func(i int) string { return log[len(log)-1-i].Name }
	// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep t.listW in a *ui.Signal and pass it
	ui.Split(&t.listW, func() {
		// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
		// TODO(mygo 1.0): .Rows is not in 1.0: see docs/ui/migration.md
		ui.List(&t.logList, len(log)).Rows(func(r ui.ListRow) {
			e, k := log[len(log)-1-r.Index], rowInk(r)
			ui.Column().Style(style.Padding(rowTallPadY, insetX)).Children(func() {
				ui.Row().Style(style.Gap(spaceM)).Children(func() {
					ui.Text(e.Name).Style(style.SingleLine(true), style.Grow(1))
					// TODO(mygo 1.0): .TextColor(statusColor(k, e)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(entryStatus(e)).Style(style.FontSize(textSmall), style.TextColor(statusColor(k, e)))
				})
				// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
				ui.Text(e.Started.Format(time.TimeOnly)).Style(style.FontSize(textSmall), style.TextColor(k.Muted))
			})
		}).Label(locales.ActionsCommandsRun()).Style(style.Width(style.Fill), style.Height(style.Fill))
	}, func() {
		k := len(log) - 1 - t.logChosen
		if t.logChosen < 0 || k < 0 || k >= len(log) {
			return
		}
		e := log[k]
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Padding(spaceL), style.Gap(spaceM)).Children(func() {
			ui.Text(e.Command).Style(style.Font("monospace"), style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted)).Selectable()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if e.Dropped > 0 {
				ui.Text(locales.ActionsLinesDropped(e.Dropped)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
			}
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			ui.List(&t.outList, len(e.Output), func(i int) {
				ui.Text(e.Output[i]).Style(style.Font("monospace"), style.FontSize(textSmall)).Selectable()
			}).Label(locales.ActionsOutput()).Style(style.Grow(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if e.Err != nil {
				ui.Text(errText(e.Err)).Style(style.TextColor(style.Palette.Danger)).Selectable()
			}
		})
	}).Style(style.Width(style.Fill), style.Height(style.Fill))
}

func entryStatus(e *session.LogEntry) string {
	switch {
	case e.Running:
		return locales.ActionsRunning()
	case e.Err != nil:
		return locales.ActionsFailed()
	}
	return locales.ActionsDoneIn(e.Ended.Sub(e.Started).Round(time.Millisecond).String())
}

func statusColor(k ink, e *session.LogEntry) style.Color {
	switch {
	case e.Running:
		return k.Accent
	case e.Err != nil:
		return k.Danger
	}
	return k.Muted
}
