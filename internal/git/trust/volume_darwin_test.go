package trust

import (
	"strings"
	"testing"
)

// The startup disk tells its UUID, so a folder on it keeps its identity
// when macOS numbers the volume anew.
func TestVolumeByUUID(t *testing.T) {
	dir := t.TempDir()
	v := volume(dir, 1)
	if !strings.HasPrefix(v, "u") || len(v) != 33 {
		t.Fatalf("volume %q", v)
	}
	if again := volume(dir+"/..", 2); again != v {
		t.Errorf("another folder of the volume: %q, %q", again, v)
	}
}
