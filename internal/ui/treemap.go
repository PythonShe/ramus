package ui

import (
	"cmp"
	"slices"

	s "github.com/egoist/mygo/style"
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
	ui.DynamicOn(live(a, func() *treemapData {
		if ts.loading {
			return nil
		}
		return ts.data
	}), func(d *treemapData) {
		switch {
		case d == nil:
			loading(what)
		case d.pw.Err != nil:
			errorMessage(errText(d.pw.Err))
		case d.tree == nil:
			emptyState(locales.TreemapNoFiles())
		default:
			a.treemapOf(ts, d, unit)
		}
	})
}

// treemapOf is treemapView of the data read, d.
func (a *App) treemapOf(ts *treemapState, d *treemapData, unit func(int64) string) {
	cur := func() pathtree.Node {
		if len(ts.path) > 0 {
			return ts.path[len(ts.path)-1]
		}
		return pathtree.Root
	}
	// crumb is the folder i of the path to the one shown.
	type crumb struct {
		i int
		n pathtree.Node
	}
	ui.Row().Style(s.Gap(spaceXS), s.Padding(0, 0, spaceM, 0), s.Align(s.Center)).Children(func() {
		ui.Button(locales.TreemapAllFiles()).Disabled(a.when(func() bool { return len(ts.path) == 0 })).OnClick(a.on(func() {
			ts.path = nil
		}))
		ui.For(live(a, func() []crumb {
			cs := make([]crumb, len(ts.path))
			for i, n := range ts.path {
				cs[i] = crumb{i, n}
			}
			return cs
		}), func(c crumb) crumb { return c }, func(c crumb) {
			ui.Text("/").Style(s.TextColor(s.Palette.TextMuted))
			ui.Button(redact.Control(d.tree.Name(c.n))).Disabled(a.when(func() bool { return c.i == len(ts.path)-1 })).OnClick(a.on(func() {
				ts.path = ts.path[:c.i+1]
			}))
		})
		ui.Spacer()
		ui.Text(a.text(func() string { return unit(d.weights[cur()]) })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
	})
	// laid is a tile placed in the folder shown: a tile is made anew as
	// the folder or the box's size changes.
	type laid struct {
		folder pathtree.Node
		p      placed
	}
	box := ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.MinHeight(240))
	boxSize := box.Size()
	tiles := live(a, func() []laid {
		size := boxSize.Get()
		if size.Width <= 0 || size.Height <= 0 {
			return nil
		}
		n := cur()
		ps := d.layout(n, float64(size.Width), float64(size.Height))
		out := make([]laid, len(ps))
		for i, p := range ps {
			out[i] = laid{n, p}
		}
		return out
	})
	box.Children(func() {
		ui.For(tiles, func(l laid) laid { return l }, func(l laid) {
			r := l.p
			tw, th := float32(max(r.w-2, 1)), float32(max(r.h-2, 1))
			a.treemapTile(ts, d, r.t, float64(d.weights[l.folder]), unit, tw, th).
				Style(s.Position(s.Absolute), s.Left(float32(r.x)), s.Top(float32(r.y)), s.Width(tw), s.Height(th))
		})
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

func (a *App) treemapTile(ts *treemapState, d *treemapData, t tile, total float64, unit func(int64) string, w, h float32) ui.Element {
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
	bg := s.Palette.Accent.Alpha(0.22)
	if dir {
		bg = s.Palette.Accent.Alpha(0.45)
	}
	el := ui.ButtonBase().Style(s.Background(bg), s.Radius(min(radiusSmall, w/4, h/4)), s.Align(s.Start), s.Justify(s.Start)).Tooltip(tip).Label(tip)
	// A tile too small for a label shows none, so it keeps its size.
	if w >= 32 && h >= 20 {
		el.Style(s.Padding(spaceXS, spaceS)).Children(func() {
			ui.Column().Children(func() {
				ui.Text(name).Style(s.FontSize(textCaption), s.SingleLine(true))
				if h >= 40 {
					ui.Text(unit(int64(t.w))).Style(s.FontSize(textCaption), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
				}
			})
		})
	}
	if dir {
		el.OnClick(a.on(func() { ts.path = append(ts.path, t.node) }))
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
