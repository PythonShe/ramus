package fileicon

import (
	"archive/tar"
	"bytes"
	"io"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestName(t *testing.T) {
	for p, want := range map[string]string{
		"cmd/main.go":      "go",
		"go.mod":           "go-pink",
		"web/App.TSX":      "react-ts",
		"types/index.d.ts": byExtension["d.ts"],
		"site/index.php":   "php",
		"notes/plan.zzz":   defaultIcon,
		"LICENSE":          "license",
		".env":             Name("x/.env"),
		"src/a.b/c":        defaultIcon,
		"Dockerfile":       "docker",
		"archive.tar.gz":   byExtension["tar.gz"],
	} {
		if got := Name(p); got != want {
			t.Errorf("Name(%q) = %q, want %q", p, got, want)
		}
	}
}

// Every icon a table names is packed and parses.
func TestEveryIconParses(t *testing.T) {
	names := map[string]bool{defaultIcon: true}
	for _, m := range []map[string]string{byName, byExtension, byLanguage} {
		for _, n := range m {
			names[n] = true
		}
	}
	unpack.Do(func() { svgs = read(packed) })
	for n := range names {
		if _, ok := svgs[n+".svg"]; !ok {
			t.Errorf("icon %q is not packed", n)
			continue
		}
		if _, err := ui.ParseSVG(svgs[n+".svg"]); err != nil {
			t.Errorf("icon %q does not parse: %v", n, err)
		}
	}
}

// Each icon read slices out of the archive is the entry tar reads.
func TestReadSlicesTheEntries(t *testing.T) {
	got := read(packed)
	tr := tar.NewReader(bytes.NewReader(packed))
	n := 0
	for {
		h, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		want, err := io.ReadAll(tr)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got[h.Name], want) {
			t.Errorf("%s: read gives %d bytes unlike the entry's %d", h.Name, len(got[h.Name]), len(want))
		}
		n++
	}
	if n == 0 || len(got) != n {
		t.Errorf("read gives %d icons of the archive's %d", len(got), n)
	}
}

func BenchmarkRead(b *testing.B) {
	for b.Loop() {
		read(packed)
	}
}
