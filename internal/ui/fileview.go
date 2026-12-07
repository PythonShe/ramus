package ui

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/pathsafe"
	"ramus/internal/git/redact"
	"ramus/internal/git/refs"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// fileState is a tab's view of one file or folder: its history, or its
// lines blamed on commits.
type fileState struct {
	path  string // relative to the work tree; a folder ends in "/"
	blame int    // 0 history, 1 blame, linesMode a line history

	follow, noMerges bool
	logKey           string
	logFor           *refs.List
	logLoading       bool
	commits          []session.FileCommit
	// keys are the commits' keys in the list, as their order.
	keys    []string
	limited bool
	logErr  string
	list    tableState
	chosen  int
	detail  commitView
	detailW float32

	blameKey   string
	text       []byte
	starts     []int32 // where each line starts in text
	lineCommit []int32 // the commit each line is blamed on, -1 not yet
	bcommits   []session.BlameCommit
	blameDone  bool
	blameErr   string
	// blameN numbers the texts blamed, for the list of their lines.
	blameN  int
	bpicked *ui.Set[int] // blame rows chosen together
	cancel  func()
	// blameScroll is where the blame of the file was scrolled: its list
	// is made anew for each text blamed, as the mode comes back to it
	// and as the page shows again.
	blameScroll keptScroll[string]

	// stamp is the blame's key as of stampFor, once read off the main
	// thread: the file, HEAD and the file's stat (blameStamp). blameFor
	// is the stampFor a blame keyed by the path alone started under.
	stamp, stampFor, blameFor string
	// logN numbers the reads of the history: the file chosen again
	// after another asks again, and only the last read lands.
	logN int

	lines lineHistory
}

func newFileState() fileState {
	return fileState{chosen: -1, follow: true, detailW: 560, detail: commitView{}, bpicked: ui.NewSet[int]()}
}

// showFile opens the view of path (relative to t's work tree).
func (a *App) showFile(t *tab, path string, blame bool) {
	fs := &t.file
	if fs.path != path {
		fs.path, fs.chosen, fs.commits, fs.keys = path, -1, nil, nil
		// Another file's history starts at its top.
		fs.list.scrolls = nil
		fs.detail.want = path
		fs.lines = lineHistory{}
		fs.bpicked.Clear()
	}
	fs.blame = 0
	if blame {
		fs.blame = 1
	}
	t.sel = "file"
}

// ShowFile opens the repository holding abs, a file or folder, at its
// history, or its blame when blame is set: the tab of a repository open
// already when one holds it. Where abs is gets worked out off the main
// thread, as resolving symbolic links and reading the disk would hang
// the window on a volume that stopped answering; what an ask finds is
// dropped once another was made after it.
func (a *App) ShowFile(abs string, blame bool) {
	// A file still waiting for its repository is no longer wanted.
	a.pendingFile = pendingFile{asked: a.pendingFile.asked + 1}
	n := a.pendingFile.asked
	type open struct {
		t    *tab
		root string
	}
	var tabs []open
	for _, t := range a.tabs {
		if r := t.s.Repo; r != nil {
			tabs = append(tabs, open{t, r.WorkTree})
		}
	}
	update, real := a.Update, a.realPath()
	a.goWork(nil, func() {
		for _, o := range tabs {
			if rel, ok := within(o.root, abs, real); ok {
				update(func() {
					if a.pendingFile.asked != n {
						return
					}
					if i := slices.Index(a.tabs, o.t); i >= 0 {
						a.active = i
						a.showFile(o.t, rel, blame)
						return
					}
					// Closed meanwhile: opened again for it.
					dir := abs
					if !strings.HasSuffix(rel, "/") {
						dir = filepath.Dir(abs)
					}
					a.openFor(abs, dir, blame, n)
				})
				return
			}
		}
		dir := abs
		if isDir, err := statDir(abs); err != nil || !isDir {
			dir = filepath.Dir(abs)
		}
		update(func() {
			if a.pendingFile.asked == n {
				a.openFor(abs, dir, blame, n)
			}
		})
	})
}

// openFor opens the repository at dir to show abs, asked as ask n, once
// it is open: here, or in the window that has it open already, which
// Open would only bring forward.
func (a *App) openFor(abs, dir string, blame bool, n int) {
	clean := cleanPath(dir)
	here := slices.ContainsFunc(a.tabs, func(t *tab) bool { return t.is(clean) })
	if !here && a.Runner != nil && a.ShowFileOpen != nil && a.ShowFileOpen(clean, abs, blame) {
		return
	}
	a.Open(dir)
	a.pendingFile = pendingFile{abs: abs, blame: blame, dir: clean, asked: n}
}

// HoldsFile reports whether a repository open here has abs in its work
// tree, as abs is spelled: it does not touch the disk.
func (a *App) HoldsFile(abs string) bool {
	abs = cleanPath(abs)
	return slices.ContainsFunc(a.tabs, func(t *tab) bool {
		r := t.s.Repo
		if r == nil {
			return false
		}
		return slices.ContainsFunc([]string{t.s.Path, t.real, r.WorkTree}, func(root string) bool {
			rel, err := filepath.Rel(root, abs)
			return root != "" && err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
		})
	})
}

// realPath resolves a path's symbolic links, off the main thread:
// pathsafe.Real, or what a test put in its place to make it slow.
func (a *App) realPath() func(string) (string, error) {
	if resolve := a.resolve; resolve != nil {
		return func(p string) (string, error) { return resolve(p), nil }
	}
	return pathsafe.Real
}

type pendingFile struct {
	abs   string
	blame bool
	// dir is the folder opened for it, as its tab names it: the tab
	// that alone can show it, which may not be open yet when git is
	// still being looked for.
	dir string
	// asked counts the files asked for (ShowFile): what is found for one
	// lands only while no other was asked since.
	asked int
}

// resolvePending shows a file asked for before its repository was open,
// once that repository is: where it is in the work tree is worked out
// off the main thread, which resolving symbolic links may hold up, and
// once, so a file the repository turned out not to hold is not looked
// for again each frame.
func (a *App) resolvePending(t *tab) {
	p := a.pendingFile
	if p.abs == "" || !t.is(p.dir) || t.s.Repo == nil {
		return
	}
	a.pendingFile = pendingFile{asked: p.asked}
	root, update, real := t.s.Repo.WorkTree, a.Update, a.realPath()
	a.goWork(t, func() {
		if rel, ok := within(root, p.abs, real); ok {
			update(func() {
				if a.pendingFile.asked == p.asked {
					a.showFile(t, rel, p.blame)
				}
			})
		}
	})
}

// within is abs relative to root, with "/" for a folder, when it is in
// it, as given or with symbolic links resolved by real. It reads the
// disk.
func within(root, abs string, real func(string) (string, error)) (string, bool) {
	for _, fix := range []func(string) (string, error){func(p string) (string, error) { return p, nil }, real} {
		r, err1 := fix(root)
		p, err2 := fix(abs)
		if err1 != nil || err2 != nil {
			continue
		}
		rel, err := filepath.Rel(r, p)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		rel = filepath.ToSlash(rel)
		if isDir, _ := statDir(abs); isDir {
			rel += "/"
		}
		return rel, true
	}
	return "", false
}

// fileMode is what the file view shows of its file.
type fileMode int

const (
	modeHistory fileMode = iota
	modeBlame
	modeLines
)

func (a *App) fileView(t *tab) {
	fs := &t.file
	// A line history asked of lines no longer known shows the history.
	a.keep(func() {
		if fs.blame == linesMode && fs.lines.from == 0 {
			fs.blame = 0
		}
	})
	ui.DynamicOn(live(a, func() string { return fs.path }), func(path string) {
		folder := strings.HasSuffix(path, "/")
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Row().Style(s.Padding(barPadY, insetX), s.MinHeight(barHeight), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
				shown, _ := showPath(path)
				pathLabel(shown).Style(s.FontWeight(s.Bold), s.Grow(1))
				ui.Show(a.when(func() bool { return fs.blame == 0 }), func() {
					if !folder {
						ui.Checkbox(field(a, &fs.follow), locales.FileHistoryFollowRenames())
					}
					ui.Checkbox(field(a, &fs.noMerges), locales.FileHistoryHideMerges())
				})
				if folder {
					return
				}
				// The modes offered: a line history's once lines were asked.
				ui.DynamicOn(live(a, func() string {
					if fs.lines.from > 0 {
						return fs.lines.label()
					}
					return ""
				}), func(lines string) {
					modes := []string{locales.RepoSectionHistory(), locales.FileHistoryBlame()}
					if lines != "" {
						modes = append(modes, lines)
					}
					ui.Segmented(field(a, &fs.blame), modes...)
				})
			})
			ui.DynamicOn(live(a, func() fileMode {
				switch {
				case folder:
				case fs.blame == 1:
					return modeBlame
				case fs.blame == linesMode && fs.lines.from > 0:
					return modeLines
				}
				return modeHistory
			}), func(m fileMode) {
				switch m {
				case modeBlame:
					a.blameView(t)
				case modeLines:
					a.lineHistoryView(t)
				default:
					a.fileHistory(t)
				}
			})
		})
	})
}

// fileShown reports whether the session is told the file view shows,
// which the reads of the view's keepers wait for: one started before,
// or after the view was left and before it goes, would be cancelled, or
// would outlive it.
func fileShown(t *tab) bool { return t.shown == "file" }

// readFileLog reads the history of the file shown again when it is
// another file, followed otherwise, or the refs moved.
func (a *App) readFileLog(t *tab) {
	fs := &t.file
	key := fs.path + "\x00" + strconv.FormatBool(fs.follow) + strconv.FormatBool(fs.noMerges)
	// Another file, or the same followed otherwise, is read at once; a
	// read of what was shown before lands nowhere.
	if key == fs.logKey && (t.s.State.Refs == fs.logFor || fs.logLoading) {
		return
	}
	fs.logKey, fs.logFor, fs.logLoading = key, t.s.State.Refs, true
	fs.logN++
	n := fs.logN
	t.s.FileLog(fs.path, session.FileLogOptions{Follow: fs.follow, NoMerges: fs.noMerges}, func(cs []session.FileCommit, limited bool, err error) {
		if fs.logN != n {
			return
		}
		fs.logLoading = false
		if reopened(err) {
			// Read again as shown next, the commits shown staying.
			fs.logKey = ""
			return
		}
		var chosen []byte
		if fs.chosen >= 0 && fs.chosen < len(fs.commits) {
			chosen = fs.commits[fs.chosen].OID
		}
		fs.commits, fs.limited, fs.logErr, fs.chosen = cs, limited, "", -1
		fs.keys = make([]string, len(cs))
		for i, c := range cs {
			fs.keys[i] = string(c.OID)
			if bytes.Equal(c.OID, chosen) {
				fs.chosen = i
			}
		}
		if err != nil {
			fs.logErr = errText(err)
		}
	})
}

func (a *App) fileHistory(t *tab) {
	fs := &t.file
	a.keep(func() {
		if fileShown(t) {
			a.readFileLog(t)
		}
	})
	chosen := func() bool { return fs.chosen >= 0 && fs.chosen < len(fs.commits) }
	// listed is what the list's pane shows: why there is no list, or the
	// list.
	type listed struct {
		err           string
		none, loading bool
	}
	a.listBesideCommit(&fs.detailW, 560, &fs.detail, a.when(chosen), func() {
		ui.DynamicOn(live(a, func() listed {
			// A read again leaves the list as it is.
			none := fs.commits == nil
			return listed{fs.logErr, none, none && fs.logLoading}
		}), func(l listed) {
			switch {
			case l.err != "":
				errorMessage(l.err)
			case l.none:
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					if l.loading {
						ui.Spinner().Label(locales.CommonLoading())
						return
					}
					ui.Text(locales.FileHistoryNoCommits()).Style(s.TextColor(s.Palette.TextMuted))
				})
			default:
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
					ui.Show(a.when(func() bool { return fs.limited }), func() {
						ui.Text(locales.FileHistoryLatest(session.MaxFileLog)).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted), s.Padding(0, insetX))
					})
					tbl := a.fileCommits(t, "fileHistory", &fs.list, &fs.chosen, func() []session.FileCommit { return fs.commits },
						func() []string { return fs.keys }, true)
					tbl.Label(locales.FileHistoryFileCommits()).Style(s.Grow(1))
					// The rows, not the table around them, take the focus.
					pointWhileMade(&fs.detail.list, tbl.Rows.Element)
				})
			}
		})
	}, func() {
		id := func() []byte {
			if chosen() {
				return fs.commits[fs.chosen].OID
			}
			return nil
		}
		// The file is chosen in the commit at the path it had there,
		// before the commit's detail reads it.
		a.keep(func() {
			if !chosen() {
				return
			}
			c := fs.commits[fs.chosen]
			if c.Path != "" && !bytes.Equal(c.OID, fs.detail.id) {
				fs.detail.want = c.Path
			}
		})
		a.commitDetail(t, live(a, id), &fs.detail)
	}).Style(s.Width(s.Fill), s.Height(s.Fill))
}

// fileCommits is the table of the commits of the file shown, saved as
// key, whose chosen row is *chosen: its history, or a line history's.
// restore offers to put the file back as a commit had it.
func (a *App) fileCommits(t *tab, key string, ts *tableState, chosen *int, items func() []session.FileCommit, keys func() []string, restore bool) *ui.TableElement[session.FileCommit, string] {
	fs := &t.file
	sel := chosenKey(a, chosen, live(a, keys))
	oid := func(fc session.FileCommit) string { return string(fc.OID) }
	tbl := savedTable(a, key, ts, items, oid, commitColumns(), func(fc session.FileCommit, col int) {
		a.fileCommitCell(ts.ink(func() bool { return sel.Get() == string(fc.OID) }), fc, fs.path, col)
	}).Select(sel).
		RowLabel(func(fc session.FileCommit) string {
			return locales.FileHistoryCommit(redact.Control(fc.Subject), redact.Control(fc.Author), ago(a.Now(), fc.Time))
		}).
		CellMenu(func(m *ui.Menu, fc session.FileCommit, _ int) {
			m.Item(locales.FileHistoryShowInHistory()).OnClick(a.on(func() {
				t.sel = "history"
				a.chooseCommit(t, fc.OID)
			}))
			m.Item(locales.CommonCopyHash()).OnClick(a.on(func() {
				a.clip = hex.EncodeToString(fc.OID)
			}))
			if restore && (fc.Path == "" || fc.Path == fs.path) {
				a.restoreFromItem(m, t, fs.path, hex.EncodeToString(fc.OID), "")
			}
			a.commitItems(m, t, fc.OID, fc.Merges)
		})
	keepTop(tbl.Rows, live(a, items), oid)
	return tbl
}

// fileCommitCell builds column col (commitColumns) of a commit in the
// history of the file at path, which says where the file was when the
// commit had it at another path.
func (a *App) fileCommitCell(k ink, fc session.FileCommit, path string, col int) {
	switch col {
	case 0:
		ui.Row().Style(s.Grow(1), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
			ui.Text(redact.Control(fc.Subject)).Style(s.SingleLine(true), s.Grow(1))
			if fc.Path != "" && fc.Path != path {
				shown, _ := showPath(fc.Path)
				mutedCell(k, locales.FileHistoryAsPath(shown)).Style(s.MaxWidth(200))
			}
		})
	case 1:
		mutedCell(k, redact.Control(fc.Author))
	case 2:
		mutedCell(k, func() string { return ago(a.clock(), fc.Time) })
	case 3:
		hashCell(k, fc.OID)
	}
}

// loadBlame blames the file again when it, or HEAD, changed.
func (a *App) loadBlame(t *tab) {
	fs := &t.file
	key, ok := a.blameStamp(t)
	if !ok || key == fs.blameKey {
		return
	}
	fs.blameKey, fs.blameFor = key, fs.stampFor
	// Only when it holds lines: a keeper runs first as its view is made,
	// where a write is a mistake, and there is nothing to clear then.
	if fs.bpicked.PeekLen() > 0 {
		fs.bpicked.Clear()
	}
	if fs.cancel != nil {
		fs.cancel()
	}
	fs.text, fs.starts, fs.lineCommit, fs.bcommits, fs.blameDone, fs.blameErr = nil, nil, nil, nil, false, ""
	fs.cancel = t.s.Blame(fs.path, func(text []byte, err error) {
		if err != nil {
			fs.blameErr, fs.blameDone = errText(err), true
			return
		}
		fs.text = text
		fs.blameN++
		fs.starts = fs.starts[:0]
		for i := 0; i < len(text); {
			fs.starts = append(fs.starts, int32(i))
			j := bytes.IndexByte(text[i:], '\n')
			if j < 0 {
				break
			}
			i += j + 1
		}
		fs.lineCommit = make([]int32, len(fs.starts))
		for i := range fs.lineCommit {
			fs.lineCommit[i] = -1
		}
	}, func(u session.BlameUpdate) {
		fs.bcommits = append(fs.bcommits, u.Commits...)
		for _, g := range u.Groups {
			for l := g.Start; l < g.Start+g.Lines && l < len(fs.lineCommit); l++ {
				fs.lineCommit[l] = int32(g.Commit)
			}
		}
		if u.Done && reopened(u.Err) {
			// Blamed again as shown next, still loading till then.
			fs.blameKey = ""
			return
		}
		if u.Done {
			fs.blameDone = true
			if u.Err != nil {
				fs.blameErr = errText(u.Err)
			}
		}
	})
}

// dropBlame stops the blame and lets go of it, as the view is left: a
// blamed file's text can be tens of megabytes, kept for no one. It is
// blamed again when shown.
func (fs *fileState) dropBlame() {
	if fs.cancel != nil {
		fs.cancel()
		fs.cancel = nil
	}
	fs.blameKey = ""
	fs.text, fs.starts, fs.lineCommit, fs.bcommits, fs.blameDone, fs.blameErr = nil, nil, nil, nil, false, ""
}

// blameStamp is what the blame of the file shown is of: the file, HEAD
// and the file's stat, read off the main thread as each write ends and
// HEAD moves; not ok while it is read. A write that leaves them, as a
// fetch, keeps the blame and the lines picked in it. Another file is
// blamed at once, none of the last one's blame showing meanwhile.
func (a *App) blameStamp(t *tab) (string, bool) {
	fs := &t.file
	head := hex.EncodeToString(t.s.State.Head.OID)
	asked := fs.path + "\x00" + head + "\x00" + strconv.Itoa(t.s.Writes)
	if asked != fs.stampFor {
		fs.stampFor, fs.stamp = asked, ""
		if r := t.s.Repo; r != nil {
			path, root, update := fs.path, r.WorkTree, a.Update
			a.goWork(t, func() {
				st := fileStat(root, path)
				update(func() {
					if fs.stampFor != asked {
						return
					}
					fs.stamp = path + "\x00" + head + "\x00" + st
					if fs.blameKey == path+"\x00" && fs.blameFor == asked {
						// Blamed as it was chosen, about as the stat was
						// read; one started before HEAD moved or a write
						// ended is blamed again.
						fs.blameKey = fs.stamp
					}
				})
			})
		}
	}
	if fs.stamp == "" && !strings.HasPrefix(fs.blameKey, fs.path+"\x00") {
		return fs.path + "\x00", true
	}
	return fs.stamp, fs.stamp != ""
}

// fileStat says the size, time and mode of the file at path in the work
// tree root, "" when there is none.
func fileStat(root, path string) string {
	abs, err := pathsafe.Target(root, path)
	if err != nil {
		return ""
	}
	st, err := os.Lstat(abs)
	if err != nil {
		return ""
	}
	return fmt.Sprint(st.Size(), st.ModTime().UnixNano(), st.Mode())
}

func (a *App) blameView(t *tab) {
	fs := &t.file
	a.keep(func() {
		if fileShown(t) {
			a.loadBlame(t)
		}
	})
	// blamed is what the view shows: why there is no blame, none yet, or
	// the lines of text n.
	type blamed struct {
		err string
		n   int
	}
	ui.DynamicOn(live(a, func() blamed {
		if fs.text == nil {
			return blamed{err: fs.blameErr}
		}
		return blamed{fs.blameErr, fs.blameN}
	}), func(b blamed) {
		switch {
		case b.err != "":
			errorMessage(b.err)
		case b.n == 0:
			loading("")
		default:
			a.blameLines(t)
		}
	})
}

// blameLines lists the lines of the file blamed, each with the commit it
// is blamed on as that is found.
func (a *App) blameLines(t *tab) {
	fs := &t.file
	ui.Show(a.when(func() bool { return !fs.blameDone }), func() {
		ui.Row().Style(s.Padding(0, insetX), s.Gap(spaceM), s.Align(s.Center)).Children(func() {
			ui.Spinner().Label(locales.FileHistoryBlaming())
			ui.Text(locales.FileHistoryBlaming()).Style(s.FontSize(textSmall), s.TextColor(s.Palette.TextMuted))
		})
	})
	// The text and where its lines start are this list's: another text
	// makes another list.
	text, starts := fs.text, fs.starts
	lines := make([]int, len(starts))
	for i := range lines {
		lines[i] = i
	}
	line := func(i int) string {
		end := len(text)
		if i+1 < len(starts) {
			end = int(starts[i+1])
		}
		return strings.TrimRight(redact.Control(string(text[starts[i]:end])), "\r\n")
	}
	// commitOf is the commit line i is blamed on, -1 not yet.
	commitOf := func(i int) int {
		if lc := fs.lineCommit; i < len(lc) && int(lc[i]) < len(fs.bcommits) {
			return int(lc[i])
		}
		return -1
	}
	numW := float32(len(strconv.Itoa(len(starts))))*8 + 8
	ui.List(lines, func(i int) int { return i }, func(i int, _ ui.ListRow) {
		row := ui.Row().Style(s.Padding(0, insetX), s.Gap(spaceM), s.Align(s.Center), s.Width(s.Fill))
		row.Children(func() {
			// A run of lines blamed on one commit names it on its first.
			ui.Text(a.text(func() string {
				k := commitOf(i)
				if k < 0 || i > 0 && commitOf(i-1) == k {
					return ""
				}
				return blameWho(fs.bcommits[k], a.clock())
			})).Style(s.FontSize(textCaption), s.Width(260), s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
			ui.Text(strconv.Itoa(i+1)).Style(s.Font("monospace"), s.FontSize(textSmall), s.Width(numW), s.TextColor(s.Palette.TextMuted))
			ui.Text(line(i)).Style(s.Font("monospace"), s.FontSize(textSmall), s.SingleLine(true), s.Grow(1))
		})
		row.ContextMenu(func(m *ui.Menu) {
			a.lineHistoryItem(m, t, i)
			k := commitOf(i)
			if k < 0 || fs.bcommits[k].Uncommitted {
				return
			}
			id := fs.bcommits[k].OID
			m.Separator()
			m.Item(locales.FileHistoryShowCommit()).OnClick(a.on(func() {
				t.sel = "history"
				a.chooseCommit(t, id)
			}))
			m.Item(locales.CommonCopyHash()).OnClick(a.on(func() {
				a.clip = hex.EncodeToString(id)
			}))
		})
	}).SelectMany(fs.bpicked).DragSelect().
		RowLabel(func(i int) string {
			who := locales.FileHistoryNotBlamed()
			if k := commitOf(i); k >= 0 {
				who = blameWho(fs.bcommits[k], a.Now())
			}
			return locales.FileHistoryBlameLine(i+1, who, line(i))
		}).
		Label(locales.FileHistoryBlameLines()).Style(s.Grow(1)).
		TrackScroll(fs.blameScroll.at(fs.path))
}

// blameWho is the short line naming a blamed commit.
func blameWho(bc session.BlameCommit, now time.Time) string {
	if bc.Uncommitted {
		return locales.FileHistoryNotCommitted()
	}
	return locales.FileHistoryBlameWho(hex.EncodeToString(bc.OID)[:8], redact.Control(bc.Author), ago(now, bc.Time))
}

// statDir reports whether p is a folder.
func statDir(p string) (bool, error) {
	st, err := os.Stat(p)
	if err != nil {
		return false, err
	}
	return st.IsDir(), nil
}

// restoreFromItem offers to put path in the work tree back as it is in
// commit, which keeps it in a snapshot first. asOf names the commit in
// the item, "" for "this commit".
func (a *App) restoreFromItem(m *ui.Menu, t *tab, path, commit, asOf string) {
	folder := strings.HasSuffix(path, "/")
	var label string
	switch {
	case asOf != "" && folder:
		label = locales.FileHistoryRestoreFolderAsOf(redact.Control(asOf))
	case asOf != "":
		label = locales.FileHistoryRestoreFileAsOf(redact.Control(asOf))
	case folder:
		label = locales.FileHistoryRestoreFolder()
	default:
		label = locales.FileHistoryRestoreFile()
	}
	m.Item(label).Disabled(t.s.Queue == nil).OnClick(a.on(func() {
		op, err := write.RestoreFrom(t.s.Where(), path, commit)
		if err != nil {
			a.notice = errText(err)
			return
		}
		shown, _ := showPath(path)
		a.confirm = confirmState{open: true, title: locales.FileHistoryRestoreTitle(shown),
			message: locales.FileHistoryRestoreMessage(commit[:8]),
			button:  locales.FileHistoryRestore(), run: func() { a.submit(t, op, nil) }}
	}))
}
