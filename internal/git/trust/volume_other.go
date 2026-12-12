//go:build !windows && !linux && !darwin

package trust

import "fmt"

// volume names the volume by its device number, dev, on the systems the
// app is not built for.
func volume(path string, dev uint64) string { return fmt.Sprint(dev) }
