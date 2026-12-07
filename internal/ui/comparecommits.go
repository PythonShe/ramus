package ui

import (
	"bytes"
	"encoding/hex"
	"errors"

	s "github.com/egoist/mygo/style"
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
	a.keepShown(t, "compare", func() {
		if !cc.shown() {
			return
		}
		a.readComparison(t, cc)
		// The comparison has nothing else to show: a file stays chosen. A
		// file is restored as the newer side has it.
		cc.cv.stay, cc.cv.asOf = true, cc.toName
	})
	// side names one side by its name, its subject under it.
	side := func(k int) {
		ui.Column().Style(s.Gap(space2XS), s.Shrink(1), s.MinWidth(0)).Children(func() {
			ui.Text(a.text(func() string {
				if k == 0 {
					return redact.Control(cc.fromName)
				}
				return redact.Control(cc.toName)
			})).Style(s.SingleLine(true), s.MinWidth(0),
				s.When(a.when(func() bool { return k == 0 || !cc.workTree }), s.Font("monospace")))
			ui.Show(a.when(func() bool { return k < len(cc.subjects) && cc.subjects[k] != "" }), func() {
				ui.Text(a.text(func() string {
					if k < len(cc.subjects) {
						return redact.Control(cc.subjects[k])
					}
					return ""
				})).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.SingleLine(true), s.MinWidth(0))
			})
		})
	}
	ui.Show(a.when(cc.shown), func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Style(s.Padding(bannerPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
				side(0)
				ui.Text("→").Style(s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
				side(1)
				ui.Spacer()
				ui.Show(a.when(func() bool { return cc.branches }), func() {
					tips := ui.NewSignal(cc.tips)
					ui.Watch(tips.Get, func(v, _ int) {
						if v != cc.tips {
							a.compareBranches(t, cc.from, cc.to, cc.fromName, cc.toName, v)
							a.changed()
						}
					})
					ui.Watch(live(a, func() int { return cc.tips }), func(v, _ int) { tips.Set(v) })
					ui.Segmented(tips, locales.CompareSinceSplit(), locales.CompareTipToTip())
				})
				ui.Show(a.when(func() bool { return !cc.workTree }), func() {
					ui.Button(locales.CompareSwap()).OnClick(a.on(func() {
						if cc.branches {
							a.compareBranches(t, cc.to, cc.from, cc.toName, cc.fromName, cc.tips)
						} else {
							a.compareCommits(t, cc.to, cc.from, cc.toName, cc.fromName)
						}
					}))
				})
			})
			ui.Show(a.when(func() bool { return cc.note != "" && cc.tips == 0 }), func() {
				ui.Text(a.text(func() string { return cc.note })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Padding(0, insetX, spaceS, insetX)).Selectable()
			})
			// 0 while the comparison is read, 1 when it failed, 2 once read.
			ui.DynamicOn(live(a, func() int {
				switch d := cc.d; {
				case d == nil:
					return 0
				case d.Err != nil:
					return 1
				}
				return 2
			}), func(state int) {
				switch state {
				case 0:
					loading("")
				case 1:
					errorMessage(a.text(func() string {
						if cc.d != nil && cc.d.Err != nil {
							return errText(cc.d.Err)
						}
						return ""
					}))
				default:
					d := live(a, func() *session.CommitDetail { return cc.d })
					a.split(&cc.split, func() { a.commitFiles(t, &cc.cv, d, nil) }, func() { a.commitPatch(t, &cc.cv, d) }).Reset(360).Style(s.Width(s.Fill), s.Height(s.Fill))
				}
			})
		})
	})
}

// readComparison reads the comparison, and the subjects of its sides,
// when it is not read for what it compares: the work tree read again as
// it changes.
func (a *App) readComparison(t *tab, cc *commitCompare) {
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
}
