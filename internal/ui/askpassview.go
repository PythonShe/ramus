package ui

import (
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/askpass"
	"ramus/internal/git/redact"
	"ramus/internal/git/repo"
	"ramus/locales"
)

// asking are the questions git and ssh asked, the first one shown.
type asking struct {
	list   []*askpass.Ask
	answer string
	// hosts are the hosts the questions name that a remote of the
	// repository asking names too: those the title may name.
	hosts map[*askpass.Ask]string
}

// Ask shows a question from git or ssh, until it is answered or the
// process asking is gone. Call it on the main thread.
func (a *App) Ask(q *askpass.Ask) {
	a.asking.list = append(a.asking.list, q)
	var repos []*repo.Repository
	for _, t := range a.tabs {
		if t.s != nil && t.s.Repo != nil {
			repos = append(repos, t.s.Repo)
		}
	}
	update := a.Update
	a.goWork(nil, func() {
		// Off the main thread: the folders are resolved on disk.
		if h := remoteHost(q.Question, repos); h != "" {
			update(func() {
				if slices.Contains(a.asking.list, q) {
					if a.asking.hosts == nil {
						a.asking.hosts = map[*askpass.Ask]string{}
					}
					a.asking.hosts[q] = h
				}
			})
		}
	})
	a.goWork(nil, func() {
		<-q.Gone()
		update(func() { a.dropAsk(q) })
	})
}

// remoteHost is the host q's prompt names when a remote of the repository
// it was asked in, one of repos, is on that host, else "": the prompt may
// be an ssh server's text, and only a host the app knows is named as the
// one the answer goes to.
func remoteHost(q askpass.Question, repos []*repo.Repository) string {
	host := q.Host()
	if host == "" || q.Dir == "" {
		return ""
	}
	dir := resolved(q.Dir)
	for _, r := range repos {
		if !inFolder(dir, resolved(r.WorkTree)) && !inFolder(dir, resolved(r.GitDir)) {
			continue
		}
		for _, e := range r.Config().Entries() {
			if !strings.HasPrefix(e.Key, "remote.") || !strings.HasSuffix(e.Key, ".url") && !strings.HasSuffix(e.Key, ".pushurl") {
				continue
			}
			if h, ok := redact.Host(e.Value); ok && strings.EqualFold(h, host) {
				return host
			}
		}
	}
	return ""
}

func resolved(p string) string {
	if p == "" {
		return ""
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return filepath.Clean(p)
}

// inFolder reports dir being root or a folder inside it.
func inFolder(dir, root string) bool {
	if root == "" {
		return false
	}
	rel, err := filepath.Rel(root, dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// TakeAsks takes, as the window closes, the questions from git asked in
// no repository open here, for another window to show: what asks may
// run in another window, as a clone. The others are cancelled: their
// git is stopped with the window. Call it before CloseAll.
func (a *App) TakeAsks() []*askpass.Ask {
	var out []*askpass.Ask
	for _, q := range a.asking.list {
		if q.Dir == "" || !a.Has(q.Dir) {
			out = append(out, q)
		} else {
			q.Cancel()
		}
	}
	a.asking = asking{}
	return out
}

// cancelAsks declines every question still shown, as the window closes:
// git or ssh would otherwise wait for an answer no one can give.
func (a *App) cancelAsks() {
	for _, q := range a.asking.list {
		q.Cancel()
	}
	a.asking = asking{}
}

func (a *App) dropAsk(q *askpass.Ask) {
	d := &a.asking
	i := slices.Index(d.list, q)
	if i < 0 {
		return
	}
	if i == 0 {
		d.answer = ""
	}
	delete(d.hosts, q)
	d.list = slices.Delete(d.list, i, i+1)
}

// askTitle names what a question asks for, with host, the one the answer
// goes to when the app knows it (remoteHost); the prompt, shown below
// it, says the rest in git's or ssh's words.
func askTitle(q askpass.Question, host string) string {
	host = redact.Control(host)
	of := func(what func() string, forHost func(string) string) string {
		if host == "" {
			return what()
		}
		return forHost(host)
	}
	switch q.Kind {
	case askpass.Text:
		return of(locales.AskpassUserName, locales.AskpassUserNameFor)
	case askpass.HostKey:
		return of(locales.AskpassTrustHost, locales.AskpassTrustHostNamed)
	case askpass.Confirm:
		return locales.AskpassAllowThis()
	case askpass.Notice:
		return locales.AskpassSecurityKey()
	}
	if strings.Contains(strings.ToLower(q.Prompt), "passphrase") || strings.Contains(q.Prompt, "PIN") {
		return of(locales.AskpassPassphrase, locales.AskpassPassphraseFor)
	}
	return of(locales.AskpassPassword, locales.AskpassPasswordFor)
}

func (a *App) askView() {
	d := &a.asking
	// The first question, made anew as it is answered and the next comes
	// first.
	ui.DynamicOn(live(a, func() *askpass.Ask {
		if len(d.list) == 0 {
			return nil
		}
		return d.list[0]
	}), func(q *askpass.Ask) {
		if q == nil {
			return
		}
		a.askDialog(q)
	})
}

// askDialog asks q, the first question shown.
func (a *App) askDialog(q *askpass.Ask) {
	d := &a.asking
	done := func(answer string, ok bool) {
		if ok {
			q.Answer(answer)
		} else {
			q.Cancel()
		}
		a.dropAsk(q)
	}
	title := a.text(func() string { return askTitle(q.Question, d.hosts[q]) })
	open := true
	a.keep(func() {
		// Escape or a press outside declines it.
		if !open && len(d.list) > 0 && d.list[0] == q {
			done("", false)
		}
	})
	a.modal(&open, func(ui.Element) {
		dialogBox().Style(s.Width(dialogNarrow)).Children(func() {
			ui.Text(title).Style(s.FontWeight(s.Bold))
			ui.Text(strings.TrimSpace(redact.Shown(q.Prompt))).Selectable().Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
			switch q.Kind {
			case askpass.Secret, askpass.Text:
				answer := field(a, &d.answer)
				ok := func() { done(answer.Peek(), true) }
				in := ui.TextInput(answer)
				if q.Kind == askpass.Secret {
					in.Password(true)
				}
				in.OnSubmit(a.on(ok)).Label(title).AutoFocus().Style(s.Width(s.Fill))
				ui.Row().Style(s.Gap(spaceM)).Children(func() {
					ui.Spacer()
					ui.Button(locales.CommonCancel()).OnClick(a.on(func() {
						done("", false)
					}))
					ui.PrimaryButton(locales.CommonOK()).OnClick(a.on(ok))
				})
			case askpass.HostKey, askpass.Confirm:
				yes := locales.AskpassAllow()
				if q.Kind == askpass.HostKey {
					yes = locales.AskpassConnect()
				}
				ui.Row().Style(s.Gap(spaceM)).Children(func() {
					ui.Spacer()
					ui.Button(locales.CommonCancel()).OnClick(a.on(func() {
						done("no", q.Kind == askpass.HostKey)
					}))
					ui.PrimaryButton(yes).OnClick(a.on(func() {
						done("yes", true)
					}))
				})
			case askpass.Notice:
				ui.Row().Children(func() {
					ui.Spacer()
					ui.Button(locales.AskpassHide()).OnClick(a.on(func() {
						done("", false)
					}))
				})
			}
		})
	})
}
