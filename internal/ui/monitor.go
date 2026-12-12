package ui

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/internal/git/status"
	"ramus/locales"
)

// monitorOffer offers git's file system monitor and the untracked cache
// when status was slow, with the exact commands and what keeps running
// afterwards: the daemon outlives the app, which a user would not expect.
func (a *App) monitorOffer(t *tab) {
	ui.DynamicOn(live(a, func() *status.MonitorAdvice {
		if t.s.Queue == nil {
			return nil
		}
		return t.s.State.Monitor
	}), func(m *status.MonitorAdvice) {
		if m == nil {
			return
		}
		var lines []string
		for _, cmd := range m.Cmds {
			lines = append(lines, "git "+strings.Join(cmd.Args, " "))
		}
		ui.Column().Style(s.Padding(spaceM), s.Gap(spaceS), s.Background(s.Palette.Surface), s.Width(s.Fill)).Children(func() {
			ui.Text(m.Reason).Style(s.FontSize(textSmall))
			ui.Text(redact.Control(strings.Join(lines, "\n"))).Style(s.Font("monospace"), s.FontSize(textSmall)).Selectable()
			if m.Daemon != "" {
				ui.Text(m.Daemon).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted)).Selectable()
			}
			ui.Row().Style(s.Gap(spaceM)).Children(func() {
				ui.Button(locales.MonitorTurnOn()).OnClick(a.on(func() {
					if _, err := t.s.TurnOnMonitor(*m); err != nil {
						a.notice = errText(err)
					}
				}))
				ui.Button(locales.MonitorNotNow()).OnClick(a.on(func() {
					t.s.DismissMonitor()
				}))
			})
		})
	})
}
