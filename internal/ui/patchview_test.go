package ui

import (
	"strings"
	"testing"

	"github.com/egoist/mygo/ui/editor"

	"ramus/internal/git/diff"
	"ramus/internal/session"
)

// Both sides of a Metal shader's patch are highlighted as C++, with the
// whole files or without, and other files as mygo knows them.
func TestMetalHighlighted(t *testing.T) {
	const (
		old  = "float a;\n"
		new  = "float b;\n"
		edit = "diff --git a/F b/F\nindex 1111111..2222222 100644\n--- a/F\n+++ b/F\n@@ -1 +1 @@\n-float a;\n+float b;\n"
		gone = "diff --git a/F b/F\ndeleted file mode 100644\nindex 1111111..0000000\n--- a/F\n+++ /dev/null\n@@ -1 +0,0 @@\n-float a;\n"
	)
	h := newHarness(t)
	for _, c := range []struct {
		name, patch, want string
		sides             bool
	}{
		{"gpu/blur.metal", edit, "C++", false},
		{"gpu/blur.metal", edit, "C++", true},
		{"Blur.METAL", edit, "C++", false},
		{"blur.metal", gone, "C++", false},
		{"main.go", edit, "Go", false},
		{"metal", edit, "", false},
	} {
		p, err := diff.Parse([]byte(strings.ReplaceAll(c.patch, "F", c.name)))
		if err != nil {
			t.Fatal(err)
		}
		res := session.PatchResult{Parsed: p}
		if c.sides {
			res.Old, res.New, res.HasSides = []byte(old), []byte(new), true
		}
		pv := &patchView{}
		h.app.setPatch(pv, res)
		h.until("the viewer", func() bool { return pv.d != nil || pv.failed })
		if pv.failed || pv.whole != c.sides {
			t.Fatalf("%s: failed %v, whole %v", c.name, pv.failed, pv.whole)
		}
		for side, got := range map[string]string{"old": languageOf(pv.d.Old), "new": languageOf(pv.d.New)} {
			if got != c.want {
				t.Errorf("%s, sides %v: the %s side is %q, want %q", c.name, c.sides, side, got, c.want)
			}
		}
	}
}

// languageOf is the name of b's language, empty for plain text.
func languageOf(b *editor.Buffer) string {
	if l := b.Language(); l != nil {
		return l.Name
	}
	return ""
}
