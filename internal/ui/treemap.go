package ui

import (
	"cmp"
	"slices"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/session"
	"ramus/internal/ui/pathtree"
	"ramus/locales"
)

// treemapData is one treemap's files as a tree, each node weighed: a
// folder by the sum of what is in it.
type treemapData struct {
	pw      session.PathWeights
	tree    *pathtree.Tree
	weights []int64 // by node
	// shown is the folder shown and its tiles laid out, kept from frame
	// to frame: making them walks and sorts all its children.
	shown treemapShown
}

// treemapShown is one folder's tiles and, for laidW by laidH, where they
// go.
type treemapShown struct {
	ok           bool
	node         pathtree.Node
	tiles        []tile
	laidW, laidH float64
	laid         []placed
}

func newTreemapData(pw session.PathWeights) *treemapData {
	d := &treemapData{pw: pw}
	if pw.Err != nil || len(pw.Paths) == 0 {
		return d
	}
	d.tree = pathtree.Build(pw.Paths, 0)
	d.weights = make([]int64, d.tree.Len())
	var sum func(n pathtree.Node) int64
	sum = func(n pathtree.Node) int64 {
		if !d.tree.IsDir(n) {
			d.weights[n] = pw.Weights[d.tree.Index(n)]
			return d.weights[n]
		}
		var w int64
		for _, k := range d.tree.Children(n) {
			w += sum(k)
		}
		d.weights[n] = w
		return w
	}
	sum(pathtree.Root)
	return d
}

// treemapState is where a treemap view is: the folders opened down to the
// one shown.
type treemapState struct {
	data    *treemapData
	loading bool
	// path are the folders from the root to the one shown.
	path []pathtree.Node
	// For is the request the data was read for.
	For session.StatsRequest
	// reading is the read under way, nil none: what another read built
	// is not stored.
	reading *session.StatsRequest
	// laidW and laidH are the size the tiles were last laid out for.
	laidW, laidH float32
}

// maxTiles bounds the tiles of one folder; the smallest are shown as one.
const maxTiles = 60

// tile is one rectangle: a node, or the smallest nodes as one (other > 0).
type tile struct {
	node  pathtree.Node
	w     float64
	other int
}

// strip is a row or column of tiles the squarified layout lays along the
// shorter side of the space left.
type strip struct {
	across bool // tiles side by side in a row across the top; else a column at the left
	tiles  []tile
	w      float64
}

// squarify lays tiles, largest first, in strips that keep them as close
// to square as it can (Bruls, Huizing and van Wijk), in a w by h space.
func squarify(tiles []tile, w, h float64) []strip {
	total := 0.0
	for _, t := range tiles {
		total += t.w
	}
	if total <= 0 || w <= 0 || h <= 0 {
		return nil
	}
	scale := w * h / total
	var out []strip
	for len(tiles) > 0 {
		side := min(w, h)
		worst := func(n int) float64 {
			sum, big, small := 0.0, 0.0, 1e308
			for _, t := range tiles[:n] {
				a := t.w * scale
				sum += a
				big, small = max(big, a), min(small, a)
			}
			if small <= 0 {
				return 1e308
			}
			s2 := side * side
			return max(s2*big/(sum*sum), sum*sum/(s2*small))
		}
		n := 1
		for n < len(tiles) && worst(n+1) <= worst(n) {
			n++
		}
		st := strip{across: w < h, tiles: tiles[:n]}
		for _, t := range st.tiles {
			st.w += t.w
		}
		out = append(out, st)
		if st.across {
			h -= st.w * scale / w
		} else {
			w -= st.w * scale / h
		}
		tiles = tiles[n:]
	}
	return out
}

// tilesOf returns a folder's children as tiles, largest first, the
// smallest folded into one past maxTiles.
func (d *treemapData) tilesOf(n pathtree.Node) []tile {
	if d.shown.ok && d.shown.node == n {
		return d.shown.tiles
	}
	ts := d.makeTiles(n)
	d.shown = treemapShown{ok: true, node: n, tiles: ts}
	return ts
}

// layout returns the tiles of folder n placed in a w by h space.
func (d *treemapData) layout(n pathtree.Node, w, h float64) []placed {
	tiles := d.tilesOf(n)
	if sh := &d.shown; sh.laid == nil || sh.laidW != w || sh.laidH != h {
		sh.laid, sh.laidW, sh.laidH = place(squarify(tiles, w, h), w, h), w, h
	}
	return d.shown.laid
}

func (d *treemapData) makeTiles(n pathtree.Node) []tile {
	var ts []tile
	for _, k := range d.tree.Children(n) {
		if d.weights[k] > 0 {
			ts = append(ts, tile{node: k, w: float64(d.weights[k])})
		}
	}
	slices.SortFunc(ts, func(a, b tile) int { return cmp.Compare(b.w, a.w) })
	if len(ts) > maxTiles {
		rest := tile{other: len(ts) - maxTiles + 1}
		for _, t := range ts[maxTiles-1:] {
			rest.w += t.w
		}
		ts = append(ts[:maxTiles-1], rest)
	}
	return ts
}

// treemapView shows the folder the state is in as a treemap; a folder's
// tile opens it. While the data is read it says what is being read.
func (a *App) treemapView(ts *treemapState, unit func(int64) string, what string) {
	c := ui.Current()
	d := ts.data
	if d == nil || ts.loading {
		loading(what)
		return
	}
	if d.pw.Err != nil {
		errorMessage(errText(d.pw.Err))
		return
	}
	if d.tree == nil {
		emptyState(locales.TreemapNoFiles())
		return
	}
	cur := pathtree.Root
	if len(ts.path) > 0 {
		cur = ts.path[len(ts.path)-1]
	}
	ui.Row().Style(style.Gap(spaceXS), style.Padding(0, 0, spaceM, 0), style.Align(style.Center)).Children(func() {
		// TODO(mygo 1.0): this handler changes ts.path, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
		ui.Button(locales.TreemapAllFiles()).Disabled(len(ts.path) == 0).OnClick(func() {
			ts.path = nil
		})
		// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		for i, n := range ts.path {
			ui.Text("/").Style(style.TextColor(style.Palette.TextMuted))
			ui.Button(redact.Control(d.tree.Name(n))).Disabled(i == len(ts.path)-1).OnClick(func() {
				ts.path = ts.path[:i+1]
			})
		}
		ui.Spacer()
		ui.Text(unit(d.weights[cur])).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
	})
	total := float64(d.weights[cur])
	box := ui.Box().Key("treemap").Style(style.Grow(1), style.Width(style.Fill), style.MinHeight(240))
	// Laid out at the size the box had last frame; the first frame, and
	// a resize, take one more to settle.
	b := box.LayoutBounds()
	if b.W != ts.laidW || b.H != ts.laidH {
		ts.laidW, ts.laidH = b.W, b.H
		// TODO(mygo 1.0): c.AnimationFrame is gone: an animated value (ui.NewAnimated, ui.Spring) or ui.OnFrame asks for frames while it moves; in a Draw, p.RepaintNext()
		c.AnimationFrame()
	}
	if b.W <= 0 || b.H <= 0 {
		return
	}
	w, h := float64(b.W), float64(b.H)
	box.Children(func() {
		for i, r := range d.layout(cur, w, h) {
			tw, th := float32(max(r.w-2, 1)), float32(max(r.h-2, 1))
			// TODO(mygo 1.0): .Left(float32(r.x)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Left(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Top(float32(r.y)) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Top(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Width(tw) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			// TODO(mygo 1.0): .Height(th) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Height(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			a.treemapTile(ts, d, r.t, total, unit, i, tw, th).
				Style(style.Position(style.Absolute), style.Left(float32(r.x)), style.Top(float32(r.y)), style.Width(tw), style.Height(th))
		}
	})
}

// placed is a tile and its rectangle.
type placed struct {
	t          tile
	x, y, w, h float64
}

// place turns strips into rectangles in a w by h space.
func place(strips []strip, w, h float64) []placed {
	total := 0.0
	for _, s := range strips {
		total += s.w
	}
	if total <= 0 {
		return nil
	}
	scale := w * h / total
	var out []placed
	x, y := 0.0, 0.0
	for _, s := range strips {
		area := s.w * scale
		if s.across {
			sh := area / w
			tx := x
			for _, t := range s.tiles {
				tw := t.w * scale / sh
				out = append(out, placed{t, tx, y, tw, sh})
				tx += tw
			}
			y += sh
			h -= sh
		} else {
			sw := area / h
			ty := y
			for _, t := range s.tiles {
				th := t.w * scale / sw
				out = append(out, placed{t, x, ty, sw, th})
				ty += th
			}
			x += sw
			w -= sw
		}
	}
	return out
}

func (a *App) treemapTile(ts *treemapState, d *treemapData, t tile, total float64, unit func(int64) string, key int, w, h float32) ui.Element {
	var name, tip string
	dir := false
	if t.other > 0 {
		name = locales.RepoMore(t.other)
		tip = locales.TreemapSmaller(t.other, unit(int64(t.w)))
	} else {
		name = redact.Control(d.tree.Name(t.node))
		dir = d.tree.IsDir(t.node)
		if dir {
			name += "/"
		}
		tip = locales.TreemapTile(t.w/total, name, unit(int64(t.w)))
	}
	bg := style.Palette.Accent.Alpha(0.22)
	if dir {
		bg = style.Palette.Accent.Alpha(0.45)
	}
	// TODO(mygo 1.0): .Background(bg) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
	el := ui.ButtonBase().Key(key).Style(style.Background(bg), style.Radius(min(radiusSmall, w/4, h/4)), style.Align(style.Start), style.Justify(style.Start)).Tooltip(tip).Label(tip)

	// A tile too small for a label shows none, so it keeps its size.
	if w >= 32 && h >= 20 {
		// TODO(mygo 1.0): .Padding is an attribute now: put s.Padding(…) in the element's Style, given a signal or a function of the state
		el.Padding(spaceXS, spaceS).Children(func() {
			ui.Column().Children(func() {
				ui.Text(name).Style(style.FontSize(textCaption), style.SingleLine(true))
				if h >= 40 {
					ui.Text(unit(int64(t.w))).Style(style.FontSize(textCaption), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
				}
			})
		})
	}
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
	if dir && el.Clicked() {
		ts.path = append(ts.path, t.node)
	}
	return el
}

// byteSize says a size in bytes the way people read it.
func byteSize(n int64) string {
	switch {
	case n >= 1<<30:
		return locales.TreemapSizeGB(float64(n) / (1 << 30))
	case n >= 1<<20:
		return locales.TreemapSizeMB(float64(n) / (1 << 20))
	case n >= 1<<10:
		return locales.TreemapSizeKB(float64(n) / (1 << 10))
	}
	return locales.TreemapSizeBytes(int(n))
}

// changeCount says how many changes a path had.
func changeCount(n int64) string { return locales.TreemapChangeCount(int(n)) }
