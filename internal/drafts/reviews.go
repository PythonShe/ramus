package drafts

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"

	"ramus/internal/forge"
	"ramus/internal/statefile"
)

// Review is what was written in a pull request's review and not sent.
type Review struct {
	Repo forge.Repo `json:"repo"`
	N    int        `json:"n"`
	// Drafts are the comments added to the review, of the commits At.
	Drafts []forge.Draft `json:"drafts,omitempty"`
	At     forge.Revs    `json:"at"`
	// Summary is the review's own text.
	Summary string `json:"summary,omitempty"`
	// Compose is the comment on lines being written, nil none.
	Compose *Compose `json:"compose,omitempty"`
	// Comment is the conversation's, and Replies those to its threads,
	// by the thread's id.
	Comment string            `json:"comment,omitempty"`
	Replies map[string]string `json:"replies,omitempty"`

	// extra are the fields of a later version, written back while the
	// review stays kept.
	extra map[string]json.RawMessage
}

// Compose is a comment being written on lines of the commit whose id is
// OID, in hexadecimal, going on the commits At.
type Compose struct {
	Draft forge.Draft `json:"draft"`
	OID   string      `json:"oid"`
	At    forge.Revs  `json:"at"`
}

// Empty reports whether there is nothing to keep.
func (r Review) Empty() bool {
	return len(r.Drafts) == 0 && r.Compose == nil && strings.TrimSpace(r.Summary) == "" && strings.TrimSpace(r.Comment) == "" &&
		!slices.ContainsFunc(slices.Collect(maps.Values(r.Replies)), func(s string) bool { return strings.TrimSpace(s) != "" })
}

// Reviews keeps, in one file, the reviews the system ending the session
// cut short, until each is opened again. Safe for use by several
// goroutines.
type Reviews struct {
	path string
	// OnError hears a write that failed, on the writing goroutine.
	OnError func(error)

	mu sync.Mutex
	// kept are the reviews read at launch and not opened since, and open
	// those of the last Keep, which are still their views' own.
	kept, open []Review
	// extra are the file's fields of a later version.
	extra map[string]json.RawMessage
	// stale is whether the file differs from them.
	stale bool
	// write serializes writes, each of what is kept as it starts.
	write sync.Mutex
}

// reviewsFile is the file's content.
type reviewsFile struct {
	Reviews []json.RawMessage `json:"reviews"`
}

// LoadReviews reads the reviews kept at path, none when there is no such
// file. One that does not read is moved aside, and the error, a
// *statefile.LoadError, says where it went; the store returned keeps
// reviews all the same.
func LoadReviews(path string) (*Reviews, error) {
	s := &Reviews{path: path}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, statefile.Unreadable(path, err)
	}
	kept, extra, err := parseReviews(data)
	if err != nil {
		return s, statefile.Unreadable(path, errors.New("not the reviews kept: "+err.Error()))
	}
	s.kept, s.extra = kept, extra
	return s, nil
}

func parseReviews(data []byte) (kept []Review, extra map[string]json.RawMessage, err error) {
	var f reviewsFile
	if err := json.Unmarshal(data, &f); err != nil {
		return nil, nil, err
	}
	for _, raw := range f.Reviews {
		var r Review
		if err := json.Unmarshal(raw, &r); err != nil {
			return nil, nil, err
		}
		r.extra = statefile.Extra(raw, reflect.TypeFor[Review]())
		kept = append(kept, r)
	}
	return kept, statefile.Extra(data, reflect.TypeFor[reviewsFile]()), nil
}

// Take returns the review kept of pull request n of repo, which the
// store then forgets: it is the caller's to keep again.
func (s *Reviews) Take(repo forge.Repo, n int) (Review, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.kept, func(r Review) bool { return r.Repo == repo && r.N == n })
	if i < 0 {
		return Review{}, false
	}
	r := s.kept[i]
	s.kept = slices.Delete(s.kept, i, i+1)
	s.stale = true
	go func() {
		if err := s.save(); err != nil && s.OnError != nil {
			s.OnError(err)
		}
	}()
	return r, true
}

// Keep writes open, the reviews open as the session ends, with those
// kept before and not opened since, and returns once they are on disk.
// They take the place of the last Keep's: an app the session left
// running after all quits with none.
func (s *Reviews) Keep(open []Review) error {
	s.mu.Lock()
	s.stale = s.stale || len(open)+len(s.open) > 0
	s.open = open
	s.mu.Unlock()
	return s.save()
}

func (s *Reviews) save() error {
	s.write.Lock()
	defer s.write.Unlock()
	s.mu.Lock()
	stale, kept := s.stale, slices.Concat(s.kept, s.open)
	s.stale = false
	s.mu.Unlock()
	if !stale {
		return nil
	}
	if err := s.writeFile(kept); err != nil {
		s.mu.Lock()
		s.stale = true
		s.mu.Unlock()
		return err
	}
	return nil
}

func (s *Reviews) writeFile(kept []Review) error {
	if len(kept) == 0 && len(s.extra) == 0 {
		if err := os.Remove(s.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	f := reviewsFile{Reviews: make([]json.RawMessage, len(kept))}
	for i, r := range kept {
		raw, err := statefile.WithExtra(r, r.extra)
		if err != nil {
			return err
		}
		f.Reviews[i] = raw
	}
	data, err := statefile.WithExtra(f, s.extra)
	if err != nil {
		return err
	}
	return statefile.WriteFile(s.path, append(data, '\n'))
}
