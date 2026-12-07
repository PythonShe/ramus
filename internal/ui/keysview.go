package ui

import (
	"maps"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/locales"
)

// keysState is the dialog that rebinds shortcuts. A change is kept at
// once.
type keysState struct {
	open   bool
	filter string
	// recording is the command whose next chord is taken, "" none: its
	// button takes the focus, and with it every key.
	recording string
	// note says what the last change did besides the obvious.
	note string
}

func (a *App) openKeys() {
	a.keysUI = keysState{open: true}
}

// keyCommand is a command listed in the dialog; one with a heading and
// no id is the heading of the commands after it.
type keyCommand struct{ id, name, heading string }

// keyCommands are the commands a shortcut can run: the app's, then the
// user's actions and the tools found.
func (a *App) keyCommands() []keyCommand {
	var out []keyCommand
	for _, kc := range a.keyRows() {
		if kc.id != "" {
			out = append(out, kc)
		}
	}
	return out
}

// keyRows are the dialog's rows: the commands of keyCommands under the
// headings of their groups.
func (a *App) keyRows() []keyCommand {
	var out []keyCommand
	for _, g := range commandGroups {
		out = append(out, keyCommand{heading: g.heading()})
		for _, b := range g.cmds {
			out = append(out, keyCommand{id: b.id, name: b.name()})
		}
	}
	var own []keyCommand
	for _, x := range a.Settings.Actions {
		if x.On == "" {
			own = append(own, keyCommand{id: actionID(x.Name), name: x.Name})
		}
	}
	if len(own) > 0 {
		out = append(append(out, keyCommand{heading: locales.KeysGroupActions()}), own...)
	}
	if len(a.palette.tools) > 0 {
		out = append(out, keyCommand{heading: locales.KeysGroupTools()})
		for _, tl := range a.palette.tools {
			out = append(out, keyCommand{id: toolID(tl.Name), name: locales.PaletteOpenIn(toolName(tl.Name))})
		}
	}
	return out
}

// allMods are every combination of modifiers a chord may hold.
var allMods = func() []ui.Modifiers {
	var out []ui.Modifiers
	for _, m := range []ui.Modifiers{0, ui.Ctrl, ui.Alt, ui.Super} {
		for _, n := range []ui.Modifiers{0, ui.Ctrl, ui.Alt, ui.Super} {
			for _, s := range []ui.Modifiers{0, ui.Shift} {
				if mods := m | n | s; !slices.Contains(out, mods) {
					out = append(out, mods)
				}
			}
		}
	}
	return out
}()

// key is the key of k among the dialog's rows: a command's id, or a
// heading's text, which no id starts with.
func (k keyCommand) key() string {
	if k.id == "" {
		return "\x00" + k.heading
	}
	return k.id
}

// shownKeys are the dialog's rows the filter matches: the commands, under
// the headings of theirs.
func (a *App) shownKeys() []keyCommand {
	ks := &a.keysUI
	var shown []keyCommand
	words := strings.Fields(strings.ToLower(ks.filter))
	for _, k := range a.keyRows() {
		name := strings.ToLower(k.name)
		if k.id == "" || !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(name, w) }) {
			shown = append(shown, k)
		}
	}
	for i := len(shown) - 1; i >= 0; i-- {
		// A heading whose commands the filter left out goes too.
		if shown[i].id == "" && (i == len(shown)-1 || shown[i+1].id == "") {
			shown = slices.Delete(shown, i, i+1)
		}
	}
	return shown
}

func (a *App) keysView() {
	ks := &a.keysUI
	a.keep(func() {
		if !ks.open {
			ks.recording = ""
		}
	})
	a.modal(&ks.open, func(ui.Element) {
		dialogBox().Style(s.Width(dialogWide)).Children(func() {
			ui.Text(locales.KeysTitle()).Style(s.FontWeight(s.Bold))
			ui.TextInput(field(a, &ks.filter)).Placeholder(locales.CommonFilter()).Label(locales.CommonFilter()).AutoFocus().Style(s.Width(s.Fill))
			ui.List(live(a, a.shownKeys), keyCommand.key, func(k keyCommand, _ ui.ListRow) {
				if k.id == "" {
					ui.Text(k.heading).Style(s.FontSize(textSmall), s.FontWeight(s.Bold), s.TextColor(s.Palette.TextMuted), s.Padding(spaceM, insetX, spaceXS, insetX))
					return
				}
				ui.Row().Style(s.Padding(rowPadY, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill)).Children(func() {
					ui.Text(k.name).Style(s.SingleLine(true), s.Grow(1))
					// Reset only where the user changed the default, and the
					// x only where there is a shortcut to take away: most rows
					// have neither.
					ui.Show(a.when(func() bool { _, set := a.Settings.Keys[k.id]; return set }), func() {
						ui.Button(locales.KeysReset()).OnClick(a.on(func() {
							user := maps.Clone(a.Settings.Keys)
							delete(user, k.id)
							a.setKeys(user)
							ks.note = ""
						}))
					})
					a.recorder(k)
					ui.Row().Style(s.Width(rowHeight), s.Justify(s.Center)).Children(func() {
						ui.Show(a.when(func() bool { return len(a.keys().byID[k.id]) > 0 }), func() {
							closeButton(locales.KeysClearShortcut(k.name)).OnClick(a.on(func() {
								a.bind(k.id, nil, a.keys())
							}))
						})
					})
				})
			}).RowLabel(func(k keyCommand) string {
				if k.id == "" {
					return k.heading
				}
				return locales.KeysListLabel(k.name, chordsLabel(a.keys().byID[k.id]))
			}).Label(locales.KeysCommands()).Style(s.Height(420))
			// One line of each: the errors of the keys set in the file.
			ui.DynamicOn(live(a, func() string { return strings.Join(a.keys().errs, "\x00") }), func(errs string) {
				if errs == "" {
					return
				}
				for _, e := range strings.Split(errs, "\x00") {
					ui.Text(e).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger)).Selectable()
				}
			})
			ui.Show(a.when(func() bool { return ks.note != "" }), func() {
				ui.Text(a.text(func() string { return ks.note })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
			})
			ui.Row().Children(func() {
				ui.Spacer()
				ui.Button(locales.CommonDone()).OnClick(a.on(func() {
					ks.open = false
				}))
			})
		})
	})
}

// recorder is the button showing command k's shortcut; pressed, it takes
// the next chord typed as the new one.
func (a *App) recorder(k keyCommand) {
	ks := &a.keysUI
	on := func() bool { return ks.recording == k.id }
	var b ui.Element
	b = ui.Button(a.text(func() string {
		switch {
		case on():
			return locales.KeysTypeShortcut()
		case len(a.keys().byID[k.id]) == 0:
			return locales.KeysAddShortcut()
		}
		return chordsLabel(a.keys().byID[k.id])
	})).Style(s.Width(150)).OnClick(a.on(func() {
		if on() {
			ks.recording = ""
			return
		}
		ks.recording, ks.note = k.id, ""
		// It takes every key while it records.
		b.Focus()
	})).OnFocus(func(focused bool) {
		if !focused && on() {
			ks.recording = "" // the focus went elsewhere
			a.changed()
		}
	}).OnKey(func(ev ui.KeyEvent) bool {
		if !on() || !slices.Contains(allMods, ev.Mods) {
			return false
		}
		if _, ok := keyNames[ev.Key]; !ok {
			return false
		}
		ks.recording = ""
		switch {
		case ev.Mods == 0 && ev.Key == ui.KeyEscape:
		case ev.Mods&^ui.Shift == 0 && ev.Key == ui.KeyTab:
		default:
			a.bind(k.id, &chord{ev.Mods, ev.Key}, a.keys())
		}
		a.changed()
		return true
	})
}

// bind makes k the one shortcut of command id, taking it from the
// command that had it; nil leaves id with none.
func (a *App) bind(id string, k *chord, km *keymap) {
	user := maps.Clone(a.Settings.Keys)
	if user == nil {
		user = map[string][]string{}
	}
	user[id] = []string{}
	a.keysUI.note = ""
	if k != nil {
		user[id] = []string{k.String()}
		if other := km.owner(*k); other != "" && other != id {
			var left []string
			for _, o := range km.byID[other] {
				if o != *k {
					left = append(left, o.String())
				}
			}
			user[other] = append([]string{}, left...)
			a.keysUI.note = locales.KeysNoLongerRuns(k.label(), a.commandName(other))
		} else if item := a.roleOf(*k); item != "" {
			a.keysUI.note = locales.KeysNoLongerRuns(k.label(), item)
		}
	}
	a.setKeys(user)
}

// roleOf is the label of the app menu's item with a role whose shortcut
// is k, "" none: a command bound to k takes the key from it.
func (a *App) roleOf(k chord) string {
	if a.RoleKeys == nil {
		return ""
	}
	roles := a.RoleKeys()
	for _, acc := range slices.Sorted(maps.Keys(roles)) {
		if rk, err := parseChord(acc); err == nil && rk == k {
			return roles[acc]
		}
	}
	return ""
}

func (a *App) setKeys(user map[string][]string) {
	if len(user) == 0 {
		user = nil
	}
	a.Settings.Keys = user
	a.keepSettings()
}

// commandName is what the dialog calls command id.
func (a *App) commandName(id string) string {
	for _, k := range a.keyCommands() {
		if k.id == id {
			return k.name
		}
	}
	return id
}

// chordsLabel lists chords as the platform shows them.
func chordsLabel(ks []chord) string {
	if len(ks) == 0 {
		return locales.KeysNone()
	}
	labels := make([]string, len(ks))
	for i, k := range ks {
		labels[i] = k.label()
	}
	return strings.Join(labels, ", ")
}
