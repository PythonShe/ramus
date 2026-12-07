package ui

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/activity"
	"ramus/internal/libstats"
	"ramus/locales"
)

// libStatsState is the statistics across the library's repositories.
type libStatsState struct {
	open bool
	// scope is the group counted; "" for every repository.
	scope    string
	from, to string
	mine     bool
	err      string
	loader   *libstats.Loader
	repos    []libstats.Repo
	loading  bool
	loadedAt string // the scope repos were read for
	// sum is what is shown; summing is set while a newer one is counted.
	sum     *libstats.Summary
	summing bool
	sumGen  int
	table   tableState
	sort    ui.SortOrder
}

func (a *App) openLibStats() {
	s := &a.libStats
	s.open = true
	if !s.loading && s.loadedAt != "\x00"+s.scope {
		a.loadLibStats()
	}
}

// libScope returns the repositories the scope counts, and their names.
func (a *App) libScope() (paths, names []string) {
	s := &a.libStats
	all := a.Library.Search("")
	name := map[string]string{}
	for _, r := range all {
		name[r.Path] = r.Name
	}
	if s.scope == "" {
		for _, r := range all {
			paths, names = append(paths, r.Path), append(names, r.Name)
		}
		return paths, names
	}
	for _, g := range a.Library.Groups() {
		if g.Name != s.scope {
			continue
		}
		for _, p := range g.Paths {
			n := name[p]
			if n == "" {
				n = filepath.Base(p)
			}
			paths, names = append(paths, p), append(names, n)
		}
	}
	return paths, names
}

// loadLibStats reads the scope's repositories, one at a time.
func (a *App) loadLibStats() {
	s := &a.libStats
	if a.Runner == nil || a.Library == nil {
		return
	}
	if s.loader == nil {
		var trusted func(string) bool
		if ts := a.Trust; ts != nil {
			trusted = ts.Trusted
		}
		dir := ""
		if a.CacheDir != "" {
			dir = filepath.Join(a.CacheDir, "activity")
		}
		s.loader = libstats.New(a.Runner, trusted, dir, a.Update)
	}
	paths, names := a.libScope()
	s.repos = make([]libstats.Repo, len(paths))
	for i := range paths {
		s.repos[i] = libstats.Repo{Path: paths[i], Name: names[i]}
	}
	s.loading, s.loadedAt = len(paths) > 0, "\x00"+s.scope
	a.summarize()
	s.loader.Load(paths, names, func(i int, r libstats.Repo) {
		s.repos[i] = r
		if r.Done {
			s.loading = slices.ContainsFunc(s.repos, func(r libstats.Repo) bool { return !r.Done })
			a.summarize()
		} else if s.sum != nil && i < len(s.sum.Rows) {
			row := &s.sum.Rows[i]
			row.Read, row.Total = r.Read, r.Total
		}
	})
}

// summarize counts what is read under the controls, off the main thread.
func (a *App) summarize() {
	s := &a.libStats
	f := libstats.Filter{Mine: s.mine, Emails: a.Settings.Emails}
	since, err := parseDay(s.from)
	var until time.Time
	if err == nil {
		until, err = parseDay(s.to)
	}
	if err != nil {
		s.err = errText(err)
		return
	}
	s.err = ""
	if !since.IsZero() {
		f.Since = since.Unix()
	}
	if !until.IsZero() {
		f.Until = until.AddDate(0, 0, 1).Unix()
	}
	s.sumGen++
	gen, repos, today, update := s.sumGen, slices.Clone(s.repos), activity.DayOf(a.Now()), a.Update
	s.summing = true
	a.goWork(nil, func() {
		sum := libstats.Summarize(repos, f, today)
		update(func() {
			if s.sumGen == gen {
				s.sum, s.summing = &sum, false
			}
		})
	})
}

func (a *App) libStatsView() {
	s := &a.libStats
	if !s.open {
		if s.loading && s.loader != nil {
			// Closed before every repository was read: stop, and read
			// again when opened.
			s.loader.Cancel()
			s.loading, s.loadedAt = false, ""
		}
		return
	}

	a.modal(&s.open, func() {
		dialogBox().Style(style.Width(980), style.Height(740)).Children(func() {
			ui.Row().Style(style.Gap(spaceM), style.Align(style.Center)).Children(func() {
				ui.Text(locales.StatsLibraryTitle()).Style(style.FontWeight(style.Bold))
				a.libScopeMenu()
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep s.from in a *ui.Signal and pass it
				from := ui.TextInput(&s.from).Placeholder(locales.StatsFromPlaceholder()).Label(locales.StatsFrom()).Style(style.Width(fieldNarrow))
				// TODO(mygo 1.0): ui.TextInput takes a signal in 1.0, not a pointer: keep s.to in a *ui.Signal and pass it
				to := ui.TextInput(&s.to).Placeholder(locales.StatsToPlaceholder()).Label(locales.StatsTo()).Style(style.Width(fieldNarrow))
				// TODO(mygo 1.0): Submitted() is gone: run the code in .OnSubmit(func() { … })
				if from.Submitted() || to.Submitted() {
					a.summarize()
				}
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep s.mine in a *ui.Signal and pass it
				// TODO(mygo 1.0): Changed() is gone: .OnChange(fn) runs after the user changes the widget's value; ui.Watch or ui.Effect on its signal follow the app's writes too
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if ui.Checkbox(&s.mine, locales.StatsOnlyMine()).Changed() {
					a.summarize()
				}
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if s.err != "" {
					ui.Text(s.err).Style(style.FontSize(textSmall), style.TextColor(style.Palette.Danger), style.SingleLine(true))
				}
				ui.Spacer()
				// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				if done := countDone(s.repos); s.loading {
					ui.Text(locales.StatsReadRepositories(done, len(s.repos))).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
				}
			})
			sum := s.sum
			switch {
			case len(s.repos) == 0:
				emptyState(locales.StatsNoRepositories())
				return
			case sum == nil:
				loading("")
				return
			}
			ui.Row().Style(style.Gap(space3XL), style.Align(style.End)).Children(func() {
				ui.Text(strconv.Itoa(sum.Commits)).Style(style.FontSize(textDisplay), style.FontWeight(style.Bold))
				ui.Text(locales.StatsLibrarySummary(sum.Commits, sum.Contributors, sum.ActiveDays, len(sum.Rows))).Style(style.TextColor(style.Palette.TextMuted))
			})
			ui.Row().Style(style.Gap(space3XL), style.Width(style.Fill)).Children(func() {
				ui.Column().Style(style.Gap(spaceS)).Children(func() {
					ui.Text(locales.StatsByWeekdayAndHour()).Style(style.FontSize(textSmall), style.FontWeight(style.Bold))
					heatMap(&sum.Heat)
				})
				calendarStats(sum.Calendar)
			})
			ui.Column().Style(style.Gap(spaceS), style.Width(style.Fill)).Children(func() {
				ui.Text(locales.StatsDaysWithCommits()).Style(style.FontSize(textSmall), style.FontWeight(style.Bold))
				a.calendarView(sum)
			})
			a.compareTable(sum)
		})
	})
}

func countDone(repos []libstats.Repo) int {
	n := 0
	for _, r := range repos {
		if r.Done {
			n++
		}
	}
	return n
}

func (a *App) libScopeMenu() {
	s := &a.libStats
	label := locales.StatsAllRepositories()
	if s.scope != "" {
		label = s.scope
	}
	givesWay(ui.PopoverMenuButton(label, func(m *ui.Menu) {
		if m.Item(locales.StatsAllRepositories()).Chosen() && s.scope != "" {
			s.scope = ""
			a.loadLibStats()
		}
		for _, g := range a.Library.Groups() {
			if m.Item(g.Name).Chosen() && s.scope != g.Name {
				s.scope = g.Name
				a.loadLibStats()
			}
		}
	}))
}

// shade is the step of a sequential scale a count takes, 0 for none and
// 1 to 4 by its share of the most.
func shade(n, most int) int {
	if n <= 0 || most <= 0 {
		return 0
	}
	return min(4, (4*n+most-1)/most)
}

// shadeColor is one hue, light to dark with the count.
func shadeColor(step int) style.Color {
	if step == 0 {
		return style.Palette.TextMuted.Alpha(0.1)
	}
	return style.Palette.Accent.Alpha([]float32{0, 0.3, 0.5, 0.75, 1}[step])
}

// heatMap draws commits by weekday, Monday first, and hour.
func heatMap(heat *activity.Heat) {
	most := 0
	for _, row := range heat {
		for _, n := range row {
			most = max(most, n)
		}
	}
	const cell = 14
	ui.Column().Style(style.Gap(space2XS)).Children(func() {
		for i := range 7 {
			d := (i + 1) % 7
			ui.Row().Key(d).Style(style.Gap(space2XS), style.Align(style.Center)).Children(func() {
				ui.Text(locales.StatsWeekdayShort(weekdayDate(time.Weekday(d)))).Style(style.FontSize(textCaption), style.TextColor(style.Palette.TextMuted), style.Width(30))
				for h := range 24 {
					n := heat[d][h]
					tip := locales.StatsHeatTip(weekdayDate(time.Weekday(d)), fmt.Sprintf("%02d:00", h), fmt.Sprintf("%02d:59", h), n)
					// TODO(mygo 1.0): .Background(shadeColor(shade(n, most))) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Box().Key(h).Size(cell, cell).Style(style.Radius(2), style.Background(shadeColor(shade(n, most)))).
						Tooltip(tip).Label(tip).Role(ui.RoleImage)
				}
			})
		}
		ui.Row().Style(style.Gap(space2XS)).Children(func() {
			ui.Box().Style(style.Width(30))
			for h := 0; h < 24; h += 6 {
				ui.Textf("%02d", h).Style(style.FontSize(textCaption), style.TextColor(style.Palette.TextMuted), style.Width(6*cell+5*2+2))
			}
		})
	})
}

// calendarWeeks is how far back the calendar goes.
const calendarWeeks = 53

// calendarView shows a year of days, a week a column, ending with the
// range, and the streaks and busiest times beside it.
func (a *App) calendarView(sum *libstats.Summary) {
	s := &a.libStats
	end := activity.DayOf(a.Now())
	if until, err := parseDay(s.to); err == nil && !until.IsZero() {
		end = activity.DayOf(until)
	}
	// Columns start on Monday; day 0 (1970-01-01) was a Thursday.
	wd := (int(end)%7 + 7 + 3) % 7 // Monday 0
	first := end - int32(wd) - 7*(calendarWeeks-1)
	most := 0
	for d := first; d <= end; d++ {
		most = max(most, sum.Days[d])
	}
	const cell = 13
	ui.Column().Style(style.Gap(spaceXS)).Children(func() {
		ui.Row().Style(style.Gap(space2XS)).Children(func() {
			for w := range calendarWeeks {
				ui.Column().Key(w).Style(style.Gap(space2XS)).Children(func() {
					for i := range 7 {
						d := first + int32(7*w+i)
						if d > end {
							break
						}
						n := sum.Days[d]
						tip := locales.StatsCalendarTip(activity.Date(d), activity.Date(d).Format("2006-01-02"), n)
						// TODO(mygo 1.0): .Background(shadeColor(shade(n, most))) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Background(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
						ui.Box().Key(i).Size(cell, cell).Style(style.Radius(2), style.Background(shadeColor(shade(n, most)))).
							Tooltip(tip).Label(tip).Role(ui.RoleImage)
					}
				})
			}
		})
		ui.Row().Style(style.Width(style.Fill)).Children(func() {
			ui.Text(activity.Date(first).Format("2006-01-02")).Style(style.FontSize(textCaption), style.TextColor(style.Palette.TextMuted))
			ui.Spacer()
			ui.Text(activity.Date(end).Format("2006-01-02")).Style(style.FontSize(textCaption), style.TextColor(style.Palette.TextMuted))
		})
	})
}

// calendarStats says the streaks and the busiest day and month.
func calendarStats(cal activity.Calendar) {
	stat := func(title, value, detail string) {
		ui.Column().Style(style.Gap(space2XS), style.Width(150)).Children(func() {
			ui.Text(title).Style(style.FontSize(textCaption), style.TextColor(style.Palette.TextMuted))
			ui.Text(value).Style(style.FontWeight(style.Bold))
			if detail != "" {
				ui.Text(detail).Style(style.FontSize(textCaption), style.TextColor(style.Palette.TextMuted))
			}
		})
	}
	day := func(d int32) string { return activity.Date(d).Format("2006-01-02") }
	ui.Column().Style(style.Gap(spaceXL), style.Padding(space2XL, 0, 0, 0)).Children(func() {
		ui.Row().Style(style.Gap(spaceXL), style.Align(style.Start)).Children(func() {
			if cal.Longest > 0 {
				stat(locales.StatsLongestStreak(), locales.StatsDays(cal.Longest), locales.StatsToDay(day(cal.LongestEnd)))
			} else {
				stat(locales.StatsLongestStreak(), locales.StatsNone(), "")
			}
			stat(locales.StatsCurrentStreak(), locales.StatsDays(cal.Current), "")
		})
		if cal.BusiestCommits > 0 {
			ui.Row().Style(style.Gap(spaceXL), style.Align(style.Start)).Children(func() {
				stat(locales.StatsBusiestDay(), day(cal.Busiest), locales.StatsCommitCount(cal.BusiestCommits))
				stat(locales.StatsMostActiveMonth(), locales.StatsMonth(cal.Month), locales.StatsCommitCount(cal.MonthCommits))
			})
		}
	})
}

// compareTable is the repositories side by side.
func (a *App) compareTable(sum *libstats.Summary) {
	s := &a.libStats
	rows := slices.Clone(sum.Rows)
	if s.sort.Column == "" {
		s.sort = ui.SortOrder{Column: "Commits", Descending: true}
	}
	key := func(r libstats.Row) int64 {
		switch s.sort.Column {
		case "Active Days":
			return int64(r.Totals.ActiveDays)
		case "People":
			return int64(r.Totals.Contributors)
		case "Age":
			return -r.Born
		case "Size":
			return r.Size
		}
		return int64(r.Totals.Commits)
	}
	slices.SortStableFunc(rows, func(x, y libstats.Row) int {
		var o int
		if s.sort.Column == "Repository" {
			o = cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
		} else {
			o = cmp.Compare(key(x), key(y))
		}
		if s.sort.Descending {
			o = -o
		}
		return o
	})
	cols := []ui.TableColumn{
		{Title: locales.StatsRepository(), ID: "Repository", Sortable: true},
		{Title: locales.StatsCommits(), ID: "Commits", Width: 100, Align: style.End, Sortable: true},
		{Title: locales.StatsActiveDays(), ID: "Active Days", Width: 100, Align: style.End, Sortable: true},
		{Title: locales.StatsPeople(), ID: "People", Width: 80, Align: style.End, Sortable: true},
		{Title: locales.StatsAge(), ID: "Age", Width: 100, Align: style.End, Sortable: true},
		{Title: locales.StatsSize(), ID: "Size", Width: 90, Align: style.End, Sortable: true},
	}
	s.table.Sort = &s.sort
	s.table.Label = func(i int) string {
		r := rows[i]
		return locales.StatsNameCommits(r.Name, r.Totals.Commits)
	}
	now := a.Now().Unix()
	// A row being read, or whose read failed, says so under its name:
	// rows of two lines then, which the table's rows share.
	s.table.RowHeight = rowHeight
	for _, r := range rows {
		if r.Err != nil || r.Loading && r.Total > 0 {
			s.table.RowHeight = rowTallHeight
			break
		}
	}
	a.savedTable("libraryStats", &s.table, cols, len(rows), func(i, col int) {
		r := rows[i]
		k := s.table.ink(i)
		pending := r.Loading || r.Err != nil
		switch col {
		case 0:
			ui.Column().Children(func() {
				ui.Text(r.Name).Style(style.SingleLine(true))
				// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
				switch {
				case r.Err != nil:
					// TODO(mygo 1.0): .TextColor(k.Danger) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(errText(r.Err)).Style(style.FontSize(textCaption), style.TextColor(k.Danger), style.SingleLine(true)).Tooltip(errText(r.Err))
				case r.Loading && r.Total > 0:
					// TODO(mygo 1.0): .TextColor(k.Muted) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.TextColor(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
					ui.Text(locales.StatsReadingCommitsOf(r.Read, r.Total)).Style(style.FontSize(textCaption), style.TextColor(k.Muted), style.SingleLine(true))
				}
			})
		case 1:
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !pending {
				ui.Text(strconv.Itoa(r.Totals.Commits))
			} else if r.Loading {
				ui.Spinner().Size(12, 12).Label(locales.CommonLoading())
			}
		case 2:
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !pending {
				ui.Text(strconv.Itoa(r.Totals.ActiveDays))
			}
		case 3:
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !pending {
				ui.Text(strconv.Itoa(r.Totals.Contributors))
			}
		case 4:
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !pending && r.Born > 0 {
				ui.Text(age(now - r.Born))
			}
		case 5:
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !pending {
				ui.Text(byteSize(r.Size))
			}
		}
	}).Label(locales.StatsByRepository()).Style(style.Grow(1), style.MinHeight(180))
}

// age says a span of seconds in the largest unit that fits.
func age(secs int64) string {
	days := secs / 86400
	switch {
	case days >= 365:
		return locales.StatsYears(int(days / 365))
	case days >= 30:
		return locales.StatsMonths(int(days / 30))
	}
	return locales.StatsDays(int(max(days, 0)))
}
