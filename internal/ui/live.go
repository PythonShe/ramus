package ui

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// The app's state is plain Go: the sessions the engine publishes, and
// the views' own fields, changed on the main thread by handlers and by
// the work that Deps.Update brings back. A mygo view runs once and
// follows signals, so one signal, rev, stands for all of that state: what
// changes it calls changed, which counts rev on, and what a view shows of
// it reads rev first, in a binding, a Show's condition or a list's items.
// Those run again as it moves and set only what came out different; the
// elements stay, with their focus, scroll and what is typed in them.
//
// State a widget edits itself, a field's text or a check box, is a signal
// of its own, which the widget writes and what shows it follows.

// live is a binding of fn to the app's state: fn runs again whenever the
// state changes. Give it to a property, Show, For or a list's items.
func live[T any](a *App, fn func() T) func() T {
	return func() T {
		a.rev.Get()
		return fn()
	}
}

// when is live for a condition, as a Show's or a Disabled's.
func (a *App) when(fn func() bool) func() bool { return live(a, fn) }

// text is live for a text.
func (a *App) text(fn func() string) func() string { return live(a, fn) }

// track has the binding, memo or effect running follow the app's state.
func (a *App) track() { a.rev.Get() }

// on is a handler that changes the app's state: fn, then changed.
func (a *App) on(fn func()) func() {
	return func() {
		fn()
		a.changed()
	}
}

// changed is called after the app's state changed, on the main thread, in
// a handler or in what Deps.Update runs: what the views show of it runs
// again. Before that, what keeps the state in step with itself runs, as
// once at the start of every frame: the keepers of the views shown, and
// the app's own (settle).
func (a *App) changed() {
	if a.changing {
		// Called by what it runs: once more after.
		a.rerun = true
		return
	}
	a.changing = true
	defer func() { a.changing = false }()
	// A keeper may change what another reads: a few rounds settle it, as
	// a frame and the next did.
	for range 4 {
		a.rerun = false
		at := a.scene()
		a.settle()
		// A tab or a page left goes before the keepers run, theirs with
		// it: they would start reads for what no longer shows.
		if now := a.scene(); a.phased || now != at {
			a.phased, at = false, now
			ui.Flush()
		}
		for _, k := range a.keepers {
			if k.fn == nil {
				continue
			}
			k.fn()
			if now := a.scene(); now != at {
				at = now
				ui.Flush()
			}
		}
		if !a.rerun {
			break
		}
	}
	if a.rerun && a.ctx != nil {
		// Keepers still feeding each other: the rest in the next turn,
		// rather than lost.
		a.ctx.Post(a.changed)
	}
	a.rev.Update(func(n uint64) uint64 { return n + 1 })
}

// scene is what shows: the tab, and the entry of its router.
type scene struct {
	t     *tab
	entry string
}

func (a *App) scene() scene {
	t := a.current()
	if t == nil || t.nav.router == nil {
		return scene{t: t}
	}
	return scene{t, ui.Untrack(func() string { return t.nav.router.Query(entryKey) })}
}

// keeper is what a view keeps in step with the state while it shows.
type keeper struct{ fn func() }

// keep runs fn now, and after every change of the state for as long as
// the view, Show branch or row making it shows: the reads a view starts
// as the state moves under it, as a list read again for a new HEAD.
// fn changes plain state and starts work; it makes no element. What it
// reads is not followed, and a change it makes is told once the view is
// made: a signal written while a view is made is a mistake.
func (a *App) keep(fn func()) {
	k := &keeper{fn: fn}
	a.keepers = append(a.keepers, k)
	ui.OnCleanup(func() {
		k.fn = nil
		for i, o := range a.keepers {
			if o == k {
				a.keepers = append(a.keepers[:i:i], a.keepers[i+1:]...)
				break
			}
		}
	})
	changing, rerun := a.changing, a.rerun
	a.changing, a.rerun = true, false
	ui.Untrack(func() struct{} { fn(); return struct{}{} })
	if a.rerun && a.ctx != nil {
		a.ctx.Post(a.changed)
	}
	a.changing, a.rerun = changing, rerun
}

// keepShown is keep for view, a view of t: fn runs only while the
// session is told the view shows (showView), for what it reads to go
// with the view, not with the one left, which would drop it unanswered.
// The view left, its keeper still runs once before it goes; a page is
// made as the router shows it, before the session is told: its keeper
// runs once more after.
func (a *App) keepShown(t *tab, view string, fn func()) {
	waits := false
	a.keep(func() {
		if t.shown != view {
			if !waits {
				waits = true
				a.changed()
			}
			return
		}
		waits = false
		fn()
	})
}

// field is a signal of *p, a field of the app's state that a widget
// edits, as a text input's text or a check box: the widget's edits write
// *p, as a change of the state, and the signal follows *p as the state
// changes it. Make it where the widget is made, which it lasts as long
// as.
func field[T comparable](a *App, p *T) *ui.Signal[T] {
	sig := ui.NewSignal(*p)
	ui.Watch(sig.Get, func(v, _ T) {
		if *p != v {
			*p = v
			a.changed()
		}
	})
	ui.Watch(live(a, func() T { return *p }), func(v, _ T) { sig.Set(v) })
	return sig
}

// chosenKey is a signal of the key of the row chosen in a list or a table
// whose rows' keys are keys(), for its Select, kept in step with *i, the
// index of that row in the app's state, -1 for none: a row chosen sets
// *i, as a change of the state, and the signal follows *i as the state
// changes it. The zero key is none, so no row may have it: keys counted
// from 0 start at 1.
func chosenKey[K comparable](a *App, i *int, keys func() []K) *ui.Signal[K] {
	keyAt := func() K {
		var none K
		if ks := keys(); *i >= 0 && *i < len(ks) {
			return ks[*i]
		}
		return none
	}
	sig := ui.NewSignal(ui.Untrack(keyAt))
	ui.Watch(sig.Get, func(k, _ K) {
		n := -1
		var none K
		if k != none {
			for j, o := range keys() {
				if o == k {
					n = j
					break
				}
			}
		}
		if n != *i && (n >= 0 || keyAt() != k) {
			*i = n
			a.changed()
		}
	})
	ui.Watch(live(a, keyAt), func(k, _ K) { sig.Set(k) })
	return sig
}

// clock is the time for what a view shows of it, as "3 minutes ago": a
// binding reading it runs again each minute.
func (a *App) clock() time.Time {
	a.minute.Get()
	return a.Now()
}

// tickMinutes counts minute on each minute while the window shows, on the
// window's clock.
func (a *App) tickMinutes(c *ui.Context) {
	var tick func()
	tick = func() {
		a.minute.Update(func(n uint64) uint64 { return n + 1 })
		c.After(time.Minute, tick)
	}
	c.After(time.Minute, tick)
}

// Changed tells the app that its state changed outside its window's
// handlers, as through the app menu or another window: call it on the
// main thread, in the window's Update.
func (a *App) Changed() { a.changed() }
