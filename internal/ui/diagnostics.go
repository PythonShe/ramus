package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/locales"
)

// issueURL is where a user files a report, in their browser and in their
// own words: the app sends nothing.
const issueURL = "https://github.com/PythonShe/ramus/issues/new"

// diagState is the dialog showing the diagnostics the user may copy into
// a report, exactly as they would be copied.
type diagState struct {
	open bool
	// crash is the latest crash report, read off the main thread; crashName
	// its file, "" when there is none.
	crash, crashName string
	withCrash        bool
}

func (a *App) openDiagnostics() {
	a.diag = diagState{open: true}
	if a.Crash == nil {
		return
	}
	crash, update := a.Crash, a.Update
	a.goWork(nil, func() {
		names, _ := crash.Reports()
		if len(names) == 0 {
			return
		}
		data, err := os.ReadFile(names[0])
		if err != nil {
			return
		}
		update(func() { a.diag.crash, a.diag.crashName = string(data), filepath.Base(names[0]) })
	})
}

// diagnostics is the text copied: the app, OS and git; what each open
// repository needs of git; no path, name or content of a repository.
func (a *App) diagnostics() string {
	var b strings.Builder
	if a.Crash != nil {
		git := ""
		if a.Runner != nil {
			git = a.Runner.Git().Version.Raw
		}
		b.WriteString(a.Crash.Environment(git))
	} else {
		fmt.Fprintf(&b, "OS: %s/%s\n", runtime.GOOS, runtime.GOARCH)
	}
	if a.Runner != nil {
		fmt.Fprintf(&b, "Git processes running: %d\n", a.Runner.Running())
		if err := a.Runner.JobError(); err != nil {
			fmt.Fprintf(&b, "Git ran without a job object: %v\n", err)
		}
	}
	fmt.Fprintf(&b, "Open repositories: %d\n", len(a.tabs))
	for i, t := range a.tabs {
		fmt.Fprintf(&b, "  %d: %s\n", i+1, repoDiagnostics(t))
	}
	if n := a.Settings.FetchEvery(); n > 0 {
		fmt.Fprintf(&b, "Background fetch: every %d minutes\n", n)
	}
	if a.diag.withCrash && a.diag.crash != "" {
		b.WriteString("\n" + strings.TrimRight(a.diag.crash, "\n") + "\n")
	}
	return b.String()
}

func repoDiagnostics(t *tab) string {
	st := t.s.State
	r := t.s.Repo
	switch {
	case st.Opening:
		return "opening"
	case st.Err != nil, r == nil:
		return "could not open"
	}
	parts := []string{r.Caps.ObjectFormat, r.Caps.RefStorage + " refs"}
	if st.Restricted {
		parts = append(parts, "not trusted")
	}
	if f := st.Fallbacks; len(f) > 0 {
		parts = append(parts, "through git: "+strings.Join(f, ", "))
	}
	if st.Operation != "" {
		parts = append(parts, "in "+string(st.Operation))
	}
	if st.WatchErr != nil {
		parts = append(parts, "not watching")
	}
	if t.s.Panic != nil {
		parts = append(parts, "recovered a panic")
	}
	return strings.Join(parts, "; ")
}

func (a *App) diagnosticsView() {
	d := &a.diag
	if !d.open {
		return
	}
	text := a.diagnostics()
	a.modal(&d.open, func() {
		dialogBox().Style(style.Width(dialogWide)).Children(func() {
			ui.Text(locales.DiagnosticsTitle()).Style(style.FontWeight(style.Bold))
			ui.Text(locales.DiagnosticsNote()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
			ui.ScrollView().Style(style.MaxHeight(380), style.Width(style.Fill), style.Background(style.Palette.Surface)).Children(func() {
				ui.Text(text).Style(style.Font("monospace"), style.FontSize(textSmall), style.Padding(spaceM)).Selectable()
			})
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if d.crashName != "" {
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep d.withCrash in a *ui.Signal and pass it
				ui.Checkbox(&d.withCrash, locales.DiagnosticsIncludeCrash(d.crashName))
			}
			ui.Row().Style(style.Gap(spaceM)).Children(func() {
				// TODO(mygo 1.0): this handler changes a.openURL, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.DiagnosticsOpenIssue()).OnClick(func() {
					// A web page, for the browser: tools open files.
					a.openURL = issueURL
				})
				ui.Spacer()
				// TODO(mygo 1.0): this handler changes d.open, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.Button(locales.CommonClose()).OnClick(func() {
					d.open = false
				})
				// TODO(mygo 1.0): this handler changes a.clip, which the view now reads once: keep it in a signal (ui.NewSignal) and give the elements showing it the signal or a function
				ui.PrimaryButton(locales.DiagnosticsCopy()).OnClick(func() {
					a.clip = text
				})
			})
		})
	})
}
