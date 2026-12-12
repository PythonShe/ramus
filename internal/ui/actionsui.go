package ui

import (
	"encoding/hex"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
	a.modal(&p.open, func(ui.Element) {
		run := func() {
			if !p.open {
				return
			}
			answers := map[string]string{}
			for i, q := range p.questions {
				answers[q] = p.answers[i]
			}
			p.open = false
			if p.tab != nil {
				a.runAction(p.tab, p.action, p.vars, answers)
			}
		}
		dialogBox().Style(s.Width(dialogNarrow)).Children(func() {
			ui.Text(p.action.Name).Style(s.FontWeight(s.Bold))
			for i, q := range p.questions {
				ui.Field(q, func() {
					in := ui.TextInput(field(a, &p.answers[i]))
					if i == len(p.questions)-1 {
						in.OnSubmit(a.on(run))
					}
					in.Label(q)
					if i == 0 {
						in.AutoFocus()
					}
				})
			}
			ui.Row().Style(s.Gap(spaceM), s.Justify(s.End)).Children(func() {
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() { p.open = false }))
				ui.PrimaryButton(locales.ActionsRun()).OnClick(a.on(run))
			})
		})
	})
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
func (a *App) editorMenu(m *ui.Menu, t *tab) {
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
		sub.Item(locales.ActionsDefaultEditor(toolName(eds[0]))).Checked(cur == "").OnClick(a.on(func() { a.setEditor(path, "") }))
		sub.Separator()
		for _, name := range eds {
			sub.Item(toolName(name)).Checked(cur == name).OnClick(a.on(func() { a.setEditor(path, name) }))
		}
	})
}

// fileMenu is the context menu of a changed file. Each choice checks
// the path first, off the main thread: a path from git may lead out of
// the work tree through a symlink, and nothing is opened there.
func (a *App) fileMenu(m *ui.Menu, t *tab, rel string) {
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
	m.Item(locales.ActionsShowFileHistory()).Disabled(root == "").OnClick(a.on(func() { a.showFile(t, rel, false) }))
	m.Item(locales.ActionsBlame()).Disabled(root == "").OnClick(a.on(func() { a.showFile(t, rel, true) }))
	ed, ok := a.editor(t)
	m.Item(locales.ActionsOpenInEditor()).Disabled(!ok || root == "").OnClick(withPath(func(abs string) error { return ed.Open(abs, 0) }))
	m.Item(locales.ActionsReveal()).Disabled(root == "").OnClick(withPath(tools.Reveal))
	var mine []settings.Action
	for _, x := range a.Settings.Actions {
		if x.On == "file" {
			mine = append(mine, x)
		}
	}
	if len(mine) > 0 {
		m.Separator()
		for _, x := range mine {
			update := a.Update
			m.Item(x.Name).Disabled(root == "").OnClick(withPath(func(abs string) error {
				update(func() {
					v := varsFor(t)
					v.File = abs
					a.startAction(t, x, v)
				})
				return nil
			}))
		}
	}
}

// logView lists what the app ran in the repository, and the output of
// the entry chosen.
func (a *App) logView(t *tab) {
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Padding(barPadY, insetX)).Children(func() {
			ui.Segmented(field(a, &t.gitLog.mode), locales.ActionsActions(), locales.ActionsGitCommands())
		})
		ui.Show(a.when(func() bool { return t.gitLog.mode == 1 }), func() {
			a.gitLogView(t)
		}, func() {
			a.actionLogView(t)
		})
	})
}

// actionLogView lists the writes and actions run for the user, and the
// output of the entry chosen as it came.
func (a *App) actionLogView(t *tab) {
	ui.Show(a.when(func() bool { return len(t.s.Log) == 0 }), func() {
		emptyState(locales.ActionsEmpty())
	}, func() {
		// The entries newest first, as the list shows them.
		newest := ui.NewMemoFunc(live(a, func() []*session.LogEntry {
			log := t.s.Log
			es := make([]*session.LogEntry, len(log))
			for i, e := range log {
				es[len(log)-1-i] = e
			}
			return es
		}), slices.Equal)
		sel := chosenKey(a, &t.logChosen, newest.Get)
		a.split(&t.listW, func() {
			var list ui.Element
			list = ui.List(newest, func(e *session.LogEntry) *session.LogEntry { return e }, func(e *session.LogEntry, r ui.ListRow) {
				k := rowInk(r, &list)
				ui.Column().Style(s.Padding(rowTallPadY, insetX)).Children(func() {
					ui.Row().Style(s.Gap(spaceM)).Children(func() {
						ui.Text(e.Name).Style(s.SingleLine(true), s.Grow(1))
						ui.Text(a.text(func() string { return entryStatus(e) })).
							Style(s.FontSize(textSmall), s.TextColor(live(a, func() s.Color { return statusColor(k, e) })))
					})
					ui.Text(e.Started.Format(time.TimeOnly)).Style(s.FontSize(textSmall), s.TextColor(k.Muted))
				})
			}).Select(sel).RowLabel(func(e *session.LogEntry) string { return e.Name }).
				Label(locales.ActionsCommandsRun()).Style(s.Width(s.Fill), s.Height(s.Fill)).Element
		}, func() {
			ui.DynamicOn(live(a, func() *session.LogEntry {
				k := len(t.s.Log) - 1 - t.logChosen
				if t.logChosen < 0 || k < 0 || k >= len(t.s.Log) {
					return nil
				}
				return t.s.Log[k]
			}), func(e *session.LogEntry) {
				if e != nil {
					a.logEntryView(e)
				}
			})
		}).Style(s.Width(s.Fill), s.Height(s.Fill))
	})
}

// logLine is a line of a log entry's output, keyed by where it is in all
// the entry printed: the first lines go as the output grows past its
// bound.
type logLine struct {
	n    int
	text string
}

// logEntryView is the command of e and its output as it comes.
func (a *App) logEntryView(e *session.LogEntry) {
	// The lines are made again only as the output grows, not on every
	// change of the app's state.
	var (
		lines   []logLine
		of      []string
		dropped int
	)
	output := func() []logLine {
		if len(e.Output) != len(of) || e.Dropped != dropped {
			of, dropped = e.Output, e.Dropped
			lines = make([]logLine, len(of))
			for i, l := range of {
				lines[i] = logLine{dropped + i, l}
			}
		}
		return lines
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(spaceL), s.Gap(spaceM)).Children(func() {
		ui.Text(e.Command).Style(s.Font("monospace"), s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted)).Selectable()
		ui.Show(a.when(func() bool { return e.Dropped > 0 }), func() {
			ui.Text(a.text(func() string { return locales.ActionsLinesDropped(e.Dropped) })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
		})
		ui.List(live(a, output), func(l logLine) int { return l.n }, func(l logLine, _ ui.ListRow) {
			ui.Text(l.text).Style(s.Font("monospace"), s.FontSize(textSmall)).Selectable()
		}).Label(locales.ActionsOutput()).Style(s.Grow(1))
		ui.Show(a.when(func() bool { return e.Err != nil }), func() {
			ui.Text(a.text(func() string {
				if e.Err == nil {
					return ""
				}
				return errText(e.Err)
			})).Style(s.TextColor(s.Palette.Danger)).Selectable()
		})
	})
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

// statusColor is the color of e's status, read in a binding.
func statusColor(k ink, e *session.LogEntry) s.Color {
	switch {
	case e.Running:
		return k.Accent()
	case e.Err != nil:
		return k.Danger()
	}
	return k.Muted()
}
