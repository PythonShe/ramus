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

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"ramus/internal/git/pathsafe"
	"ramus/internal/git/redact"
	"ramus/internal/git/refs"
	"ramus/internal/git/write"
	"ramus/internal/session"
	"ramus/locales"
)

// TODO(mygo 1.0): ui.ListState is gone: List takes items, a key and a row function; selection is a *ui.Signal[K] or a *ui.Set[K]
// TODO(mygo 1.0): ui.Selection is gone: a multiple selection is a *ui.Set[K] (ui.NewSet[K]()) given to the collection's .SelectMany, one row a *ui.Signal[K] given to .Select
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
	limited          bool
	logErr           string
	list             tableState
	chosen           int
	detail           commitView
	detailW          float32

	blameKey   string
	text       []byte
	starts     []int32 // where each line starts in text
	lineCommit []int32 // the commit each line is blamed on, -1 not yet
	bcommits   []session.BlameCommit
	blameDone  bool
	blameErr   string
	blameList  ui.ListState
	bpicked    ui.Selection[int] // blame rows chosen together
	cancel     func()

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
	return fileState{chosen: -1, follow: true, detailW: 560, detail: commitView{}}
}

// showFile opens the view of path (relative to t's work tree).
func (a *App) showFile(t *tab, path string, blame bool) {
	fs := &t.file
	if fs.path != path {
		fs.path, fs.chosen, fs.commits = path, -1, nil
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

func (a *App) fileView(t *tab) {
	fs := &t.file
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
		ui.Row().Style(style.Padding(barPadY, insetX), style.MinHeight(barHeight), style.Gap(spaceM), style.Align(style.Center)).Children(func() {
			shown, _ := showPath(fs.path)
			pathLabel(shown).Style(style.FontWeight(style.Bold), style.Grow(1))
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if fs.blame == 0 {
				if !strings.HasSuffix(fs.path, "/") {
					// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep fs.follow in a *ui.Signal and pass it
					ui.Checkbox(&fs.follow, locales.FileHistoryFollowRenames())
				}
				// TODO(mygo 1.0): ui.Checkbox takes a signal in 1.0, not a pointer: keep fs.noMerges in a *ui.Signal and pass it
				ui.Checkbox(&fs.noMerges, locales.FileHistoryHideMerges())
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if !strings.HasSuffix(fs.path, "/") {
				modes := []string{locales.RepoSectionHistory(), locales.FileHistoryBlame()}
				if fs.lines.from > 0 {
					modes = append(modes, fs.lines.label())
				}
				// TODO(mygo 1.0): ui.Segmented takes a signal in 1.0, not a pointer: keep fs.blame in a *ui.Signal and pass it
				ui.Segmented(&fs.blame, modes...)
			}
		})
		switch {
		case strings.HasSuffix(fs.path, "/"):
		case fs.blame == 1:
			a.blameView(t)
			return
		case fs.blame == linesMode && fs.lines.from > 0:
			a.lineHistoryView(t)
			return
		case fs.blame == linesMode:
			fs.blame = 0
		}
		a.fileHistory(t)
	})
}

func (a *App) fileHistory(t *tab) {
	fs := &t.file
	key := fs.path + "\x00" + strconv.FormatBool(fs.follow) + strconv.FormatBool(fs.noMerges)
	// Another file, or the same followed otherwise, is read at once; a
	// read of what was shown before lands nowhere.
	if key != fs.logKey || t.s.State.Refs != fs.logFor && !fs.logLoading {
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
			for i, c := range cs {
				if bytes.Equal(c.OID, chosen) {
					fs.chosen = i
				}
			}
			if err != nil {
				fs.logErr = errText(err)
			}
		})
	}
	listBesideCommit(&fs.detailW, 560, &fs.detail, fs.chosen >= 0 && fs.chosen < len(fs.commits), &fs.list.ListState, func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill)).Children(func() {
			// TODO(mygo 1.0): this switch runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			switch {
			case fs.logErr != "":
				errorMessage(fs.logErr)
				return
			case fs.commits == nil:
				ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
					if fs.logLoading {
						ui.Spinner().Label(locales.CommonLoading())
						return
					}
					ui.Text(locales.FileHistoryNoCommits()).Style(style.TextColor(style.Palette.TextMuted))
				})
				return
			}
			// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
			if fs.limited {
				ui.Text(locales.FileHistoryLatest(session.MaxFileLog)).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted), style.Padding(0, insetX))
			}
			cs := fs.commits
			now := a.Now()
			fs.list.Selected = &fs.chosen
			fs.list.Key = func(i int) any { return string(cs[i].OID) }
			keepTop(&fs.list.ListState)
			fs.list.Label = func(i int) string {
				return locales.FileHistoryCommit(redact.Control(cs[i].Subject), redact.Control(cs[i].Author), ago(now, cs[i].Time))
			}
			fs.list.CellMenu = func(m *ui.Menu, i, _ int) {
				fc := cs[i]
				if m.Item(locales.FileHistoryShowInHistory()).Chosen() {
					t.sel = "history"
					a.chooseCommit(t, fc.OID)
				}
				if m.Item(locales.CommonCopyHash()).Chosen() {
					a.clip = hex.EncodeToString(fc.OID)
				}
				if fc.Path == "" || fc.Path == fs.path {
					a.restoreFromItem(m, t, fs.path, hex.EncodeToString(fc.OID), "")
				}
				a.commitItems(m, t, fc.OID, fc.Merges)
			}
			a.savedTable("fileHistory", &fs.list, commitColumns(), len(cs), func(i, col int) {
				fileCommitCell(fs.list.ink(i), cs[i], fs.path, now, col)
			}).Label(locales.FileHistoryFileCommits()).Style(style.Grow(1))
		})
	}, func() {
		var id []byte
		if fs.chosen >= 0 && fs.chosen < len(fs.commits) {
			id = fs.commits[fs.chosen].OID
			if p := fs.commits[fs.chosen].Path; p != "" && !bytes.Equal(id, fs.detail.id) {
				fs.detail.want = p
			}
		}
		a.commitDetail(t, id, &fs.detail)
	}).Style(style.Width(style.Fill), style.Height(style.Fill))
}

// fileCommitCell builds column col (commitColumns) of a commit in the
// history of the file at path, which says where the file was when the
// commit had it at another path.
func fileCommitCell(k ink, fc session.FileCommit, path string, now time.Time, col int) {
	switch col {
	case 0:
		ui.Row().Style(style.Grow(1), style.Gap(spaceM), style.Align(style.Center)).Children(func() {
			ui.Text(redact.Control(fc.Subject)).Style(style.SingleLine(true), style.Grow(1))
			if fc.Path != "" && fc.Path != path {
				shown, _ := showPath(fc.Path)
				mutedCell(k, locales.FileHistoryAsPath(shown)).Style(style.MaxWidth(200))
			}
		})
	case 1:
		mutedCell(k, redact.Control(fc.Author))
	case 2:
		mutedCell(k, ago(now, fc.Time))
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
	fs.bpicked.Clear()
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
	a.loadBlame(t)
	if fs.blameErr != "" {
		errorMessage(fs.blameErr)
		return
	}
	if fs.text == nil {
		loading("")
		return
	}
	// TODO(mygo 1.0): this if runs once, as the view is made: if it depends on state, use ui.Show, ui.For or ui.Dynamic
	if !fs.blameDone {
		ui.Row().Style(style.Padding(0, insetX), style.Gap(spaceM), style.Align(style.Center)).Children(func() {
			ui.Spinner().Label(locales.FileHistoryBlaming())
			ui.Text(locales.FileHistoryBlaming()).Style(style.FontSize(textSmall), style.TextColor(style.Palette.TextMuted))
		})
	}
	text, starts, lc, cs := fs.text, fs.starts, fs.lineCommit, fs.bcommits
	line := func(i int) string {
		end := len(text)
		if i+1 < len(starts) {
			end = int(starts[i+1])
		}
		return strings.TrimRight(redact.Control(string(text[starts[i]:end])), "\r\n")
	}
	now := a.Now()
	numW := float32(len(strconv.Itoa(len(starts))))*8 + 8
	fs.blameList.Label = func(i int) string {
		who := locales.FileHistoryNotBlamed()
		if k := lc[i]; k >= 0 && int(k) < len(cs) {
			who = blameWho(cs[k], now)
		}
		return locales.FileHistoryBlameLine(i+1, who, line(i))
	}
	fs.blameList.Selection, fs.blameList.DragSelect = &fs.bpicked, true
	// TODO(mygo 1.0): ui.List takes the items and a key in 1.0, not a *ListState: ui.List(items, func(it T) K { … }, func(it T, r ui.ListRow) { … }); what ListState held are the list's methods (.Select, .SelectMany, .FollowEnd, .RowHeight…)
	ui.List(&fs.blameList, len(starts), func(i int) {
		k := lc[i]
		first := i == 0 || lc[i-1] != k
		row := ui.Row().Style(style.Padding(0, insetX), style.Gap(spaceM), style.Align(style.Center), style.Width(style.Fill))
		row.Children(func() {
			who := ""
			if first && k >= 0 && int(k) < len(cs) {
				who = blameWho(cs[k], now)
			}
			ui.Text(who).Style(style.FontSize(textCaption), style.Width(260), style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
			// TODO(mygo 1.0): .Width(numW) became an attribute of a style made once, as the view runs once: if it changes, give the attribute a signal or a function reading signals, s.Width(func() … {…}), or the style s.Dynamic(func() s.Attr {…})
			ui.Text(strconv.Itoa(i+1)).Style(style.Font("monospace"), style.FontSize(textSmall), style.Width(numW), style.TextColor(style.Palette.TextMuted))
			ui.Text(line(i)).Style(style.Font("monospace"), style.FontSize(textSmall), style.SingleLine(true), style.Grow(1))
		})
		var id []byte
		if k >= 0 && int(k) < len(cs) && !cs[k].Uncommitted {
			id = cs[k].OID
		}
		row.ContextMenu(func(m *ui.Menu) {
			a.lineHistoryItem(m, t, i)
			if id == nil {
				return
			}
			m.Separator()
			if m.Item(locales.FileHistoryShowCommit()).Chosen() {
				t.sel = "history"
				a.chooseCommit(t, id)
			}
			if m.Item(locales.CommonCopyHash()).Chosen() {
				a.clip = hex.EncodeToString(id)
			}
		})
	}).Label(locales.FileHistoryBlameLines()).Style(style.Grow(1))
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
	if !m.Item(label).Disabled(t.s.Queue == nil).Chosen() {
		return
	}
	op, err := write.RestoreFrom(t.s.Where(), path, commit)
	if err != nil {
		a.notice = errText(err)
		return
	}
	shown, _ := showPath(path)
	a.confirm = confirmState{open: true, title: locales.FileHistoryRestoreTitle(shown),
		message: locales.FileHistoryRestoreMessage(commit[:8]),
		button:  locales.FileHistoryRestore(), run: func() { a.submit(t, op, nil) }}
}
