package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/diff"
	"ramus/locales"
)

// folderPane fills the patch's pane for a folder git does not track,
// whose files the list shows under it: what is in it, and what can be
// done with it whole. A repository inside the work tree, which git lists
// as such a folder, holds nothing listed.
func (a *App) folderPane(t *tab) {
	cv := &t.cv
	ro := a.when(func() bool { return t.s.Queue == nil })
	// The row chosen is read as it is shown and as the buttons are
	// pressed: a new status makes another of the same folder.
	row := func() (*changeModel, changeRow, bool) {
		r, ok := cv.chosenFile()
		return cv.model, r, ok
	}
	// listed is the count of the folder's files, -1 for a repository.
	type listed struct {
		files int
		lines diff.Lines
	}
	ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
		ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
			ui.DynamicOn(live(a, func() string {
				if m, r, ok := row(); ok {
					shown, _ := showPath(m.path(r))
					return shown
				}
				return ""
			}), func(shown string) {
				pathLabel(shown).Style(s.FontWeight(s.Bold), s.Grow(1))
			})
			ui.DynamicOn(live(a, func() listed {
				if m, r, ok := row(); ok {
					if f, ok := m.listed(r.idx); ok && m.isFolder(r) {
						return listed{len(f.Paths) + f.More, cv.rowLines(m, r)}
					}
				}
				return listed{files: -1}
			}), func(l listed) {
				if l.files < 0 {
					return
				}
				ui.Text(locales.ChangesFolderFiles(l.files)).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
				fileLines(l.lines)
			})
			ui.Button(locales.ChangesDiscardFolder()).Disabled(ro).OnClick(a.on(func() {
				if m, r, ok := row(); ok {
					a.discardRows(t, m, r.sec, []changeRow{r})
				}
			}))
			ui.Button(locales.ChangesStageFolder()).Disabled(ro).OnClick(a.on(func() {
				if m, r, ok := row(); ok {
					a.toggleStage(t, m, []changeRow{r})
				}
			}))
		})
		emptyPane()
	})
}

// rowWords names the state of r, a file row.
func (cv *changesState) rowWords(m *changeModel, r changeRow) string {
	if r.kind == rowInner {
		return locales.ChangesState("untracked")
	}
	return entryWords(m.st, int(r.idx), r.sec)
}

// rowLines is the count of r, a file row.
func (cv *changesState) rowLines(m *changeModel, r changeRow) diff.Lines {
	if r.kind == rowInner {
		return m.innerLines(r)
	}
	return cv.entryLines(m.st, int(r.idx), r.sec)
}
