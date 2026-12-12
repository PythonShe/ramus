package ui

import (
	"encoding/hex"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/config"
	"ramus/internal/git/redact"
	"ramus/internal/git/refs"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// syncState is how the branch checked out stands with its upstream, for
// the button beside the branch picker, read again as the refs change.
type syncState struct {
	track session.Track
	// trackOf is the branch track was read for: until the branch
	// switched to is read, the button is not shown.
	trackOf string
	readFor *refs.List
	readCfg configRead
	head    string
	loading bool
	// running is the fetch, pull or push the user started last, and
	// runKind which of them: the button turns while it runs.
	running *session.LogEntry
	runKind syncKind
	// fetched is when a fetch or pull the user started last ended well.
	fetched time.Time
}

// syncKind is what a write the user started does with a remote.
type syncKind uint8

const (
	syncNone syncKind = iota
	syncFetch
	syncPull
	syncPush
)

// syncPair is a glyph and a count the sync button shows, or a word in
// place of the count for a publish.
type syncPair struct {
	g    *ui.SVG
	text string
}

// syncLook is what the sync button shows of the state: nothing unless
// shown; its label, its tooltip, its glyphs and counts, in order, and
// whether it turns.
type syncLook struct {
	shown       bool
	label, tip  string
	pairs       [2]syncPair
	n           int
	busy, still bool
	// mine is set while a fetch, pull or push the user started runs.
	mine bool
}

// syncButton does what the branch most needs to meet its upstream: pull
// what it is behind, push what it is ahead, or fetch to find out; a
// branch with no upstream is published to the remote. It shows that as
// glyphs and counts, and says it in words to assistive technology and in
// its tooltip. Its arrow opens every way to fetch, pull and push.
func (a *App) syncButton(t *tab) {
	ss := &t.sync
	a.keep(func() {
		head := t.s.State.Head
		if head.Detached || head.Unborn || len(head.OID) == 0 {
			return
		}
		// The config too: a terminal gives a branch its upstream, or takes
		// it away, without moving a ref.
		if cfg := t.configRead(); !ss.loading && (ss.readFor != t.s.State.Refs || ss.readCfg != cfg || ss.head != head.Target) {
			ss.readFor, ss.readCfg, ss.head, ss.loading = t.s.State.Refs, cfg, head.Target, true
			t.s.LoadTrack(func(tr session.Track) {
				ss.loading = false
				ss.track, ss.trackOf = tr, tr.Branch
			})
		}
	})
	c := ui.Current()
	look := ui.NewMemo(live(a, func() syncLook {
		l, _ := a.syncLook(t)
		if l.shown {
			l.still = c.Preferences().ReduceMotion
		}
		return l
	}))
	label := func() string { return look.Get().label }
	tip := func() string { return look.Get().tip }
	ui.Show(func() bool { return look.Get().shown }, func() {
		ui.Toolbar(func() {
			// One control of two segments, so that the chevron reads as more
			// of what the button does and is as easy to hit.
			sb := ui.SplitButton("")
			sb.Group.Disabled(a.when(func() bool { return t.s.Queue == nil }))
			// Not Disabled while busy: dimmed, a turning glyph reads as off.
			b := sb.Button.Label(label).Tooltip(tip).Description(tip)
			b.Children(func() {
				ui.Row().Style(s.Gap(spaceM), s.Align(s.Center)).Children(func() {
					type drawn struct {
						pairs         [2]syncPair
						n             int
						refresh, turn bool
					}
					ui.DynamicOn(func() drawn {
						l := look.Get()
						return drawn{l.pairs, l.n, l.busy || l.n == 0, l.busy && !l.still}
					}, func(g drawn) {
						for _, p := range g.pairs[:g.n] {
							ui.Row().Style(s.Gap(spaceXS), s.Align(s.Center)).Children(func() {
								ui.Icon(p.g).Style(s.FontSize(iconLarge))
								ui.Text(p.text).Style(s.FontFeatures("tnum"))
							})
						}
						if !g.refresh {
							return
						}
						ic := ui.Icon(glyphs().refresh).Style(s.FontSize(iconLarge))
						if g.turn {
							turn := ui.Loop(time.Second, ui.Linear)
							ic.Style(ui.LivePose(func() s.Transform { return s.Transform{Rotate: turn.Get() * 360} }))
						}
					})
				})
			})
			// A pull or push asked for during a fetch the app started runs at
			// once, the fetch giving up its turn; a second fetch, or a second
			// of what the user started, would do nothing more.
			b.OnClick(a.on(func() {
				if l, act := a.syncLook(t); l.shown && !l.mine && !(l.busy && l.n == 0) {
					act()
				}
			}))
			a.syncMenu(sb.Arrow, t)
		}).Label(label)
	})
}

// syncLook is what the sync button of tab t shows, and what a click on
// it does.
func (a *App) syncLook(t *tab) (l syncLook, act func()) {
	ss := &t.sync
	head := t.s.State.Head
	if head.Detached || head.Unborn || len(head.OID) == 0 || ss.trackOf != head.Target {
		return l, nil
	}
	tr := ss.track
	w := t.s.Where()
	g := glyphs()
	var upstream, pushTo string
	add := func(p syncPair) {
		l.pairs[l.n] = p
		l.n++
	}
	switch {
	case tr.Upstream == "" || tr.Gone:
		opt, ok := pushOptions(t)
		if !ok || opt.Remote == "" {
			return l, nil
		}
		upstream = redact.Control(opt.Remote)
		pushTo = upstream
		l.label = locales.SyncPublish()
		l.tip = locales.SyncPublishTo(upstream)
		add(syncPair{g.cloudUp, locales.SyncPublishShort()})
		opt = opt.From(head.Target)
		act = func() { a.submit(t, write.Push(w, opt), nil) }
	default:
		upstream = redact.Control(strings.TrimPrefix(tr.Upstream, "refs/remotes/"))
		var ahead int
		pushTo, ahead = pushTarget(tr)
		if tr.Behind > 0 {
			add(syncPair{g.arrowDown, locales.SyncCount(tr.Behind)})
		}
		if ahead > 0 {
			add(syncPair{g.arrowUp, locales.SyncCount(ahead)})
		}
		switch {
		case tr.Behind > 0:
			l.label = locales.SyncPullLabel(tr.Behind, upstream)
			if ahead > 0 {
				l.label = locales.SyncDivergedLabel(tr.Behind, ahead, upstream)
			}
			act = func() { a.syncPull(t, "") }
		case ahead > 0:
			l.label = locales.SyncPushLabel(ahead, pushTo)
			act = func() { a.submit(t, write.Push(w, write.PushOptions{}.From(head.Target)), nil) }
		default:
			l.label = locales.SyncFetch()
			act = func() {
				op, err := write.Fetch(w, "", t.refs.prune)
				a.submit(t, op, err)
			}
		}
		l.tip = l.label
		if l.n == 0 {
			l.tip = locales.SyncUpToDate(upstream)
		}
	}
	l.shown = true
	l.busy = t.s.Fetching()
	kind := syncFetch
	l.mine = ss.running != nil && ss.running.Running
	if l.mine {
		l.busy, kind = true, ss.runKind
	}
	if l.busy {
		switch kind {
		case syncPull:
			l.tip = locales.SyncPulling(upstream)
		case syncPush:
			l.tip = locales.SyncPushing(pushTo)
		default:
			l.tip = locales.SyncFetching(upstream)
		}
	}
	if at := a.lastFetched(t); !at.IsZero() {
		// Followed by the minute, said of the time now.
		a.clock()
		l.tip += "\n" + locales.SyncLastFetched(ago(time.Now(), at))
	}
	return l, act
}

// pushTarget is where a push of the branch tr tracks goes, as the user
// reads it, and how many commits it sends there: a fork's branch goes to
// the fork, with all it is ahead of upstream until it is there once.
// The sync button and the pane of a clean work tree both offer it.
func pushTarget(tr session.Track) (to string, ahead int) {
	if tr.Push == "" {
		return redact.Control(strings.TrimPrefix(tr.Upstream, "refs/remotes/")), tr.Ahead
	}
	ahead = tr.Ahead
	if !tr.PushGone {
		ahead = tr.PushAhead
	}
	return redact.Control(strings.TrimPrefix(tr.Push, "refs/remotes/")), ahead
}

// syncMenu gives the arrow of the sync button its menu: every way to
// fetch, pull and push the branch checked out, as Branches offers them.
func (a *App) syncMenu(arrow ui.Element, t *tab) {
	label := locales.SyncMenu()
	arrow.Label(label).Tooltip(label).Menu(func(m *ui.Menu) {
		tr := t.sync.track
		w := t.s.Where()
		// The branch the menu is for: a push refuses once HEAD is on
		// another, which git would push in its place.
		headBranch := t.s.Seen().Branch
		var remotes []string
		if r := t.s.Repo; r != nil {
			remotes = r.Config().Subsections("remote", "url")
		}
		m.Item(locales.RefsFetchAll()).Disabled(len(remotes) == 0).OnClick(a.on(func() {
			op, err := write.Fetch(w, "", t.refs.prune)
			a.submit(t, op, err)
		}))
		if len(remotes) > 1 {
			for _, r := range remotes {
				m.Item(locales.RefsFetchRemote(redact.Control(r))).OnClick(a.on(func() {
					op, err := write.Fetch(w, r, t.refs.prune)
					a.submit(t, op, err)
				}))
			}
		}
		m.Separator()
		noUp := tr.Upstream == "" || tr.Gone
		for _, mode := range []struct {
			label string
			mode  write.PullMode
		}{
			{locales.RefsPullMerging(), write.PullMerge},
			{locales.RefsPullRebasing(), write.PullRebase},
			{locales.RefsPullFFOnly(), write.PullFFOnly},
		} {
			m.Item(mode.label).Disabled(noUp).OnClick(a.on(func() { a.syncPull(t, mode.mode) }))
		}
		m.Separator()
		if noUp {
			opt, ok := pushOptions(t)
			opt.Branch = headBranch
			m.Item(locales.SyncPublish()).Disabled(!ok || opt.Remote == "").OnClick(a.on(func() { a.submit(t, write.Push(w, opt), nil) }))
			return
		}
		m.Item(locales.RefsPush()).OnClick(a.on(func() { a.submit(t, write.Push(w, write.PushOptions{Branch: headBranch}), nil) }))
		m.Item(locales.RefsForcePushItem()).Danger().OnClick(a.on(func() {
			up := strings.TrimPrefix(tr.Upstream, "refs/remotes/")
			if r := t.s.Repo; r != nil {
				// A fork's branch goes to its push remote, of its name.
				branch := strings.TrimPrefix(t.s.State.Head.Target, "refs/heads/")
				if pr := pushRemote(r.Config(), branch); pr != "" && !strings.HasPrefix(up, pr+"/") {
					up = pr + "/" + branch
				}
			}
			a.confirm = confirmState{open: true, title: locales.RefsForcePushTitle(redact.Control(up)),
				message: locales.RefsForcePushMessage(), button: locales.RefsForcePush(),
				run: func() { a.submit(t, write.Push(w, write.PushOptions{ForceWithLease: true, Branch: headBranch}), nil) }}
		}))
	})
}

// syncPull pulls the branch checked out, taking in the upstream's commits
// as mode says, or as git's config says when mode is "".
func (a *App) syncPull(t *tab, mode write.PullMode) {
	if mode == "" {
		var cfg *config.Config
		if r := t.s.Repo; r != nil {
			cfg = r.Config()
		}
		mode = pullMode(cfg, t.s.State.Head.Target)
	}
	op, err := write.Pull(t.s.Where(), mode, t.s.LocalBranches(), t.s.Seen())
	a.submit(t, op, err)
}

// lastFetched is when tab t last fetched, quietly or as the user asked,
// as far as this session knows; zero for not since it opened.
func (a *App) lastFetched(t *tab) time.Time {
	at := t.s.Fetched()
	if t.sync.fetched.After(at) {
		at = t.sync.fetched
	}
	return at
}

// watchSync follows a write the user started, j for op, the last entry
// of the log of tab t: a fetch, pull or push of the branch checked out
// turns the sync button while it runs and says how it went once it ends
// well. Failures are the error bar's.
func (a *App) watchSync(t *tab, op write.Op, j *write.Job) {
	kind, remote := syncOf(op)
	if kind == syncNone || j == nil {
		return
	}
	s := &t.sync
	s.running, s.runKind = lastEntry(t), kind
	head := t.s.State.Head
	branch := strings.TrimPrefix(head.Target, "refs/heads/")
	old := hex.EncodeToString(head.OID)
	upstream := ""
	if st := t.s.State.Status; st != nil {
		upstream = st.Branch.Upstream
	}
	if kind == syncPush && remote == "" {
		remote = upstream
		if r := t.s.Repo; r != nil && branch != "" {
			if v := pushRemote(r.Config(), branch); v != "" {
				remote = v
			}
		}
	}
	target := head.Target
	t.s.Then(j, func(err error) {
		if err != nil {
			return
		}
		say := func(title string) { a.tabToast(t, ui.Toast{ID: "sync", Title: title}) }
		switch kind {
		case syncFetch:
			s.fetched = time.Now()
			if remote == "" {
				say(locales.SyncFetchedAll())
			} else {
				say(locales.SyncFetched(redact.Control(remote)))
			}
		case syncPull:
			s.fetched = time.Now()
			t.s.CountPulled(target, old, func(n int) {
				if n == 0 {
					say(locales.SyncAlreadyUpToDate(redact.Control(upstream)))
				} else {
					say(locales.SyncPulled(n, redact.Control(branch)))
				}
			})
		case syncPush:
			say(locales.SyncPushed(redact.Control(branch), redact.Control(remote)))
		}
	})
}

// pushRemote is the remote git pushes branch (a short name) to when no
// remote is named, as git push picks it: branch.<name>.pushRemote, then
// remote.pushDefault, then branch.<name>.remote; "" for none.
func pushRemote(cfg *config.Config, branch string) string {
	for _, key := range []string{"branch." + branch + ".pushRemote", "remote.pushDefault", "branch." + branch + ".remote"} {
		if v, ok := cfg.Get(key); ok && v != "" {
			return v
		}
	}
	return ""
}

// syncOf tells a write that fetches remotes, pulls or pushes the branch
// checked out, as write.Fetch, write.Pull and write.Push make them, and
// the remote it names, "" for every remote or the upstream's; syncNone
// for any other, as the fetch of a pull request or the push of a tag.
func syncOf(op write.Op) (syncKind, string) {
	args := op.Cmd.Args
	if len(args) == 0 {
		return syncNone, ""
	}
	after := func(mark string) string {
		for i, a := range args {
			if a == mark && i+1 < len(args) {
				return args[i+1]
			}
		}
		return ""
	}
	for _, a := range args[1:] {
		if strings.HasPrefix(a, "--refmap") || strings.Contains(a, ":") || strings.HasPrefix(a, "refs/") {
			return syncNone, ""
		}
	}
	switch args[0] {
	case "fetch":
		return syncFetch, after("--end-of-options")
	case "pull":
		return syncPull, ""
	case "push":
		if len(op.More) > 0 {
			return syncNone, ""
		}
		return syncPush, after("--")
	}
	return syncNone, ""
}
