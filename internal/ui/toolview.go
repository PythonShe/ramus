package ui

import (
	"context"
	"os"
	"path/filepath"

	"github.com/egoist/mygo/style"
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
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(style.Palette.Background)).Children(func() {
		a.compareView()
		a.mergeToolView()
	})
}

// toolFrame holds a comparison or a merge: the whole window in tool mode,
// else a modal over the repositories.
func (a *App) toolFrame(open *bool, body func(box ui.Element)) {
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if a.tool {
		body(ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)))
		return
	}
	a.modal(open, func() { body(ui.Column().Style(style.Width(1100), style.Height(760))) })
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
	if !mt.open {
		if mt.done != nil {
			a.endMergeTool(false)
		}
		return
	}

	ms := &mt.ms
	a.toolFrame(&mt.open, func(box ui.Element) {
		box.Gap(spaceL).Padding(dialogPad, 0).Children(func() {
			n, done := len(ms.choices), 0
			for _, ch := range ms.choices {
				if ch != conflict.Unresolved {
					done++
				}
			}
			ui.Row().Style(style.Padding(0, dialogPad), style.Gap(spaceM), style.Align(style.Center)).Children(func() {
				ui.Column().Style(style.Grow(1), style.Gap(space2XS)).Children(func() {
					ui.Text(locales.MergeToolTitle(redact.Control(filepath.Base(mt.merged)))).Style(style.FontWeight(style.Bold), style.SingleLine(true))
					ui.Text(redact.Control(mt.merged)).Style(style.Font("monospace"), style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true)).Selectable()
				})
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if n > 0 {
					ui.Text(locales.MergeResolvedCount(done, n)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
					ui.Button(locales.MergeAllOurs()).OnClick(func() {
						fill(ms.choices, conflict.Ours)
					})
					ui.Button(locales.MergeAllTheirs()).OnClick(func() {
						fill(ms.choices, conflict.Theirs)
					})
				}
				ui.Button(locales.CommonCancel()).OnClick(func() {
					a.endMergeTool(false)
				})
				ready := !mt.loading && !mt.saving && mt.files.Segments != nil && done == n
				// TODO(mygo 1.0): this handler changes mt.err, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.PrimaryButton(locales.CommonSave()).Disabled(!ready).OnClick(func() {
					custom := make([][]byte, len(ms.custom))
					for i, s := range ms.custom {
						custom[i] = []byte(s)
					}
					data, err := conflict.Resolve(ms.cf.Segments, ms.choices, custom)
					if err != nil {
						mt.err = errText(err)
					} else {
						a.saveMergeTool(data, "")
					}
				})
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if mt.err != "" {
				ui.Text(mt.err).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger), style.Padding(0, dialogPad)).Selectable()
			}
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case mt.loading:
				loading("")
			case mt.files.Binary:
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(spaceL)).Children(func() {
					ui.Text(locales.MergeToolBinary()).Style(style.TextColor(style.Palette.TextMuted))
					ui.Row().Style(style.Gap(spaceM)).Children(func() {
						for _, side := range []struct {
							label func() string
							path  string
						}{{locales.MergeKeepOurs, mt.local}, {locales.MergeKeepTheirs, mt.remote}} {
							ui.Button(side.label()).Disabled(mt.saving).OnClick(func() {
								a.saveMergeTool(nil, side.path)
							})
						}
					})
				})
			case mt.files.Segments == nil:
			case n == 0:
				emptyState(locales.MergeToolNoConflicts())
			default:
				a.conflictList(ms)
			}
		})
	})
}
