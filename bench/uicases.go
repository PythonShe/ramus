package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	mygoui "github.com/egoist/mygo/ui"

	"ramus/internal/git/gitexe"
	"ramus/internal/git/run"
	"ramus/internal/git/trust"
	"ramus/internal/library"
	"ramus/internal/settings"
	"ramus/internal/ui"
	"ramus/locales"
)

// app is the app without a window: mygo's headless tester builds, lays
// out and paints its frames in software, so a frame's time here is the
// app's work and mygo's, without the GPU's.
type app struct {
	a       *ui.App
	tt      *mygoui.Tester
	r       *run.Runner
	updates chan func()
	// state is the folder of the app's state files, removed at close.
	state string
}

func newApp() (*app, error) {
	g, err := gitexe.Find(context.Background(), os.Getenv("PATH"))
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "ramus-bench-app")
	if err != nil {
		return nil, err
	}
	ts, err := trust.Load(filepath.Join(dir, "trust.json"))
	if err != nil {
		return nil, err
	}
	lib, err := library.Load(filepath.Join(dir, "library.json"))
	if err != nil {
		return nil, err
	}
	x := &app{r: run.New(g, os.Environ(), maxProcesses), updates: make(chan func(), 4096), state: dir}
	x.a = ui.NewApp(ui.Deps{Runner: x.r, Trust: ts, Library: lib, Settings: settings.Defaults,
		Update: func(fn func()) { x.updates <- fn }})
	x.tt = mygoui.NewTester(x.a.View, 1400, 900)
	return x, nil
}

// frame builds a frame and runs the updates that came, and returns how
// long both took: mygo applies what an update changed as the update
// returns, not in the frame that shows it, so a frame's cost on the main
// thread is the updates before it as well as itself.
func (x *app) frame() time.Duration {
	t0 := time.Now()
	x.tt.Frame()
	x.pump()
	return time.Since(t0)
}

// until frames, at most 60 a second, until ok, within d.
func (x *app) until(what string, d time.Duration, ok func() bool) error {
	deadline := time.Now().Add(d)
	for !ok() {
		x.frame()
		if time.Now().After(deadline) {
			return fmt.Errorf("timed out after %v waiting for %s", d, what)
		}
		select {
		case fn := <-x.updates:
			fn()
		case <-time.After(16 * time.Millisecond):
		}
	}
	return nil
}

// do changes the app's state from outside its window, as the app menu
// does, and tells it so.
func (x *app) do(fn func()) {
	fn()
	x.a.Changed()
}

func (x *app) close() {
	x.do(x.a.CloseAll)
	x.frame()
	os.RemoveAll(x.state)
}

func (x *app) shows(re *regexp.Regexp) bool {
	for _, s := range x.tt.Texts() {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

// frames is a frame-time histogram.
type frames []time.Duration

func (f frames) record(m *meter, prefix string) {
	if len(f) == 0 {
		return
	}
	s := append(frames(nil), f...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	at := func(q float64) time.Duration { return s[min(len(s)-1, int(q*float64(len(s))))] }
	m.time(prefix+"frame p50", at(0.5))
	m.time(prefix+"frame p95", at(0.95))
	m.time(prefix+"frame max", s[len(s)-1])
	buckets := []time.Duration{4 * time.Millisecond, 8 * time.Millisecond, 16700 * time.Microsecond, 33 * time.Millisecond}
	counts := make([]int, len(buckets)+1)
	for _, d := range s {
		i := sort.Search(len(buckets), func(i int) bool { return d <= buckets[i] })
		counts[i]++
	}
	m.fact(prefix+"frames", len(s))
	m.fact(prefix+"histogram", fmt.Sprintf("<=4ms:%d <=8ms:%d <=16.7ms:%d <=33ms:%d more:%d", counts[0], counts[1], counts[2], counts[3], counts[4]))
}

// save5000 saves 5,000 files at once in an open repository and measures
// the frames while the app catches up, and the git processes at once.
func save5000(m *meter) error {
	dir, err := made("save-5000", func(dir string) error { return fastImport(dir, 1, 5000, 5000) })
	if err != nil {
		return err
	}
	work := repoDir(dir)
	if _, err := git(work, nil, "reset", "-q", "--hard"); err != nil {
		return err
	}
	x, err := newApp()
	if err != nil {
		return err
	}
	defer x.close()
	x.do(func() { x.a.Open(work) })
	clean := regexp.MustCompile("^" + regexp.QuoteMeta(locales.ChangesNoLocal()) + "$")
	if err := x.until("the repository", time.Minute, func() bool { return x.shows(clean) }); err != nil {
		return err
	}
	var paths []string
	filepath.WalkDir(work, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".txt") && !strings.Contains(p, ".git"+string(filepath.Separator)) {
			paths = append(paths, p)
		}
		return nil
	})
	stamp := randomHex(4)
	var wg sync.WaitGroup
	t0 := time.Now()
	wg.Add(1)
	go func() {
		defer wg.Done()
		for _, p := range paths {
			os.WriteFile(p, []byte("saved "+stamp+"\n"), 0o644)
		}
	}()
	all := regexp.MustCompile("^" + regexp.QuoteMeta(locales.RepoSectionChangesCount(len(paths))) + "$")
	var fs frames
	peak := 0
	var settled, busy time.Duration
	deadline := time.Now().Add(2 * time.Minute)
	for settled == 0 || time.Since(t0) < settled+time.Second {
		next := time.Now().Add(16700 * time.Microsecond)
		fs = append(fs, busy+x.frame())
		busy = 0
		peak = max(peak, x.r.Running())
		if settled == 0 && x.shows(all) {
			settled = time.Since(t0)
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the status never showed the %d files", len(paths))
		}
		for time.Now().Before(next) {
			peak = max(peak, x.r.Running())
			select {
			case fn := <-x.updates:
				// Counted with the frame that shows it (frame).
				t1 := time.Now()
				fn()
				busy += time.Since(t1)
			case <-time.After(time.Millisecond):
			}
		}
	}
	wg.Wait()
	m.time("saved to status shown", settled)
	fs.record(m, "")
	m.fact("files", len(paths))
	m.fact("peak git processes", peak)
	return nil
}

// idle10 opens ten repositories and measures what the app uses while
// nothing happens.
func idle10(m *meter) error {
	var dirs []string
	for i := range 10 {
		dir, err := made(fmt.Sprintf("idle-%d", i), func(dir string) error { return fastImport(dir, 500, 2000, 5) })
		if err != nil {
			return err
		}
		dirs = append(dirs, repoDir(dir))
	}
	x, err := newApp()
	if err != nil {
		return err
	}
	defer x.close()
	for _, d := range dirs {
		x.do(func() { x.a.Open(d) })
	}
	clean := regexp.MustCompile("^" + regexp.QuoteMeta(locales.ChangesNoLocal()) + "$")
	if err := x.until("the repositories", 2*time.Minute, func() bool { return x.shows(clean) }); err != nil {
		return err
	}
	// Settle: the first reads and the watchers' start.
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); {
		x.frame()
		time.Sleep(16 * time.Millisecond)
	}
	const window = 30 * time.Second
	runtime.GC()
	cpu0 := cpuTime()
	updates, built := 0, 0
	end := time.Now().Add(window)
	for time.Now().Before(end) {
		// A window shows a frame only when asked for one.
		if x.tt.FrameRequested() {
			x.tt.Frame()
			built++
		}
		select {
		case fn := <-x.updates:
			updates++
			fn()
		case <-time.After(50 * time.Millisecond):
		}
	}
	used := cpuTime() - cpu0
	m.time("CPU used in 30 s idle", used)
	m.fact("CPU percent", fmt.Sprintf("%.2f", 100*used.Seconds()/window.Seconds()))
	m.fact("frames asked for", built)
	m.fact("updates", updates)
	m.fact("goroutines", runtime.NumGoroutine())
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	m.fact("heap in use", mib(int64(ms.HeapInuse)))
	m.fact("repositories", len(dirs))
	return nil
}

// scrollKernel scrolls the kernel's whole graph and jumps to its first
// commit.
func scrollKernel(m *meter) error {
	dir, err := m.fixture("linux")
	if err != nil {
		return err
	}
	x, err := newApp()
	if err != nil {
		return err
	}
	defer x.close()
	x.do(func() { x.a.Open(dir) })
	// The bar's History is there before the repository opens, and takes
	// a click once laid out: the click waits for it, as a user does.
	if err := x.until("History to click", time.Minute, func() bool { return x.tt.Click("History") == nil }); err != nil {
		return err
	}
	done := regexp.MustCompile(`^[\d,]+ commits$`) // the catalog groups thousands
	t0 := time.Now()
	if err := x.until("the whole history", 5*time.Minute, func() bool { return x.shows(done) }); err != nil {
		return err
	}
	m.time("history to its end, shown", time.Since(t0))
	for _, s := range x.tt.Texts() {
		if done.MatchString(s) {
			m.fact("commits", strings.TrimSuffix(s, " commits"))
		}
	}
	at, ok := x.tt.Find("Commits")
	if !ok {
		return fmt.Errorf("no list of commits")
	}
	// What moves as history came, the columns settling, comes to rest.
	x.live(time.Second)
	// Fling: 600 large wheel steps down the history, as a fast trackpad
	// swipe, each timed with the frames it takes. A step is 2400 DIP, as
	// a touchpad's, the step of the builds before mygo 1.0: their
	// figures compare.
	var fs frames
	before := strings.Join(x.tt.Texts(), "\n")
	cpu0 := cpuTime()
	for range 600 {
		// The scroll builds a frame, the refresh one more: a step costs
		// both.
		t0 := time.Now()
		x.tt.Scroll(mygoui.Point{X: at.X + at.W/2, Y: at.Y + 200}, 0, 2400)
		x.live(refresh)
		fs = append(fs, time.Since(t0))
	}
	if strings.Join(x.tt.Texts(), "\n") == before {
		return fmt.Errorf("the list did not scroll")
	}
	fs.record(m, "scroll: ")
	// Rows whose commits are read off the frame fill in after it: the
	// fling ends once they show, and its CPU, the work the steps' timing
	// misses on other goroutines included, counts until then.
	t2 := time.Now()
	loading := regexp.MustCompile("^" + regexp.QuoteMeta(locales.HistoryRowLoading()) + "$")
	if err := x.untilLive("the rows filled", time.Minute, func() bool { return !x.shows(loading) }); err != nil {
		return err
	}
	m.time("scroll: rows filled after the last step", time.Since(t2))
	m.time("scroll: CPU over the fling", cpuTime()-cpu0)
	x.live(time.Second)
	// The kernel's first commit, 2.6.12-rc2.
	const root = "1da177e4c3f41524e886b7f1b8a0c1fc7321cac2"
	if err := x.tt.Click("Go to hash or ref"); err != nil {
		return err
	}
	x.live(refresh)
	x.tt.Type(root)
	t1 := time.Now()
	x.tt.Key(0, mygoui.KeyEnter)
	shown := regexp.MustCompile(`^Linux-2\.6\.12-rc2`)
	if err := x.untilLive("the first commit", time.Minute, func() bool { return x.shows(shown) }); err != nil {
		return err
	}
	m.time("jump to the first commit", time.Since(t1))
	return nil
}

// refresh is a 60 Hz display's frame.
const refresh = time.Second / 60

// live moves the tester's clock on by d, running the frames a window
// would meanwhile, one a refresh while something moves, and the updates
// that came; it returns how long both took.
func (x *app) live(d time.Duration) time.Duration {
	t0 := time.Now()
	x.tt.Advance(d)
	x.pump()
	return time.Since(t0)
}

// pump runs the updates that came, and reports whether any did.
func (x *app) pump() bool {
	for ran := false; ; ran = true {
		select {
		case fn := <-x.updates:
			fn()
		default:
			return ran
		}
	}
}

// untilLive is until for a view whose clock runs: what animates runs to
// its end rather than asking for frames on a clock that stands still,
// and an update has a frame built, as a window's does.
func (x *app) untilLive(what string, d time.Duration, ok func() bool) error {
	deadline := time.Now().Add(d)
	last := time.Now()
	for !ok() {
		now := time.Now()
		x.tt.Advance(now.Sub(last))
		last = now
		if x.pump() {
			x.tt.Frame()
		}
		if ok() {
			return nil
		}
		if now.After(deadline) {
			return fmt.Errorf("timed out after %v waiting for %s", d, what)
		}
		select {
		case fn := <-x.updates:
			fn()
			x.tt.Frame()
		case <-time.After(refresh):
		}
	}
	return nil
}
