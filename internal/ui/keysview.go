package ui

import (
	"maps"
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// keysState is the dialog that rebinds shortcuts. A change is kept at
// once.
type keysState struct {
	open   bool
	filter string
	list   ui.ListState
	// recording is the command whose next chord is taken, "" none;
	// focus is set the frame recording starts, for its button to take the
	// focus and with it every key.
	recording string
	focus     bool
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

func (a *App) keysView() {
	ks := &a.keysUI
	if !ks.open {
		ks.recording = ""
		return
	}

	km := a.keys()
	// The commands the filter matches, under the headings of theirs.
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
	a.modal(&ks.open, func() {
		dialogBox().Style(style.Width(dialogWide)).Children(func() {
			ui.Text(locales.KeysTitle()).Style(style.FontWeight(style.Bold))
			// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep ks.filter in a *ui.Signal and pass it
			ui.TextInput(&ks.filter).Placeholder(locales.CommonFilter()).Label(locales.CommonFilter()).AutoFocus().Style(style.Width(style.Fill))
			ks.list.Label = func(i int) string {
				if shown[i].id == "" {
					return shown[i].heading
				}
				return locales.KeysListLabel(shown[i].name, chordsLabel(km.byID[shown[i].id]))
			}
			// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
			ui.List(&ks.list, len(shown), func(i int) {
				k := shown[i]
				if k.id == "" {
					ui.Text(k.heading).Style(style.FontSize(textSmall), style.FontWeight(style.Bold), style.TextColor(style.Palette.TextMuted), style.Padding(spaceM, insetX, spaceXS, insetX))
					return
				}
				ui.Row().Style(style.Padding(rowPadY, insetX), style.Gap(spaceM), style.Align(style.Center), style.Width(style.Fill)).Children(func() {
					ui.Text(k.name).Style(style.SingleLine(true), style.Grow(1))
					// Reset only where the user changed the default, and the
					// x only where there is a shortcut to take away: most rows
					// have neither.
					// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
					// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
					if _, set := a.Settings.Keys[k.id]; set && ui.Button(locales.KeysReset()).Clicked() {
						user := maps.Clone(a.Settings.Keys)
						delete(user, k.id)
						a.setKeys(user)
						ks.note = ""
					}
					a.recorder(k, km)
					ui.Row().Style(style.Width(rowHeight), style.Justify(style.Center)).Children(func() {
						// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … })
						if len(km.byID[k.id]) > 0 && closeButton(locales.KeysClearShortcut(k.name)).Clicked() {
							a.bind(k.id, nil, km)
						}
					})
				})
			}).Label(locales.KeysCommands()).Style(style.Height(420))
			// TODO(mygo 1.0): this loop runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			for _, e := range km.errs {
				ui.Text(e).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger)).Selectable()
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if ks.note != "" {
				ui.Text(ks.note).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
			}
			ui.Row().Children(func() {
				ui.Spacer()
				// TODO(mygo 1.0): this handler changes ks.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.CommonDone()).OnClick(func() {
					ks.open = false
				})
			})
		})
	})
}

// recorder is the button showing command k's shortcut; pressed, it takes
// the next chord typed as the new one.
func (a *App) recorder(k keyCommand, km *keymap) {
	ks := &a.keysUI
	on := ks.recording == k.id
	label := chordsLabel(km.byID[k.id])
	if len(km.byID[k.id]) == 0 {
		label = locales.KeysAddShortcut()
	}
	if on {
		label = locales.KeysTypeShortcut()
	}
	b := ui.Button(label).Style(style.Width(150))
	// TODO(mygo 1.0): Clicked() is gone: run the code in .OnClick(func() { … }) (left as it is: the if has an init, an else, or leaves the function)
	if b.Clicked() {
		if on {
			ks.recording = ""
		} else {
			ks.recording, ks.focus, ks.note = k.id, true, ""
		}
		return
	}
	if !on {
		return
	}
	if ks.focus {
		// TODO(mygo 1.0): .Focus() gives the focus once and returns nothing in 1.0 (called every frame, it kept it): in a view, .AutoFocus(); from a handler, el.Focus()
		b.Focus()
		ks.focus = false
	} else if !b.Focused() {
		ks.recording = "" // the focus went elsewhere
		return
	}
	for _, mods := range allMods {
		for key := range keyNames {
			// TODO(mygo 1.0): an element's shortcuts are .OnShortcut(mods, key, fn) in 1.0, or .OnKey(func(ev ui.KeyEvent) bool { … }) returning whether it took the key; window-wide, ui.Shortcut(mods, key, fn)
			if !b.Shortcut(mods, key) {
				continue
			}
			ks.recording = ""
			switch {
			case mods == 0 && key == ui.KeyEscape:
			case mods&^ui.Shift == 0 && key == ui.KeyTab:
			default:
				a.bind(k.id, &chord{mods, key}, km)
			}
			return
		}
	}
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
