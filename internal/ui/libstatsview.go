package ui

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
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
	ls := &a.libStats
	a.keep(func() {
		if !ls.open && ls.loading && ls.loader != nil {
			// Closed before every repository was read: stop, and read
			// again when opened.
			ls.loader.Cancel()
			ls.loading, ls.loadedAt = false, ""
		}
	})
	a.modal(&ls.open, func(ui.Element) {
		dialogBox().Style(s.Width(980), s.Height(740)).Children(func() {
			ui.Row().Style(s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				ui.Text(locales.StatsLibraryTitle()).Style(s.FontWeight(s.Bold))
				a.libScopeMenu()
				sum := a.on(a.summarize)
				ui.TextInput(field(a, &ls.from)).Placeholder(locales.StatsFromPlaceholder()).OnSubmit(sum).Label(locales.StatsFrom()).Style(s.Width(fieldNarrow))
				ui.TextInput(field(a, &ls.to)).Placeholder(locales.StatsToPlaceholder()).OnSubmit(sum).Label(locales.StatsTo()).Style(s.Width(fieldNarrow))
				ui.Checkbox(fieldThen(a, &ls.mine, a.summarize), locales.StatsOnlyMine())
				ui.Show(a.when(func() bool { return ls.err != "" }), func() {
					ui.Text(a.text(func() string { return ls.err })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.Danger), s.SingleLine(true))
				})
				ui.Spacer()
				ui.Show(a.when(func() bool { return ls.loading }), func() {
					ui.Text(a.text(func() string { return locales.StatsReadRepositories(countDone(ls.repos), len(ls.repos)) })).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
				})
			})
			// 0 with no repository to count, 1 while the first sum is
			// counted, 2 once there is one.
			ui.DynamicOn(live(a, func() int {
				switch {
				case len(ls.repos) == 0:
					return 0
				case ls.sum == nil:
					return 1
				}
				return 2
			}), func(state int) {
				switch state {
				case 0:
					emptyState(locales.StatsNoRepositories())
					return
				case 1:
					loading("")
					return
				}
				// The charts are made again for each sum counted, and for
				// the last day they show.
				type charts struct {
					sum *libstats.Summary
					end int32
				}
				ui.DynamicOn(live(a, func() charts { return charts{ls.sum, a.calendarEnd()} }), func(ch charts) {
					sum := ch.sum
					if sum == nil {
						return
					}
					ui.Row().Style(s.Gap(space3XL), s.Align(s.End)).Children(func() {
						ui.Text(strconv.Itoa(sum.Commits)).Style(s.FontSize(textDisplay), s.FontWeight(s.Bold))
						ui.Text(locales.StatsLibrarySummary(sum.Commits, sum.Contributors, sum.ActiveDays, len(sum.Rows))).Style(s.TextColor(s.Palette.TextMuted))
					})
					ui.Row().Style(s.Gap(space3XL), s.Width(s.Fill)).Children(func() {
						ui.Column().Style(s.Gap(spaceS)).Children(func() {
							ui.Text(locales.StatsByWeekdayAndHour()).Style(s.FontSize(textSmall), s.FontWeight(s.Bold))
							heatMap(&sum.Heat)
						})
						calendarStats(sum.Calendar)
					})
					ui.Column().Style(s.Gap(spaceS), s.Width(s.Fill)).Children(func() {
						ui.Text(locales.StatsDaysWithCommits()).Style(s.FontSize(textSmall), s.FontWeight(s.Bold))
						calendarView(sum, ch.end)
					})
				})
				a.compareTable()
			})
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
	ls := &a.libStats
	// Made again as the scope changes: the button's label is the one it
	// was made with.
	ui.DynamicOn(live(a, func() string {
		if ls.scope != "" {
			return ls.scope
		}
		return locales.StatsAllRepositories()
	}), func(label string) {
		givesWay(ui.PopoverMenuButton(label, func(m *ui.Menu) {
			m.Item(locales.StatsAllRepositories()).OnClick(a.on(func() {
				if ls.scope != "" {
					ls.scope = ""
					a.loadLibStats()
				}
			}))
			for _, g := range a.Library.Groups() {
				m.Item(g.Name).OnClick(a.on(func() {
					if ls.scope != g.Name {
						ls.scope = g.Name
						a.loadLibStats()
					}
				}))
			}
		}))
	})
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
func shadeColor(step int) s.Color {
	if step == 0 {
		return s.Palette.TextMuted.Alpha(0.1)
	}
	return s.Palette.Accent.Alpha([]float32{0, 0.3, 0.5, 0.75, 1}[step])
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
	ui.Column().Style(s.Gap(space2XS)).Children(func() {
		for i := range 7 {
			d := (i + 1) % 7
			ui.Row().Style(s.Gap(space2XS), s.Align(s.Center)).Children(func() {
				ui.Text(locales.StatsWeekdayShort(weekdayDate(time.Weekday(d)))).Style(s.FontSize(textCaption), s.TextColor(s.Palette.TextMuted), s.Width(30))
				for h := range 24 {
					n := heat[d][h]
					tip := locales.StatsHeatTip(weekdayDate(time.Weekday(d)), fmt.Sprintf("%02d:00", h), fmt.Sprintf("%02d:59", h), n)
					ui.Box().Style(s.Width(cell), s.Height(cell), s.Radius(2), s.Background(shadeColor(shade(n, most)))).
						Tooltip(tip).Label(tip).Role(ui.RoleImage)
				}
			})
		}
		ui.Row().Style(s.Gap(space2XS)).Children(func() {
			ui.Box().Style(s.Width(30))
			for h := 0; h < 24; h += 6 {
				ui.Textf("%02d", h).Style(s.FontSize(textCaption), s.TextColor(s.Palette.TextMuted), s.Width(6*cell+5*2+2))
			}
		})
	})
}

// calendarWeeks is how far back the calendar goes.
const calendarWeeks = 53

// calendarEnd is the last day the calendar shows: the end of the range
// typed, or today.
func (a *App) calendarEnd() int32 {
	end := activity.DayOf(a.clock())
	if until, err := parseDay(a.libStats.to); err == nil && !until.IsZero() {
		end = activity.DayOf(until)
	}
	return end
}

// calendarView shows a year of days, a week a column, ending with end,
// and the streaks and busiest times beside it.
func calendarView(sum *libstats.Summary, end int32) {
	// Columns start on Monday; day 0 (1970-01-01) was a Thursday.
	wd := (int(end)%7 + 7 + 3) % 7 // Monday 0
	first := end - int32(wd) - 7*(calendarWeeks-1)
	most := 0
	for d := first; d <= end; d++ {
		most = max(most, sum.Days[d])
	}
	const cell = 13
	ui.Column().Style(s.Gap(spaceXS)).Children(func() {
		ui.Row().Style(s.Gap(space2XS)).Children(func() {
			for w := range calendarWeeks {
				ui.Column().Style(s.Gap(space2XS)).Children(func() {
					for i := range 7 {
						d := first + int32(7*w+i)
						if d > end {
							break
						}
						n := sum.Days[d]
						tip := locales.StatsCalendarTip(activity.Date(d), activity.Date(d).Format("2006-01-02"), n)
						ui.Box().Style(s.Width(cell), s.Height(cell), s.Radius(2), s.Background(shadeColor(shade(n, most)))).
							Tooltip(tip).Label(tip).Role(ui.RoleImage)
					}
				})
			}
		})
		ui.Row().Style(s.Width(s.Fill)).Children(func() {
			ui.Text(activity.Date(first).Format("2006-01-02")).Style(s.FontSize(textCaption), s.TextColor(s.Palette.TextMuted))
			ui.Spacer()
			ui.Text(activity.Date(end).Format("2006-01-02")).Style(s.FontSize(textCaption), s.TextColor(s.Palette.TextMuted))
		})
	})
}

// calendarStats says the streaks and the busiest day and month.
func calendarStats(cal activity.Calendar) {
	stat := func(title, value, detail string) {
		ui.Column().Style(s.Gap(space2XS), s.Width(150)).Children(func() {
			ui.Text(title).Style(s.FontSize(textCaption), s.TextColor(s.Palette.TextMuted))
			ui.Text(value).Style(s.FontWeight(s.Bold))
			if detail != "" {
				ui.Text(detail).Style(s.FontSize(textCaption), s.TextColor(s.Palette.TextMuted))
			}
		})
	}
	day := func(d int32) string { return activity.Date(d).Format("2006-01-02") }
	ui.Column().Style(s.Gap(spaceXL), s.Padding(space2XL, 0, 0, 0)).Children(func() {
		ui.Row().Style(s.Gap(spaceXL), s.Align(s.Start)).Children(func() {
			if cal.Longest > 0 {
				stat(locales.StatsLongestStreak(), locales.StatsDays(cal.Longest), locales.StatsToDay(day(cal.LongestEnd)))
			} else {
				stat(locales.StatsLongestStreak(), locales.StatsNone(), "")
			}
			stat(locales.StatsCurrentStreak(), locales.StatsDays(cal.Current), "")
		})
		if cal.BusiestCommits > 0 {
			ui.Row().Style(s.Gap(spaceXL), s.Align(s.Start)).Children(func() {
				stat(locales.StatsBusiestDay(), day(cal.Busiest), locales.StatsCommitCount(cal.BusiestCommits))
				stat(locales.StatsMostActiveMonth(), locales.StatsMonth(cal.Month), locales.StatsCommitCount(cal.MonthCommits))
			})
		}
	})
}

// compareTable is the repositories side by side.
func (a *App) compareTable() {
	ls := &a.libStats
	if ls.sort.Column == "" {
		ls.sort = ui.SortOrder{Column: "Commits", Descending: true}
	}
	order := field(a, &ls.sort)
	rows := func() []libstats.Row {
		if ls.sum == nil {
			return nil
		}
		rows := slices.Clone(ls.sum.Rows)
		key := func(r libstats.Row) int64 {
			switch ls.sort.Column {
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
			if ls.sort.Column == "Repository" {
				o = cmp.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name))
			} else {
				o = cmp.Compare(key(x), key(y))
			}
			if ls.sort.Descending {
				o = -o
			}
			return o
		})
		return rows
	}
	cols := []ui.TableColumn{
		{Title: locales.StatsRepository(), ID: "Repository", Sortable: true},
		{Title: locales.StatsCommits(), ID: "Commits", Width: 100, Align: s.End, Sortable: true},
		{Title: locales.StatsActiveDays(), ID: "Active Days", Width: 100, Align: s.End, Sortable: true},
		{Title: locales.StatsPeople(), ID: "People", Width: 80, Align: s.End, Sortable: true},
		{Title: locales.StatsAge(), ID: "Age", Width: 100, Align: s.End, Sortable: true},
		{Title: locales.StatsSize(), ID: "Size", Width: 90, Align: s.End, Sortable: true},
	}
	k := plainInk()
	tbl := savedTable(a, "libraryStats", &ls.table, rows, func(r libstats.Row) string { return r.Path }, cols, func(r libstats.Row, col int) {
		pending := r.Loading || r.Err != nil
		switch col {
		case 0:
			ui.Column().Children(func() {
				ui.Text(r.Name).Style(s.SingleLine(true))
				switch {
				case r.Err != nil:
					ui.Text(errText(r.Err)).Style(s.FontSize(textCaption), s.TextColor(k.Danger), s.SingleLine(true)).Tooltip(errText(r.Err))
				case r.Loading && r.Total > 0:
					ui.Text(locales.StatsReadingCommitsOf(r.Read, r.Total)).Style(s.FontSize(textCaption), s.TextColor(k.Muted), s.SingleLine(true))
				}
			})
		case 1:
			if !pending {
				ui.Text(strconv.Itoa(r.Totals.Commits))
			} else if r.Loading {
				ui.Spinner().Label(locales.CommonLoading()).Style(s.Width(12), s.Height(12))
			}
		case 2:
			if !pending {
				ui.Text(strconv.Itoa(r.Totals.ActiveDays))
			}
		case 3:
			if !pending {
				ui.Text(strconv.Itoa(r.Totals.Contributors))
			}
		case 4:
			if !pending && r.Born > 0 {
				ui.Text(a.text(func() string { return age(a.clock().Unix() - r.Born) }))
			}
		case 5:
			if !pending {
				ui.Text(byteSize(r.Size))
			}
		}
	}).Sort(order).RowLabel(func(r libstats.Row) string { return locales.StatsNameCommits(r.Name, r.Totals.Commits) }).
		Label(locales.StatsByRepository()).Style(s.Grow(1), s.MinHeight(180))
	// A row being read, or whose read failed, says so under its name:
	// rows of two lines then, which the table's rows share.
	ui.Watch(live(a, func() float32 {
		if ls.sum != nil {
			for _, r := range ls.sum.Rows {
				if r.Err != nil || r.Loading && r.Total > 0 {
					return rowTallHeight
				}
			}
		}
		return rowHeight
	}), func(h, _ float32) { tbl.RowHeight(h) })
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
