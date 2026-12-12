package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/diff"
	"ramus/internal/git/redact"
	"ramus/locales"
)

// lineCounts shows the lines added and deleted, as a diff stat does,
// leaving out a count of none.
func lineCounts(added, deleted int) {
	inkLineCounts(plainInk(), added, deleted)
}

// inkLineCounts is lineCounts in k, as on a row chosen.
func inkLineCounts(k ink, added, deleted int) {
	if added <= 0 && deleted <= 0 {
		return
	}
	ui.Row().Style(s.Gap(spaceXS), s.Align(s.Center)).Description(locales.LinesChanged(added, deleted)).Children(func() {
		if added > 0 {
			ui.Text(locales.LinesAdded(added)).Style(s.FontSize(textSmall), s.TextColor(k.Success), s.SingleLine(true))
		}
		if deleted > 0 {
			ui.Text(locales.LinesDeleted(deleted)).Style(s.FontSize(textSmall), s.TextColor(k.Danger), s.SingleLine(true))
		}
	})
}

// fileLines shows what git counted of a file's change: its lines, or
// that it is binary; nothing while it is not counted.
func fileLines(l diff.Lines) {
	inkFileLines(plainInk(), l)
}

// inkFileLines is fileLines in k, as on a row chosen.
func inkFileLines(k ink, l diff.Lines) {
	switch {
	case !l.Known:
	case l.Binary:
		ui.Text(locales.PatchBinary()).Style(s.FontSize(textSmall), s.TextColor(k.Muted), s.SingleLine(true))
	default:
		inkLineCounts(k, int(l.Added), int(l.Deleted))
	}
}

// fileLabel is what a changed file is read aloud as: its state and path,
// and the lines its change adds and deletes once counted.
func fileLabel(state, path string, l diff.Lines) string {
	path = redact.Control(path)
	if !l.Known || l.Binary || l.Added == 0 && l.Deleted == 0 {
		return locales.ChangesFileLabel(state, path)
	}
	return locales.ChangesFileLinesLabel(int(l.Added), int(l.Deleted), state, path)
}

// lineAt is file i's count in ls, the zero Lines while not counted.
func lineAt(ls []diff.Lines, i int) diff.Lines {
	if i < 0 || i >= len(ls) {
		return diff.Lines{}
	}
	return ls[i]
}
