package ui

import (
	"bytes"
	"encoding/hex"
	"errors"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/status"
	"ramus/internal/session"
	"ramus/locales"
)

// commitCompare is the comparison of two commits a tab shows, from the
// older to the newer as the user picked them.
type commitCompare struct {
	from, to         []byte
	fromName, toName string
	// workTree compares from with the work tree, to nil; readFor is the
	// status it was read for, read again as the status changes.
	workTree bool
	readFor  *status.Status
	// branches compares two branches: by default (tips 0) what to changes
	// since it split off from, from their merge base, as git diff
	// from...to and a pull request do; tips 1 compares the two as they are.
	branches bool
	tips     int
	// base is the merge base once read, basing set while it is; note says
	// why the tips are compared instead, when there is none.
	base   []byte
	basing bool
	note   string
	// against is what d was compared from: from, or base.
	against []byte
	// d is the comparison once read; cv holds the file chosen and its
	// patch.
	d       *session.CommitDetail
	loading bool
	cancel  func()
	cv      commitView
	split   float32
	// subjects are those of from and to once read, to tell the sides
	// apart by more than a hash; subjectsCancel stops the reading.
	subjects       []string
	subjectsAsked  bool
	subjectsCancel func()
}

// compareCommits shows what changed from commit from to commit to.
func (a *App) compareCommits(t *tab, from, to []byte, fromName, toName string) {
	a.compare(t, commitCompare{from: from, to: to, fromName: fromName, toName: toName})
}

// compareWorkTree shows what changed from commit from to the work tree,
// as git diff from shows it.
func (a *App) compareWorkTree(t *tab, from []byte, fromName string) {
	a.compare(t, commitCompare{from: from, fromName: fromName, toName: locales.CompareWorkTree(), workTree: true})
}

// shown reports whether there is a comparison to show.
func (cc *commitCompare) shown() bool { return cc.to != nil || cc.workTree }

// compareBranches shows what the branch at to changes since it split off
// from the one at from, or how their tips differ, as the user picks.
func (a *App) compareBranches(t *tab, from, to []byte, fromName, toName string, tips int) {
	a.compare(t, commitCompare{from: from, to: to, fromName: fromName, toName: toName, branches: true, tips: tips})
}

func (a *App) compare(t *tab, cc commitCompare) {
	for _, cancel := range []func(){t.cmp.cancel, t.cmp.subjectsCancel} {
		if cancel != nil {
			cancel()
		}
	}
	cc.split = 360
	t.cmp = cc
	t.sel = "compare"
}

// compareFrom is the commit the comparison is read from: the merge base
// of two branches once read, nil while it is.
func (a *App) compareFrom(t *tab, cc *commitCompare) []byte {
	if !cc.branches || cc.tips == 1 || cc.note != "" {
		return cc.from
	}
	if cc.base == nil && !cc.basing {
		cc.basing = true
		from, to := cc.from, cc.to
		t.s.MergeBase(from, to, func(mb []byte, err error) {
			if !bytes.Equal(cc.from, from) || !bytes.Equal(cc.to, to) {
				return
			}
			cc.basing = false
			var none *session.NoMergeBaseError
			switch {
			case reopened(err):
				// Asked again as the view is shown next.
			case errors.As(err, &none) && none.Shallow:
				cc.note = locales.CompareShallowBase(redact.Control(cc.toName))
			case errors.As(err, &none):
				cc.note = locales.CompareNoBase(redact.Control(cc.fromName), redact.Control(cc.toName))
			case err != nil:
				cc.note = locales.CompareBaseFailed(errText(err))
			default:
				cc.base = mb
			}
		})
	}
	return cc.base
}

// shortID names a commit by the start of its hash.
func shortID(id []byte) string { return hex.EncodeToString(id)[:10] }

func (a *App) commitCompareView(t *tab) {
	cc := &t.cmp
	if !cc.shown() {
		return
	}
	switch from := a.compareFrom(t, cc); {
	case cc.workTree && !cc.loading && cc.readFor != t.s.State.Status:
		// Read again as the work tree changes, the files read before
		// shown till then.
		cc.loading, cc.against, cc.readFor = true, from, t.s.State.Status
		cc.cancel = t.s.CompareWorkTree(from, func(d session.CommitDetail) {
			switch {
			case !cc.workTree || !bytes.Equal(cc.against, from):
			case reopened(d.Err):
				// Read again as shown next, the files read before staying.
				cc.loading, cc.readFor = false, nil
			default:
				cc.loading, cc.d = !d.Done, &d
			}
		})
	case !cc.workTree && cc.d == nil && !cc.loading && from != nil:
		cc.loading, cc.against = true, from
		to := cc.to
		cc.cancel = t.s.Compare(from, to, func(d session.CommitDetail) {
			switch {
			case !bytes.Equal(cc.against, from) || !bytes.Equal(cc.to, to):
			case reopened(d.Err):
				// Read again as shown next; a list not yet counted goes.
				cc.loading = false
				if cc.d != nil && !cc.d.Done {
					cc.d = nil
				}
			default:
				// Listed first, then again counted.
				cc.loading, cc.d = !d.Done, &d
			}
		})
	}
	if !cc.subjectsAsked {
		cc.subjectsAsked = true
		from, to := cc.from, cc.to
		ids := [][]byte{from, to}
		if cc.workTree {
			ids = ids[:1]
		}
		cc.subjectsCancel = t.s.LoadSubjects(ids, func(subjects []string) {
			if bytes.Equal(cc.from, from) && bytes.Equal(cc.to, to) {
				cc.subjects = subjects
			}
		})
	}
	// side names one side by its name, its subject under it.
	side := func(name string, k int) {
		ui.Column().Style(style.Gap(space2XS), style.Shrink(1), style.MinWidth(0)).Children(func() {
			n := ui.Text(redact.Control(name)).Style(style.SingleLine(true), style.MinWidth(0))
			if k == 0 || !cc.workTree {
				// TODO(mygo 1.0): .Font is an attribute now: put s.Font(…) in the element's Style, given a signal or a function of the state
				n.Font("monospace")
			}
			if k < len(cc.subjects) && cc.subjects[k] != "" {
				ui.Text(redact.Control(cc.subjects[k])).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.SingleLine(true), style.MinWidth(0))
			}
		})
	}
	// The comparison has nothing else to show: a file stays chosen. A
	// file is restored as the newer side has it.
	cc.cv.stay, cc.cv.asOf = true, cc.toName
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(bannerPadY, insetX), style.Gap(spaceM), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
			side(cc.fromName, 0)
			ui.Text("→").Style(style.TextColor(style.Palette.TextMuted), style.NoShrink(true))
			side(cc.toName, 1)
			ui.Spacer()
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if cc.branches {
				was := cc.tips
				// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep cc.tips in a *ui.Signal and pass it
				ui.Segmented(&cc.tips, locales.CompareSinceSplit(), locales.CompareTipToTip())
				if cc.tips != was {
					a.compareBranches(t, cc.from, cc.to, cc.fromName, cc.toName, cc.tips)
				}
			}
			// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !cc.workTree && ui.Button(locales.CompareSwap()).Clicked() {
				if cc.branches {
					a.compareBranches(t, cc.to, cc.from, cc.toName, cc.fromName, cc.tips)
				} else {
					a.compareCommits(t, cc.to, cc.from, cc.toName, cc.fromName)
				}
			}
		})
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if cc.note != "" && cc.tips == 0 {
			ui.Text(cc.note).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Padding(0, insetX, spaceS, insetX)).Selectable()
		}
		d := cc.d
		if d == nil {
			loading("")
			return
		}
		if d.Err != nil {
			errorMessage(errText(d.Err))
			return
		}
		// TODO(mygo 1.0): ui.Split takes a signal in 1.0, not a pointer: keep cc.split in a *ui.Signal and pass it
		// TODO(mygo 1.0): SplitReset is a split's .Reset in 1.0, called before Style
		ui.Split(&cc.split, func() { a.commitFiles(t, &cc.cv, d, nil) }, func() { a.commitPatch(t, &cc.cv, d) }).SplitReset(360).Style(style.Width(style.Fill), style.Height(style.Fill))
	})
}
