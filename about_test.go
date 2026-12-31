package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo"

	"ramus/locales"
)

// An update that was undone is told once, naming its version.
func TestRolledBackToldOnce(t *testing.T) {
	was, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	mygo.App.SetPath(mygo.PathUserData, dir)
	t.Cleanup(func() { mygo.App.SetPath(mygo.PathUserData, was) })
	if v := rolledBack(); v != "" {
		t.Fatalf("told %q with no update undone", v)
	}
	// Where mygo keeps the version it put back.
	if err := os.WriteFile(filepath.Join(dir, "mygo-rolled-back"), []byte("9.8.7\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	v := rolledBack()
	if n := locales.AppUpdateRolledBack(v); v != "9.8.7" || !strings.Contains(n, v) {
		t.Fatalf("told %q as %q", v, n)
	}
	if again := rolledBack(); again != "" {
		t.Fatalf("told twice: %q", again)
	}
}
