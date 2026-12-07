package ui

import (
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/redact"
	"ramus/locales"
)

// monitorOffer offers git's file system monitor and the untracked cache
// when status was slow, with the exact commands and what keeps running
// afterwards: the daemon outlives the app, which a user would not expect.
func (a *App) monitorOffer(t *tab) {
	m := t.s.State.Monitor
	if m == nil || t.s.Queue == nil {
		return
	}

	var lines []string
	for _, cmd := range m.Cmds {
		lines = append(lines, "git "+strings.Join(cmd.Args, " "))
	}
	ui.Column().Style(style.Padding(spaceM), style.Gap(spaceS), style.Background(style.Palette.Surface), style.Width(style.Fill)).Children(func() {
		ui.Text(m.Reason).Style(style.FontSize(textSmall))
		ui.Text(redact.Control(strings.Join(lines, "\n"))).Style(style.Font("monospace"), style.FontSize(textSmall)).Selectable()
		// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
		if m.Daemon != "" {
			ui.Text(m.Daemon).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted)).Selectable()
		}
		ui.Row().Style(style.Gap(spaceM)).Children(func() {
			// TODO(mygo 1.0): this handler changes a.notice, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
			ui.Button(locales.MonitorTurnOn()).OnClick(func() {
				if _, err := t.s.TurnOnMonitor(*m); err != nil {
					a.notice = errText(err)
				}
			})
			ui.Button(locales.MonitorNotNow()).OnClick(func() {
				t.s.DismissMonitor()
			})
		})
	})
}
