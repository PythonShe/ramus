package ui

import (
	"context"
	"os"
	"path/filepath"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/conflict"
	"ramus/internal/git/redact"
	"ramus/internal/git/write"
	"ramus/locales"
)

// ToolView is the window of the app run as git's difftool or mergetool:
// the comparison or the merge, and nothing else.
func (a *App) ToolView() {
	a.tool = true
	// For what posts to the window and settles the state, as in View.
	a.ctx = ui.Current()
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(s.Palette.Background)).Children(func() {
		a.compareView()
		a.mergeToolView()
	})
}

// toolFrame holds a comparison or a merge while *open: the whole window
// in tool mode, else a modal over the repositories.
func (a *App) toolFrame(open *bool, body func(box ui.Element)) {
	// Set once, as the tool's window is made, before any view of it.
	if a.tool {
		ui.Show(a.when(func() bool { return *open }), func() {
			body(ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)))
		})
		return
	}
	a.modal(open, func(ui.Element) { body(ui.Column().Style(s.Width(1100), s.Height(760))) })
}

// mergeTool resolves the merge git mergetool hands over: the conflicts of
// local and remote over base, written to merged.
type mergeTool struct {
	open    bool
	pending bool
	base    string
	local   string
	remote  string
	merged  string
	loading bool
	files   conflict.Files
	ms      mergeState
	seen    write.FileState
	saving  bool
	err     string
	// done runs once, when the merge is saved (true) or given up.
	done func(resolved bool)
}

// MergeTool shows the merge of local and remote over base (absolute
// paths, base "" for none) to resolve into merged. done, when set, runs
// once it is saved or given up.
func (a *App) MergeTool(base, local, remote, merged string, done func(resolved bool)) {
	a.endMergeTool(false)
	a.toolMerge = mergeTool{open: true, base: base, local: local, remote: remote, merged: merged, loading: true, done: done}
	if a.Runner == nil {
		a.toolMerge.pending = true
		return
	}
	a.startMergeTool()
}

func (a *App) startMergeTool() {
	mt := &a.toolMerge
	mt.pending = false
	r, update := a.Runner, a.Update
	base, local, remote, merged := mt.base, mt.local, mt.remote, mt.merged
	a.goWork(nil, func() {
		seen := write.ObserveMerged(merged)
		labels := [3]string{filepath.Base(local), filepath.Base(base), filepath.Base(remote)}
		if base == "" {
			labels[1] = "base"
		}
		files, err := conflict.MergeFiles(context.Background(), r, base, local, remote, labels)
		update(func() {
			if a.toolMerge.merged != merged || !mt.open {
				return
			}
			mt.loading, mt.files, mt.seen = false, files, seen
			if err != nil {
				mt.err = errText(err)
			}
			n := conflict.Count(files.Segments)
			// gen goes on from the last: a build for that may still land.
			mt.ms = mergeState{path: merged, choices: make([]conflict.Choice, n), custom: make([]string, n), gen: mt.ms.gen}
			mt.ms.cf.Segments = files.Segments
			a.showConflicts(&mt.ms)
		})
	})
}

// endMergeTool closes the merge and tells whoever waits on it.
func (a *App) endMergeTool(resolved bool) {
	mt := &a.toolMerge
	mt.open = false
	if mt.done != nil {
		done := mt.done
		mt.done = nil
		done(resolved)
	}
}

// saveMergeTool writes data, or the file at side when data is nil, to the
// merged file.
func (a *App) saveMergeTool(data []byte, side string) {
	mt := &a.toolMerge
	mt.saving, mt.err = true, ""
	merged, seen, update := mt.merged, mt.seen, a.Update
	a.goWork(nil, func() {
		var err error
		if data == nil {
			data, err = os.ReadFile(side)
		}
		if err == nil {
			err = write.SaveMerged(merged, data, seen)
		}
		update(func() {
			if mt.merged != merged {
				return
			}
			mt.saving = false
			if err != nil {
				mt.err = errText(err)
				return
			}
			a.endMergeTool(true)
		})
	})
}

func (a *App) mergeToolView() {
	mt := &a.toolMerge
	a.keep(func() {
		if !mt.open && mt.done != nil {
			a.endMergeTool(false)
		}
	})

	ms := &mt.ms
	counts := func() (n, done int) { return len(ms.choices), resolvedCount(ms.choices) }
	a.toolFrame(&mt.open, func(box ui.Element) {
		box.Style(s.Gap(spaceL), s.Padding(dialogPad, 0)).Children(func() {
			ui.Row().Style(s.Padding(0, dialogPad), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				ui.Column().Style(s.Grow(1), s.Gap(space2XS)).Children(func() {
					ui.Text(a.text(func() string { return locales.MergeToolTitle(redact.Control(filepath.Base(mt.merged))) })).Style(s.FontWeight(s.Bold), s.SingleLine(true))
					ui.Text(a.text(func() string { return redact.Control(mt.merged) })).Style(s.Font("monospace"), s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Selectable()
				})
				ui.Show(a.when(func() bool { return len(ms.choices) > 0 }), func() {
					ui.Text(a.text(func() string {
						n, done := counts()
						return locales.MergeResolvedCount(done, n)
					})).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
					ui.Button(locales.MergeAllOurs()).OnClick(a.on(func() {
						fill(ms.choices, conflict.Ours)
					}))
					ui.Button(locales.MergeAllTheirs()).OnClick(a.on(func() {
						fill(ms.choices, conflict.Theirs)
					}))
				})
				ui.Button(locales.CommonCancel()).OnClick(a.on(func() {
					a.endMergeTool(false)
				}))
				ready := func() bool {
					n, done := counts()
					return !mt.loading && !mt.saving && mt.files.Segments != nil && done == n
				}
				ui.PrimaryButton(locales.CommonSave()).Disabled(a.when(func() bool { return !ready() })).OnClick(a.on(func() {
					custom := make([][]byte, len(ms.custom))
					for i, c := range ms.custom {
						custom[i] = []byte(c)
					}
					data, err := conflict.Resolve(ms.cf.Segments, ms.choices, custom)
					if err != nil {
						mt.err = errText(err)
					} else {
						a.saveMergeTool(data, "")
					}
				}))
			})
			ui.Show(a.when(func() bool { return mt.err != "" }), func() {
				ui.Text(a.text(func() string { return mt.err })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger), s.Padding(0, dialogPad)).Selectable()
			})
			const (
				toolLoading = iota
				toolBinary
				toolNone
				toolNoConflicts
				toolConflicts
			)
			ui.DynamicOn(live(a, func() int {
				switch {
				case mt.loading:
					return toolLoading
				case mt.files.Binary:
					return toolBinary
				case mt.files.Segments == nil:
					return toolNone
				case len(ms.choices) == 0:
					return toolNoConflicts
				}
				return toolConflicts
			}), func(show int) {
				switch show {
				case toolLoading:
					loading("")
				case toolBinary:
					ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center), s.Gap(spaceL)).Children(func() {
						ui.Text(locales.MergeToolBinary()).Style(s.TextColor(s.Palette.TextMuted))
						ui.Row().Style(s.Gap(spaceM)).Children(func() {
							for _, side := range []struct {
								label func() string
								path  func() string
							}{{locales.MergeKeepOurs, func() string { return mt.local }}, {locales.MergeKeepTheirs, func() string { return mt.remote }}} {
								ui.Button(side.label()).Disabled(a.when(func() bool { return mt.saving })).OnClick(a.on(func() {
									a.saveMergeTool(nil, side.path())
								}))
							}
						})
					})
				case toolNoConflicts:
					emptyState(locales.MergeToolNoConflicts())
				case toolConflicts:
					a.conflictList(ms)
				}
			})
		})
	})
}
