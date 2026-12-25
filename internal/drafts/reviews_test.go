package drafts

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"ramus/internal/forge"
	"ramus/internal/statefile"
)

// Reviews kept are there at the next launch, each until it is taken, and
// one not taken stays as others are kept.
func TestReviewsAreKeptUntilTaken(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reviews.json")
	load := func() *Reviews {
		s, err := LoadReviews(path)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	repo := forge.Repo{Kind: forge.GitHub, Host: "github.com", Path: "o/r"}
	at := forge.Revs{Base: "b", Start: "s", Head: "h"}
	seven := Review{Repo: repo, N: 7, At: at, Comment: "Overall",
		Drafts:  []forge.Draft{{Path: "a", OldPath: "o", Side: forge.Left, Line: 3, StartLine: 2, Across: 4, Body: "one\n\"two\""}},
		Compose: &Compose{Draft: forge.Draft{Path: "b", Line: 1, Body: "half"}, OID: "c", At: at},
		Replies: map[string]string{"T1": "yes"}}
	eight := Review{Repo: repo, N: 8, Comment: "Other"}

	s := load()
	if _, ok := s.Take(repo, 7); ok {
		t.Fatal("a review of none kept")
	}
	if err := s.Keep([]Review{seven}); err != nil {
		t.Fatal(err)
	}
	if err := load().Keep([]Review{eight}); err != nil {
		t.Fatal(err)
	}
	s = load()
	got, ok := s.Take(repo, 7)
	if !ok || !reflect.DeepEqual(got, seven) {
		t.Fatalf("took %+v, want %+v", got, seven)
	}
	if _, ok := s.Take(repo, 7); ok {
		t.Fatal("taken twice")
	}
	if _, ok := s.Take(forge.Repo{Kind: forge.GitHub, Host: "github.com", Path: "o/other"}, 8); ok {
		t.Fatal("taken for another repository")
	}
	// What was taken is not there at the next launch, the other is.
	if err := s.Keep(nil); err != nil {
		t.Fatal(err)
	}
	s = load()
	if _, ok := s.Take(repo, 7); ok {
		t.Fatal("a review taken is still kept")
	}
	if got, ok := s.Take(repo, 8); !ok || got.Comment != "Other" {
		t.Fatalf("the review not taken: %+v, %v", got, ok)
	}
	if err := s.Keep(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a file left with nothing kept: %v", err)
	}
}

// An app that outlives a session's end that was called off keeps, at its
// next quit, what is open then and not what was open before.
func TestReviewsOfAnEndCalledOff(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reviews.json")
	s, _ := LoadReviews(path)
	if err := s.Keep([]Review{{N: 1, Comment: "x"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Keep([]Review{{N: 1, Comment: "x, and more"}}); err != nil {
		t.Fatal(err)
	}
	if again, err := LoadReviews(path); err != nil || len(again.kept) != 1 || again.kept[0].Comment != "x, and more" {
		t.Fatalf("kept %+v, %v", again.kept, err)
	}
	if err := s.Keep(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("left after a quit that keeps nothing: %v", err)
	}
}

// What a later version added stays in the file, but in a review taken.
func TestReviewsKeepALaterVersionsFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reviews.json")
	os.WriteFile(path, []byte(`{"reviews":[{"repo":{},"n":7,"comment":"x","new7":1},{"repo":{},"n":8,"comment":"y","new8":[2]}],"newer":{"a":3}}`), 0o600)
	s, err := LoadReviews(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.Take(forge.Repo{}, 7); !ok {
		t.Fatal("not kept")
	}
	if err := s.Keep(nil); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	if got := string(data); strings.Contains(got, "new7") || !strings.Contains(got, `"new8":[2]`) || !strings.Contains(got, `"newer":{"a":3}`) {
		t.Fatalf("written %s", got)
	}
}

func TestReviewsUnreadableAreMovedAside(t *testing.T) {
	path := filepath.Join(t.TempDir(), "reviews.json")
	os.WriteFile(path, []byte("{"), 0o600)
	s, err := LoadReviews(path)
	var le *statefile.LoadError
	if !errors.As(err, &le) || le.KeptAs == "" {
		t.Fatalf("read as %v", err)
	}
	if err := s.Keep([]Review{{N: 1, Comment: "x"}}); err != nil {
		t.Fatal(err)
	}
	if old, _ := os.ReadFile(le.KeptAs); string(old) != "{" {
		t.Fatalf("the file kept aside holds %q", old)
	}
}
