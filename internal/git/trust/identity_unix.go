//go:build !windows

package trust

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"syscall"
)

// identity names the folder at path apart from any other the path may
// name later: its volume, its inode, and its birth time where the system
// tells it (birth).
//
// The inode alone is not enough: ext4 and XFS give a freed number to the
// next file made, so a folder removed and made again at a path can have
// the number of the one there before; it was not made at the same
// moment. Where the file system keeps no birth time (on Linux, older
// kernels and some file systems such as NFS), a folder made again with
// the inode of the one removed takes its trust: that is the limit.
//
// The volume is named by what it carries (volume), its UUID on macOS,
// its file system ID on Linux, which hold from one mount to the next: the
// device number does not, even for the startup disk, whose data volume
// macOS can number anew at a restart, every repository on it then asked
// about again. A volume made to stand at the same mount point would have
// to carry the trusted one's ID, and the folder its inode and birth time
// to the nanosecond. One that tells no ID is named by its device number,
// and its repositories are asked about again once it is mounted again.
func identity(path string) (string, error) {
	id, _, err := identities(path)
	return id, err
}

// identities is identity, and byDevice the identity versions before
// 1.1.1 gave the folder, its device number for its volume.
func identities(path string) (id, byDevice string, err error) {
	fi, err := os.Stat(path)
	if err != nil {
		return "", "", err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", "", errors.New("trust: no file identity here")
	}
	rest := fmt.Sprint(uint64(st.Ino))
	if b := birth(path); b != "" {
		rest += ":" + b
	}
	dev := uint64(st.Dev)
	return volume(path, dev) + ":" + rest, fmt.Sprintf("%d:%s", dev, rest), nil
}

// sameByDevice reports whether want, an identity saved by a version
// before 1.1.1 under a device number since given anew, is of the folder
// got names by its volume's ID: the same inode, made at the same moment.
// Without a birth time, the inode alone does not tell the folder apart,
// and it is asked about again.
func sameByDevice(want, got string) bool {
	w, g := strings.Split(want, ":"), strings.Split(got, ":")
	if len(w) != 3 || len(g) != 3 || !digits(w[0]) || digits(g[0]) {
		return false
	}
	return w[1] == g[1] && w[2] == g[2]
}

func digits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}
