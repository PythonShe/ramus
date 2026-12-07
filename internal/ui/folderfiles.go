package ui

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/diff"
	"ramus/locales"
)

// folderPane fills the patch's pane for a folder git does not track,
// whose files the list shows under it: what is in it, and what can be
// done with it whole. A repository inside the work tree, which git lists
// as such a folder, holds nothing listed.
func (a *App) folderPane(t *tab, m *changeModel, r changeRow) {
	ro := t.s.Queue == nil
	shown, _ := showPath(m.path(r))
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(barPadY, insetX), style.MinHeight(barHeight), style.Gap(spaceM), style.Align(style.Center)).Children(func() {
			pathLabel(shown).Style(style.FontWeight(style.Bold), style.Grow(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if f, ok := m.listed(r.idx); ok && m.isFolder(r) {
				ui.Text(locales.ChangesFolderFiles(len(f.Paths)+f.More)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
				fileLines(t.cv.rowLines(m, r))
			}
			ui.Button(locales.ChangesDiscardFolder()).Disabled(ro).OnClick(func() {
				a.discardRows(t, m, r.sec, []changeRow{r})
			})
			ui.Button(locales.ChangesStageFolder()).Disabled(ro).OnClick(func() {
				a.toggleStage(t, m, []changeRow{r})
			})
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
