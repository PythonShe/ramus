package ui

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/session"
	"ramus/locales"
)

// Patch reads step up: a first page that shows at once, then the rest up
// to shownPatch without asking, then on request the whole patch, its
// files unfolded up to the same size.
// Variables so tests can step through them with small files.
var (
	firstPatchPage = 1 << 20
	// shownPatch bounds the patch read before the user asks for all.
	shownPatch = 32 << 20
	// wholePatch bounds what "Load Whole Patch" reads: far past any patch
	// a person reads, as git's own output is bounded.
	wholePatch = 512 << 20
)

// patchPager is where a patch's reading is: the first page, the rest, or
// the whole.
type patchPager struct{ stage int }

const (
	pageFirst = iota
	pageRest
	pageWhole
)

// max is how much of the patch the next read takes.
func (p *patchPager) max() int {
	switch p.stage {
	case pageFirst:
		return firstPatchPage
	case pageRest:
		return shownPatch
	}
	return wholePatch
}

// sides bounds the whole files read to unfold the lines around changes.
func (p *patchPager) sides() int {
	if p.stage == pageWhole {
		return wholePatch
	}
	return 0
}

// more reports whether res, a first page cut short, is read again for the
// rest; it moves on to that read.
func (p *patchPager) more(res session.PatchResult) bool {
	if p.stage == pageFirst && res.Err == nil && res.Truncated {
		p.stage = pageRest
		return true
	}
	return false
}

// sizeText is a limit as the notices say it.
func sizeText(n int) string {
	if n >= 1<<20 {
		return locales.PatchSizeMB(n >> 20)
	}
	return locales.PatchSizeKB(n >> 10)
}

// cut reports a patch shown only in part.
func cut(res session.PatchResult) bool {
	return res.Truncated || res.Parsed != nil && res.Parsed.Cut
}

// pagerNotice says what of the patch res gives is shown, with the
// button that reads all of it while loading reports it is not being
// read; whole runs that read. cutNote, when set, says a patch cut short
// in place of the usual notice.
func (a *App) pagerNotice(p *patchPager, res func() session.PatchResult, loading func() bool, cutNote func() string, whole func()) {
	type notice struct {
		msg   string
		offer bool
	}
	ui.DynamicOn(live(a, func() notice {
		res, loading := res(), loading()
		switch {
		case cut(res) && loading:
			return notice{msg: locales.PatchShowingFirst(sizeText(firstPatchPage))}
		case cut(res):
			msg := ""
			if cutNote != nil {
				msg = cutNote()
			}
			if msg == "" {
				msg = locales.PatchShownInPart(sizeText(p.max()))
			}
			return notice{msg, p.stage != pageWhole}
		case res.SidesTooLarge && !loading:
			return notice{locales.PatchSidesTooLarge(), p.stage != pageWhole}
		}
		return notice{}
	}), func(n notice) {
		if n.msg == "" {
			return
		}
		ui.Row().Style(s.Padding(barPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
			ui.Text(n.msg).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Warning), s.Grow(1))
			if n.offer {
				ui.Button(locales.PatchLoadWhole()).Disabled(a.when(loading)).OnClick(a.on(func() {
					if loading() {
						return
					}
					p.stage = pageWhole
					whole()
				}))
			}
		})
	})
}
